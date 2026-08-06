package domain

import "time"

// BudgetPlan is one month's zero-based allocation plan for one user.
type BudgetPlan struct {
	ID         int       `json:"id"`
	UserID     int       `json:"user_id"`
	Month      int       `json:"month"`
	Year       int       `json:"year"`
	BaseIncome int64     `json:"base_income"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// BudgetPlanItem is one allocation bucket inside a plan.
type BudgetPlanItem struct {
	ID       int     `json:"id"`
	PlanID   int     `json:"plan_id"`
	Category string  `json:"category"`
	Kind     string  `json:"kind"`
	Amount   int64   `json:"amount"`
	Note     *string `json:"note"`
	Source   string  `json:"source"`
}

// BudgetPlanItemInput is one bucket as supplied by the client.
type BudgetPlanItemInput struct {
	Category string  `json:"category"`
	Kind     string  `json:"kind"`
	Amount   int64   `json:"amount"`
	Note     *string `json:"note"`
	Source   string  `json:"source"`
}

// BudgetPlanResponse is the read model. Allocated, Unallocated, ExtraIncome
// and TotalAvailable are computed per request and never stored — a stored
// copy would go stale and become a second source of truth.
type BudgetPlanResponse struct {
	ID             int              `json:"id"`
	Month          int              `json:"month"`
	Year           int              `json:"year"`
	Status         string           `json:"status"`
	BaseIncome     int64            `json:"base_income"`
	ExtraIncome    int64            `json:"extra_income"`
	TotalAvailable int64            `json:"total_available"`
	Allocated      int64            `json:"allocated"`
	Unallocated    int64            `json:"unallocated"`
	IsBalanced     bool             `json:"is_balanced"`
	Items          []BudgetPlanItem `json:"items"`
}

// SuggestedItem is one AI-proposed bucket. It is never persisted directly —
// the user must save the plan explicitly.
type SuggestedItem struct {
	Category  string `json:"category"`
	Kind      string `json:"kind"`
	Amount    int64  `json:"amount"`
	Rationale string `json:"rationale"`
}

// SuggestResponse is what POST /budget-plans/:id/suggest returns.
// Note there is no numeric field Gemini could write into: Narrative is the
// only thing taken from the LLM, so a hallucinated number has nowhere to go.
type SuggestResponse struct {
	Items     []SuggestedItem `json:"items"`
	Total     int64           `json:"total"`
	Method    string          `json:"method"`
	Narrative string          `json:"narrative"`
}

type BudgetPlanRepository interface {
	GetByPeriod(userID, year, month int) (*BudgetPlan, error)
	GetByID(userID, id int) (*BudgetPlan, error)
	Create(userID, year, month int, baseIncome int64) (*BudgetPlan, error)
	GetItems(planID int) ([]BudgetPlanItem, error)
	ReplaceItems(planID int, items []BudgetPlanItemInput) error
	Activate(planID int) error
	// SyncToBudgets upserts one row into the legacy budgets table per plan
	// item, and soft-deletes rows this same plan created for posts that have
	// since been removed. It lives here rather than on BudgetRepository
	// because that interface has no upsert and widening it would ripple
	// through the existing budget handlers.
	SyncToBudgets(userID, planID int, items []BudgetPlanItem) error
}
