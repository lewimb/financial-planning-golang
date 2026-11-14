package usecase

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/ml"
)

type fakeMLTxRepo struct {
	domain.TransactionRepository
}

func (fakeMLTxRepo) GetByUserID(userID, limit, offset int, year, month string) ([]domain.TransactionResponse, int, error) {
	return nil, 0, nil
}

// newForecastUC wires the use case to a stand-in ML service that hands out
// job ids in order and knows only the jobs it handed out.
func newForecastUC(t *testing.T) *MLUseCase {
	t.Helper()
	issued := map[string]bool{}
	next := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/forecast/start"):
			next++
			id := "job-" + string(rune('0'+next))
			issued[id] = true
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"job_id":"` + id + `"}`))
		case strings.HasPrefix(r.URL.Path, "/forecast/status/"):
			id := strings.TrimPrefix(r.URL.Path, "/forecast/status/")
			if !issued[id] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Write([]byte(`{"job_id":"` + id + `","status":"running"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ML_SERVICE_URL", srv.URL)
	return NewMLUseCase(fakeMLTxRepo{}, ml.NewClient())
}

func TestForecastStatusIsOnlyForTheUserWhoStartedIt(t *testing.T) {
	uc := newForecastUC(t)

	job, err := uc.StartForecast(1, 7, "", "")
	if err != nil {
		t.Fatalf("StartForecast: %v", err)
	}

	if got, err := uc.GetForecastStatus(1, job.JobID); err != nil || got.Status != "running" {
		t.Fatalf("owner: status=%v err=%v", got, err)
	}
	if _, err := uc.GetForecastStatus(2, job.JobID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another user: want ErrNotFound, got %v", err)
	}
	if _, err := uc.GetForecastStatus(1, "job-unknown"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown id: want ErrNotFound, got %v", err)
	}
}

func TestForecastJobsExpire(t *testing.T) {
	uc := newForecastUC(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	uc.now = func() time.Time { return start }

	old, _ := uc.StartForecast(1, 7, "", "")
	uc.now = func() time.Time { return start.Add(forecastJobTTL) }

	if _, err := uc.GetForecastStatus(1, old.JobID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("expired job: want ErrNotFound, got %v", err)
	}
	// Starting a new job sweeps the expired one out of memory.
	uc.StartForecast(1, 7, "", "")
	if _, ok := uc.jobs[old.JobID]; ok {
		t.Error("expired job was not dropped")
	}
}

func TestForecastJobGoneFromMLServiceIsNotFound(t *testing.T) {
	uc := newForecastUC(t)
	// Owned by user 1 here, but the ML service never issued it (e.g. it
	// restarted): a 404, not "ML service unavailable".
	uc.rememberJob("job-lost", 1)
	if _, err := uc.GetForecastStatus(1, "job-lost"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

type datedTxRepo struct {
	domain.TransactionRepository
	dates []string
}

func (f datedTxRepo) GetByUserID(userID, limit, offset int, year, month string) ([]domain.TransactionResponse, int, error) {
	out := []domain.TransactionResponse{}
	for _, d := range f.dates {
		t, _ := time.Parse("2006-01-02", d)
		out = append(out, domain.TransactionResponse{Date: t, Amount: 1, Type: "EXPENSE", Category: "FOOD"})
	}
	return out, len(out), nil
}

// A forecast for a period learns from all history up to the end of that
// period, not from that month alone, and tells the ML service the date the
// history runs to.
func TestForecastUsesHistoryUpToThePeriodEnd(t *testing.T) {
	var gotDates []string
	var gotAsOf string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var txs []ml.Transaction
		_ = json.NewDecoder(r.Body).Decode(&txs)
		gotDates = nil
		for _, tx := range txs {
			gotDates = append(gotDates, tx.Date)
		}
		gotAsOf = r.URL.Query().Get("as_of")
		w.Write([]byte(`{"predicted_monthly_spending":1,"confidence":0,"trend":"stable","daily_forecast":[],"insufficient_data":true}`))
	}))
	defer srv.Close()
	t.Setenv("ML_SERVICE_URL", srv.URL)

	repo := datedTxRepo{dates: []string{"2026-06-10", "2026-07-31", "2026-08-01", "2026-11-02"}}
	uc := NewMLUseCase(repo, ml.NewClient())
	uc.now = func() time.Time { return time.Date(2026, 11, 14, 9, 0, 0, 0, time.Local) }

	tests := []struct {
		name, year, month string
		wantDates         string
		wantAsOf          string
	}{
		{"no period: everything, as of today", "", "", "2026-06-10,2026-07-31,2026-08-01,2026-11-02", "2026-11-14"},
		{"past month: up to its end", "2026", "7", "2026-06-10,2026-07-31", "2026-07-31"},
		{"current month: up to today", "2026", "11", "2026-06-10,2026-07-31,2026-08-01,2026-11-02", "2026-11-14"},
		{"month without year: this year", "", "7", "2026-06-10,2026-07-31", "2026-07-31"},
		{"past year alone: up to its end", "2025", "", "", "2025-12-31"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := uc.GetForecast(7, 30, tt.year, tt.month)
			if err != nil {
				t.Fatalf("GetForecast: %v", err)
			}
			if got := strings.Join(gotDates, ","); got != tt.wantDates {
				t.Errorf("sent history %q, want %q", got, tt.wantDates)
			}
			if gotAsOf != tt.wantAsOf {
				t.Errorf("as_of = %q, want %q", gotAsOf, tt.wantAsOf)
			}
			if !res.InsufficientData {
				t.Error("insufficient_data from the ML service was dropped")
			}
		})
	}

	if _, err := uc.GetForecast(7, 30, "2026", "13"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("month 13: want ErrInvalidInput, got %v", err)
	}
}
