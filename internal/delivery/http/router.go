package delivery

import (
	"time"

	"github.com/financial-planning/internal/delivery/http/handler"
	"github.com/financial-planning/internal/delivery/http/middleware"
	"github.com/financial-planning/internal/usecase"
	"github.com/gin-gonic/gin"
)

type Deps struct {
	UserUC             *usecase.UserUseCase
	TransactionUC      *usecase.TransactionUseCase
	BudgetUC           *usecase.BudgetUseCase
	GoalUC             *usecase.GoalUseCase
	DashboardUC        *usecase.DashboardUseCase
	ChatUC             *usecase.ChatUseCase
	MLUC               *usecase.MLUseCase
	FinancialProfileUC *usecase.FinancialProfileUseCase
	NotificationUC     *usecase.NotificationUseCase
	ActivityLogUC      *usecase.ActivityLogUseCase
	ReportsUC          *usecase.ReportsUseCase
	InsightsUC         *usecase.InsightsUseCase
	BudgetPlanUC       *usecase.BudgetPlanUseCase
	// OpenAPISpec is openapi.yaml. When set, Swagger UI is served at
	// /swagger; leave it nil to turn the docs off.
	OpenAPISpec []byte
}

func Setup(r *gin.Engine, deps Deps) {
	r.NoRoute(handler.RouteNotFound)

	if len(deps.OpenAPISpec) > 0 {
		docsH := handler.NewDocsHandler(deps.OpenAPISpec)
		r.GET("/swagger", docsH.UI)
		r.GET("/swagger/openapi.yaml", docsH.Spec)
	}

	userH := handler.NewUserHandler(deps.UserUC)
	// One shared budget per client IP across both routes: 10 requests a
	// minute is plenty for a person and slows password guessing.
	authLimit := middleware.RateLimit(10, time.Minute)
	r.POST("/api/v1/register", authLimit, userH.Register)
	r.POST("/api/v1/login", authLimit, userH.Login)

	api := r.Group("/api/auth/v1", middleware.AuthRequired())

	api.GET("/users/me", userH.GetMe)
	api.PATCH("/users/profile", userH.UpdateProfile)

	txH := handler.NewTransactionHandler(deps.TransactionUC, deps.NotificationUC)
	api.GET("/transactions", txH.GetAll)
	api.POST("/transactions", txH.Create)
	api.GET("/transactions/monthly", txH.GetMonthlyExpenses)
	api.GET("/transactions/monthly-income", txH.GetMonthlyIncome)
	api.GET("/transactions/monthly-summary", txH.GetMonthlySummary)
	api.GET("/transactions/export", txH.Export)
	api.POST("/transactions/import", txH.Import)
	api.PUT("/transactions/:id", txH.Update)
	api.DELETE("/transactions/:id", txH.Delete)

	bH := handler.NewBudgetHandler(deps.BudgetUC)
	api.GET("/budgets", bH.GetAll)
	api.POST("/budgets", bH.Create)
	api.GET("/budgets/usage", bH.GetUsage)
	api.GET("/budgets/:id", bH.GetByID)
	api.PUT("/budgets/:id", bH.Update)
	api.DELETE("/budgets/:id", bH.Delete)

	bpH := handler.NewBudgetPlanHandler(deps.BudgetPlanUC)
	api.GET("/budget-plans/:year/:month", bpH.Get)
	api.POST("/budget-plans", bpH.Create)
	api.PUT("/budget-plans/:id/items", bpH.ReplaceItems)
	api.POST("/budget-plans/:id/activate", bpH.Activate)
	api.POST("/budget-plans/:id/suggest", bpH.Suggest)

	gH := handler.NewGoalHandler(deps.GoalUC)
	api.GET("/goals", gH.GetAll)
	api.POST("/goals", gH.Create)
	api.GET("/goals/overview", gH.GetOverview)
	api.GET("/goals/milestones", gH.GetMilestones)
	api.GET("/goals/:id", gH.GetByID)
	api.PUT("/goals/:id", gH.Update)
	api.DELETE("/goals/:id", gH.Delete)
	api.PATCH("/goals/contribute", gH.Contribute) // deprecated: sets the total
	api.POST("/goals/:id/contributions", gH.AddContribution)

	dH := handler.NewDashboardHandler(deps.DashboardUC)
	api.GET("/dashboard", dH.Get)

	cH := handler.NewChatHandler(deps.ChatUC)
	// Every chat call spends the shared Gemini quota; one user scripting
	// requests must not exhaust it for everyone.
	chatLimit := middleware.UserRateLimit(20, time.Minute)
	api.POST("/chat", chatLimit, cH.Ask)
	api.POST("/chat/stream", chatLimit, cH.AskStream)
	api.GET("/chat/history", cH.GetHistory)
	api.DELETE("/chat/history", cH.ClearHistory)

	mlH := handler.NewMLHandler(deps.MLUC)
	api.GET("/ml/analysis", mlH.GetAnalysis)
	api.GET("/ml/anomaly", mlH.GetAnomaly)
	api.GET("/ml/forecast", mlH.GetForecast)
	api.POST("/ml/forecast/start", mlH.StartForecast)
	api.GET("/ml/forecast/status/:job_id", mlH.GetForecastStatus)
	api.GET("/ml/insights", mlH.GetInsights)

	fpH := handler.NewFinancialProfileHandler(deps.FinancialProfileUC)
	api.POST("/financial-profile", fpH.Upsert)
	api.GET("/financial-profile", fpH.Get)

	nH := handler.NewNotificationHandler(deps.NotificationUC)
	api.GET("/notifications", nH.GetAll)
	api.PATCH("/notifications/read-all", nH.MarkAllRead)
	api.PATCH("/notifications/:id/read", nH.MarkRead)
	api.DELETE("/notifications/:id", nH.Delete)
	api.GET("/notifications/preferences", nH.GetPreferences)
	api.PUT("/notifications/preferences", nH.UpdatePreferences)
	// Frontend-compatible alias
	api.GET("/notification-settings", nH.GetPreferences)
	api.POST("/notification-settings", nH.UpdatePreferences)

	aH := handler.NewActivityLogHandler(deps.ActivityLogUC)
	api.GET("/activity", aH.GetActivity)

	rH := handler.NewReportsHandler(deps.ReportsUC)
	api.GET("/reports/monthly-summary", rH.GetMonthlySummary)
	api.GET("/reports/category-breakdown", rH.GetCategoryBreakdown)
	api.GET("/reports/savings-rate", rH.GetSavingsRate)
	api.GET("/reports/net-worth", rH.GetNetWorth)
	api.GET("/reports/month-comparison", rH.GetMonthComparison)
	// Year-based report endpoints (frontend chart format)
	api.GET("/reports/income-expense-trend", rH.GetIncomeExpenseTrend)
	api.GET("/reports/networth-history", rH.GetNetworthHistory)
	api.GET("/reports/savings-rate-history", rH.GetSavingsRateHistory)
	api.GET("/reports/month-comparison-v2", rH.GetMonthComparisonByDate)
	api.GET("/transactions/category-breakdown", rH.GetCategoryBreakdownDetailed)

	iH := handler.NewInsightsHandler(deps.InsightsUC)
	api.GET("/financial-health", iH.GetFinancialHealth)
	api.GET("/insights", iH.GetInsights)
	api.GET("/recommendations", iH.GetRecommendations)

	aiCoachH := handler.NewAICoachHandler(deps.InsightsUC, deps.FinancialProfileUC)
	api.GET("/ai-coach/context", aiCoachH.GetContext)
}
