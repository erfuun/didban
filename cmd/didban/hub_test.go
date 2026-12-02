package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"didban/internal/config"
	"didban/internal/hub/store"
	"didban/internal/pki"
)

func TestCheckListen(t *testing.T) {
	for _, addr := range []string{"192.168.51.0", "192.168.51.33:", "", "tcp:1.2.3.4:80"} {
		if err := checkListen(addr); err == nil {
			t.Errorf("checkListen(%q) = nil, want an error", addr)
		}
	}
	// Wildcards are fine inside the container namespace.
	for _, addr := range []string{"192.168.51.33:8443", "0.0.0.0:8443", "[::]:8443", ":8443", "[::1]:8443"} {
		if err := checkListen(addr); err != nil {
			t.Errorf("checkListen(%q) = %v", addr, err)
		}
	}
}

// writeHubConfig writes a hub config whose certificates come from pki.Init.
func writeHubConfig(t *testing.T, listen string) (path string, cfg config.Hub) {
	t.Helper()
	dir := t.TempDir()
	keys := filepath.Join(dir, "pki")
	if err := pki.Init(keys, net.ParseIP("127.0.0.1"), []pki.AgentSpec{{Name: "risweb"}}); err != nil {
		t.Fatal(err)
	}
	k := func(name string) string { return filepath.Join(keys, name) }
	raw := map[string]any{
		"listen":   listen,
		"data_dir": dir,
		// Nothing listens on port 1, so Loki and the agent fail fast.
		"loki_url": "http://127.0.0.1:1",
		"web_tls":  map[string]string{"cert": k("hub-web.crt"), "key": k("hub-web.key")},
		"pki":      map[string]string{"ca": k("ca.crt"), "cert": k("hub-client.crt"), "key": k("hub-client.key")},
		"agents":   []map[string]string{{"name": "risweb", "address": "tcp:127.0.0.1:1"}},
	}
	b, _ := json.Marshal(raw)
	path = filepath.Join(dir, "hub.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadHub(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, cfg
}

func TestHubCommandUsageAndConfigErrors(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"hub"}, &out, &errb); code != 2 {
		t.Errorf("no -config: exit %d, want 2", code)
	}
	if code := run([]string{"hub", "-config", filepath.Join(t.TempDir(), "missing.json")}, &out, &errb); code != 1 {
		t.Errorf("missing config: exit %d, want 1", code)
	}
	path, _ := writeHubConfig(t, "8443")
	errb.Reset()
	if code := run([]string{"hub", "-config", path}, &out, &errb); code != 1 {
		t.Errorf("listen without a host:port: exit %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "host:port") {
		t.Errorf("stderr %q does not explain the listen error", errb.String())
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestRunHubServesTLSAndStopsStreamsOnCancel(t *testing.T) {
	addr := freeAddr(t)
	_, cfg := writeHubConfig(t, addr)
	ui := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runHub(ctx, cfg, ui, slog.New(slog.NewTextHandler(io.Discard, nil))) }()

	caPEM, err := os.ReadFile(cfg.PKI.CA)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	defer client.CloseIdleConnections()
	base := "https://" + addr

	var resp *http.Response
	for deadline := time.Now().Add(10 * time.Second); ; {
		resp, err = client.Get(base + "/api/health")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("hub never answered: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("health status %d, TLS %x", resp.StatusCode, resp.TLS.Version)
	}

	// A session written through a second handle, as set-password would.
	st, err := store.Open(store.DefaultPath(cfg.DataDir))
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	sum := sha256.Sum256(raw)
	if err := st.CreateSession(context.Background(), sum[:], "csrf", time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	req, _ := http.NewRequest(http.MethodGet, base+"/api/live/logs?host=risweb", nil)
	req.AddCookie(&http.Cookie{Name: "didban_session", Value: base64.RawURLEncoding.EncodeToString(raw)})
	stream, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	br := bufio.NewReader(stream.Body)
	if line, err := br.ReadString('\n'); stream.StatusCode != http.StatusOK || err != nil || !strings.HasPrefix(line, ":") {
		t.Fatalf("stream status %d, first line %q, %v", stream.StatusCode, line, err)
	}

	cancel() // what SIGTERM does
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runHub: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("runHub did not return after cancel")
	}
	// The stream must have ended with the server; a live one would block here.
	_, _ = io.Copy(io.Discard, br)
}

// Loki drops are logged on a tick only when the total has grown since the
// last report.
func TestReportLokiDropsLogsOnlyChanges(t *testing.T) {
	totals := []uint64{0, 5, 5, 8}
	i := 0
	dropped := func() uint64 { v := totals[i]; i++; return v }
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	}))
	tick := make(chan time.Time)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); reportLokiDrops(ctx, tick, dropped, log) }()
	for range totals {
		tick <- time.Time{}
	}
	cancel()
	<-done
	want := "level=WARN msg=\"loki entries dropped\" total=5 new=5\n" +
		"level=WARN msg=\"loki entries dropped\" total=8 new=3\n"
	if out.String() != want {
		t.Fatalf("log =\n%s\nwant\n%s", out.String(), want)
	}
}
