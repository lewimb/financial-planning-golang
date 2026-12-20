package postgres

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
)

func TestIntegrationPeriodSummary(t *testing.T) {
	db := openTestDB(t)
	repo := NewTransactionRepository(db)
	user := createTestUser(t, db)
	for _, r := range []domain.TransactionRequest{
		{Amount: 5000000, Category: "Gaji", Type: "INCOME", Date: d("2026-11-02")},
		{Amount: 300000, Category: "Makanan", Type: "EXPENSE", Date: d("2026-11-03")},
		{Amount: 200000, Category: "Makanan", Type: "EXPENSE", Date: d("2026-11-08")},
		{Amount: 400000, Category: "Transport", Type: "EXPENSE", Date: d("2026-11-04")},
		{Amount: 999999, Category: "Makanan", Type: "EXPENSE", Date: d("2026-11-09")}, // next week: excluded
	} {
		if _, err := repo.Create(user, r); err != nil {
			t.Fatal(err)
		}
	}
	s, err := repo.GetPeriodSummary(user, d("2026-11-02"), d("2026-11-09"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Income != 5000000 || s.Expense != 900000 || s.Count != 4 || s.TopCategory != "Makanan" || s.TopCategorySpend != 500000 {
		t.Errorf("summary = %+v", s)
	}
	empty, err := repo.GetPeriodSummary(user, d("2020-01-01"), d("2020-01-08"))
	if err != nil || empty.Count != 0 || empty.TopCategory != "" {
		t.Errorf("empty week = %+v, %v", empty, err)
	}
}

func TestIntegrationUsersByPreferenceUseDefaults(t *testing.T) {
	db := openTestDB(t)
	repo := NewNotificationRepository(db)
	noPrefs := createTestUser(t, db)
	optedOut := createTestUser(t, db)
	if err := repo.UpsertPreferences(optedOut, domain.NotificationPreferences{WeeklySummary: true}); err != nil {
		t.Fatal(err)
	}

	has := func(pref string, id int) bool {
		ids, err := repo.ListUsersWithPreference(pref)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}
	// No saved preferences: the GetPreferences defaults (goal and anomaly
	// on, weekly summary off).
	if !has(domain.PrefGoalReminders, noPrefs) || !has(domain.PrefAnomalyAlerts, noPrefs) || has(domain.PrefWeeklySummary, noPrefs) {
		t.Error("user without saved preferences should get goal and anomaly checks only")
	}
	if has(domain.PrefGoalReminders, optedOut) || !has(domain.PrefWeeklySummary, optedOut) {
		t.Error("saved preferences must be honoured")
	}
	if _, err := repo.ListUsersWithPreference("budget_alerts; DROP TABLE users"); err == nil {
		t.Error("an unknown preference must be refused")
	}

}

// countNotifications counts the user's notifications of one type and entity.
func countNotifications(t *testing.T, db *sql.DB, userID int, notifType string, entityID int) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND type = $2 AND entity_id = $3`,
		userID, notifType, entityID,
	).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIntegrationCreateIfNoneSinceHonoursItsWindow(t *testing.T) {
	db := openTestDB(t)
	repo := NewNotificationRepository(db)
	user := createTestUser(t, db)

	created, err := repo.CreateIfNoneSince(user, domain.NotifGoalDeadline, "goal", 42, time.Now().Add(-time.Hour), "t", "m")
	if err != nil || !created {
		t.Fatalf("first notification: created=%v err=%v, want created", created, err)
	}
	created, err = repo.CreateIfNoneSince(user, domain.NotifGoalDeadline, "goal", 42, time.Now().Add(-time.Hour), "t", "m")
	if err != nil || created {
		t.Errorf("repeat inside the window: created=%v err=%v, want skipped", created, err)
	}
	// A window that starts after the first one was sent does not see it.
	created, err = repo.CreateIfNoneSince(user, domain.NotifGoalDeadline, "goal", 42, time.Now().Add(time.Hour), "t", "m")
	if err != nil || !created {
		t.Errorf("repeat outside the window: created=%v err=%v, want created", created, err)
	}
	if n := countNotifications(t, db, user, domain.NotifGoalDeadline, 42); n != 2 {
		t.Errorf("stored %d notifications, want 2", n)
	}
}

// Two transactions saved at once each start a budget alert check. Both must
// not see "nothing sent yet" and send the same alert twice.
func TestIntegrationConcurrentNotificationsAreSentOnce(t *testing.T) {
	db := openTestDB(t)
	repo := NewNotificationRepository(db)
	user := createTestUser(t, db)

	const n, rounds = 20, 5
	// Open the connections up front: dialing them one by one would space
	// the callers out and hide the race.
	db.SetMaxIdleConns(n)
	conns := make([]*sql.Conn, n)
	for i := range conns {
		c, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		conns[i] = c
	}
	for _, c := range conns {
		c.Close()
	}

	for budget := 1; budget <= rounds; budget++ {
		start := make(chan struct{})
		var wg sync.WaitGroup
		var mu sync.Mutex
		sent := 0
		for range n {
			wg.Go(func() {
				<-start
				created, err := repo.CreateIfNoneSince(user, domain.NotifBudgetExceeded, "budget", budget,
					time.Now().Add(-24*time.Hour), "Budget exceeded: Makanan", "m")
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					t.Errorf("CreateIfNoneSince: %v", err)
				}
				if created {
					sent++
				}
			})
		}
		close(start)
		wg.Wait()

		if stored := countNotifications(t, db, user, domain.NotifBudgetExceeded, budget); sent != 1 || stored != 1 {
			t.Errorf("budget %d: reported %d sent, stored %d; want exactly 1", budget, sent, stored)
		}
	}
}
