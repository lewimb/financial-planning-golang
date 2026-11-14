package usecase

import (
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
}

func NewTransactionUseCase(repo domain.TransactionRepository, activityRepo domain.ActivityLogRepository) *TransactionUseCase {
	return &TransactionUseCase{repo: repo, activityRepo: activityRepo}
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
	tx, err := uc.repo.Update(userID, id, req)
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
