package loki

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// recordHandler keeps every slog record as "LEVEL msg key=value ...".
type recordHandler struct {
	mu   sync.Mutex
	recs []string
}

func (h *recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *recordHandler) WithGroup(string) slog.Handler            { return h }

func (h *recordHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s", r.Level, r.Message)
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
		return true
	})
	h.mu.Lock()
	h.recs = append(h.recs, b.String())
	h.mu.Unlock()
	return nil
}

func (h *recordHandler) records() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.recs...)
}

func (h *recordHandler) count(msg string) int {
	n := 0
	for _, r := range h.records() {
		if strings.Contains(r, msg) {
			n++
		}
	}
	return n
}

// An outage is logged once with its cause, and the recovery once; neither
// record carries the pushed log lines.
func TestPusherLogsOutageOnceAndRecovery(t *testing.T) {
	ps := newPushServer(t, 503, 503, 503, 204)
	h := &recordHandler{}
	p := fastPusher(ps.URL, 10)
	p.Log = slog.New(h)
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "secret-line-content"})
	cancel, done := startRun(p)
	for range 4 {
		ps.next(t)
	}
	waitFor(t, func() bool { return h.count("loki push recovered") == 1 })
	cancel()
	waitDone(t, done)

	if n := h.count("loki push failing"); n != 1 {
		t.Fatalf("failure logged %d times, want once: %q", n, h.records())
	}
	for _, r := range h.records() {
		if strings.Contains(r, "secret-line-content") {
			t.Fatalf("a record carries the log line: %q", r)
		}
		if strings.Contains(r, "loki push failing") && (!strings.HasPrefix(r, "WARN") || !strings.Contains(r, "status 503")) {
			t.Fatalf("failure record lacks level or cause: %q", r)
		}
	}
}

// A transport failure is logged with the underlying error, which names the
// Loki address, instead of the generic message shown to users.
func TestPusherLogsTransportCause(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.Listener.Addr().String()
	srv.Close()
	h := &recordHandler{}
	p := fastPusher("http://"+addr, 10)
	p.Log = slog.New(h)
	p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "x"})
	cancel, done := startRun(p)
	waitFor(t, func() bool { return h.count("loki push failing") == 1 })
	cancel()
	waitDone(t, done)
	var rec string
	for _, r := range h.records() {
		if strings.Contains(r, "loki push failing") {
			rec = r
		}
	}
	if !strings.Contains(rec, addr) || strings.Contains(rec, "connection failed") {
		t.Fatalf("failure record lacks the underlying cause: %q", rec)
	}
}

// A loki_url carrying userinfo must not put its password in the server log,
// whether the push fails on transport or on status, or recovers.
func TestPusherNeverLogsURLPassword(t *testing.T) {
	withSecret := func(u string) string { return strings.Replace(u, "http://", "http://didban:s3cret@", 1) }

	t.Run("transport", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		addr := srv.Listener.Addr().String()
		srv.Close()
		h := &recordHandler{}
		p := fastPusher(withSecret("http://"+addr), 10)
		p.Log = slog.New(h)
		p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "x"})
		cancel, done := startRun(p)
		waitFor(t, func() bool { return h.count("loki push failing") == 1 })
		cancel()
		waitDone(t, done)
		assertNoSecret(t, h, addr)
	})

	t.Run("status and recovery", func(t *testing.T) {
		ps := newPushServer(t, 503, 204)
		h := &recordHandler{}
		p := fastPusher(withSecret(ps.URL), 10)
		p.Log = slog.New(h)
		p.Add(Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "x"})
		cancel, done := startRun(p)
		for range 2 {
			ps.next(t)
		}
		waitFor(t, func() bool { return h.count("loki push recovered") == 1 })
		cancel()
		waitDone(t, done)
		assertNoSecret(t, h, strings.TrimPrefix(ps.URL, "http://"))
	})
}

// assertNoSecret checks that no record holds the password while the failure
// record still names the Loki address, so the operator can tell which one.
func assertNoSecret(t *testing.T, h *recordHandler, addr string) {
	t.Helper()
	for _, r := range h.records() {
		if strings.Contains(r, "s3cret") {
			t.Fatalf("a record carries the URL password: %q", r)
		}
		if strings.Contains(r, "loki push failing") && !strings.Contains(r, addr) {
			t.Fatalf("failure record lost the Loki address: %q", r)
		}
	}
}

// Entries are bounded by bytes (line plus label values) as well as by count.
func TestPusherDropsPastByteBound(t *testing.T) {
	p := NewPusher("http://127.0.0.1:1", nil, 100, 25)
	e := Entry{Labels: Labels{Host: "risweb", Service: "web"}, Time: t0, Line: "0123456789"} // 19 bytes
	if !p.Add(e) {
		t.Fatal("first entry must fit")
	}
	if p.Add(e) || p.Dropped() != 1 {
		t.Fatalf("second entry exceeds 25 bytes: dropped = %d, want 1", p.Dropped())
	}
	small := Entry{Labels: Labels{Host: "h"}, Time: t0, Line: "12345"} // 6 bytes
	if !p.Add(small) {
		t.Fatal("an entry within the remaining bytes must fit")
	}
}

func TestPusherFreesBytesAfterDelivery(t *testing.T) {
	ps := newPushServer(t, 204)
	p := fastPusher(ps.URL, 10)
	p.maxBytes = 20
	e := Entry{Labels: Labels{Host: "h"}, Time: t0, Line: strings.Repeat("x", 15)}
	p.Add(e)
	cancel, done := startRun(p)
	ps.next(t)
	waitFor(t, func() bool { return p.buffered() == 0 })
	if !p.Add(e) {
		t.Fatal("delivered bytes must be released")
	}
	cancel()
	waitDone(t, done)
}
