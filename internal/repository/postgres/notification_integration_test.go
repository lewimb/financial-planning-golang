package postgres

import (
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

	// ExistsSince honours its window.
	entity := "goal"
	id := 42
	if err := repo.Create(noPrefs, domain.NotifGoalDeadline, "t", "m", &entity, &id); err != nil {
		t.Fatal(err)
	}
	if ok, _ := repo.ExistsSince(noPrefs, domain.NotifGoalDeadline, 42, time.Now().Add(-time.Hour)); !ok {
		t.Error("ExistsSince missed a notification inside the window")
	}
	if ok, _ := repo.ExistsSince(noPrefs, domain.NotifGoalDeadline, 42, time.Now().Add(time.Hour)); ok {
		t.Error("ExistsSince counted a notification outside the window")
	}
}
