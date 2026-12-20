package domain

import "time"

// BudgetPlan is one month's zero-based allocation plan for one user.
type BudgetPlan struct {
	ID         int    `json:"id"`
	UserID     int    `json:"user_id"`
	Month      int    `json:"month"`
	Year       int    `json:"year"`
	BaseIncome int64  `json:"base_income"`
	Status     string `json:"status"`
	// AppliedAt is when this plan's items were last written to the budgets
	// table. An ACTIVE plan with a nil AppliedAt is waiting for its month.
	AppliedAt *time.Time `json:"applied_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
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
	// Spent is the category's EXPENSE total in the plan's month. Read-only,
	// filled in responses: SAVINGS and DEBT items show it as progress.
	Spent int64 `json:"spent"`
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
	AppliedAt      *time.Time       `json:"applied_at"`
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
	// Create returns ErrConflict when the user already has a plan for that
	// month, including when a concurrent request created it first.
	Create(userID, year, month int, baseIncome int64) (*BudgetPlan, error)
	GetItems(planID int) ([]BudgetPlanItem, error)
	// ReplaceItems swaps the whole item set and returns the plan to DRAFT.
	// The budgets table keeps the last activated allocation until the plan
	// is activated again.
	ReplaceItems(planID int, items []BudgetPlanItemInput) error
	// Activate marks the plan ACTIVE and, when apply is true, writes its
	// items to the budgets table in the same transaction. It returns
	// ErrConflict if the plan was modified after expectedUpdatedAt, so the
	// item set written is always the one the caller validated.
	Activate(planID int, expectedUpdatedAt time.Time, apply bool) error
	// ListDue returns the ids of ACTIVE plans for year/month that have not
	// been written to the budgets table yet.
	ListDue(year, month int) ([]int, error)
	// Apply writes an ACTIVE, not-yet-applied plan to the budgets table.
	// It is a no-op when the plan is no longer ACTIVE or was already applied,
	// so concurrent callers cannot apply twice.
	Apply(planID int) error
}
