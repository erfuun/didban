package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"didban/internal/config"
)

const (
	probeTimeout     = 20 * time.Second
	execTimeout      = 60 * time.Second
	rabbitTimeout    = 15 * time.Second
	systemdTimeout   = 15 * time.Second
	defaultHTTPInt   = time.Minute
	defaultExecInt   = 5 * time.Minute
	defaultRabbitInt = time.Minute
	pgInterval       = 30 * time.Second
	backupInterval   = 5 * time.Minute
)

// Deps are the host facilities the checks use. A capability that is switched
// on needs its dependency; Catalog fails fast when it is missing.
type Deps struct {
	Exec  Executor
	Units UnitSource
	// PGPing connects to PostgreSQL and runs SELECT 1.
	PGPing func(ctx context.Context) error
	// BackupUnits lists the units matching cfg.Backups.
	BackupUnits UnitLister
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func intervalOr(d config.Duration, fallback time.Duration) time.Duration {
	if d > 0 {
		return time.Duration(d)
	}
	return fallback
}

// Catalog returns the checks that cfg enables.
func Catalog(cfg config.Checks, d Deps) ([]Check, error) {
	var out []Check
	for _, h := range cfg.HTTP {
		probe := HTTPProbe{URL: h.URL, DialAddr: h.DialAddr}
		out = append(out, Check{
			ID: h.ID, Label: h.Label, Project: h.Project, Service: h.Service,
			Interval: intervalOr(h.Interval, defaultHTTPInt), Timeout: probeTimeout,
			Run: probe.Check,
		})
	}
	if r := cfg.RabbitMQ; r != nil {
		p := RabbitProbe{URL: r.URL, User: r.User, PasswordFile: r.PasswordFile, Client: &http.Client{}}
		id, label := r.ID, r.Label
		if id == "" {
			id = "rabbitmq-queues"
		}
		if label == "" {
			label = "RabbitMQ queues"
		}
		out = append(out, Check{
			ID: id, Label: label, Project: r.Project,
			Interval: intervalOr(r.Interval, defaultRabbitInt), Timeout: rabbitTimeout, Run: p.Check,
		})
	}
	if cfg.Systemd {
		if d.Units == nil {
			return nil, errors.New("checks.systemd is on but no systemd source is available")
		}
		out = append(out, Check{
			ID: "deploy-runner", Label: "Deploy runner",
			Interval: defaultHTTPInt, Timeout: systemdTimeout, Run: RunnerUnits(d.Units, RunnerUnitsPattern),
		})
	}
	if cfg.Postgres {
		if d.PGPing == nil {
			return nil, errors.New("checks.postgres is on but no PostgreSQL connection is available")
		}
		out = append(out, Check{
			ID: "postgres", Label: "PostgreSQL",
			Interval: pgInterval, Timeout: probeTimeout, Run: PostgresUp(d.PGPing),
		})
	}
	if len(cfg.Backups) > 0 {
		if d.BackupUnits == nil {
			return nil, errors.New("checks.backups is on but no systemd source is available")
		}
		now := d.Now
		if now == nil {
			now = time.Now
		}
		out = append(out, Check{
			ID: "backups", Label: "Backups",
			Interval: backupInterval, Timeout: systemdTimeout, Run: Backups(d.BackupUnits, cfg.Backups, now),
		})
	}
	if len(cfg.Exec) > 0 {
		if d.Exec == nil {
			return nil, errors.New("checks.exec is on but this agent cannot run commands")
		}
		for _, e := range cfg.Exec {
			out = append(out, Check{
				ID: e.ID, Label: e.Label, Project: e.Project, Service: e.Service,
				Interval: intervalOr(e.Interval, defaultExecInt), Timeout: execTimeout,
				Run: ExecCheck(d.Exec, e.Project, e.Service, e.Argv),
			})
		}
	}
	return out, nil
}
