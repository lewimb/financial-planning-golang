package handler

import (
	"testing"

	"github.com/financial-planning/internal/domain"
)

// A budget the plan owns is changed through the plan. The refusal is a 409
// with a reason the front end can branch on, not a 500.
func TestBudgetWritesOnPlanBudgetAre409PlanManaged(t *testing.T) {
	planID := 3
	repo := &fakeBudgetRepo{budgets: []domain.Budget{
		{ID: 3, UserID: 7, Category: "Makanan", Period: "MONTHLY", LimitAmount: 100, AlertThreshold: 80, BudgetPlanID: &planID},
	}}

	status, got := call(t, "PUT", "/budgets/3", `{"limit_amount":9}`, budgetRoutes(repo))
	if status != 409 || got["reason"] != "plan_managed" {
		t.Errorf("update: want 409 plan_managed, got %d %v", status, got)
	}

	status, got = call(t, "DELETE", "/budgets/3", "", budgetRoutes(repo))
	if status != 409 || got["reason"] != "plan_managed" {
		t.Errorf("delete: want 409 plan_managed, got %d %v", status, got)
	}
}
