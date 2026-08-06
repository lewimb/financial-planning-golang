package postgres

import (
	"database/sql"

	"github.com/financial-planning/internal/domain"
)

type budgetPlanRepository struct {
	db *sql.DB
}

func NewBudgetPlanRepository(db *sql.DB) domain.BudgetPlanRepository {
	return &budgetPlanRepository{db: db}
}

const budgetPlanColumns = `id, user_id, month, year, base_income, status, created_at, updated_at`

func (r *budgetPlanRepository) scanPlan(row *sql.Row) (*domain.BudgetPlan, error) {
	var p domain.BudgetPlan
	err := row.Scan(&p.ID, &p.UserID, &p.Month, &p.Year, &p.BaseIncome, &p.Status, &p.CreatedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *budgetPlanRepository) GetByPeriod(userID, year, month int) (*domain.BudgetPlan, error) {
	return r.scanPlan(r.db.QueryRow(`
		SELECT `+budgetPlanColumns+`
		FROM budget_plans
		WHERE user_id = $1 AND year = $2 AND month = $3 AND deleted_at IS NULL
	`, userID, year, month))
}

// GetByID scopes on user_id as well as id. Taking the id alone would let one
// user read another user's plan — the same gap that exists today in
// handler/ml.go for forecast job ids.
func (r *budgetPlanRepository) GetByID(userID, id int) (*domain.BudgetPlan, error) {
	return r.scanPlan(r.db.QueryRow(`
		SELECT `+budgetPlanColumns+`
		FROM budget_plans
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
	`, id, userID))
}

func (r *budgetPlanRepository) Create(userID, year, month int, baseIncome int64) (*domain.BudgetPlan, error) {
	var exists bool
	if err := r.db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM budget_plans
			WHERE user_id = $1 AND year = $2 AND month = $3 AND deleted_at IS NULL
		)
	`, userID, year, month).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.ErrConflict
	}

	return r.scanPlan(r.db.QueryRow(`
		INSERT INTO budget_plans (user_id, month, year, base_income)
		VALUES ($1, $2, $3, $4)
		RETURNING `+budgetPlanColumns+`
	`, userID, month, year, baseIncome))
}

func (r *budgetPlanRepository) GetItems(planID int) ([]domain.BudgetPlanItem, error) {
	rows, err := r.db.Query(`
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
// in a state no validation could describe. This is the first place in the repo
// that uses a SQL transaction; every other multi-step operation here runs its
// queries independently.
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

	if _, err := tx.Exec(`UPDATE budget_plans SET updated_at = now() WHERE id = $1`, planID); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *budgetPlanRepository) Activate(planID int) error {
	_, err := r.db.Exec(`
		UPDATE budget_plans SET status = 'ACTIVE', updated_at = now() WHERE id = $1
	`, planID)
	return err
}

// SyncToBudgets writes each plan item into the legacy budgets table as a
// MONTHLY budget, so the existing usage/alert/notification machinery keeps
// working unchanged. Categories present in budgets but absent from the plan
// are left alone: the user may have created those by hand on the old page.
func (r *budgetPlanRepository) SyncToBudgets(userID int, items []domain.BudgetPlanItem) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, it := range items {
		res, err := tx.Exec(`
			UPDATE budgets
			SET limit_amount = $1, updated_at = now()
			WHERE user_id = $2 AND category = $3 AND period = 'MONTHLY' AND deleted_at IS NULL
		`, it.Amount, userID, it.Category)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.Exec(`
				INSERT INTO budgets (user_id, category, period, month, year, limit_amount, alert_threshold)
				VALUES ($1, $2, 'MONTHLY', NULL, NULL, $3, 80)
			`, userID, it.Category, it.Amount); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}
