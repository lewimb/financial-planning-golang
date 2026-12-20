package domain

import "time"

// Budget is the single shape every budget endpoint returns.
type Budget struct {
	ID             int    `json:"id"`
	UserID         int    `json:"user_id"`
	Category       string `json:"category"`
	Period         string `json:"period"`
	Month          *int   `json:"month"`
	Year           *int   `json:"year"`
	LimitAmount    int    `json:"limit_amount"`
	AlertThreshold int    `json:"alert_threshold"`
	// BudgetPlanID is the plan that owns this budget's amount, or nil for a
	// hand-made one. A plan-owned budget is changed through the plan.
	BudgetPlanID *int      `json:"budget_plan_id"`
	CreatedAt    time.Time `json:"created_at"`
}

type UpdateBudgetRequest struct {
	LimitAmount    int    `json:"limit_amount"`
	AlertThreshold int    `json:"alert_threshold"`
	Category       string `json:"category"`
}

type CreateBudgetRequest struct {
	Category       string `json:"category"`
	Period         string `json:"period"`
	Month          *int   `json:"month"`
	Year           *int   `json:"year"`
	LimitAmount    int    `json:"limit_amount"`
	AlertThreshold int    `json:"alert_threshold"`
}

type BudgetUsage struct {
	BudgetID       int     `json:"budget_id"`
	Category       string  `json:"category"`
	Period         string  `json:"period"`
	BudgetPlanID   *int    `json:"budget_plan_id"`
	Limit          int64   `json:"limit"`
	AlertThreshold int     `json:"alert_threshold"`
	Used           int64   `json:"used"`
	Remaining      int64   `json:"remaining"`
	Percentage     float64 `json:"percentage"`
	Status         string  `json:"status"`
	ChangePercent  float64 `json:"change_percent"`
}

type BudgetRepository interface {
	GetAll(userID int, category, month, year string) ([]Budget, error)
	// GetByID is scoped to the owner: another user's budget is ErrNotFound.
	GetByID(userID, id int) (*Budget, error)
	GetUsage(userID, month, year int) ([]BudgetUsage, error)
	Create(userID int, req CreateBudgetRequest) (*Budget, error)
	Update(userID, id, limitAmount, alertThreshold int, category string) (*Budget, error)
	Delete(userID, id int) error
}
