package postgres

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/financial-planning/internal/domain"
)

type budgetPlanRepository struct {
	db *sql.DB
}

func NewBudgetPlanRepository(db *sql.DB) domain.BudgetPlanRepository {
	return &budgetPlanRepository{db: db}
}

const budgetPlanColumns = `id, user_id, month, year, base_income, status, applied_at, created_at, updated_at`

// rowScanner is satisfied by both *sql.Row and *sql.Tx's QueryRow result.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanPlan(row rowScanner) (*domain.BudgetPlan, error) {
	var p domain.BudgetPlan
	err := row.Scan(&p.ID, &p.UserID, &p.Month, &p.Year, &p.BaseIncome, &p.Status, &p.AppliedAt, &p.CreatedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *budgetPlanRepository) GetByPeriod(userID, year, month int) (*domain.BudgetPlan, error) {
	return scanPlan(r.db.QueryRow(`
		SELECT `+budgetPlanColumns+`
		FROM budget_plans
		WHERE user_id = $1 AND year = $2 AND month = $3 AND deleted_at IS NULL
	`, userID, year, month))
}

// GetByID scopes on user_id as well as id. Taking the id alone would let one
// user read another user's plan — the same gap that exists today in
// handler/ml.go for forecast job ids.
func (r *budgetPlanRepository) GetByID(userID, id int) (*domain.BudgetPlan, error) {
	return scanPlan(r.db.QueryRow(`
		SELECT `+budgetPlanColumns+`
		FROM budget_plans
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
	`, id, userID))
}

// Create relies on idx_budget_plans_user_period rather than a prior EXISTS
// check, so two concurrent requests for the same month cannot both pass: the
// loser gets no row back and is reported as a conflict.
func (r *budgetPlanRepository) Create(userID, year, month int, baseIncome int64) (*domain.BudgetPlan, error) {
	p, err := scanPlan(r.db.QueryRow(`
		INSERT INTO budget_plans (user_id, month, year, base_income)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, year, month) WHERE deleted_at IS NULL DO NOTHING
		RETURNING `+budgetPlanColumns+`
	`, userID, month, year, baseIncome))
	if errors.Is(err, domain.ErrNotFound) {
		return nil, domain.ErrConflict
	}
	return p, err
}

func (r *budgetPlanRepository) GetItems(planID int) ([]domain.BudgetPlanItem, error) {
	return getItems(r.db, planID)
}

// querier is the part of *sql.DB and *sql.Tx that getItems needs, so the same
// read works inside and outside a transaction.
type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func getItems(q querier, planID int) ([]domain.BudgetPlanItem, error) {
	rows, err := q.Query(`
		SELECT id, plan_id, category, kind, amount, note, source
		FROM budget_plan_items
		WHERE plan_id = $1
		ORDER BY id
	`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.BudgetPlanItem{}
	for rows.Next() {
		var it domain.BudgetPlanItem
		if err := rows.Scan(&it.ID, &it.PlanID, &it.Category, &it.Kind, &it.Amount, &it.Note, &it.Source); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// ReplaceItems swaps the whole item set atomically. The ZBB invariant applies
// to the set, not to individual rows, so a partial write would leave the plan
// in a state no validation could describe.
//
// The plan goes back to DRAFT: the new set has not been validated, so it must
// not keep the ACTIVE label that Activate grants only to balanced plans.
func (r *budgetPlanRepository) ReplaceItems(planID int, items []domain.BudgetPlanItemInput) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM budget_plan_items WHERE plan_id = $1`, planID); err != nil {
		return err
	}

	for _, it := range items {
		if _, err := tx.Exec(`
			INSERT INTO budget_plan_items (plan_id, category, kind, amount, note, source)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, planID, it.Category, it.Kind, it.Amount, it.Note, it.Source); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`
		UPDATE budget_plans
		SET status = 'DRAFT', applied_at = NULL, updated_at = now()
		WHERE id = $1
	`, planID); err != nil {
		return err
	}

	return tx.Commit()
}

// Activate locks the plan row, confirms it is unchanged since the caller
// validated it, then flips it to ACTIVE and (if apply) writes its items to
// budgets — all in one transaction, so a failed sync leaves the plan exactly
// as it was instead of ACTIVE with stale budgets.
func (r *budgetPlanRepository) Activate(planID int, expectedUpdatedAt time.Time, apply bool) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	plan, err := scanPlan(tx.QueryRow(`
		SELECT `+budgetPlanColumns+`
		FROM budget_plans
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, planID))
	if err != nil {
		return err
	}
	if !plan.UpdatedAt.Equal(expectedUpdatedAt) {
		return domain.ErrConflict
	}

	if apply {
		if err := syncToBudgets(tx, plan); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`
		UPDATE budget_plans
		SET status = 'ACTIVE',
		    applied_at = CASE WHEN $2::boolean THEN now() ELSE applied_at END,
		    updated_at = now()
		WHERE id = $1
	`, planID, apply); err != nil {
		return err
	}

	return tx.Commit()
}

// ListDue uses year/month from the caller rather than CURRENT_DATE so the
// application has one clock, not two.
func (r *budgetPlanRepository) ListDue(year, month int) ([]int, error) {
	rows, err := r.db.Query(`
		SELECT id FROM budget_plans
		WHERE year = $1 AND month = $2
		  AND status = 'ACTIVE' AND applied_at IS NULL AND deleted_at IS NULL
		ORDER BY id
	`, year, month)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := []int{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *budgetPlanRepository) Apply(planID int) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	plan, err := scanPlan(tx.QueryRow(`
		SELECT `+budgetPlanColumns+`
		FROM budget_plans
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, planID))
	if err != nil {
		return err
	}
	// Re-checked under the row lock: another instance may have applied it,
	// or the user may have edited it back to DRAFT, since ListDue ran.
	if plan.Status != "ACTIVE" || plan.AppliedAt != nil {
		return nil
	}

	if err := syncToBudgets(tx, plan); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE budget_plans SET applied_at = now() WHERE id = $1`, planID); err != nil {
		return err
	}
	return tx.Commit()
}

// syncToBudgets makes the user's recurring MONTHLY budgets match the plan.
// MONTHLY budgets have no month (000022), so they can only ever hold one
// month's allocation; callers must only pass the plan for the current month.
//
// Only NEEDS and WANTS items become budgets. SAVINGS and DEBT are targets to
// reach, and a budget is a ceiling: saving more than planned would show as
// EXCEEDED and cost health-score points.
//
// Ownership: budget_plan_id marks rows a plan owns. The plan owns the monthly
// amount of every category it lists, so a hand-made budget for one of them is
// claimed (stamped with this plan's id) and from then on is changed through
// the plan, never on its own. Any plan-owned row this plan no longer lists is
// soft-deleted, whichever plan claimed it — the budgets reflect the latest
// applied plan, not the union of all of them. Hand-made budgets for other
// categories are never touched.
//
// Categories are matched case-insensitively, the same way GetUsage joins
// budgets to transactions, so 'makanan' and 'Makanan' are one budget.
func syncToBudgets(tx *sql.Tx, plan *domain.BudgetPlan) error {
	items, err := getItems(tx, plan.ID)
	if err != nil {
		return err
	}

	categories := make([]string, 0, len(items))
	for _, it := range items {
		if it.Kind != "NEEDS" && it.Kind != "WANTS" {
			continue
		}
		categories = append(categories, it.Category)

		res, err := tx.Exec(`
			UPDATE budgets
			SET limit_amount = $1,
			    budget_plan_id = $4,
			    updated_at = now()
			WHERE user_id = $2
			  AND LOWER(category) = LOWER($3)
			  AND period = 'MONTHLY'
			  AND deleted_at IS NULL
		`, it.Amount, plan.UserID, it.Category, plan.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.Exec(`
				INSERT INTO budgets (user_id, category, period, month, year, limit_amount, alert_threshold, budget_plan_id)
				VALUES ($1, $2, 'MONTHLY', NULL, NULL, $3, 80, $4)
			`, plan.UserID, it.Category, it.Amount, plan.ID); err != nil {
				return err
			}
		}
	}

	// pq.Array is avoided to stay on database/sql without adding a
	// driver-specific dependency.
	_, err = tx.Exec(`
		UPDATE budgets
		SET deleted_at = now()
		WHERE user_id = $1
		  AND budget_plan_id IS NOT NULL
		  AND period = 'MONTHLY'
		  AND deleted_at IS NULL
		  AND NOT (LOWER(category) = ANY (SELECT LOWER(c) FROM unnest($2::text[]) AS c))
	`, plan.UserID, categoriesLiteral(categories))
	return err
}

// categoriesLiteral renders a Postgres text[] literal. Escapes backslashes and
// double quotes so a category like `Makan "spesial"` cannot break the array or
// smuggle in extra elements.
func categoriesLiteral(categories []string) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, c := range categories {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		for _, r := range c {
			if r == '\\' || r == '"' {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}
