package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

type ChatSettings struct {
	TopicID  int64
	Cleaning CleaningSchedule
	Water    WaterSchedule
}

type CleaningSchedule struct {
	Date  string `json:"date,omitempty"`
	Round int    `json:"round,omitempty"`
	// The JSON keys remain compatible with reminders sent before the outbox.
	EveQueued   bool                 `json:"eve_sent,omitempty"`
	DayQueued   bool                 `json:"day_sent,omitempty"`
	Assignments []CleaningAssignment `json:"assignments,omitempty"`
	History     []CleaningRecord     `json:"history,omitempty"`
}

type CleaningRecord struct {
	Date        string               `json:"date"`
	Assignments []CleaningAssignment `json:"assignments"`
}

type CleaningAssignment struct {
	UserID   int64  `json:"user_id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	Zone     string `json:"zone"`
}

func (s *Store) Settings(parent context.Context, chatID int64) (ChatSettings, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()

	settings := ChatSettings{}
	err := s.pool.QueryRow(ctx, `SELECT topic_id, cleaning, water FROM chat_settings WHERE chat_id = $1`, chatID).
		Scan(&settings.TopicID, &settings.Cleaning, &settings.Water)
	if errors.Is(err, pgx.ErrNoRows) {
		return settings, nil
	}
	return settings, err
}

func (s *Store) BindTopic(parent context.Context, chatID, topicID int64) error {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO chats (chat_id) VALUES ($1) ON CONFLICT DO NOTHING`, chatID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO chat_settings (chat_id, topic_id) VALUES ($1, $2)
		ON CONFLICT (chat_id) DO UPDATE SET topic_id = EXCLUDED.topic_id`, chatID, topicID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) SaveCleaning(parent context.Context, chatID int64, cleaning CleaningSchedule, notice *Notification) error {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	result, err := tx.Exec(ctx, `UPDATE chat_settings SET cleaning = $2 WHERE chat_id = $1`, chatID, cleaning)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM notifications
		WHERE chat_id = $1 AND kind IN ('cleaning_eve', 'cleaning_day') AND sent_at IS NULL
		  AND event_date::text <> $2`, chatID, cleaning.Date); err != nil {
		return err
	}
	if notice != nil {
		if err := enqueueNotification(ctx, tx, chatID, *notice); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) CleaningCandidates(parent context.Context, today, tomorrow string, remindersDue bool) ([]int64, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()

	rows, err := s.pool.Query(ctx, `
		SELECT chat_id FROM chat_settings WHERE
			(cleaning->>'date' < $1 AND cleaning ? 'assignments')
			OR ($3 AND cleaning->>'date' = $1 AND NOT (cleaning ? 'day_sent'))
			OR ($3 AND cleaning->>'date' = $2 AND NOT (cleaning ? 'eve_sent'))
		ORDER BY chat_id`, today, tomorrow, remindersDue)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
