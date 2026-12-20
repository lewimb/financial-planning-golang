package usecase

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/ml"
)

type sentNotif struct {
	userID     int
	typ        string
	entityType string
	entityID   int
	title      string
	message    string
}

// fakeNotifRepo dedupes the way the database does: by user, type and
// entity among notifications already "sent". It has no separate "exists"
// check, so a use case can only send through the atomic CreateIfNoneSince.
type fakeNotifRepo struct {
	domain.NotificationRepository
	sent  []sentNotif
	since []time.Time // the window each send asked for
	users map[string][]int
	prefs *domain.NotificationPreferences
}

func (f *fakeNotifRepo) CreateIfNoneSince(userID int, typ, entityType string, entityID int, since time.Time, title, message string) (bool, error) {
	f.since = append(f.since, since)
	for _, n := range f.sent {
		if n.userID == userID && n.typ == typ && n.entityID == entityID {
			return false, nil
		}
	}
	f.sent = append(f.sent, sentNotif{userID: userID, typ: typ, entityType: entityType, entityID: entityID, title: title, message: message})
	return true, nil
}

func (f *fakeNotifRepo) GetPreferences(userID int) (*domain.NotificationPreferences, error) {
	if f.prefs == nil {
		return &domain.NotificationPreferences{BudgetAlerts: true}, nil
	}
	return f.prefs, nil
}

func (f *fakeNotifRepo) ListUsersWithPreference(pref string) ([]int, error) {
	return f.users[pref], nil
}

type fakeGoals struct {
	domain.GoalRepository
	goals []domain.GoalResponse
}

func (f *fakeGoals) GetAll(userID int, active bool) ([]domain.GoalResponse, error) { return f.goals, nil }

type fakeSummaryRepo struct {
	domain.TransactionRepository
	summary  domain.PeriodSummary
	from, to time.Time
}

func (f *fakeSummaryRepo) GetPeriodSummary(userID int, from, to time.Time) (*domain.PeriodSummary, error) {
	f.from, f.to = from, to
	s := f.summary
	return &s, nil
}

type fakeAnomalies struct {
	byMonth map[string][]ml.AnomalyRecord
	err     error
	asked   []string
}

func (f *fakeAnomalies) GetAnomaly(userID int, year, month string) (*ml.AnomalyResponse, error) {
	f.asked = append(f.asked, year+"-"+month)
	if f.err != nil {
		return nil, f.err
	}
	return &ml.AnomalyResponse{Anomalies: f.byMonth[year+"-"+month]}, nil
}

// notifUC builds the use case with its clock pinned to `at` (local time).
func notifUC(at string, repo *fakeNotifRepo, goals *fakeGoals, tx *fakeSummaryRepo, an *fakeAnomalies) *NotificationUseCase {
	if goals == nil {
		goals = &fakeGoals{}
	}
	if tx == nil {
		tx = &fakeSummaryRepo{}
	}
	if an == nil {
		an = &fakeAnomalies{}
	}
	uc := NewNotificationUseCase(repo, nil, goals, tx, an)
	t, _ := time.ParseInLocation("2006-01-02 15:04", at, time.Local)
	uc.now = func() time.Time { return t }
	return uc
}

func TestBudgetAlertsSendEachBreachedBudgetOnceADay(t *testing.T) {
	repo := &fakeNotifRepo{}
	uc := notifUC("2026-11-14 09:00", repo, nil, nil, nil)
	uc.budgetRepo = &fakeChatBudgets{usage: []domain.BudgetUsage{
		{BudgetID: 1, Category: "Makanan", Percentage: 120, Status: "EXCEEDED"},
		{BudgetID: 2, Category: "Transport", Percentage: 85, Status: "WARNING"},
		{BudgetID: 3, Category: "Hiburan", Percentage: 10, Status: "SAFE"},
	}}

	uc.CheckBudgetAlerts(5)
	uc.CheckBudgetAlerts(5) // a second transaction the same day sends nothing new

	if len(repo.sent) != 2 {
		t.Fatalf("sent %d alerts, want 2 (Makanan and Transport): %+v", len(repo.sent), repo.sent)
	}
	if n := repo.sent[0]; n.userID != 5 || n.typ != domain.NotifBudgetExceeded || n.entityType != "budget" ||
		n.entityID != 1 || n.title != "Budget exceeded: Makanan" {
		t.Errorf("exceeded alert = %+v", n)
	}
	if n := repo.sent[1]; n.typ != domain.NotifBudgetWarning || n.entityID != 2 || n.title != "Budget warning: Transport" {
		t.Errorf("warning alert = %+v", n)
	}
	wantSince := uc.now().Add(-24 * time.Hour)
	for _, s := range repo.since {
		if !s.Equal(wantSince) {
			t.Errorf("deduplicated since %v, want the last 24 hours (%v)", s, wantSince)
		}
	}
}

func TestBudgetAlertsRespectTheUsersPreference(t *testing.T) {
	repo := &fakeNotifRepo{prefs: &domain.NotificationPreferences{BudgetAlerts: false}}
	uc := notifUC("2026-11-14 09:00", repo, nil, nil, nil)
	uc.budgetRepo = &fakeChatBudgets{usage: []domain.BudgetUsage{
		{BudgetID: 1, Category: "Makanan", Percentage: 120, Status: "EXCEEDED"},
	}}
	uc.CheckBudgetAlerts(5)
	if len(repo.sent) != 0 {
		t.Errorf("sent %+v to a user who turned budget alerts off", repo.sent)
	}
}

func TestGoalDeadlineRemindsOncePerGoalInTheLastWeek(t *testing.T) {
	repo := &fakeNotifRepo{}
	goals := &fakeGoals{goals: []domain.GoalResponse{
		{Id: 1, Name: "Laptop", TargetAmount: 10_000_000, CurrentAmount: 4_000_000, Status: "ONGOING", Deadline: day("2026-11-17")},
		{Id: 2, Name: "Trip", TargetAmount: 5_000_000, CurrentAmount: 1_000_000, Status: "ONGOING", Deadline: day("2026-12-30")}, // too far
		{Id: 3, Name: "Bike", TargetAmount: 3_000_000, CurrentAmount: 3_000_000, Status: "COMPLETED", Deadline: day("2026-11-15")},
		{Id: 4, Name: "Phone", TargetAmount: 2_000_000, CurrentAmount: 0, Status: "ONGOING", Deadline: day("2026-11-14")},
	}}
	uc := notifUC("2026-11-14 09:00", repo, goals, nil, nil)

	uc.CheckGoalDeadlines(7)
	uc.CheckGoalDeadlines(7) // a rerun sends nothing new

	if len(repo.sent) != 2 {
		t.Fatalf("sent %d reminders, want 2 (Laptop and Phone): %+v", len(repo.sent), repo.sent)
	}
	laptop := repo.sent[0]
	if laptop.typ != domain.NotifGoalDeadline || laptop.entityID != 1 ||
		laptop.title != "Goal due in 3 days: Laptop" ||
		!strings.Contains(laptop.message, "Rp 4.000.000 of Rp 10.000.000 (40%)") {
		t.Errorf("laptop reminder = %+v", laptop)
	}
	if repo.sent[1].title != "Goal due today: Phone" {
		t.Errorf("phone reminder title = %q", repo.sent[1].title)
	}
}

func TestAnomaliesNotifyRecentMediumAndHighDaysOnce(t *testing.T) {
	repo := &fakeNotifRepo{}
	an := &fakeAnomalies{byMonth: map[string][]ml.AnomalyRecord{
		"2026-11": {
			{Date: "2026-11-12", Amount: 2_500_000, Severity: "high"},
			{Date: "2026-11-13", Amount: 900_000, Severity: "low"},     // too mild
			{Date: "2026-11-02", Amount: 1_800_000, Severity: "medium"}, // older than a week
		},
	}}
	uc := notifUC("2026-11-14 09:00", repo, nil, nil, an)

	uc.CheckAnomalies(7)
	uc.CheckAnomalies(7)

	if len(repo.sent) != 1 {
		t.Fatalf("sent %d, want 1: %+v", len(repo.sent), repo.sent)
	}
	if n := repo.sent[0]; n.typ != domain.NotifAnomaly || n.entityID != 20261112 ||
		!strings.Contains(n.message, "Rp 2.500.000") {
		t.Errorf("anomaly notification = %+v", n)
	}
}

func TestAnomaliesEarlyInMonthAlsoCheckLastMonth(t *testing.T) {
	repo := &fakeNotifRepo{}
	an := &fakeAnomalies{byMonth: map[string][]ml.AnomalyRecord{
		"2026-10": {{Date: "2026-10-30", Amount: 3_000_000, Severity: "high"}},
	}}
	uc := notifUC("2026-11-03 09:00", repo, nil, nil, an)

	uc.CheckAnomalies(7)
	if len(an.asked) != 2 || len(repo.sent) != 1 || repo.sent[0].entityID != 20261030 {
		t.Errorf("asked %v, sent %+v; want both months and the Oct 30 anomaly", an.asked, repo.sent)
	}
}

func TestAnomaliesSkipQuietlyWhenMLIsDown(t *testing.T) {
	repo := &fakeNotifRepo{}
	uc := notifUC("2026-11-14 09:00", repo, nil, nil, &fakeAnomalies{err: errors.New("ML service unavailable")})
	uc.CheckAnomalies(7)
	if len(repo.sent) != 0 {
		t.Errorf("sent %+v while ML was down", repo.sent)
	}
}

func TestWeeklySummaryCoversLastMondayToSundayOnce(t *testing.T) {
	repo := &fakeNotifRepo{}
	tx := &fakeSummaryRepo{summary: domain.PeriodSummary{
		Income: 8_000_000, Expense: 2_345_678, Count: 9, TopCategory: "Makanan", TopCategorySpend: 1_200_000,
	}}
	// Saturday 14 Nov 2026: last full week is Mon 2 – Sun 8 Nov.
	uc := notifUC("2026-11-14 09:00", repo, nil, tx, nil)

	uc.SendWeeklySummary(7)
	uc.SendWeeklySummary(7)

	if !tx.from.Equal(day("2026-11-02")) || !tx.to.Equal(day("2026-11-09")) {
		t.Errorf("summed %s..%s, want 2026-11-02..2026-11-09", tx.from.Format("2006-01-02"), tx.to.Format("2006-01-02"))
	}
	if len(repo.sent) != 1 {
		t.Fatalf("sent %d, want 1", len(repo.sent))
	}
	n := repo.sent[0]
	if n.title != "Your week: 2 Nov – 8 Nov" ||
		n.message != "Income Rp 8.000.000, spending Rp 2.345.678, net Rp 5.654.322. Biggest spending: Makanan (Rp 1.200.000)." {
		t.Errorf("summary = %q / %q", n.title, n.message)
	}
}

func TestWeeklySummarySkipsAnEmptyWeek(t *testing.T) {
	repo := &fakeNotifRepo{}
	uc := notifUC("2026-11-16 09:00", repo, nil, &fakeSummaryRepo{}, nil)
	uc.SendWeeklySummary(7)
	if len(repo.sent) != 0 {
		t.Errorf("sent %+v for a week with no transactions", repo.sent)
	}
}

func TestDailyChecksRunOnlyForUsersWhoOptedIn(t *testing.T) {
	repo := &fakeNotifRepo{users: map[string][]int{
		domain.PrefGoalReminders: {1},
		domain.PrefAnomalyAlerts: {},
		domain.PrefWeeklySummary: {2},
	}}
	goals := &fakeGoals{goals: []domain.GoalResponse{
		{Id: 9, Name: "Laptop", TargetAmount: 10, CurrentAmount: 1, Status: "ONGOING", Deadline: day("2026-11-15")},
	}}
	tx := &fakeSummaryRepo{summary: domain.PeriodSummary{Income: 1, Count: 1}}
	an := &fakeAnomalies{}
	uc := notifUC("2026-11-14 09:00", repo, goals, tx, an)

	uc.RunDailyChecks()

	byUser := map[int]string{}
	for _, n := range repo.sent {
		byUser[n.userID] += n.typ + " "
	}
	if byUser[1] != "GOAL_DEADLINE " || byUser[2] != "WEEKLY_SUMMARY " || len(an.asked) != 0 {
		t.Errorf("sent %v, ML asked %v; want user 1 a goal reminder, user 2 a summary, no anomaly calls", byUser, an.asked)
	}
}

func TestFormatRupiah(t *testing.T) {
	for v, want := range map[float64]string{0: "Rp 0", 999: "Rp 999", 1000: "Rp 1.000", 1234567: "Rp 1.234.567", -50000: "-Rp 50.000"} {
		if got := formatRupiah(v); got != want {
			t.Errorf("formatRupiah(%v) = %q, want %q", v, got, want)
		}
	}
}
