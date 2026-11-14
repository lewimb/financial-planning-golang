package usecase

import (
	"errors"
	"fmt"
	"log"
	"strconv"
	"sync"
	"time"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/ml"
)

// ErrMLUnavailable is returned when the ML service cannot be reached or returns an error.
var ErrMLUnavailable = errors.New("ML service unavailable")

// MLUseCase orchestrates: fetch transactions from DB → convert → call ML client → return result.
// forecastJobTTL is how long a started forecast job stays pollable. A
// forecast takes up to a minute; an hour leaves room for a slow client.
const forecastJobTTL = time.Hour

type forecastJob struct {
	userID  int
	started time.Time
}

type MLUseCase struct {
	txRepo domain.TransactionRepository
	client *ml.Client

	// jobs records who started each forecast job. The ML service hands out
	// job ids without knowing users, so without this any logged-in user
	// could read another user's forecast by its id. In memory: after a
	// restart, polling an older job is a 404 and the user starts it again.
	jobsMu sync.Mutex
	jobs   map[string]forecastJob
	now    func() time.Time
}

func NewMLUseCase(txRepo domain.TransactionRepository, client *ml.Client) *MLUseCase {
	return &MLUseCase{txRepo: txRepo, client: client, jobs: map[string]forecastJob{}, now: time.Now}
}

// rememberJob records userID as the owner of jobID and drops expired jobs.
func (uc *MLUseCase) rememberJob(jobID string, userID int) {
	uc.jobsMu.Lock()
	defer uc.jobsMu.Unlock()
	now := uc.now()
	for id, j := range uc.jobs {
		if now.Sub(j.started) >= forecastJobTTL {
			delete(uc.jobs, id)
		}
	}
	uc.jobs[jobID] = forecastJob{userID: userID, started: now}
}

// ownsJob reports whether userID started jobID and it has not expired.
func (uc *MLUseCase) ownsJob(jobID string, userID int) bool {
	uc.jobsMu.Lock()
	defer uc.jobsMu.Unlock()
	j, ok := uc.jobs[jobID]
	return ok && j.userID == userID && uc.now().Sub(j.started) < forecastJobTTL
}

// fetchMLTransactions retrieves all non-deleted transactions for the user (scoped to
// the supplied year/month if provided) and converts them to the ML service format.
// limit=0 means no LIMIT clause — all matching rows are returned.
func (uc *MLUseCase) fetchMLTransactions(userID int, year, month string) ([]ml.Transaction, error) {
	return loadMLTransactions(uc.txRepo, userID, year, month)
}

// loadMLTransactions is shared by every use case that sends transaction
// history to the ML service, so the wire format is defined in one place.
func loadMLTransactions(txRepo domain.TransactionRepository, userID int, year, month string) ([]ml.Transaction, error) {
	year, month = periodFilter(year, month)
	txs, _, err := txRepo.GetByUserID(userID, 0, 0, year, month)
	if err != nil {
		log.Printf("ml: fetchMLTransactions userID=%d: %v", userID, err)
		return nil, fmt.Errorf("ml usecase: fetch transactions: %w", err)
	}

	result := make([]ml.Transaction, 0, len(txs))
	for _, t := range txs {
		result = append(result, ml.Transaction{
			Date:     t.Date.UTC().Format("2006-01-02"),
			Amount:   t.Amount,
			Type:     t.Type,
			Category: t.Category,
		})
	}
	return result, nil
}

// GetAnalysis fetches the user's transactions and returns spending analysis from the ML service.
// year and month are optional filters (empty string = no filter).
func (uc *MLUseCase) GetAnalysis(userID int, year, month string) (*ml.AnalysisResponse, error) {
	txs, err := uc.fetchMLTransactions(userID, year, month)
	if err != nil {
		return nil, err
	}
	result, err := uc.client.Analysis(txs)
	if err != nil {
		log.Printf("ml: GetAnalysis userID=%d: %v", userID, err)
		return nil, ErrMLUnavailable
	}
	return result, nil
}

// GetAnomaly fetches the user's transactions and returns anomaly detection results.
// Requires at least 5 unique expense days — returns empty anomaly list otherwise.
func (uc *MLUseCase) GetAnomaly(userID int, year, month string) (*ml.AnomalyResponse, error) {
	txs, err := uc.fetchMLTransactions(userID, year, month)
	if err != nil {
		return nil, err
	}
	result, err := uc.client.Anomaly(txs)
	if err != nil {
		log.Printf("ml: GetAnomaly userID=%d: %v", userID, err)
		return nil, ErrMLUnavailable
	}
	return result, nil
}

// forecastHistory is the history a forecast learns from. Analysis, anomaly
// and insights describe a period, so they read only that period; a forecast
// looks forward, and one month alone is nearly always too little history.
// So a period here means "as of the end of that period": every transaction
// up to then, with asOf set to its last day (or today, if that is later
// than today).
func (uc *MLUseCase) forecastHistory(userID int, year, month string) ([]ml.Transaction, time.Time, error) {
	year, month = periodFilter(year, month)
	today := dateOnly(uc.now())

	all, err := loadMLTransactions(uc.txRepo, userID, "", "")
	if err != nil {
		return nil, time.Time{}, err
	}
	if year == "" {
		return all, today, nil
	}

	y, err := strconv.Atoi(year)
	if err != nil {
		return nil, time.Time{}, invalidInput("year must be a number")
	}
	end := time.Date(y+1, time.January, 1, 0, 0, 0, 0, time.UTC)
	if month != "" {
		m, err := strconv.Atoi(month)
		if err != nil || m < 1 || m > 12 {
			return nil, time.Time{}, invalidInput("month must be 1-12")
		}
		end = time.Date(y, time.Month(m)+1, 1, 0, 0, 0, 0, time.UTC)
	}

	cutoff := end.Format("2006-01-02") // ISO dates compare correctly as strings
	txs := make([]ml.Transaction, 0, len(all))
	for _, t := range all {
		if t.Date < cutoff {
			txs = append(txs, t)
		}
	}
	asOf := today
	if last := end.AddDate(0, 0, -1); last.Before(today) {
		asOf = last
	}
	return txs, asOf, nil
}

// GetForecast returns a daily spending forecast from the user's history up to
// the given period (see forecastHistory). periods controls how many days ahead
// to forecast (1–365, default 30).
func (uc *MLUseCase) GetForecast(userID int, periods int, year, month string) (*ml.ForecastResponse, error) {
	txs, asOf, err := uc.forecastHistory(userID, year, month)
	if err != nil {
		return nil, err
	}
	result, err := uc.client.Forecast(txs, periods, asOf)
	if err != nil {
		log.Printf("ml: GetForecast userID=%d periods=%d: %v", userID, periods, err)
		return nil, ErrMLUnavailable
	}
	return result, nil
}

// GetInsights fetches the user's transactions and returns spending pattern insights.
func (uc *MLUseCase) GetInsights(userID int, year, month string) (*ml.InsightsResponse, error) {
	txs, err := uc.fetchMLTransactions(userID, year, month)
	if err != nil {
		return nil, err
	}
	result, err := uc.client.Insights(txs)
	if err != nil {
		log.Printf("ml: GetInsights userID=%d: %v", userID, err)
		return nil, ErrMLUnavailable
	}
	return result, nil
}

// StartForecast submits an async forecast job to the ML service and returns a job ID.
// Poll GetForecastStatus to retrieve the result.
func (uc *MLUseCase) StartForecast(userID int, periods int, year, month string) (*ml.ForecastJobResponse, error) {
	txs, asOf, err := uc.forecastHistory(userID, year, month)
	if err != nil {
		return nil, err
	}
	result, err := uc.client.ForecastStart(txs, periods, asOf)
	if err != nil {
		log.Printf("ml: StartForecast userID=%d: %v", userID, err)
		return nil, ErrMLUnavailable
	}
	uc.rememberJob(result.JobID, userID)
	return result, nil
}

// GetForecastStatus polls the ML service for the status of a previously started forecast job.
// GetForecastStatus answers only for jobs userID started. Another user's job
// and an unknown or expired one look the same: domain.ErrNotFound, so the
// response does not reveal which job ids exist.
func (uc *MLUseCase) GetForecastStatus(userID int, jobID string) (*ml.ForecastStatusResponse, error) {
	if !uc.ownsJob(jobID, userID) {
		return nil, domain.ErrNotFound
	}
	result, err := uc.client.ForecastStatus(jobID)
	if errors.Is(err, ml.ErrJobNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		log.Printf("ml: GetForecastStatus jobID=%s: %v", jobID, err)
		return nil, ErrMLUnavailable
	}
	return result, nil
}
