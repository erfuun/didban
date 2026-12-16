package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ServerPKI is the agent's server identity and the CA that signs the hub certificate.
type ServerPKI struct {
	CA   string `json:"ca"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// HTTPCheck configures one HTTP/HTTPS health probe.
type HTTPCheck struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Project  string   `json:"project,omitempty"`
	Service  string   `json:"service,omitempty"`
	URL      string   `json:"url"`
	DialAddr string   `json:"dial_addr,omitempty"`
	Interval Duration `json:"interval,omitempty"` // default 1m
}

// ExecCheck configures one command run inside a Docker Compose service container.
type ExecCheck struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Project  string   `json:"project"`
	Service  string   `json:"service"`
	Argv     []string `json:"argv"`
	Interval Duration `json:"interval,omitempty"` // default 5m
}

// RabbitMQ is the read-only RabbitMQ management API account used by the
// queue check. The password is read from a file so it never sits in this config.
type RabbitMQ struct {
	ID           string   `json:"id,omitempty"`      // default "rabbitmq-queues"
	Label        string   `json:"label,omitempty"`   // default "RabbitMQ queues"
	Project      string   `json:"project,omitempty"` // optional Compose project
	URL          string   `json:"url"`
	User         string   `json:"user"`
	PasswordFile string   `json:"password_file"`
	Interval     Duration `json:"interval,omitempty"` // default 1m
}

// Checks configures the agent's periodic checks. Everything is off unless
// configured here, so an agent only runs what its operator turned on.
type Checks struct {
	// HTTP lists the HTTP and TLS certificate probes to run.
	HTTP []HTTPCheck `json:"http,omitempty"`
	// Systemd enables reading the state of GitHub Actions runner units over D-Bus.
	Systemd bool `json:"systemd,omitempty"`
	// Exec lists commands to run inside Docker containers. It needs Docker,
	// and an agent built with the noexec tag refuses to start with it.
	Exec []ExecCheck `json:"exec,omitempty"`
	// Postgres enables the "PostgreSQL is up" check. It needs the top-level
	// postgres block.
	Postgres bool `json:"postgres,omitempty"`
	// Backups lists systemd unit glob patterns for backup services/timers,
	// such as ["pgbackrest-*", "backup-*"]. It reads systemd over D-Bus.
	Backups []string `json:"backups,omitempty"`
	// RabbitMQ enables the queue check when set.
	RabbitMQ *RabbitMQ `json:"rabbitmq,omitempty"`
}

// Any reports whether at least one check is configured.
func (c Checks) Any() bool {
	return len(c.HTTP) > 0 || c.Systemd || len(c.Exec) > 0 || c.Postgres || len(c.Backups) > 0 || c.RabbitMQ != nil
}

// Action defines one named action the hub may trigger on this agent.
type Action struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Project string   `json:"project"`
	Service string   `json:"service"`
	Kind    string   `json:"kind"` // "restart" or "exec"
	Argv    []string `json:"argv,omitempty"`
	Timeout Duration `json:"timeout,omitempty"`
}

// Postgres says how the agent reaches the local PostgreSQL over its unix
// socket. The role needs pg_monitor and nothing else.
type Postgres struct {
	SocketDir string `json:"socket_dir"` // default /var/run/postgresql
	Port      uint16 `json:"port"`       // default 5432; part of the socket's file name
	User      string `json:"user"`       // default didban
	Database  string `json:"database"`   // default postgres
}

// identRE limits role and database names to what a config has any reason to hold.
var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$-]{0,62}$`)

// checkIDRE limits check and action IDs to safe URL/slug identifiers.
var checkIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// unitPatternRE limits unit patterns to the characters of a unit name plus
// the glob characters systemd understands.
var unitPatternRE = regexp.MustCompile(`^[A-Za-z0-9@._:*?-]{1,128}$`)

// Agent is the agent configuration.
type Agent struct {
	Name     string `json:"name"`
	Listen   string `json:"listen"`
	ProcRoot string `json:"proc_root"`
	Docker   bool   `json:"docker"`
	Checks   Checks `json:"checks"`
	// Units are glob patterns of the systemd units to report, for example
	// "postgresql@16-main.service" or "backup-*". Empty means none.
	Units []string `json:"units"`
	// Journal serves the logs of the configured service units. It needs Units,
	// runs journalctl, and an agent built with the nojournal tag refuses to start with it.
	Journal bool `json:"journal"`
	// Actions lists the named actions (restart a service, run a maintenance
	// command) this agent allows the hub to trigger. It is the only setting
	// that lets the hub change anything on the host. It needs docker, and an
	// agent built with the noexec tag refuses to start with it.
	Actions []Action `json:"actions,omitempty"`
	// Postgres, when set, makes the agent report PostgreSQL statistics.
	Postgres *Postgres `json:"postgres"`
	TLS      ServerPKI `json:"tls"`
}

// LoadAgent reads, defaults and validates the agent configuration at path.
func LoadAgent(path string) (Agent, error) {
	var a Agent
	if err := decodeStrict(path, &a); err != nil {
		return Agent{}, err
	}
	if a.ProcRoot == "" {
		a.ProcRoot = "/proc"
	}
	if !agentNameRE.MatchString(a.Name) {
		return Agent{}, fmt.Errorf("agent config %s: name %q must match %s", path, a.Name, agentNameRE)
	}
	if err := requireAll(
		[2]string{"listen", a.Listen},
		[2]string{"tls.ca", a.TLS.CA},
		[2]string{"tls.cert", a.TLS.Cert},
		[2]string{"tls.key", a.TLS.Key},
	); err != nil {
		return Agent{}, fmt.Errorf("agent config %s: %w", path, err)
	}
	if _, _, err := ParseAddress(a.Listen); err != nil {
		return Agent{}, fmt.Errorf("agent config %s: listen: %w", path, err)
	}
	for i, u := range a.Units {
		if !unitPatternRE.MatchString(u) {
			return Agent{}, fmt.Errorf("agent config %s: units[%d] %q is not a unit name pattern", path, i, u)
		}
	}
	if pg := a.Postgres; pg != nil {
		if pg.SocketDir == "" {
			pg.SocketDir = "/var/run/postgresql"
		}
		if pg.User == "" {
			pg.User = "didban"
		}
		if pg.Database == "" {
			pg.Database = "postgres"
		}
		if !strings.HasPrefix(pg.SocketDir, "/") {
			return Agent{}, fmt.Errorf("agent config %s: postgres.socket_dir %q must be an absolute path", path, pg.SocketDir)
		}
		if !identRE.MatchString(pg.User) || !identRE.MatchString(pg.Database) {
			return Agent{}, fmt.Errorf("agent config %s: postgres.user and postgres.database must be plain names", path)
		}
	}
	if a.Checks.Postgres && a.Postgres == nil {
		return Agent{}, fmt.Errorf("agent config %s: checks.postgres needs the postgres block", path)
	}
	if a.Journal && len(a.Units) == 0 {
		return Agent{}, fmt.Errorf("agent config %s: journal needs units to be set", path)
	}
	if len(a.Checks.Exec) > 0 && !a.Docker {
		return Agent{}, fmt.Errorf("agent config %s: checks.exec needs docker to be true", path)
	}
	if len(a.Actions) > 0 && !a.Docker {
		return Agent{}, fmt.Errorf("agent config %s: actions needs docker to be true", path)
	}
	if err := validateChecks(&a.Checks); err != nil {
		return Agent{}, fmt.Errorf("agent config %s: %w", path, err)
	}
	if err := validateActions(a.Actions); err != nil {
		return Agent{}, fmt.Errorf("agent config %s: %w", path, err)
	}
	return a, nil
}

func validateChecks(c *Checks) error {
	seen := map[string]bool{}
	claim := func(id, field string) error {
		if !checkIDRE.MatchString(id) {
			return fmt.Errorf("%s %q must match %s", field, id, checkIDRE)
		}
		if seen[id] {
			return fmt.Errorf("%s %q is a duplicate check id", field, id)
		}
		seen[id] = true
		return nil
	}
	if c.Systemd {
		seen["deploy-runner"] = true
	}
	if c.Postgres {
		seen["postgres"] = true
	}
	if len(c.Backups) > 0 {
		seen["backups"] = true
	}
	for i, h := range c.HTTP {
		prefix := fmt.Sprintf("checks.http[%d]", i)
		if err := claim(h.ID, prefix+".id"); err != nil {
			return err
		}
		if err := requireAll([2]string{prefix + ".label", h.Label}, [2]string{prefix + ".url", h.URL}); err != nil {
			return err
		}
		u, err := url.Parse(h.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s.url %q must be an http or https URL", prefix, h.URL)
		}
		if h.Interval < 0 {
			return fmt.Errorf("%s.interval must be positive", prefix)
		}
	}
	for i, e := range c.Exec {
		prefix := fmt.Sprintf("checks.exec[%d]", i)
		if err := claim(e.ID, prefix+".id"); err != nil {
			return err
		}
		if err := requireAll(
			[2]string{prefix + ".label", e.Label},
			[2]string{prefix + ".project", e.Project},
			[2]string{prefix + ".service", e.Service},
		); err != nil {
			return err
		}
		if len(e.Argv) == 0 || e.Argv[0] == "" {
			return fmt.Errorf("%s.argv must not be empty", prefix)
		}
		if e.Interval < 0 {
			return fmt.Errorf("%s.interval must be positive", prefix)
		}
	}
	for i, p := range c.Backups {
		if !unitPatternRE.MatchString(p) {
			return fmt.Errorf("checks.backups[%d] %q is not a unit name pattern", i, p)
		}
	}
	if r := c.RabbitMQ; r != nil {
		if r.ID == "" {
			r.ID = "rabbitmq-queues"
		}
		if r.Label == "" {
			r.Label = "RabbitMQ queues"
		}
		if err := claim(r.ID, "checks.rabbitmq.id"); err != nil {
			return err
		}
		if err := requireAll(
			[2]string{"checks.rabbitmq.url", r.URL},
			[2]string{"checks.rabbitmq.user", r.User},
			[2]string{"checks.rabbitmq.password_file", r.PasswordFile},
		); err != nil {
			return err
		}
		if r.Interval < 0 {
			return fmt.Errorf("checks.rabbitmq.interval must be positive")
		}
	}
	return nil
}

func validateActions(list []Action) error {
	seen := map[string]bool{}
	for i, a := range list {
		prefix := fmt.Sprintf("actions[%d]", i)
		if !checkIDRE.MatchString(a.ID) {
			return fmt.Errorf("%s.id %q must match %s", prefix, a.ID, checkIDRE)
		}
		if seen[a.ID] {
			return fmt.Errorf("%s.id %q is a duplicate", prefix, a.ID)
		}
		seen[a.ID] = true
		if err := requireAll(
			[2]string{prefix + ".label", a.Label},
			[2]string{prefix + ".project", a.Project},
			[2]string{prefix + ".service", a.Service},
		); err != nil {
			return err
		}
		switch a.Kind {
		case "restart":
			if len(a.Argv) != 0 {
				return fmt.Errorf("%s.argv is not allowed for restart actions", prefix)
			}
		case "exec":
			if len(a.Argv) == 0 || a.Argv[0] == "" {
				return fmt.Errorf("%s.argv must not be empty for exec actions", prefix)
			}
		default:
			return fmt.Errorf("%s.kind %q must be \"restart\" or \"exec\"", prefix, a.Kind)
		}
		if a.Timeout < 0 {
			return fmt.Errorf("%s.timeout must be positive", prefix)
		}
	}
	return nil
}
