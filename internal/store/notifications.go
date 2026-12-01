package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	DutyNotice        = "duty"
	CleaningEveNotice = "cleaning_eve"
	CleaningDayNotice = "cleaning_day"
)

type Notification struct {
	Kind      string
	Date      string
	Text      string
	ExpiresAt time.Time
}

type PendingNotification struct {
	ID        int64
	ChatID    int64
	TopicID   int64
	Kind      string
	Text      string
	ExpiresAt time.Time
}

func enqueueNotification(ctx context.Context, tx pgx.Tx, chatID int64, n Notification) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO notifications (chat_id, kind, event_date, body, expires_at)
		VALUES ($1, $2, $3::date, $4, $5)
		ON CONFLICT (chat_id, kind, event_date) DO UPDATE SET
			body = EXCLUDED.body, expires_at = EXCLUDED.expires_at, sent_at = NULL, retry_at = now()
		WHERE notifications.kind = 'cleaning_day' AND notifications.body IS DISTINCT FROM EXCLUDED.body`,
		chatID, n.Kind, n.Date, n.Text, n.ExpiresAt)
	return err
}

func (s *Store) DutyCandidates(parent context.Context, date string) ([]int64, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	rows, err := s.pool.Query(ctx, `
		SELECT cs.chat_id FROM chat_settings cs
		WHERE EXISTS (SELECT 1 FROM members m WHERE m.chat_id = cs.chat_id AND m.active)
		AND NOT EXISTS (
			SELECT 1 FROM notifications n WHERE n.chat_id = cs.chat_id AND n.kind = 'duty' AND n.event_date = $1::date
		) ORDER BY cs.chat_id`, date)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ClaimNotification leaves an unsuccessful attempt eligible again in one minute.
func (s *Store) ClaimNotification(parent context.Context) (PendingNotification, bool, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	n := PendingNotification{}
	err := s.pool.QueryRow(ctx, `
		WITH pending AS (
			SELECT notification_id FROM notifications
			WHERE sent_at IS NULL AND retry_at <= now() AND expires_at > now()
			ORDER BY retry_at, notification_id LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE notifications n SET retry_at = now() + interval '1 minute'
		FROM pending p, chat_settings cs
		WHERE n.notification_id = p.notification_id AND n.chat_id = cs.chat_id
		RETURNING n.notification_id, n.chat_id, cs.topic_id, n.kind, n.body, n.expires_at`).
		Scan(&n.ID, &n.ChatID, &n.TopicID, &n.Kind, &n.Text, &n.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return n, false, nil
	}
	return n, err == nil, err
}

func (s *Store) MarkNotificationSent(parent context.Context, id int64) error {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	_, err := s.pool.Exec(ctx, `UPDATE notifications SET sent_at = now() WHERE notification_id = $1`, id)
	return err
}
