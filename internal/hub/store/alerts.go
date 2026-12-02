package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// maxHistory bounds the alert history; the oldest rows go first.
const maxHistory = 1000

// GetSetting returns the stored value for key, or ErrNotFound.
func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read setting: %w", err)
	}
	return v, nil
}

// SetSetting stores value under key. The value is never logged by this package.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, s.now().UnixNano())
	if err != nil {
		return fmt.Errorf("save setting: %w", err)
	}
	return nil
}

// AlertState is an alert that is firing now.
type AlertState struct {
	Key, Rule, Title, Link, Severity string
	Since                            time.Time
	// NotifiedAt is when a message about it was last sent; zero if none was.
	NotifiedAt time.Time
	// ResolvedAt is set once the alert stopped firing. The row stays until its
	// "recovered" message has been sent, so a restart cannot lose it.
	ResolvedAt time.Time
	HistoryID  int64
}

// ListAlertStates returns every firing alert, oldest first.
func (s *Store) ListAlertStates(ctx context.Context) ([]AlertState, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT key, rule, title, link, severity, since_ns, notified_ns, resolved_ns, history_id
		 FROM alert_state ORDER BY since_ns, key`)
	if err != nil {
		return nil, fmt.Errorf("list alert state: %w", err)
	}
	defer rows.Close()
	var out []AlertState
	for rows.Next() {
		var a AlertState
		var since, notified, resolved int64
		if err := rows.Scan(&a.Key, &a.Rule, &a.Title, &a.Link, &a.Severity, &since, &notified, &resolved, &a.HistoryID); err != nil {
			return nil, fmt.Errorf("scan alert state: %w", err)
		}
		a.Since, a.NotifiedAt, a.ResolvedAt = fromNanos(since), fromNanos(notified), fromNanos(resolved)
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveAlertState inserts or replaces the firing alert a.Key.
func (s *Store) SaveAlertState(ctx context.Context, a AlertState) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO alert_state (key, rule, title, link, severity, since_ns, notified_ns, resolved_ns, history_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET rule = excluded.rule, title = excluded.title, link = excluded.link,
		   severity = excluded.severity, since_ns = excluded.since_ns, notified_ns = excluded.notified_ns,
		   resolved_ns = excluded.resolved_ns, history_id = excluded.history_id`,
		a.Key, a.Rule, a.Title, a.Link, a.Severity, toNanos(a.Since), toNanos(a.NotifiedAt), toNanos(a.ResolvedAt), a.HistoryID)
	if err != nil {
		return fmt.Errorf("save alert state: %w", err)
	}
	return nil
}

// DeleteAlertState removes a firing alert; a missing key is not an error.
func (s *Store) DeleteAlertState(ctx context.Context, key string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM alert_state WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete alert state: %w", err)
	}
	return nil
}

// AlertRecord is one row of the alert history.
type AlertRecord struct {
	ID                               int64
	Key, Rule, Title, Link, Severity string
	// Event is true for something that happened once and does not resolve.
	Event      bool
	FiredAt    time.Time
	ResolvedAt time.Time // zero while firing, and for events
}

// AddAlertRecord appends a history row and returns its ID. It trims the
// history to its bound.
func (s *Store) AddAlertRecord(ctx context.Context, r AlertRecord) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO alert_history (key, rule, title, link, severity, event, fired_ns, resolved_ns)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Key, r.Rule, r.Title, r.Link, r.Severity, boolInt(r.Event), toNanos(r.FiredAt), toNanos(r.ResolvedAt))
	if err != nil {
		return 0, fmt.Errorf("add alert history: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("add alert history: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM alert_history WHERE id IN
		   (SELECT id FROM alert_history ORDER BY fired_ns DESC, id DESC LIMIT -1 OFFSET ?)`, maxHistory); err != nil {
		return id, fmt.Errorf("trim alert history: %w", err)
	}
	return id, nil
}

// ResolveAlertRecord marks a history row resolved. A row that is already gone
// (trimmed) is not an error.
func (s *Store) ResolveAlertRecord(ctx context.Context, id int64, at time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE alert_history SET resolved_ns = ? WHERE id = ? AND resolved_ns = 0`, toNanos(at), id); err != nil {
		return fmt.Errorf("resolve alert history: %w", err)
	}
	return nil
}

// ListAlertRecords returns the newest history rows first, at most limit.
func (s *Store) ListAlertRecords(ctx context.Context, limit int) ([]AlertRecord, error) {
	if limit <= 0 || limit > maxHistory {
		limit = maxHistory
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, key, rule, title, link, severity, event, fired_ns, resolved_ns
		 FROM alert_history ORDER BY fired_ns DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list alert history: %w", err)
	}
	defer rows.Close()
	var out []AlertRecord
	for rows.Next() {
		var r AlertRecord
		var ev, fired, resolved int64
		if err := rows.Scan(&r.ID, &r.Key, &r.Rule, &r.Title, &r.Link, &r.Severity, &ev, &fired, &resolved); err != nil {
			return nil, fmt.Errorf("scan alert history: %w", err)
		}
		r.Event, r.FiredAt, r.ResolvedAt = ev != 0, fromNanos(fired), fromNanos(resolved)
		out = append(out, r)
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// MuteKind says what a mute applies to.
type MuteKind string

const (
	MuteRule  MuteKind = "rule"  // every alert of a rule
	MuteAlert MuteKind = "alert" // one alert, by key
)

// Mute silences messages for a rule or one alert. It lasts until Until, or,
// when UntilResolved, until the alert it names stops firing.
type Mute struct {
	Kind          MuteKind
	Target        string
	Until         time.Time
	UntilResolved bool
	CreatedAt     time.Time
}

// SaveMute inserts or replaces the mute for (Kind, Target).
func (s *Store) SaveMute(ctx context.Context, m Mute) error {
	if m.Kind != MuteRule && m.Kind != MuteAlert || m.Target == "" {
		return fmt.Errorf("%w: a mute needs a kind and a target", ErrInvalid)
	}
	if m.UntilResolved && m.Kind != MuteAlert {
		return fmt.Errorf("%w: only one alert can be muted until it resolves", ErrInvalid)
	}
	if !m.UntilResolved && m.Until.IsZero() {
		return fmt.Errorf("%w: a mute needs an end", ErrInvalid)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO alert_mutes (kind, target, until_ns, until_resolved, created_ns) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(kind, target) DO UPDATE SET until_ns = excluded.until_ns,
		   until_resolved = excluded.until_resolved, created_ns = excluded.created_ns`,
		string(m.Kind), m.Target, toNanos(m.Until), boolInt(m.UntilResolved), toNanos(m.CreatedAt))
	if err != nil {
		return fmt.Errorf("save mute: %w", err)
	}
	return nil
}

// DeleteMute removes a mute; a missing one is not an error.
func (s *Store) DeleteMute(ctx context.Context, kind MuteKind, target string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM alert_mutes WHERE kind = ? AND target = ?`, string(kind), target); err != nil {
		return fmt.Errorf("delete mute: %w", err)
	}
	return nil
}

// ListMutes returns the mutes that are still in force at now and deletes the
// timed ones that have ended.
func (s *Store) ListMutes(ctx context.Context, now time.Time) ([]Mute, error) {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM alert_mutes WHERE until_resolved = 0 AND until_ns <= ?`, toNanos(now)); err != nil {
		return nil, fmt.Errorf("expire mutes: %w", err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT kind, target, until_ns, until_resolved, created_ns FROM alert_mutes ORDER BY kind, target`)
	if err != nil {
		return nil, fmt.Errorf("list mutes: %w", err)
	}
	defer rows.Close()
	var out []Mute
	for rows.Next() {
		var m Mute
		var kind string
		var until, ur, created int64
		if err := rows.Scan(&kind, &m.Target, &until, &ur, &created); err != nil {
			return nil, fmt.Errorf("scan mute: %w", err)
		}
		m.Kind, m.Until, m.UntilResolved, m.CreatedAt = MuteKind(kind), fromNanos(until), ur != 0, fromNanos(created)
		out = append(out, m)
	}
	return out, rows.Err()
}
