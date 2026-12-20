package generators

import (
	"testing"
	"time"
)

// series names what a user sees as one repeating item: their salary, or one
// bill such as "Tagihan listrik PLN". Salary descriptions carry the month
// ("Gaji bulan Juli 2026"), so salary is keyed by category alone.
func series(tx TX) string {
	if tx.Category == "Gaji" {
		return tx.Type + "|Gaji"
	}
	return tx.Type + "|" + tx.Category + "|" + tx.Description
}

// The recurring job books an occurrence for every template it finds. The
// seeder used to flag every month's salary and bills as recurring, so each
// user had one template per month for the same salary, and all of them
// booked on the same day: seven salaries on 25 November.
func TestEachRecurringSeriesHasOneTemplateItsLatestRow(t *testing.T) {
	for user, name := range UserNames {
		txs := Generate(user)

		latest := map[string]time.Time{}
		recurringSeries := map[string]bool{}
		for _, tx := range txs {
			k := series(tx)
			if tx.Date.After(latest[k]) {
				latest[k] = tx.Date
			}
			if tx.IsRecurring || tx.RecurrenceInterval != "" {
				recurringSeries[k] = true
			}
		}

		templates := map[string]int{}
		for _, tx := range txs {
			k := series(tx)
			if !tx.IsRecurring {
				if tx.RecurrenceInterval != "" {
					t.Errorf("%s: plain row %q on %s keeps interval %q", name, k, tx.Date.Format("2006-01-02"), tx.RecurrenceInterval)
				}
				continue
			}
			templates[k]++
			if tx.Date.Before(latest[k]) {
				t.Errorf("%s: template %q is dated %s, but the series runs until %s", name, k, tx.Date.Format("2006-01-02"), latest[k].Format("2006-01-02"))
			}
		}

		if len(recurringSeries) == 0 {
			t.Fatalf("%s: no recurring series generated; the test would prove nothing", name)
		}
		for k := range recurringSeries {
			if templates[k] != 1 {
				t.Errorf("%s: series %q has %d templates, want 1", name, k, templates[k])
			}
		}
	}
}

// The job only books templates whose next_occurrence is set, so a seeded
// template without one never repeats. It must be the first due date after
// today, on the template's own day of the month (clamped to short months).
func TestTemplatesAreNextDueAfterToday(t *testing.T) {
	n := time.Now().UTC()
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	monthAhead := today.AddDate(0, 1, 0)

	for user, name := range UserNames {
		for _, tx := range Generate(user) {
			if !tx.IsRecurring {
				if tx.NextOccurrence != nil {
					t.Errorf("%s: plain row %q has a next occurrence", name, series(tx))
				}
				continue
			}
			if tx.NextOccurrence == nil {
				t.Errorf("%s: template %q has no next occurrence, so it would never book", name, series(tx))
				continue
			}
			next := *tx.NextOccurrence
			if !next.After(today) || next.After(monthAhead) {
				t.Errorf("%s: template %q next due %s, want within a month after %s", name, series(tx), next.Format("2006-01-02"), today.Format("2006-01-02"))
			}
			wantDay := tx.Date.Day()
			if last := daysInMonth(next.Year(), next.Month()); wantDay > last {
				wantDay = last
			}
			if next.Day() != wantDay {
				t.Errorf("%s: template %q dated day %d next due on day %d, want %d", name, series(tx), tx.Date.Day(), next.Day(), wantDay)
			}
		}
	}
}
