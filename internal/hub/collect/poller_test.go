package collect

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/store"
)

var _ MetricsStore = (*store.Store)(nil)

// NewClientAPI must hand back something that satisfies AgentAPI.
func TestNewClientAPISatisfiesAgentAPI(t *testing.T) {
	var _ AgentAPI = NewClientAPI(&agentapi.Client{})
}

type fakeAPI struct {
	mu   sync.Mutex
	snap agentapi.Snapshot
	err  error
	call func(ctx context.Context) (agentapi.Snapshot, error)
}

func (f *fakeAPI) Snapshot(ctx context.Context) (agentapi.Snapshot, error) {
	if f.call != nil {
		return f.call(ctx)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap, f.err
}

func (f *fakeAPI) fail(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *fakeAPI) Streams(context.Context) ([]agentapi.Stream, error) { return nil, nil }
func (f *fakeAPI) FollowLogs(context.Context, string, time.Time) (LogStream, error) {
	return nil, errors.New("not used")
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// hubNow is near the real clock so the store reads recent data as raw samples.
var hubNow = time.Now().UTC().Truncate(time.Second)

func newPoller(s MetricsStore, agents ...Agent) *Poller {
	return &Poller{Agents: agents, Store: s, State: &State{}, Interval: time.Hour, Now: func() time.Time { return hubNow }}
}

func sampleSnap() agentapi.Snapshot {
	// The agent clock is deliberately far from the hub clock.
	at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	return agentapi.Snapshot{
		Time:       at,
		Host:       agentapi.HostStats{CPUPercent: 42, MemTotal: 10, MemAvailable: 5},
		Containers: []agentapi.Container{{ID: "x", Name: "web", CPUPercent: 3, MemBytes: 9, StatsAt: at}},
	}
}

func TestPollerStoresSnapshotAndState(t *testing.T) {
	st := newStore(t)
	api := &fakeAPI{snap: sampleSnap()}
	p := newPoller(st, Agent{Name: "h1", API: api})
	p.PollOnce(t.Context())

	hosts := p.State.Hosts()
	if len(hosts) != 1 || !hosts[0].Reachable || hosts[0].Snapshot == nil || !hosts[0].LastSeen.Equal(hubNow) || hosts[0].LastError != "" {
		t.Fatalf("state: %+v", hosts)
	}
	pts, err := st.HostSeries(t.Context(), "h1", hubNow.Add(-time.Minute), hubNow.Add(time.Minute))
	if err != nil || len(pts) != 1 || pts[0].CPUPercent != 42 || !pts[0].Time.Equal(hubNow) {
		t.Fatalf("host series (hub clock expected): %+v err=%v", pts, err)
	}
	cps, err := st.ContainerSeries(t.Context(), "h1", "web", hubNow.Add(-time.Minute), hubNow.Add(time.Minute))
	if err != nil || len(cps) != 1 || cps[0].MemBytes != 9 {
		t.Fatalf("container series: %+v err=%v", cps, err)
	}
}

func TestPollerMarksAgentUnreachable(t *testing.T) {
	st := newStore(t)
	api := &fakeAPI{snap: sampleSnap()}
	p := newPoller(st, Agent{Name: "h1", API: api})
	p.PollOnce(t.Context())
	first := p.State.Hosts()[0].Snapshot

	api.fail(errors.New(strings.Repeat("é", 400)))
	p.PollOnce(t.Context())
	h := p.State.Hosts()[0]
	if h.Reachable || h.Snapshot != first || len([]rune(h.LastError)) != 300 || !h.LastSeen.Equal(hubNow) {
		t.Fatalf("after failure: %+v", h)
	}

	api.fail(nil)
	p.PollOnce(t.Context())
	if h := p.State.Hosts()[0]; !h.Reachable || h.LastError != "" {
		t.Fatalf("after recovery: %+v", h)
	}
}

func TestPollerOneSlowAgentDoesNotBlockOthers(t *testing.T) {
	st := newStore(t)
	fastCalled := make(chan struct{})
	fast := &fakeAPI{call: func(context.Context) (agentapi.Snapshot, error) {
		close(fastCalled)
		return sampleSnap(), nil
	}}
	// The slow agent only answers once the fast one was asked, which can only
	// happen if agents are polled in parallel.
	slow := &fakeAPI{call: func(ctx context.Context) (agentapi.Snapshot, error) {
		select {
		case <-fastCalled:
			return sampleSnap(), nil
		case <-ctx.Done():
			return agentapi.Snapshot{}, ctx.Err()
		}
	}}
	p := newPoller(st, Agent{Name: "a-slow", API: slow}, Agent{Name: "b-fast", API: fast})
	p.timeout = 5 * time.Second
	p.PollOnce(t.Context())
	for _, h := range p.State.Hosts() {
		if !h.Reachable {
			t.Fatalf("%s unreachable: %s", h.Name, h.LastError)
		}
	}
}

func TestPollerTimeoutMarksHungAgentUnreachable(t *testing.T) {
	st := newStore(t)
	hung := &fakeAPI{call: func(ctx context.Context) (agentapi.Snapshot, error) {
		<-ctx.Done()
		return agentapi.Snapshot{}, ctx.Err()
	}}
	ok := &fakeAPI{snap: sampleSnap()}
	p := newPoller(st, Agent{Name: "hung", API: hung}, Agent{Name: "ok", API: ok})
	p.timeout = 20 * time.Millisecond
	p.PollOnce(t.Context())
	hosts := p.State.Hosts()
	if hosts[0].Name != "hung" || hosts[0].Reachable || hosts[1].Name != "ok" || !hosts[1].Reachable {
		t.Fatalf("hosts: %+v", hosts)
	}
}

type failingStore struct{ saves atomic.Int32 }

func (f *failingStore) SaveSnapshot(context.Context, string, agentapi.Snapshot) error {
	f.saves.Add(1)
	return errors.New("disk full")
}
func (f *failingStore) Rollup(context.Context, time.Time) error { return nil }

func TestPollerSaveFailureKeepsHostReachable(t *testing.T) {
	fs := &failingStore{}
	p := newPoller(fs, Agent{Name: "h1", API: &fakeAPI{snap: sampleSnap()}})
	p.PollOnce(t.Context())
	if fs.saves.Load() != 1 || !p.State.Hosts()[0].Reachable {
		t.Fatalf("saves=%d hosts=%+v", fs.saves.Load(), p.State.Hosts())
	}
}

func TestStateListsUnpolledHostsSortedWithoutSnapshot(t *testing.T) {
	var s State
	s.Register("zeta")
	s.Register("alpha")
	hosts := s.Hosts()
	if len(hosts) != 2 || hosts[0].Name != "alpha" || hosts[1].Name != "zeta" || hosts[0].Reachable || hosts[0].Snapshot != nil {
		t.Fatalf("%+v", hosts)
	}
}

func TestStateSnapshotIsIsolatedFromCallerMutation(t *testing.T) {
	var s State
	snap := sampleSnap()
	s.Set("h", snap, hubNow)
	snap.Containers[0].Name = "mutated"
	if got := s.Hosts()[0].Snapshot.Containers[0].Name; got != "web" {
		t.Fatalf("state aliased caller slice: %q", got)
	}
}

func TestStateConcurrentUse(t *testing.T) {
	var s State
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				s.Set("h", sampleSnap(), hubNow)
				s.Fail("h", errors.New("x"), hubNow)
				_ = s.Hosts()
			}
		}()
	}
	wg.Wait()
}

type rollupStore struct {
	polled  chan struct{}
	rollups atomic.Int32
}

func (r *rollupStore) SaveSnapshot(context.Context, string, agentapi.Snapshot) error {
	select {
	case r.polled <- struct{}{}:
	default:
	}
	return nil
}
func (r *rollupStore) Rollup(context.Context, time.Time) error { r.rollups.Add(1); return nil }

func TestRunPollsImmediatelyAndStopsOnCancel(t *testing.T) {
	rs := &rollupStore{polled: make(chan struct{}, 1)}
	p := newPoller(rs, Agent{Name: "h1", API: &fakeAPI{snap: sampleSnap()}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	select {
	case <-rs.polled: // first poll happened without waiting for the 1h interval
	case <-time.After(5 * time.Second):
		t.Fatal("no immediate poll")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

type deadlineStore struct{ saveErr atomic.Value }

func (d *deadlineStore) SaveSnapshot(ctx context.Context, _ string, _ agentapi.Snapshot) error {
	d.saveErr.Store(struct{ err error }{ctx.Err()})
	return nil
}
func (d *deadlineStore) Rollup(context.Context, time.Time) error { return nil }

// An agent that answers right at its deadline must still get a usable save context.
func TestPollerSaveHasOwnDeadline(t *testing.T) {
	ds := &deadlineStore{}
	late := &fakeAPI{call: func(ctx context.Context) (agentapi.Snapshot, error) {
		<-ctx.Done() // answer only after the poll deadline has passed
		return sampleSnap(), nil
	}}
	p := newPoller(ds, Agent{Name: "h1", API: late})
	p.timeout = 20 * time.Millisecond
	p.PollOnce(t.Context())
	got, ok := ds.saveErr.Load().(struct{ err error })
	if !ok || got.err != nil {
		t.Fatalf("save ctx error = %+v (called=%v)", got, ok)
	}
}

// checkAPI is a fakeAPI that also serves checks.
type checkAPI struct {
	fakeAPI
	res  []agentapi.CheckResult
	cerr error
}

func (c *checkAPI) Checks(context.Context) ([]agentapi.CheckResult, error) { return c.res, c.cerr }

var _ CheckAPI = clientAPI{}

func TestPollerStoresChecksAndKeepsThemWhenFetchFails(t *testing.T) {
	api := &checkAPI{fakeAPI: fakeAPI{snap: sampleSnap()}, res: []agentapi.CheckResult{
		{ID: "afraz-http", Status: agentapi.CheckOK, Metrics: map[string]float64{"cert_days": 30}},
	}}
	p := newPoller(newStore(t), Agent{Name: "h1", API: api})
	p.PollOnce(t.Context())
	h := p.State.Hosts()[0]
	if len(h.Checks) != 1 || h.Checks[0].Metrics["cert_days"] != 30 || !h.ChecksAt.Equal(hubNow) || !h.Reachable {
		t.Fatalf("checks = %+v", h)
	}

	api.cerr = errors.New("boom")
	p.PollOnce(t.Context())
	h = p.State.Hosts()[0]
	if len(h.Checks) != 1 || !h.Reachable {
		t.Fatalf("a failed fetch must keep old checks and not mark the host down: %+v", h)
	}

	api.cerr = &agentapi.Error{Status: 404, Message: "not found"}
	p.PollOnce(t.Context())
	if h = p.State.Hosts()[0]; len(h.Checks) != 1 || !h.Reachable {
		t.Fatalf("404 = %+v", h)
	}
}

func TestPollerIgnoresAgentsWithoutChecks(t *testing.T) {
	p := newPoller(newStore(t), Agent{Name: "h1", API: &fakeAPI{snap: sampleSnap()}})
	p.PollOnce(t.Context())
	if h := p.State.Hosts()[0]; h.Checks != nil || !h.Reachable {
		t.Fatalf("host = %+v", h)
	}
}

func TestSetKeepsChecksAndFailKeepsThem(t *testing.T) {
	var s State
	s.SetChecks("h", []agentapi.CheckResult{{ID: "a"}}, hubNow)
	s.Set("h", sampleSnap(), hubNow)
	s.Fail("h", errors.New("x"), hubNow)
	if h := s.Hosts()[0]; len(h.Checks) != 1 {
		t.Fatalf("checks lost: %+v", h)
	}
}

// dbAPI is a fakeAPI that also serves units and PostgreSQL.
type dbAPI struct {
	fakeAPI
	units    []agentapi.Unit
	unitsErr error
	pg       agentapi.Postgres
	pgErr    error
}

func (d *dbAPI) Units(context.Context) ([]agentapi.Unit, error)      { return d.units, d.unitsErr }
func (d *dbAPI) Postgres(context.Context) (agentapi.Postgres, error) { return d.pg, d.pgErr }

var (
	_ UnitAPI     = clientAPI{}
	_ PostgresAPI = clientAPI{}
)

func TestPollerStoresUnitsAndPostgres(t *testing.T) {
	api := &dbAPI{
		fakeAPI: fakeAPI{snap: sampleSnap()},
		units:   []agentapi.Unit{{Name: "postgresql@16-main.service", Kind: "service", Active: "active"}},
		pg:      agentapi.Postgres{Up: true, Version: "16.4", Connections: map[string]int{"active": 2}},
	}
	p := newPoller(newStore(t), Agent{Name: "db1", API: api})
	p.PollOnce(t.Context())
	h := p.State.Hosts()[0]
	if len(h.Units) != 1 || !h.UnitsAt.Equal(hubNow) || h.Postgres == nil || h.Postgres.Version != "16.4" || !h.PostgresAt.Equal(hubNow) || !h.Reachable {
		t.Fatalf("host = %+v", h)
	}

	// A failed or unavailable fetch keeps the old values and does not mark the host down.
	for _, err := range []error{errors.New("boom"), &agentapi.Error{Status: 404}, &agentapi.Error{Status: 503}} {
		api.unitsErr, api.pgErr = err, err
		p.PollOnce(t.Context())
		if h = p.State.Hosts()[0]; len(h.Units) != 1 || h.Postgres == nil || !h.Reachable {
			t.Fatalf("after %v: %+v", err, h)
		}
	}
}

func TestPollerLeavesHostsWithoutDatabaseAlone(t *testing.T) {
	p := newPoller(newStore(t), Agent{Name: "h1", API: &fakeAPI{snap: sampleSnap()}})
	p.PollOnce(t.Context())
	if h := p.State.Hosts()[0]; h.Units != nil || h.Postgres != nil || !h.Reachable {
		t.Fatalf("host = %+v", h)
	}
}

func TestStateSetKeepsUnitsAndPostgres(t *testing.T) {
	var s State
	s.SetUnits("h", []agentapi.Unit{{Name: "a.service"}}, hubNow)
	s.SetPostgres("h", agentapi.Postgres{Up: true, Connections: map[string]int{"idle": 1}}, hubNow)
	s.Set("h", sampleSnap(), hubNow)
	s.Fail("h", errors.New("x"), hubNow)
	if h := s.Hosts()[0]; len(h.Units) != 1 || h.Postgres == nil {
		t.Fatalf("lost: %+v", h)
	}
}

func TestPollerKeepsCheckHistory(t *testing.T) {
	st := newStore(t)
	api := &checkAPI{fakeAPI: fakeAPI{snap: sampleSnap()}, res: []agentapi.CheckResult{
		{ID: "afraz-http", Status: agentapi.CheckOK, AgeSec: 5, Metrics: map[string]float64{"latency_ms": 180}},
	}}
	p := newPoller(st, Agent{Name: "h1", API: api})
	p.PollOnce(t.Context())
	p.PollOnce(t.Context()) // the same run fetched again is not a second sample
	got, err := st.CheckPerformance(t.Context(), hubNow.Add(-time.Hour), hubNow.Add(time.Hour), 4)
	if err != nil || len(got) != 1 {
		t.Fatalf("got=%v err=%v", got, err)
	}
	if c := got[0]; c.Host != "h1" || c.ID != "afraz-http" || c.Runs != 1 || c.Latency.P99 != 180 {
		t.Fatalf("history = %+v", c)
	}
}

// checkSaverFails is a store whose check history cannot be written.
type checkSaverFails struct{ failingStore }

func (*checkSaverFails) SaveCheckResults(context.Context, string, time.Time, []agentapi.CheckResult) error {
	return errors.New("disk full")
}

func TestPollerCheckHistoryFailureKeepsHostReachable(t *testing.T) {
	api := &checkAPI{fakeAPI: fakeAPI{snap: sampleSnap()}, res: []agentapi.CheckResult{{ID: "a", Status: agentapi.CheckOK}}}
	p := newPoller(&checkSaverFails{}, Agent{Name: "h1", API: api})
	p.PollOnce(t.Context())
	h := p.State.Hosts()[0]
	if !h.Reachable || len(h.Checks) != 1 {
		t.Fatalf("host = %+v", h)
	}
}
