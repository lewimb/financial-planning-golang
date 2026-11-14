package usecase

import "time"

// dateOnly drops the time of day. Transaction dates are calendar days
// (the column is DATE), represented here as midnight UTC.
func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// addMonthsClamped adds months to t, clamping the day to the target month's
// last day: Jan 31 + 1 month is Feb 28 (29 in a leap year).
func addMonthsClamped(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	total := int(m) - 1 + months
	y += total / 12
	mi := total % 12
	if mi < 0 {
		mi += 12
		y--
	}
	month := time.Month(mi + 1)
	if last := time.Date(y, month+1, 0, 0, 0, 0, 0, time.UTC).Day(); d > last {
		d = last
	}
	return time.Date(y, month, d, 0, 0, 0, 0, time.UTC)
}

// occurrence is the k-th occurrence of a schedule that started on anchor
// (k = 0 is the anchor itself). It always counts from the anchor, never from
// the previous occurrence, so a monthly schedule on the 31st runs Jan 31,
// Feb 28, Mar 31 instead of drifting to the 28th. Postgres' date + interval,
// used by migration 000027, gives the same dates.
func occurrence(anchor time.Time, interval string, k int) time.Time {
	a := dateOnly(anchor)
	switch interval {
	case "DAILY":
		return a.AddDate(0, 0, k)
	case "WEEKLY":
		return a.AddDate(0, 0, 7*k)
	case "MONTHLY":
		return addMonthsClamped(a, k)
	case "YEARLY":
		return addMonthsClamped(a, 12*k)
	}
	return time.Time{}
}

// nextOccurrence is the first occurrence (k >= 1) strictly after `after`.
// interval must be one of validIntervals.
func nextOccurrence(anchor time.Time, interval string, after time.Time) time.Time {
	a, after := dateOnly(anchor), dateOnly(after)
	// Start near the answer instead of walking from k = 1, which for a
	// daily schedule years old would take thousands of steps.
	k := 1
	if after.After(a) {
		days := int(after.Sub(a).Hours() / 24)
		switch interval {
		case "DAILY":
			k = days
		case "WEEKLY":
			k = days / 7
		case "MONTHLY":
			k = days/31 - 1
		case "YEARLY":
			k = days/366 - 1
		}
		if k < 1 {
			k = 1
		}
	}
	for {
		if o := occurrence(a, interval, k); o.After(after) {
			return o
		}
		k++
	}
}

// laterOf returns the later of two dates.
func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
