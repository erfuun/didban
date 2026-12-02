package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// GroupStatus is the triage state of an error group.
type GroupStatus string

// Error group states.
const (
	StatusNew      GroupStatus = "new"
	StatusSeen     GroupStatus = "seen"
	StatusResolved GroupStatus = "resolved"
	StatusIgnored  GroupStatus = "ignored"
)

func (g GroupStatus) valid() bool {
	switch g {
	case StatusNew, StatusSeen, StatusResolved, StatusIgnored:
		return true
	}
	return false
}

// Change reports what a recorded occurrence did to its group's lifecycle.
type Change int

// Lifecycle changes caused by RecordError.
const (
	ChangeNone Change = iota
	ChangeNew
	ChangeRegressed
)

const (
	defaultErrorLimit = 100
	maxErrorLimit     = 500
	hourlyBuckets     = 24
)

// Occurrence is one observed error, already reduced to its grouping key.
type Occurrence struct {
	Key, Title, Project, Service, Host, Container string
	Time                                          time.Time
}

// ErrorGroup is a set of occurrences sharing one key.
type ErrorGroup struct {
	ID                          int64
	Key, Title, Project         string
	Services                    []string
	FirstSeen, LastSeen         time.Time
	Count                       int64
	Status                      GroupStatus
	SampleHost, SampleContainer string
	SampleTime                  time.Time
}

// ErrorFilter narrows ListErrors. A zero value lists everything, newest first.
type ErrorFilter struct {
	Statuses []GroupStatus
	Project  string
	Since    time.Time
	Limit    int // default 100, max 500
}

const errorGroupColumns = `id, key, title, project, first_seen, last_seen, count, status,
	sample_host, sample_container, sample_time`

type rowScanner interface{ Scan(dest ...any) error }

func scanErrorGroup(r rowScanner) (ErrorGroup, error) {
	var g ErrorGroup
	var first, last, sample int64
	var status string
	if err := r.Scan(&g.ID, &g.Key, &g.Title, &g.Project, &first, &last, &g.Count, &status,
		&g.SampleHost, &g.SampleContainer, &sample); err != nil {
		return ErrorGroup{}, err
	}
	g.FirstSeen, g.LastSeen, g.SampleTime = fromNanos(first), fromNanos(last), fromNanos(sample)
	g.Status = GroupStatus(status)
	return g, nil
}

// queryer is satisfied by both *sql.DB and *sql.Tx.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// placeholders returns "?,?,..." for n values.
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// RecordError records one occurrence in a single transaction: it upserts the group,
// bumps its count and hourly bucket, and reports whether the group is new or regressed.
// The first statement of the transaction is a write, so concurrent recorders of the
// same new key serialise on the database lock and exactly one observes ChangeNew.
func (s *Store) RecordError(ctx context.Context, o Occurrence) (ErrorGroup, Change, error) {
	if o.Key == "" || o.Project == "" || o.Service == "" || o.Time.IsZero() {
		return ErrorGroup{}, ChangeNone, fmt.Errorf("%w: occurrence needs key, project, service and time", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrorGroup{}, ChangeNone, fmt.Errorf("begin record error: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	at := toNanos(o.Time)
	// The status is left untouched here; regression is decided afterwards while the
	// write lock is still held.
	g, err := scanErrorGroup(tx.QueryRowContext(ctx,
		`INSERT INTO error_groups (key, title, project, first_seen, last_seen, count, status,
		                           sample_host, sample_container, sample_time)
		 VALUES (?, ?, ?, ?, ?, 1, 'new', ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   count = count + 1,
		   last_seen = MAX(last_seen, excluded.last_seen),
		   title = excluded.title,
		   sample_host = excluded.sample_host,
		   sample_container = excluded.sample_container,
		   sample_time = excluded.sample_time
		 RETURNING `+errorGroupColumns,
		o.Key, o.Title, o.Project, at, at, o.Host, o.Container, at))
	if err != nil {
		return ErrorGroup{}, ChangeNone, fmt.Errorf("upsert error group: %w", err)
	}

	change := ChangeNone
	switch {
	case g.Count == 1:
		change = ChangeNew
	case g.Status == StatusResolved:
		if _, err := tx.ExecContext(ctx, `UPDATE error_groups SET status = 'new' WHERE id = ?`, g.ID); err != nil {
			return ErrorGroup{}, ChangeNone, fmt.Errorf("regress error group: %w", err)
		}
		g.Status = StatusNew
		change = ChangeRegressed
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO error_group_services (group_id, service) VALUES (?, ?)`, g.ID, o.Service); err != nil {
		return ErrorGroup{}, ChangeNone, fmt.Errorf("record error service: %w", err)
	}
	hour := o.Time.UTC().Truncate(time.Hour).Unix()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO error_group_hours (group_id, hour_unix, count) VALUES (?, ?, 1)
		 ON CONFLICT(group_id, hour_unix) DO UPDATE SET count = count + 1`, g.ID, hour); err != nil {
		return ErrorGroup{}, ChangeNone, fmt.Errorf("record error hour: %w", err)
	}

	services, err := loadServices(ctx, tx, []int64{g.ID})
	if err != nil {
		return ErrorGroup{}, ChangeNone, err
	}
	g.Services = services[g.ID]
	if err := tx.Commit(); err != nil {
		return ErrorGroup{}, ChangeNone, fmt.Errorf("commit record error: %w", err)
	}
	return g, change, nil
}

// loadServices returns the sorted services of each group with one query.
func loadServices(ctx context.Context, q queryer, ids []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx,
		`SELECT group_id, service FROM error_group_services WHERE group_id IN (`+placeholders(len(ids))+`)
		 ORDER BY group_id, service`, args...)
	if err != nil {
		return nil, fmt.Errorf("query error services: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var svc string
		if err := rows.Scan(&id, &svc); err != nil {
			return nil, fmt.Errorf("scan error service: %w", err)
		}
		out[id] = append(out[id], svc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate error services: %w", err)
	}
	return out, nil
}

// ListErrors returns groups matching f, most recently seen first.
func (s *Store) ListErrors(ctx context.Context, f ErrorFilter) ([]ErrorGroup, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultErrorLimit
	}
	if limit > maxErrorLimit {
		limit = maxErrorLimit
	}

	var where []string
	var args []any
	if len(f.Statuses) > 0 {
		for _, st := range f.Statuses {
			if !st.valid() {
				return nil, fmt.Errorf("%w: unknown status %q", ErrInvalid, st)
			}
			args = append(args, string(st))
		}
		where = append(where, "status IN ("+placeholders(len(f.Statuses))+")")
	}
	if f.Project != "" {
		where = append(where, "project = ?")
		args = append(args, f.Project)
	}
	if !f.Since.IsZero() {
		where = append(where, "last_seen >= ?")
		args = append(args, toNanos(f.Since))
	}
	query := `SELECT ` + errorGroupColumns + ` FROM error_groups`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY last_seen DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query error groups: %w", err)
	}
	defer rows.Close()
	var groups []ErrorGroup
	for rows.Next() {
		g, err := scanErrorGroup(rows)
		if err != nil {
			return nil, fmt.Errorf("scan error group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate error groups: %w", err)
	}
	// Close before issuing the services query so the connection is free to reuse.
	_ = rows.Close()

	ids := make([]int64, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	services, err := loadServices(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	for i := range groups {
		groups[i].Services = services[groups[i].ID]
	}
	return groups, nil
}

// GetError returns one group, or ErrNotFound.
func (s *Store) GetError(ctx context.Context, id int64) (ErrorGroup, error) {
	g, err := scanErrorGroup(s.db.QueryRowContext(ctx,
		`SELECT `+errorGroupColumns+` FROM error_groups WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrorGroup{}, ErrNotFound
	}
	if err != nil {
		return ErrorGroup{}, fmt.Errorf("read error group: %w", err)
	}
	services, err := loadServices(ctx, s.db, []int64{id})
	if err != nil {
		return ErrorGroup{}, err
	}
	g.Services = services[id]
	return g, nil
}

// SetErrorStatus changes a group's status. An unknown status is ErrInvalid and a
// missing group is ErrNotFound.
func (s *Store) SetErrorStatus(ctx context.Context, id int64, st GroupStatus) error {
	if !st.valid() {
		return fmt.Errorf("%w: unknown status %q", ErrInvalid, st)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE error_groups SET status = ? WHERE id = ?`, string(st), id)
	if err != nil {
		return fmt.Errorf("set error status: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set error status: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrorHourly returns 24 hourly counts per requested group that exists. Index 23 is
// the hour containing now and index 0 is 23 hours earlier; older or future buckets
// are ignored.
func (s *Store) ErrorHourly(ctx context.Context, ids []int64, now time.Time) (map[int64][hourlyBuckets]int, error) {
	out := make(map[int64][hourlyBuckets]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	in := placeholders(len(ids))

	existing, err := s.db.QueryContext(ctx, `SELECT id FROM error_groups WHERE id IN (`+in+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("query error ids: %w", err)
	}
	defer existing.Close()
	for existing.Next() {
		var id int64
		if err := existing.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan error id: %w", err)
		}
		out[id] = [hourlyBuckets]int{}
	}
	if err := existing.Err(); err != nil {
		return nil, fmt.Errorf("iterate error ids: %w", err)
	}
	_ = existing.Close()

	current := now.UTC().Truncate(time.Hour).Unix()
	oldest := current - (hourlyBuckets-1)*3600
	rows, err := s.db.QueryContext(ctx,
		`SELECT group_id, hour_unix, count FROM error_group_hours
		 WHERE group_id IN (`+in+`) AND hour_unix >= ? AND hour_unix <= ?`,
		append(args, oldest, current)...)
	if err != nil {
		return nil, fmt.Errorf("query error hours: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, hour int64
		var n int
		if err := rows.Scan(&id, &hour, &n); err != nil {
			return nil, fmt.Errorf("scan error hour: %w", err)
		}
		b := out[id]
		b[(hour-oldest)/3600] = n
		out[id] = b
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate error hours: %w", err)
	}
	return out, nil
}

// CountErrorGroupsSince counts the groups first seen at or after since.
func (s *Store) CountErrorGroupsSince(ctx context.Context, since time.Time) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_groups WHERE first_seen >= ?`, toNanos(since)).Scan(&n); err != nil {
		return 0, fmt.Errorf("count error groups: %w", err)
	}
	return n, nil
}
