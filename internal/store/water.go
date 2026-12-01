package store

import "context"

type WaterSchedule struct {
	Pairs      []WaterPair `json:"pairs,omitempty"`
	NextPairID int64       `json:"next_pair_id,omitempty"`
}

type WaterPair struct {
	ID      int64    `json:"id"`
	UserIDs [2]int64 `json:"user_ids"`
}

// UpdateWater serializes confirmations for the same group.
func (s *Store) UpdateWater(parent context.Context, chatID int64, update func(*WaterSchedule) bool) error {
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	water := WaterSchedule{}
	if err := tx.QueryRow(ctx, `SELECT water FROM chat_settings WHERE chat_id = $1 FOR UPDATE`, chatID).Scan(&water); err != nil {
		return err
	}
	if !update(&water) {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE chat_settings SET water = $2 WHERE chat_id = $1`, chatID, water); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
