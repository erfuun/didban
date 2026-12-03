package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"didban/internal/agentapi"
)

type perfWire struct {
	Range  string
	Checks []struct {
		ID, Label, Host, Project, Service string
		Runs, Failures                    int
		Availability                      float64
		Latency                           struct {
			N                                 int
			Min, Avg, P50, P90, P95, P99, Max float64
		}
		Series []struct{ P50, P95, P99 float64 }
	}
	Hosts []struct {
		Host      string
		Reachable bool
		NumCPU    int
		Basis     string
		CPU, Mem  struct {
			N                       int
			Avg, P50, P95, P99, Max float64
		}
	}
}

func TestPerformanceChecksAndHosts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// 50 runs over the last 50 minutes; latency 10..500 ms in steps of 10, the
	// last run failed.
	var runs []agentapi.CheckResult
	for i := 1; i <= 50; i++ {
		r := agentapi.CheckResult{
			ID: "afraz-http", Label: "Afraz health", Project: "afraz-prod", Service: "web",
			Status: agentapi.CheckOK, AgeSec: int64((50 - i) * 60),
			Metrics: map[string]float64{"latency_ms": float64(i * 10)},
		}
		if i == 50 {
			r.Status, r.Metrics = agentapi.CheckFail, map[string]float64{}
		}
		runs = append(runs, r)
	}
	if err := e.store.SaveCheckResults(ctx, "risweb", e.now, runs); err != nil {
		t.Fatal(err)
	}
	e.state.SetChecks("risweb", runs[:1], e.now)

	// Two host samples, CPU 20 and 80.
	for i, cpu := range []float64{20, 80} {
		snap := hostSnap()
		snap.Host.CPUPercent = cpu
		snap.Time = e.now.Add(-time.Duration(2-i) * time.Minute)
		if err := e.store.SaveSnapshot(ctx, "risweb", snap); err != nil {
			t.Fatal(err)
		}
	}
	e.state.Set("risweb", hostSnap(), e.now)

	p := decode[perfWire](t, e.get("/api/performance?range=1h"), http.StatusOK)
	if p.Range != "1h" || len(p.Checks) != 1 || len(p.Hosts) != 1 {
		t.Fatalf("perf = %+v", p)
	}
	c := p.Checks[0]
	if c.Host != "risweb" || c.Label != "Afraz health" || c.Project != "afraz-prod" || c.Service != "web" {
		t.Errorf("identity = %+v", c)
	}
	if c.Runs != 50 || c.Failures != 1 || c.Availability != 98 {
		t.Errorf("runs=%d failures=%d availability=%v", c.Runs, c.Failures, c.Availability)
	}
	// 49 latencies 10..490: nearest-rank p50 = 25th = 250, p95 = 47th = 470, p99 = 49th = 490.
	if l := c.Latency; l.N != 49 || l.Min != 10 || l.P50 != 250 || l.P95 != 470 || l.P99 != 490 || l.Max != 490 {
		t.Errorf("latency = %+v", l)
	}
	if len(c.Series) == 0 {
		t.Error("no latency series")
	}

	h := p.Hosts[0]
	if h.Host != "risweb" || !h.Reachable || h.NumCPU != 4 || h.Basis != "raw" {
		t.Errorf("host = %+v", h)
	}
	if h.CPU.N != 2 || h.CPU.Avg != 50 || h.CPU.P50 != 20 || h.CPU.P99 != 80 || h.CPU.Max != 80 {
		t.Errorf("cpu = %+v", h.CPU)
	}
	if h.Mem.P95 != 75 {
		t.Errorf("mem p95 = %v, want 75", h.Mem.P95)
	}
}

func TestPerformanceDefaultsAndRanges(t *testing.T) {
	e := newEnv(t)
	if p := decode[perfWire](t, e.get("/api/performance"), http.StatusOK); p.Range != "24h" || p.Checks == nil || p.Hosts == nil {
		t.Errorf("default = %+v", p)
	}
	if p := decode[perfWire](t, e.get("/api/performance?range=7d"), http.StatusOK); p.Range != "7d" {
		t.Errorf("7d = %+v", p)
	}
	if got := decode[apiError](t, e.get("/api/performance?range=2h"), http.StatusBadRequest); got.Error != "invalid_range" {
		t.Errorf("range=2h: %q", got.Error)
	}
}

func TestPerformanceLongRangeSaysAveraged(t *testing.T) {
	e := newEnv(t)
	e.state.Set("risweb", hostSnap(), e.now)
	for _, c := range []struct{ rng, basis string }{{"24h", "raw"}, {"7d", "avg5m"}, {"30d", "avg5m"}} {
		p := decode[perfWire](t, e.get("/api/performance?range="+c.rng), http.StatusOK)
		if len(p.Hosts) != 1 || p.Hosts[0].Basis != c.basis {
			t.Errorf("range %s: hosts = %+v, want basis %s", c.rng, p.Hosts, c.basis)
		}
	}
}

func TestPerformanceCheckWithoutLiveStateFallsBackToID(t *testing.T) {
	e := newEnv(t)
	res := []agentapi.CheckResult{{ID: "gone-check", Status: agentapi.CheckOK, Metrics: map[string]float64{"latency_ms": 5}}}
	if err := e.store.SaveCheckResults(context.Background(), "oldhost", e.now, res); err != nil {
		t.Fatal(err)
	}
	p := decode[perfWire](t, e.get("/api/performance?range=1h"), http.StatusOK)
	if len(p.Checks) != 1 || p.Checks[0].Label != "gone-check" || p.Checks[0].Project != "" {
		t.Errorf("checks = %+v", p.Checks)
	}
}
