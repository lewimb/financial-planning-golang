package main

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	delivery "github.com/financial-planning/internal/delivery/http"
	"github.com/financial-planning/internal/delivery/http/handler"
	"github.com/financial-planning/internal/ml"
	"github.com/financial-planning/internal/repository/postgres"
	"github.com/financial-planning/internal/usecase"
	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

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
	notifUC := usecase.NewNotificationUseCase(notifRepo, budgetRepo)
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

	fmt.Println("Server is running on port 8080")
	r.Run()
}
