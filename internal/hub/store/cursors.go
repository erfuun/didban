package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Cursor is the log-ingest position for one host and stream.
type Cursor struct {
	Time          time.Time
	SameTimeCount int
	ConnectedAt   time.Time
}

// Outage is a gap in log collection for a host and stream.
type Outage struct {
	Host, Stream string
	From, To     time.Time
}

// Cursor returns the saved cursor, or ErrNotFound if none exists.
func (s *Store) Cursor(ctx context.Context, host, stream string) (Cursor, error) {
	var t, conn int64
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT time_ns, same_time_count, connected_at FROM cursors WHERE host = ? AND stream = ?`,
		host, stream).Scan(&t, &n, &conn)
	if errors.Is(err, sql.ErrNoRows) {
		return Cursor{}, ErrNotFound
	}
	if err != nil {
		return Cursor{}, fmt.Errorf("read cursor: %w", err)
	}
	return Cursor{Time: fromNanos(t), SameTimeCount: n, ConnectedAt: fromNanos(conn)}, nil
}

// SaveCursor upserts the cursor for (host, stream).
func (s *Store) SaveCursor(ctx context.Context, host, stream string, c Cursor) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO cursors (host, stream, time_ns, same_time_count, connected_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(host, stream) DO UPDATE SET
		   time_ns = excluded.time_ns,
		   same_time_count = excluded.same_time_count,
		   connected_at = excluded.connected_at`,
		host, stream, toNanos(c.Time), c.SameTimeCount, toNanos(c.ConnectedAt))
	if err != nil {
		return fmt.Errorf("save cursor: %w", err)
	}
	return nil
}

// AddOutage records a collection gap.
func (s *Store) AddOutage(ctx context.Context, host, stream string, from, to time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO outages (host, stream, from_ns, to_ns) VALUES (?, ?, ?, ?)`,
		host, stream, toNanos(from), toNanos(to))
	if err != nil {
		return fmt.Errorf("add outage: %w", err)
	}
	return nil
}

// Outages returns the host outages overlapping (from, to), ordered by start.
func (s *Store) Outages(ctx context.Context, host string, from, to time.Time) ([]Outage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT stream, from_ns, to_ns FROM outages
		 WHERE host = ? AND from_ns < ? AND to_ns > ? ORDER BY from_ns, id`,
		host, toNanos(to), toNanos(from))
	if err != nil {
		return nil, fmt.Errorf("query outages: %w", err)
	}
	defer rows.Close()
	var out []Outage
	for rows.Next() {
		o := Outage{Host: host}
		var f, t int64
		if err := rows.Scan(&o.Stream, &f, &t); err != nil {
			return nil, fmt.Errorf("scan outage: %w", err)
		}
		o.From, o.To = fromNanos(f), fromNanos(t)
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate outages: %w", err)
	}
	return out, nil
}
