package store

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"didban/internal/agentapi"
	"didban/internal/stats"
)

// checkKeep is how long check runs are kept. Unlike host samples they are not
// rolled up: percentiles cannot be rebuilt from averages, so the runs stay as
// they are (about one row a minute per check).
const checkKeep = 30 * 24 * time.Hour

// SaveCheckResults stores the runs in results. A run is stamped with the hub
// time it started, fetchedAt minus the age the agent reported, so the agent's
// clock decides nothing and fetching the same result again changes nothing.
func (s *Store) SaveCheckResults(ctx context.Context, host string, fetchedAt time.Time, results []agentapi.CheckResult) error {
	if host == "" || fetchedAt.IsZero() {
		return fmt.Errorf("%w: host and fetch time are required", ErrInvalid)
	}
	if len(results) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin save check results: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range results {
		if r.ID == "" || r.AgeSec < 0 {
			continue
		}
		var latency any // NULL unless the run measured one
		if v, ok := r.Metrics["latency_ms"]; ok && v >= 0 {
			latency = v
		}
		ts := toNanos(fetchedAt.Add(-time.Duration(r.AgeSec) * time.Second))
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO check_samples (host, check_id, ts, status, latency_ms) VALUES (?, ?, ?, ?, ?)`,
			host, r.ID, ts, r.Status, latency); err != nil {
			return fmt.Errorf("insert check sample: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit check results: %w", err)
	}
	return nil
}

// LatencyBucket is the latency of the runs that fell in one slice of a range.
type LatencyBucket struct {
	Time          time.Time // start of the slice
	N             int
	P50, P95, P99 float64
}

// CheckPerf is the performance of one check over a range.
type CheckPerf struct {
	Host, ID string
	// Runs counts every run; Failures those with status fail.
	Runs, Failures int
	// Latency summarizes the runs that measured one; Latency.N may be less than Runs.
	Latency stats.Summary
	// Series has one entry per slice that has latency samples, oldest first.
	Series []LatencyBucket
}

// Availability is the share of runs that did not fail, from 0 to 100. A check
// without runs reports 100: nothing failed.
func (c CheckPerf) Availability() float64 {
	if c.Runs == 0 {
		return 100
	}
	return float64(c.Runs-c.Failures) / float64(c.Runs) * 100
}

type checkKey struct{ host, id string }

type checkAcc struct {
	runs, failures int
	latency        []float64
	buckets        [][]float64 // latency per time slice
}

// CheckPerformance summarizes every check that ran in from <= time < to, ordered
// by host then check id. The range is cut into buckets equal slices for the
// latency series.
func (s *Store) CheckPerformance(ctx context.Context, from, to time.Time, buckets int) ([]CheckPerf, error) {
	if err := validRange(from, to); err != nil {
		return nil, err
	}
	if buckets < 1 {
		return nil, fmt.Errorf("%w: buckets must be at least 1", ErrInvalid)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT host, check_id, ts, status, latency_ms FROM check_samples WHERE ts >= ? AND ts < ? ORDER BY host, check_id, ts`,
		toNanos(from), toNanos(to))
	if err != nil {
		return nil, fmt.Errorf("query check samples: %w", err)
	}
	defer rows.Close()

	span := to.Sub(from)
	acc := map[checkKey]*checkAcc{}
	for rows.Next() {
		var k checkKey
		var ts int64
		var status string
		var latency *float64
		if err := rows.Scan(&k.host, &k.id, &ts, &status, &latency); err != nil {
			return nil, fmt.Errorf("scan check sample: %w", err)
		}
		a := acc[k]
		if a == nil {
			a = &checkAcc{buckets: make([][]float64, buckets)}
			acc[k] = a
		}
		a.runs++
		if status == agentapi.CheckFail {
			a.failures++
		}
		if latency != nil {
			a.latency = append(a.latency, *latency)
			i := min(max(int(float64(fromNanos(ts).Sub(from))/float64(span)*float64(buckets)), 0), buckets-1)
			a.buckets[i] = append(a.buckets[i], *latency)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read check samples: %w", err)
	}

	out := make([]CheckPerf, 0, len(acc))
	for k, a := range acc {
		p := CheckPerf{Host: k.host, ID: k.id, Runs: a.runs, Failures: a.failures, Latency: stats.Summarize(a.latency)}
		for i, vals := range a.buckets {
			if len(vals) == 0 {
				continue
			}
			sum := stats.Summarize(vals)
			p.Series = append(p.Series, LatencyBucket{
				Time: from.Add(span / time.Duration(buckets) * time.Duration(i)).UTC(),
				N:    sum.N, P50: sum.P50, P95: sum.P95, P99: sum.P99,
			})
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b CheckPerf) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}
