package postgres

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

func createTestGoal(t *testing.T, repo domain.GoalRepository, userID int, name string, target int) int {
	t.Helper()
	id, err := repo.Create(userID, domain.CreateGoalRequest{
		Name: name, TargetAmount: target, Deadline: time.Now().AddDate(1, 0, 0),
	})
	if err != nil {
		t.Fatalf("create goal %q: %v", name, err)
	}
	return id
}

// Concurrent contributions must add up: none may be lost to another
// writing a stale total, which is what the old set-the-total endpoint did.
func TestIntegrationConcurrentContributionsAddUp(t *testing.T) {
	db := openTestDB(t)
	repo := NewGoalRepository(db)
	user := createTestUser(t, db)
	goal := createTestGoal(t, repo, user, "Laptop", 1_000_000)

	const n, each = 20, 10_000
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- repo.AddContribution(goal, user, each, 1_000_000)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("contribution failed: %v", err)
		}
	}

	g, err := repo.GetByID(goal, user)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if g.CurrentAmount != n*each {
		t.Errorf("current_amount = %d, want %d (contributions were lost)", g.CurrentAmount, n*each)
	}
}

// Two goals share one pool of savings; contributions racing across them
// must not jointly commit more than that pool.
func TestIntegrationConcurrentContributionsCannotOverspend(t *testing.T) {
	db := openTestDB(t)
	repo := NewGoalRepository(db)
	user := createTestUser(t, db)
	goals := []int{
		createTestGoal(t, repo, user, "Laptop", 1_000_000),
		createTestGoal(t, repo, user, "Holiday", 1_000_000),
	}

	const net, each, n = 100_000, 30_000, 10 // room for exactly 3
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, rejected := 0, 0
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(goal int) {
			defer wg.Done()
			err := repo.AddContribution(goal, user, each, net)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, domain.ErrInsufficientSavings):
				rejected++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(goals[i%2])
	}
	wg.Wait()

	if ok != 3 || rejected != n-3 {
		t.Errorf("accepted %d, rejected %d; want 3 and %d", ok, rejected, n-3)
	}
	total, err := repo.GetSavingsTotal(user)
	if err != nil {
		t.Fatalf("GetSavingsTotal: %v", err)
	}
	if total != 3*each {
		t.Errorf("committed %v, want %d (net savings is %d)", total, 3*each, net)
	}
}

func TestIntegrationContributionEdgeCases(t *testing.T) {
	db := openTestDB(t)
	repo := NewGoalRepository(db)
	owner := createTestUser(t, db)
	other := createTestUser(t, db)
	goal := createTestGoal(t, repo, owner, "Bike", 500)

	if err := repo.AddContribution(goal, other, 10, 1_000); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another user's goal: want ErrNotFound, got %v", err)
	}
	if _, err := repo.GetByID(999_999_999, owner); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing goal: want ErrNotFound, got %v", err)
	}

	if err := repo.AddContribution(goal, owner, 500, 1_000); err != nil {
		t.Fatalf("contribution reaching target: %v", err)
	}
	g, _ := repo.GetByID(goal, owner)
	if g.Status != "COMPLETED" {
		t.Errorf("status = %q, want COMPLETED once current_amount reaches target", g.Status)
	}
}
