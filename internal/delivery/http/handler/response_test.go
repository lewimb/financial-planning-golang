package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

// call runs h on a fresh engine and returns the status and decoded body.
func call(t *testing.T, method, path, body string, register func(r *gin.Engine)) (int, map[string]any) {
	t.Helper()
	r := gin.New()
	r.Use(gin.CustomRecovery(RecoverPanic))
	r.NoRoute(RouteNotFound)
	register(r)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a JSON object: %q", w.Body.String())
	}
	return w.Code, got
}

func handle(fn gin.HandlerFunc) func(r *gin.Engine) {
	return func(r *gin.Engine) { r.Any("/x", fn) }
}

func TestSuccessEnvelope(t *testing.T) {
	tests := []struct {
		name       string
		fn         gin.HandlerFunc
		wantStatus int
		wantJSON   string
	}{
		{"read", func(c *gin.Context) { ok(c, gin.H{"a": 1}) }, 200, `{"data":{"a":1}}`},
		{"nil slice becomes []", func(c *gin.Context) { ok(c, []domain.Budget(nil)) }, 200, `{"data":[]}`},
		{"nothing to return is null", func(c *gin.Context) { done(c, nil, "Deleted") }, 200, `{"data":null,"message":"Deleted"}`},
		{"list with meta", func(c *gin.Context) { okWithMeta(c, []int{1}, gin.H{"total": 9}) }, 200, `{"data":[1],"meta":{"total":9}}`},
		{"created", func(c *gin.Context) { created(c, gin.H{"id": 3}, "Created") }, 201, `{"data":{"id":3},"message":"Created"}`},
		{"accepted", func(c *gin.Context) { accepted(c, gin.H{"job_id": "j"}) }, 202, `{"data":{"job_id":"j"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, got := call(t, "GET", "/x", "", handle(tt.fn))
			if status != tt.wantStatus {
				t.Errorf("status = %d, want %d", status, tt.wantStatus)
			}
			var want map[string]any
			_ = json.Unmarshal([]byte(tt.wantJSON), &want)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("body = %v, want %v", got, want)
			}
		})
	}
}

func TestRespondErrorMapsSentinelsAndHidesServerFaults(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{"validation keeps its message", fmt.Errorf("%w: amount must be > 0", domain.ErrInvalidInput), 400, "invalid input: amount must be > 0"},
		{"not found", domain.ErrNotFound, 404, "not found"},
		{"conflict", domain.ErrConflict, 409, "already exists"},
		{"unauthorized", domain.ErrUnauthorized, 401, "unauthorized"},
		{"server fault is generic", errors.New(`pq: relation "budgets" does not exist`), 500, "internal server error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, got := call(t, "GET", "/x", "", handle(func(c *gin.Context) { respondError(c, tt.err) }))
			if status != tt.wantStatus {
				t.Errorf("status = %d, want %d", status, tt.wantStatus)
			}
			if got["error"] != tt.wantError {
				t.Errorf("error = %v, want %q", got["error"], tt.wantError)
			}
			if _, has := got["data"]; has {
				t.Error("error body must not carry data")
			}
		})
	}
}

func TestUnmatchedRouteAndPanicUseErrorShape(t *testing.T) {
	status, got := call(t, "GET", "/nope", "", handle(func(c *gin.Context) {}))
	if status != 404 || got["error"] != "route not found" {
		t.Errorf("no route: %d %v", status, got)
	}

	status, got = call(t, "GET", "/x", "", handle(func(c *gin.Context) { panic("boom") }))
	if status != 500 || got["error"] != "internal server error" {
		t.Errorf("panic: %d %v", status, got)
	}
}

// --- one real handler end to end, through its use case, on a fake repo ---

type fakeBudgetRepo struct {
	budgets               []domain.Budget
	created               *domain.Budget
	usageMonth, usageYear int
}

func (f *fakeBudgetRepo) GetAll(userID int, category, month, year string) ([]domain.Budget, error) {
	return f.budgets, nil
}
func (f *fakeBudgetRepo) GetByID(userID, id int) (*domain.Budget, error) {
	for i := range f.budgets {
		if f.budgets[i].ID == id && f.budgets[i].UserID == userID {
			return &f.budgets[i], nil
		}
	}
	return nil, domain.ErrNotFound
}
func (f *fakeBudgetRepo) GetUsage(userID, month, year int) ([]domain.BudgetUsage, error) {
	f.usageMonth, f.usageYear = month, year
	return nil, nil // as a driver returns for zero rows
}
func (f *fakeBudgetRepo) Create(userID int, req domain.CreateBudgetRequest) (*domain.Budget, error) {
	f.created = &domain.Budget{ID: 42, UserID: userID, Category: req.Category, Period: req.Period,
		LimitAmount: req.LimitAmount, AlertThreshold: req.AlertThreshold, CreatedAt: time.Now()}
	return f.created, nil
}
func (f *fakeBudgetRepo) Update(userID, id, limitAmount, alertThreshold int, category string) (*domain.Budget, error) {
	return nil, errors.New("connection reset by peer")
}
func (f *fakeBudgetRepo) Delete(userID, id int) error { return nil }

func setTestUser(c *gin.Context, id int) {
	c.Set("claims", utils.MyCustomClaims{Id: id})
}

func budgetRoutes(repo *fakeBudgetRepo) func(r *gin.Engine) {
	h := NewBudgetHandler(usecase.NewBudgetUseCase(repo))
	return func(r *gin.Engine) {
		// Stand-in for the auth middleware: utils.ClaimId reads these claims.
		r.Use(func(c *gin.Context) { setTestUser(c, 7) })
		r.GET("/budgets/usage", h.GetUsage)
		r.GET("/budgets/:id", h.GetByID)
		r.POST("/budgets", h.Create)
		r.PUT("/budgets/:id", h.Update)
		r.DELETE("/budgets/:id", h.Delete)
	}
}

func TestBudgetHandlerSpeaksTheEnvelope(t *testing.T) {
	repo := &fakeBudgetRepo{budgets: []domain.Budget{
		{ID: 1, UserID: 8, Category: "Makanan"},
		{ID: 2, UserID: 7, Category: "Transport"}, // the caller's own, hand-made
	}}

	// Empty usage is [], not null.
	status, got := call(t, "GET", "/budgets/usage?year=2026", "", budgetRoutes(repo))
	if status != 200 || fmt.Sprint(got["data"]) != "[]" {
		t.Errorf("usage: %d %v", status, got)
	}

	// Another user's budget is not found.
	status, got = call(t, "GET", "/budgets/1", "", budgetRoutes(repo))
	if status != 404 {
		t.Errorf("foreign budget: want 404, got %d %v", status, got)
	}

	// Create returns 201 and the budget, in snake_case.
	status, got = call(t, "POST", "/budgets",
		`{"category":"Transport","period":"MONTHLY","limit_amount":500,"alert_threshold":70}`, budgetRoutes(repo))
	if status != 201 {
		t.Fatalf("create: want 201, got %d %v", status, got)
	}
	data, _ := got["data"].(map[string]any)
	if data["id"] != float64(42) || data["limit_amount"] != float64(500) || data["alert_threshold"] != float64(70) {
		t.Errorf("create data = %v", data)
	}
	if _, camel := data["limitAmount"]; camel {
		t.Error("budget keys must be snake_case")
	}

	// Validation failure keeps its message.
	status, got = call(t, "POST", "/budgets", `{"category":"","period":"MONTHLY","limit_amount":1}`, budgetRoutes(repo))
	if status != 400 || got["error"] != "category is required" {
		t.Errorf("validation: %d %v", status, got)
	}

	// A database failure is a generic 500, not a 400 echoing the driver.
	// (Budget 2 is the caller's: Update now reads the budget first, and
	// another user's budget is a 404 before the database is written.)
	status, got = call(t, "PUT", "/budgets/2", `{"limit_amount":1}`, budgetRoutes(repo))
	if status != 500 || got["error"] != "internal server error" {
		t.Errorf("update failure: %d %v", status, got)
	}
}

// A missing month used to reach the query as 0, which matches no
// transaction, so every monthly budget read as unspent.
func TestBudgetUsageDefaultsToTheCurrentPeriod(t *testing.T) {
	repo := &fakeBudgetRepo{}
	now := time.Now()

	if status, got := call(t, "GET", "/budgets/usage", "", budgetRoutes(repo)); status != 200 {
		t.Fatalf("no params: %d %v", status, got)
	}
	if repo.usageMonth != int(now.Month()) || repo.usageYear != now.Year() {
		t.Errorf("queried %d-%d, want the current month %d-%d", repo.usageYear, repo.usageMonth, now.Year(), int(now.Month()))
	}

	call(t, "GET", "/budgets/usage?year=2025&month=3", "", budgetRoutes(repo))
	if repo.usageMonth != 3 || repo.usageYear != 2025 {
		t.Errorf("explicit params: queried %d-%d, want 2025-3", repo.usageYear, repo.usageMonth)
	}

	for _, q := range []string{"?month=13", "?month=0", "?month=x", "?year=x"} {
		if status, _ := call(t, "GET", "/budgets/usage"+q, "", budgetRoutes(repo)); status != 400 {
			t.Errorf("%s: %d, want 400", q, status)
		}
	}
}
