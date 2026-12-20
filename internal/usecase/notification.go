package usecase

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/ml"
)

// anomalySource is the part of MLUseCase the anomaly check needs.
type anomalySource interface {
	GetAnomaly(userID int, year, month string) (*ml.AnomalyResponse, error)
}

type NotificationUseCase struct {
	repo       domain.NotificationRepository
	budgetRepo domain.BudgetRepository
	goalRepo   domain.GoalRepository
	txRepo     domain.TransactionRepository
	anomalies  anomalySource
	now        func() time.Time
	// lastDaily is the date the daily checks last ran in this process.
	lastDaily time.Time
}

func NewNotificationUseCase(
	repo domain.NotificationRepository,
	budgetRepo domain.BudgetRepository,
	goalRepo domain.GoalRepository,
	txRepo domain.TransactionRepository,
	anomalies anomalySource,
) *NotificationUseCase {
	return &NotificationUseCase{
		repo: repo, budgetRepo: budgetRepo, goalRepo: goalRepo, txRepo: txRepo,
		anomalies: anomalies, now: time.Now,
	}
}

func (uc *NotificationUseCase) GetNotifications(userID int, unreadOnly bool) ([]domain.Notification, int, error) {
	notifs, err := uc.repo.GetByUserID(userID, unreadOnly)
	if err != nil {
		log.Printf("notification: GetNotifications userID=%d: %v", userID, err)
		return nil, 0, err
	}
	count, err := uc.repo.GetUnreadCount(userID)
	if err != nil {
		log.Printf("notification: GetUnreadCount userID=%d: %v", userID, err)
		return nil, 0, err
	}
	return notifs, count, nil
}

func (uc *NotificationUseCase) MarkRead(id, userID int) error {
	if err := uc.repo.MarkRead(id, userID); err != nil {
		log.Printf("notification: MarkRead id=%d userID=%d: %v", id, userID, err)
		return err
	}
	return nil
}

func (uc *NotificationUseCase) MarkAllRead(userID int) error {
	if err := uc.repo.MarkAllRead(userID); err != nil {
		log.Printf("notification: MarkAllRead userID=%d: %v", userID, err)
		return err
	}
	return nil
}

func (uc *NotificationUseCase) Delete(id, userID int) error {
	if err := uc.repo.Delete(id, userID); err != nil {
		log.Printf("notification: Delete id=%d userID=%d: %v", id, userID, err)
		return err
	}
	return nil
}

func (uc *NotificationUseCase) GetPreferences(userID int) (*domain.NotificationPreferences, error) {
	prefs, err := uc.repo.GetPreferences(userID)
	if err != nil {
		log.Printf("notification: GetPreferences userID=%d: %v", userID, err)
	}
	return prefs, err
}

// UpdatePreferences returns the stored preferences, which is what a later
// GET would show, rather than echoing the request back.
func (uc *NotificationUseCase) UpdatePreferences(userID int, prefs domain.NotificationPreferences) (*domain.NotificationPreferences, error) {
	if err := uc.repo.UpsertPreferences(userID, prefs); err != nil {
		log.Printf("notification: UpdatePreferences userID=%d: %v", userID, err)
		return nil, err
	}
	return uc.GetPreferences(userID)
}

// budgetAlertWindow is how long a budget alert silences a repeat of itself.
const budgetAlertWindow = 24 * time.Hour

// CheckBudgetAlerts inspects current month budget usage and creates
// BUDGET_WARNING or BUDGET_EXCEEDED notifications for thresholds breached,
// once per budget per budgetAlertWindow. Called after transaction mutations,
// often from concurrent goroutines: notify keeps them from sending twice.
func (uc *NotificationUseCase) CheckBudgetAlerts(userID int) {
	now := uc.now()
	prefs, err := uc.repo.GetPreferences(userID)
	if err != nil {
		log.Printf("notification: CheckBudgetAlerts GetPreferences userID=%d: %v", userID, err)
		return
	}
	if !prefs.BudgetAlerts {
		return
	}

	usages, err := uc.budgetRepo.GetUsage(userID, int(now.Month()), now.Year())
	if err != nil {
		log.Printf("notification: CheckBudgetAlerts GetUsage userID=%d: %v", userID, err)
		return
	}

	for _, u := range usages {
		var notifType string
		switch u.Status {
		case "EXCEEDED":
			notifType = "BUDGET_EXCEEDED"
		case "WARNING":
			notifType = "BUDGET_WARNING"
		default:
			continue
		}

		var title, message string
		if notifType == "BUDGET_EXCEEDED" {
			title = fmt.Sprintf("Budget exceeded: %s", u.Category)
			message = fmt.Sprintf("Your %s budget has been exceeded (%.0f%% used).", u.Category, u.Percentage)
		} else {
			title = fmt.Sprintf("Budget warning: %s", u.Category)
			message = fmt.Sprintf("Your %s budget is at %.0f%% — approaching the limit.", u.Category, u.Percentage)
		}
		uc.notify(userID, notifType, "budget", u.BudgetID, now.Add(-budgetAlertWindow), title, message)
	}
}

// Scheduled checks: what each notification toggle promises.
//
//   goal_reminders  GOAL_DEADLINE   an unfinished goal is due within 7 days
//   anomaly_alerts  ANOMALY         the ML service flags a recent day as unusual
//   weekly_summary  WEEKLY_SUMMARY  last Monday–Sunday's income and spending
//
// All are in-app notifications. push_enabled has no UI and no delivery
// channel behind it, so nothing reads it yet.
const (
	goalReminderDays = 7
	// anomalyLookback is how recent a flagged day must be to notify about:
	// older ones are history, not news.
	anomalyLookbackDays = 7
)

// today is the server's calendar date, in the midnight-UTC form used for
// transaction dates.
func (uc *NotificationUseCase) today() time.Time {
	y, m, d := uc.now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// notify creates a notification unless one with the same type and entity
// was created since `since`, which is what makes every check safe to rerun.
// The check and the insert are one atomic step in the repository, so checks
// running at the same time cannot both send.
func (uc *NotificationUseCase) notify(userID int, notifType string, entityType string, entityID int, since time.Time, title, message string) {
	if _, err := uc.repo.CreateIfNoneSince(userID, notifType, entityType, entityID, since, title, message); err != nil {
		log.Printf("notification: CreateIfNoneSince userID=%d type=%s: %v", userID, notifType, err)
	}
}

// CheckGoalDeadlines reminds about each unfinished goal due within the next
// goalReminderDays days, once per goal in that window.
func (uc *NotificationUseCase) CheckGoalDeadlines(userID int) {
	goals, err := uc.goalRepo.GetAll(userID, true)
	if err != nil {
		log.Printf("notification: CheckGoalDeadlines userID=%d: %v", userID, err)
		return
	}
	today := uc.today()
	for _, g := range goals {
		if g.Status == "COMPLETED" || g.CurrentAmount >= g.TargetAmount {
			continue
		}
		daysLeft := int(dateOnly(g.Deadline).Sub(today).Hours() / 24)
		if daysLeft < 0 || daysLeft > goalReminderDays {
			continue
		}
		when := fmt.Sprintf("in %d days", daysLeft)
		switch daysLeft {
		case 0:
			when = "today"
		case 1:
			when = "tomorrow"
		}
		pct := 0.0
		if g.TargetAmount > 0 {
			pct = float64(g.CurrentAmount) / float64(g.TargetAmount) * 100
		}
		uc.notify(userID, domain.NotifGoalDeadline, "goal", g.Id,
			uc.now().AddDate(0, 0, -(goalReminderDays+1)),
			fmt.Sprintf("Goal due %s: %s", when, g.Name),
			fmt.Sprintf("%s is due on %s. You have saved %s of %s (%.0f%%).",
				g.Name, g.Deadline.Format("2 Jan 2006"), formatRupiah(float64(g.CurrentAmount)),
				formatRupiah(float64(g.TargetAmount)), pct))
	}
}

// CheckAnomalies asks the ML service for unusual spending days this month
// (and last month during the first week, so month ends are not missed) and
// notifies about medium and high ones from the last week, once per day. If
// the ML service is down the check is skipped; the next run retries.
func (uc *NotificationUseCase) CheckAnomalies(userID int) {
	today := uc.today()
	months := []time.Time{today}
	if today.Day() <= anomalyLookbackDays {
		months = append(months, today.AddDate(0, -1, 0))
	}
	oldest := today.AddDate(0, 0, -anomalyLookbackDays)
	for _, m := range months {
		res, err := uc.anomalies.GetAnomaly(userID, strconv.Itoa(m.Year()), strconv.Itoa(int(m.Month())))
		if err != nil {
			log.Printf("notification: CheckAnomalies userID=%d: %v", userID, err)
			return
		}
		for _, a := range res.Anomalies {
			if a.Severity != "medium" && a.Severity != "high" {
				continue
			}
			d, err := time.Parse("2006-01-02", a.Date)
			if err != nil || d.Before(oldest) || d.After(today) {
				continue
			}
			// The entity is the day itself, e.g. 20261114.
			key := d.Year()*10000 + int(d.Month())*100 + d.Day()
			uc.notify(userID, domain.NotifAnomaly, "anomaly_day", key,
				uc.now().AddDate(0, 0, -60),
				fmt.Sprintf("Unusual spending on %s", d.Format("2 Jan")),
				fmt.Sprintf("You spent %s on %s, well above your usual daily spending (%s severity).",
					formatRupiah(a.Amount), d.Format("Monday 2 January"), a.Severity))
		}
	}
}

// SendWeeklySummary sums up the last full Monday–Sunday week, once per week.
// A week with no transactions sends nothing.
func (uc *NotificationUseCase) SendWeeklySummary(userID int) {
	today := uc.today()
	thisMonday := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	from, to := thisMonday.AddDate(0, 0, -7), thisMonday

	s, err := uc.txRepo.GetPeriodSummary(userID, from, to)
	if err != nil {
		log.Printf("notification: SendWeeklySummary userID=%d: %v", userID, err)
		return
	}
	if s.Count == 0 {
		return
	}
	msg := fmt.Sprintf("Income %s, spending %s, net %s.",
		formatRupiah(s.Income), formatRupiah(s.Expense), formatRupiah(s.Income-s.Expense))
	if s.TopCategory != "" {
		msg += fmt.Sprintf(" Biggest spending: %s (%s).", s.TopCategory, formatRupiah(s.TopCategorySpend))
	}
	key := from.Year()*10000 + int(from.Month())*100 + from.Day()
	uc.notify(userID, domain.NotifWeeklySummary, "week", key,
		uc.now().AddDate(0, 0, -8),
		fmt.Sprintf("Your week: %s – %s", from.Format("2 Jan"), to.AddDate(0, 0, -1).Format("2 Jan")),
		msg)
}

// RunDailyChecks runs each scheduled check for the users who turned it on.
func (uc *NotificationUseCase) RunDailyChecks() {
	checks := []struct {
		pref string
		run  func(userID int)
	}{
		{domain.PrefGoalReminders, uc.CheckGoalDeadlines},
		{domain.PrefAnomalyAlerts, uc.CheckAnomalies},
		{domain.PrefWeeklySummary, uc.SendWeeklySummary},
	}
	for _, c := range checks {
		users, err := uc.repo.ListUsersWithPreference(c.pref)
		if err != nil {
			log.Printf("notification: ListUsersWithPreference %s: %v", c.pref, err)
			continue
		}
		for _, userID := range users {
			c.run(userID)
		}
	}
}

// RunScheduledChecks runs the daily checks at startup and then on the first
// tick of each new day until ctx is done. A restart reruns them; every check
// deduplicates, so that sends nothing twice.
func (uc *NotificationUseCase) RunScheduledChecks(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if today := uc.today(); !today.Equal(uc.lastDaily) {
			uc.RunDailyChecks()
			uc.lastDaily = today
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// formatRupiah renders an amount the Indonesian way: Rp 1.234.567.
func formatRupiah(v float64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	digits := strconv.FormatInt(int64(v+0.5), 10)
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-Rp " + b.String()
	}
	return "Rp " + b.String()
}
