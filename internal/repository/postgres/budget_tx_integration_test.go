package postgres

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

func monthlyBudget(category string) domain.CreateBudgetRequest {
	return domain.CreateBudgetRequest{Category: category, Period: "MONTHLY", LimitAmount: 1000, AlertThreshold: 80}
}

func TestIntegrationBudgetConflictsAre409NotRawErrors(t *testing.T) {
	db := openTestDB(t)
	repo := NewBudgetRepository(db)
	user := createTestUser(t, db)

	if _, err := repo.Create(user, monthlyBudget("Makanan")); err != nil {
		t.Fatalf("create Makanan: %v", err)
	}
	transport, err := repo.Create(user, monthlyBudget("Transport"))
	if err != nil {
		t.Fatalf("create Transport: %v", err)
	}

	// Renaming onto an existing category hits budgets_monthly_uniq.
	if _, err := repo.Update(user, transport.ID, 0, 0, "Makanan"); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("rename onto existing category: want ErrConflict, got %v", err)
	}

	// Concurrent creates of one category: the EXISTS check cannot stop
	// them all, the unique index does, and the losers get ErrConflict.
	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, conflicts := 0, 0
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.Create(user, monthlyBudget("Hiburan"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, domain.ErrConflict):
				conflicts++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || conflicts != n-1 {
		t.Errorf("created %d, conflicts %d; want 1 and %d", ok, conflicts, n-1)
	}
}

func TestIntegrationTransactionUpdateKeepsRecurrenceUnlessAsked(t *testing.T) {
	db := openTestDB(t)
	repo := NewTransactionRepository(db)
	user := createTestUser(t, db)
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)

	tx, err := repo.Create(user, domain.TransactionRequest{
		Amount: 500, Category: "Listrik", Type: "EXPENSE", Date: day,
		IsRecurring: true, RecurrenceInterval: "MONTHLY",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	base := domain.UpdateTransactionRequest{Amount: 600, Category: "Listrik", Type: "EXPENSE", Date: day}
	update := func(recurring *bool, interval *string) *domain.TransactionResponse {
		t.Helper()
		req := base
		req.IsRecurring, req.RecurrenceInterval = recurring, interval
		got, err := repo.Update(user, tx.ID, req, domain.NextOccurrenceChange{})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		return got
	}
	yes, no := true, false
	weekly := "WEEKLY"

	// What the frontend's edit form sends: no recurrence fields at all.
	if got := update(nil, nil); !got.IsRecurring || got.RecurrenceInterval != "MONTHLY" || got.Amount != 600 {
		t.Errorf("omitted recurrence: got recurring=%v interval=%q amount=%v, want true MONTHLY 600", got.IsRecurring, got.RecurrenceInterval, got.Amount)
	}
	if got := update(nil, &weekly); got.RecurrenceInterval != "WEEKLY" {
		t.Errorf("interval alone: got %q, want WEEKLY", got.RecurrenceInterval)
	}
	if got := update(&no, nil); got.IsRecurring || got.RecurrenceInterval != "" {
		t.Errorf("turned off: got recurring=%v interval=%q, want false and no interval", got.IsRecurring, got.RecurrenceInterval)
	}
	monthly := "MONTHLY"
	if got := update(&yes, &monthly); !got.IsRecurring || got.RecurrenceInterval != "MONTHLY" {
		t.Errorf("turned on: got recurring=%v interval=%q, want true MONTHLY", got.IsRecurring, got.RecurrenceInterval)
	}
}

func TestIntegrationTransactionYearAndMonthFilterIndependently(t *testing.T) {
	db := openTestDB(t)
	repo := NewTransactionRepository(db)
	user := createTestUser(t, db)

	for _, d := range []time.Time{
		time.Date(2025, 5, 3, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 5, 3, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 6, 3, 0, 0, 0, 0, time.UTC),
	} {
		if _, err := repo.Create(user, domain.TransactionRequest{Amount: 1, Category: "X", Type: "EXPENSE", Date: d}); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		year, month string
		want        int
	}{
		{"", "", 3},
		{"2026", "", 2}, // a year alone used to be ignored
		{"2026", "5", 1},
		{"2025", "5", 1},
		{"", "5", 2}, // the repository itself treats a bare month as every year; the use case adds the year
	}
	for _, tt := range tests {
		txs, total, err := repo.GetByUserID(user, 0, 0, tt.year, tt.month)
		if err != nil {
			t.Fatalf("year=%q month=%q: %v", tt.year, tt.month, err)
		}
		if len(txs) != tt.want || total != tt.want {
			t.Errorf("year=%q month=%q: %d rows (total %d), want %d", tt.year, tt.month, len(txs), total, tt.want)
		}
	}
}
