package pki

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func initDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	agents := []AgentSpec{{Name: "risweb"}, {Name: "risdb", IP: net.ParseIP("10.0.200.42")}}
	if err := Init(dir, net.ParseIP("192.168.51.33"), agents); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return dir
}

func TestInitWritesAllFiles(t *testing.T) {
	dir := initDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 10 {
		t.Fatalf("got %d files, want 10", len(entries))
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".key") || runtime.GOOS == "windows" {
			continue
		}
		info, _ := e.Info()
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v, want 0600", e.Name(), info.Mode().Perm())
		}
	}
}

func TestInitRefusesToOverwrite(t *testing.T) {
	dir := initDir(t)
	err := Init(dir, net.ParseIP("192.168.51.33"), []AgentSpec{{Name: "risweb"}})
	if err == nil {
		t.Fatal("second Init into the same dir must fail")
	}
}

func TestInitRejectsBadAgentName(t *testing.T) {
	err := Init(t.TempDir(), net.ParseIP("192.168.51.33"), []AgentSpec{{Name: "Bad_Name"}})
	if err == nil {
		t.Fatal("invalid agent name must be rejected")
	}
}

func startAgent(t *testing.T, dir string) *httptest.Server {
	t.Helper()
	cfg, err := ServerTLS(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "agent-risweb.crt"), filepath.Join(dir, "agent-risweb.key"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = cfg
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func hubClient(t *testing.T, dir, serverName string) *http.Client {
	t.Helper()
	cfg, err := ClientTLS(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "hub-client.crt"), filepath.Join(dir, "hub-client.key"), serverName)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
}

func TestMutualTLSHandshake(t *testing.T) {
	dir := initDir(t)
	srv := startAgent(t, dir)
	resp, err := hubClient(t, dir, "risweb").Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestServerRejectsClientFromOtherCA(t *testing.T) {
	dir := initDir(t)
	other := initDir(t)
	srv := startAgent(t, dir)
	cfg, err := ClientTLS(filepath.Join(dir, "ca.crt"), filepath.Join(other, "hub-client.crt"), filepath.Join(other, "hub-client.key"), "risweb")
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
	if resp, err := c.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected handshake failure for client from another CA")
	}
}

func TestServerRejectsWrongClientCN(t *testing.T) {
	dir := initDir(t)
	srv := startAgent(t, dir)
	// Same CA, valid chain, but the cert is an agent server cert, not didban-hub.
	cfg, err := ClientTLS(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "hub-web.crt"), filepath.Join(dir, "hub-web.key"), "risweb")
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
	if resp, err := c.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected rejection of client cert with wrong CN")
	}
}

func TestClientRejectsWrongServerName(t *testing.T) {
	dir := initDir(t)
	srv := startAgent(t, dir)
	if resp, err := hubClient(t, dir, "risdb").Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected server name mismatch error")
	}
}
