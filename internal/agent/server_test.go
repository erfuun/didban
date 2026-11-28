package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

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
	for _, p := range []string{"/v1/snapshot", "/v1/info", "/v1/streams", "/v1/logs"} {
		if rec := get(t, h, http.MethodPost, p); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s: status = %d", p, rec.Code)
		}
	}
}
