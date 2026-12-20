package usecase

import (
	"errors"
	"log"
	"strings"

	"github.com/financial-planning/internal/domain"
)

type BudgetUseCase struct {
	repo domain.BudgetRepository
}

// ErrPlanManaged refuses a change to a budget a plan owns: its amount and
// category come from the plan, and a direct edit would be overwritten by the
// next sync. The handler answers it with 409 and reason "plan_managed".
var ErrPlanManaged = errors.New("budget is managed by a budget plan")

func NewBudgetUseCase(repo domain.BudgetRepository) *BudgetUseCase {
	return &BudgetUseCase{repo: repo}
}

func (uc *BudgetUseCase) GetBudgets(userID int, category, month, year string) ([]domain.Budget, error) {
	budgets, err := uc.repo.GetAll(userID, category, month, year)
	if err != nil {
		log.Printf("budget: GetBudgets userID=%d: %v", userID, err)
	}
	return budgets, err
}

func (uc *BudgetUseCase) GetByID(userID, id int) (*domain.Budget, error) {
	b, err := uc.repo.GetByID(userID, id)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		log.Printf("budget: GetByID userID=%d id=%d: %v", userID, id, err)
	}
	return b, err
}

func (uc *BudgetUseCase) GetUsage(userID, month, year int) ([]domain.BudgetUsage, error) {
	usage, err := uc.repo.GetUsage(userID, month, year)
	if err != nil {
		log.Printf("budget: GetUsage userID=%d month=%d year=%d: %v", userID, month, year, err)
	}
	return usage, err
}

func (uc *BudgetUseCase) Create(userID int, req domain.CreateBudgetRequest) (*domain.Budget, error) {
	if req.Category == "" {
		return nil, invalidInput("category is required")
	}
	if req.Period != "MONTHLY" && req.Period != "YEARLY" {
		return nil, invalidInput("invalid period")
	}
	if req.LimitAmount <= 0 {
		return nil, invalidInput("limit must be greater than 0")
	}
	if req.Period == "MONTHLY" {
		// Monthly budgets recur every month — no fixed month/year is stored,
		// so any client-supplied month/year is ignored rather than validated.
		req.Month = nil
		req.Year = nil
	} else {
		// Yearly budgets are scoped to one calendar year.
		req.Month = nil
		if req.Year == nil || *req.Year == 0 {
			return nil, invalidInput("year is required for yearly budget")
		}
	}
	if req.AlertThreshold == 0 {
		req.AlertThreshold = 80
	}
	b, err := uc.repo.Create(userID, req)
	if err != nil {
		if !errors.Is(err, domain.ErrConflict) {
			log.Printf("budget: Create userID=%d category=%s: %v", userID, req.Category, err)
		}
		return nil, err
	}
	return b, nil
}

// Update refuses a new amount or category on a plan-owned budget. The edit
// form sends every field, so resending the current values is not a change:
// only the alert threshold, which no sync writes, stays editable there.
func (uc *BudgetUseCase) Update(userID, id, limitAmount, alertThreshold int, category string) (*domain.Budget, error) {
	current, err := uc.repo.GetByID(userID, id)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Printf("budget: Update GetByID userID=%d id=%d: %v", userID, id, err)
		}
		return nil, err
	}
	if current.BudgetPlanID != nil {
		newAmount := limitAmount != 0 && limitAmount != current.LimitAmount
		newCategory := category != "" && !strings.EqualFold(category, current.Category)
		if newAmount || newCategory {
			return nil, ErrPlanManaged
		}
	}

	resp, err := uc.repo.Update(userID, id, limitAmount, alertThreshold, category)
	if err != nil {
		log.Printf("budget: Update userID=%d id=%d: %v", userID, id, err)
	}
	return resp, err
}

// Delete refuses a plan-owned budget: the next sync would bring it back.
// Removing its category from the plan is what removes it.
func (uc *BudgetUseCase) Delete(userID, id int) error {
	current, err := uc.repo.GetByID(userID, id)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Printf("budget: Delete GetByID userID=%d id=%d: %v", userID, id, err)
		}
		return err
	}
	if current.BudgetPlanID != nil {
		return ErrPlanManaged
	}

	if err := uc.repo.Delete(userID, id); err != nil {
		log.Printf("budget: Delete userID=%d id=%d: %v", userID, id, err)
		return err
	}
	return nil
}
