package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const adminUsername = "admin"

// Session is a logged-in browser session.
type Session struct {
	CSRF      string
	CreatedAt time.Time
	LastSeen  time.Time
}

// SetAdminPassword stores (or replaces) the admin password hash and revokes
// every session in the same transaction, so no session outlives the
// password it was created with.
func (s *Store) SetAdminPassword(ctx context.Context, hash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("set admin password: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users (username, password_hash) VALUES (?, ?)
		 ON CONFLICT(username) DO UPDATE SET password_hash = excluded.password_hash`,
		adminUsername, hash); err != nil {
		return fmt.Errorf("set admin password: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("set admin password: %w", err)
	}
	return nil
}

// AdminPasswordHash returns the admin password hash, or ErrNotFound if unset.
func (s *Store) AdminPasswordHash(ctx context.Context) (string, error) {
	var hash string
	err := s.db.QueryRowContext(ctx,
		`SELECT password_hash FROM users WHERE username = ?`, adminUsername).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read admin password: %w", err)
	}
	return hash, nil
}

// CreateSession records a new session keyed by the hash of its token.
func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, csrf string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, csrf, created_at, last_seen) VALUES (?, ?, ?, ?)`,
		tokenHash, csrf, toNanos(now), toNanos(now))
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// TouchSession refreshes last_seen and returns the session. A missing session,
// or one idle for longer than idle, yields ErrNotFound (the expired row is deleted).
// The check and the refresh are one conditional statement so a concurrent logout
// or expiry cannot let a dead token authenticate once more.
func (s *Store) TouchSession(ctx context.Context, tokenHash []byte, now time.Time, idle time.Duration) (Session, error) {
	cutoff := toNanos(now.Add(-idle))
	var csrf string
	var created, last int64
	err := s.db.QueryRowContext(ctx,
		`UPDATE sessions SET last_seen = MAX(last_seen, ?)
		 WHERE token_hash = ? AND last_seen >= ?
		 RETURNING csrf, created_at, last_seen`,
		toNanos(now), tokenHash, cutoff).Scan(&csrf, &created, &last)
	if err == nil {
		return Session{CSRF: csrf, CreatedAt: fromNanos(created), LastSeen: fromNanos(last)}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Session{}, fmt.Errorf("touch session: %w", err)
	}
	// Missing or idle too long; only delete if still stale so a concurrent refresh survives.
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE token_hash = ? AND last_seen < ?`, tokenHash, cutoff); err != nil {
		return Session{}, fmt.Errorf("expire session: %w", err)
	}
	return Session{}, ErrNotFound
}

// SessionActive reports whether a session exists and has been used within
// idle of now. Unlike TouchSession it never refreshes last_seen, so a
// long-lived reader can re-check a session without keeping it alive.
func (s *Store) SessionActive(ctx context.Context, tokenHash []byte, now time.Time, idle time.Duration) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sessions WHERE token_hash = ? AND last_seen >= ?`,
		tokenHash, toNanos(now.Add(-idle))).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("check session: %w", err)
	}
	return n > 0, nil
}

// DeleteSession removes a session; deleting a missing one is not an error.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}
