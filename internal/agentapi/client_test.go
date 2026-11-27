package agentapi

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c, err := NewClient("tcp:"+srv.Listener.Addr().String(), &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClientSnapshotDecodes(t *testing.T) {
	at := time.Date(2026, 11, 27, 9, 0, 0, 123456789, time.UTC)
	want := Snapshot{
		Time: at,
		Host: HostStats{CPUPercent: 12.5, NumCPU: 4, MemTotal: 100, Disks: []Disk{{Mount: "/", Total: 10, Used: 5}}},
		Containers: []Container{{
			ID: "abcdef123456", Name: "afraz-prod-web-1", State: "running", Health: "healthy",
			RestartCount: 2, MemBytes: 7, StatsAt: at,
		}},
	}
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/snapshot" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(want)
	}))
	got, err := c.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Time.Equal(at) || got.Host.CPUPercent != 12.5 || len(got.Host.Disks) != 1 ||
		len(got.Containers) != 1 || got.Containers[0].RestartCount != 2 || !got.Containers[0].StatsAt.Equal(at) {
		t.Fatalf("decoded snapshot mismatch: %+v", got)
	}
}

func TestFollowLogsReadsNDJSONUntilEOF(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		for _, txt := range []string{"a", "b", "c"} {
			_ = enc.Encode(LogLine{Time: time.Now(), Stream: "stdout", Text: txt})
		}
	}))
	r, err := c.FollowLogs(t.Context(), "afraz-prod-web-1", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var got string
	for i := 0; i < 3; i++ {
		l, err := r.Next()
		if err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		got += l.Text
	}
	if got != "abc" {
		t.Fatalf("got %q", got)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("want io.EOF, got %v", err)
	}
}

func TestFollowLogsSendsSinceAndStream(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v1/logs" || q.Get("stream") != "afraz-prod-web-1" || q.Get("since") != "2026-11-27T09:00:00.123456789Z" {
			t.Errorf("unexpected request: %s", r.URL.String())
		}
	}))
	since := time.Date(2026, 11, 27, 9, 0, 0, 123456789, time.UTC)
	r, err := c.FollowLogs(t.Context(), "afraz-prod-web-1", since)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("want io.EOF, got %v", err)
	}
}

func TestClientReturnsErrorOnNon200(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden client", http.StatusForbidden)
	}))
	_, err := c.Info(t.Context())
	var ae *Error
	if !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Fatalf("want *Error 403, got %v", err)
	}
}
