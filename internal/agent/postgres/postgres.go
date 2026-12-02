// Package postgres collects PostgreSQL statistics over a local socket with a
// role that can only read statistics (pg_monitor). It never reads table data.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"didban/internal/agentapi"
)

const (
	connectTimeout   = 5 * time.Second
	collectTimeout   = 15 * time.Second
	statementTimeout = "10000" // ms, so a stuck statistics query cannot hold the connection
	maxErrText       = 200
)

// Config says how to reach PostgreSQL.
type Config struct {
	SocketDir string // directory of the unix socket, e.g. /var/run/postgresql
	Port      uint16 // part of the socket's file name; default 5432
	User      string
	Database  string
}

// connConfig builds the connection settings field by field, so no config
// value is ever parsed as part of a connection string.
func (c Config) connConfig() (*pgx.ConnConfig, error) {
	cc, err := pgx.ParseConfig("")
	if err != nil {
		return nil, err
	}
	cc.Host, cc.User, cc.Database = c.SocketDir, c.User, c.Database
	cc.Port = 5432
	if c.Port != 0 {
		cc.Port = c.Port
	}
	cc.Password = ""
	cc.ConnectTimeout = connectTimeout
	cc.RuntimeParams = map[string]string{
		"application_name":  "didban-agent",
		"statement_timeout": statementTimeout,
		// A statistics collector has no business writing anything.
		"default_transaction_read_only": "on",
	}
	cc.TLSConfig = nil
	cc.Fallbacks = nil
	return cc, nil
}

// Collect connects, reads the statistics once and disconnects. A failure to
// connect or query yields Up=false with a short error, not a Go error: the
// answer "PostgreSQL is down" is itself the result.
func Collect(ctx context.Context, cfg Config, now time.Time) agentapi.Postgres {
	out := agentapi.Postgres{CollectedAt: now.UTC(), Connections: map[string]int{}, Databases: []agentapi.PGDatabase{}}
	cc, err := cfg.connConfig()
	if err != nil {
		out.Error = shorten(err)
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cc)
	if err != nil {
		out.Error = shorten(err)
		return out
	}
	defer conn.Close(context.Background())
	if err := fill(ctx, conn, &out); err != nil {
		out.Up, out.Error = false, shorten(err)
		return agentapi.Postgres{CollectedAt: out.CollectedAt, Error: out.Error, Connections: map[string]int{}, Databases: []agentapi.PGDatabase{}}
	}
	out.Up = true
	return out
}

func fill(ctx context.Context, c *pgx.Conn, out *agentapi.Postgres) error {
	if err := c.QueryRow(ctx, `SELECT current_setting('server_version'), current_setting('max_connections')::int`).
		Scan(&out.Version, &out.MaxConnections); err != nil {
		return fmt.Errorf("version: %w", err)
	}

	rows, err := c.Query(ctx, `
		SELECT coalesce(state, 'unknown'), count(*)::int
		FROM pg_stat_activity
		WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()
		GROUP BY 1`)
	if err != nil {
		return fmt.Errorf("connections: %w", err)
	}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			rows.Close()
			return fmt.Errorf("connections: %w", err)
		}
		out.Connections[state] = n
		if strings.HasPrefix(state, "idle in transaction") {
			out.IdleInTransaction += n
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("connections: %w", err)
	}

	if err := c.QueryRow(ctx, `SELECT count(*)::int FROM pg_locks WHERE NOT granted`).Scan(&out.WaitingLocks); err != nil {
		return fmt.Errorf("locks: %w", err)
	}

	var err2 error
	if out.LongestQuery, err2 = activity(ctx, c, `
		SELECT extract(epoch FROM now() - query_start)::float8, state, coalesce(datname, ''),
		       application_name, left(query, `+fmt.Sprint(agentapi.MaxQueryText)+`)
		FROM pg_stat_activity
		WHERE state = 'active' AND query_start IS NOT NULL
		  AND backend_type = 'client backend' AND pid <> pg_backend_pid()
		ORDER BY query_start LIMIT 1`); err2 != nil {
		return fmt.Errorf("longest query: %w", err2)
	}
	if out.LongestXact, err2 = activity(ctx, c, `
		SELECT extract(epoch FROM now() - xact_start)::float8, state, coalesce(datname, ''),
		       application_name, left(query, `+fmt.Sprint(agentapi.MaxQueryText)+`)
		FROM pg_stat_activity
		WHERE xact_start IS NOT NULL
		  AND backend_type = 'client backend' AND pid <> pg_backend_pid()
		ORDER BY xact_start LIMIT 1`); err2 != nil {
		return fmt.Errorf("longest transaction: %w", err2)
	}

	rows, err = c.Query(ctx, `
		SELECT datname, pg_database_size(datname)::bigint, blks_hit::bigint, blks_read::bigint,
		       deadlocks::bigint, temp_bytes::bigint
		FROM pg_stat_database
		WHERE datname IS NOT NULL AND datname NOT IN ('template0', 'template1')
		ORDER BY datname`)
	if err != nil {
		return fmt.Errorf("databases: %w", err)
	}
	for rows.Next() {
		var d agentapi.PGDatabase
		var hit, read int64
		if err := rows.Scan(&d.Name, &d.SizeBytes, &hit, &read, &d.Deadlocks, &d.TempBytes); err != nil {
			rows.Close()
			return fmt.Errorf("databases: %w", err)
		}
		d.CacheHitRatio = 1
		if hit+read > 0 {
			d.CacheHitRatio = float64(hit) / float64(hit+read)
		}
		out.Databases = append(out.Databases, d)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("databases: %w", err)
	}
	return nil
}

// activity reads at most one backend; no row means nothing is running.
func activity(ctx context.Context, c *pgx.Conn, sql string) (*agentapi.PGActivity, error) {
	var a agentapi.PGActivity
	var state, db, app, q *string
	err := c.QueryRow(ctx, sql).Scan(&a.DurationSec, &state, &db, &app, &q)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.State, a.Database, a.Application, a.Query = deref(state), deref(db), deref(app), deref(q)
	return &a, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// shorten keeps an error to one short line; it never carries query text.
func shorten(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > maxErrText {
		s = s[:maxErrText]
	}
	return s
}

// Collector keeps the latest statistics, refreshed on an interval, so a poll
// from the hub never opens a connection itself.
type Collector struct {
	Config   Config
	Interval time.Duration // default 15s
	Now      func() time.Time

	mu     sync.RWMutex
	latest *agentapi.Postgres
}

// Run collects immediately and then every Interval until ctx is cancelled.
func (c *Collector) Run(ctx context.Context) {
	interval := c.Interval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		c.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Collector) refresh(ctx context.Context) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	res := Collect(ctx, c.Config, now())
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	c.latest = &res
	c.mu.Unlock()
}

// Postgres returns the latest statistics, or false before the first collection.
func (c *Collector) Postgres() (agentapi.Postgres, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.latest == nil {
		return agentapi.Postgres{}, false
	}
	return *c.latest, true
}

// Ping connects and runs SELECT 1: the "PostgreSQL is up" check.
func Ping(ctx context.Context, cfg Config) error {
	cc, err := cfg.connConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cc)
	if err != nil {
		return errors.New(shorten(err))
	}
	defer conn.Close(context.Background())
	var one int
	if err := conn.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil {
		return errors.New(shorten(err))
	}
	return nil
}
