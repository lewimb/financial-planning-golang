package domain

import "time"

type TransactionRequest struct {
	Amount             int       `json:"amount"`
	Category           string    `json:"category"`
	Type               string    `json:"type"`
	Date               time.Time `json:"date"`
	Description        string    `json:"description"`
	IsRecurring        bool      `json:"is_recurring"`
	RecurrenceInterval string    `json:"recurrence_interval"`
	// NextOccurrence is set by the use case for a recurring transaction,
	// never by the client.
	NextOccurrence *time.Time `json:"-"`
}

// UpdateTransactionRequest is the PUT body. The recurrence fields are
// pointers: a client that leaves them out (the frontend's edit form does)
// keeps the transaction's current recurrence instead of clearing it.
type UpdateTransactionRequest struct {
	Amount             int       `json:"amount"`
	Category           string    `json:"category"`
	Type               string    `json:"type"`
	Date               time.Time `json:"date"`
	Description        string    `json:"description"`
	IsRecurring        *bool     `json:"is_recurring"`
	RecurrenceInterval *string   `json:"recurrence_interval"`
}

type TransactionResponse struct {
	ID                 int       `json:"id"`
	Amount             float64   `json:"amount"`
	Category           string    `json:"category"`
	Type               string    `json:"type"`
	Date               time.Time `json:"date"`
	Description        string    `json:"description"`
	IsRecurring        bool      `json:"is_recurring"`
	RecurrenceInterval string    `json:"recurrence_interval,omitempty"`
	// NextOccurrence is when a recurring transaction is next booked; null
	// when it does not recur.
	NextOccurrence *time.Time `json:"next_occurrence"`
	// RecurringParentID is set on an occurrence booked from a recurring
	// transaction: the id of that template.
	RecurringParentID *int `json:"recurring_parent_id"`
}

// NextOccurrenceChange tells Update what to do with next_occurrence. The
// zero value keeps the stored date, so an edit that does not touch the
// schedule cannot overwrite a date the booking job just advanced.
type NextOccurrenceChange struct {
	Set bool
	At  *time.Time // nil with Set clears it
}

// RecurringTemplate is a recurring transaction whose next occurrence is
// due, as the booking job sees it.
type RecurringTemplate struct {
	ID          int
	UserID      int
	Amount      int64
	Category    string
	Type        string
	Description string
	Anchor      time.Time // the template's own date; occurrences count from it
	Interval    string
	Next        time.Time
}

// PeriodSummary totals a user's transactions over a date range.
type PeriodSummary struct {
	Income           float64
	Expense          float64
	Count            int
	TopCategory      string
	TopCategorySpend float64
}

type MonthlySummaryItem struct {
	Month   int     `json:"month"`
	Year    int     `json:"year"`
	Income  float64 `json:"income"`
	Expense float64 `json:"expense"`
}

type CategoryBreakdownItem struct {
	Category         string  `json:"category"`
	Label            string  `json:"label"`
	Total            float64 `json:"total"`
	Percentage       float64 `json:"percentage"`
	TransactionCount int     `json:"transaction_count"`
}

type ImportTransactionRequest struct {
	Amount      float64 `json:"amount"`
	Category    string  `json:"category"`
	Type        string  `json:"type"`
	Date        string  `json:"date"`
	Description string  `json:"description"`
}

type ImportResult struct {
	Imported int      `json:"imported"`
	Failed   int      `json:"failed"`
	Errors   []string `json:"errors,omitempty"`
}

type TransactionRepository interface {
	GetByUserID(userID, limit, offset int, year, month string) ([]TransactionResponse, int, error)
	// Create and Update return the row as stored, so callers can hand the
	// client exactly what a later GET would show.
	Create(userID int, req TransactionRequest) (*TransactionResponse, error)
	Update(userID, id int, req UpdateTransactionRequest, next NextOccurrenceChange) (*TransactionResponse, error)
	GetByID(userID, id int) (*TransactionResponse, error)
	// ListDueRecurring returns live recurring templates with next_occurrence
	// on or before today.
	ListDueRecurring(today time.Time) ([]RecurringTemplate, error)
	// BookOccurrences inserts one occurrence per date and moves the
	// template's next_occurrence to next, in one transaction, provided the
	// template is still recurring and still due at expectedNext. Otherwise
	// (another run got there first, or the user changed the schedule) it
	// books nothing and returns no ids.
	BookOccurrences(templateID int, expectedNext time.Time, dates []time.Time, next time.Time) ([]int, error)
	// GetPeriodSummary totals transactions dated from (inclusive) to to
	// (exclusive).
	GetPeriodSummary(userID int, from, to time.Time) (*PeriodSummary, error)
	Delete(userID, id int) error
	GetMonthlyExpenses(userID int) (float64, error)
	GetMonthlyIncome(userID int) (float64, error)
	GetNetSavings(userID int) (float64, error)
	GetIncomeByPeriod(userID, year, month int) (float64, error)
	GetMonthlySummary(userID int, months int) ([]MonthlySummaryItem, error)
	GetYearlySummary(userID, year int) ([]MonthlySummaryItem, error)
	GetCategoryBreakdownDetailed(userID, month, year int) ([]CategoryBreakdownItem, error)
	BulkCreate(userID int, reqs []TransactionRequest) error
}
