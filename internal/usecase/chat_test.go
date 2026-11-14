package usecase

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

type fakeChatTx struct {
	domain.TransactionRepository
	cats    []domain.CategoryBreakdownItem
	catsErr error
}

func (f *fakeChatTx) GetMonthlyIncome(userID int) (float64, error)   { return 8_000_000, nil }
func (f *fakeChatTx) GetMonthlyExpenses(userID int) (float64, error) { return 250_000, nil }
func (f *fakeChatTx) GetNetSavings(userID int) (float64, error)      { return 7_750_000, nil }
func (f *fakeChatTx) GetCategoryBreakdownDetailed(userID, month, year int) ([]domain.CategoryBreakdownItem, error) {
	return f.cats, f.catsErr
}

type fakeChatBudgets struct {
	domain.BudgetRepository
	usage []domain.BudgetUsage
}

func (f *fakeChatBudgets) GetUsage(userID, month, year int) ([]domain.BudgetUsage, error) {
	return f.usage, nil
}

type fakeChatGoals struct {
	domain.GoalRepository
	goals []domain.GoalResponse
}

func (f *fakeChatGoals) GetAll(userID int, active bool) ([]domain.GoalResponse, error) {
	return f.goals, nil
}

func newChatUC(tx *fakeChatTx, budgets *fakeChatBudgets, goals *fakeChatGoals, profile *domain.FinancialProfileResponse) *ChatUseCase {
	uc := NewChatUseCase(tx, budgets, goals, nil, &fakeProfileRepo{profile: profile}, nil)
	uc.now = func() time.Time { return time.Date(2026, 11, 14, 9, 0, 0, 0, time.Local) }
	return uc
}

// The reported case: all spending is Food, the profile declares fixed
// expenses, and the model concluded fixed expenses were the biggest
// category because it never saw a category.
func TestChatPromptCarriesWhereTheMoneyWent(t *testing.T) {
	tx := &fakeChatTx{cats: []domain.CategoryBreakdownItem{
		{Category: "Food", Label: "Food", Total: 250_000, Percentage: 100, TransactionCount: 2},
	}}
	budgets := &fakeChatBudgets{usage: []domain.BudgetUsage{
		{Category: "Food", Period: "MONTHLY", Used: 250_000, Limit: 1_000_000, Percentage: 25, Status: "SAFE"},
	}}
	goals := &fakeChatGoals{goals: []domain.GoalResponse{
		{Name: "Laptop", CurrentAmount: 1_000_000, TargetAmount: 10_000_000, Deadline: time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC), Status: "ONGOING"},
	}}
	profile := &domain.FinancialProfileResponse{MonthlyIncome: 8_000_000, FixedExpenses: 3_000_000, EmploymentStatus: "employed"}

	p := newChatUC(tx, budgets, goals, profile).buildPrompt(7, "Apa kategori pengeluaran terbesar saya?")

	for _, want := range []string{
		"- Food: Rp 250.000 (100.0%, 2 transactions)",
		"- Food (monthly): Rp 250.000 used of Rp 1.000.000 (25%), SAFE",
		"- Laptop: Rp 1.000.000 of Rp 10.000.000 saved (10%), due 1 Mar 2027, ONGOING",
		`"Fixed Expenses" is a self-reported monthly total, not a spending category`,
		"- Spending this month: Rp 250.000",
		"Recorded transactions, November 2026:",
		"say so instead of guessing",
		"User question: Apa kategori pengeluaran terbesar saya?",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q\n--- prompt ---\n%s", want, p)
		}
	}
}

func TestChatPromptSurvivesAFailedLookup(t *testing.T) {
	tx := &fakeChatTx{catsErr: errors.New("connection reset")}
	p := newChatUC(tx, &fakeChatBudgets{}, &fakeChatGoals{}, nil).buildPrompt(7, "hi")

	if strings.Contains(p, "Spending by category") {
		t.Error("a failed category lookup must drop that section, not print an empty one")
	}
	for _, want := range []string{"- Income this month: Rp 8.000.000", "Budgets: none set.", "Active goals: none.", "User question: hi"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
	if strings.Contains(p, "User Financial Profile") {
		t.Error("no profile: the profile section must be absent")
	}
}

func TestChatPromptCapsLongLists(t *testing.T) {
	var cats []domain.CategoryBreakdownItem
	for i := 0; i < maxPromptRows+5; i++ {
		cats = append(cats, domain.CategoryBreakdownItem{Category: "c" + string(rune('a'+i)), Total: 1})
	}
	p := newChatUC(&fakeChatTx{cats: cats}, &fakeChatBudgets{}, &fakeChatGoals{}, nil).buildPrompt(7, "x")
	if !strings.Contains(p, "- ...and 5 more categories") {
		t.Errorf("long category list was not capped:\n%s", p)
	}
}
