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
	updated *domain.UpdateTransactionRequest
}

func (f *fakeTxUpdateRepo) Update(userID, id int, req domain.UpdateTransactionRequest) (*domain.TransactionResponse, error) {
	f.updated = &req
	return &domain.TransactionResponse{ID: id}, nil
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
