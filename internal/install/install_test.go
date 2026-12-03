package install

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"didban/internal/config"
)

type fake struct {
	cmds    []string
	failOn  string
	outputs map[string]string
}

func (f *fake) run(name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.cmds = append(f.cmds, line)
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return []byte("boom"), os.ErrInvalid
	}
	for k, v := range f.outputs {
		if strings.Contains(line, k) {
			return []byte(v), nil
		}
	}
	return nil, nil
}

func newSys(t *testing.T, f *fake) (*Sys, *bytes.Buffer) {
	t.Helper()
	self := filepath.Join(t.TempDir(), "didban")
	if err := os.WriteFile(self, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return &Sys{
		Root: t.TempDir(), Self: self, Version: "0.1.0", Out: out,
		Run:    f.run,
		RunTTY: func(name string, args ...string) error { _, err := f.run(name, args...); return err },
	}, out
}

func hubOpts() HubOptions {
	return HubOptions{
		HubIP: net.ParseIP("192.168.51.33"),
		Remote: []RemoteAgent{
			{Name: "risdb", IP: net.ParseIP("10.0.200.42"), DB: true},
		},
		SkipPassword: true,
	}
}

func TestInstallHubWritesValidConfigs(t *testing.T) {
	f := &fake{}
	s, _ := newSys(t, f)
	if err := s.InstallHub(hubOpts()); err != nil {
		t.Fatal(err)
	}
	hub, err := config.LoadHub(s.path(HubDir + "/hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(hub.Agents) != 2 || hub.Agents[1].Address != "tcp:10.0.200.42:45880" {
		t.Errorf("agents = %+v", hub.Agents)
	}
	if hub.PublicURL != "https://192.168.51.33:8443" {
		t.Errorf("public_url = %q", hub.PublicURL)
	}
	if _, err := config.LoadAgent(s.path(EtcDir + "/agent.json")); err != nil {
		t.Fatal(err)
	}
	compose, _ := os.ReadFile(s.path(EtcDir + "/compose.yml"))
	if !strings.Contains(string(compose), "192.168.51.33:8443:8443") {
		t.Error("compose does not publish on the hub IP")
	}
	env, _ := os.ReadFile(s.path(EtcDir + "/compose.env"))
	if !strings.Contains(string(env), "DIDBAN_IMAGE="+DefaultImageRepo+":0.1.0") {
		t.Errorf("env = %q", env)
	}
	for _, p := range []string{PKIDir + "/ca.key", BundleDir + "/agent-risdb.tar.gz", HubDir + "/hub-web.key", "/etc/systemd/system/didban-agent.service"} {
		if _, err := os.Stat(s.path(p)); err != nil {
			t.Errorf("missing %s", p)
		}
	}
	// The CA key must stay in the root-only directory.
	if _, err := os.Stat(s.path(EtcDir + "/ca.key")); err == nil {
		t.Error("ca.key was copied out of the pki directory")
	}
	joined := strings.Join(f.cmds, "\n")
	for _, want := range []string{"docker compose version", "systemctl restart didban-agent", "up -d"} {
		if !strings.Contains(joined, want) {
			t.Errorf("command %q not run:\n%s", want, joined)
		}
	}
}

func TestInstallHubIsRerunnable(t *testing.T) {
	f := &fake{}
	s, out := newSys(t, f)
	if err := s.InstallHub(hubOpts()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path(HubDir+"/hub.json"), []byte(`{"edited":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ca, _ := os.ReadFile(s.path(PKIDir + "/ca.crt"))
	out.Reset()
	o := hubOpts()
	o.Remote = append(o.Remote, RemoteAgent{Name: "extra", IP: net.ParseIP("10.0.200.50")})
	if err := s.InstallHub(o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(s.path(HubDir + "/hub.json")); string(b) != `{"edited":true}` {
		t.Error("hub.json was overwritten")
	}
	if ca2, _ := os.ReadFile(s.path(PKIDir + "/ca.crt")); !bytes.Equal(ca, ca2) {
		t.Error("the CA was replaced")
	}
	if _, err := os.Stat(s.path(BundleDir + "/agent-extra.tar.gz")); err != nil {
		t.Error("no bundle for the added agent")
	}
}

// ttyFails makes the password prompt fail the first n times.
func ttyFails(f *fake, n int) func(string, ...string) error {
	calls := 0
	return func(name string, args ...string) error {
		f.run(name, args...)
		calls++
		if calls <= n {
			return os.ErrInvalid
		}
		return nil
	}
}

func countPrompts(f *fake) int {
	n := 0
	for _, c := range f.cmds {
		if strings.Contains(c, "set-password") {
			n++
		}
	}
	return n
}

func TestAdminPasswordIsRetriedAfterAWrongEntry(t *testing.T) {
	f := &fake{}
	s, _ := newSys(t, f)
	s.RunTTY = ttyFails(f, 2)
	o := hubOpts()
	o.SkipPassword = false
	if err := s.InstallHub(o); err != nil {
		t.Fatal(err)
	}
	if got := countPrompts(f); got != 3 {
		t.Errorf("prompts = %d, want 3", got)
	}
}

func TestGivingUpOnThePasswordDoesNotFailTheInstall(t *testing.T) {
	f := &fake{}
	s, out := newSys(t, f)
	s.RunTTY = ttyFails(f, 99)
	o := hubOpts()
	o.SkipPassword = false
	if err := s.InstallHub(o); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	if got := countPrompts(f); got != passwordAttempts {
		t.Errorf("prompts = %d, want %d", got, passwordAttempts)
	}
	if !strings.Contains(out.String(), "Set it with: sudo docker") || !strings.Contains(out.String(), "Done. Open") {
		t.Errorf("no retry hint or summary:\n%s", out)
	}
}

func TestInstallHubNeedsDockerCompose(t *testing.T) {
	s, _ := newSys(t, &fake{failOn: "compose version"})
	err := s.InstallHub(hubOpts())
	if err == nil || !strings.Contains(err.Error(), "docker compose") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallHubRequiresIP(t *testing.T) {
	s, _ := newSys(t, &fake{})
	if err := s.InstallHub(HubOptions{}); err == nil {
		t.Fatal("no error")
	}
}

func TestBundleRoundTripInstallsAgent(t *testing.T) {
	hubSys, _ := newSys(t, &fake{})
	if err := hubSys.InstallHub(hubOpts()); err != nil {
		t.Fatal(err)
	}
	f := &fake{outputs: map[string]string{"list-units": "postgresql@16-main.service loaded active running PostgreSQL\n", "pg_roles": "1\n"}}
	db, out := newSys(t, f)
	if err := db.InstallAgent(hubSys.path(BundleDir + "/agent-risdb.tar.gz")); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAgent(db.path(EtcDir + "/agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Postgres == nil || len(cfg.Units) == 0 || cfg.Units[0] != "postgresql@16-main.service" {
		t.Errorf("units = %v", cfg.Units)
	}
	unit, _ := os.ReadFile(db.path("/etc/systemd/system/didban-agent.service"))
	if !strings.Contains(string(unit), "systemd-journal") {
		t.Error("the db unit was not used")
	}
	if !strings.Contains(out.String(), "ufw allow from 192.168.51.33 to any port 45880") {
		t.Errorf("no firewall hint:\n%s", out)
	}
	if !strings.Contains(strings.Join(f.cmds, "\n"), "GRANT pg_monitor TO didban") {
		t.Error("the postgres role was not granted")
	}
	if fi, err := os.Stat(db.path(EtcDir + "/agent-risdb.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode: %v %v", fi, err)
	}
}

func TestBundleCarriesTheSourceIPTheAgentSees(t *testing.T) {
	f := &fake{outputs: map[string]string{"route get 10.0.200.42": "10.0.200.42 dev eth1 src 10.0.200.41 uid 0\n    cache\n"}}
	hubSys, _ := newSys(t, f)
	if err := hubSys.InstallHub(hubOpts()); err != nil {
		t.Fatal(err)
	}
	db, out := newSys(t, &fake{})
	if err := db.InstallAgent(hubSys.path(BundleDir + "/agent-risdb.tar.gz")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "ufw allow from 10.0.200.41 to any port 45880") {
		t.Errorf("firewall hint does not use the route's source address:\n%s", out)
	}
}

func TestInstallAgentRejectsBadBundle(t *testing.T) {
	s, _ := newSys(t, &fake{})
	bad := filepath.Join(t.TempDir(), "x.tar.gz")
	os.WriteFile(bad, []byte("not a bundle"), 0o600)
	if err := s.InstallAgent(bad); err == nil {
		t.Fatal("no error")
	}
	if err := s.InstallAgent(""); err == nil {
		t.Fatal("no error without -bundle")
	}
}

func TestImageDefaults(t *testing.T) {
	if got := (HubOptions{}).image("dev"); got != "didban:local" {
		t.Errorf("dev image = %q", got)
	}
	if got := (HubOptions{}).image("v0.2.0"); got != DefaultImageRepo+":0.2.0" {
		t.Errorf("image = %q", got)
	}
	if got := (HubOptions{Image: "x"}).image("0.1.0"); got != "x" {
		t.Errorf("image = %q", got)
	}
}
