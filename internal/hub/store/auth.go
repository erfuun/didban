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

// SetAdminPassword stores (or replaces) the admin password hash.
func (s *Store) SetAdminPassword(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (username, password_hash) VALUES (?, ?)
		 ON CONFLICT(username) DO UPDATE SET password_hash = excluded.password_hash`,
		adminUsername, hash)
	if err != nil {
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
func (s *Store) TouchSession(ctx context.Context, tokenHash []byte, now time.Time, idle time.Duration) (Session, error) {
	var csrf string
	var created, last int64
	err := s.db.QueryRowContext(ctx,
		`SELECT csrf, created_at, last_seen FROM sessions WHERE token_hash = ?`, tokenHash).
		Scan(&csrf, &created, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("read session: %w", err)
	}
	if now.Sub(fromNanos(last)) > idle {
		if err := s.DeleteSession(ctx, tokenHash); err != nil {
			return Session{}, err
		}
		return Session{}, ErrNotFound
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET last_seen = ? WHERE token_hash = ?`, toNanos(now), tokenHash); err != nil {
		return Session{}, fmt.Errorf("touch session: %w", err)
	}
	return Session{CSRF: csrf, CreatedAt: fromNanos(created), LastSeen: now.UTC()}, nil
}

// DeleteSession removes a session; deleting a missing one is not an error.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}
