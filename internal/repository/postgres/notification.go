package postgres

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/financial-planning/internal/domain"
)

type notificationRepository struct {
	db *sql.DB
}

func NewNotificationRepository(db *sql.DB) domain.NotificationRepository {
	return &notificationRepository{db: db}
}

func (r *notificationRepository) GetByUserID(userID int, unreadOnly bool) ([]domain.Notification, error) {
	query := `
		SELECT id, user_id, type, title, message, entity_type, entity_id, is_read, created_at
		FROM notifications
		WHERE user_id = $1`
	if unreadOnly {
		query += ` AND is_read = FALSE`
	}
	query += ` ORDER BY created_at DESC LIMIT 50`

	rows, err := r.db.Query(query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	notifs := []domain.Notification{}
	for rows.Next() {
		var n domain.Notification
		if err := rows.Scan(&n.ID, &n.UserID, &n.Type, &n.Title, &n.Message,
			&n.EntityType, &n.EntityID, &n.IsRead, &n.CreatedAt); err != nil {
			return nil, err
		}
		notifs = append(notifs, n)
	}
	return notifs, rows.Err()
}

func (r *notificationRepository) Create(userID int, notifType, title, message string, entityType *string, entityID *int) error {
	_, err := r.db.Exec(`
		INSERT INTO notifications (user_id, type, title, message, entity_type, entity_id)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		userID, notifType, title, message, entityType, entityID,
	)
	return err
}

func (r *notificationRepository) MarkRead(id, userID int) error {
	result, err := r.db.Exec(`
		UPDATE notifications SET is_read = TRUE
		WHERE id = $1 AND user_id = $2`,
		id, userID,
	)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *notificationRepository) MarkAllRead(userID int) error {
	_, err := r.db.Exec(`
		UPDATE notifications SET is_read = TRUE
		WHERE user_id = $1 AND is_read = FALSE`,
		userID,
	)
	return err
}

func (r *notificationRepository) Delete(id, userID int) error {
	result, err := r.db.Exec(`
		DELETE FROM notifications WHERE id = $1 AND user_id = $2`,
		id, userID,
	)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *notificationRepository) GetUnreadCount(userID int) (int, error) {
	var count int
	err := r.db.QueryRow(`
		SELECT COUNT(*) FROM notifications
		WHERE user_id = $1 AND is_read = FALSE`,
		userID,
	).Scan(&count)
	return count, err
}

func (r *notificationRepository) GetPreferences(userID int) (*domain.NotificationPreferences, error) {
	var p domain.NotificationPreferences
	err := r.db.QueryRow(`
		SELECT budget_alerts, goal_reminders, anomaly_alerts, weekly_summary, push_enabled
		FROM notification_preferences
		WHERE user_id = $1`,
		userID,
	).Scan(&p.BudgetAlerts, &p.GoalReminders, &p.AnomalyAlerts, &p.WeeklySummary, &p.PushEnabled)
	if err == sql.ErrNoRows {
		return &domain.NotificationPreferences{BudgetAlerts: true, GoalReminders: true, AnomalyAlerts: true}, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *notificationRepository) UpsertPreferences(userID int, prefs domain.NotificationPreferences) error {
	_, err := r.db.Exec(`
		INSERT INTO notification_preferences (user_id, budget_alerts, goal_reminders, anomaly_alerts, weekly_summary, push_enabled, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (user_id) DO UPDATE SET
			budget_alerts  = EXCLUDED.budget_alerts,
			goal_reminders = EXCLUDED.goal_reminders,
			anomaly_alerts = EXCLUDED.anomaly_alerts,
			weekly_summary = EXCLUDED.weekly_summary,
			push_enabled   = EXCLUDED.push_enabled,
			updated_at     = EXCLUDED.updated_at`,
		userID, prefs.BudgetAlerts, prefs.GoalReminders, prefs.AnomalyAlerts,
		prefs.WeeklySummary, prefs.PushEnabled, time.Now(),
	)
	return err
}

// CreateIfNoneSince creates a notification unless the user already got one
// of this type for this entity after since, and reports whether it did.
//
// Checking and then inserting in separate statements lets two callers (two
// transactions saved at once, each running budget alerts) both see nothing
// and both send. So both run in one transaction holding an advisory lock on
// (user, type, entity): a second caller waits for the first to commit, and
// its check then sees the first one's row. A unique index cannot do this,
// because the windows roll.
func (r *notificationRepository) CreateIfNoneSince(userID int, notifType, entityType string, entityID int, since time.Time, title, message string) (bool, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		SELECT pg_advisory_xact_lock(hashtextextended(format('notification:%s:%s:%s', $1::int, $2::text, $3::int), 0))`,
		userID, notifType, entityID,
	); err != nil {
		return false, err
	}
	var exists bool
	if err := tx.QueryRow(`
		SELECT EXISTS(
			SELECT 1 FROM notifications
			WHERE user_id = $1 AND type = $2 AND entity_id = $3 AND created_at > $4
		)`,
		userID, notifType, entityID, since,
	).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	if _, err := tx.Exec(`
		INSERT INTO notifications (user_id, type, title, message, entity_type, entity_id)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		userID, notifType, title, message, entityType, entityID,
	); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// prefColumns maps each selectable preference to its SQL, with the same
// default GetPreferences uses for a user who never saved preferences. Only
// these keys can reach the query, so pref cannot inject SQL.
var prefColumns = map[string]string{
	domain.PrefGoalReminders: "COALESCE(np.goal_reminders, TRUE)",
	domain.PrefAnomalyAlerts: "COALESCE(np.anomaly_alerts, TRUE)",
	domain.PrefWeeklySummary: "COALESCE(np.weekly_summary, FALSE)",
}

func (r *notificationRepository) ListUsersWithPreference(pref string) ([]int, error) {
	col, ok := prefColumns[pref]
	if !ok {
		return nil, fmt.Errorf("unknown notification preference %q", pref)
	}
	rows, err := r.db.Query(`
		SELECT u.id FROM users u
		LEFT JOIN notification_preferences np ON np.user_id = u.id
		WHERE u.deleted_at IS NULL AND ` + col + `
		ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
