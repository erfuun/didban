package loki

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	t0 = time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	t1 = t0.Add(time.Hour)
)

func baseQuery() LogQuery {
	return LogQuery{Host: "risweb", From: t0, To: t1}
}

func TestBuildLogQL(t *testing.T) {
	q := baseQuery()
	q.Project = "afraz-prod"
	q.Services = []string{"web", "celery-worker"}
	q.Levels = []string{"critical", "error", "error"}
	q.Text = "org_unit"
	got, err := BuildLogQL(q)
	if err != nil {
		t.Fatal(err)
	}
	want := `{host="risweb",project="afraz-prod",service=~"web|celery-worker"} | level=~"error|critical" |= "org_unit"`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	q = baseQuery()
	q.Container = "afraz-web-1"
	q.Regex = true
	q.Text = `err(or)?`
	got, err = BuildLogQL(q)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{host="risweb",container="afraz-web-1"} |~ "err(or)?"`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestBuildLogQLEscapesText(t *testing.T) {
	q := baseQuery()
	q.Text = `a"b\c`
	got, err := BuildLogQL(q)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{host="risweb"} |= "a\"b\\c"`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}

	q.Text = "line1\nline2\t\x01"
	got, err = BuildLogQL(q)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{host="risweb"} |= "line1\nline2\t\x01"`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestBuildLogQLServiceRegexIsDoubleEscaped(t *testing.T) {
	q := baseQuery()
	q.Services = []string{"web.v2", "api"}
	got, err := BuildLogQL(q)
	if err != nil {
		t.Fatal(err)
	}
	// QuoteMeta gives web\.v2; the LogQL string layer then needs \\.
	if want := `{host="risweb",service=~"web\\.v2|api"}`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestBuildLogQLRejects(t *testing.T) {
	cases := map[string]func(*LogQuery){
		"empty host":        func(q *LogQuery) { q.Host = "" },
		"project spaces":    func(q *LogQuery) { q.Project = "Afraz Prod" },
		"container quote":   func(q *LogQuery) { q.Container = `a"b` },
		"service injection": func(q *LogQuery) { q.Services = []string{`web"} or {a=~".*`} },
		"range 8 days":      func(q *LogQuery) { q.To = q.From.Add(8 * 24 * time.Hour) },
		"range zero":        func(q *LogQuery) { q.To = q.From },
		"range negative":    func(q *LogQuery) { q.To = q.From.Add(-time.Hour) },
		"from zero":         func(q *LogQuery) { q.From = time.Time{} },
		"to zero":           func(q *LogQuery) { q.To = time.Time{} },
		"limit 6000":        func(q *LogQuery) { q.Limit = 6000 },
		"limit negative":    func(q *LogQuery) { q.Limit = -1 },
		"text 201 chars":    func(q *LogQuery) { q.Text = strings.Repeat("a", 201) },
		"text NUL":          func(q *LogQuery) { q.Text = "a\x00b" },
		"bad regex":         func(q *LogQuery) { q.Regex = true; q.Text = "(" },
		"level unknown":     func(q *LogQuery) { q.Levels = []string{"unknown"} },
		"level bogus":       func(q *LogQuery) { q.Levels = []string{`error"|x`} },
		"too many services": func(q *LogQuery) {
			for i := 0; i < 51; i++ {
				q.Services = append(q.Services, "svc"+strconv.Itoa(i))
			}
		},
		"level uppercase": func(q *LogQuery) { q.Levels = []string{"ERROR"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			q := baseQuery()
			mutate(&q)
			if _, err := BuildLogQL(q); !errors.Is(err, ErrInvalidQuery) {
				t.Fatalf("err = %v, want ErrInvalidQuery", err)
			}
		})
	}
}

func TestBuildLogQLTextLimitCountsRunes(t *testing.T) {
	q := baseQuery()
	q.Text = strings.Repeat("é", 200) // 400 bytes, 200 runes
	if _, err := BuildLogQL(q); err != nil {
		t.Fatalf("200 runes rejected: %v", err)
	}
	q.Limit = 5000
	if _, err := BuildLogQL(q); err != nil {
		t.Fatalf("limit 5000 rejected: %v", err)
	}
}

// pushServer records every push body and answers with the next status.
type pushServer struct {
	*httptest.Server
	mu       sync.Mutex
	statuses []int // consumed in order; the last one repeats
	bodies   chan map[string]any
	calls    int
}

func newPushServer(t *testing.T, statuses ...int) *pushServer {
	t.Helper()
	ps := &pushServer{statuses: statuses, bodies: make(chan map[string]any, 32)}
	ps.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/loki/api/v1/push" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		ps.mu.Lock()
		st := ps.statuses[min(ps.calls, len(ps.statuses)-1)]
		ps.calls++
		ps.mu.Unlock()
		ps.bodies <- body
		w.WriteHeader(st)
	}))
	t.Cleanup(ps.Close)
	return ps
}

func (ps *pushServer) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case b := <-ps.bodies:
		return b
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a push")
		return nil
	}
}

func fastPusher(url string, max int) *Pusher {
	p := NewPusher(url, nil, max, 1<<30)
	p.Log = slog.New(slog.DiscardHandler)
	p.flushEvery = time.Millisecond
	p.backoffMin = time.Millisecond
	p.backoffMax = 4 * time.Millisecond
	p.finalTimeout = time.Second
	return p
}

func startRun(p *Pusher) (cancel func(), done <-chan struct{}) {
	ctx, c := context.WithCancel(context.Background())
	d := make(chan struct{})
	go func() { p.Run(ctx); close(d) }()
	return c, d
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before deadline")
		}
		time.Sleep(time.Millisecond)
	}
}

func (p *Pusher) buffered() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.buf) + len(p.pending)
}

func lineCount(body map[string]any) int {
	n := 0
	for _, s := range body["streams"].([]any) {
		n += len(s.(map[string]any)["values"].([]any))
	}
	return n
}

func TestPusherGroupsStreamsAndSendsMeta(t *testing.T) {
	ps := newPushServer(t, 204)
	p := fastPusher(ps.URL, 100)
	a := Labels{Host: "risweb", Project: "afraz-prod", Service: "web", Container: "web-1", Source: "docker"}
	b := Labels{Host: "risweb", Project: "afraz-prod", Service: "worker", Container: "worker-1", Source: "docker"}
	// Added out of time order on purpose.
	p.Add(Entry{Labels: a, Time: t0.Add(2 * time.Second), Line: "second", Meta: map[string]string{"level": "error", "fingerprint": "fp1"}})
	p.Add(Entry{Labels: b, Time: t0, Line: "other"})
	p.Add(Entry{Labels: a, Time: t0.Add(time.Second), Line: "first", Meta: map[string]string{"level": "info"}})

	cancel, done := startRun(p)
	body := ps.next(t)
	cancel()
	waitDone(t, done)

	streams := body["streams"].([]any)
	if len(streams) != 2 {
		t.Fatalf("streams = %d, want 2", len(streams))
	}
	for _, s := range streams {
		sm := s.(map[string]any)
		labels := sm["stream"].(map[string]any)
		vals := sm["values"].([]any)
		if labels["service"] == "web" {
			if labels["container"] != "web-1" || labels["source"] != "docker" || labels["host"] != "risweb" {
				t.Fatalf("labels = %v", labels)
			}
			if len(vals) != 2 {
				t.Fatalf("web values = %d", len(vals))
			}
			v0, v1 := vals[0].([]any), vals[1].([]any)
			if v0[1] != "first" || v1[1] != "second" {
				t.Fatalf("not time-sorted: %v", vals)
			}
			if v1[0] != "1777629602000000000" {
				t.Fatalf("ns = %v", v1[0])
			}
			if meta := v1[2].(map[string]any); meta["level"] != "error" || meta["fingerprint"] != "fp1" {
				t.Fatalf("meta = %v", meta)
			}
		}
	}
}

func TestPusherDropsWhenFull(t *testing.T) {
	p := NewPusher("http://127.0.0.1:1", nil, 3, 1<<30)
	falses := 0
	for i := 0; i < 5; i++ {
		if !p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "x"}) {
			falses++
		}
	}
	if falses != 2 || p.Dropped() != 2 {
		t.Fatalf("falses=%d dropped=%d, want 2/2", falses, p.Dropped())
	}
}

func TestPusherCountsInFlightEntries(t *testing.T) {
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		<-release
		w.WriteHeader(204)
	}))
	defer srv.Close()
	p := fastPusher(srv.URL, 2)
	e := Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "x"}
	p.Add(e)
	p.Add(e)
	cancel, done := startRun(p)
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("push never arrived")
	}
	if p.Add(e) {
		t.Fatal("Add succeeded although both entries are in flight")
	}
	if p.Dropped() != 1 {
		t.Fatalf("dropped = %d", p.Dropped())
	}
	close(release)
	cancel()
	waitDone(t, done)
}

func TestPusherRetriesAndKeepsEntries(t *testing.T) {
	for _, status := range []int{500, 429} {
		ps := newPushServer(t, status, 204)
		p := fastPusher(ps.URL, 10)
		p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "keep me"})
		cancel, done := startRun(p)
		first, second := ps.next(t), ps.next(t)
		if lineCount(first) != 1 || lineCount(second) != 1 {
			t.Fatalf("status %d: entries not kept across retry", status)
		}
		// Cancel only after Loki's answer was processed, otherwise the
		// final flush legitimately resends the unacknowledged batch.
		waitFor(t, func() bool { return p.buffered() == 0 })
		cancel()
		waitDone(t, done)
		select {
		case <-ps.bodies:
			t.Fatalf("status %d: entries delivered more than once", status)
		default:
		}
		if p.Dropped() != 0 {
			t.Fatalf("status %d: dropped = %d", status, p.Dropped())
		}
	}
}

func TestPusherDropsNonRetryableBatchAndContinues(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(prev)
	ps := newPushServer(t, 400, 204)
	p := fastPusher(ps.URL, 10)
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "too old"})
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "too old 2"})
	cancel, done := startRun(p)
	defer func() { cancel(); waitDone(t, done) }()

	if got := lineCount(ps.next(t)); got != 2 {
		t.Fatalf("first batch = %d lines", got)
	}
	waitFor(t, func() bool { return p.Dropped() == 2 })

	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t1, Line: "fresh"})
	if got := lineCount(ps.next(t)); got != 1 {
		t.Fatalf("pipeline stuck: second batch = %d lines", got)
	}
}

func TestPusherFinalFlushOnCancel(t *testing.T) {
	ps := newPushServer(t, 204)
	p := fastPusher(ps.URL, 10)
	p.flushEvery = time.Hour // only the final flush can deliver
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "last words"})
	cancel, done := startRun(p)
	cancel()
	waitDone(t, done)
	if got := lineCount(ps.next(t)); got != 1 {
		t.Fatalf("final flush delivered %d lines", got)
	}
}

func queryServer(t *testing.T, status int, body string, seen *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/loki/api/v1/query_range" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if seen != nil {
			*seen = r.URL.RawQuery
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

const streamsJSON = `{"status":"success","data":{"resultType":"streams","result":[
 {"stream":{"host":"risweb","project":"p","service":"web","container":"web-1","source":"docker","level":"error","fingerprint":"abc"},
  "values":[["1777629601000000000","boom"],["1777629603000000000","later"]]},
 {"stream":{"host":"risweb","project":"p","service":"worker","container":"w-1","source":"docker","level":"info"},
  "values":[["1777629602000000000","middle"]]}]}}`

func TestQuerierParsesStreams(t *testing.T) {
	var raw string
	srv := queryServer(t, 200, streamsJSON, &raw)
	q := NewQuerier(srv.URL, nil)
	lq := baseQuery()
	lq.Services = []string{"web.v2"}
	res, err := q.Query(context.Background(), lq)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 {
		t.Fatalf("results = %d", len(res))
	}
	// Default direction is backward: newest first.
	if res[0].Line != "later" || res[1].Line != "middle" || res[2].Line != "boom" {
		t.Fatalf("order = %v", res)
	}
	if res[2].Level != "error" || res[2].Fingerprint != "abc" || res[2].Labels.Service != "web" || res[2].Labels.Container != "web-1" {
		t.Fatalf("fields = %+v", res[2])
	}
	if !res[2].Time.Equal(time.Unix(0, 1777629601000000000)) {
		t.Fatalf("time = %v", res[2].Time)
	}
	for _, want := range []string{"limit=500", "direction=backward", "start=", "end=", "query=%7Bhost%3D%22risweb%22"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("query string %q lacks %q", raw, want)
		}
	}

	lq.Forward = true
	res, err = q.Query(context.Background(), lq)
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Line != "boom" || res[2].Line != "later" {
		t.Fatalf("forward order = %v", res)
	}
	if !strings.Contains(raw, "direction=forward") {
		t.Fatalf("direction missing: %s", raw)
	}
}

func TestQuerierErrorsDoNotLeakBody(t *testing.T) {
	srv := queryServer(t, 400, "parse error: secret-detail", nil)
	_, err := NewQuerier(srv.URL, nil).Query(context.Background(), baseQuery())
	if err == nil || !strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "secret-detail") {
		t.Fatalf("err = %v", err)
	}
}

func TestQuerierRejectsOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := strings.Repeat("x", 1<<20)
		for i := 0; i < 34; i++ {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	_, err := NewQuerier(srv.URL, nil).Query(context.Background(), baseQuery())
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v", err)
	}
}

func TestQuerierInvalidQueryNeverHitsLoki(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	q := baseQuery()
	q.Limit = 6000
	if _, err := NewQuerier(srv.URL, nil).Query(context.Background(), q); !errors.Is(err, ErrInvalidQuery) || hit {
		t.Fatalf("err=%v hit=%v", err, hit)
	}
}

// hangServer never answers the first `hang` requests, then returns 204.
func hangServer(t *testing.T, hang int) (*httptest.Server, chan map[string]any) {
	t.Helper()
	stop := make(chan struct{})
	bodies := make(chan map[string]any, 32)
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		hung := calls <= hang
		mu.Unlock()
		if hung {
			select {
			case <-r.Context().Done():
			case <-stop:
			}
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bodies <- body
		w.WriteHeader(204)
	}))
	t.Cleanup(func() { close(stop); srv.Close() })
	return srv, bodies
}

func TestPusherAttemptTimeoutRetriesAndKeepsEntries(t *testing.T) {
	srv, bodies := hangServer(t, 1)
	p := fastPusher(srv.URL, 10)
	p.attemptTimeout = 50 * time.Millisecond
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "kept"})
	cancel, done := startRun(p)
	defer func() { cancel(); waitDone(t, done) }()
	select {
	case b := <-bodies:
		if lineCount(b) != 1 {
			t.Fatalf("lines = %d", lineCount(b))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hung attempt was never retried")
	}
	waitFor(t, func() bool { return p.buffered() == 0 })
	if p.Dropped() != 0 {
		t.Fatalf("dropped = %d", p.Dropped())
	}
}

func TestPusherFinalFlushGiveUpCountsDropped(t *testing.T) {
	srv, _ := hangServer(t, 1000)
	p := fastPusher(srv.URL, 10)
	p.flushEvery = time.Hour
	p.finalTimeout = 50 * time.Millisecond
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "a"})
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "b"})
	cancel, done := startRun(p)
	cancel()
	waitDone(t, done)
	if p.Dropped() != 2 {
		t.Fatalf("dropped = %d, want 2", p.Dropped())
	}
}

func TestPusherSplitsBatchesByBytes(t *testing.T) {
	ps := newPushServer(t, 204)
	p := fastPusher(ps.URL, 100)
	p.maxBatchBytes = 100
	for i := 0; i < 5; i++ {
		p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0.Add(time.Duration(i)), Line: strings.Repeat("x", 40)})
	}
	cancel, done := startRun(p)
	total, posts := 0, 0
	for total < 5 {
		n := lineCount(ps.next(t))
		if n > 2 {
			t.Fatalf("batch of %d lines exceeds byte cap", n)
		}
		total += n
		posts++
	}
	waitFor(t, func() bool { return p.buffered() == 0 })
	cancel()
	waitDone(t, done)
	if posts != 3 {
		t.Fatalf("posts = %d, want 3", posts)
	}
}

func TestQuerierRejectsMalformedValues(t *testing.T) {
	for name, vals := range map[string]string{
		"short":  `[["1777629601000000000"]]`,
		"number": `[[1777629601000000000,"x"]]`,
		"bad ns": `[["abc","x"]]`,
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"data":{"result":[{"stream":{},"values":` + vals + `}]}}`
			srv := queryServer(t, 200, body, nil)
			_, err := NewQuerier(srv.URL, nil).Query(context.Background(), baseQuery())
			if err == nil || !strings.Contains(err.Error(), "malformed value") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestQuerierTransportErrorHidesURLAndText(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	q := baseQuery()
	q.Text = "secretneedle"
	_, err := NewQuerier(base, nil).Query(context.Background(), q)
	if err == nil {
		t.Fatal("expected error")
	}
	hostPort := strings.TrimPrefix(base, "http://")
	if strings.Contains(err.Error(), hostPort) || strings.Contains(err.Error(), "secretneedle") {
		t.Fatalf("error leaks URL or text: %v", err)
	}
}
