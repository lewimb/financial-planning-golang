package usecase

import (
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
