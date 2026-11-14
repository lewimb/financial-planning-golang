package usecase

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

type fakeTxUpdateRepo struct {
	domain.TransactionRepository
	current    *domain.TransactionResponse
	updated    *domain.UpdateTransactionRequest
	nextChange domain.NextOccurrenceChange
	created    *domain.TransactionRequest
}

func (f *fakeTxUpdateRepo) GetByID(userID, id int) (*domain.TransactionResponse, error) {
	if f.current == nil {
		return &domain.TransactionResponse{ID: id, Date: time.Now()}, nil
	}
	return f.current, nil
}

func (f *fakeTxUpdateRepo) Update(userID, id int, req domain.UpdateTransactionRequest, next domain.NextOccurrenceChange) (*domain.TransactionResponse, error) {
	f.updated = &req
	f.nextChange = next
	return &domain.TransactionResponse{ID: id}, nil
}

func (f *fakeTxUpdateRepo) Create(userID int, req domain.TransactionRequest) (*domain.TransactionResponse, error) {
	f.created = &req
	return &domain.TransactionResponse{ID: 1}, nil
}

func ptr[T any](v T) *T { return &v }

func validUpdate() domain.UpdateTransactionRequest {
	return domain.UpdateTransactionRequest{Amount: 100, Category: "Makanan", Type: "expense", Date: time.Now()}
}

func TestUpdateTransactionRecurrence(t *testing.T) {
	tests := []struct {
		name      string
		recurring *bool
		interval  *string
		wantErr   bool
	}{
		{"recurrence omitted is left alone", nil, nil, false},
		{"turn on with an interval", ptr(true), ptr("monthly"), false},
		{"turn on without an interval", ptr(true), nil, true},
		{"turn on with an empty interval", ptr(true), ptr(""), true},
		{"turn off", ptr(false), nil, false},
		{"bad interval on its own", nil, ptr("HOURLY"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeTxUpdateRepo{}
			uc := NewTransactionUseCase(repo, nil)
			req := validUpdate()
			req.IsRecurring, req.RecurrenceInterval = tt.recurring, tt.interval

			_, err := uc.Update(7, 1, req)
			if tt.wantErr {
				if !errors.Is(err, domain.ErrInvalidInput) {
					t.Fatalf("want ErrInvalidInput, got %v", err)
				}
				if repo.updated != nil {
					t.Fatal("invalid update reached the repository")
				}
				return
			}
			if err != nil {
				t.Fatalf("Update: %v", err)
			}
			if repo.updated.IsRecurring != tt.recurring {
				// nil must stay nil so the repository keeps the stored value
				if tt.recurring == nil || repo.updated.IsRecurring == nil || *repo.updated.IsRecurring != *tt.recurring {
					t.Errorf("IsRecurring passed as %v, want %v", repo.updated.IsRecurring, tt.recurring)
				}
			}
		})
	}
}

func TestUpdateTransactionNormalisesTypeAndInterval(t *testing.T) {
	repo := &fakeTxUpdateRepo{}
	uc := NewTransactionUseCase(repo, nil)
	req := validUpdate()
	req.IsRecurring, req.RecurrenceInterval = ptr(true), ptr("weekly")

	if _, err := uc.Update(7, 1, req); err != nil {
		t.Fatal(err)
	}
	if repo.updated.Type != "EXPENSE" || *repo.updated.RecurrenceInterval != "WEEKLY" {
		t.Errorf("got type %q interval %q, want EXPENSE and WEEKLY", repo.updated.Type, *repo.updated.RecurrenceInterval)
	}
}

func TestPeriodFilter(t *testing.T) {
	thisYear := strconv.Itoa(time.Now().Year())
	tests := []struct{ year, month, wantYear, wantMonth string }{
		{"", "", "", ""},
		{"2025", "", "2025", ""},
		{"", "5", thisYear, "5"},
		{"2025", "5", "2025", "5"},
	}
	for _, tt := range tests {
		y, m := periodFilter(tt.year, tt.month)
		if y != tt.wantYear || m != tt.wantMonth {
			t.Errorf("periodFilter(%q, %q) = (%q, %q), want (%q, %q)", tt.year, tt.month, y, m, tt.wantYear, tt.wantMonth)
		}
	}
}

// pinned returns a use case whose clock reads 2026-11-14.
func pinned(repo domain.TransactionRepository) *TransactionUseCase {
	uc := NewTransactionUseCase(repo, nil)
	uc.now = func() time.Time { return time.Date(2026, 11, 14, 15, 0, 0, 0, time.Local) }
	return uc
}

func TestCreateRecurringSchedulesFromNowNotRetroactively(t *testing.T) {
	tests := []struct{ date, want string }{
		{"2026-01-31", "2026-11-30"}, // back-dated: next one after today, no catch-up
		{"2026-11-14", "2026-12-14"}, // today
		{"2026-12-05", "2027-01-05"}, // future: the template is the first, next is a month on
	}
	for _, tt := range tests {
		repo := &fakeTxUpdateRepo{}
		_, err := pinned(repo).Create(7, domain.TransactionRequest{
			Amount: 1, Category: "Sewa", Type: "EXPENSE", Date: day(tt.date),
			IsRecurring: true, RecurrenceInterval: "monthly",
		})
		if err != nil {
			t.Fatalf("%s: %v", tt.date, err)
		}
		if got := repo.created.NextOccurrence; got == nil || !got.Equal(day(tt.want)) {
			t.Errorf("date %s: next_occurrence %v, want %s", tt.date, got, tt.want)
		}
	}

	repo := &fakeTxUpdateRepo{}
	pinned(repo).Create(7, domain.TransactionRequest{Amount: 1, Category: "X", Type: "EXPENSE", Date: day("2026-11-14"), RecurrenceInterval: "MONTHLY"})
	if repo.created.NextOccurrence != nil || repo.created.RecurrenceInterval != "" {
		t.Error("a non-recurring transaction must get neither interval nor next occurrence")
	}
}

func TestUpdateRecomputesScheduleOnlyWhenItChanged(t *testing.T) {
	stored := func() *domain.TransactionResponse {
		next := day("2026-12-01")
		return &domain.TransactionResponse{ID: 1, Date: day("2026-10-01"), IsRecurring: true, RecurrenceInterval: "MONTHLY", NextOccurrence: &next}
	}
	base := domain.UpdateTransactionRequest{Amount: 2, Category: "Sewa", Type: "EXPENSE", Date: day("2026-10-01")}

	tests := []struct {
		name     string
		edit     func(*domain.UpdateTransactionRequest)
		wantSet  bool
		wantNext string // "" with wantSet means cleared
	}{
		{"amount only: keep stored date", func(r *domain.UpdateTransactionRequest) {}, false, ""},
		{"same interval resent: keep", func(r *domain.UpdateTransactionRequest) { r.IsRecurring, r.RecurrenceInterval = ptr(true), ptr("MONTHLY") }, false, ""},
		{"new interval: recompute", func(r *domain.UpdateTransactionRequest) { r.RecurrenceInterval = ptr("WEEKLY") }, true, "2026-11-19"},
		{"new date: recompute", func(r *domain.UpdateTransactionRequest) { r.Date = day("2026-10-20") }, true, "2026-11-20"},
		{"turned off: clear", func(r *domain.UpdateTransactionRequest) { r.IsRecurring = ptr(false) }, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeTxUpdateRepo{current: stored()}
			req := base
			tt.edit(&req)
			if _, err := pinned(repo).Update(7, 1, req); err != nil {
				t.Fatalf("Update: %v", err)
			}
			c := repo.nextChange
			if c.Set != tt.wantSet {
				t.Fatalf("Set = %v, want %v", c.Set, tt.wantSet)
			}
			if tt.wantSet && tt.wantNext == "" && c.At != nil {
				t.Errorf("want cleared, got %v", c.At)
			}
			if tt.wantNext != "" && (c.At == nil || !c.At.Equal(day(tt.wantNext))) {
				t.Errorf("next = %v, want %s", c.At, tt.wantNext)
			}
		})
	}

	// Turning recurrence on for a plain transaction schedules it.
	plain := &domain.TransactionResponse{ID: 1, Date: day("2026-11-01")}
	repo := &fakeTxUpdateRepo{current: plain}
	req := base
	req.Date = day("2026-11-01")
	req.IsRecurring, req.RecurrenceInterval = ptr(true), ptr("monthly")
	if _, err := pinned(repo).Update(7, 1, req); err != nil {
		t.Fatal(err)
	}
	if c := repo.nextChange; !c.Set || c.At == nil || !c.At.Equal(day("2026-12-01")) {
		t.Errorf("turned on: %+v, want next 2026-12-01", c)
	}
}

type fakeBookingRepo struct {
	domain.TransactionRepository
	due    []domain.RecurringTemplate
	booked map[int][]time.Time
	next   map[int]time.Time
	skip   map[int]bool // simulate "another run got there first"
}

func (f *fakeBookingRepo) ListDueRecurring(today time.Time) ([]domain.RecurringTemplate, error) {
	return f.due, nil
}

func (f *fakeBookingRepo) BookOccurrences(id int, expected time.Time, dates []time.Time, next time.Time) ([]int, error) {
	if f.skip[id] {
		return nil, nil
	}
	f.booked[id], f.next[id] = dates, next
	ids := make([]int, len(dates))
	for i := range dates {
		ids[i] = 1000 + i
	}
	return ids, nil
}

func TestBookDueRecurringCatchesUpAndReportsUsers(t *testing.T) {
	repo := &fakeBookingRepo{
		booked: map[int][]time.Time{}, next: map[int]time.Time{}, skip: map[int]bool{3: true},
		due: []domain.RecurringTemplate{
			// Server was down: three weekly occurrences are due.
			{ID: 1, UserID: 7, Interval: "WEEKLY", Anchor: day("2026-10-17"), Next: day("2026-10-31")},
			{ID: 2, UserID: 7, Interval: "MONTHLY", Anchor: day("2026-01-14"), Next: day("2026-11-14")},
			{ID: 3, UserID: 8, Interval: "DAILY", Anchor: day("2026-11-01"), Next: day("2026-11-14")},
			{ID: 4, UserID: 9, Interval: "HOURLY", Anchor: day("2026-11-01"), Next: day("2026-11-14")},
		},
	}
	users := pinned(repo).BookDueRecurring()

	want := []string{"2026-10-31", "2026-11-07", "2026-11-14"}
	if got := repo.booked[1]; len(got) != len(want) {
		t.Fatalf("template 1 booked %v, want %v", got, want)
	}
	for i, w := range want {
		if !repo.booked[1][i].Equal(day(w)) {
			t.Errorf("template 1 occurrence %d = %s, want %s", i, repo.booked[1][i].Format("2006-01-02"), w)
		}
	}
	if !repo.next[1].Equal(day("2026-11-21")) {
		t.Errorf("template 1 next = %s, want 2026-11-21", repo.next[1].Format("2006-01-02"))
	}
	if len(repo.booked[2]) != 1 || !repo.next[2].Equal(day("2026-12-14")) {
		t.Errorf("template 2: booked %v next %s", repo.booked[2], repo.next[2].Format("2006-01-02"))
	}
	if _, ok := repo.booked[4]; ok {
		t.Error("a template with an unknown interval must be skipped")
	}
	// User 8's template was booked elsewhere; user 9's was invalid.
	if len(users) != 1 || users[0] != 7 {
		t.Errorf("users = %v, want [7]", users)
	}
}
