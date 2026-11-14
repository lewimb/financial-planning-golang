package postgres

import (
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/financial-planning/internal/domain"
)

type transactionRepository struct {
	db *sql.DB
}

func NewTransactionRepository(db *sql.DB) domain.TransactionRepository {
	return &transactionRepository{db: db}
}

// GetByUserID filters by year and month independently: a year alone filters
// to that year. Callers resolve a month without a year (see usecase
// periodFilter); here it would match that month in every year.
func (r *transactionRepository) GetByUserID(userID, limit, offset int, year, month string) ([]domain.TransactionResponse, int, error) {
	where := ` WHERE user_id=$1 AND deleted_at IS NULL`
	args := []interface{}{userID}

	if year != "" {
		yearInt, err := strconv.Atoi(year)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid year: %v", err)
		}
		args = append(args, yearInt)
		where += fmt.Sprintf(` AND EXTRACT(YEAR FROM "date"::date) = $%d`, len(args))
	}
	if month != "" {
		monthInt, err := strconv.Atoi(month)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid month: %v", err)
		}
		args = append(args, monthInt)
		where += fmt.Sprintf(` AND EXTRACT(MONTH FROM "date"::date) = $%d`, len(args))
	}

	countQuery := `SELECT COUNT(*) FROM transactions` + where
	countArgs := append([]interface{}{}, args...)

	query := `SELECT ` + transactionColumns + ` FROM transactions` + where + ` ORDER BY "date" DESC`
	if limit > 0 {
		args = append(args, limit)
		query += fmt.Sprintf(" LIMIT $%d", len(args))
		if offset > 0 {
			args = append(args, offset)
			query += fmt.Sprintf(" OFFSET $%d", len(args))
		}
	}

	var totalCount int
	if err := r.db.QueryRow(countQuery, countArgs...).Scan(&totalCount); err != nil {
		return nil, 0, fmt.Errorf("count query error: %v", err)
	}

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("main query error: %v", err)
	}
	defer rows.Close()

	transactions := []domain.TransactionResponse{}
	for rows.Next() {
		var t domain.TransactionResponse
		if err := rows.Scan(transactionFields(&t)...); err != nil {
			return nil, 0, fmt.Errorf("scan error: %v", err)
		}
		transactions = append(transactions, t)
	}
	return transactions, totalCount, rows.Err()
}

// transactionColumns is read the same way everywhere, so a listed, created,
// updated or fetched row serialises identically.
const transactionColumns = `id, amount, category, type, "date"::date, description, is_recurring, COALESCE(recurrence_interval, ''), next_occurrence, recurring_parent_id`

const transactionReturning = `RETURNING ` + transactionColumns

func transactionFields(t *domain.TransactionResponse) []any {
	return []any{&t.ID, &t.Amount, &t.Category, &t.Type, &t.Date, &t.Description, &t.IsRecurring, &t.RecurrenceInterval, &t.NextOccurrence, &t.RecurringParentID}
}

func scanTransaction(row *sql.Row) (*domain.TransactionResponse, error) {
	var t domain.TransactionResponse
	err := row.Scan(transactionFields(&t)...)
	if err == sql.ErrNoRows {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *transactionRepository) Create(userID int, req domain.TransactionRequest) (*domain.TransactionResponse, error) {
	return scanTransaction(r.db.QueryRow(
		`INSERT INTO transactions (amount, category, type, date, description, user_id, is_recurring, recurrence_interval, next_occurrence)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9)
		 `+transactionReturning,
		req.Amount, req.Category, req.Type, req.Date, req.Description, userID,
		req.IsRecurring, req.RecurrenceInterval, req.NextOccurrence,
	))
}

func (r *transactionRepository) GetByID(userID, id int) (*domain.TransactionResponse, error) {
	return scanTransaction(r.db.QueryRow(`
		SELECT `+transactionColumns+` FROM transactions
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
	`, id, userID))
}

// Update leaves recurrence alone when the request omits it (nil
// IsRecurring). A transaction that ends up not recurring has no interval
// and no next occurrence; otherwise next_occurrence changes only when told.
func (r *transactionRepository) Update(userID, id int, req domain.UpdateTransactionRequest, next domain.NextOccurrenceChange) (*domain.TransactionResponse, error) {
	interval := ""
	if req.RecurrenceInterval != nil {
		interval = *req.RecurrenceInterval
	}
	return scanTransaction(r.db.QueryRow(`
		UPDATE transactions
		SET amount = $1, category = $2, type = $3, date = $4, description = $5,
		    is_recurring = COALESCE($8::boolean, is_recurring),
		    recurrence_interval = CASE
		        WHEN NOT COALESCE($8::boolean, is_recurring) THEN NULL
		        ELSE COALESCE(NULLIF($9::text, ''), recurrence_interval)
		    END,
		    next_occurrence = CASE
		        WHEN NOT COALESCE($8::boolean, is_recurring) THEN NULL
		        WHEN $10::boolean THEN $11::date
		        ELSE next_occurrence
		    END,
		    updated_at = NOW()
		WHERE id = $6 AND user_id = $7 AND deleted_at IS NULL
		`+transactionReturning,
		req.Amount, req.Category, req.Type, req.Date, req.Description, id, userID,
		req.IsRecurring, interval, next.Set, next.At,
	))
}

func (r *transactionRepository) ListDueRecurring(today time.Time) ([]domain.RecurringTemplate, error) {
	rows, err := r.db.Query(`
		SELECT id, user_id, amount, category, type, COALESCE(description, ''), date, recurrence_interval, next_occurrence
		FROM transactions
		WHERE is_recurring AND deleted_at IS NULL
		  AND next_occurrence IS NOT NULL AND next_occurrence <= $1::date
		ORDER BY next_occurrence, id
	`, today)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RecurringTemplate{}
	for rows.Next() {
		var t domain.RecurringTemplate
		if err := rows.Scan(&t.ID, &t.UserID, &t.Amount, &t.Category, &t.Type, &t.Description, &t.Anchor, &t.Interval, &t.Next); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// BookOccurrences locks the template and re-checks it is still recurring and
// still due at expectedNext before writing, so two instances of the job, or
// a user editing the schedule meanwhile, cannot cause a double booking.
func (r *transactionRepository) BookOccurrences(templateID int, expectedNext time.Time, dates []time.Time, next time.Time) ([]int, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var t domain.RecurringTemplate
	var stillRecurring bool
	var current sql.NullTime
	err = tx.QueryRow(`
		SELECT user_id, amount, category, type, COALESCE(description, ''), is_recurring AND deleted_at IS NULL, next_occurrence
		FROM transactions WHERE id = $1
		FOR UPDATE
	`, templateID).Scan(&t.UserID, &t.Amount, &t.Category, &t.Type, &t.Description, &stillRecurring, &current)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !stillRecurring || !current.Valid || !sameDate(current.Time, expectedNext) {
		return nil, nil
	}

	ids := make([]int, 0, len(dates))
	for _, d := range dates {
		var id int
		if err := tx.QueryRow(`
			INSERT INTO transactions (amount, category, type, date, description, user_id, is_recurring, recurring_parent_id)
			VALUES ($1, $2, $3, $4::date, $5, $6, false, $7)
			RETURNING id
		`, t.Amount, t.Category, t.Type, d, t.Description, t.UserID, templateID).Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if _, err := tx.Exec(`UPDATE transactions SET next_occurrence = $1::date WHERE id = $2`, next, templateID); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

func sameDate(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func (r *transactionRepository) GetPeriodSummary(userID int, from, to time.Time) (*domain.PeriodSummary, error) {
	var s domain.PeriodSummary
	if err := r.db.QueryRow(`
		SELECT COALESCE(SUM(amount) FILTER (WHERE type = 'INCOME'), 0),
		       COALESCE(SUM(amount) FILTER (WHERE type = 'EXPENSE'), 0),
		       COUNT(*)
		FROM transactions
		WHERE user_id = $1 AND deleted_at IS NULL AND date >= $2::date AND date < $3::date
	`, userID, from, to).Scan(&s.Income, &s.Expense, &s.Count); err != nil {
		return nil, err
	}
	err := r.db.QueryRow(`
		SELECT category, SUM(amount)
		FROM transactions
		WHERE user_id = $1 AND deleted_at IS NULL AND type = 'EXPENSE'
		  AND date >= $2::date AND date < $3::date
		GROUP BY category
		ORDER BY SUM(amount) DESC, category
		LIMIT 1
	`, userID, from, to).Scan(&s.TopCategory, &s.TopCategorySpend)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return &s, nil
}

func (r *transactionRepository) Delete(userID, id int) error {
	result, err := r.db.Exec(`
		UPDATE transactions SET deleted_at = NOW()
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
	`, id, userID)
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

func (r *transactionRepository) GetMonthlyExpenses(userID int) (float64, error) {
	now := time.Now()
	var total float64
	err := r.db.QueryRow(`
		SELECT COALESCE(SUM(amount),0)
		FROM transactions
		WHERE user_id = $1
		AND EXTRACT(MONTH FROM date) = $2
		AND EXTRACT(YEAR FROM date) = $3
		AND type = 'EXPENSE'
		AND deleted_at IS NULL
	`, userID, int(now.Month()), now.Year()).Scan(&total)
	return total, err
}

func (r *transactionRepository) GetMonthlyIncome(userID int) (float64, error) {
	now := time.Now()
	var total float64
	err := r.db.QueryRow(`
		SELECT COALESCE(SUM(amount),0)
		FROM transactions
		WHERE user_id = $1
		AND EXTRACT(MONTH FROM date) = $2
		AND EXTRACT(YEAR FROM date) = $3
		AND type = 'INCOME'
		AND deleted_at IS NULL
	`, userID, int(now.Month()), now.Year()).Scan(&total)
	return total, err
}

// GetIncomeByPeriod totals INCOME for an explicit year/month rather than the
// server's current month, which is what GetMonthlyIncome does. Budget plans
// can be viewed for any period, so they need the explicit form.
func (r *transactionRepository) GetIncomeByPeriod(userID, year, month int) (float64, error) {
	var total float64
	err := r.db.QueryRow(`
		SELECT COALESCE(SUM(amount), 0)
		FROM transactions
		WHERE user_id = $1
		  AND type = 'INCOME'
		  AND deleted_at IS NULL
		  AND EXTRACT(YEAR FROM date) = $2
		  AND EXTRACT(MONTH FROM date) = $3
	`, userID, year, month).Scan(&total)
	return total, err
}

func (r *transactionRepository) GetMonthlySummary(userID int, months int) ([]domain.MonthlySummaryItem, error) {
	if months <= 0 {
		months = 6
	}
	rows, err := r.db.Query(`
		SELECT
			EXTRACT(MONTH FROM date)::int AS month,
			EXTRACT(YEAR FROM date)::int  AS year,
			COALESCE(SUM(CASE WHEN type = 'INCOME'  THEN amount ELSE 0 END), 0) AS income,
			COALESCE(SUM(CASE WHEN type = 'EXPENSE' THEN amount ELSE 0 END), 0) AS expense
		FROM transactions
		WHERE user_id = $1
		  AND deleted_at IS NULL
		  AND date >= DATE_TRUNC('month', NOW()) - ($2 - 1) * INTERVAL '1 month'
		GROUP BY EXTRACT(YEAR FROM date), EXTRACT(MONTH FROM date)
		ORDER BY year ASC, month ASC
	`, userID, months)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.MonthlySummaryItem{}
	for rows.Next() {
		var item domain.MonthlySummaryItem
		if err := rows.Scan(&item.Month, &item.Year, &item.Income, &item.Expense); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *transactionRepository) GetYearlySummary(userID, year int) ([]domain.MonthlySummaryItem, error) {
	rows, err := r.db.Query(`
		WITH months AS (
			SELECT generate_series(1, 12) AS month
		)
		SELECT
			m.month,
			COALESCE(SUM(CASE WHEN t.type = 'INCOME'  THEN t.amount ELSE 0 END), 0) AS income,
			COALESCE(SUM(CASE WHEN t.type = 'EXPENSE' THEN t.amount ELSE 0 END), 0) AS expense
		FROM months m
		LEFT JOIN transactions t
			ON EXTRACT(MONTH FROM t.date) = m.month
			AND EXTRACT(YEAR FROM t.date) = $2
			AND t.user_id = $1
			AND t.deleted_at IS NULL
		GROUP BY m.month
		ORDER BY m.month
	`, userID, year)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.MonthlySummaryItem{}
	for rows.Next() {
		var item domain.MonthlySummaryItem
		if err := rows.Scan(&item.Month, &item.Income, &item.Expense); err != nil {
			return nil, err
		}
		item.Year = year
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *transactionRepository) GetCategoryBreakdownDetailed(userID, month, year int) ([]domain.CategoryBreakdownItem, error) {
	rows, err := r.db.Query(`
		SELECT
			category,
			SUM(amount)::float8 AS total,
			COUNT(*)::int AS transaction_count
		FROM transactions
		WHERE user_id = $1
		  AND type = 'EXPENSE'
		  AND EXTRACT(MONTH FROM date) = $2
		  AND EXTRACT(YEAR FROM date) = $3
		  AND deleted_at IS NULL
		GROUP BY category
		ORDER BY total DESC
	`, userID, month, year)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.CategoryBreakdownItem{}
	var grandTotal float64
	for rows.Next() {
		var item domain.CategoryBreakdownItem
		if err := rows.Scan(&item.Category, &item.Total, &item.TransactionCount); err != nil {
			return nil, err
		}
		grandTotal += item.Total
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if grandTotal > 0 {
		for i := range items {
			items[i].Percentage = math.Round(items[i].Total/grandTotal*1000) / 10
			items[i].Label = categoryLabel(items[i].Category)
		}
	}
	return items, nil
}

func categoryLabel(cat string) string {
	labels := map[string]string{
		"FOOD":          "Food & Dining",
		"TRANSPORT":     "Transportation",
		"ENTERTAINMENT": "Entertainment",
		"UTILITIES":     "Utilities",
		"SHOPPING":      "Shopping",
		"HEALTH":        "Healthcare",
		"EDUCATION":     "Education",
		"HOUSING":       "Housing",
		"SAVINGS":       "Savings",
		"INCOME":        "Income",
		"INVESTMENT":    "Investment",
		"TRAVEL":        "Travel",
	}
	if l, ok := labels[strings.ToUpper(cat)]; ok {
		return l
	}
	words := strings.Fields(strings.ToLower(cat))
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func (r *transactionRepository) BulkCreate(userID int, reqs []domain.TransactionRequest) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(
		`INSERT INTO transactions (amount, category, type, date, description, user_id, is_recurring, recurrence_interval)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
	)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, req := range reqs {
		if _, err := stmt.Exec(
			req.Amount, req.Category, req.Type, req.Date, req.Description, userID,
			req.IsRecurring, req.RecurrenceInterval,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *transactionRepository) GetNetSavings(userID int) (float64, error) {
	var net float64
	err := r.db.QueryRow(`
		SELECT
		COALESCE(SUM(CASE WHEN type = 'INCOME' THEN amount END), 0) -
		COALESCE(SUM(CASE WHEN type = 'EXPENSE' THEN amount END), 0) AS net_savings
		FROM transactions
		WHERE user_id = $1 AND deleted_at IS NULL
	`, userID).Scan(&net)
	return net, err
}
