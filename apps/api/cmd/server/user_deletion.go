package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"os"
	"time"

	_ "github.com/lib/pq"
)

type userDeletionQueue interface {
	request(context.Context, userID) error
	requested(context.Context, userID) (bool, error)
	pending(context.Context) ([]userID, error)
	complete(context.Context, userID) error
}

type postgresUserDeletions struct {
	db *sql.DB
}

func deletionDatabaseURL() string {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn
	}
	if host := os.Getenv("DATABASE_HOST"); host != "" {
		port := os.Getenv("DATABASE_PORT")
		if port == "" {
			port = "5432"
		}
		return (&url.URL{
			Scheme: "postgres",
			Host:   net.JoinHostPort(host, port),
			Path:   "/" + os.Getenv("DATABASE_NAME"),
			User:   url.UserPassword(os.Getenv("DATABASE_USER"), os.Getenv("DATABASE_PASSWORD")),
		}).String()
	}
	return ""
}

func openUserDeletions(ctx context.Context, dsn string) (*postgresUserDeletions, error) {
	if dsn == "" {
		return nil, errors.New("DATABASE_URL or DATABASE_HOST is required")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	// A row disables access. Clearing requested_at completes cleanup while
	// keeping the account disabled for future tokens from the same identity.
	_, err = db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS browser_sessions (
			token_hash bytea PRIMARY KEY,
			user_id text NOT NULL,
			expires_at timestamptz NOT NULL
		);
		ALTER TABLE browser_sessions ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '';
		CREATE INDEX IF NOT EXISTS browser_sessions_expires_idx ON browser_sessions (expires_at);
		CREATE INDEX IF NOT EXISTS browser_sessions_user_idx ON browser_sessions (user_id);
		CREATE TABLE IF NOT EXISTS pending_user_deletes (
			user_id text PRIMARY KEY,
			requested_at timestamptz
		);
		CREATE INDEX IF NOT EXISTS pending_user_deletes_requested_at_idx
			ON pending_user_deletes (requested_at) WHERE requested_at IS NOT NULL
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &postgresUserDeletions{db: db}, nil
}

func (queue *postgresUserDeletions) request(ctx context.Context, user userID) error {
	_, err := queue.db.ExecContext(ctx, `
		INSERT INTO pending_user_deletes (user_id, requested_at)
		VALUES ($1, now())
		ON CONFLICT (user_id) DO NOTHING
	`, user)
	return err
}

func (queue *postgresUserDeletions) requested(ctx context.Context, user userID) (bool, error) {
	var requested bool
	err := queue.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $1)
	`, user).Scan(&requested)
	return requested, err
}

func (queue *postgresUserDeletions) pending(ctx context.Context) ([]userID, error) {
	rows, err := queue.db.QueryContext(ctx, `
		SELECT user_id FROM pending_user_deletes
		WHERE requested_at IS NOT NULL ORDER BY requested_at
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []userID
	for rows.Next() {
		var user userID
		if err := rows.Scan(&user); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (queue *postgresUserDeletions) complete(ctx context.Context, user userID) error {
	_, err := queue.db.ExecContext(ctx, `
		WITH revoked AS (DELETE FROM browser_sessions WHERE user_id = $1)
		UPDATE pending_user_deletes SET requested_at = NULL WHERE user_id = $1
	`, user)
	return err
}

func (store *userExploration) runUserDeletions(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if err := store.processUserDeletions(ctx); err != nil && ctx.Err() == nil {
			logger.Error("user deletion cleanup failed and will be retried", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (store *userExploration) processUserDeletions(ctx context.Context) error {
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	users, err := store.deletions.pending(queryCtx)
	cancel()
	if err != nil {
		return err
	}
	var cleanupErr error
	for _, user := range users {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := store.purgeUser(ctx, user); err != nil {
			cleanupErr = errors.New("cannot purge user exploration data")
			continue
		}
		if store.garmin != nil {
			garminCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
			err := store.garmin.disconnect(garminCtx, user)
			cancel()
			if err != nil {
				cleanupErr = errors.New("cannot disconnect Garmin account")
				continue
			}
		}
		queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := store.deletions.complete(queryCtx, user)
		cancel()
		if err != nil {
			cleanupErr = err
		}
	}
	return cleanupErr
}
