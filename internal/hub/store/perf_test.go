package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"didban/internal/agentapi"
)

func httpResult(status string, ageSec int64, latency float64) agentapi.CheckResult {
	m := map[string]float64{}
	if latency >= 0 {
		m["latency_ms"] = latency
	}
	return agentapi.CheckResult{ID: "web-http", Status: status, AgeSec: ageSec, Metrics: m}
}

func TestSaveCheckResultsDedupesByRunTime(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	r := httpResult(agentapi.CheckOK, 10, 120)
	// The same run fetched by two polls 15 s apart: its age grows by the gap.
	if err := s.SaveCheckResults(ctx, "h1", base, []agentapi.CheckResult{r}); err != nil {
		t.Fatal(err)
	}
	r.AgeSec = 25
	if err := s.SaveCheckResults(ctx, "h1", base.Add(15*time.Second), []agentapi.CheckResult{r}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "check_samples"); n != 1 {
		t.Fatalf("samples = %d, want 1", n)
	}
}

func TestSaveCheckResultsValidates(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.SaveCheckResults(context.Background(), "", base, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	// Nothing to store is fine, and results without an id or with a negative age are skipped.
	bad := []agentapi.CheckResult{{ID: "", AgeSec: 1}, {ID: "x", AgeSec: -1}}
	if err := s.SaveCheckResults(context.Background(), "h1", base, bad); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "check_samples"); n != 0 {
		t.Fatalf("samples = %d, want 0", n)
	}
}

func TestCheckPerformancePercentilesAndAvailability(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	// 100 runs, one a minute, latencies 1..100 ms; run 100 failed without latency.
	var results []agentapi.CheckResult
	end := base.Add(2 * time.Hour)
	for i := 1; i <= 100; i++ {
		res := httpResult(agentapi.CheckOK, int64((100-i)*60), float64(i))
		if i == 100 {
			res = httpResult(agentapi.CheckFail, 0, -1)
		}
		results = append(results, res)
	}
	if err := s.SaveCheckResults(ctx, "h1", end, results); err != nil {
		t.Fatal(err)
	}
	got, err := s.CheckPerformance(ctx, end.Add(-3*time.Hour), end.Add(time.Minute), 3)
	if err != nil || len(got) != 1 {
		t.Fatalf("got=%v err=%v", got, err)
	}
	c := got[0]
	if c.Host != "h1" || c.ID != "web-http" || c.Runs != 100 || c.Failures != 1 {
		t.Fatalf("counts wrong: %+v", c)
	}
	if c.Availability() != 99 {
		t.Fatalf("availability = %v, want 99", c.Availability())
	}
	// 99 measured latencies 1..99.
	l := c.Latency
	if l.N != 99 || l.Min != 1 || l.Max != 99 || l.P50 != 50 || l.P95 != 95 || l.P99 != 99 {
		t.Fatalf("latency wrong: %+v", l)
	}
	total := 0
	for _, b := range c.Series {
		total += b.N
	}
	if total != 99 || len(c.Series) == 0 {
		t.Fatalf("series covers %d samples in %d buckets, want 99", total, len(c.Series))
	}
}

func TestCheckPerformanceRangeAndOrder(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	for _, host := range []string{"b", "a"} {
		if err := s.SaveCheckResults(ctx, host, base, []agentapi.CheckResult{httpResult(agentapi.CheckOK, 0, 5)}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.CheckPerformance(ctx, base.Add(-time.Hour), base.Add(time.Hour), 4)
	if err != nil || len(got) != 2 || got[0].Host != "a" || got[1].Host != "b" {
		t.Fatalf("order wrong: %v err=%v", got, err)
	}
	// A range that does not contain the run is empty (the end is exclusive).
	got, err = s.CheckPerformance(ctx, base.Add(-time.Hour), base, 4)
	if err != nil || len(got) != 0 {
		t.Fatalf("got=%v err=%v, want none", got, err)
	}
	if _, err := s.CheckPerformance(ctx, base, base, 4); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty range err = %v", err)
	}
	if _, err := s.CheckPerformance(ctx, base, base.Add(time.Hour), 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero buckets err = %v", err)
	}
}

func TestCheckPerformanceNoLatencyStillHasAvailability(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	res := agentapi.CheckResult{ID: "units", Status: agentapi.CheckFail, Metrics: map[string]float64{}}
	if err := s.SaveCheckResults(ctx, "h1", base, []agentapi.CheckResult{res}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.CheckPerformance(ctx, base.Add(-time.Hour), base.Add(time.Hour), 2)
	if len(got) != 1 || got[0].Latency.N != 0 || got[0].Availability() != 0 || len(got[0].Series) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestRollupPrunesOldCheckSamples(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := base.Add(40 * 24 * time.Hour)
	old := httpResult(agentapi.CheckOK, 0, 1)
	if err := s.SaveCheckResults(ctx, "h1", now.Add(-31*24*time.Hour), []agentapi.CheckResult{old}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCheckResults(ctx, "h1", now.Add(-time.Hour), []agentapi.CheckResult{old}); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(ctx, now); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "check_samples"); n != 1 {
		t.Fatalf("samples after prune = %d, want 1", n)
	}
}
