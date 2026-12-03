package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"didban/internal/agentapi"
	"didban/internal/config"
	"didban/internal/hub/collect"
	"didban/internal/hub/live"
	"didban/internal/hub/loki"
	"didban/internal/hub/store"
)

type fakeQuerier struct {
	mu      sync.Mutex
	queries []loki.LogQuery
	answer  func(q loki.LogQuery) ([]loki.Result, error)
}

func (f *fakeQuerier) Query(_ context.Context, q loki.LogQuery) ([]loki.Result, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	answer := f.answer
	f.mu.Unlock()
	if answer == nil {
		return nil, nil
	}
	return answer(q)
}

func (f *fakeQuerier) seen() []loki.LogQuery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]loki.LogQuery(nil), f.queries...)
}

type env struct {
	t      *testing.T
	srv    *httptest.Server
	store  *store.Store
	state  *collect.State
	logs   *fakeQuerier
	live   *live.Fanout[collect.LogEvent]
	now    time.Time // the clock's start
	clock  *testClock
	cookie *http.Cookie
	csrf   string
}

var testApps = []config.AppLabel{
	{Project: "afraz-prod", Label: "Afraz"},
	{Project: "scholaratlas-prod", Label: "ScholarAtlas"},
}

// testClock is the API and session clock; tests may move it forward.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newEnv serves the API over a temp store with one live admin session. The
// clock is wall time so the store's raw-vs-rollup choice agrees with it.
func newEnv(t *testing.T, opts ...func(*Config)) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC().Truncate(time.Second)
	clk := &testClock{t: now}
	clock := clk.Now
	e := &env{t: t, store: st, state: &collect.State{}, logs: &fakeQuerier{}, live: &live.Fanout[collect.LogEvent]{}, now: now, clock: clk}
	cfg := Config{
		Store: st, Hosts: e.state, Logs: e.logs, Live: e.live,
		Auth: NewAuthManager(st, clock), Apps: testApps,
		UI:  fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>didban</title>")}},
		Now: clock, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, o := range opts {
		o(&cfg)
	}
	e.srv = httptest.NewServer(New(cfg))
	t.Cleanup(e.srv.Close)

	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	sum := sha256.Sum256(raw)
	e.csrf = "csrf-for-tests"
	if err := st.CreateSession(context.Background(), sum[:], e.csrf, now); err != nil {
		t.Fatal(err)
	}
	e.cookie = &http.Cookie{Name: "didban_session", Value: base64.RawURLEncoding.EncodeToString(raw)}
	return e
}

type reqOpt func(*http.Request)

func noAuth(r *http.Request) { r.Header.Del("Cookie"); r.Header.Del("X-CSRF-Token") }
func noCSRF(r *http.Request) { r.Header.Del("X-CSRF-Token") }

func (e *env) do(method, path, body string, opts ...reqOpt) *http.Response {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	r.AddCookie(e.cookie)
	r.Header.Set("X-CSRF-Token", e.csrf)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(r)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func (e *env) get(path string) *http.Response { return e.do(http.MethodGet, path, "") }

func decode[T any](t *testing.T, resp *http.Response, want int) T {
	t.Helper()
	var v T
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("status %d, want %d: %s", resp.StatusCode, want, body)
	}
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

type apiError struct {
	Error  string `json:"error"`
	Detail string `json:"detail"`
}

func container(project, service, state, health, rev string) agentapi.Container {
	name := service
	if project != "" {
		name = project + "-" + service + "-1"
	}
	return agentapi.Container{
		ID: "0123456789ab", Name: name, Project: project, Service: service, State: state, Health: health,
		Revision: rev, CPUPercent: 1, MemBytes: 100, MemLimit: 1000,
	}
}

func hostSnap(cs ...agentapi.Container) agentapi.Snapshot {
	return agentapi.Snapshot{
		Host: agentapi.HostStats{
			CPUPercent: 42, Load1: 1.5, NumCPU: 4, MemTotal: 1000, MemAvailable: 250,
			Disks: []agentapi.Disk{{Mount: "/", Total: 100, Used: 80}, {Mount: "/var", Total: 100, Used: 10}},
		},
		Containers: cs,
	}
}

func TestAllAPIRoutesRequireAuth(t *testing.T) {
	e := newEnv(t)
	for _, rt := range []struct{ method, path string }{
		{"POST", "/api/logout"},
		{"GET", "/api/me"},
		{"GET", "/api/overview"},
		{"GET", "/api/apps/afraz-prod"},
		{"GET", "/api/apps/afraz-prod/web"},
		{"GET", "/api/hosts/risweb"},
		{"GET", "/api/performance"},
		{"GET", "/api/logs?host=risweb"},
		{"GET", "/api/logs/context?host=risweb&container=c&time=2026-01-01T00:00:00Z"},
		{"GET", "/api/live/logs?host=risweb"},
		{"GET", "/api/errors"},
		{"GET", "/api/errors/1"},
		{"POST", "/api/errors/1/status"},
		{"GET", "/api/alerts"},
		{"POST", "/api/alerts/mute"},
		{"POST", "/api/alerts/unmute"},
		{"GET", "/api/settings"},
		{"PUT", "/api/settings/telegram"},
		{"POST", "/api/settings/telegram/test"},
		{"PUT", "/api/settings/thresholds"},
		{"POST", "/api/settings/password"},
	} {
		resp := e.do(rt.method, rt.path, "", noAuth)
		if got := decode[apiError](t, resp, http.StatusUnauthorized); got.Error != "unauthenticated" {
			t.Errorf("%s %s: error %q", rt.method, rt.path, got.Error)
		}
	}
	health := decode[map[string]string](t, e.do("GET", "/api/health", "", noAuth), http.StatusOK)
	if health["status"] != "ok" {
		t.Errorf("health = %v", health)
	}
	if got := e.do("GET", "/api/health", "", noAuth).Header.Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("security headers missing: X-Frame-Options %q", got)
	}
}

func TestAuthManagerUsesProductionLimits(t *testing.T) {
	now := time.Now()
	m := NewAuthManager(nil, func() time.Time { return now })
	if m.Idle != 12*time.Hour {
		t.Errorf("Idle = %s, want 12h", m.Idle)
	}
	for i := range 5 {
		if ok, _ := m.Limiter.Reserve("192.0.2.1"); !ok {
			t.Fatalf("attempt %d blocked", i+1)
		}
	}
	ok, retry := m.Limiter.Reserve("192.0.2.1")
	if ok || retry <= 14*time.Minute || retry > 15*time.Minute {
		t.Errorf("sixth attempt ok=%v retry=%s, want blocked for 15m", ok, retry)
	}
}

func TestLoginIsPostOnly(t *testing.T) {
	e := newEnv(t)
	if resp := e.do("GET", "/api/login", "", noAuth); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/login status %d, want 405", resp.StatusCode)
	}
	// Wrong credentials reach the real handler.
	if got := decode[apiError](t, e.do("POST", "/api/logout", "", noCSRF), http.StatusForbidden); got.Error != "csrf" {
		t.Errorf("logout without CSRF: %+v", got)
	}
	resp := e.do("POST", "/api/login", `{"username":"admin","password":"wrong-password-x"}`, noAuth)
	if got := decode[apiError](t, resp, http.StatusUnauthorized); got.Error != "invalid_credentials" {
		t.Errorf("error %q", got.Error)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	e := newEnv(t)
	// Non-canonical spellings of API paths must never reach the SPA index.
	for _, p := range []string{"/api/nope", "/api/apps", "/api/errors/1/other", "/api", "/api/", "//api/overview", "/./api/overview", "/x/../api/overview"} {
		resp := e.get(p)
		if got := decode[apiError](t, resp, http.StatusNotFound); got.Error != "not_found" {
			t.Errorf("%s: error %q", p, got.Error)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: content type %q", p, ct)
		}
	}
}

func TestWrongMethodIs405(t *testing.T) {
	e := newEnv(t)
	for _, rt := range []struct{ method, path string }{
		{"POST", "/api/overview"},
		{"DELETE", "/api/errors/1"},
		{"GET", "/api/errors/1/status"},
		{"POST", "/logs"},
	} {
		if resp := e.do(rt.method, rt.path, ""); resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status %d, want 405", rt.method, rt.path, resp.StatusCode)
		}
	}
}

type overviewWire struct {
	Apps []struct {
		Project, Label, Revision, Status string
		Services                         []struct{ Service, Status, Container string }
	}
	Hosts []struct {
		Name                                       string
		Reachable, Stale                           bool
		LastError                                  string
		CPUPercent, MemUsedPercent, DiskMaxPercent float64
		NumCPU                                     int `json:"numCpu"`
		CPUSpark                                   []float64
	}
	TopErrors []struct {
		ID       int64
		Title    string
		Status   string
		Count24h int64
		Spark24h []int
	}
}

func TestOverviewOrdersAppsAndDerivesStatus(t *testing.T) {
	e := newEnv(t)
	e.state.Set("risweb", hostSnap(
		container("zeta", "app", "running", "unhealthy", ""),
		container("scholaratlas-prod", "web", "running", "healthy", "bbbbbbb"),
		container("afraz-prod", "worker", "exited", "", "1111111"),
		container("afraz-prod", "web", "running", "", "aaaaaaa"),
		container("", "portainer", "running", "", ""),
		container("alpha", "db", "running", "starting", ""),
	), e.now.Add(-5*time.Second))

	ov := decode[overviewWire](t, e.get("/api/overview"), http.StatusOK)
	var got []string
	for _, a := range ov.Apps {
		got = append(got, a.Label+":"+a.Status)
	}
	want := "Afraz:down ScholarAtlas:ok alpha:warn zeta:warn Other:ok"
	if strings.Join(got, " ") != want {
		t.Fatalf("apps = %v, want %s", got, want)
	}
	afraz := ov.Apps[0]
	if afraz.Revision != "aaaaaaa" {
		t.Errorf("afraz revision %q, want the web service's", afraz.Revision)
	}
	if len(afraz.Services) != 2 || afraz.Services[0].Service != "web" || afraz.Services[1].Status != "down" {
		t.Errorf("afraz services = %+v", afraz.Services)
	}
	if ov.Apps[4].Project != "" || ov.Apps[4].Services[0].Container != "portainer" {
		t.Errorf("Other app = %+v", ov.Apps[4])
	}
}

func TestOverviewReportsStaleHost(t *testing.T) {
	e := newEnv(t)
	e.state.Set("risdb", hostSnap(), e.now.Add(-46*time.Second))
	e.state.Set("risweb", hostSnap(), e.now.Add(-30*time.Second))
	e.state.Fail("risweb", errors.New("dial tcp: connection refused"), e.now)
	e.state.Set("ristest", hostSnap(), e.now.Add(-10*time.Second))

	ov := decode[overviewWire](t, e.get("/api/overview"), http.StatusOK)
	if len(ov.Hosts) != 3 {
		t.Fatalf("hosts = %+v", ov.Hosts)
	}
	db, test, web := ov.Hosts[0], ov.Hosts[1], ov.Hosts[2]
	if !db.Reachable || !db.Stale {
		t.Errorf("risdb last seen 46s ago: %+v, want reachable and stale", db)
	}
	if web.Reachable || !web.Stale || web.CPUPercent != 42 || web.LastError == "" {
		t.Errorf("risweb after failure: %+v, want unreachable, stale, last CPU kept", web)
	}
	if !test.Reachable || test.Stale {
		t.Errorf("ristest: %+v, want fresh", test)
	}
	if test.MemUsedPercent != 75 || test.DiskMaxPercent != 80 || test.NumCPU != 4 {
		t.Errorf("figures = %+v", test)
	}
}

func TestOverviewHostSparkAndTopErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.state.Set("risweb", hostSnap(), e.now)
	for _, s := range []struct {
		ago time.Duration
		cpu float64
	}{{50 * time.Minute, 10}, {2 * time.Minute, 20}, {1 * time.Minute, 40}} {
		snap := hostSnap()
		snap.Time, snap.Host.CPUPercent = e.now.Add(-s.ago), s.cpu
		if err := e.store.SaveSnapshot(ctx, "risweb", snap); err != nil {
			t.Fatal(err)
		}
	}
	record := func(key string, ago time.Duration) int64 {
		g, _, err := e.store.RecordError(ctx, store.Occurrence{
			Key: key, Title: "KeyError " + key, Project: "afraz-prod", Service: "web",
			Host: "risweb", Container: "afraz-prod-web-1", Time: e.now.Add(-ago),
		})
		if err != nil {
			t.Fatal(err)
		}
		return g.ID
	}
	for i := range 6 {
		record(string(rune('a'+i)), time.Duration(i+1)*time.Minute)
	}
	record("a", 30*time.Second) // a second occurrence, newest
	resolved := record("resolved", 0)
	if err := e.store.SetErrorStatus(ctx, resolved, store.StatusResolved); err != nil {
		t.Fatal(err)
	}
	record("old", 25*time.Hour)

	ov := decode[overviewWire](t, e.get("/api/overview"), http.StatusOK)
	spark := ov.Hosts[0].CPUSpark
	if len(spark) != 12 || spark[2] != 10 || spark[11] != 30 || spark[5] != 0 {
		t.Errorf("cpu spark = %v, want 12 five-minute means", spark)
	}
	var titles []string
	for _, er := range ov.TopErrors {
		titles = append(titles, er.Title)
	}
	if strings.Join(titles, ",") != "KeyError a,KeyError b,KeyError c,KeyError d,KeyError e" {
		t.Errorf("top errors = %v", titles)
	}
	top := ov.TopErrors[0]
	if top.Count24h != 2 || len(top.Spark24h) != 24 || top.Spark24h[23] < 1 || top.Status != "new" {
		t.Errorf("top error = %+v", top)
	}
}

func TestAppAndServiceDetail(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	web := container("afraz-prod", "web", "running", "", "aaaaaaa")
	web.StatsAt = e.now
	snap := hostSnap(web, container("afraz-prod", "worker", "running", "", ""))
	snap.Time = e.now.Add(-time.Minute)
	e.state.Set("risweb", snap, e.now)
	if err := e.store.SaveSnapshot(ctx, "risweb", snap); err != nil {
		t.Fatal(err)
	}
	for _, svc := range []string{"web", "worker"} {
		if _, _, err := e.store.RecordError(ctx, store.Occurrence{
			Key: svc, Title: svc + " failed", Project: "afraz-prod", Service: svc,
			Host: "risweb", Container: "afraz-prod-" + svc + "-1", Time: e.now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	app := decode[struct {
		App    struct{ Label string }
		Errors []struct{ Title string }
	}](t, e.get("/api/apps/afraz-prod"), http.StatusOK)
	if app.App.Label != "Afraz" || len(app.Errors) != 2 {
		t.Errorf("app detail = %+v", app)
	}

	svc := decode[struct {
		Service struct{ Container string }
		Series  []struct {
			Time       time.Time
			CPUPercent float64
			MemBytes   uint64
		}
		Errors []struct{ Title string }
	}](t, e.get("/api/apps/afraz-prod/web"), http.StatusOK)
	if svc.Service.Container != "afraz-prod-web-1" || len(svc.Series) != 1 || svc.Series[0].MemBytes != 100 {
		t.Errorf("service detail = %+v", svc)
	}
	if len(svc.Errors) != 1 || svc.Errors[0].Title != "web failed" {
		t.Errorf("service errors = %+v", svc.Errors)
	}

	for _, p := range []string{"/api/apps/nope", "/api/apps/afraz-prod/nope"} {
		if got := decode[apiError](t, e.get(p), http.StatusNotFound); got.Error != "not_found" {
			t.Errorf("%s: %q", p, got.Error)
		}
	}
}

func TestHostDetailRange(t *testing.T) {
	e := newEnv(t)
	big := container("afraz-prod", "web", "running", "", "")
	big.CPUPercent, big.MemBytes = 90, 10
	fat := container("afraz-prod", "worker", "running", "", "")
	fat.CPUPercent, fat.MemBytes = 5, 900
	snap := hostSnap(big, fat)
	snap.Time = e.now.Add(-time.Hour - time.Minute)
	e.state.Set("risweb", snap, e.now)
	if err := e.store.SaveSnapshot(context.Background(), "risweb", snap); err != nil {
		t.Fatal(err)
	}

	type hostWire struct {
		Host           struct{ Name string }
		Series         []struct{ CPUPercent float64 }
		TopCPU, TopMem []struct{ Service string }
	}
	h1 := decode[hostWire](t, e.get("/api/hosts/risweb"), http.StatusOK)
	if len(h1.Series) != 0 {
		t.Errorf("default range 1h returned a sample from 61m ago: %+v", h1.Series)
	}
	h := decode[hostWire](t, e.get("/api/hosts/risweb?range=24h"), http.StatusOK)
	if h.Host.Name != "risweb" || len(h.Series) != 1 {
		t.Errorf("host detail = %+v", h)
	}
	if h.TopCPU[0].Service != "web" || h.TopMem[0].Service != "worker" {
		t.Errorf("top lists cpu=%+v mem=%+v", h.TopCPU, h.TopMem)
	}
	if got := decode[apiError](t, e.get("/api/hosts/risweb?range=2h"), http.StatusBadRequest); got.Error != "invalid_range" {
		t.Errorf("range=2h: %q", got.Error)
	}
	if resp := e.get("/api/hosts/nope"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown host status %d", resp.StatusCode)
	}
}

func TestLogsRejectsInvalidFilter(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct{ query, raw string }{
		{"host=risweb&project=x+y", "x y"},
		{"host=risweb&from=yesterday-ish", "yesterday-ish"},
		{"host=risweb&limit=lots-please", "lots-please"},
		{"host=risweb&regex=1&q=(unclosed", "(unclosed"},
		{"project=afraz-prod", ""},
	} {
		got := decode[apiError](t, e.get("/api/logs?"+c.query), http.StatusBadRequest)
		if got.Error != "invalid_query" || got.Detail == "" {
			t.Errorf("%s: %+v", c.query, got)
		}
		if c.raw != "" && strings.Contains(got.Detail, c.raw) {
			t.Errorf("%s: detail %q echoes the input", c.query, got.Detail)
		}
	}
	if len(e.logs.seen()) != 0 {
		t.Errorf("invalid filters reached Loki: %+v", e.logs.seen())
	}
}

type eventWire struct {
	Host, Project, Service, Container, Level, Text, Fingerprint string
	Time                                                        time.Time
}

func TestLogsIncludesOutages(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.store.AddOutage(ctx, "risweb", "afraz-prod-web-1", e.now.Add(-30*time.Minute), e.now.Add(-20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := e.store.AddOutage(ctx, "risweb", "old", e.now.Add(-3*time.Hour), e.now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.logs.answer = func(loki.LogQuery) ([]loki.Result, error) {
		return []loki.Result{{
			Labels: loki.Labels{Host: "risweb", Project: "afraz-prod", Service: "web", Container: "afraz-prod-web-1"},
			Time:   e.now.Add(-time.Minute), Line: "boom", Level: "error", Fingerprint: "fp1",
		}}, nil
	}

	res := decode[struct {
		Events  []eventWire
		Outages []struct {
			Host, Stream string
			From, To     time.Time
		}
		Truncated bool
	}](t, e.get("/api/logs?host=risweb&service=web&service=worker&level=error&q=boom"), http.StatusOK)
	if len(res.Events) != 1 || res.Events[0].Text != "boom" || res.Events[0].Fingerprint != "fp1" || res.Events[0].Service != "web" {
		t.Errorf("events = %+v", res.Events)
	}
	if len(res.Outages) != 1 || res.Outages[0].Stream != "afraz-prod-web-1" {
		t.Errorf("outages = %+v", res.Outages)
	}
	if res.Truncated {
		t.Error("1 event under the default 500 limit reported as truncated")
	}
	q := e.logs.seen()[0]
	if q.Host != "risweb" || strings.Join(q.Services, ",") != "web,worker" || q.Levels[0] != "error" ||
		q.Text != "boom" || q.Limit != 500 || !q.To.Equal(e.now) || !q.From.Equal(e.now.Add(-time.Hour)) {
		t.Errorf("query = %+v", q)
	}

	trunc := decode[struct{ Truncated bool }](t, e.get("/api/logs?host=risweb&limit=1"), http.StatusOK)
	if !trunc.Truncated {
		t.Error("len(events) == limit must report truncated")
	}
}

func TestLogsReportsLokiFailure(t *testing.T) {
	e := newEnv(t)
	e.logs.answer = func(loki.LogQuery) ([]loki.Result, error) {
		return nil, errors.New("loki: query failed with status 500")
	}
	got := decode[apiError](t, e.get("/api/logs?host=risweb"), http.StatusBadGateway)
	if got.Error != "logs_unavailable" || got.Detail != "" {
		t.Errorf("got %+v", got)
	}
}

func TestLogsContext(t *testing.T) {
	e := newEnv(t)
	at := time.Date(2026, 11, 30, 9, 0, 0, 500, time.UTC)
	e.logs.answer = func(q loki.LogQuery) ([]loki.Result, error) {
		if q.Forward {
			return []loki.Result{{Time: at, Line: "a1"}, {Time: at.Add(time.Second), Line: "a2"}}, nil
		}
		return []loki.Result{{Time: at.Add(-time.Second), Line: "b1"}, {Time: at.Add(-2 * time.Second), Line: "b2"}}, nil
	}
	res := decode[struct{ Before, After []eventWire }](t,
		e.get("/api/logs/context?host=risweb&container=afraz-prod-web-1&time=2026-11-30T09:00:00.0000005Z"), http.StatusOK)
	if len(res.Before) != 2 || res.Before[0].Text != "b2" || res.After[0].Text != "a1" {
		t.Errorf("context = %+v", res)
	}
	qs := e.logs.seen()
	if len(qs) != 2 {
		t.Fatalf("queries = %+v", qs)
	}
	for _, q := range qs {
		if q.Container != "afraz-prod-web-1" || q.Limit != 50 || q.To.Sub(q.From) != time.Hour {
			t.Errorf("query = %+v", q)
		}
		if q.Forward && !q.From.Equal(at) || !q.Forward && !q.To.Equal(at) {
			t.Errorf("query does not meet at the anchor: %+v", q)
		}
	}
	for _, bad := range []string{
		"host=risweb&container=Bad+Name&time=2026-11-30T09:00:00Z",
		"host=risweb&container=c&time=noon",
		"host=risweb&time=2026-11-30T09:00:00Z",
	} {
		if got := decode[apiError](t, e.get("/api/logs/context?"+bad), http.StatusBadRequest); got.Error != "invalid_query" {
			t.Errorf("%s: %+v", bad, got)
		}
	}
}

func TestErrorListAndDetail(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sampleAt := e.now.Add(-time.Minute)
	g, _, err := e.store.RecordError(ctx, store.Occurrence{
		Key: "fp-key", Title: "KeyError: x", Project: "afraz-prod", Service: "web",
		Host: "risweb", Container: "afraz-prod-web-1", Time: sampleAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.logs.answer = func(loki.LogQuery) ([]loki.Result, error) {
		return []loki.Result{
			{Labels: loki.Labels{Host: "risweb"}, Time: sampleAt, Line: "other error", Fingerprint: "other"},
			{Labels: loki.Labels{Host: "risweb"}, Time: sampleAt, Line: "Traceback...", Fingerprint: "fp-key"},
		}, nil
	}

	list := decode[[]struct{ ID int64 }](t, e.get("/api/errors?status=new&project=afraz-prod"), http.StatusOK)
	if len(list) != 1 || list[0].ID != g.ID {
		t.Errorf("list = %+v", list)
	}
	if got := decode[apiError](t, e.get("/api/errors?status=bogus"), http.StatusBadRequest); got.Error != "invalid_status" {
		t.Errorf("bogus status: %+v", got)
	}

	path := "/api/errors/" + itoa(g.ID)
	det := decode[struct {
		Error  struct{ Title string }
		Sample *eventWire
	}](t, e.get(path), http.StatusOK)
	if det.Error.Title != "KeyError: x" || det.Sample == nil || det.Sample.Text != "Traceback..." {
		t.Fatalf("detail = %+v sample=%+v", det, det.Sample)
	}
	q := e.logs.seen()[0]
	if q.Host != "risweb" || q.Container != "afraz-prod-web-1" ||
		!q.Forward || !q.From.Equal(sampleAt) || !q.To.Equal(sampleAt.Add(time.Second)) {
		t.Errorf("sample query = %+v", q)
	}

	e.logs.answer = func(loki.LogQuery) ([]loki.Result, error) { return nil, errors.New("loki down") }
	raw, _ := io.ReadAll(e.get(path).Body)
	if !strings.Contains(string(raw), `"sample":null`) {
		t.Errorf("Loki failure must leave the sample null: %s", raw)
	}

	for _, p := range []string{"/api/errors/abc", "/api/errors/99999", "/api/errors/1e3"} {
		if got := decode[apiError](t, e.get(p), http.StatusNotFound); got.Error != "not_found" {
			t.Errorf("%s: %+v", p, got)
		}
	}
}

func TestErrorStatusRequiresCSRF(t *testing.T) {
	e := newEnv(t)
	g, _, err := e.store.RecordError(context.Background(), store.Occurrence{
		Key: "k", Title: "t", Project: "afraz-prod", Service: "web", Time: e.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/errors/" + itoa(g.ID) + "/status"
	if got := decode[apiError](t, e.do("POST", path, `{"status":"seen"}`, noCSRF), http.StatusForbidden); got.Error != "csrf" {
		t.Errorf("no CSRF: %+v", got)
	}
	if resp := e.do("POST", path, `{"status":"seen"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d, want 204", resp.StatusCode)
	}
	if got, _ := e.store.GetError(context.Background(), g.ID); got.Status != store.StatusSeen {
		t.Errorf("stored status %q", got.Status)
	}

	for _, c := range []struct {
		path, body, code string
		status           int
	}{
		{path, `{"status":"bogus"}`, "invalid_status", 400},
		{path, `{"status":"seen","extra":1}`, "bad_request", 400},
		{path, `{"status":"seen"} {}`, "bad_request", 400},
		{path, `{"status":"seen"}}`, "bad_request", 400},
		{path, `{"status":"seen"}]`, "bad_request", 400},
		{path, `{"status":"` + strings.Repeat("x", 5000) + `"}`, "bad_request", 400},
		{"/api/errors/99999/status", `{"status":"seen"}`, "not_found", 404},
		{"/api/errors/x/status", `{"status":"seen"}`, "not_found", 404},
	} {
		if got := decode[apiError](t, e.do("POST", c.path, c.body), c.status); got.Error != c.code {
			t.Errorf("%s %s: %+v", c.path, c.body, got)
		}
	}
	plain := func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }
	if resp := e.do("POST", path, `{"status":"seen"}`, plain); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain status %d, want 415", resp.StatusCode)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// keysOf returns the sorted JSON member names of the object at path, where
// each path step is a member name or an array index.
func keysOf(t *testing.T, body []byte, path ...any) string {
	t.Helper()
	raw := json.RawMessage(body)
	for _, step := range path {
		switch k := step.(type) {
		case string:
			var m map[string]json.RawMessage
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("%v: %v in %s", path, err, body)
			}
			raw = m[k]
		case int:
			var a []json.RawMessage
			if err := json.Unmarshal(raw, &a); err != nil || len(a) <= k {
				t.Fatalf("%v: no element %d in %s", path, k, raw)
			}
			raw = a[k]
		}
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%v: %v in %s", path, err, raw)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return strings.Join(keys, " ")
}

// TestWireNames pins the exact JSON names the web client mirrors; decoding
// into Go structs would not, because encoding/json matches names loosely.
func TestWireNames(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := container("afraz-prod", "web", "running", "", "aaaaaaa")
	c.StatsAt = e.now
	snap := hostSnap(c)
	snap.Time = e.now.Add(-time.Minute)
	e.state.Set("risweb", snap, e.now)
	e.state.SetChecks("risweb", []agentapi.CheckResult{
		{ID: "afraz-http", Project: "afraz-prod", Service: "web", Status: "ok", IntervalSec: 60},
		{ID: "deploy-runner", Status: "ok", IntervalSec: 60},
	}, e.now)
	e.state.SetUnits("risweb", []agentapi.Unit{
		{Name: "afraz-backup-full.service", Kind: "service", Active: "inactive", Result: "success"},
		{Name: "afraz-backup-full.timer", Kind: "timer", Active: "active", Triggers: "afraz-backup-full.service"},
	}, e.now)
	e.state.SetPostgres("risweb", agentapi.Postgres{
		Up: true, Version: "16.4", MaxConnections: 100, Connections: map[string]int{"active": 2},
		LongestQuery: &agentapi.PGActivity{DurationSec: 3, Query: "SELECT 1"},
		Databases:    []agentapi.PGDatabase{{Name: "afraz", SizeBytes: 10}}, CollectedAt: e.now,
	}, e.now)
	if err := e.store.SaveSnapshot(ctx, "risweb", snap); err != nil {
		t.Fatal(err)
	}
	g, _, err := e.store.RecordError(ctx, store.Occurrence{
		Key: "k", Title: "t", Project: "afraz-prod", Service: "web", Time: e.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.AddOutage(ctx, "risweb", "s", e.now.Add(-10*time.Minute), e.now.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.logs.answer = func(loki.LogQuery) ([]loki.Result, error) {
		return []loki.Result{{Labels: loki.Labels{Host: "risweb"}, Time: e.now, Line: "x"}}, nil
	}
	body := func(path string) []byte {
		resp := e.get(path)
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d: %s", path, resp.StatusCode, b)
		}
		return b
	}
	const (
		app      = "checks label project revision services status"
		service  = "container cpuPercent health host memBytes memLimit project restartCount revision service state status uptimeSec"
		host     = "checks cpuPercent cpuSpark diskMaxPercent lastError lastSeen load1 memUsedPercent name numCpu reachable stale units"
		errView  = "count count24h firstSeen id lastSeen project services spark24h status title"
		check    = "detail host id label metrics project service stale status summary updatedAt"
		unit     = "active description exitCode finishedAt kind lastTrigger logService name nextElapse result stale startedAt status sub triggers"
		postgres = "connections connectionsPercent connectionsTotal databases error idleInTransaction longestQuery longestXact maxConnections stale status up updatedAt version waitingLocks warning"
		event    = "container fingerprint host level project service source text time"
	)
	ov := body("/api/overview")
	dbD := body("/api/database")
	logs := body("/api/logs?host=risweb")
	hostD := body("/api/hosts/risweb?range=24h")
	svcD := body("/api/apps/afraz-prod/web")
	ctxD := body("/api/logs/context?host=risweb&container=c&time=" + e.now.Format(time.RFC3339))
	errD := body("/api/errors/" + itoa(g.ID))
	for _, c := range []struct {
		body []byte
		path []any
		want string
	}{
		{ov, nil, "apps hosts topErrors"},
		{ov, []any{"apps", 0}, app},
		{ov, []any{"apps", 0, "services", 0}, service},
		{ov, []any{"hosts", 0}, host},
		{ov, []any{"apps", 0, "checks", 0}, check},
		{ov, []any{"hosts", 0, "checks", 0}, check},
		{ov, []any{"hosts", 0, "units", 0}, unit},
		{dbD, nil, "hosts"},
		{dbD, []any{"hosts", 0}, "backups checks host postgres reachable stale"},
		{dbD, []any{"hosts", 0, "postgres"}, postgres},
		{dbD, []any{"hosts", 0, "postgres", "databases", 0}, "cacheHitRatio deadlocks name sizeBytes tempBytes"},
		{dbD, []any{"hosts", 0, "postgres", "longestQuery"}, "application database durationSec query state"},
		{dbD, []any{"hosts", 0, "backups", 0}, "active exitCode finishedAt logService name nextRun result status"},
		{ov, []any{"topErrors", 0}, errView},
		{body("/api/apps/afraz-prod"), nil, "app errors"},
		{svcD, nil, "checks errors series service"},
		{svcD, []any{"series", 0}, "cpuPercent memBytes restartCount time"},
		{hostD, nil, "host series topCpu topMem"},
		{hostD, []any{"series", 0}, "cpuPercent diskMaxPercent load1 memUsedPercent time"},
		{logs, nil, "events outages truncated"},
		{logs, []any{"events", 0}, event},
		{logs, []any{"outages", 0}, "from host stream to"},
		{ctxD, nil, "after before"},
		{errD, nil, "error sample"},
		{errD, []any{"error"}, errView},
	} {
		if got := keysOf(t, c.body, c.path...); got != c.want {
			t.Errorf("%v: keys %q, want %q", c.path, got, c.want)
		}
	}
}

func TestEmptyListsEncodeAsArrays(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Apps = nil })
	for path, want := range map[string]string{
		"/api/overview":         `{"apps":[],"hosts":[],"topErrors":[]}`,
		"/api/errors":           `[]`,
		"/api/logs?host=risweb": `{"events":[],"outages":[],"truncated":false}`,
	} {
		b, _ := io.ReadAll(e.get(path).Body)
		if got := strings.TrimSpace(string(b)); got != want {
			t.Errorf("%s = %s, want %s", path, got, want)
		}
	}
}

func TestConfiguredAppWithoutContainersIsDown(t *testing.T) {
	e := newEnv(t)
	e.state.Register("risweb") // never polled: no snapshot
	e.state.Set("risdb", hostSnap(container("scholaratlas-prod", "web", "running", "", "")), e.now)

	ov := decode[overviewWire](t, e.get("/api/overview"), http.StatusOK)
	var got []string
	for _, a := range ov.Apps {
		got = append(got, a.Label+":"+a.Status)
	}
	if strings.Join(got, " ") != "Afraz:down ScholarAtlas:ok" {
		t.Errorf("apps = %v, want every configured app", got)
	}
	if ov.Apps[0].Services == nil || len(ov.Apps[0].Services) != 0 {
		t.Errorf("afraz services = %#v, want []", ov.Apps[0].Services)
	}
	app := decode[struct {
		App struct{ Project, Status string }
	}](t, e.get("/api/apps/afraz-prod"), http.StatusOK)
	if app.App.Project != "afraz-prod" || app.App.Status != "down" {
		t.Errorf("app page = %+v", app)
	}
	raw, _ := io.ReadAll(e.get("/api/apps/afraz-prod").Body)
	if !strings.Contains(string(raw), `"services":[]`) {
		t.Errorf("services must encode as []: %s", raw)
	}
	if resp := e.get("/api/apps/afraz-prod/web"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("service of an empty app: status %d, want 404", resp.StatusCode)
	}
}

// lokiWindow answers like Loki: lines within [From, To], in the query's
// direction, cut at Limit.
func lokiWindow(lines []loki.Result) func(loki.LogQuery) ([]loki.Result, error) {
	return func(q loki.LogQuery) ([]loki.Result, error) {
		var out []loki.Result
		for _, l := range lines {
			if !l.Time.Before(q.From) && !l.Time.After(q.To) {
				out = append(out, l)
			}
		}
		slices.SortStableFunc(out, func(a, b loki.Result) int {
			if q.Forward {
				return a.Time.Compare(b.Time)
			}
			return b.Time.Compare(a.Time)
		})
		return out[:min(len(out), q.Limit)], nil
	}
}

func TestErrorSampleSurvivesABurst(t *testing.T) {
	e := newEnv(t)
	at := e.now.Add(-time.Minute)
	g, _, err := e.store.RecordError(context.Background(), store.Occurrence{
		Key: "fp-key", Title: "KeyError: x", Project: "afraz-prod", Service: "web",
		Host: "risweb", Container: "afraz-prod-web-1", Time: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 150 other lines in the half second before the occurrence.
	var lines []loki.Result
	for i := range 150 {
		lines = append(lines, loki.Result{Time: at.Add(-500*time.Millisecond + time.Duration(i)*time.Millisecond), Line: "noise", Fingerprint: "other"})
	}
	lines = append(lines, loki.Result{Time: at, Line: "Traceback...", Fingerprint: "fp-key"})
	e.logs.answer = lokiWindow(lines)

	det := decode[struct{ Sample *eventWire }](t, e.get("/api/errors/"+itoa(g.ID)), http.StatusOK)
	if det.Sample == nil || det.Sample.Text != "Traceback..." {
		t.Fatalf("sample = %+v, want the occurrence despite the burst", det.Sample)
	}
	for _, q := range e.logs.seen() {
		if q.From.Before(at.Add(-time.Second)) || q.To.After(at.Add(time.Second)) {
			t.Errorf("query %+v leaves the ±1s window", q)
		}
	}
}

func TestErrorSampleLooksBackward(t *testing.T) {
	e := newEnv(t)
	at := e.now.Add(-time.Minute)
	g, _, err := e.store.RecordError(context.Background(), store.Occurrence{
		Key: "fp-key", Title: "t", Project: "afraz-prod", Service: "web",
		Host: "risweb", Container: "afraz-prod-web-1", Time: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.logs.answer = lokiWindow([]loki.Result{{Time: at.Add(-300 * time.Millisecond), Line: "earlier", Fingerprint: "fp-key"}})
	det := decode[struct{ Sample *eventWire }](t, e.get("/api/errors/"+itoa(g.ID)), http.StatusOK)
	if det.Sample == nil || det.Sample.Text != "earlier" {
		t.Fatalf("sample = %+v, want the match from the second before", det.Sample)
	}
}

func healthyApps(e *env, checks ...agentapi.CheckResult) {
	e.state.Set("risweb", hostSnap(
		container("afraz-prod", "web", "running", "", "aaaaaaa"),
		container("scholaratlas-prod", "web", "running", "", "bbbbbbb"),
	), e.now)
	e.state.SetChecks("risweb", checks, e.now)
}

func decodeOverview(t *testing.T, e *env) Overview {
	t.Helper()
	var ov Overview
	if err := json.NewDecoder(e.get("/api/overview").Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	return ov
}

func TestChecksShapeAppAndHostStatus(t *testing.T) {
	e := newEnv(t)
	healthyApps(e,
		agentapi.CheckResult{ID: "afraz-http", Label: "Afraz health", Project: "afraz-prod", Service: "web", Status: agentapi.CheckOK, Summary: "HTTP 200", IntervalSec: 60},
		agentapi.CheckResult{ID: "afraz-search", Label: "Afraz search", Project: "afraz-prod", Service: "web", Status: agentapi.CheckFail, Summary: "exit 1: index empty", Detail: "boom", IntervalSec: 900},
		agentapi.CheckResult{ID: "scholaratlas-queues", Project: "scholaratlas-prod", Status: agentapi.CheckWarn, IntervalSec: 60},
		agentapi.CheckResult{ID: "deploy-runner", Label: "Deploy runner", Status: agentapi.CheckOK, IntervalSec: 60},
	)
	ov := decodeOverview(t, e)
	afraz, sa := ov.Apps[0], ov.Apps[1]
	if afraz.Status != statusDown || len(afraz.Checks) != 2 || afraz.Checks[0].ID != "afraz-http" || afraz.Checks[1].Status != statusDown {
		t.Errorf("afraz = %+v", afraz)
	}
	if sa.Status != statusWarn {
		t.Errorf("a warn check must degrade a healthy app: %+v", sa)
	}
	if len(ov.Hosts) != 1 || len(ov.Hosts[0].Checks) != 1 || ov.Hosts[0].Checks[0].ID != "deploy-runner" {
		t.Errorf("host checks = %+v", ov.Hosts)
	}
	for _, a := range ov.Apps {
		for _, c := range a.Checks {
			if c.Host != "risweb" {
				t.Errorf("check host = %q", c.Host)
			}
		}
	}
}

func TestServiceDetailListsOnlyItsChecks(t *testing.T) {
	e := newEnv(t)
	healthyApps(e,
		agentapi.CheckResult{ID: "afraz-http", Project: "afraz-prod", Service: "web", Status: agentapi.CheckOK, IntervalSec: 60},
		agentapi.CheckResult{ID: "afraz-async", Project: "afraz-prod", Service: "celery-beat", Status: agentapi.CheckOK, IntervalSec: 300},
	)
	var d ServiceDetail
	if err := json.NewDecoder(e.get("/api/apps/afraz-prod/web").Body).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if len(d.Checks) != 1 || d.Checks[0].ID != "afraz-http" {
		t.Errorf("checks = %+v", d.Checks)
	}
	var a AppDetail
	if err := json.NewDecoder(e.get("/api/apps/afraz-prod").Body).Decode(&a); err != nil {
		t.Fatal(err)
	}
	if len(a.App.Checks) != 2 {
		t.Errorf("app checks = %+v", a.App.Checks)
	}
}

func TestStaleChecksDegradeButKeepFailures(t *testing.T) {
	e := newEnv(t)
	healthyApps(e,
		agentapi.CheckResult{ID: "afraz-http", Project: "afraz-prod", Service: "web", Status: agentapi.CheckOK, IntervalSec: 60},
		agentapi.CheckResult{ID: "afraz-search", Project: "afraz-prod", Service: "web", Status: agentapi.CheckFail, IntervalSec: 60},
		agentapi.CheckResult{ID: "old-but-reported", Project: "scholaratlas-prod", Status: agentapi.CheckOK, IntervalSec: 60, AgeSec: 600},
	)
	byID := func() map[string]CheckView {
		m := map[string]CheckView{}
		for _, a := range decodeOverview(t, e).Apps {
			for _, c := range a.Checks {
				m[c.ID] = c
			}
		}
		return m
	}
	got := byID()
	if got["afraz-http"].Stale || got["afraz-http"].Status != statusOK {
		t.Errorf("fresh = %+v", got["afraz-http"])
	}
	if !got["old-but-reported"].Stale || got["old-but-reported"].Status != statusWarn {
		t.Errorf("agent-reported age 600s on a 60s check must be stale: %+v", got["old-but-reported"])
	}
	e.clock.Advance(4 * time.Minute) // past 3 intervals + grace, no new fetch
	got = byID()
	if !got["afraz-http"].Stale || got["afraz-http"].Status != statusWarn {
		t.Errorf("aged ok = %+v", got["afraz-http"])
	}
	if got["afraz-search"].Status != statusDown {
		t.Errorf("a stale failure must stay down: %+v", got["afraz-search"])
	}
}

func TestChecksOfAbsentAppStillShowAnApp(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Apps = nil })
	e.state.SetChecks("risweb", []agentapi.CheckResult{
		{ID: "x", Project: "other-prod", Status: agentapi.CheckOK, IntervalSec: 60},
	}, e.now)
	ov := decodeOverview(t, e)
	if len(ov.Apps) != 1 || ov.Apps[0].Project != "other-prod" || len(ov.Apps[0].Checks) != 1 {
		t.Errorf("apps = %+v", ov.Apps)
	}
}

func TestUnitStatus(t *testing.T) {
	cases := []struct {
		u    agentapi.Unit
		want string
	}{
		{agentapi.Unit{Name: "postgresql@16-main.service", Kind: "service", Active: "active", Result: "success"}, statusOK},
		{agentapi.Unit{Name: "postgresql@16-main.service", Kind: "service", Active: "inactive", Result: "success"}, statusDown},
		{agentapi.Unit{Name: "x.service", Kind: "service", Active: "failed"}, statusDown},
		{agentapi.Unit{Name: "x.service", Kind: "service", Active: "active", Result: "exit-code"}, statusDown},
		{agentapi.Unit{Name: "afraz-backup-full.service", Kind: "service", Active: "inactive", Result: "success"}, statusOK},
		{agentapi.Unit{Name: "afraz-backup-full.service", Kind: "service", Active: "activating", Result: "success"}, statusOK},
		{agentapi.Unit{Name: "afraz-backup-full.service", Kind: "service", Active: "inactive", Result: "exit-code"}, statusDown},
		{agentapi.Unit{Name: "x.service", Kind: "service", Active: "activating", Result: "success"}, statusWarn},
		{agentapi.Unit{Name: "afraz-backup-full.timer", Kind: "timer", Active: "active"}, statusOK},
		{agentapi.Unit{Name: "afraz-backup-full.timer", Kind: "timer", Active: "inactive"}, statusDown},
		{agentapi.Unit{Name: "x.mount", Kind: "other", Active: "active"}, statusOK},
		{agentapi.Unit{Name: "x.mount", Kind: "other", Active: "inactive"}, statusWarn},
	}
	for _, c := range cases {
		if got := unitStatus(c.u); got != c.want {
			t.Errorf("%s %s/%s: %s, want %s", c.u.Name, c.u.Active, c.u.Result, got, c.want)
		}
	}
}

func TestPostgresViewStatus(t *testing.T) {
	now := time.Now()
	base := agentapi.Postgres{Up: true, MaxConnections: 100, Connections: map[string]int{"active": 3, "idle": 7}}
	if v := postgresView(base, now, now); v.Status != statusOK || v.ConnectionsTotal != 10 || v.ConnectionsPercent != 10 {
		t.Errorf("ok = %+v", v)
	}
	down := postgresView(agentapi.Postgres{Up: false, Error: "connection refused"}, now, now)
	if down.Status != statusDown || down.Error != "connection refused" {
		t.Errorf("down = %+v", down)
	}
	busy := base
	busy.Connections = map[string]int{"active": 85}
	if v := postgresView(busy, now, now); v.Status != statusWarn || !strings.Contains(v.Warning, "85 of 100") {
		t.Errorf("busy = %+v", v)
	}
	long := base
	long.LongestXact = &agentapi.PGActivity{DurationSec: 16 * 60}
	if v := postgresView(long, now, now); v.Status != statusWarn || !strings.Contains(v.Warning, "16m") {
		t.Errorf("long xact = %+v", v)
	}
	short := base
	short.LongestXact = &agentapi.PGActivity{DurationSec: 14 * 60}
	if v := postgresView(short, now, now); v.Status != statusOK {
		t.Errorf("14 minutes is fine: %+v", v)
	}
	if v := postgresView(base, now.Add(-2*time.Minute), now); v.Status != statusWarn || !v.Stale {
		t.Errorf("stale = %+v", v)
	}
	if v := postgresView(agentapi.Postgres{Up: true}, now, now); v.Connections == nil || v.Databases == nil || v.ConnectionsPercent != 0 {
		t.Errorf("empty = %+v", v)
	}
}

func TestDatabaseEndpoint(t *testing.T) {
	e := newEnv(t)
	var r DatabaseResult
	if err := json.NewDecoder(e.get("/api/database").Body).Decode(&r); err != nil || r.Hosts == nil || len(r.Hosts) != 0 {
		t.Fatalf("empty = %+v, %v", r, err)
	}
	e.state.Set("risweb", hostSnap(), e.now) // a host without a database stays out
	e.state.Set("risdb", hostSnap(), e.now)
	next := e.now.Add(3 * time.Hour)
	e.state.SetUnits("risdb", []agentapi.Unit{
		{Name: "postgresql@16-main.service", Kind: "service", Active: "active", Result: "success"},
		{Name: "afraz-backup-full.service", Kind: "service", Active: "inactive", Result: "exit-code", ExitCode: 2, FinishedAt: e.now.Add(-time.Hour)},
		{Name: "afraz-backup-full.timer", Kind: "timer", Active: "active", NextElapse: next, Triggers: "afraz-backup-full.service"},
		{Name: "afraz-pgbackrest-verify.service", Kind: "service", Active: "inactive", Result: "success"},
	}, e.now)
	e.state.SetPostgres("risdb", agentapi.Postgres{Up: true, Version: "16.4", MaxConnections: 100}, e.now)
	e.state.SetChecks("risdb", []agentapi.CheckResult{
		{ID: "postgres", Status: agentapi.CheckOK, IntervalSec: 30},
		{ID: "backups", Status: agentapi.CheckFail, Summary: "afraz-backup-full.service failed (exit-code)", IntervalSec: 300},
		{ID: "deploy-runner", Status: agentapi.CheckOK, IntervalSec: 60},
	}, e.now)

	if err := json.NewDecoder(e.get("/api/database").Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	if len(r.Hosts) != 1 || r.Hosts[0].Host != "risdb" {
		t.Fatalf("hosts = %+v", r.Hosts)
	}
	h := r.Hosts[0]
	if h.Postgres == nil || h.Postgres.Status != statusOK || h.Postgres.Version != "16.4" {
		t.Errorf("postgres = %+v", h.Postgres)
	}
	if len(h.Backups) != 2 || h.Backups[0].Name != "afraz-backup-full.service" || h.Backups[0].Status != statusDown ||
		!h.Backups[0].NextRun.Equal(next) || h.Backups[0].ExitCode != 2 || h.Backups[0].LogService != "afraz-backup-full" {
		t.Errorf("backups = %+v", h.Backups)
	}
	if h.Backups[1].Status != statusOK || !h.Backups[1].NextRun.IsZero() {
		t.Errorf("verify = %+v", h.Backups[1])
	}
	if len(h.Checks) != 2 || h.Checks[0].ID != "postgres" || h.Checks[1].ID != "backups" || h.Checks[1].Status != statusDown {
		t.Errorf("checks = %+v", h.Checks)
	}

	// The host's unit list reaches the overview, for the Logs page.
	var ov Overview
	if err := json.NewDecoder(e.get("/api/overview").Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	var units []UnitView
	for _, hv := range ov.Hosts {
		if hv.Name == "risdb" {
			units = hv.Units
		}
	}
	if len(units) != 4 || units[3].Name != "postgresql@16-main.service" || units[3].LogService != "postgresql-16-main" {
		t.Errorf("units = %+v", units)
	}
	for _, u := range units {
		if u.Kind == "timer" && u.LogService != "" {
			t.Errorf("a timer has no logs: %+v", u)
		}
	}
}
