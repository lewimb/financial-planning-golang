package usecase

import (
	"log"
	"time"

	"github.com/financial-planning/internal/domain"
)

type DashboardUseCase struct {
	txRepo     domain.TransactionRepository
	budgetRepo domain.BudgetRepository
	goalRepo   domain.GoalRepository
}

func NewDashboardUseCase(
	txRepo domain.TransactionRepository,
	budgetRepo domain.BudgetRepository,
	goalRepo domain.GoalRepository,
) *DashboardUseCase {
	return &DashboardUseCase{txRepo: txRepo, budgetRepo: budgetRepo, goalRepo: goalRepo}
}

func (uc *DashboardUseCase) Get(userID int) (*domain.DashboardResponse, error) {
	now := time.Now()

	income, err := uc.txRepo.GetMonthlyIncome(userID)
	if err != nil {
		log.Printf("dashboard: GetMonthlyIncome userID=%d: %v", userID, err)
		return nil, err
	}

	expense, err := uc.txRepo.GetMonthlyExpenses(userID)
	if err != nil {
		log.Printf("dashboard: GetMonthlyExpenses userID=%d: %v", userID, err)
		return nil, err
	}

	netSavings, err := uc.txRepo.GetNetSavings(userID)
	if err != nil {
		log.Printf("dashboard: GetNetSavings userID=%d: %v", userID, err)
		return nil, err
	}

	budgetUsage, err := uc.budgetRepo.GetUsage(userID, int(now.Month()), now.Year())
	if err != nil {
		log.Printf("dashboard: GetBudgetUsage userID=%d: %v", userID, err)
		return nil, err
	}

	budgetSummary := domain.BudgetStatusSummary{Total: len(budgetUsage)}
	for _, b := range budgetUsage {
		switch b.Status {
		case "SAFE":
			budgetSummary.Safe++
		case "WARNING":
			budgetSummary.Warning++
		case "EXCEEDED":
			budgetSummary.Exceeded++
		}
	}

	activeGoals, err := uc.goalRepo.GetAll(userID, true)
	if err != nil {
		log.Printf("dashboard: GetGoals userID=%d: %v", userID, err)
		return nil, err
	}

	total, err := uc.goalRepo.CountActive(userID)
	if err != nil {
		log.Printf("dashboard: CountActiveGoals userID=%d: %v", userID, err)
		return nil, err
	}

	completed := 0
	for _, g := range activeGoals {
		if g.Status == "COMPLETED" {
			completed++
		}
	}

	health := computeFinancialHealth(income, expense, budgetUsage, activeGoals)

	hasAnomalies := false
	for _, b := range budgetUsage {
		if b.Status == "EXCEEDED" {
			hasAnomalies = true
			break
		}
	}

	return &domain.DashboardResponse{
		MonthlyIncome:  income,
		MonthlyExpense: expense,
		NetSavings:     netSavings,
		BudgetSummary:  budgetSummary,
		GoalSummary: domain.GoalProgressSummary{
			Total:     total,
			Active:    total - completed,
			Completed: completed,
		},
		ActiveGoals:     activeGoals,
		FinancialHealth: health,
		HasAnomalies:    hasAnomalies,
	}, nil
}

func computeFinancialHealth(monthlyIncome, monthlyExpense float64, budgetUsage []domain.BudgetUsage, activeGoals []domain.GoalResponse) domain.FinancialHealth {
	c := computeHealthComponents(monthlyIncome, monthlyExpense, budgetUsage, activeGoals)

	var label string
	switch {
	case c.Score >= 80:
		label = "Excellent"
	case c.Score >= 60:
		label = "Good"
	case c.Score >= 40:
		label = "Fair"
	default:
		label = "Needs Attention"
	}

	return domain.FinancialHealth{
		Score:           c.Score,
		SavingsRate:     c.SavingsRate,
		BudgetAdherence: c.BudgetAdherence,
		GoalProgress:    c.GoalProgress,
		Label:           label,
	}
}
