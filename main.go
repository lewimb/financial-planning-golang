package main

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	_ "time/tzdata" // embed the zone database: minimal containers ship none

	delivery "github.com/financial-planning/internal/delivery/http"
	"github.com/financial-planning/internal/delivery/http/handler"
	"github.com/financial-planning/internal/delivery/http/middleware"
	"github.com/financial-planning/internal/ml"
	"github.com/financial-planning/internal/repository/postgres"
	"github.com/financial-planning/internal/usecase"
	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

// minSecretLen guards the JWT signing key. golang-jwt v5 signs and verifies
// with an empty key, so an unset SECRET_KEY would let anyone forge a token
// for any user, and a short one can be brute-forced offline from any token
// a client has seen.
const minSecretLen = 32

// defaultTimezone is the app's calendar. "Today", "this month", recurring
// due dates, daily notification checks and the forecast's as_of are all
// dates in this zone, because users record transactions in local dates. On
// a UTC server the date would lag Jakarta by up to 7 hours, so an expense
// dated today could fall after "today".
const defaultTimezone = "Asia/Jakarta"

// loadTimezone resolves APP_TIMEZONE, falling back to defaultTimezone.
func loadTimezone(name string) (*time.Location, error) {
	if name == "" {
		name = defaultTimezone
	}
	return time.LoadLocation(name)
}

// checkSecret refuses a JWT signing key too short to be safe, including none.
func checkSecret(secret string) error {
	if len(secret) < minSecretLen {
		return fmt.Errorf("SECRET_KEY must be at least %d characters (got %d); generate one with: openssl rand -base64 48", minSecretLen, len(secret))
	}
	return nil
}

// openAPISpec is the API contract, served with Swagger UI at /swagger.
//
//go:embed openapi.yaml
var openAPISpec []byte

func initDB(dbUser, dbPassword, dbName, dbHost, dbPort string) (*sql.DB, error) {
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", dbUser, dbPassword, dbHost, dbPort, dbName)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	if err = db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}
	fmt.Println("Successfully connected to PostgreSQL!")
	return db, nil
}

func skipOptionsLogger() gin.HandlerFunc {
	logger := gin.Logger()
	return func(c *gin.Context) {
		if c.Request.Method == "OPTIONS" {
			c.Next()
			return
		}
		logger(c)
	}
}

func trustedProxies() []string {
	var proxies []string
	for _, p := range strings.Split(os.Getenv("TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	return proxies
}

func corsMiddleware() gin.HandlerFunc {
	// Support both CORS_ORIGINS (comma-separated) and legacy CORS_ORIGIN.
	raw := os.Getenv("CORS_ORIGINS")
	if raw == "" {
		raw = os.Getenv("CORS_ORIGIN")
	}
	if raw == "" {
		raw = "http://localhost:5173"
	}
	allowed := make(map[string]bool)
	for _, o := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(o); t != "" {
			allowed[t] = true
		}
	}
	return func(c *gin.Context) {
		reqOrigin := c.Request.Header.Get("Origin")
		if allowed[reqOrigin] {
			c.Header("Access-Control-Allow-Origin", reqOrigin)
			c.Header("Access-Control-Allow-Credentials", "true")
		}
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Authorization, Accept")
		c.Header("Access-Control-Expose-Headers", "Content-Length")
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		c.Next()
	}
}

func main() {
	if err := godotenv.Load(); err != nil {
		log.Printf("warning: .env file not loaded: %v", err)
	}
	if err := checkSecret(os.Getenv("SECRET_KEY")); err != nil {
		log.Fatal(err)
	}
	loc, err := loadTimezone(os.Getenv("APP_TIMEZONE"))
	if err != nil {
		log.Fatalf("APP_TIMEZONE: %v", err)
	}
	// Every time.Now() in the app reads this zone. Set before anything
	// starts a goroutine or reads the clock.
	time.Local = loc
	log.Printf("timezone: %s", loc)

	ctx := context.Background()

	gemini, err := usecase.NewGeminiClient(ctx)
	if err != nil {
		log.Fatalf("Gemini client init failed: %v", err)
	}

	db, err := initDB(
		os.Getenv("DB_USER"),
		os.Getenv("DB_PASSWORD"),
		os.Getenv("DB_NAME"),
		os.Getenv("DB_HOST"),
		os.Getenv("DB_PORT"),
	)
	if err != nil {
		log.Fatalf("Database init failed: %v", err)
	}
	defer db.Close()

	// repositories
	userRepo := postgres.NewUserRepository(db)
	txRepo := postgres.NewTransactionRepository(db)
	budgetRepo := postgres.NewBudgetRepository(db)
	goalRepo := postgres.NewGoalRepository(db)
	aiLogRepo := postgres.NewAiLogRepository(db)
	profileRepo := postgres.NewFinancialProfileRepository(db)
	notifRepo := postgres.NewNotificationRepository(db)
	activityRepo := postgres.NewActivityLogRepository(db)
	planRepo := postgres.NewBudgetPlanRepository(db)

	// use cases
	userUC := usecase.NewUserUseCase(userRepo)
	txUC := usecase.NewTransactionUseCase(txRepo, activityRepo)
	budgetUC := usecase.NewBudgetUseCase(budgetRepo)
	goalUC := usecase.NewGoalUseCase(goalRepo, txRepo)
	dashboardUC := usecase.NewDashboardUseCase(txRepo, budgetRepo, goalRepo)
	chatUC := usecase.NewChatUseCase(txRepo, budgetRepo, goalRepo, aiLogRepo, profileRepo, gemini)
	mlClient := ml.NewClient()
	mlUC := usecase.NewMLUseCase(txRepo, mlClient)
	profileUC := usecase.NewFinancialProfileUseCase(profileRepo)
	notifUC := usecase.NewNotificationUseCase(notifRepo, budgetRepo, goalRepo, txRepo, mlUC)
	activityLogUC := usecase.NewActivityLogUseCase(activityRepo)
	reportsUC := usecase.NewReportsUseCase(txRepo, budgetRepo, goalRepo)
	insightsUC := usecase.NewInsightsUseCase(txRepo, budgetRepo, goalRepo)
	budgetPlanUC := usecase.NewBudgetPlanUseCase(planRepo, txRepo, profileRepo, mlClient, gemini)

	// delivery
	r := gin.New()
	// The login rate limit keys on c.ClientIP(). gin's default trusts
	// X-Forwarded-For from anyone, which would let a client pick a fresh IP
	// per request. Trust it only from the proxies named in TRUSTED_PROXIES
	// (comma-separated IPs/CIDRs); with none set, the TCP peer is the client.
	if err := r.SetTrustedProxies(trustedProxies()); err != nil {
		log.Fatalf("TRUSTED_PROXIES: %v", err)
	}
	r.Use(gin.CustomRecovery(handler.RecoverPanic))
	// 1 MB: the largest legitimate body, a 500-row import, is well under
	// 100 KB.
	r.Use(middleware.MaxBodySize(1 << 20))
	r.Use(corsMiddleware())
	r.Use(skipOptionsLogger())
	// Swagger UI is on unless ENABLE_SWAGGER=false (e.g. in production).
	var spec []byte
	if os.Getenv("ENABLE_SWAGGER") != "false" {
		spec = openAPISpec
	}

	delivery.Setup(r, delivery.Deps{
		UserUC:             userUC,
		TransactionUC:      txUC,
		BudgetUC:           budgetUC,
		GoalUC:             goalUC,
		DashboardUC:        dashboardUC,
		ChatUC:             chatUC,
		MLUC:               mlUC,
		FinancialProfileUC: profileUC,
		NotificationUC:     notifUC,
		ActivityLogUC:      activityLogUC,
		ReportsUC:          reportsUC,
		InsightsUC:         insightsUC,
		BudgetPlanUC:       budgetPlanUC,
		OpenAPISpec:        spec,
	})

	// Plans activated ahead of time reach the budgets table when their month
	// starts. Hourly is plenty: the only lag is the first hour of a month.
	go budgetPlanUC.RunApplyLoop(ctx, time.Hour)
	// Recurring transactions book each occurrence when it falls due; the
	// user's budget alerts then see it like any other spending.
	go txUC.RunRecurringLoop(ctx, time.Hour, notifUC.CheckBudgetAlerts)
	// Goal reminders, anomaly alerts and the weekly summary, once a day.
	go notifUC.RunScheduledChecks(ctx, time.Hour)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	// r.Run() starts a server with no timeouts, so a client sending headers
	// or a body very slowly holds a connection (and goroutine) forever.
	// WriteTimeout bounds a whole response: it must outlast the slowest
	// legitimate one, a 60 s forecast or a long chat stream.
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	fmt.Println("Server is running on port " + port)
	log.Fatal(srv.ListenAndServe())
}
