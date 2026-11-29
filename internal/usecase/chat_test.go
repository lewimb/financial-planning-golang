package usecase

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

// fakeChatModel streams its chunks, then returns err.
type fakeChatModel struct {
	chunks []string
	err    error
}

func (f *fakeChatModel) Call(ctx context.Context, prompt string) (string, error) {
	return strings.Join(f.chunks, ""), f.err
}

func (f *fakeChatModel) StreamCall(ctx context.Context, prompt string, onChunk func(string)) error {
	for _, c := range f.chunks {
		onChunk(c)
	}
	return f.err
}

type savedChat struct {
	userID             int
	question, response string
}

type fakeChatLogs struct {
	saved []savedChat
}

func (f *fakeChatLogs) Save(userID int, question, response string) error {
	f.saved = append(f.saved, savedChat{userID, question, response})
	return nil
}
func (f *fakeChatLogs) GetByUserID(userID int) ([]domain.AiLog, error) { return nil, nil }
func (f *fakeChatLogs) DeleteByUserID(userID int) error                { return nil }

func newStreamingChatUC(model *fakeChatModel, logs *fakeChatLogs) *ChatUseCase {
	uc := newChatUC(&fakeChatTx{}, &fakeChatBudgets{}, &fakeChatGoals{}, nil)
	uc.gemini = model
	uc.logRepo = logs
	return uc
}

// The AI coach sends every message through /chat/stream and rebuilds the
// conversation from /chat/history on load. A streamed reply that is not
// saved disappears the next time the page opens.
func TestAskStreamSavesTheCompletedReply(t *testing.T) {
	logs := &fakeChatLogs{}
	uc := newStreamingChatUC(&fakeChatModel{chunks: []string{"Pengeluaran terbesar ", "kamu adalah ", "Food."}}, logs)

	var streamed []string
	err := uc.AskStream(context.Background(), 7, "Apa pengeluaran terbesar saya?", func(c string) {
		streamed = append(streamed, c)
	})
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}

	wantSaved := []savedChat{{7, "Apa pengeluaran terbesar saya?", "Pengeluaran terbesar kamu adalah Food."}}
	if !reflect.DeepEqual(logs.saved, wantSaved) {
		t.Errorf("saved %+v, want %+v", logs.saved, wantSaved)
	}
	wantStreamed := []string{"Pengeluaran terbesar ", "kamu adalah ", "Food."}
	if !reflect.DeepEqual(streamed, wantStreamed) {
		t.Errorf("client got chunks %q, want each chunk as it arrives %q", streamed, wantStreamed)
	}
}

// Ask saves nothing when Gemini fails, and history must not show a
// half-written or blank answer as if it were complete.
func TestAskStreamSavesNothingWithoutACompleteReply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		model   *fakeChatModel
		wantErr error
	}{
		{"stream fails after a partial reply", &fakeChatModel{chunks: []string{"Pengeluaran "}, err: ErrChatOverloaded}, ErrChatOverloaded},
		{"stream ends without any text", &fakeChatModel{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := &fakeChatLogs{}
			err := newStreamingChatUC(tc.model, logs).AskStream(context.Background(), 7, "hi", func(string) {})
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
			if len(logs.saved) != 0 {
				t.Errorf("saved %+v, want nothing", logs.saved)
			}
		})
	}
}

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
