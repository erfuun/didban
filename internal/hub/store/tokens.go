package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// APIToken is a named bearer token used by non-browser clients (such as MCP).
type APIToken struct {
	ID        int64
	Name      string
	CreatedAt time.Time
	LastUsed  time.Time
}

// CreateAPIToken records a new named API token keyed by its SHA-256 hash.
func (s *Store) CreateAPIToken(ctx context.Context, name string, tokenHash []byte, now time.Time) (APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(tokenHash) == 0 {
		return APIToken{}, ErrInvalid
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO api_tokens (name, token_hash, created_at, last_used) VALUES (?, ?, ?, 0)`,
		name, tokenHash, toNanos(now))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return APIToken{}, fmt.Errorf("%w: token %q already exists", ErrInvalid, name)
		}
		return APIToken{}, fmt.Errorf("create api token: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return APIToken{}, fmt.Errorf("create api token id: %w", err)
	}
	return APIToken{ID: id, Name: name, CreatedAt: now.UTC()}, nil
}

// ListAPITokens returns all API tokens ordered by creation time.
func (s *Store) ListAPITokens(ctx context.Context) ([]APIToken, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, created_at, last_used FROM api_tokens ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		var created, last int64
		if err := rows.Scan(&t.ID, &t.Name, &created, &last); err != nil {
			return nil, fmt.Errorf("scan api token: %w", err)
		}
		t.CreatedAt = fromNanos(created)
		t.LastUsed = fromNanos(last)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	return out, nil
}

// TouchAPIToken looks up an API token by hash, updates its last_used timestamp,
// and returns the token metadata. A missing hash yields ErrNotFound.
func (s *Store) TouchAPIToken(ctx context.Context, tokenHash []byte, now time.Time) (APIToken, error) {
	var t APIToken
	var created, last int64
	err := s.db.QueryRowContext(ctx,
		`UPDATE api_tokens SET last_used = MAX(last_used, ?)
		 WHERE token_hash = ?
		 RETURNING id, name, created_at, last_used`,
		toNanos(now), tokenHash).Scan(&t.ID, &t.Name, &created, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	if err != nil {
		return APIToken{}, fmt.Errorf("touch api token: %w", err)
	}
	t.CreatedAt = fromNanos(created)
	t.LastUsed = fromNanos(last)
	return t, nil
}

// DeleteAPIToken removes a token by name, returning ErrNotFound if it does not exist.
func (s *Store) DeleteAPIToken(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE name = ?`, name)
	if err != nil {
		return fmt.Errorf("delete api token: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete api token: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
