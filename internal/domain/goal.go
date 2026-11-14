package domain

import (
	"errors"
	"time"
)

// ErrInsufficientSavings means a contribution would commit more to goals
// than the user's net savings.
var ErrInsufficientSavings = errors.New("contribution exceeds available savings")

type GoalResponse struct {
	Id            int       `json:"id"`
	Name          string    `json:"name"`
	TargetAmount  int       `json:"target_amount"`
	CurrentAmount int       `json:"current_amount"`
	Status        string    `json:"status"`
	Deadline      time.Time `json:"deadline"`
	Description   string    `json:"description"`
	CreatedAt     time.Time `json:"created_at"`
}

type CreateGoalRequest struct {
	Name         string    `json:"name"`
	TargetAmount int       `json:"target_amount"`
	Description  string    `json:"description"`
	Deadline     time.Time `json:"deadline"`
}

// AddContributionRequest is the body of POST /goals/:id/contributions.
// Amount is added to the goal, not stored as its new total.
type AddContributionRequest struct {
	Amount int `json:"amount"`
}

type GoalContributionRequest struct {
	GoalId       int `json:"goal_id"`
	Contribution int `json:"contribution"`
}

type GoalOverviewResponse struct {
	TotalGoals         int            `json:"total_goals"`
	Savings            int            `json:"savings"`
	Goals              []GoalResponse `json:"goals"`
	CompletedThisYear  int            `json:"completed_this_year"`
}

type GoalRepository interface {
	GetAll(userID int, active bool) ([]GoalResponse, error)
	GetByID(id, userID int) (*GoalResponse, error)
	GetSavingsTotal(userID int) (float64, error)
	CountActive(userID int) (int, error)
	CountCompletedThisYear(userID int) (int, error)
	GetUpcomingMilestones(userID int) ([]GoalResponse, error)
	// Create returns the new goal's id, or ErrConflict when an unexpired goal
	// with the same name exists.
	Create(userID int, req CreateGoalRequest) (int, error)
	Update(id, userID int, req CreateGoalRequest) error
	Delete(id, userID int) error
	// Contribute sets current_amount to amount. Deprecated: two clients can
	// overwrite each other's total; use AddContribution.
	Contribute(id, userID, amount int) error
	// AddContribution adds amount to current_amount, provided all the user's
	// goals together stay within netSavings; otherwise ErrInsufficientSavings.
	// Concurrent calls add up and cannot jointly exceed netSavings.
	AddContribution(id, userID, amount int, netSavings float64) error
}
