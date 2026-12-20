package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/financial-planning/internal/domain"
)

type TransactionUseCase struct {
	repo         domain.TransactionRepository
	activityRepo domain.ActivityLogRepository
	// now is the clock recurring schedules are measured against; a field
	// so tests can pin it.
	now func() time.Time
}

func NewTransactionUseCase(repo domain.TransactionRepository, activityRepo domain.ActivityLogRepository) *TransactionUseCase {
	return &TransactionUseCase{repo: repo, activityRepo: activityRepo, now: time.Now}
}

// today is the server's calendar date, in the midnight-UTC form transaction
// dates use.
func (uc *TransactionUseCase) today() time.Time {
	y, m, d := uc.now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// FirstDue is the first occurrence a recurring transaction dated `date`
// books itself: the first one after both its own date and today. Nothing is
// booked retroactively, so a back-dated recurring transaction starts from
// now. Exported so the seeder schedules its templates by the same rule.
func FirstDue(date time.Time, interval string, today time.Time) time.Time {
	return nextOccurrence(date, interval, laterOf(dateOnly(date), dateOnly(today)))
}

func (uc *TransactionUseCase) firstDue(date time.Time, interval string) time.Time {
	return FirstDue(date, interval, uc.today())
}

// scheduleChange decides next_occurrence for an update, resolving omitted
// recurrence fields from the stored row the same way the repository does.
// The schedule is recomputed only when it actually changed (turned on, new
// interval or new date); otherwise the stored date is left alone, so an
// edit to, say, the amount cannot undo the booking job's progress.
func (uc *TransactionUseCase) scheduleChange(current *domain.TransactionResponse, req domain.UpdateTransactionRequest) domain.NextOccurrenceChange {
	recurring := current.IsRecurring
	if req.IsRecurring != nil {
		recurring = *req.IsRecurring
	}
	if !recurring {
		return domain.NextOccurrenceChange{Set: true} // cleared
	}
	interval := current.RecurrenceInterval
	if req.RecurrenceInterval != nil && *req.RecurrenceInterval != "" {
		interval = *req.RecurrenceInterval
	}
	changed := !current.IsRecurring || interval != current.RecurrenceInterval ||
		!dateOnly(req.Date).Equal(dateOnly(current.Date)) || current.NextOccurrence == nil
	if !changed {
		return domain.NextOccurrenceChange{}
	}
	next := uc.firstDue(req.Date, interval)
	return domain.NextOccurrenceChange{Set: true, At: &next}
}

// maxOccurrencesPerRun bounds one template's catch-up in a single run, e.g.
// a daily schedule after the server was down for a long time. The rest is
// booked on the next run.
const maxOccurrencesPerRun = 366

// BookDueRecurring books every occurrence that has fallen due, as an
// ordinary transaction linked to its template, and returns the users who got
// new transactions. Safe to run repeatedly and from several instances: the
// repository re-checks each template under a lock before writing.
func (uc *TransactionUseCase) BookDueRecurring() []int {
	today := uc.today()
	due, err := uc.repo.ListDueRecurring(today)
	if err != nil {
		log.Printf("transaction: ListDueRecurring: %v", err)
		return nil
	}

	seen := map[int]bool{}
	users := []int{}
	for _, t := range due {
		if !validIntervals[t.Interval] {
			log.Printf("transaction: recurring id=%d has unknown interval %q; skipped", t.ID, t.Interval)
			continue
		}
		var dates []time.Time
		next := dateOnly(t.Next)
		for !next.After(today) && len(dates) < maxOccurrencesPerRun {
			dates = append(dates, next)
			next = nextOccurrence(t.Anchor, t.Interval, next)
		}
		ids, err := uc.repo.BookOccurrences(t.ID, t.Next, dates, next)
		if err != nil {
			log.Printf("transaction: BookOccurrences template=%d: %v", t.ID, err)
			continue
		}
		if len(ids) == 0 {
			continue // another run booked it, or the schedule changed
		}
		if uc.activityRepo != nil {
			for i, id := range ids {
				desc := fmt.Sprintf("Booked recurring %s: %s %d on %s", strings.ToLower(t.Interval), t.Category, t.Amount, dates[i].Format("2006-01-02"))
				_ = uc.activityRepo.Log(t.UserID, "CREATE", "transaction", &id, desc)
			}
		}
		if !seen[t.UserID] {
			seen[t.UserID] = true
			users = append(users, t.UserID)
		}
	}
	return users
}

// RunRecurringLoop books due occurrences now and then every interval until
// ctx is done. onBooked runs for each user who got new transactions, so
// budget alerts see recurring spending like any other.
func (uc *TransactionUseCase) RunRecurringLoop(ctx context.Context, interval time.Duration, onBooked func(userID int)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for _, userID := range uc.BookDueRecurring() {
			if onBooked != nil {
				onBooked(userID)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// periodFilter resolves a month given without a year to that month of the
// current year. The repository filters each independently, so a bare month
// would otherwise match May of every year, which no caller means.
func periodFilter(year, month string) (string, string) {
	if month != "" && year == "" {
		year = strconv.Itoa(time.Now().Year())
	}
	return year, month
}

func (uc *TransactionUseCase) GetTransactions(userID, limit, offset int, year, month string) ([]domain.TransactionResponse, int, error) {
	year, month = periodFilter(year, month)
	txs, total, err := uc.repo.GetByUserID(userID, limit, offset, year, month)
	if err != nil {
		log.Printf("transaction: GetTransactions userID=%d: %v", userID, err)
	}
	return txs, total, err
}

var validIntervals = map[string]bool{"DAILY": true, "WEEKLY": true, "MONTHLY": true, "YEARLY": true}

// validateTransaction checks the fields Create and Update share and
// normalises type to upper case.
func validateTransaction(txType *string, amount int, category string, date time.Time) error {
	*txType = strings.ToUpper(*txType)
	if *txType != "INCOME" && *txType != "EXPENSE" {
		return invalidInput("invalid transaction type: must be INCOME or EXPENSE")
	}
	if amount <= 0 {
		return invalidInput("amount must be greater than 0")
	}
	if category == "" {
		return invalidInput("category is required")
	}
	if date.IsZero() {
		return invalidInput("date is required")
	}
	return nil
}

func errBadInterval() error {
	return invalidInput("recurrence_interval must be DAILY, WEEKLY, MONTHLY, or YEARLY when is_recurring is true")
}

func (uc *TransactionUseCase) Create(userID int, req domain.TransactionRequest) (*domain.TransactionResponse, error) {
	if err := validateTransaction(&req.Type, req.Amount, req.Category, req.Date); err != nil {
		return nil, err
	}
	if req.IsRecurring {
		req.RecurrenceInterval = strings.ToUpper(req.RecurrenceInterval)
		if !validIntervals[req.RecurrenceInterval] {
			return nil, errBadInterval()
		}
		next := uc.firstDue(req.Date, req.RecurrenceInterval)
		req.NextOccurrence = &next
	} else {
		req.RecurrenceInterval = "" // an interval means nothing without recurrence
	}
	tx, err := uc.repo.Create(userID, req)
	if err != nil {
		log.Printf("transaction: Create userID=%d category=%s: %v", userID, req.Category, err)
		return nil, err
	}
	if uc.activityRepo != nil {
		desc := fmt.Sprintf("Created %s transaction: %s %.0f", strings.ToLower(req.Type), req.Category, float64(req.Amount))
		_ = uc.activityRepo.Log(userID, "CREATE", "transaction", nil, desc)
	}
	return tx, nil
}

// Update changes recurrence only when the request says so. Turning
// recurrence on needs an interval, exactly as on create; an interval sent on
// its own must still be a valid one.
func (uc *TransactionUseCase) Update(userID, id int, req domain.UpdateTransactionRequest) (*domain.TransactionResponse, error) {
	if err := validateTransaction(&req.Type, req.Amount, req.Category, req.Date); err != nil {
		return nil, err
	}
	if req.RecurrenceInterval != nil {
		v := strings.ToUpper(*req.RecurrenceInterval)
		req.RecurrenceInterval = &v
		if v != "" && !validIntervals[v] {
			return nil, errBadInterval()
		}
	}
	if req.IsRecurring != nil && *req.IsRecurring &&
		(req.RecurrenceInterval == nil || *req.RecurrenceInterval == "") {
		return nil, errBadInterval()
	}

	current, err := uc.repo.GetByID(userID, id)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Printf("transaction: Update GetByID userID=%d id=%d: %v", userID, id, err)
		}
		return nil, err
	}
	tx, err := uc.repo.Update(userID, id, req, uc.scheduleChange(current, req))
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Printf("transaction: Update userID=%d id=%d: %v", userID, id, err)
		}
		return nil, err
	}
	if uc.activityRepo != nil {
		_ = uc.activityRepo.Log(userID, "UPDATE", "transaction", &id, fmt.Sprintf("Updated transaction #%d", id))
	}
	return tx, nil
}

func (uc *TransactionUseCase) Delete(userID, id int) error {
	if err := uc.repo.Delete(userID, id); err != nil {
		log.Printf("transaction: Delete userID=%d id=%d: %v", userID, id, err)
		return err
	}
	if uc.activityRepo != nil {
		_ = uc.activityRepo.Log(userID, "DELETE", "transaction", &id, fmt.Sprintf("Deleted transaction #%d", id))
	}
	return nil
}

func (uc *TransactionUseCase) GetMonthlyExpenses(userID int) (float64, error) {
	v, err := uc.repo.GetMonthlyExpenses(userID)
	if err != nil {
		log.Printf("transaction: GetMonthlyExpenses userID=%d: %v", userID, err)
	}
	return v, err
}

func (uc *TransactionUseCase) GetMonthlyIncome(userID int) (float64, error) {
	v, err := uc.repo.GetMonthlyIncome(userID)
	if err != nil {
		log.Printf("transaction: GetMonthlyIncome userID=%d: %v", userID, err)
	}
	return v, err
}

func (uc *TransactionUseCase) GetMonthlySummary(userID int, months int) ([]domain.MonthlySummaryItem, error) {
	items, err := uc.repo.GetMonthlySummary(userID, months)
	if err != nil {
		log.Printf("transaction: GetMonthlySummary userID=%d months=%d: %v", userID, months, err)
	}
	return items, err
}

func (uc *TransactionUseCase) BulkImport(userID int, items []domain.ImportTransactionRequest) (*domain.ImportResult, error) {
	result := &domain.ImportResult{}
	var valid []domain.TransactionRequest

	for i, item := range items {
		txType := strings.ToUpper(item.Type)
		if txType != "INCOME" && txType != "EXPENSE" {
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: invalid type %q", i+1, item.Type))
			continue
		}
		if item.Amount <= 0 {
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: amount must be > 0", i+1))
			continue
		}
		if item.Category == "" {
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: category is required", i+1))
			continue
		}
		t, err := time.Parse("2006-01-02", item.Date)
		if err != nil {
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: invalid date %q (expected YYYY-MM-DD)", i+1, item.Date))
			continue
		}
		valid = append(valid, domain.TransactionRequest{
			Amount:      int(item.Amount),
			Category:    item.Category,
			Type:        txType,
			Date:        t,
			Description: item.Description,
		})
	}

	if len(valid) > 0 {
		if err := uc.repo.BulkCreate(userID, valid); err != nil {
			log.Printf("transaction: BulkImport BulkCreate userID=%d count=%d: %v", userID, len(valid), err)
			return nil, err
		}
		result.Imported = len(valid)
		if uc.activityRepo != nil {
			_ = uc.activityRepo.Log(userID, "IMPORT", "transaction", nil,
				fmt.Sprintf("Bulk imported %d transactions", result.Imported))
		}
	}
	return result, nil
}
