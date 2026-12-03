package agent

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"didban/internal/agent/actions"
	"didban/internal/agentapi"
)

type fakeHost struct{ stats agentapi.HostStats }

func (f fakeHost) Read() (agentapi.HostStats, error) { return f.stats, nil }

type fakeDocker struct {
	containers []agentapi.Container
	streams    []agentapi.Stream
	lines      []agentapi.LogLine
	logCalls   int
}

func (f *fakeDocker) Containers(context.Context) ([]agentapi.Container, error) {
	return f.containers, nil
}

func (f *fakeDocker) Streams(context.Context) ([]agentapi.Stream, error) { return f.streams, nil }

func (f *fakeDocker) Logs(_ context.Context, _ string, _ time.Time, _ bool) (<-chan agentapi.LogLine, <-chan error) {
	f.logCalls++
	out := make(chan agentapi.LogLine, len(f.lines))
	errs := make(chan error)
	for _, l := range f.lines {
		out <- l
	}
	close(out)
	close(errs)
	return out, errs
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestInfoListsCapabilities(t *testing.T) {
	rec := get(t, NewServer("web1", fakeHost{}, nil), http.MethodGet, "/v1/info")
	var info agentapi.Info
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Name != "web1" || info.Version != agentapi.Version {
		t.Fatalf("info = %+v", info)
	}
	if !reflect.DeepEqual(info.Capabilities, []string{"host"}) {
		t.Fatalf("capabilities = %v", info.Capabilities)
	}

	rec = get(t, NewServer("web1", fakeHost{}, &fakeDocker{}), http.MethodGet, "/v1/info")
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if !reflect.DeepEqual(info.Capabilities, []string{"host", "docker"}) {
		t.Fatalf("capabilities = %v", info.Capabilities)
	}
}

func TestSnapshotCombinesHostAndContainers(t *testing.T) {
	d := &fakeDocker{containers: []agentapi.Container{{ID: "abc", Name: "app"}}}
	h := NewServer("web1", fakeHost{agentapi.HostStats{NumCPU: 4}}, d)
	rec := get(t, h, http.MethodGet, "/v1/snapshot")
	var snap agentapi.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Host.NumCPU != 4 || len(snap.Containers) != 1 || snap.Containers[0].Name != "app" || snap.Time.IsZero() {
		t.Fatalf("snapshot = %+v", snap)
	}

	// Without Docker the containers list is empty, not null.
	rec = get(t, NewServer("web1", fakeHost{}, nil), http.MethodGet, "/v1/snapshot")
	if !json.Valid(rec.Body.Bytes()) || !reflect.DeepEqual(decodeMap(t, rec.Body.Bytes())["containers"], []any{}) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func decodeMap(t *testing.T, b []byte) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLogsStreamsNDJSONAndFlushes(t *testing.T) {
	d := &fakeDocker{
		streams: []agentapi.Stream{{ID: "app"}},
		lines: []agentapi.LogLine{
			{Time: time.Unix(1, 0).UTC(), Stream: "stdout", Text: "one"},
			{Time: time.Unix(2, 0).UTC(), Stream: "stderr", Text: "two"},
		},
	}
	srv := httptest.NewServer(NewServer("web1", fakeHost{}, d))
	defer srv.Close()
	q := url.Values{"stream": {"app"}, "since": {time.Unix(0, 0).UTC().Format(time.RFC3339Nano)}}
	resp, err := http.Get(srv.URL + "/v1/logs?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var got []agentapi.LogLine
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		var l agentapi.LogLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		got = append(got, l)
	}
	if len(got) != 2 || got[0].Text != "one" || got[1].Stream != "stderr" {
		t.Fatalf("lines = %+v", got)
	}
}

func TestLogsUnknownStream404(t *testing.T) {
	d := &fakeDocker{streams: []agentapi.Stream{{ID: "app"}}}
	h := NewServer("web1", fakeHost{}, d)
	since := "&since=" + url.QueryEscape(time.Now().UTC().Format(time.RFC3339Nano))
	if rec := get(t, h, http.MethodGet, "/v1/logs?stream=nope"+since); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if d.logCalls != 0 {
		t.Fatal("unknown stream reached Logs")
	}
	if rec := get(t, NewServer("web1", fakeHost{}, nil), http.MethodGet, "/v1/logs?stream=app"+since); rec.Code != http.StatusNotFound {
		t.Fatalf("docker disabled: status = %d", rec.Code)
	}
}

func TestLogsRejectsBadSince(t *testing.T) {
	d := &fakeDocker{streams: []agentapi.Stream{{ID: "app"}}}
	h := NewServer("web1", fakeHost{}, d)
	for _, target := range []string{"/v1/logs?stream=app", "/v1/logs?stream=app&since=yesterday"} {
		if rec := get(t, h, http.MethodGet, target); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d", target, rec.Code)
		}
	}
}

func TestRejectsPOST(t *testing.T) {
	h := NewServer("web1", fakeHost{}, nil)
	for _, m := range []string{http.MethodPost, http.MethodHead} {
		for _, p := range []string{"/v1/snapshot", "/v1/info", "/v1/streams", "/v1/logs"} {
			if rec := get(t, h, m, p); rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s: status = %d", m, p, rec.Code)
			}
		}
	}
}

// blockingDocker emits one line, then waits for its context to be cancelled.
type blockingDocker struct {
	fakeDocker
	cancelled chan struct{}
}

func (b *blockingDocker) Logs(ctx context.Context, _ string, _ time.Time, _ bool) (<-chan agentapi.LogLine, <-chan error) {
	out := make(chan agentapi.LogLine, 1)
	errs := make(chan error, 1)
	out <- agentapi.LogLine{Stream: "stdout", Text: "first"}
	go func() {
		<-ctx.Done()
		close(b.cancelled)
		close(out)
		close(errs)
	}()
	return out, errs
}

func TestLogsFlushesEachLineAndCancelsOnDisconnect(t *testing.T) {
	d := &blockingDocker{
		fakeDocker: fakeDocker{streams: []agentapi.Stream{{ID: "app"}}},
		cancelled:  make(chan struct{}),
	}
	srv := httptest.NewServer(NewServer("web1", fakeHost{}, d))
	defer srv.Close()
	q := url.Values{"stream": {"app"}, "since": {time.Unix(0, 0).UTC().Format(time.RFC3339Nano)}}
	resp, err := http.Get(srv.URL + "/v1/logs?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	// The stream never ends, so the first line only arrives if it was flushed.
	first := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(resp.Body).ReadString('\n')
		first <- line
	}()
	select {
	case line := <-first:
		var l agentapi.LogLine
		if err := json.Unmarshal([]byte(line), &l); err != nil || l.Text != "first" {
			t.Fatalf("line %q: %v", line, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first line was not flushed")
	}
	resp.Body.Close()
	select {
	case <-d.cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("Logs context was not cancelled after the client left")
	}
}

func sockPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dbn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "a.sock")
}

func TestListenReplacesStaleSocket(t *testing.T) {
	p := sockPath(t)
	stale, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the socket file on disk after the listener is gone.
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()
	if _, err := os.Lstat(p); err != nil {
		t.Skip("socket file not left behind on this platform")
	}
	ln, err := listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if runtime.GOOS == "linux" {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o660 {
			t.Fatalf("mode = %v", fi.Mode().Perm())
		}
	}
}

func TestListenRefusesRegularFile(t *testing.T) {
	p := sockPath(t)
	if err := os.WriteFile(p, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ln, err := listen("unix", p); err == nil {
		ln.Close()
		t.Fatal("expected an error")
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "keep" {
		t.Fatalf("file was touched: %q %v", b, err)
	}
}

func TestListenRefusesLiveSocket(t *testing.T) {
	p := sockPath(t)
	live, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if ln, err := listen("unix", p); err == nil {
		ln.Close()
		t.Fatal("expected an error")
	}
	c, err := net.Dial("unix", p)
	if err != nil {
		t.Fatalf("live socket was disturbed: %v", err)
	}
	c.Close()
}

// A line at the agent's cap, made only of characters JSON escapes, must still
// fit the hub client's NDJSON line limit: '<' becomes the 6-byte \u003c and
// '"' becomes \", so this is the worst case after the envelope is added.
func TestMaxSizeEscapedLineCrossesTransport(t *testing.T) {
	text := strings.Repeat(`<<<"`, agentapi.MaxLineText/4)
	at := time.Date(2026, 11, 27, 9, 0, 0, 123456789, time.UTC)
	d := &fakeDocker{
		streams: []agentapi.Stream{{ID: "app"}},
		lines: []agentapi.LogLine{
			{Time: at, Stream: "stderr", Text: text},
			{Time: at.Add(time.Second), Stream: "stdout", Text: "after"},
		},
	}
	srv := httptest.NewTLSServer(NewServer("web1", fakeHost{}, d))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c, err := agentapi.NewClient("tcp:"+srv.Listener.Addr().String(), &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.FollowLogs(t.Context(), "app", time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	l, err := r.Next()
	if err != nil {
		t.Fatalf("max-size line: %v", err)
	}
	if l.Text != text || !l.Time.Equal(at) || l.Stream != "stderr" {
		t.Fatalf("decoded line differs: %d bytes, time %v, stream %q", len(l.Text), l.Time, l.Stream)
	}
	if l, err := r.Next(); err != nil || l.Text != "after" {
		t.Fatalf("next line = %q, %v", l.Text, err)
	}
}

type fakeChecks struct{ res []agentapi.CheckResult }

func (f fakeChecks) Results() []agentapi.CheckResult { return f.res }

func TestChecksEndpoint(t *testing.T) {
	rec := get(t, NewServer("web1", fakeHost{}, nil), http.MethodGet, "/v1/checks")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("no source: %d %q", rec.Code, rec.Body.String())
	}
	info := get(t, NewServer("web1", fakeHost{}, nil), http.MethodGet, "/v1/info")
	if strings.Contains(info.Body.String(), "checks") {
		t.Errorf("checks advertised without a source: %s", info.Body.String())
	}

	src := fakeChecks{res: []agentapi.CheckResult{{ID: "afraz-http", Status: agentapi.CheckOK, Metrics: map[string]float64{"cert_days": 40}}}}
	h := NewServer("web1", fakeHost{}, nil, src)
	rec = get(t, h, http.MethodGet, "/v1/checks")
	var got []agentapi.CheckResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 1 || got[0].Metrics["cert_days"] != 40 {
		t.Errorf("checks = %v, %v", got, err)
	}
	if info := get(t, h, http.MethodGet, "/v1/info"); !strings.Contains(info.Body.String(), `"checks"`) {
		t.Errorf("info = %s", info.Body.String())
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if rec := get(t, h, m, "/v1/checks"); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /v1/checks = %d", m, rec.Code)
		}
	}
}

type fakeUnits struct {
	us  []agentapi.Unit
	err error
}

func (f fakeUnits) Units(context.Context) ([]agentapi.Unit, error) { return f.us, f.err }

func TestUnitsEndpoint(t *testing.T) {
	h := NewServerWith(Options{Name: "db1", Host: fakeHost{}})
	rec := get(t, h, http.MethodGet, "/v1/units")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("no source: %d %q", rec.Code, rec.Body.String())
	}
	if info := get(t, h, http.MethodGet, "/v1/info"); strings.Contains(info.Body.String(), "units") {
		t.Errorf("units advertised without a source: %s", info.Body.String())
	}

	h = NewServerWith(Options{Name: "db1", Host: fakeHost{}, Units: fakeUnits{us: []agentapi.Unit{{Name: "postgresql@16-main.service", Active: "active"}}}})
	var got []agentapi.Unit
	if err := json.Unmarshal(get(t, h, http.MethodGet, "/v1/units").Body.Bytes(), &got); err != nil || len(got) != 1 || got[0].Active != "active" {
		t.Errorf("units = %v, %v", got, err)
	}
	if info := get(t, h, http.MethodGet, "/v1/info"); !strings.Contains(info.Body.String(), `"units"`) {
		t.Errorf("info = %s", info.Body.String())
	}
	if rec := get(t, h, http.MethodPost, "/v1/units"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d", rec.Code)
	}

	h = NewServerWith(Options{Name: "db1", Host: fakeHost{}, Units: fakeUnits{err: errors.New("secret bus path")}})
	rec = get(t, h, http.MethodGet, "/v1/units")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("error = %d %q", rec.Code, rec.Body.String())
	}
}

type fakePG struct {
	p  agentapi.Postgres
	ok bool
}

func (f fakePG) Postgres() (agentapi.Postgres, bool) { return f.p, f.ok }

func TestPostgresEndpoint(t *testing.T) {
	h := NewServerWith(Options{Name: "db1", Host: fakeHost{}})
	if rec := get(t, h, http.MethodGet, "/v1/postgres"); rec.Code != http.StatusNotFound {
		t.Errorf("not configured = %d", rec.Code)
	}
	if info := get(t, h, http.MethodGet, "/v1/info"); strings.Contains(info.Body.String(), "postgres") {
		t.Errorf("postgres advertised: %s", info.Body.String())
	}

	h = NewServerWith(Options{Name: "db1", Host: fakeHost{}, Postgres: fakePG{}})
	if rec := get(t, h, http.MethodGet, "/v1/postgres"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("before the first collection = %d", rec.Code)
	}

	h = NewServerWith(Options{Name: "db1", Host: fakeHost{}, Postgres: fakePG{ok: true, p: agentapi.Postgres{Up: true, Version: "16.4", MaxConnections: 100}}})
	var got agentapi.Postgres
	if err := json.Unmarshal(get(t, h, http.MethodGet, "/v1/postgres").Body.Bytes(), &got); err != nil || !got.Up || got.MaxConnections != 100 {
		t.Errorf("postgres = %+v, %v", got, err)
	}
	if info := get(t, h, http.MethodGet, "/v1/info"); !strings.Contains(info.Body.String(), `"postgres"`) {
		t.Errorf("info = %s", info.Body.String())
	}
	if rec := get(t, h, http.MethodPut, "/v1/postgres"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT = %d", rec.Code)
	}
}

type fakeJournal struct {
	streams []agentapi.Stream
	lines   []agentapi.LogLine
	asked   []string
}

func (f *fakeJournal) Streams(context.Context) ([]agentapi.Stream, error) { return f.streams, nil }

func (f *fakeJournal) Logs(_ context.Context, id string, _ time.Time, _ bool) (<-chan agentapi.LogLine, <-chan error) {
	f.asked = append(f.asked, id)
	out := make(chan agentapi.LogLine, len(f.lines))
	errs := make(chan error)
	for _, l := range f.lines {
		out <- l
	}
	close(out)
	close(errs)
	return out, errs
}

func TestJournalStreamsMergeWithDocker(t *testing.T) {
	d := &fakeDocker{streams: []agentapi.Stream{{ID: "web", Running: true}}, lines: []agentapi.LogLine{{Text: "docker line"}}}
	j := &fakeJournal{
		streams: []agentapi.Stream{{ID: "unit:pg.service", Running: true, Source: "journald", Unit: "pg.service"}},
		lines:   []agentapi.LogLine{{Text: "journal line", Level: "error"}},
	}
	h := NewServerWith(Options{Name: "x", Host: fakeHost{}, Docker: d, Journal: j})

	var streams []agentapi.Stream
	if err := json.Unmarshal(get(t, h, http.MethodGet, "/v1/streams").Body.Bytes(), &streams); err != nil {
		t.Fatal(err)
	}
	if len(streams) != 2 || streams[0].ID != "web" || streams[0].Source != "docker" || streams[1].Source != "journald" {
		t.Errorf("streams = %+v", streams)
	}
	if info := get(t, h, http.MethodGet, "/v1/info"); !strings.Contains(info.Body.String(), `"journal"`) {
		t.Errorf("info = %s", info.Body.String())
	}

	since := "&since=2026-01-01T00:00:00Z"
	rec := get(t, h, http.MethodGet, "/v1/logs?stream=unit:pg.service"+since)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "journal line") || !strings.Contains(rec.Body.String(), `"level":"error"`) {
		t.Errorf("journal logs = %d %q", rec.Code, rec.Body.String())
	}
	if len(j.asked) != 1 || j.asked[0] != "unit:pg.service" || d.logCalls != 0 {
		t.Errorf("routing: journal %v, docker calls %d", j.asked, d.logCalls)
	}
	rec = get(t, h, http.MethodGet, "/v1/logs?stream=web"+since)
	if !strings.Contains(rec.Body.String(), "docker line") || d.logCalls != 1 || len(j.asked) != 1 {
		t.Errorf("docker logs = %q (docker calls %d, journal %v)", rec.Body.String(), d.logCalls, j.asked)
	}
}

func TestJournalNeverRunsForUnlistedUnits(t *testing.T) {
	j := &fakeJournal{streams: []agentapi.Stream{{ID: "unit:pg.service", Running: true}}}
	h := NewServerWith(Options{Name: "x", Host: fakeHost{}, Journal: j})
	since := "&since=2026-01-01T00:00:00Z"
	for _, id := range []string{"unit:other.service", "unit:--help", "unit:", "web"} {
		if rec := get(t, h, http.MethodGet, "/v1/logs?stream="+id+since); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d", id, rec.Code)
		}
	}
	if len(j.asked) != 0 {
		t.Errorf("journal was asked for %v", j.asked)
	}
	// Without a journal source a journald ID is just unknown.
	h = NewServerWith(Options{Name: "x", Host: fakeHost{}, Docker: &fakeDocker{}})
	if rec := get(t, h, http.MethodGet, "/v1/logs?stream=unit:pg.service"+since); rec.Code != http.StatusNotFound {
		t.Errorf("no journal = %d", rec.Code)
	}
}

type fakeActions struct {
	list  []agentapi.Action
	runs  map[string]agentapi.ActionRun
	err   error
	asked []string
}

func (f *fakeActions) List() []agentapi.Action { return f.list }

func (f *fakeActions) Start(id string) (agentapi.ActionRun, error) {
	f.asked = append(f.asked, id)
	if f.err != nil {
		return agentapi.ActionRun{}, f.err
	}
	return agentapi.ActionRun{Run: "r1", Action: id, State: agentapi.RunRunning}, nil
}

func (f *fakeActions) Get(run string) (agentapi.ActionRun, error) {
	if r, ok := f.runs[run]; ok {
		return r, nil
	}
	return agentapi.ActionRun{}, actions.ErrNoRun
}

func TestActionsRoutesExistOnlyWhenEnabled(t *testing.T) {
	h := NewServerWith(Options{Name: "web1", Host: fakeHost{}})
	for _, tc := range [][2]string{{http.MethodGet, "/v1/actions"}, {http.MethodPost, "/v1/actions/run/restart-web"}, {http.MethodGet, "/v1/actions/runs/r1"}} {
		if rec := get(t, h, tc[0], tc[1]); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s without actions: %d", tc[0], tc[1], rec.Code)
		}
	}
	if rec := get(t, h, http.MethodPost, "/v1/actions/run/restart-web"); rec.Code == http.StatusAccepted {
		t.Error("an agent without actions started something")
	}
	if info := get(t, h, http.MethodGet, "/v1/info"); strings.Contains(info.Body.String(), "actions") {
		t.Errorf("actions advertised: %s", info.Body.String())
	}
}

func TestActionsStartListAndFollow(t *testing.T) {
	fa := &fakeActions{
		list: []agentapi.Action{{ID: "restart-web", Label: "Restart web", Project: "p", Service: "web", Kind: agentapi.ActionRestart, Confirm: "Restart p/web."}},
		runs: map[string]agentapi.ActionRun{"r1": {Run: "r1", Action: "restart-web", State: agentapi.RunOK, Output: "done"}},
	}
	h := NewServerWith(Options{Name: "web1", Host: fakeHost{}, Actions: fa})
	if info := get(t, h, http.MethodGet, "/v1/info"); !strings.Contains(info.Body.String(), `"actions"`) {
		t.Errorf("info = %s", info.Body.String())
	}
	var list []agentapi.Action
	if err := json.Unmarshal(get(t, h, http.MethodGet, "/v1/actions").Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ID != "restart-web" {
		t.Errorf("list = %v, %v", list, err)
	}
	rec := get(t, h, http.MethodPost, "/v1/actions/run/restart-web")
	var run agentapi.ActionRun
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &run) != nil || run.Run != "r1" || len(fa.asked) != 1 || fa.asked[0] != "restart-web" {
		t.Errorf("start = %d %s (asked %v)", rec.Code, rec.Body.String(), fa.asked)
	}
	rec = get(t, h, http.MethodGet, "/v1/actions/runs/r1")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"output":"done"`) {
		t.Errorf("run = %d %s", rec.Code, rec.Body.String())
	}
	if rec := get(t, h, http.MethodGet, "/v1/actions/runs/zz"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown run = %d", rec.Code)
	}
}

func TestActionsOnlyPOSTStartsAndErrorsMapToStatuses(t *testing.T) {
	fa := &fakeActions{}
	h := NewServerWith(Options{Name: "web1", Host: fakeHost{}, Actions: fa})
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
		if rec := get(t, h, m, "/v1/actions/run/restart-web"); rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Errorf("%s start = %d", m, rec.Code)
		}
	}
	if len(fa.asked) != 0 {
		t.Fatalf("started by a non-POST: %v", fa.asked)
	}
	for err, want := range map[error]int{actions.ErrUnknown: http.StatusNotFound, actions.ErrBusy: http.StatusConflict, errors.New("secret detail"): http.StatusInternalServerError} {
		fa.err = err
		rec := get(t, h, http.MethodPost, "/v1/actions/run/x")
		if rec.Code != want || strings.Contains(rec.Body.String(), "secret detail") {
			t.Errorf("%v -> %d %q", err, rec.Code, rec.Body.String())
		}
	}
	// Only GET list/run and the one POST route exist: nothing else takes POST.
	for _, p := range []string{"/v1/actions", "/v1/actions/runs/r1", "/v1/snapshot", "/v1/checks"} {
		if rec := get(t, h, http.MethodPost, p); rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d", p, rec.Code)
		}
	}
}
