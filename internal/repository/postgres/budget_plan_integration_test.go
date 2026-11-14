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
	if got["makanan"].limit != 1000 || got["makanan"].planID.Valid {
		t.Errorf("hand-made 'makanan' should take the limit but stay unowned, got %+v", got["makanan"])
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
