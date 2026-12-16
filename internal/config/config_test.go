package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "cfg.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const hubBase = `{
  "listen": "192.0.2.10:8443",
  "data_dir": "/var/lib/didban",
  "loki_url": "http://127.0.0.1:3100",
  "web_tls": {"cert": "/c.pem", "key": "/k.pem"},
  "pki": {"ca": "/ca.pem", "cert": "/hc.pem", "key": "/hk.pem"},
  "agents": [%s]
}`

func hubJSON(agents string) string { return strings.Replace(hubBase, "%s", agents, 1) }

func TestLoadHubAppliesDefaults(t *testing.T) {
	h, err := LoadHub(writeFile(t, hubJSON(`{"name":"web-1","address":"tcp:198.51.100.20:45880"}`)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.AppRoots, []string{"/app/"}) {
		t.Errorf("AppRoots = %v", h.AppRoots)
	}
	if len(h.GroupAccess500) != 0 {
		t.Errorf("GroupAccess500 = %v", h.GroupAccess500)
	}
	if time.Duration(h.InitialBackfill) != time.Hour {
		t.Errorf("InitialBackfill = %v", time.Duration(h.InitialBackfill))
	}
}

func TestLoadHubParsesDuration(t *testing.T) {
	body := strings.Replace(hubJSON(""), `"agents": []`, `"initial_backfill": "90m", "agents": []`, 1)
	h, err := LoadHub(writeFile(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(h.InitialBackfill) != 90*time.Minute {
		t.Errorf("InitialBackfill = %v", time.Duration(h.InitialBackfill))
	}
}

func TestLoadHubRejectsBadAgentAddress(t *testing.T) {
	_, err := LoadHub(writeFile(t, hubJSON(`{"name":"web-1","address":"http://x"}`)))
	if err == nil || !strings.Contains(err.Error(), "agents[0].address") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadHubRejectsDuplicateAgentNames(t *testing.T) {
	_, err := LoadHub(writeFile(t, hubJSON(
		`{"name":"web-1","address":"tcp:10.0.0.1:1"},{"name":"web-1","address":"tcp:10.0.0.2:1"}`)))
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadHubRejectsBadAgentName(t *testing.T) {
	_, err := LoadHub(writeFile(t, hubJSON(`{"name":"Web_1","address":"tcp:10.0.0.1:1"}`)))
	if err == nil || !strings.Contains(err.Error(), "agents[0].name") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadHubRejectsUnknownField(t *testing.T) {
	body := strings.Replace(hubJSON(""), `"agents": []`, `"bogus": 1, "agents": []`, 1)
	if _, err := LoadHub(writeFile(t, body)); err == nil {
		t.Fatal("expected error for unknown field")
	}
}

const agentOK = `{
  "name": "web-1",
  "listen": "tcp:198.51.100.20:45880",
  "docker": true,
  "tls": {"ca": "/ca.pem", "cert": "/c.pem", "key": "/k.pem"}
}`

func TestLoadAgentAppliesDefaults(t *testing.T) {
	a, err := LoadAgent(writeFile(t, agentOK))
	if err != nil {
		t.Fatal(err)
	}
	if a.ProcRoot != "/proc" {
		t.Errorf("ProcRoot = %q", a.ProcRoot)
	}
}

func TestLoadAgentRequiresTLSFiles(t *testing.T) {
	body := strings.Replace(agentOK, `"cert": "/c.pem", `, "", 1)
	_, err := LoadAgent(writeFile(t, body))
	if err == nil || !strings.Contains(err.Error(), "tls.cert") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseAddress(t *testing.T) {
	cases := []struct {
		in, network, addr string
		bad               bool
	}{
		{in: "unix:/run/didban/agent.sock", network: "unix", addr: "/run/didban/agent.sock"},
		{in: "tcp:198.51.100.20:45880", network: "tcp", addr: "198.51.100.20:45880"},
		{in: "unix:rel", bad: true},
		{in: "tcp:nohostport", bad: true},
		{in: "http://x", bad: true},
		{in: "", bad: true},
	}
	for _, c := range cases {
		n, a, err := ParseAddress(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("%q: expected error", c.in)
			}
			continue
		}
		if err != nil || n != c.network || a != c.addr {
			t.Errorf("%q: got (%q,%q,%v)", c.in, n, a, err)
		}
	}
}

func TestLoadAgentChecksDefaultOff(t *testing.T) {
	a, err := LoadAgent(writeFile(t, agentOK))
	if err != nil {
		t.Fatal(err)
	}
	if a.Checks.Any() {
		t.Errorf("checks must default to off: %+v", a.Checks)
	}
}

func TestLoadAgentChecksValidation(t *testing.T) {
	with := func(checks string) string {
		return strings.Replace(agentOK, `"docker": true,`, `"docker": true, "checks": `+checks+`,`, 1)
	}
	a, err := LoadAgent(writeFile(t, with(`{
		"http": [{"id": "app-http", "label": "App", "url": "https://app.example.com/health"}],
		"systemd": true,
		"exec": [{"id": "app-check", "label": "Check", "project": "myapp", "service": "web", "argv": ["true"]}],
		"rabbitmq": {"url": "http://127.0.0.1:15672", "user": "m", "password_file": "/etc/didban/rmq"}
	}`)))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Checks.HTTP) != 1 || !a.Checks.Systemd || len(a.Checks.Exec) != 1 || a.Checks.RabbitMQ == nil || a.Checks.RabbitMQ.ID != "rabbitmq-queues" || !a.Checks.Any() {
		t.Errorf("checks = %+v", a.Checks)
	}
	noDocker := strings.Replace(with(`{"exec": [{"id": "c", "label": "C", "project": "p", "service": "s", "argv": ["true"]}]}`), `"docker": true`, `"docker": false`, 1)
	if _, err := LoadAgent(writeFile(t, noDocker)); err == nil || !strings.Contains(err.Error(), "checks.exec") {
		t.Errorf("exec without docker: %v", err)
	}
	if _, err := LoadAgent(writeFile(t, with(`{"rabbitmq": {"url": "http://x"}}`))); err == nil || !strings.Contains(err.Error(), "checks.rabbitmq.user") {
		t.Errorf("partial rabbitmq: %v", err)
	}
	if _, err := LoadAgent(writeFile(t, with(`{"shell": true}`))); err == nil {
		t.Error("unknown check capability must be rejected")
	}
	if _, err := LoadAgent(writeFile(t, with(`{"http": [{"id": "a", "label": "A", "url": "ftp://bad"}]}`))); err == nil {
		t.Error("non-http URL must be rejected")
	}
}

func TestLoadAgentUnitPatterns(t *testing.T) {
	with := func(units string) string {
		return strings.Replace(agentOK, `"docker": true,`, `"docker": true, "units": `+units+`,`, 1)
	}
	a, err := LoadAgent(writeFile(t, with(`["postgresql@16-main.service", "backup-*", "pgbackrest-?.timer"]`)))
	if err != nil || len(a.Units) != 3 {
		t.Fatalf("units = %v, %v", a.Units, err)
	}
	for _, bad := range []string{`["a b"]`, `["x;y"]`, `[""]`, `["../x"]`, `["a\\b"]`} {
		if _, err := LoadAgent(writeFile(t, with(bad))); err == nil || !strings.Contains(err.Error(), "units[0]") {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}

func TestLoadAgentPostgresDefaultsAndValidation(t *testing.T) {
	with := func(pg string) string {
		return strings.Replace(agentOK, `"docker": true,`, `"docker": true, "postgres": `+pg+`,`, 1)
	}
	a, err := LoadAgent(writeFile(t, with(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	if pg := a.Postgres; pg == nil || pg.SocketDir != "/var/run/postgresql" || pg.User != "didban" || pg.Database != "postgres" {
		t.Errorf("defaults = %+v", a.Postgres)
	}
	for _, bad := range []string{`{"socket_dir": "run/pg"}`, `{"user": "a b"}`, `{"database": "x;drop"}`, `{"user": "1abc"}`} {
		if _, err := LoadAgent(writeFile(t, with(bad))); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	a, err = LoadAgent(writeFile(t, agentOK))
	if err != nil || a.Postgres != nil {
		t.Errorf("no postgres block must stay nil: %+v %v", a.Postgres, err)
	}
}

func TestLoadAgentJournalNeedsUnits(t *testing.T) {
	body := strings.Replace(agentOK, `"docker": true,`, `"docker": true, "journal": true,`, 1)
	if _, err := LoadAgent(writeFile(t, body)); err == nil || !strings.Contains(err.Error(), "journal needs units") {
		t.Errorf("err = %v", err)
	}
	body = strings.Replace(body, `"journal": true,`, `"journal": true, "units": ["pg.service"],`, 1)
	if a, err := LoadAgent(writeFile(t, body)); err != nil || !a.Journal {
		t.Errorf("a = %+v, err = %v", a.Journal, err)
	}
}

func TestLoadAgentChecksPostgresNeedsBlock(t *testing.T) {
	with := func(extra string) string {
		return strings.Replace(agentOK, `"docker": true,`, `"docker": true, `+extra+`,`, 1)
	}
	if _, err := LoadAgent(writeFile(t, with(`"checks": {"postgres": true}`))); err == nil || !strings.Contains(err.Error(), "checks.postgres needs") {
		t.Errorf("err = %v", err)
	}
	a, err := LoadAgent(writeFile(t, with(`"checks": {"postgres": true, "backups": ["backup-*"]}, "postgres": {}`)))
	if err != nil || !a.Checks.Postgres || len(a.Checks.Backups) != 1 || !a.Checks.Any() {
		t.Errorf("a = %+v, err = %v", a.Checks, err)
	}
}

func TestLoadHubAlertSettings(t *testing.T) {
	h, err := LoadHub(writeFile(t, hubJSON("")))
	if err != nil {
		t.Fatal(err)
	}
	if h.PublicURL != "" || h.Timezone != "UTC" || h.HeartbeatAt != "08:00" || h.HeartbeatOffset() != 8*time.Hour || h.Location() != time.UTC {
		t.Errorf("defaults = %+v", h)
	}
	body := strings.Replace(hubJSON(""), `"agents": []`, `"public_url": "https://192.0.2.10:8443/", "timezone": "Europe/Berlin", "heartbeat_at": "07:45", "agents": []`, 1)
	h, err = LoadHub(writeFile(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if h.HeartbeatOffset() != 7*time.Hour+45*time.Minute || h.Location().String() != "Europe/Berlin" {
		t.Errorf("hub = %+v", h)
	}
	for field, bad := range map[string]string{
		"public_url":   `"public_url": "http://192.0.2.10:8443"`,
		"public_url2":  `"public_url": "https://x/ui"`,
		"public_url3":  `"public_url": "https://user:pw@x"`,
		"timezone":     `"timezone": "Mars/Base"`,
		"heartbeat_at": `"heartbeat_at": "8:00"`,
		"heartbeat2":   `"heartbeat_at": "24:00"`,
	} {
		body := strings.Replace(hubJSON(""), `"agents": []`, bad+`, "agents": []`, 1)
		if _, err := LoadHub(writeFile(t, body)); err == nil {
			t.Errorf("%s: %s accepted", field, bad)
		}
	}
}

func TestLoadAgentActions(t *testing.T) {
	a, err := LoadAgent(writeFile(t, agentOK))
	if err != nil || len(a.Actions) != 0 {
		t.Fatalf("actions must default to empty: %v, %v", a.Actions, err)
	}
	on := strings.Replace(agentOK, `"docker": true,`, `"docker": true, "actions": [{"id": "restart-web", "label": "Restart web", "project": "myapp", "service": "web", "kind": "restart"}],`, 1)
	if a, err = LoadAgent(writeFile(t, on)); err != nil || len(a.Actions) != 1 {
		t.Fatalf("actions on: %v, %v", a.Actions, err)
	}
	noDocker := strings.Replace(on, `"docker": true`, `"docker": false`, 1)
	if _, err := LoadAgent(writeFile(t, noDocker)); err == nil || !strings.Contains(err.Error(), "actions needs docker") {
		t.Errorf("actions without docker: %v", err)
	}
	badExec := strings.Replace(agentOK, `"docker": true,`, `"docker": true, "actions": [{"id": "x", "label": "X", "project": "p", "service": "s", "kind": "exec"}],`, 1)
	if _, err := LoadAgent(writeFile(t, badExec)); err == nil || !strings.Contains(err.Error(), "argv") {
		t.Errorf("exec without argv: %v", err)
	}
}
