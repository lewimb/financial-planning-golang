package postgres

import (
	"database/sql"
	"fmt"
	"math"

	"github.com/financial-planning/internal/domain"
)

type budgetRepository struct {
	db *sql.DB
}

func NewBudgetRepository(db *sql.DB) domain.BudgetRepository {
	return &budgetRepository{db: db}
}

func (r *budgetRepository) GetAll(userID int, category, month, year string) ([]domain.Budget, error) {
	query := `SELECT ` + budgetColumns + ` FROM budgets WHERE user_id = $1 AND deleted_at IS NULL`
	args := []interface{}{userID}
	idx := 2

	if category != "" {
		query += fmt.Sprintf(" AND category = $%d", idx)
		args = append(args, category)
		idx++
	}
	if year != "" {
		// MONTHLY budgets recur every month/year and are never excluded by
		// this filter; only YEARLY budgets are scoped to a specific year.
		query += fmt.Sprintf(" AND (period = 'MONTHLY' OR year = $%d)", idx)
		args = append(args, year)
	}
	// month is intentionally not filterable here: MONTHLY budgets recur (no
	// stored month), and YEARLY budgets never had one either — every row's
	// month column is NULL, so a "month = $n" filter would always exclude
	// everything.
	_ = month

	query += " ORDER BY created_at DESC"

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := []domain.Budget{}
	for rows.Next() {
		var b domain.Budget
		if err := rows.Scan(&b.ID, &b.UserID, &b.Category, &b.Period, &b.Month, &b.Year, &b.LimitAmount, &b.AlertThreshold, &b.BudgetPlanID, &b.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}

const budgetColumns = `id, user_id, category, period, month, year, limit_amount, alert_threshold, budget_plan_id, created_at`

func scanBudget(row *sql.Row) (*domain.Budget, error) {
	var b domain.Budget
	err := row.Scan(&b.ID, &b.UserID, &b.Category, &b.Period, &b.Month, &b.Year, &b.LimitAmount, &b.AlertThreshold, &b.BudgetPlanID, &b.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *budgetRepository) GetByID(userID, id int) (*domain.Budget, error) {
	return scanBudget(r.db.QueryRow(`
		SELECT `+budgetColumns+`
		FROM budgets WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
	`, id, userID))
}

func (r *budgetRepository) GetUsage(userID, month, year int) ([]domain.BudgetUsage, error) {
	prevMonth := month - 1
	prevYear := year
	if prevMonth == 0 {
		prevMonth = 12
		prevYear = year - 1
	}

	rows, err := r.db.Query(`
		SELECT
			b.id, b.category, b.period, b.limit_amount, b.alert_threshold, b.budget_plan_id,
			COALESCE(SUM(CASE
				WHEN (
					(b.period = 'MONTHLY' AND EXTRACT(MONTH FROM t.date) = $2 AND EXTRACT(YEAR FROM t.date) = $3)
					OR (b.period = 'YEARLY' AND EXTRACT(YEAR FROM t.date) = $3)
				) THEN t.amount ELSE 0
			END), 0)::BIGINT AS used,
			COALESCE(SUM(CASE
				WHEN (
					(b.period = 'MONTHLY' AND EXTRACT(MONTH FROM t.date) = $4 AND EXTRACT(YEAR FROM t.date) = $5)
					OR (b.period = 'YEARLY' AND EXTRACT(YEAR FROM t.date) = $5)
				) THEN t.amount ELSE 0
			END), 0)::BIGINT AS prev_used
		FROM budgets b
		LEFT JOIN transactions t
			ON t.user_id = b.user_id
			AND LOWER(t.category) = LOWER(b.category)
			AND t.type = 'EXPENSE'
			AND t.deleted_at IS NULL
		WHERE b.user_id = $1
		AND b.deleted_at IS NULL
		AND (b.period = 'MONTHLY' OR (b.period = 'YEARLY' AND b.year = $3))
		GROUP BY b.id, b.category, b.period, b.limit_amount, b.alert_threshold, b.budget_plan_id
		ORDER BY b.created_at DESC
	`, userID, month, year, prevMonth, prevYear)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	results := []domain.BudgetUsage{}
	for rows.Next() {
		var b domain.BudgetUsage
		var prevUsed int64
		if err := rows.Scan(&b.BudgetID, &b.Category, &b.Period, &b.Limit, &b.AlertThreshold, &b.BudgetPlanID, &b.Used, &prevUsed); err != nil {
			return nil, err
		}

		b.Remaining = b.Limit - b.Used
		if b.Remaining < 0 {
			b.Remaining = 0
		}
		if b.Limit > 0 {
			b.Percentage = math.Round((float64(b.Used) / float64(b.Limit)) * 100)
		}
		if b.Percentage >= 100 {
			b.Status = "EXCEEDED"
		} else if b.Percentage >= float64(b.AlertThreshold) {
			b.Status = "WARNING"
		} else {
			b.Status = "SAFE"
		}
		if prevUsed > 0 {
			b.ChangePercent = math.Round(((float64(b.Used) - float64(prevUsed)) / float64(prevUsed)) * 100)
		} else if b.Used > 0 {
			b.ChangePercent = 100
		}

		results = append(results, b)
	}
	return results, rows.Err()
}

func (r *budgetRepository) Create(userID int, req domain.CreateBudgetRequest) (*domain.Budget, error) {
	var exists bool
	var err error
	if req.Period == "MONTHLY" {
		err = r.db.QueryRow(`
			SELECT EXISTS (
				SELECT 1 FROM budgets
				WHERE user_id = $1 AND category = $2 AND period = 'MONTHLY' AND deleted_at IS NULL
			)
		`, userID, req.Category).Scan(&exists)
	} else {
		err = r.db.QueryRow(`
			SELECT EXISTS (
				SELECT 1 FROM budgets
				WHERE user_id = $1 AND category = $2 AND period = 'YEARLY' AND year = $3 AND deleted_at IS NULL
			)
		`, userID, req.Category, req.Year).Scan(&exists)
	}
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.ErrConflict
	}
	// The EXISTS check above answers the common case; a concurrent create
	// of the same category passes it too and is caught by the unique index.
	b, err := scanBudget(r.db.QueryRow(`
		INSERT INTO budgets (user_id, category, period, month, year, limit_amount, alert_threshold)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+budgetColumns+`
	`, userID, req.Category, req.Period, req.Month, req.Year, req.LimitAmount, req.AlertThreshold))
	if isUniqueViolation(err) {
		return nil, domain.ErrConflict
	}
	return b, err
}

// Update uses NULLIF so a zero or empty field means "leave unchanged".
// Renaming to a category that already has a budget hits the unique index:
// that is a conflict, not a server fault.
func (r *budgetRepository) Update(userID, id, limitAmount, alertThreshold int, category string) (*domain.Budget, error) {
	b, err := scanBudget(r.db.QueryRow(`
		UPDATE budgets
		SET limit_amount = COALESCE(NULLIF($1, 0), limit_amount),
		    alert_threshold = COALESCE(NULLIF($2, 0), alert_threshold),
		    category = COALESCE(NULLIF($3, ''), category),
		    updated_at = NOW()
		WHERE user_id = $4 AND id = $5 AND deleted_at IS NULL
		RETURNING `+budgetColumns+`
	`, limitAmount, alertThreshold, category, userID, id))
	if isUniqueViolation(err) {
		return nil, domain.ErrConflict
	}
	return b, err
}

func (r *budgetRepository) Delete(userID, id int) error {
	result, err := r.db.Exec(`
		UPDATE budgets SET deleted_at = NOW()
		WHERE user_id = $1 AND id = $2 AND deleted_at IS NULL
	`, userID, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}
