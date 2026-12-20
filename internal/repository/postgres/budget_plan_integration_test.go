package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// These tests run against a real, fully migrated Postgres database and are
// skipped unless TEST_DATABASE_URL is set. Point it at a throwaway database:
// each test creates its own user and leaves its rows behind.
//
//	TEST_DATABASE_URL=postgres://user:pass@localhost:5432/fp_test?sslmode=disable go test ./internal/repository/postgres/
func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Ping(); err != nil {
		t.Fatalf("ping: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func createTestUser(t *testing.T, db *sql.DB) int {
	t.Helper()
	var id int
	email := fmt.Sprintf("zbb-%d@test.local", time.Now().UnixNano())
	if err := db.QueryRow(
		`INSERT INTO users (email, name, password) VALUES ($1, 'zbb test', 'x') RETURNING id`, email,
	).Scan(&id); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

type budgetRow struct {
	limit  int64
	planID sql.NullInt64
}

// liveBudgets returns the user's non-deleted MONTHLY budgets by exact category.
func liveBudgets(t *testing.T, db *sql.DB, userID int) map[string]budgetRow {
	t.Helper()
	rows, err := db.Query(`
		SELECT category, limit_amount, budget_plan_id FROM budgets
		WHERE user_id = $1 AND period = 'MONTHLY' AND deleted_at IS NULL
	`, userID)
	if err != nil {
		t.Fatalf("query budgets: %v", err)
	}
	defer rows.Close()
	got := map[string]budgetRow{}
	for rows.Next() {
		var cat string
		var b budgetRow
		if err := rows.Scan(&cat, &b.limit, &b.planID); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[cat] = b
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate budgets: %v", err)
	}
	return got
}

func handMadeBudget(t *testing.T, db *sql.DB, userID int, category string, limit int) {
	t.Helper()
	if _, err := db.Exec(`
		INSERT INTO budgets (user_id, category, period, month, year, limit_amount, alert_threshold)
		VALUES ($1, $2, 'MONTHLY', NULL, NULL, $3, 80)
	`, userID, category, limit); err != nil {
		t.Fatalf("hand-made budget: %v", err)
	}
}

func items(pairs ...any) []domain.BudgetPlanItemInput {
	out := []domain.BudgetPlanItemInput{}
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, domain.BudgetPlanItemInput{
			Category: pairs[i].(string), Kind: "NEEDS", Amount: int64(pairs[i+1].(int)), Source: "MANUAL",
		})
	}
	return out
}

func mustPlan(t *testing.T, repo domain.BudgetPlanRepository, userID, year, month int, its []domain.BudgetPlanItemInput) *domain.BudgetPlan {
	t.Helper()
	p, err := repo.Create(userID, year, month, 1)
	if err != nil {
		t.Fatalf("create plan %d-%d: %v", year, month, err)
	}
	if err := repo.ReplaceItems(p.ID, its); err != nil {
		t.Fatalf("replace items: %v", err)
	}
	return reload(t, repo, userID, p.ID)
}

func reload(t *testing.T, repo domain.BudgetPlanRepository, userID, id int) *domain.BudgetPlan {
	t.Helper()
	p, err := repo.GetByID(userID, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	return p
}

func TestIntegrationCreateConflict(t *testing.T) {
	db := openTestDB(t)
	repo := NewBudgetPlanRepository(db)
	user := createTestUser(t, db)

	if _, err := repo.Create(user, 2026, 8, 1); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := repo.Create(user, 2026, 8, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second create: want ErrConflict, got %v", err)
	}
}

func TestIntegrationPlanLifecycleAcrossMonths(t *testing.T) {
	db := openTestDB(t)
	repo := NewBudgetPlanRepository(db)
	user := createTestUser(t, db)

	// Hand-made budgets: one the plans will also list (different case), one
	// they never mention.
	handMadeBudget(t, db, user, "makanan", 999)
	handMadeBudget(t, db, user, "Listrik", 400)

	// August plan, applied immediately (current month).
	aug := mustPlan(t, repo, user, 2026, 8, items("Makanan", 1000, "Hiburan", 500))
	if err := repo.Activate(aug.ID, aug.UpdatedAt, true); err != nil {
		t.Fatalf("activate aug: %v", err)
	}
	got := liveBudgets(t, db, user)
	if len(got) != 3 {
		t.Fatalf("after aug: want 3 budgets (no case-duplicate), got %v", got)
	}
	// The plan owns monthly amounts for its categories, so a hand-made budget
	// it lists becomes plan-owned (2026-11-30 spec).
	if got["makanan"].limit != 1000 || got["makanan"].planID.Int64 != int64(aug.ID) {
		t.Errorf("hand-made 'makanan' should take the limit and be claimed by aug, got %+v", got["makanan"])
	}
	if got["Hiburan"].limit != 500 || got["Hiburan"].planID.Int64 != int64(aug.ID) {
		t.Errorf("Hiburan = %+v, want 500 owned by aug", got["Hiburan"])
	}

	// September plan activated in August: must NOT touch budgets yet.
	sep := mustPlan(t, repo, user, 2026, 9, items("Makanan", 2000, "Transport", 300))
	if err := repo.Activate(sep.ID, sep.UpdatedAt, false); err != nil {
		t.Fatalf("activate sep: %v", err)
	}
	if got := liveBudgets(t, db, user); got["makanan"].limit != 1000 || got["Hiburan"].limit != 500 {
		t.Fatalf("future plan changed current budgets: %v", got)
	}
	sep = reload(t, repo, user, sep.ID)
	if sep.Status != "ACTIVE" || sep.AppliedAt != nil {
		t.Fatalf("sep: want ACTIVE and unapplied, got %s applied_at=%v", sep.Status, sep.AppliedAt)
	}

	// September arrives.
	due, err := repo.ListDue(2026, 9)
	if err != nil {
		t.Fatalf("ListDue: %v", err)
	}
	if !slices.Contains(due, sep.ID) {
		t.Fatalf("ListDue = %v, want it to include %d", due, sep.ID)
	}
	if err := repo.Apply(sep.ID); err != nil {
		t.Fatalf("apply sep: %v", err)
	}
	got = liveBudgets(t, db, user)
	if got["makanan"].limit != 2000 {
		t.Errorf("makanan = %d, want 2000", got["makanan"].limit)
	}
	if got["Transport"].limit != 300 || got["Transport"].planID.Int64 != int64(sep.ID) {
		t.Errorf("Transport = %+v, want 300 owned by sep", got["Transport"])
	}
	// Hiburan was created by the August plan and September dropped it: the
	// sweep covers every plan-made row, not only this plan's.
	if _, ok := got["Hiburan"]; ok {
		t.Errorf("Hiburan from the previous plan should be removed, got %v", got)
	}
	if got["Listrik"].limit != 400 {
		t.Errorf("hand-made Listrik must survive untouched, got %+v", got["Listrik"])
	}

	// Apply is idempotent.
	if err := repo.Apply(sep.ID); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if due, _ := repo.ListDue(2026, 9); slices.Contains(due, sep.ID) {
		t.Errorf("applied plan still listed as due")
	}

	// Editing returns the plan to DRAFT and leaves budgets alone.
	if err := repo.ReplaceItems(sep.ID, items("Makanan", 2300)); err != nil {
		t.Fatalf("replace: %v", err)
	}
	edited := reload(t, repo, user, sep.ID)
	if edited.Status != "DRAFT" || edited.AppliedAt != nil {
		t.Fatalf("after edit: want DRAFT, unapplied; got %s %v", edited.Status, edited.AppliedAt)
	}
	if got := liveBudgets(t, db, user); got["Transport"].limit != 300 {
		t.Errorf("edit alone must not change budgets, got %v", got)
	}

	// A stale version is refused and changes nothing.
	if err := repo.Activate(sep.ID, sep.UpdatedAt, true); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale activate: want ErrConflict, got %v", err)
	}
	if p := reload(t, repo, user, sep.ID); p.Status != "DRAFT" {
		t.Fatalf("stale activate changed status to %s", p.Status)
	}

	// Re-activating the edited plan drops the post Transport (owned by sep).
	if err := repo.Activate(edited.ID, edited.UpdatedAt, true); err != nil {
		t.Fatalf("re-activate: %v", err)
	}
	got = liveBudgets(t, db, user)
	if _, ok := got["Transport"]; ok {
		t.Errorf("Transport should be removed, got %v", got)
	}
	if got["makanan"].limit != 2300 || got["Listrik"].limit != 400 {
		t.Errorf("unexpected budgets %v", got)
	}

	// Re-activating the old August plan does not apply (caller passes false
	// for a past month) and so cannot roll budgets back.
	aug = reload(t, repo, user, aug.ID)
	if err := repo.Activate(aug.ID, aug.UpdatedAt, false); err != nil {
		t.Fatalf("re-activate aug: %v", err)
	}
	if got := liveBudgets(t, db, user); got["makanan"].limit != 2300 {
		t.Errorf("past plan rolled budgets back: %v", got)
	}
}

func kindItem(category, kind string, amount int64) domain.BudgetPlanItemInput {
	return domain.BudgetPlanItemInput{Category: category, Kind: kind, Amount: amount, Source: "MANUAL"}
}

// Savings and debt are targets to reach, not ceilings: a cap on them would
// call saving more than planned "EXCEEDED".
func TestIntegrationSyncSkipsSavingsAndDebt(t *testing.T) {
	db := openTestDB(t)
	repo := NewBudgetPlanRepository(db)
	user := createTestUser(t, db)
	handMadeBudget(t, db, user, "Tabungan", 777)

	plan := mustPlan(t, repo, user, 2026, 8, []domain.BudgetPlanItemInput{
		kindItem("Makanan", "NEEDS", 1000),
		kindItem("Tabungan", "SAVINGS", 500),
		kindItem("Cicilan", "DEBT", 300),
	})
	if err := repo.Activate(plan.ID, plan.UpdatedAt, true); err != nil {
		t.Fatalf("activate: %v", err)
	}

	got := liveBudgets(t, db, user)
	if len(got) != 2 {
		t.Fatalf("want budgets for Makanan and the hand-made Tabungan only, got %v", got)
	}
	if got["Makanan"].limit != 1000 || got["Makanan"].planID.Int64 != int64(plan.ID) {
		t.Errorf("Makanan = %+v, want 1000 owned by the plan", got["Makanan"])
	}
	if got["Tabungan"].limit != 777 || got["Tabungan"].planID.Valid {
		t.Errorf("hand-made Tabungan must be left alone, got %+v", got["Tabungan"])
	}
}

func TestIntegrationSyncClaimsHandMadeBudget(t *testing.T) {
	db := openTestDB(t)
	repo := NewBudgetPlanRepository(db)
	user := createTestUser(t, db)
	handMadeBudget(t, db, user, "Makanan", 1000)
	var budgetID int
	if err := db.QueryRow(`SELECT id FROM budgets WHERE user_id = $1`, user).Scan(&budgetID); err != nil {
		t.Fatalf("find budget: %v", err)
	}

	plan := mustPlan(t, repo, user, 2026, 8, []domain.BudgetPlanItemInput{kindItem("makanan", "WANTS", 1500)})
	if err := repo.Activate(plan.ID, plan.UpdatedAt, true); err != nil {
		t.Fatalf("activate: %v", err)
	}

	var limit int64
	var owner sql.NullInt64
	var deleted sql.NullTime
	if err := db.QueryRow(
		`SELECT limit_amount, budget_plan_id, deleted_at FROM budgets WHERE id = $1`, budgetID,
	).Scan(&limit, &owner, &deleted); err != nil {
		t.Fatalf("reload budget: %v", err)
	}
	if limit != 1500 || owner.Int64 != int64(plan.ID) || deleted.Valid {
		t.Errorf("same row should hold 1500, owned by plan %d, live; got limit=%d owner=%v deleted=%v",
			plan.ID, limit, owner, deleted)
	}
}

// The Budgets page needs to know which budgets the plan owns.
func TestIntegrationBudgetsReportPlanOwner(t *testing.T) {
	db := openTestDB(t)
	repo := NewBudgetPlanRepository(db)
	budgets := NewBudgetRepository(db)
	user := createTestUser(t, db)
	handMadeBudget(t, db, user, "Listrik", 400)

	plan := mustPlan(t, repo, user, 2026, 8, []domain.BudgetPlanItemInput{kindItem("Makanan", "NEEDS", 1000)})
	if err := repo.Activate(plan.ID, plan.UpdatedAt, true); err != nil {
		t.Fatalf("activate: %v", err)
	}

	owner := func(p *int) string {
		if p == nil {
			return "none"
		}
		return fmt.Sprint(*p)
	}
	want := map[string]string{"Makanan": fmt.Sprint(plan.ID), "Listrik": "none"}

	all, err := budgets.GetAll(user, "", "", "")
	if err != nil {
		t.Fatalf("GetAll: %v", err)
	}
	for _, b := range all {
		if got := owner(b.BudgetPlanID); got != want[b.Category] {
			t.Errorf("GetAll %s: owner %s, want %s", b.Category, got, want[b.Category])
		}
		one, err := budgets.GetByID(user, b.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		if got := owner(one.BudgetPlanID); got != want[b.Category] {
			t.Errorf("GetByID %s: owner %s, want %s", b.Category, got, want[b.Category])
		}
	}

	usage, err := budgets.GetUsage(user, 8, 2026)
	if err != nil {
		t.Fatalf("GetUsage: %v", err)
	}
	if len(usage) != 2 {
		t.Fatalf("usage = %v, want 2 budgets", usage)
	}
	for _, u := range usage {
		if got := owner(u.BudgetPlanID); got != want[u.Category] {
			t.Errorf("GetUsage %s: owner %s, want %s", u.Category, got, want[u.Category])
		}
	}
}

// A sync failure must roll back the status change too.
func TestIntegrationActivateIsAtomic(t *testing.T) {
	db := openTestDB(t)
	repo := NewBudgetPlanRepository(db)
	user := createTestUser(t, db)

	plan := mustPlan(t, repo, user, 2026, 8, items("Rumah", 1))
	// Bypass validation to plant an amount budgets.limit_amount cannot hold.
	if _, err := db.Exec(`UPDATE budget_plan_items SET amount = 3000000000 WHERE plan_id = $1`, plan.ID); err != nil {
		t.Fatalf("plant: %v", err)
	}

	if err := repo.Activate(plan.ID, plan.UpdatedAt, true); err == nil {
		t.Fatal("want overflow error from the sync")
	}
	if p := reload(t, repo, user, plan.ID); p.Status != "DRAFT" || p.AppliedAt != nil {
		t.Fatalf("failed activation left status=%s applied_at=%v", p.Status, p.AppliedAt)
	}
	if got := liveBudgets(t, db, user); len(got) != 0 {
		t.Fatalf("failed activation wrote budgets: %v", got)
	}
}
