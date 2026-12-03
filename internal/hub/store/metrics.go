package store

import (
	"context"
	"fmt"
	"time"

	"didban/internal/agentapi"
)

const (
	rollupWindow   = 5 * time.Minute
	rawRetention   = 48 * time.Hour
	rollupKeep     = 30 * 24 * time.Hour
	errorHoursKeep = 30 * 24 * time.Hour
)

// HostPoint is one host sample or the average of one rollup window. Rollup
// maxima are stored but not returned in M1.
type HostPoint struct {
	Time           time.Time
	CPUPercent     float64
	Load1          float64
	MemUsedPercent float64
	DiskMaxPercent float64
}

// ContainerPoint is one container sample or the average of one rollup window.
type ContainerPoint struct {
	Time         time.Time
	CPUPercent   float64
	MemBytes     uint64
	RestartCount int
}

// SaveSnapshot stores the host sample and one sample per container that has
// stats, all stamped with snap.Time. Callers put the hub clock there so every
// host shares one timeline. Containers are keyed by name, not ID, because
// Compose recreates containers with new IDs on each deploy.
func (s *Store) SaveSnapshot(ctx context.Context, host string, snap agentapi.Snapshot) error {
	if host == "" || snap.Time.IsZero() {
		return fmt.Errorf("%w: host and snapshot time are required", ErrInvalid)
	}
	ts := toNanos(snap.Time)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin save snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	h := snap.Host
	if _, err := tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO host_samples (host, ts, cpu, load1, mem_pct, disk_max) VALUES (?, ?, ?, ?, ?, ?)`,
		host, ts, h.CPUPercent, h.Load1, MemUsedPercent(h), DiskMaxPercent(h.Disks)); err != nil {
		return fmt.Errorf("insert host sample: %w", err)
	}
	for _, c := range snap.Containers {
		if c.StatsAt.IsZero() || c.Name == "" {
			continue // no stats yet, nothing meaningful to chart
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO container_samples (host, container, ts, cpu, mem_bytes, restart_count) VALUES (?, ?, ?, ?, ?, ?)`,
			host, c.Name, ts, c.CPUPercent, int64(c.MemBytes), c.RestartCount); err != nil {
			return fmt.Errorf("insert container sample: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit snapshot: %w", err)
	}
	return nil
}

// MemUsedPercent is the share of host memory not available, 0 when unknown.
func MemUsedPercent(h agentapi.HostStats) float64 {
	if h.MemTotal == 0 || h.MemAvailable > h.MemTotal {
		return 0
	}
	return float64(h.MemTotal-h.MemAvailable) / float64(h.MemTotal) * 100
}

// DiskMaxPercent is the highest used percent over all disks, 0 when none.
func DiskMaxPercent(disks []agentapi.Disk) float64 {
	var best float64
	for _, d := range disks {
		if d.Total == 0 {
			continue
		}
		if p := float64(d.Used) / float64(d.Total) * 100; p > best {
			best = p
		}
	}
	return best
}

func validRange(from, to time.Time) error {
	if !to.After(from) {
		return fmt.Errorf("%w: range end must be after start", ErrInvalid)
	}
	return nil
}

// useRollups reports whether a range must be served from rollups: it is longer
// than the raw retention or starts before the raw data that still exists.
func (s *Store) useRollups(from, to time.Time) bool {
	return to.Sub(from) > rawRetention || from.Before(s.now().Add(-rawRetention))
}

// HostSeries returns points with from <= time <= to in ascending order: raw
// samples when the range is at most 48h and starts within the last 48h,
// otherwise 5-minute rollup averages.
func (s *Store) HostSeries(ctx context.Context, host string, from, to time.Time) ([]HostPoint, error) {
	if err := validRange(from, to); err != nil {
		return nil, err
	}
	query := `SELECT ts, cpu, load1, mem_pct, disk_max FROM host_samples WHERE host = ? AND ts >= ? AND ts <= ? ORDER BY ts`
	if s.useRollups(from, to) {
		query = `SELECT ts, avg_cpu, avg_load1, avg_mem_pct, avg_disk_max FROM host_rollups WHERE host = ? AND ts >= ? AND ts <= ? ORDER BY ts`
	}
	rows, err := s.db.QueryContext(ctx, query, host, toNanos(from), toNanos(to))
	if err != nil {
		return nil, fmt.Errorf("query host series: %w", err)
	}
	defer rows.Close()
	var out []HostPoint
	for rows.Next() {
		var ts int64
		var p HostPoint
		if err := rows.Scan(&ts, &p.CPUPercent, &p.Load1, &p.MemUsedPercent, &p.DiskMaxPercent); err != nil {
			return nil, fmt.Errorf("scan host point: %w", err)
		}
		p.Time = fromNanos(ts)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ContainerSeries is HostSeries for one container name on one host.
func (s *Store) ContainerSeries(ctx context.Context, host, container string, from, to time.Time) ([]ContainerPoint, error) {
	if err := validRange(from, to); err != nil {
		return nil, err
	}
	query := `SELECT ts, cpu, mem_bytes, restart_count FROM container_samples WHERE host = ? AND container = ? AND ts >= ? AND ts <= ? ORDER BY ts`
	if s.useRollups(from, to) {
		query = `SELECT ts, avg_cpu, avg_mem_bytes, restart_count FROM container_rollups WHERE host = ? AND container = ? AND ts >= ? AND ts <= ? ORDER BY ts`
	}
	rows, err := s.db.QueryContext(ctx, query, host, container, toNanos(from), toNanos(to))
	if err != nil {
		return nil, fmt.Errorf("query container series: %w", err)
	}
	defer rows.Close()
	var out []ContainerPoint
	for rows.Next() {
		var ts int64
		var mem float64
		var p ContainerPoint
		if err := rows.Scan(&ts, &p.CPUPercent, &mem, &p.RestartCount); err != nil {
			return nil, fmt.Errorf("scan container point: %w", err)
		}
		p.Time = fromNanos(ts)
		p.MemBytes = uint64(mem + 0.5)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Rollup aggregates completed 5-minute windows into the rollup tables and
// prunes old data. It is idempotent: each window is recomputed from raw
// samples and upserted, so running it again yields the same rows. Work is
// bounded to windows from the newest existing rollup (or now-48h) up to the
// last completed window. The newest-rollup lookup lives inside each INSERT so
// the transaction's first statement is a write: a read-then-write deferred
// transaction can fail with SQLITE_BUSY_SNAPSHOT, which ignores busy_timeout.
func (s *Store) Rollup(ctx context.Context, now time.Time) error {
	w := int64(rollupWindow)
	end := now.UnixNano() - mod(now.UnixNano(), w)
	floor := now.Add(-rawRetention).UnixNano()
	floor -= mod(floor, w)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin rollup: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, t := range []struct{ table, query string }{
		{"host_rollups", hostRollupSQL},
		{"container_rollups", containerRollupSQL},
	} {
		if _, err := tx.ExecContext(ctx, t.query, w, floor, end); err != nil {
			return fmt.Errorf("rollup into %s: %w", t.table, err)
		}
	}

	// Prune raw at window granularity: a window starting at floor must keep all
	// of its samples, or a later recompute would overwrite it with a partial one.
	rawCut := floor
	rollCut := now.Add(-rollupKeep).UnixNano()
	prunes := []struct {
		sql string
		cut int64
	}{
		{`DELETE FROM host_samples WHERE ts < ?`, rawCut},
		{`DELETE FROM container_samples WHERE ts < ?`, rawCut},
		{`DELETE FROM host_rollups WHERE ts < ?`, rollCut},
		{`DELETE FROM container_rollups WHERE ts < ?`, rollCut},
		{`DELETE FROM error_group_hours WHERE hour_unix < ?`, now.Add(-errorHoursKeep).Unix()},
		{`DELETE FROM check_samples WHERE ts < ?`, now.Add(-checkKeep).UnixNano()},
	}
	for _, p := range prunes {
		if _, err := tx.ExecContext(ctx, p.sql, p.cut); err != nil {
			return fmt.Errorf("prune: %w", err)
		}
	}
	return tx.Commit()
}

// mod is a non-negative modulus.
func mod(a, b int64) int64 { return ((a % b) + b) % b }

const hostRollupSQL = `
INSERT INTO host_rollups (host, ts, avg_cpu, max_cpu, avg_load1, max_load1, avg_mem_pct, max_mem_pct, avg_disk_max, max_disk_max)
SELECT host, ts - ts % ?1 AS w, AVG(cpu), MAX(cpu), AVG(load1), MAX(load1), AVG(mem_pct), MAX(mem_pct), AVG(disk_max), MAX(disk_max)
FROM host_samples
WHERE ts >= max(?2, (SELECT COALESCE(MAX(ts), 0) FROM host_rollups)) AND ts < ?3 GROUP BY host, w
ON CONFLICT (host, ts) DO UPDATE SET
  avg_cpu = excluded.avg_cpu, max_cpu = excluded.max_cpu,
  avg_load1 = excluded.avg_load1, max_load1 = excluded.max_load1,
  avg_mem_pct = excluded.avg_mem_pct, max_mem_pct = excluded.max_mem_pct,
  avg_disk_max = excluded.avg_disk_max, max_disk_max = excluded.max_disk_max`

const containerRollupSQL = `
INSERT INTO container_rollups (host, container, ts, avg_cpu, max_cpu, avg_mem_bytes, max_mem_bytes, restart_count)
SELECT host, container, ts - ts % ?1 AS w, AVG(cpu), MAX(cpu), AVG(mem_bytes), MAX(mem_bytes), MAX(restart_count)
FROM container_samples
WHERE ts >= max(?2, (SELECT COALESCE(MAX(ts), 0) FROM container_rollups)) AND ts < ?3 GROUP BY host, container, w
ON CONFLICT (host, container, ts) DO UPDATE SET
  avg_cpu = excluded.avg_cpu, max_cpu = excluded.max_cpu,
  avg_mem_bytes = excluded.avg_mem_bytes, max_mem_bytes = excluded.max_mem_bytes,
  restart_count = excluded.restart_count`
