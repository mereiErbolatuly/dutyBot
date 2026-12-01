package store

import (
	"context"
	"embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

const queryTimeout = 10 * time.Second

type Member struct {
	UserID   int64  `json:"user_id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	Active   bool   `json:"active"`
	JoinedAt string `json:"joined_at"`
}

type Absence struct {
	ID     int64  `json:"id"`
	UserID int64  `json:"user_id"`
	From   string `json:"from"`
	To     string `json:"to"`
}

type Duty struct {
	UserID int64  `json:"user_id"`
	Status string `json:"status"`
}

type Chat struct {
	Title     string
	Members   map[int64]*Member
	Absences  []Absence
	Duties    map[string][]Duty
	NextAbsID int64
}

type Store struct {
	pool *pgxpool.Pool
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	config.MaxConns = 4
	config.MinConns = 1
	config.MaxConnLifetime = time.Hour

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	if err := applyMigrations(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func applyMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, file := range files {
		sql, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("apply %s: %w", file.Name(), err)
		}
	}
	return nil
}

func (s *Store) Close() {
	s.pool.Close()
}

// Get loads one chat in a read-only transaction. If the chat has not been
// persisted yet, it returns an empty state without creating a database row.
func (s *Store) Get(parent context.Context, chatID int64) (*Chat, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	chat, err := loadChat(ctx, tx, chatID, false)
	if err != nil {
		if err == pgx.ErrNoRows {
			return newChat(), nil
		}
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish reading chat %d: %w", chatID, err)
	}
	return chat, nil
}

// Update locks one chat, loads its state, applies fn and saves all changes in
// a single PostgreSQL transaction.
func (s *Store) Update(parent context.Context, chatID int64, fn func(*Chat) error) error {
	return s.UpdateWithNotification(parent, chatID, func(chat *Chat) (*Notification, error) {
		return nil, fn(chat)
	})
}

func (s *Store) UpdateWithNotification(parent context.Context, chatID int64, fn func(*Chat) (*Notification, error)) error {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO chats (chat_id) VALUES ($1) ON CONFLICT DO NOTHING`, chatID); err != nil {
		return err
	}
	chat, err := loadChat(ctx, tx, chatID, true)
	if err != nil {
		return err
	}
	notification, err := fn(chat)
	if err != nil {
		return err
	}
	if err := saveChat(ctx, tx, chatID, chat); err != nil {
		return err
	}
	if notification != nil {
		if err := enqueueNotification(ctx, tx, chatID, *notification); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit chat %d: %w", chatID, err)
	}
	return nil
}

func (s *Store) ChatIDs(parent context.Context) ([]int64, error) {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT chat_id FROM chats ORDER BY chat_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func newChat() *Chat {
	return &Chat{Members: make(map[int64]*Member), Duties: make(map[string][]Duty), NextAbsID: 1}
}

func loadChat(ctx context.Context, tx pgx.Tx, chatID int64, forUpdate bool) (*Chat, error) {
	chat := newChat()
	query := `SELECT title, next_absence_id FROM chats WHERE chat_id = $1`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	if err := tx.QueryRow(ctx, query, chatID).
		Scan(&chat.Title, &chat.NextAbsID); err != nil {
		return nil, err
	}

	members, err := tx.Query(ctx, `
		SELECT user_id, name, username, active, joined_at::text
		FROM members WHERE chat_id = $1`, chatID)
	if err != nil {
		return nil, err
	}
	for members.Next() {
		member := &Member{}
		if err := members.Scan(&member.UserID, &member.Name, &member.Username, &member.Active, &member.JoinedAt); err != nil {
			members.Close()
			return nil, err
		}
		chat.Members[member.UserID] = member
	}
	if err := members.Err(); err != nil {
		members.Close()
		return nil, err
	}
	members.Close()

	absences, err := tx.Query(ctx, `
		SELECT absence_id, user_id, from_date::text, to_date::text
		FROM absences WHERE chat_id = $1 ORDER BY absence_id`, chatID)
	if err != nil {
		return nil, err
	}
	for absences.Next() {
		var absence Absence
		if err := absences.Scan(&absence.ID, &absence.UserID, &absence.From, &absence.To); err != nil {
			absences.Close()
			return nil, err
		}
		chat.Absences = append(chat.Absences, absence)
	}
	if err := absences.Err(); err != nil {
		absences.Close()
		return nil, err
	}
	absences.Close()

	duties, err := tx.Query(ctx, `
		SELECT duty_date::text, user_id, status
		FROM duties WHERE chat_id = $1 ORDER BY duty_date, duty_id`, chatID)
	if err != nil {
		return nil, err
	}
	for duties.Next() {
		var date string
		var duty Duty
		if err := duties.Scan(&date, &duty.UserID, &duty.Status); err != nil {
			duties.Close()
			return nil, err
		}
		chat.Duties[date] = append(chat.Duties[date], duty)
	}
	if err := duties.Err(); err != nil {
		duties.Close()
		return nil, err
	}
	duties.Close()
	return chat, nil
}

func saveChat(ctx context.Context, tx pgx.Tx, chatID int64, chat *Chat) error {
	if _, err := tx.Exec(ctx, `
		UPDATE chats SET title = $2, next_absence_id = $3, updated_at = now()
		WHERE chat_id = $1`, chatID, chat.Title, chat.NextAbsID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM members WHERE chat_id = $1`, chatID); err != nil {
		return err
	}
	for _, member := range chat.Members {
		if _, err := tx.Exec(ctx, `
			INSERT INTO members (chat_id, user_id, name, username, active, joined_at)
			VALUES ($1, $2, $3, $4, $5, $6::date)`,
			chatID, member.UserID, member.Name, member.Username, member.Active, member.JoinedAt); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM absences WHERE chat_id = $1`, chatID); err != nil {
		return err
	}
	for _, absence := range chat.Absences {
		if _, err := tx.Exec(ctx, `
			INSERT INTO absences (chat_id, absence_id, user_id, from_date, to_date)
			VALUES ($1, $2, $3, $4::date, $5::date)`,
			chatID, absence.ID, absence.UserID, absence.From, absence.To); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM duties WHERE chat_id = $1`, chatID); err != nil {
		return err
	}
	for date, duties := range chat.Duties {
		for _, duty := range duties {
			if _, err := tx.Exec(ctx, `
				INSERT INTO duties (chat_id, duty_date, user_id, status)
				VALUES ($1, $2::date, $3, $4)`, chatID, date, duty.UserID, duty.Status); err != nil {
				return err
			}
		}
	}
	return nil
}
