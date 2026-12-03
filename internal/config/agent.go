package config

import (
	"fmt"
	"regexp"
	"strings"
)

// ServerPKI is the agent's server identity and the CA that signs the hub certificate.
type ServerPKI struct {
	CA   string `json:"ca"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// RabbitMQ is the read-only RabbitMQ management API account used by the
// queue check. The password is read from a file so it never sits in this config.
type RabbitMQ struct {
	URL          string `json:"url"`
	User         string `json:"user"`
	PasswordFile string `json:"password_file"`
}

// Checks switches the capabilities behind the compiled-in checks. Everything
// is off unless enabled here, so an agent can only do what its operator
// turned on.
type Checks struct {
	// HTTP enables the Afraz and ScholarAtlas health probes.
	HTTP bool `json:"http"`
	// Systemd enables reading the state of the GitHub runner units over D-Bus.
	Systemd bool `json:"systemd"`
	// Exec enables the compiled-in commands run inside containers. It needs
	// Docker, and an agent built with the noexec tag refuses to start with it.
	Exec bool `json:"exec"`
	// Postgres enables the "PostgreSQL is up" check. It needs the top-level
	// postgres block.
	Postgres bool `json:"postgres"`
	// Backups enables the check of the backup units (afraz-pgbackrest-*,
	// afraz-backup-*). It reads systemd over D-Bus.
	Backups bool `json:"backups"`
	// RabbitMQ enables the queue check when set.
	RabbitMQ *RabbitMQ `json:"rabbitmq"`
}

// Any reports whether at least one check capability is enabled.
func (c Checks) Any() bool {
	return c.HTTP || c.Systemd || c.Exec || c.Postgres || c.Backups || c.RabbitMQ != nil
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
	// "postgresql@16-main.service" or "afraz-backup-*". Empty means none.
	Units []string `json:"units"`
	// Journal serves the logs of the configured service units. It needs Units,
	// runs journalctl, and an agent built with the nojournal tag refuses to start with it.
	Journal bool `json:"journal"`
	// Actions serves the compiled-in named actions (restart a service, run a
	// maintenance command). It is the only setting that lets the hub change
	// anything on the host. It needs docker, and an agent built with the
	// noexec tag refuses to start with it.
	Actions bool `json:"actions"`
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
	if a.Checks.Exec && !a.Docker {
		return Agent{}, fmt.Errorf("agent config %s: checks.exec needs docker to be true", path)
	}
	if a.Actions && !a.Docker {
		return Agent{}, fmt.Errorf("agent config %s: actions needs docker to be true", path)
	}
	if r := a.Checks.RabbitMQ; r != nil {
		if err := requireAll(
			[2]string{"checks.rabbitmq.url", r.URL},
			[2]string{"checks.rabbitmq.user", r.User},
			[2]string{"checks.rabbitmq.password_file", r.PasswordFile},
		); err != nil {
			return Agent{}, fmt.Errorf("agent config %s: %w", path, err)
		}
	}
	return a, nil
}
