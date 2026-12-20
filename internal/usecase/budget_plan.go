package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"
	"unicode/utf8"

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

// maxPlanItemAmount is the largest allocation a single post may hold. Plan
// amounts are BIGINT, but they are copied into budgets.limit_amount, which
// is INTEGER; anything larger would fail the sync rather than be stored.
const maxPlanItemAmount = math.MaxInt32

// maxCategoryLen matches budget_plan_items.category VARCHAR(50), which
// counts characters, not bytes.
const maxCategoryLen = 50

type BudgetPlanUseCase struct {
	planRepo    domain.BudgetPlanRepository
	txRepo      domain.TransactionRepository
	profileRepo domain.FinancialProfileRepository
	mlClient    *ml.Client
	gemini      *GeminiClient
	// now is the clock that decides which plan is "this month's". A field so
	// tests can pin it; production uses time.Now.
	now func() time.Time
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
		now:         time.Now,
	}
}

// isCurrentMonth reports whether plan is for the month the budgets table
// currently represents. MONTHLY budgets recur with no month of their own, so
// only this one plan may write to them.
func (uc *BudgetPlanUseCase) isCurrentMonth(plan *domain.BudgetPlan) bool {
	now := uc.now()
	return plan.Year == now.Year() && plan.Month == int(now.Month())
}

// extraIncome is actual income booked this period beyond what the profile
// promised. A mid-month bonus shows up here and immediately makes the plan
// unbalanced again, which is exactly what ZBB requires.
//
// A failed lookup is an error, not zero: guessing zero would let Activate
// pass a plan with money still unallocated.
func (uc *BudgetPlanUseCase) extraIncome(userID, year, month int, baseIncome int64) (int64, error) {
	actual, err := uc.txRepo.GetIncomeByPeriod(userID, year, month)
	if err != nil {
		log.Printf("budget_plan: GetIncomeByPeriod userID=%d: %v", userID, err)
		return 0, fmt.Errorf("budget plan: income for %d-%02d: %w", year, month, err)
	}
	extra := int64(actual) - baseIncome
	if extra < 0 {
		return 0, nil
	}
	return extra, nil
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

	extra, err := uc.extraIncome(plan.UserID, plan.Year, plan.Month, plan.BaseIncome)
	if err != nil {
		return nil, err
	}
	available := plan.BaseIncome + extra

	// What each category has had spent in the plan's month. SAVINGS and DEBT
	// are targets the plan page tracks itself, since they never become
	// budgets. Matched case-insensitively, like budgets match transactions.
	spending, err := uc.txRepo.GetCategoryBreakdownDetailed(plan.UserID, plan.Month, plan.Year)
	if err != nil {
		return nil, fmt.Errorf("budget plan: spending for %d-%02d: %w", plan.Year, plan.Month, err)
	}
	for i := range items {
		for _, s := range spending {
			if strings.EqualFold(s.Category, items[i].Category) {
				items[i].Spent += int64(math.Round(s.Total))
			}
		}
	}

	return &domain.BudgetPlanResponse{
		ID:             plan.ID,
		Month:          plan.Month,
		Year:           plan.Year,
		Status:         plan.Status,
		AppliedAt:      plan.AppliedAt,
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
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrProfileIncomplete
	}
	if err != nil {
		log.Printf("budget_plan: profile lookup userID=%d: %v", userID, err)
		return nil, err
	}
	if profile == nil || profile.MonthlyIncome <= 0 {
		return nil, ErrProfileIncomplete
	}

	plan, err := uc.planRepo.Create(userID, year, month, int64(profile.MonthlyIncome))
	if err != nil {
		if !errors.Is(err, domain.ErrConflict) {
			log.Printf("budget_plan: Create userID=%d %d-%d: %v", userID, year, month, err)
		}
		return nil, err
	}
	return uc.buildResponse(plan)
}

var validKinds = map[string]bool{"NEEDS": true, "WANTS": true, "SAVINGS": true, "DEBT": true}

// validateItems normalises items in place and rejects sets the database or
// the budget sync cannot hold. Duplicates are found case-insensitively
// because budgets are matched to transactions case-insensitively: 'Makanan'
// and 'makanan' would otherwise become two budgets counting the same spend.
func validateItems(items []domain.BudgetPlanItemInput) error {
	seen := map[string]bool{}
	for i := range items {
		items[i].Category = strings.TrimSpace(items[i].Category)
		cat := items[i].Category
		if cat == "" {
			return invalidInput("kategori tidak boleh kosong")
		}
		if utf8.RuneCountInString(cat) > maxCategoryLen {
			return invalidInput("nama kategori %q terlalu panjang (maksimal %d karakter)", cat, maxCategoryLen)
		}
		key := strings.ToLower(cat)
		if seen[key] {
			return invalidInput("kategori %q muncul lebih dari sekali", cat)
		}
		seen[key] = true
		if items[i].Amount < 0 {
			return invalidInput("nominal alokasi tidak boleh negatif")
		}
		if items[i].Amount > maxPlanItemAmount {
			return invalidInput("nominal alokasi %q melebihi batas Rp %d", cat, maxPlanItemAmount)
		}
		if !validKinds[items[i].Kind] {
			return invalidInput("jenis pos %q tidak dikenali", items[i].Kind)
		}
		if items[i].Source != "AI" {
			items[i].Source = "MANUAL"
		}
	}
	return nil
}

// ReplaceItems saves a new item set and returns the plan to DRAFT, even if it
// was ACTIVE: the new set has not been checked against the ZBB rule. The
// budgets table keeps the last activated allocation until Activate runs again.
func (uc *BudgetPlanUseCase) ReplaceItems(userID, planID int, items []domain.BudgetPlanItemInput) (*domain.BudgetPlanResponse, error) {
	plan, err := uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return nil, err
	}

	if err := validateItems(items); err != nil {
		return nil, err
	}

	if err := uc.planRepo.ReplaceItems(plan.ID, items); err != nil {
		log.Printf("budget_plan: ReplaceItems planID=%d: %v", plan.ID, err)
		return nil, err
	}

	// Re-read: status, applied_at and updated_at all changed.
	plan, err = uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return nil, err
	}
	return uc.buildResponse(plan)
}

// Activate is where the zero-based budgeting rule is enforced. Everything
// else in this use case is bookkeeping; this is the feature.
//
// Only the plan for the current month is written to budgets right away. A
// plan for a later month stays ACTIVE but unapplied until ApplyDuePlans runs
// in that month; a past month's plan never touches budgets, because doing so
// would overwrite the limits the current month is being measured against.
func (uc *BudgetPlanUseCase) Activate(userID, planID int) (*domain.BudgetPlanResponse, error) {
	plan, err := uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return nil, err
	}

	resp, err := uc.buildResponse(plan)
	if err != nil {
		return nil, err
	}

	if resp.Unallocated > 0 {
		return nil, fmt.Errorf("%w: %d", ErrUnbalanced, resp.Unallocated)
	}
	if resp.Unallocated < 0 {
		return nil, fmt.Errorf("%w: %d", ErrOverAllocated, -resp.Unallocated)
	}
	// Items saved before the amount cap existed could still exceed it.
	for _, it := range resp.Items {
		if it.Amount > maxPlanItemAmount {
			return nil, invalidInput("nominal alokasi %q melebihi batas Rp %d", it.Category, maxPlanItemAmount)
		}
	}

	// plan.UpdatedAt pins the item set validated above: if ReplaceItems runs
	// in between, the repository refuses with ErrConflict instead of
	// activating items nobody checked.
	if err := uc.planRepo.Activate(plan.ID, plan.UpdatedAt, uc.isCurrentMonth(plan)); err != nil {
		if !errors.Is(err, domain.ErrConflict) {
			log.Printf("budget_plan: Activate planID=%d: %v", plan.ID, err)
		}
		return nil, err
	}

	// Re-read: status, applied_at and updated_at all changed.
	plan, err = uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return nil, err
	}
	return uc.buildResponse(plan)
}

// ApplyDuePlans writes every ACTIVE plan for the current month that has not
// reached the budgets table yet — plans activated ahead of time. It is safe
// to run repeatedly and from several instances: Apply re-checks each plan
// under a row lock. One failing plan does not stop the others.
func (uc *BudgetPlanUseCase) ApplyDuePlans() {
	now := uc.now()
	ids, err := uc.planRepo.ListDue(now.Year(), int(now.Month()))
	if err != nil {
		log.Printf("budget_plan: ListDue %d-%02d: %v", now.Year(), now.Month(), err)
		return
	}
	for _, id := range ids {
		if err := uc.planRepo.Apply(id); err != nil {
			log.Printf("budget_plan: Apply planID=%d: %v", id, err)
		}
	}
}

// RunApplyLoop calls ApplyDuePlans now and then every interval until ctx is
// done. Running at startup covers a server that was down at midnight on the
// first of the month.
func (uc *BudgetPlanUseCase) RunApplyLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		uc.ApplyDuePlans()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Suggest asks the ML service for the numbers, then asks Gemini for prose.
// It saves nothing: the user must still press save, which is what keeps this
// zero-based budgeting rather than accept-the-robot budgeting.
func (uc *BudgetPlanUseCase) Suggest(ctx context.Context, userID, planID int) (*domain.SuggestResponse, error) {
	plan, err := uc.planRepo.GetByID(userID, planID)
	if err != nil {
		return nil, err
	}

	mlTxs, err := loadMLTransactions(uc.txRepo, userID, "", "")
	if err != nil {
		return nil, err
	}

	extra, err := uc.extraIncome(userID, plan.Year, plan.Month, plan.BaseIncome)
	if err != nil {
		return nil, err
	}
	available := plan.BaseIncome + extra

	var fixed float64
	if profile, perr := uc.profileRepo.GetByUserID(userID); perr == nil && profile != nil {
		fixed = profile.FixedExpenses
	}

	suggestion, err := uc.mlClient.ZBBSuggest(ctx, ml.ZBBSuggestRequest{
		Transactions:  mlTxs,
		Income:        float64(available),
		FixedExpenses: fixed,
		Today:         uc.now().Format("2006-01-02"),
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

// methodDescriptions explain each ML allocation method to Gemini in plain
// Indonesian. Given the raw code (e.g. STALE_HISTORY), the model can only
// guess what it means and may describe the plan wrongly.
var methodDescriptions = map[string]string{
	"HISTORICAL_PROPHET":    "rata-rata pengeluaran per pos selama tiga bulan penuh terakhir, disesuaikan dengan tren pengeluaran bila datanya cukup",
	"CURRENT_MONTH_TO_DATE": "pengeluaran bulan ini sejauh ini, karena tidak ada transaksi dalam tiga bulan penuh terakhir; angkanya belum mencakup sisa bulan ini",
	"STALE_HISTORY":         "rata-rata pengeluaran dari bulan-bulan terakhir yang masih tercatat, karena tidak ada transaksi dalam tiga bulan terakhir maupun bulan ini; datanya sudah lama sehingga bisa kurang mencerminkan kebiasaan sekarang",
	"COLD_START_503020":     "pembagian awal 50/30/20 untuk kebutuhan, keinginan, dan tabungan, karena belum ada riwayat pengeluaran; kebutuhan pokok minimal sebesar biaya tetap di profil pengguna, dan sisanya dibagi 30:20",
	"INCOME_BELOW_NEEDS":    "riwayat pengeluaran dan biaya tetap di profil pengguna, tetapi pemasukan tidak cukup bahkan untuk kebutuhan pokok, sehingga pos keinginan dan utang dipangkas habis lalu pos kebutuhan ikut dikurangi",
}

// describeMethod falls back to the raw code for a method added on the ML
// side before this list knows it.
func describeMethod(method string) string {
	if d, ok := methodDescriptions[method]; ok {
		return d
	}
	return method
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
Total dana tersedia: Rp %d. Dasar perhitungan: %s.

%s
Tulis penjelasan singkat 2-3 kalimat dalam Bahasa Indonesia yang menjelaskan
mengapa pembagian ini masuk akal. JANGAN mengubah, menghitung ulang, atau
menyebut angka selain yang tertera di atas.`, available, describeMethod(method), lines)

	text, err := uc.gemini.Call(ctx, prompt)
	if err != nil {
		log.Printf("budget_plan: gemini narration unavailable: %v", err)
		return ""
	}
	return text
}
