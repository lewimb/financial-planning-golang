package ml

// Transaction is the payload format required by the ML service.
// JSON tags must match the ML service OpenAPI schema exactly.
type Transaction struct {
	Date     string  `json:"date"` // YYYY-MM-DD
	Amount   float64 `json:"amount"`
	Type     string  `json:"type"` // "INCOME" | "EXPENSE"
	Category string  `json:"category"`
}

// AnalysisResponse mirrors POST /analysis on the ML service.
type AnalysisResponse struct {
	TotalExpense         float64            `json:"total_expense"`
	AvgDaily             float64            `json:"avg_daily"`
	TopCategory          *string            `json:"top_category"`
	SpendingDistribution map[string]float64 `json:"spending_distribution"`
}

// AnomalyRecord is a single flagged spending day.
type AnomalyRecord struct {
	Date     string  `json:"date"`
	Amount   float64 `json:"amount"`
	Severity string  `json:"severity"` // "low" | "medium" | "high" (z-score bands)
}

// AnomalyResponse mirrors POST /anomaly on the ML service.
type AnomalyResponse struct {
	Anomalies []AnomalyRecord `json:"anomalies"`
}

// ForecastRecord is a single day's predicted spend.
type ForecastRecord struct {
	Date            string  `json:"date"`
	PredictedAmount float64 `json:"predicted_amount"`
}

// ForecastResponse mirrors POST /forecast on the ML service.
type ForecastResponse struct {
	PredictedMonthlySpending float64          `json:"predicted_monthly_spending"`
	Confidence               float64          `json:"confidence"` // 0–1 Prophet uncertainty score
	Trend                    string           `json:"trend"`      // "increasing" | "decreasing" | "stable"
	DailyForecast            []ForecastRecord `json:"daily_forecast"`
	// InsufficientData is true when there was too little history for
	// Prophet (under 14 days from the first spending to as_of, or under 5
	// spending days): the figures are then a rough daily-average projection
	// and should not be shown as a forecast.
	InsufficientData bool `json:"insufficient_data"`
}

// InsightItem is a single insight from the ML service.
type InsightItem struct {
	Type        string `json:"type"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"` // "success" | "warning" | "info"
}

// InsightsResponse mirrors POST /insights on the ML service.
type InsightsResponse struct {
	Insights []InsightItem `json:"insights"`
}

// ForecastJobResponse mirrors POST /forecast/start on the ML service.
type ForecastJobResponse struct {
	JobID string `json:"job_id"`
}

// ZBBSuggestRequest mirrors POST /zbb/suggest on the ML service.
type ZBBSuggestRequest struct {
	Transactions  []Transaction `json:"transactions"`
	Income        float64       `json:"income"`
	FixedExpenses float64       `json:"fixed_expenses"`
	// Today is the app's date (YYYY-MM-DD) in APP_TIMEZONE. The ML service
	// picks its history window relative to it; without it the service uses
	// its own clock, which near midnight on the 1st can be in the previous
	// month.
	Today string `json:"today,omitempty"`
}

// ZBBItem is one suggested allocation bucket.
type ZBBItem struct {
	Category  string `json:"category"`
	Kind      string `json:"kind"` // NEEDS | WANTS | SAVINGS | DEBT
	Amount    int64  `json:"amount"`
	Rationale string `json:"rationale"`
}

// ZBBSuggestResponse mirrors the /zbb/suggest response.
// Method is HISTORICAL_PROPHET | CURRENT_MONTH_TO_DATE | STALE_HISTORY |
// COLD_START_503020 | INCOME_BELOW_NEEDS.
type ZBBSuggestResponse struct {
	Items  []ZBBItem `json:"items"`
	Total  int64     `json:"total"`
	Method string    `json:"method"`
}

// ForecastStatusResponse mirrors GET /forecast/status/{job_id} on the ML service.
type ForecastStatusResponse struct {
	JobID  string            `json:"job_id"`
	Status string            `json:"status"` // "pending" | "running" | "complete" | "failed"
	Result *ForecastResponse `json:"result"`
	Error  *string           `json:"error"`
}
