package postgres

import (
	"sync"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

func d(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func createRecurring(t *testing.T, repo domain.TransactionRepository, user int, anchor, next string) *domain.TransactionResponse {
	t.Helper()
	n := d(next)
	tx, err := repo.Create(user, domain.TransactionRequest{
		Amount: 750000, Category: "Sewa", Type: "EXPENSE", Date: d(anchor), Description: "kos",
		IsRecurring: true, RecurrenceInterval: "MONTHLY", NextOccurrence: &n,
	})
	if err != nil {
		t.Fatalf("create recurring: %v", err)
	}
	return tx
}

func TestIntegrationBookOccurrences(t *testing.T) {
	db := openTestDB(t)
	repo := NewTransactionRepository(db)
	user := createTestUser(t, db)
	tmpl := createRecurring(t, repo, user, "2026-09-05", "2026-10-05")

	if tmpl.NextOccurrence == nil || !tmpl.NextOccurrence.Equal(d("2026-10-05")) {
		t.Fatalf("created template next_occurrence = %v", tmpl.NextOccurrence)
	}

	due, err := repo.ListDueRecurring(d("2026-11-14"))
	if err != nil {
		t.Fatal(err)
	}
	var found *domain.RecurringTemplate
	for i := range due {
		if due[i].ID == tmpl.ID {
			found = &due[i]
		}
	}
	if found == nil || found.Interval != "MONTHLY" || !found.Anchor.Equal(d("2026-09-05")) || found.Amount != 750000 {
		t.Fatalf("ListDueRecurring did not return the template correctly: %+v", found)
	}

	ids, err := repo.BookOccurrences(tmpl.ID, d("2026-10-05"), []time.Time{d("2026-10-05"), d("2026-11-05")}, d("2026-12-05"))
	if err != nil || len(ids) != 2 {
		t.Fatalf("BookOccurrences = %v, %v; want 2 ids", ids, err)
	}
	occ, err := repo.GetByID(user, ids[1])
	if err != nil {
		t.Fatal(err)
	}
	if occ.IsRecurring || occ.RecurringParentID == nil || *occ.RecurringParentID != tmpl.ID ||
		!occ.Date.Equal(d("2026-11-05")) || occ.Amount != 750000 || occ.Description != "kos" {
		t.Errorf("occurrence = %+v; want a plain copy dated 2026-11-05 pointing at the template", occ)
	}
	again, _ := repo.GetByID(user, tmpl.ID)
	if again.NextOccurrence == nil || !again.NextOccurrence.Equal(d("2026-12-05")) {
		t.Errorf("template next = %v, want 2026-12-05", again.NextOccurrence)
	}

	// A stale expectedNext (another run already advanced it) books nothing.
	if ids, err := repo.BookOccurrences(tmpl.ID, d("2026-10-05"), []time.Time{d("2026-10-05")}, d("2026-11-05")); err != nil || len(ids) != 0 {
		t.Errorf("stale run booked %v (err %v), want nothing", ids, err)
	}
}

// Several job instances racing on one due template must book it once.
func TestIntegrationBookOccurrencesOnceUnderConcurrency(t *testing.T) {
	db := openTestDB(t)
	repo := NewTransactionRepository(db)
	user := createTestUser(t, db)
	tmpl := createRecurring(t, repo, user, "2026-10-14", "2026-11-14")

	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids, err := repo.BookOccurrences(tmpl.ID, d("2026-11-14"), []time.Time{d("2026-11-14")}, d("2026-12-14"))
			if err != nil {
				t.Errorf("BookOccurrences: %v", err)
			}
			mu.Lock()
			total += len(ids)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if total != 1 {
		t.Errorf("booked %d occurrences across racing runs, want 1", total)
	}
}

func TestIntegrationScheduleSurvivesAndClearsOnUpdate(t *testing.T) {
	db := openTestDB(t)
	repo := NewTransactionRepository(db)
	user := createTestUser(t, db)
	tmpl := createRecurring(t, repo, user, "2026-09-05", "2026-12-05")
	base := domain.UpdateTransactionRequest{Amount: 800000, Category: "Sewa", Type: "EXPENSE", Date: d("2026-09-05")}

	got, err := repo.Update(user, tmpl.ID, base, domain.NextOccurrenceChange{})
	if err != nil || got.NextOccurrence == nil || !got.NextOccurrence.Equal(d("2026-12-05")) {
		t.Fatalf("plain edit: next = %v err %v, want 2026-12-05 kept", got.NextOccurrence, err)
	}
	moved := d("2027-01-20")
	got, _ = repo.Update(user, tmpl.ID, base, domain.NextOccurrenceChange{Set: true, At: &moved})
	if got.NextOccurrence == nil || !got.NextOccurrence.Equal(moved) {
		t.Errorf("rescheduled: next = %v, want 2027-01-20", got.NextOccurrence)
	}
	off := false
	base.IsRecurring = &off
	got, _ = repo.Update(user, tmpl.ID, base, domain.NextOccurrenceChange{Set: true})
	if got.IsRecurring || got.NextOccurrence != nil {
		t.Errorf("turned off: recurring=%v next=%v, want false and null", got.IsRecurring, got.NextOccurrence)
	}
	if due, _ := repo.ListDueRecurring(d("2030-01-01")); containsTemplate(due, tmpl.ID) {
		t.Error("a template turned off must not be due")
	}

	// A soft-deleted template is never booked either.
	on := true
	monthly := "MONTHLY"
	base.IsRecurring, base.RecurrenceInterval = &on, &monthly
	repo.Update(user, tmpl.ID, base, domain.NextOccurrenceChange{Set: true, At: &moved})
	if err := repo.Delete(user, tmpl.ID); err != nil {
		t.Fatal(err)
	}
	if due, _ := repo.ListDueRecurring(d("2030-01-01")); containsTemplate(due, tmpl.ID) {
		t.Error("a deleted template must not be due")
	}
	if ids, _ := repo.BookOccurrences(tmpl.ID, moved, []time.Time{moved}, d("2027-02-20")); len(ids) != 0 {
		t.Error("BookOccurrences must refuse a deleted template")
	}
}

func containsTemplate(due []domain.RecurringTemplate, id int) bool {
	for _, t := range due {
		if t.ID == id {
			return true
		}
	}
	return false
}
