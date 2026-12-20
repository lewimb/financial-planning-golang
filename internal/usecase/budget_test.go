package usecase

import (
	"errors"
	"testing"

	"github.com/financial-planning/internal/domain"
)

// fakeBudgetStore holds one budget. Only GetByID, Update and Delete are
// exercised; the embedded interface panics on anything else.
type fakeBudgetStore struct {
	domain.BudgetRepository
	budget  *domain.Budget
	updated bool
	deleted bool
}

func (f *fakeBudgetStore) GetByID(userID, id int) (*domain.Budget, error) {
	if f.budget == nil || f.budget.ID != id || f.budget.UserID != userID {
		return nil, domain.ErrNotFound
	}
	b := *f.budget
	return &b, nil
}

// Update mirrors the repository's NULLIF rule: zero or empty means unchanged.
func (f *fakeBudgetStore) Update(userID, id, limitAmount, alertThreshold int, category string) (*domain.Budget, error) {
	f.updated = true
	b := *f.budget
	if limitAmount != 0 {
		b.LimitAmount = limitAmount
	}
	if alertThreshold != 0 {
		b.AlertThreshold = alertThreshold
	}
	if category != "" {
		b.Category = category
	}
	return &b, nil
}

func (f *fakeBudgetStore) Delete(userID, id int) error {
	f.deleted = true
	return nil
}

func planBudget() *domain.Budget {
	return &domain.Budget{ID: 5, UserID: 7, Category: "Makanan", Period: "MONTHLY",
		LimitAmount: 1_500_000, AlertThreshold: 80, BudgetPlanID: ptr(3)}
}

func TestUpdateRefusesAmountChangeOnPlanBudget(t *testing.T) {
	repo := &fakeBudgetStore{budget: planBudget()}
	if _, err := NewBudgetUseCase(repo).Update(7, 5, 2_000_000, 0, ""); !errors.Is(err, ErrPlanManaged) {
		t.Fatalf("want ErrPlanManaged, got %v", err)
	}
	if repo.updated {
		t.Error("a refused update must not write")
	}
}

func TestUpdateRefusesCategoryChangeOnPlanBudget(t *testing.T) {
	repo := &fakeBudgetStore{budget: planBudget()}
	if _, err := NewBudgetUseCase(repo).Update(7, 5, 0, 0, "Hiburan"); !errors.Is(err, ErrPlanManaged) {
		t.Fatalf("want ErrPlanManaged, got %v", err)
	}
	if repo.updated {
		t.Error("a refused update must not write")
	}
}

// The edit form sends every field. Resending the current amount and category
// (in any case) is not a change, so the threshold change goes through.
func TestUpdateAllowsThresholdOnPlanBudgetWithUnchangedFields(t *testing.T) {
	repo := &fakeBudgetStore{budget: planBudget()}
	b, err := NewBudgetUseCase(repo).Update(7, 5, 1_500_000, 90, "makanan")
	if err != nil {
		t.Fatalf("threshold change: %v", err)
	}
	if b.AlertThreshold != 90 || b.LimitAmount != 1_500_000 {
		t.Errorf("got %+v, want threshold 90 and the plan's limit", b)
	}
}

func TestUpdateHandMadeBudgetIsUnrestricted(t *testing.T) {
	handMade := planBudget()
	handMade.BudgetPlanID = nil
	repo := &fakeBudgetStore{budget: handMade}
	b, err := NewBudgetUseCase(repo).Update(7, 5, 2_000_000, 0, "Hiburan")
	if err != nil {
		t.Fatalf("hand-made update: %v", err)
	}
	if b.LimitAmount != 2_000_000 || b.Category != "Hiburan" {
		t.Errorf("got %+v", b)
	}
}

func TestDeleteRefusesPlanBudget(t *testing.T) {
	repo := &fakeBudgetStore{budget: planBudget()}
	if err := NewBudgetUseCase(repo).Delete(7, 5); !errors.Is(err, ErrPlanManaged) {
		t.Fatalf("want ErrPlanManaged, got %v", err)
	}
	if repo.deleted {
		t.Error("a refused delete must not write")
	}
}

func TestDeleteOfMissingBudgetIsNotFound(t *testing.T) {
	repo := &fakeBudgetStore{budget: planBudget()}
	if err := NewBudgetUseCase(repo).Delete(8, 5); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another user's budget: want ErrNotFound, got %v", err)
	}
}
