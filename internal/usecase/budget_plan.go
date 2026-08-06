package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/ml"
)

var (
	// ErrUnbalanced means income is left over. This is the zero-based
	// budgeting rule itself: every rupiah must be given a job.
	ErrUnbalanced = errors.New("plan is not balanced")
	// ErrOverAllocated means the buckets total more than the money available.
	ErrOverAllocated = errors.New("plan exceeds available income")
	// ErrProfileIncomplete means monthly_income is missing or not positive.
	ErrProfileIncomplete = errors.New("financial profile incomplete")
)

type BudgetPlanUseCase struct {
	planRepo    domain.BudgetPlanRepository
	txRepo      domain.TransactionRepository
	profileRepo domain.FinancialProfileRepository
	mlClient    *ml.Client
	gemini      *GeminiClient
}

func NewBudgetPlanUseCase(
	planRepo domain.BudgetPlanRepository,
	txRepo domain.TransactionRepository,
	profileRepo domain.FinancialProfileRepository,
	mlClient *ml.Client,
	gemini *GeminiClient,
) *BudgetPlanUseCase {
	return &BudgetPlanUseCase{
		planRepo:    planRepo,
		txRepo:      txRepo,
		profileRepo: profileRepo,
		mlClient:    mlClient,
		gemini:      gemini,
	}
}

// extraIncome is actual income booked this period beyond what the profile
// promised. A mid-month bonus shows up here and immediately makes the plan
// unbalanced again, which is exactly what ZBB requires.
func (uc *BudgetPlanUseCase) extraIncome(userID, year, month int, baseIncome int64) int64 {
	actual, err := uc.txRepo.GetIncomeByPeriod(userID, year, month)
	if err != nil {
		log.Printf("budget_plan: GetIncomeByPeriod userID=%d: %v", userID, err)
		return 0
	}
	extra := int64(actual) - baseIncome
	if extra < 0 {
		return 0
	}
	return extra
}

func (uc *BudgetPlanUseCase) buildResponse(plan *domain.BudgetPlan) (*domain.BudgetPlanResponse, error) {
	items, err := uc.planRepo.GetItems(plan.ID)
	if err != nil {
		return nil, err
	}

	var allocated int64
	for _, it := range items {
		allocated += it.Amount
	}

	extra := uc.extraIncome(plan.UserID, plan.Year, plan.Month, plan.BaseIncome)
	available := plan.BaseIncome + extra

	return &domain.BudgetPlanResponse{
		ID:             plan.ID,
		Month:          plan.Month,
		Year:           plan.Year,
		Status:         plan.Status,
		BaseIncome:     plan.BaseIncome,
		ExtraIncome:    extra,
		TotalAvailable: available,
		Allocated:      allocated,
		Unallocated:    available - allocated,
		IsBalanced:     available == allocated,
		Items:          items,
	}, nil
}

func (uc *BudgetPlanUseCase) Get(userID, year, month int) (*domain.BudgetPlanResponse, error) {
	plan, err := uc.planRepo.GetByPeriod(userID, year, month)
	if err != nil {
		return nil, err
	}
	return uc.buildResponse(plan)
}

func (uc *BudgetPlanUseCase) Create(userID, year, month int) (*domain.BudgetPlanResponse, error) {
	profile, err := uc.profileRepo.GetByUserID(userID)
	if err != nil || profile == nil {
		return nil, ErrProfileIncomplete
	}
	if profile.MonthlyIncome <= 0 {
		return nil, ErrProfileIncomplete
	}

	plan, err := uc.planRepo.Create(userID, year, month, int64(profile.MonthlyIncome))
	if err != nil {
		log.Printf("budget_plan: Create userID=%d %d-%d: %v", userID, year, month, err)
		return nil, err
	}
	return uc.buildResponse(plan)
}

var validKinds = map[string]bool{"NEEDS": true, "WANTS": true, "SAVINGS": true, "DEBT": true}

func (uc *BudgetPlanUseCase) ReplaceItems(userID, planID int, items []domain.BudgetPlanItemInput) (*domain.BudgetPlanResponse, error) {
	plan, err := uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	for i := range items {
		if items[i].Category == "" {
			return nil, errors.New("kategori tidak boleh kosong")
		}
		if seen[items[i].Category] {
			return nil, fmt.Errorf("kategori %q muncul lebih dari sekali", items[i].Category)
		}
		seen[items[i].Category] = true
		if items[i].Amount < 0 {
			return nil, errors.New("nominal alokasi tidak boleh negatif")
		}
		if !validKinds[items[i].Kind] {
			return nil, fmt.Errorf("jenis pos %q tidak dikenali", items[i].Kind)
		}
		if items[i].Source != "AI" {
			items[i].Source = "MANUAL"
		}
	}

	if err := uc.planRepo.ReplaceItems(plan.ID, items); err != nil {
		log.Printf("budget_plan: ReplaceItems planID=%d: %v", plan.ID, err)
		return nil, err
	}
	return uc.buildResponse(plan)
}

// Activate is where the zero-based budgeting rule is enforced. Everything
// else in this use case is bookkeeping; this is the feature.
func (uc *BudgetPlanUseCase) Activate(userID, planID int) error {
	plan, err := uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return err
	}

	resp, err := uc.buildResponse(plan)
	if err != nil {
		return err
	}

	if resp.Unallocated > 0 {
		return fmt.Errorf("%w: %d", ErrUnbalanced, resp.Unallocated)
	}
	if resp.Unallocated < 0 {
		return fmt.Errorf("%w: %d", ErrOverAllocated, -resp.Unallocated)
	}

	if err := uc.planRepo.Activate(plan.ID); err != nil {
		log.Printf("budget_plan: Activate planID=%d: %v", plan.ID, err)
		return err
	}
	if err := uc.planRepo.SyncToBudgets(userID, plan.ID, resp.Items); err != nil {
		log.Printf("budget_plan: SyncToBudgets planID=%d: %v", plan.ID, err)
		return err
	}
	return nil
}

// Suggest asks the ML service for the numbers, then asks Gemini for prose.
// It saves nothing: the user must still press save, which is what keeps this
// zero-based budgeting rather than accept-the-robot budgeting.
func (uc *BudgetPlanUseCase) Suggest(ctx context.Context, userID, planID int) (*domain.SuggestResponse, error) {
	plan, err := uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return nil, err
	}

	txs, _, err := uc.txRepo.GetByUserID(userID, 0, 0, "", "")
	if err != nil {
		return nil, err
	}
	mlTxs := make([]ml.Transaction, 0, len(txs))
	for _, t := range txs {
		mlTxs = append(mlTxs, ml.Transaction{
			Date:     t.Date.UTC().Format("2006-01-02"),
			Amount:   t.Amount,
			Type:     t.Type,
			Category: t.Category,
		})
	}

	extra := uc.extraIncome(userID, plan.Year, plan.Month, plan.BaseIncome)
	available := plan.BaseIncome + extra

	var fixed float64
	if profile, perr := uc.profileRepo.GetByUserID(userID); perr == nil && profile != nil {
		fixed = profile.FixedExpenses
	}

	suggestion, err := uc.mlClient.ZBBSuggest(ml.ZBBSuggestRequest{
		Transactions:  mlTxs,
		Income:        float64(available),
		FixedExpenses: fixed,
	})
	if err != nil {
		log.Printf("budget_plan: ZBBSuggest userID=%d: %v", userID, err)
		return nil, ErrMLUnavailable
	}

	items := make([]domain.SuggestedItem, 0, len(suggestion.Items))
	for _, it := range suggestion.Items {
		items = append(items, domain.SuggestedItem{
			Category:  it.Category,
			Kind:      it.Kind,
			Amount:    it.Amount,
			Rationale: it.Rationale,
		})
	}

	return &domain.SuggestResponse{
		Items:     items,
		Total:     suggestion.Total,
		Method:    suggestion.Method,
		Narrative: uc.narrate(ctx, items, available, suggestion.Method),
	}, nil
}

// narrate is best-effort. If Gemini is unavailable the caller still gets a
// usable plan, because a demo must not fail on a flaky network.
func (uc *BudgetPlanUseCase) narrate(ctx context.Context, items []domain.SuggestedItem, available int64, method string) string {
	if uc.gemini == nil {
		return ""
	}

	lines := ""
	for _, it := range items {
		lines += fmt.Sprintf("- %s (%s): Rp %d — %s\n", it.Category, it.Kind, it.Amount, it.Rationale)
	}

	prompt := fmt.Sprintf(`Berikut rencana alokasi bulanan seorang pengguna aplikasi keuangan pribadi.
Total dana tersedia: Rp %d. Metode perhitungan: %s.

%s
Tulis penjelasan singkat 2-3 kalimat dalam Bahasa Indonesia yang menjelaskan
mengapa pembagian ini masuk akal. JANGAN mengubah, menghitung ulang, atau
menyebut angka selain yang tertera di atas.`, available, method, lines)

	text, err := uc.gemini.Call(ctx, prompt)
	if err != nil {
		log.Printf("budget_plan: gemini narration unavailable: %v", err)
		return ""
	}
	return text
}
