package usecase

import (
	"math"

	"github.com/financial-planning/internal/domain"
)

// HealthComponents is the single source of truth for the financial health
// score. It is shared by DashboardUseCase.Get and InsightsUseCase.GetFinancialHealth
// so the two endpoints can no longer compute different scores for the same user.
type HealthComponents struct {
	Score           float64 // 0-100
	SavingsRate     float64 // 0-100, current-month (income-expense)/income
	BudgetAdherence float64 // 0-100, share of current budgets not EXCEEDED (WARNING still counts as adherent)
	GoalProgress    float64 // 0-100, average progress across active goals
}

// computeHealthComponents scores savings rate against a 20%-of-income target
// (capped at 40 of the available 100 points), budget adherence (30 points),
// and goal progress (30 points).
func computeHealthComponents(monthlyIncome, monthlyExpense float64, budgetUsage []domain.BudgetUsage, activeGoals []domain.GoalResponse) HealthComponents {
	var savingsRate float64
	if monthlyIncome > 0 {
		savingsRate = (monthlyIncome - monthlyExpense) / monthlyIncome * 100
		if savingsRate > 100 {
			savingsRate = 100
		}
		if savingsRate < 0 {
			savingsRate = 0
		}
	}

	budgetAdherence := 100.0
	if len(budgetUsage) > 0 {
		adherent := 0
		for _, u := range budgetUsage {
			if u.Status != "EXCEEDED" {
				adherent++
			}
		}
		budgetAdherence = float64(adherent) / float64(len(budgetUsage)) * 100
	}

	goalProgress := 100.0
	if len(activeGoals) > 0 {
		var total float64
		for _, g := range activeGoals {
			if g.TargetAmount > 0 {
				pct := float64(g.CurrentAmount) / float64(g.TargetAmount) * 100
				if pct > 100 {
					pct = 100
				}
				total += pct
			}
		}
		goalProgress = total / float64(len(activeGoals))
	}

	savingsScore := math.Min(savingsRate/20*40, 40)
	budgetScore := budgetAdherence / 100 * 30
	goalScore := goalProgress / 100 * 30
	score := math.Round(savingsScore + budgetScore + goalScore)

	return HealthComponents{
		Score:           score,
		SavingsRate:     savingsRate,
		BudgetAdherence: budgetAdherence,
		GoalProgress:    goalProgress,
	}
}
