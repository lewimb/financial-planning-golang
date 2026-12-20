package usecase

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

// --- fakes ---

type fakePlanRepo struct {
	plan       *domain.BudgetPlan
	items      []domain.BudgetPlanItem
	getByIDErr error

	activated         bool
	activatedPlanID   int
	activateApply     bool
	activateExpected  time.Time
	activateErr       error
	replaceItemsCalls int

	dueIDs     []int
	dueYear    int
	dueMonth   int
	applyErrs  map[int]error
	appliedIDs []int
}

func (f *fakePlanRepo) GetByPeriod(userID, year, month int) (*domain.BudgetPlan, error) {
	if f.plan == nil {
		return nil, domain.ErrNotFound
	}
	return f.plan, nil
}

func (f *fakePlanRepo) GetByID(userID, id int) (*domain.BudgetPlan, error) {
	if f.getByIDErr != nil {
		return nil, f.getByIDErr
	}
	if f.plan == nil {
		return nil, domain.ErrNotFound
	}
	cp := *f.plan
	return &cp, nil
}

func (f *fakePlanRepo) Create(userID, year, month int, baseIncome int64) (*domain.BudgetPlan, error) {
	f.plan = &domain.BudgetPlan{
		ID: 1, UserID: userID, Year: year, Month: month,
		BaseIncome: baseIncome, Status: "DRAFT",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	return f.plan, nil
}

func (f *fakePlanRepo) GetItems(planID int) ([]domain.BudgetPlanItem, error) {
	return f.items, nil
}

// ReplaceItems mirrors the real repository: new items, back to DRAFT.
func (f *fakePlanRepo) ReplaceItems(planID int, items []domain.BudgetPlanItemInput) error {
	f.replaceItemsCalls++
	f.items = nil
	for i, it := range items {
		f.items = append(f.items, domain.BudgetPlanItem{
			ID: i + 1, PlanID: planID, Category: it.Category,
			Kind: it.Kind, Amount: it.Amount, Note: it.Note, Source: it.Source,
		})
	}
	f.plan.Status = "DRAFT"
	f.plan.AppliedAt = nil
	f.plan.UpdatedAt = f.plan.UpdatedAt.Add(time.Second)
	return nil
}

func (f *fakePlanRepo) Activate(planID int, expectedUpdatedAt time.Time, apply bool) error {
	if f.activateErr != nil {
		return f.activateErr
	}
	f.activated = true
	f.activatedPlanID = planID
	f.activateApply = apply
	f.activateExpected = expectedUpdatedAt
	f.plan.Status = "ACTIVE"
	return nil
}

func (f *fakePlanRepo) ListDue(year, month int) ([]int, error) {
	f.dueYear, f.dueMonth = year, month
	return f.dueIDs, nil
}

func (f *fakePlanRepo) Apply(planID int) error {
	if err := f.applyErrs[planID]; err != nil {
		return err
	}
	f.appliedIDs = append(f.appliedIDs, planID)
	return nil
}

type fakeTxRepo struct {
	domain.TransactionRepository // embedded: only the methods below are exercised
	income                       float64
	incomeErr                    error
	breakdown                    []domain.CategoryBreakdownItem
	breakdownMonth               int
	breakdownYear                int
}

func (f *fakeTxRepo) GetIncomeByPeriod(userID, year, month int) (float64, error) {
	return f.income, f.incomeErr
}

func (f *fakeTxRepo) GetCategoryBreakdownDetailed(userID, month, year int) ([]domain.CategoryBreakdownItem, error) {
	f.breakdownMonth, f.breakdownYear = month, year
	return f.breakdown, nil
}

type fakeProfileRepo struct {
	profile *domain.FinancialProfileResponse
	err     error
}

func (f *fakeProfileRepo) Upsert(userID int, req domain.UpsertFinancialProfileRequest) error {
	return nil
}

func (f *fakeProfileRepo) GetByUserID(userID int) (*domain.FinancialProfileResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.profile == nil {
		return nil, domain.ErrNotFound
	}
	return f.profile, nil
}

// testNow is mid-August 2026: activePlan's month is the current month.
var testNow = time.Date(2026, time.August, 14, 10, 0, 0, 0, time.UTC)

func newUC(planRepo *fakePlanRepo, txRepo *fakeTxRepo, profileRepo *fakeProfileRepo) *BudgetPlanUseCase {
	uc := NewBudgetPlanUseCase(planRepo, txRepo, profileRepo, nil, nil)
	uc.now = func() time.Time { return testNow }
	return uc
}

func activePlan(baseIncome int64) *domain.BudgetPlan {
	return &domain.BudgetPlan{
		ID: 1, UserID: 7, Year: 2026, Month: 8,
		BaseIncome: baseIncome, Status: "DRAFT",
		UpdatedAt: time.Date(2026, time.August, 1, 9, 0, 0, 0, time.UTC),
	}
}

func balancedItems() []domain.BudgetPlanItem {
	return []domain.BudgetPlanItem{
		{Category: "Makanan", Kind: "NEEDS", Amount: 5_000_000},
		{Category: "Tabungan", Kind: "SAVINGS", Amount: 3_000_000},
	}
}

// --- tests ---

func TestActivateRejectsPositiveRemainder(t *testing.T) {
	planRepo := &fakePlanRepo{
		plan: activePlan(8_000_000),
		items: []domain.BudgetPlanItem{
			{Category: "Makanan", Kind: "NEEDS", Amount: 6_500_000},
		},
	}
	uc := newUC(planRepo, &fakeTxRepo{income: 0}, &fakeProfileRepo{})

	_, err := uc.Activate(7, 1)

	if !errors.Is(err, ErrUnbalanced) {
		t.Fatalf("want ErrUnbalanced, got %v", err)
	}
	if planRepo.activated {
		t.Fatal("plan must not be activated while unbalanced")
	}
}

func TestActivateRejectsOverAllocation(t *testing.T) {
	planRepo := &fakePlanRepo{
		plan: activePlan(8_000_000),
		items: []domain.BudgetPlanItem{
			{Category: "Makanan", Kind: "NEEDS", Amount: 9_000_000},
		},
	}
	uc := newUC(planRepo, &fakeTxRepo{income: 0}, &fakeProfileRepo{})

	_, err := uc.Activate(7, 1)

	if !errors.Is(err, ErrOverAllocated) {
		t.Fatalf("want ErrOverAllocated, got %v", err)
	}
	if planRepo.activated {
		t.Fatal("plan must not be activated while over-allocated")
	}
}

func TestActivateSucceedsWhenBalancedAndSyncsBudgets(t *testing.T) {
	planRepo := &fakePlanRepo{plan: activePlan(8_000_000), items: balancedItems()}
	uc := newUC(planRepo, &fakeTxRepo{income: 0}, &fakeProfileRepo{})

	got, err := uc.Activate(7, 1)
	if err != nil {
		t.Fatalf("want nil, got %v", err)
	}
	if got.Status != "ACTIVE" {
		t.Errorf("returned Status = %q, want ACTIVE (the plan as stored after activation)", got.Status)
	}
	if !planRepo.activated {
		t.Fatal("plan should be activated")
	}
	// The plan id has to reach the repository, or the sync cannot tell which
	// budget rows it owns and stale ones are never cleaned up.
	if planRepo.activatedPlanID != 1 {
		t.Errorf("activatedPlanID = %d, want 1", planRepo.activatedPlanID)
	}
	if !planRepo.activateApply {
		t.Error("current month's plan must be written to budgets on activation")
	}
	// The version validated above is what the repository must check under
	// its row lock.
	if !planRepo.activateExpected.Equal(activePlan(0).UpdatedAt) {
		t.Errorf("expectedUpdatedAt = %v, want %v", planRepo.activateExpected, activePlan(0).UpdatedAt)
	}
}

// MONTHLY budgets recur with no month of their own, so a plan for any other
// month writing to them would overwrite the limits of the month in progress.
func TestActivateWritesBudgetsOnlyForCurrentMonth(t *testing.T) {
	tests := []struct {
		name      string
		year      int
		month     int
		wantApply bool
	}{
		{"current month", 2026, 8, true},
		{"next month", 2026, 9, false},
		{"last month", 2026, 7, false},
		{"same month last year", 2025, 8, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := activePlan(8_000_000)
			plan.Year, plan.Month = tt.year, tt.month
			planRepo := &fakePlanRepo{plan: plan, items: balancedItems()}
			uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

			if _, err := uc.Activate(7, 1); err != nil {
				t.Fatalf("Activate: %v", err)
			}
			if !planRepo.activated {
				t.Fatal("balanced plan should be ACTIVE regardless of month")
			}
			if planRepo.activateApply != tt.wantApply {
				t.Errorf("apply = %v, want %v", planRepo.activateApply, tt.wantApply)
			}
		})
	}
}

func TestActivatePassesConflictThrough(t *testing.T) {
	planRepo := &fakePlanRepo{
		plan:        activePlan(8_000_000),
		items:       balancedItems(),
		activateErr: domain.ErrConflict,
	}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	if _, err := uc.Activate(7, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
}

func TestActivateRejectsAmountAboveBudgetLimit(t *testing.T) {
	// Saved before the cap existed; budgets.limit_amount is INTEGER.
	planRepo := &fakePlanRepo{
		plan:  activePlan(3_000_000_000),
		items: []domain.BudgetPlanItem{{Category: "Rumah", Kind: "NEEDS", Amount: 3_000_000_000}},
	}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	if _, err := uc.Activate(7, 1); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput, got %v", err)
	}
	if planRepo.activated {
		t.Fatal("plan must not be activated")
	}
}

func TestIncomeLookupFailureIsAnError(t *testing.T) {
	dbDown := errors.New("connection refused")
	planRepo := &fakePlanRepo{
		plan:  activePlan(8_000_000),
		items: []domain.BudgetPlanItem{{Category: "Makanan", Kind: "NEEDS", Amount: 8_000_000}},
	}
	uc := newUC(planRepo, &fakeTxRepo{incomeErr: dbDown}, &fakeProfileRepo{})

	// Treating the failure as zero extra income would make this look balanced.
	if _, err := uc.Activate(7, 1); !errors.Is(err, dbDown) {
		t.Fatalf("Activate: want income error, got %v", err)
	}
	if planRepo.activated {
		t.Fatal("plan must not be activated when income is unknown")
	}
	if _, err := uc.Get(7, 2026, 8); !errors.Is(err, dbDown) {
		t.Fatalf("Get: want income error, got %v", err)
	}
}

func TestReplaceItemsReturnsActivePlanToDraft(t *testing.T) {
	plan := activePlan(8_000_000)
	plan.Status = "ACTIVE"
	planRepo := &fakePlanRepo{plan: plan, items: balancedItems()}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	got, err := uc.ReplaceItems(7, 1, []domain.BudgetPlanItemInput{
		{Category: "Makanan", Kind: "NEEDS", Amount: 5_000_000},
	})
	if err != nil {
		t.Fatalf("ReplaceItems: %v", err)
	}
	if got.Status != "DRAFT" {
		t.Errorf("Status = %q, want DRAFT (an unvalidated set must not stay ACTIVE)", got.Status)
	}
	if got.IsBalanced {
		t.Error("IsBalanced should be false after removing a post")
	}
}

func TestReplaceItemsNormalisesInput(t *testing.T) {
	planRepo := &fakePlanRepo{plan: activePlan(8_000_000)}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	got, err := uc.ReplaceItems(7, 1, []domain.BudgetPlanItemInput{
		{Category: "  Makanan ", Kind: "NEEDS", Amount: 1, Source: "ROBOT"},
	})
	if err != nil {
		t.Fatalf("ReplaceItems: %v", err)
	}
	if got.Items[0].Category != "Makanan" {
		t.Errorf("Category = %q, want trimmed", got.Items[0].Category)
	}
	if got.Items[0].Source != "MANUAL" {
		t.Errorf("Source = %q, want MANUAL", got.Items[0].Source)
	}
}

func TestReplaceItemsRejectsInvalidSets(t *testing.T) {
	tests := []struct {
		name  string
		items []domain.BudgetPlanItemInput
	}{
		{"empty category", []domain.BudgetPlanItemInput{{Category: "  ", Kind: "NEEDS"}}},
		{"duplicate differing only in case", []domain.BudgetPlanItemInput{
			{Category: "Makanan", Kind: "NEEDS", Amount: 1},
			{Category: "makanan", Kind: "WANTS", Amount: 1},
		}},
		{"category longer than column", []domain.BudgetPlanItemInput{
			{Category: strings.Repeat("é", maxCategoryLen+1), Kind: "NEEDS", Amount: 1},
		}},
		{"negative amount", []domain.BudgetPlanItemInput{{Category: "A", Kind: "NEEDS", Amount: -1}}},
		{"amount above budgets INTEGER", []domain.BudgetPlanItemInput{
			{Category: "A", Kind: "NEEDS", Amount: maxPlanItemAmount + 1},
		}},
		{"unknown kind", []domain.BudgetPlanItemInput{{Category: "A", Kind: "LUXURY", Amount: 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			planRepo := &fakePlanRepo{plan: activePlan(8_000_000)}
			uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

			_, err := uc.ReplaceItems(7, 1, tt.items)
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("want ErrInvalidInput, got %v", err)
			}
			if planRepo.replaceItemsCalls != 0 {
				t.Fatal("invalid set must not reach the repository")
			}
		})
	}
}

func TestReplaceItemsAcceptsCategoryAtColumnLimit(t *testing.T) {
	planRepo := &fakePlanRepo{plan: activePlan(8_000_000)}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	// 50 two-byte runes: 100 bytes, but VARCHAR(50) counts characters.
	cat := strings.Repeat("é", maxCategoryLen)
	if _, err := uc.ReplaceItems(7, 1, []domain.BudgetPlanItemInput{
		{Category: cat, Kind: "NEEDS", Amount: maxPlanItemAmount},
	}); err != nil {
		t.Fatalf("want nil, got %v", err)
	}
}

func TestApplyDuePlansUsesCurrentMonthAndContinuesPastFailures(t *testing.T) {
	planRepo := &fakePlanRepo{
		dueIDs:    []int{3, 4, 5},
		applyErrs: map[int]error{4: errors.New("boom")},
	}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	uc.ApplyDuePlans()

	if planRepo.dueYear != 2026 || planRepo.dueMonth != 8 {
		t.Errorf("ListDue(%d, %d), want (2026, 8)", planRepo.dueYear, planRepo.dueMonth)
	}
	if len(planRepo.appliedIDs) != 2 || planRepo.appliedIDs[0] != 3 || planRepo.appliedIDs[1] != 5 {
		t.Errorf("applied %v, want [3 5]", planRepo.appliedIDs)
	}
}

func TestActivateCountsExtraIncomeAsUnallocated(t *testing.T) {
	// Allocation matches base income exactly, but a bonus arrived mid-month.
	// ZBB says that bonus must be allocated too, so activation must fail.
	planRepo := &fakePlanRepo{
		plan: activePlan(8_000_000),
		items: []domain.BudgetPlanItem{
			{Category: "Makanan", Kind: "NEEDS", Amount: 8_000_000},
		},
	}
	uc := newUC(planRepo, &fakeTxRepo{income: 10_000_000}, &fakeProfileRepo{})

	if _, err := uc.Activate(7, 1); !errors.Is(err, ErrUnbalanced) {
		t.Fatalf("want ErrUnbalanced, got %v", err)
	}
}

func TestGetComputesDerivedFields(t *testing.T) {
	planRepo := &fakePlanRepo{
		plan: activePlan(8_000_000),
		items: []domain.BudgetPlanItem{
			{Category: "Makanan", Kind: "NEEDS", Amount: 6_000_000},
		},
	}
	uc := newUC(planRepo, &fakeTxRepo{income: 10_000_000}, &fakeProfileRepo{})

	got, err := uc.Get(7, 2026, 8)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ExtraIncome != 2_000_000 {
		t.Errorf("ExtraIncome = %d, want 2000000", got.ExtraIncome)
	}
	if got.TotalAvailable != 10_000_000 {
		t.Errorf("TotalAvailable = %d, want 10000000", got.TotalAvailable)
	}
	if got.Allocated != 6_000_000 {
		t.Errorf("Allocated = %d, want 6000000", got.Allocated)
	}
	if got.Unallocated != 4_000_000 {
		t.Errorf("Unallocated = %d, want 4000000", got.Unallocated)
	}
	if got.IsBalanced {
		t.Error("IsBalanced should be false")
	}
}

// Savings and debt are tracked on the plan page as targets, so each item
// carries what was spent in its category during the plan's month.
func TestGetReportsSpentPerItem(t *testing.T) {
	planRepo := &fakePlanRepo{
		plan: activePlan(3_000_000),
		items: []domain.BudgetPlanItem{
			{Category: "Tabungan", Kind: "SAVINGS", Amount: 2_000_000},
			{Category: "Makanan", Kind: "NEEDS", Amount: 600_000},
			{Category: "Cicilan", Kind: "DEBT", Amount: 400_000},
		},
	}
	txRepo := &fakeTxRepo{breakdown: []domain.CategoryBreakdownItem{
		{Category: "Tabungan", Total: 1_800_000},
		{Category: "makanan", Total: 400_000.4}, // other case; rounds to whole rupiah
		{Category: "Hiburan", Total: 90_000},    // not in the plan
	}}
	uc := newUC(planRepo, txRepo, &fakeProfileRepo{})

	got, err := uc.Get(7, 2026, 8)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]int64{"Tabungan": 1_800_000, "Makanan": 400_000, "Cicilan": 0}
	for _, it := range got.Items {
		if it.Spent != want[it.Category] {
			t.Errorf("%s spent = %d, want %d", it.Category, it.Spent, want[it.Category])
		}
	}
	if txRepo.breakdownMonth != 8 || txRepo.breakdownYear != 2026 {
		t.Errorf("breakdown asked for %d-%d, want the plan's month 2026-8", txRepo.breakdownYear, txRepo.breakdownMonth)
	}
}

func TestActivateRejectsPlanOwnedByAnotherUser(t *testing.T) {
	planRepo := &fakePlanRepo{getByIDErr: domain.ErrNotFound}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	if _, err := uc.Activate(999, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCreateRejectsMissingProfile(t *testing.T) {
	uc := newUC(&fakePlanRepo{}, &fakeTxRepo{}, &fakeProfileRepo{profile: nil})

	if _, err := uc.Create(7, 2026, 8); !errors.Is(err, ErrProfileIncomplete) {
		t.Fatalf("want ErrProfileIncomplete, got %v", err)
	}
}

// A database failure is not a missing profile; telling the user to fill in
// a profile they already completed would send them the wrong way.
func TestCreateSurfacesProfileLookupFailure(t *testing.T) {
	dbDown := errors.New("connection refused")
	uc := newUC(&fakePlanRepo{}, &fakeTxRepo{}, &fakeProfileRepo{err: dbDown})

	_, err := uc.Create(7, 2026, 8)
	if errors.Is(err, ErrProfileIncomplete) {
		t.Fatal("DB failure must not be reported as an incomplete profile")
	}
	if !errors.Is(err, dbDown) {
		t.Fatalf("want the lookup error, got %v", err)
	}
}

func TestCreateRejectsZeroIncome(t *testing.T) {
	uc := newUC(
		&fakePlanRepo{},
		&fakeTxRepo{},
		&fakeProfileRepo{profile: &domain.FinancialProfileResponse{MonthlyIncome: 0}},
	)

	if _, err := uc.Create(7, 2026, 8); !errors.Is(err, ErrProfileIncomplete) {
		t.Fatalf("want ErrProfileIncomplete, got %v", err)
	}
}

// Gemini gets a sentence, not the ML code, for every method the ML service
// can return; an unknown future code passes through rather than vanishing.
func TestDescribeMethodCoversEveryMLMethod(t *testing.T) {
	for _, m := range []string{"HISTORICAL_PROPHET", "CURRENT_MONTH_TO_DATE", "STALE_HISTORY", "COLD_START_503020", "INCOME_BELOW_NEEDS"} {
		if d := describeMethod(m); d == m || d == "" {
			t.Errorf("%s has no description", m)
		}
	}
	if got := describeMethod("SOMETHING_NEW"); got != "SOMETHING_NEW" {
		t.Errorf("unknown method = %q, want it passed through", got)
	}
}

// The ML service cuts wants, then debt, then needs, and returns
// INCOME_BELOW_NEEDS only once needs were cut too. A description that only
// mentions wants lets Gemini tell the user their needs are untouched.
func TestDescribeIncomeBelowNeedsSaysNeedsWereCut(t *testing.T) {
	d := describeMethod("INCOME_BELOW_NEEDS")
	if !strings.Contains(d, "kebutuhan") {
		t.Errorf("INCOME_BELOW_NEEDS description %q does not say needs were cut", d)
	}
}
