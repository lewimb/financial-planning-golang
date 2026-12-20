package domain

import "time"

type Notification struct {
	ID         int       `json:"id"`
	UserID     int       `json:"user_id"`
	Type       string    `json:"type"`
	Title      string    `json:"title"`
	Message    string    `json:"message"`
	EntityType *string   `json:"entity_type,omitempty"`
	EntityID   *int      `json:"entity_id,omitempty"`
	IsRead     bool      `json:"is_read"`
	CreatedAt  time.Time `json:"created_at"`
}

// Notification types. The frontend's notification bell labels each one.
const (
	NotifBudgetWarning  = "BUDGET_WARNING"
	NotifBudgetExceeded = "BUDGET_EXCEEDED"
	NotifGoalDeadline   = "GOAL_DEADLINE"
	NotifAnomaly        = "ANOMALY"
	NotifWeeklySummary  = "WEEKLY_SUMMARY"
)

// Preference columns that scheduled checks select users by.
const (
	PrefGoalReminders = "goal_reminders"
	PrefAnomalyAlerts = "anomaly_alerts"
	PrefWeeklySummary = "weekly_summary"
)

type NotificationPreferences struct {
	BudgetAlerts  bool `json:"budget_alerts"`
	GoalReminders bool `json:"goal_reminders"`
	AnomalyAlerts bool `json:"anomaly_alerts"`
	WeeklySummary bool `json:"weekly_summary"`
	PushEnabled   bool `json:"push_enabled"`
}

type NotificationRepository interface {
	GetByUserID(userID int, unreadOnly bool) ([]Notification, error)
	Create(userID int, notifType, title, message string, entityType *string, entityID *int) error
	MarkRead(id, userID int) error
	MarkAllRead(userID int) error
	Delete(id, userID int) error
	GetUnreadCount(userID int) (int, error)
	GetPreferences(userID int) (*NotificationPreferences, error)
	UpsertPreferences(userID int, prefs NotificationPreferences) error
	// CreateIfNoneSince creates a notification unless the user already got
	// one of this type for this entity after since, and reports whether it
	// did. Checking and creating is one atomic step: callers racing on the
	// same notification send it once.
	CreateIfNoneSince(userID int, notifType, entityType string, entityID int, since time.Time, title, message string) (bool, error)
	// ListUsersWithPreference returns live users who have pref turned on,
	// counting users with no saved preferences at the defaults
	// GetPreferences reports. pref is one of the Pref* constants.
	ListUsersWithPreference(pref string) ([]int, error)
}
