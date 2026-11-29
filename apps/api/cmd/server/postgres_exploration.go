package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

type explorationStorage interface {
	load(context.Context, userID) (explorationSnapshot, bool, error)
	save(context.Context, explorationSnapshot) error
	purge(context.Context, userID) error
}

type postgresExploration struct {
	db *sql.DB
}

func openPostgresExploration(ctx context.Context, db *sql.DB) (postgresExploration, error) {
	_, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS user_exploration (
			user_id text PRIMARY KEY,
			snapshot jsonb NOT NULL
		)
	`)
	return postgresExploration{db: db}, err
}

func (storage postgresExploration) load(ctx context.Context, user userID) (explorationSnapshot, bool, error) {
	var snapshot explorationSnapshot
	var data []byte
	err := storage.db.QueryRowContext(ctx, `
		SELECT snapshot FROM user_exploration WHERE user_id = $1
	`, user).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot, false, nil
	}
	if err != nil {
		return snapshot, false, err
	}
	err = json.Unmarshal(data, &snapshot)
	return snapshot, err == nil, err
}

func (storage postgresExploration) save(ctx context.Context, snapshot explorationSnapshot) error {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	result, err := storage.db.ExecContext(ctx, `
		INSERT INTO user_exploration (user_id, snapshot)
		SELECT $1, $2::jsonb
		WHERE NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $1)
		ON CONFLICT (user_id) DO UPDATE SET snapshot = EXCLUDED.snapshot
	`, snapshot.Owner, string(data))
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return errors.New("cannot save exploration for an unenrolled account")
	}
	return nil
}

func (storage postgresExploration) purge(ctx context.Context, user userID) error {
	_, err := storage.db.ExecContext(ctx, `DELETE FROM user_exploration WHERE user_id = $1`, user)
	return err
}
