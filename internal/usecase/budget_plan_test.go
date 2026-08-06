package usecase

import (
	"errors"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

// --- fakes ---

type fakePlanRepo struct {
	plan         *domain.BudgetPlan
	items        []domain.BudgetPlanItem
	activated    bool
	syncedItems  []domain.BudgetPlanItem
	syncedPlanID int
	getByIDErr   error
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
	return f.plan, nil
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

func (f *fakePlanRepo) ReplaceItems(planID int, items []domain.BudgetPlanItemInput) error {
	f.items = nil
	for i, it := range items {
		f.items = append(f.items, domain.BudgetPlanItem{
			ID: i + 1, PlanID: planID, Category: it.Category,
			Kind: it.Kind, Amount: it.Amount, Note: it.Note, Source: it.Source,
		})
	}
	return nil
}

func (f *fakePlanRepo) Activate(planID int) error {
	f.activated = true
	return nil
}

func (f *fakePlanRepo) SyncToBudgets(userID, planID int, items []domain.BudgetPlanItem) error {
	f.syncedPlanID = planID
	f.syncedItems = items
	return nil
}

type fakeTxRepo struct {
	domain.TransactionRepository // embedded: only GetIncomeByPeriod is exercised
	income                       float64
}

func (f *fakeTxRepo) GetIncomeByPeriod(userID, year, month int) (float64, error) {
	return f.income, nil
}

type fakeProfileRepo struct {
	profile *domain.FinancialProfileResponse
}

func (f *fakeProfileRepo) Upsert(userID int, req domain.UpsertFinancialProfileRequest) error {
	return nil
}

func (f *fakeProfileRepo) GetByUserID(userID int) (*domain.FinancialProfileResponse, error) {
	if f.profile == nil {
		return nil, domain.ErrNotFound
	}
	return f.profile, nil
}

func newUC(planRepo *fakePlanRepo, txRepo *fakeTxRepo, profileRepo *fakeProfileRepo) *BudgetPlanUseCase {
	return NewBudgetPlanUseCase(planRepo, txRepo, profileRepo, nil, nil)
}

func activePlan(baseIncome int64) *domain.BudgetPlan {
	return &domain.BudgetPlan{
		ID: 1, UserID: 7, Year: 2026, Month: 8,
		BaseIncome: baseIncome, Status: "DRAFT",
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

	err := uc.Activate(7, 1)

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

	err := uc.Activate(7, 1)

	if !errors.Is(err, ErrOverAllocated) {
		t.Fatalf("want ErrOverAllocated, got %v", err)
	}
	if planRepo.activated {
		t.Fatal("plan must not be activated while over-allocated")
	}
}

func TestActivateSucceedsWhenBalancedAndSyncsBudgets(t *testing.T) {
	planRepo := &fakePlanRepo{
		plan: activePlan(8_000_000),
		items: []domain.BudgetPlanItem{
			{Category: "Makanan", Kind: "NEEDS", Amount: 5_000_000},
			{Category: "Tabungan", Kind: "SAVINGS", Amount: 3_000_000},
		},
	}
	uc := newUC(planRepo, &fakeTxRepo{income: 0}, &fakeProfileRepo{})

	if err := uc.Activate(7, 1); err != nil {
		t.Fatalf("want nil, got %v", err)
	}
	if !planRepo.activated {
		t.Fatal("plan should be activated")
	}
	if len(planRepo.syncedItems) != 2 {
		t.Fatalf("want 2 synced budgets, got %d", len(planRepo.syncedItems))
	}
	// The plan id has to reach the repository, or the sync cannot tell which
	// budget rows it owns and stale ones are never cleaned up.
	if planRepo.syncedPlanID != 1 {
		t.Errorf("syncedPlanID = %d, want 1", planRepo.syncedPlanID)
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

	if err := uc.Activate(7, 1); !errors.Is(err, ErrUnbalanced) {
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

func TestActivateRejectsPlanOwnedByAnotherUser(t *testing.T) {
	planRepo := &fakePlanRepo{getByIDErr: domain.ErrNotFound}
	uc := newUC(planRepo, &fakeTxRepo{}, &fakeProfileRepo{})

	if err := uc.Activate(999, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCreateRejectsMissingProfile(t *testing.T) {
	uc := newUC(&fakePlanRepo{}, &fakeTxRepo{}, &fakeProfileRepo{profile: nil})

	if _, err := uc.Create(7, 2026, 8); !errors.Is(err, ErrProfileIncomplete) {
		t.Fatalf("want ErrProfileIncomplete, got %v", err)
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
