package checks

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/config"
)

func TestRunnerStoresResultsInDefinitionOrderAndCapsText(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	long := strings.Repeat("é", 400)
	cs := []Check{
		{ID: "b", Label: "B", Interval: time.Minute, Run: func(context.Context) Outcome {
			return Outcome{Status: agentapi.CheckOK, Summary: "two\nlines  here", Detail: strings.Repeat("x", agentapi.MaxCheckDetail+50)}
		}},
		{ID: "a", Label: "A", Project: "p", Service: "s", Interval: 5 * time.Minute, Run: func(context.Context) Outcome {
			return Outcome{Status: agentapi.CheckWarn, Summary: long}
		}},
	}
	r := NewRunner(cs, func() time.Time { return now })
	if len(r.Results()) != 0 {
		t.Fatal("results before any run")
	}
	r.RunOnce(context.Background(), cs[1])
	r.RunOnce(context.Background(), cs[0])
	got := r.Results()
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" {
		t.Fatalf("results = %+v", got)
	}
	if got[0].Summary != "two lines here" || len(got[0].Detail) != agentapi.MaxCheckDetail {
		t.Errorf("summary %q, detail len %d", got[0].Summary, len(got[0].Detail))
	}
	if len(got[1].Summary) > maxSummary || !strings.HasPrefix(got[1].Summary, "é") {
		t.Errorf("summary len %d", len(got[1].Summary))
	}
	if got[1].IntervalSec != 300 || got[1].Project != "p" || got[1].Service != "s" || !got[1].At.Equal(now) {
		t.Errorf("result = %+v", got[1])
	}
	if got[0].Metrics == nil {
		t.Error("Metrics must encode as {}")
	}
}

func TestRunnerSurvivesPanicsAndBadStatus(t *testing.T) {
	r := NewRunner(nil, nil)
	r.RunOnce(context.Background(), Check{ID: "p", Run: func(context.Context) Outcome { panic("boom") }})
	r.RunOnce(context.Background(), Check{ID: "q", Run: func(context.Context) Outcome { return Outcome{Status: "great"} }})
	r.checks = []Check{{ID: "p"}, {ID: "q"}}
	for _, res := range r.Results() {
		if res.Status != agentapi.CheckFail {
			t.Errorf("%s status = %q", res.ID, res.Status)
		}
	}
}

func TestRunnerAppliesTimeoutAndNeverOverlaps(t *testing.T) {
	var running, maxRunning, runs atomic.Int32
	c := Check{ID: "slow", Interval: 5 * time.Millisecond, Timeout: 20 * time.Millisecond,
		Run: func(ctx context.Context) Outcome {
			n := running.Add(1)
			defer running.Add(-1)
			if n > maxRunning.Load() {
				maxRunning.Store(n)
			}
			runs.Add(1)
			<-ctx.Done() // only the timeout ends it
			return Outcome{Status: agentapi.CheckFail, Summary: "timed out"}
		}}
	r := NewRunner([]Check{c}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	r.Run(ctx)
	if maxRunning.Load() != 1 {
		t.Errorf("overlapping runs: %d", maxRunning.Load())
	}
	if runs.Load() < 2 {
		t.Errorf("runs = %d", runs.Load())
	}
}

func TestHTTPProbeStatuses(t *testing.T) {
	code := http.StatusOK
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" {
			t.Errorf("Host = %q, want the URL host", r.Host)
		}
		w.WriteHeader(code)
	}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	// The test certificate is issued for example.com; trust it by name.
	p := HTTPProbe{
		URL:      "https://example.com/health/",
		DialAddr: srv.Listener.Addr().String(),
		TLS:      &tls.Config{RootCAs: pool},
	}
	out := p.Check(context.Background())
	if out.Status != agentapi.CheckOK || out.Metrics["cert_days"] <= 0 {
		t.Fatalf("ok case = %+v", out)
	}
	code = http.StatusInternalServerError
	if out := p.Check(context.Background()); out.Status != agentapi.CheckFail || !strings.Contains(out.Summary, "500") {
		t.Errorf("500 case = %+v", out)
	}
	code = http.StatusFound
	if out := p.Check(context.Background()); out.Status != agentapi.CheckFail {
		t.Errorf("redirect must fail, got %+v", out)
	}
}

func TestHTTPProbeCertExpiry(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	notAfter := srv.Certificate().NotAfter
	for _, c := range []struct {
		daysLeft int
		want     string
	}{{60, agentapi.CheckOK}, {10, agentapi.CheckWarn}, {2, agentapi.CheckFail}} {
		p := HTTPProbe{
			URL: "https://example.com/", DialAddr: srv.Listener.Addr().String(),
			TLS: &tls.Config{RootCAs: pool},
			Now: func() time.Time { return notAfter.Add(-time.Duration(c.daysLeft)*24*time.Hour - time.Hour) },
		}
		out := p.Check(context.Background())
		if out.Status != c.want {
			t.Errorf("%d days left: status %q, want %q (%s)", c.daysLeft, out.Status, c.want, out.Summary)
		}
	}
}

func TestHTTPProbeUntrustedCertificateFails(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	p := HTTPProbe{URL: "https://example.com/", DialAddr: srv.Listener.Addr().String()} // system CAs only
	if out := p.Check(context.Background()); out.Status != agentapi.CheckFail {
		t.Fatalf("out = %+v", out)
	}
}

func TestHTTPProbePlainAndUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	out := HTTPProbe{URL: srv.URL}.Check(context.Background())
	if out.Status != agentapi.CheckOK {
		t.Errorf("plain ok = %+v", out)
	}
	if _, has := out.Metrics["cert_days"]; has {
		t.Error("plain HTTP has no certificate")
	}
	srv.Close()
	if out := (HTTPProbe{URL: srv.URL}).Check(context.Background()); out.Status != agentapi.CheckFail {
		t.Errorf("closed = %+v", out)
	}
}

func rabbitServer(t *testing.T, body string, status int) (RabbitProbe, *string) {
	t.Helper()
	var gotUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, pw, _ := r.BasicAuth()
		gotUser = u + ":" + pw
		if r.URL.Path != "/api/queues" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	pf := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pf, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return RabbitProbe{URL: srv.URL + "/", User: "monitoring", PasswordFile: pf}, &gotUser
}

func TestRabbitProbeJudgesQueues(t *testing.T) {
	cases := []struct {
		name, body, want, in string
	}{
		{"healthy", `[{"name":"celery","messages":3,"consumers":2}]`, agentapi.CheckOK, "1 queues, 3 messages"},
		{"deep", `[{"name":"celery","messages":2000,"consumers":2}]`, agentapi.CheckWarn, "2000 waiting"},
		{"very deep", `[{"name":"celery","messages":20000,"consumers":2}]`, agentapi.CheckFail, "20000 waiting"},
		{"idle no consumers", `[{"name":"x","messages":0,"consumers":0}]`, agentapi.CheckWarn, "no consumers"},
		{"stuck", `[{"name":"x","messages":5,"consumers":0}]`, agentapi.CheckFail, "no consumers"},
		{"transient queues ignored", `[{"name":"celery","messages":0,"consumers":1},{"name":"celery@w1.celery.pidbox","messages":0,"consumers":0},{"name":"celeryev.abc","messages":0,"consumers":0}]`, agentapi.CheckOK, "1 queues"},
		{"none", `[]`, agentapi.CheckWarn, "no queues"},
	}
	for _, c := range cases {
		p, user := rabbitServer(t, c.body, 200)
		out := p.Check(context.Background())
		if out.Status != c.want || !strings.Contains(out.Summary, c.in) {
			t.Errorf("%s: %+v", c.name, out)
		}
		if *user != "monitoring:s3cret" {
			t.Errorf("%s: credentials %q", c.name, *user)
		}
	}
}

func TestRabbitProbeErrorsNeverLeakPassword(t *testing.T) {
	p, _ := rabbitServer(t, `{"error":"s3cret"}`, 401)
	out := p.Check(context.Background())
	if out.Status != agentapi.CheckFail || strings.Contains(out.Summary+out.Detail, "s3cret") {
		t.Errorf("401 = %+v", out)
	}
	p, _ = rabbitServer(t, `not json`, 200)
	if out := p.Check(context.Background()); out.Status != agentapi.CheckFail {
		t.Errorf("bad json = %+v", out)
	}
	p.PasswordFile = filepath.Join(t.TempDir(), "missing")
	if out := p.Check(context.Background()); out.Status != agentapi.CheckFail || strings.Contains(out.Summary, "missing") {
		t.Errorf("missing file = %+v", out)
	}
}

type fakeUnits struct {
	units []Unit
	err   error
}

func (f fakeUnits) ListUnits(context.Context, string) ([]Unit, error) { return f.units, f.err }

func TestRunnerUnits(t *testing.T) {
	run := func(f fakeUnits) Outcome { return RunnerUnits(f, RunnerUnitsPattern)(context.Background()) }
	if o := run(fakeUnits{units: []Unit{{"actions.runner.a.service", "active", "running"}}}); o.Status != agentapi.CheckOK {
		t.Errorf("active = %+v", o)
	}
	o := run(fakeUnits{units: []Unit{
		{"actions.runner.b.service", "failed", "failed"}, {"actions.runner.a.service", "active", "running"}}})
	if o.Status != agentapi.CheckFail || !strings.Contains(o.Summary, "actions.runner.b.service is failed") || o.Metrics["inactive"] != 1 {
		t.Errorf("failed = %+v", o)
	}
	if o := run(fakeUnits{}); o.Status != agentapi.CheckWarn {
		t.Errorf("none = %+v", o)
	}
	if o := run(fakeUnits{err: errors.New("no bus")}); o.Status != agentapi.CheckFail {
		t.Errorf("err = %+v", o)
	}
}

type fakeExec struct {
	code    int
	out     string
	err     error
	project string
	service string
	argv    []string
	max     int
}

func (f *fakeExec) Run(_ context.Context, project, service string, argv []string, max int) (int, string, error) {
	f.project, f.service, f.argv, f.max = project, service, argv, max
	return f.code, f.out, f.err
}

func TestExecCheck(t *testing.T) {
	f := &fakeExec{out: "starting\nAll workers answered\n"}
	o := ExecCheck(f, "p", "s", []string{"a", "b"})(context.Background())
	if o.Status != agentapi.CheckOK || o.Summary != "All workers answered" || f.project != "p" || f.service != "s" || len(f.argv) != 2 || f.max != agentapi.MaxCheckDetail {
		t.Errorf("ok = %+v, exec = %+v", o, f)
	}
	f.code, f.out = 2, "boom\nno workers"
	if o := ExecCheck(f, "p", "s", nil)(context.Background()); o.Status != agentapi.CheckFail || o.Summary != "exit 2: no workers" {
		t.Errorf("exit 2 = %+v", o)
	}
	f.err = errors.New("no running container for p/s")
	if o := ExecCheck(f, "p", "s", nil)(context.Background()); o.Status != agentapi.CheckFail || !strings.Contains(o.Summary, "no running container") {
		t.Errorf("err = %+v", o)
	}
	f.err, f.code, f.out = nil, 0, ""
	if o := ExecCheck(f, "p", "s", nil)(context.Background()); o.Status != agentapi.CheckOK || o.Summary != "exit 0" {
		t.Errorf("silent = %+v", o)
	}
}

func TestCatalogGatesEveryCapability(t *testing.T) {
	ids := func(cfg config.Checks, d Deps) []string {
		t.Helper()
		cs, err := Catalog(cfg, d)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	if got := ids(config.Checks{}, Deps{}); len(got) != 0 {
		t.Errorf("all off = %v", got)
	}
	httpCfg := []config.HTTPCheck{
		{ID: "app-http", Label: "App health", Project: "myapp", Service: "web", URL: "https://app.example.com/health/", DialAddr: "127.0.0.1:443"},
		{ID: "api-http", Label: "API health", Project: "myapi", Service: "web", URL: "http://127.0.0.1:8001/health/"},
	}
	if got := ids(config.Checks{HTTP: httpCfg}, Deps{}); strings.Join(got, ",") != "app-http,api-http" {
		t.Errorf("http = %v", got)
	}
	if got := ids(config.Checks{Systemd: true}, Deps{Units: fakeUnits{}}); strings.Join(got, ",") != "deploy-runner" {
		t.Errorf("systemd = %v", got)
	}
	rmq := &config.RabbitMQ{URL: "http://127.0.0.1:15672", User: "m", PasswordFile: "/x"}
	if got := ids(config.Checks{RabbitMQ: rmq}, Deps{}); strings.Join(got, ",") != "rabbitmq-queues" {
		t.Errorf("rabbitmq = %v", got)
	}
	execCfg := []config.ExecCheck{
		{ID: "app-async", Label: "App async", Project: "myapp", Service: "celery-beat", Argv: []string{"python", "manage.py", "async_status"}},
		{ID: "app-search", Label: "App search", Project: "myapp", Service: "web", Argv: []string{"python", "manage.py", "search_status"}},
	}
	if got := ids(config.Checks{Exec: execCfg}, Deps{Exec: &fakeExec{}}); strings.Join(got, ",") != "app-async,app-search" {
		t.Errorf("exec = %v", got)
	}
	if _, err := Catalog(config.Checks{Exec: execCfg}, Deps{}); err == nil {
		t.Error("exec without an executor must fail")
	}
	if _, err := Catalog(config.Checks{Systemd: true}, Deps{}); err == nil {
		t.Error("systemd without a source must fail")
	}
}

func TestCatalogExecRunsConfiguredArgv(t *testing.T) {
	f := &fakeExec{}
	execCfg := []config.ExecCheck{
		{ID: "app-async", Label: "App async", Project: "myapp", Service: "celery-beat", Argv: []string{"python", "manage.py", "async_status", "--check"}},
		{ID: "app-search", Label: "App search", Project: "myapp", Service: "web", Argv: []string{"python", "manage.py", "search_status"}},
	}
	cs, _ := Catalog(config.Checks{Exec: execCfg}, Deps{Exec: f})
	want := map[string]string{
		"app-async":  "myapp/celery-beat: python manage.py async_status --check",
		"app-search": "myapp/web: python manage.py search_status",
	}
	for _, c := range cs {
		c.Run(context.Background())
		got := f.project + "/" + f.service + ": " + strings.Join(f.argv, " ")
		if got != want[c.ID] {
			t.Errorf("%s runs %q, want %q", c.ID, got, want[c.ID])
		}
	}
}
