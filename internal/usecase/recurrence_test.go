package usecase

import (
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestOccurrenceClampsToMonthEndWithoutDrifting(t *testing.T) {
	anchor := day("2026-01-31")
	want := []string{"2026-01-31", "2026-02-28", "2026-03-31", "2026-04-30", "2026-05-31"}
	for k, w := range want {
		if got := occurrence(anchor, "MONTHLY", k); !got.Equal(day(w)) {
			t.Errorf("k=%d: %s, want %s", k, got.Format("2006-01-02"), w)
		}
	}
	// Leap day yearly: Feb 29 falls back to Feb 28, then returns to Feb 29.
	leap := day("2024-02-29")
	for k, w := range []string{"2024-02-29", "2025-02-28", "2026-02-28", "2027-02-28", "2028-02-29"} {
		if got := occurrence(leap, "YEARLY", k); !got.Equal(day(w)) {
			t.Errorf("yearly k=%d: %s, want %s", k, got.Format("2006-01-02"), w)
		}
	}
}

func TestNextOccurrence(t *testing.T) {
	tests := []struct {
		anchor, interval, after, want string
	}{
		{"2026-03-10", "DAILY", "2026-03-10", "2026-03-11"},
		{"2026-03-10", "DAILY", "2026-11-14", "2026-11-15"},
		{"2020-01-01", "DAILY", "2026-11-14", "2026-11-15"}, // years old: no slow walk
		{"2026-03-10", "WEEKLY", "2026-03-10", "2026-03-17"},
		{"2026-03-10", "WEEKLY", "2026-03-17", "2026-03-24"}, // strictly after
		{"2026-03-10", "WEEKLY", "2026-03-18", "2026-03-24"},
		{"2026-01-31", "MONTHLY", "2026-01-31", "2026-02-28"},
		{"2026-01-31", "MONTHLY", "2026-02-28", "2026-03-31"},
		{"2026-01-31", "MONTHLY", "2026-11-14", "2026-11-30"},
		{"2010-06-15", "MONTHLY", "2026-11-14", "2026-11-15"},
		{"2024-02-29", "YEARLY", "2026-11-14", "2027-02-28"},
		// A future anchor is the template's own date, already a transaction;
		// the next occurrence is one step after it.
		{"2026-12-01", "MONTHLY", "2026-12-01", "2027-01-01"},
	}
	for _, tt := range tests {
		got := nextOccurrence(day(tt.anchor), tt.interval, day(tt.after))
		if !got.Equal(day(tt.want)) {
			t.Errorf("next(%s %s after %s) = %s, want %s", tt.anchor, tt.interval, tt.after, got.Format("2006-01-02"), tt.want)
		}
	}
}
