package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"didban/internal/config"
)

// The risweb checks of design spec §7.4. They are fixed here, not configured:
// the config only switches a capability on or off.
const (
	afrazProject   = "afraz-prod"
	scholarProject = "scholaratlas-prod"

	afrazHealthURL    = "https://ris.ui.ac.ir/health/"
	afrazHealthDial   = "127.0.0.1:443"
	scholarHealthURL  = "http://127.0.0.1:8001/health/"
	probeTimeout      = 20 * time.Second
	execTimeout       = 60 * time.Second
	rabbitTimeout     = 15 * time.Second
	systemdTimeout    = 15 * time.Second
	everyMinute       = time.Minute
	asyncInterval     = 5 * time.Minute
	searchInterval    = 15 * time.Minute
	pgInterval        = 30 * time.Second
	backupInterval    = 5 * time.Minute
	rabbitLabelSuffix = " queues"
)

// Deps are the host facilities the checks use. A capability that is switched
// on needs its dependency; Catalog fails fast when it is missing.
type Deps struct {
	Exec  Executor
	Units UnitSource
	// PGPing connects to PostgreSQL and runs SELECT 1.
	PGPing func(ctx context.Context) error
	// BackupUnits lists the units matching BackupPatterns.
	BackupUnits UnitLister
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Catalog returns the checks that cfg enables.
func Catalog(cfg config.Checks, d Deps) ([]Check, error) {
	var out []Check
	if cfg.HTTP {
		out = append(out,
			Check{
				ID: "afraz-http", Label: "Afraz health", Project: afrazProject, Service: "web",
				Interval: everyMinute, Timeout: probeTimeout,
				Run: HTTPProbe{URL: afrazHealthURL, DialAddr: afrazHealthDial}.Check,
			},
			Check{
				ID: "scholaratlas-http", Label: "ScholarAtlas health", Project: scholarProject, Service: "web",
				Interval: everyMinute, Timeout: probeTimeout,
				Run: HTTPProbe{URL: scholarHealthURL}.Check,
			})
	}
	if r := cfg.RabbitMQ; r != nil {
		p := RabbitProbe{URL: r.URL, User: r.User, PasswordFile: r.PasswordFile, Client: &http.Client{}}
		out = append(out, Check{
			ID: "scholaratlas-queues", Label: "ScholarAtlas" + rabbitLabelSuffix, Project: scholarProject,
			Interval: everyMinute, Timeout: rabbitTimeout, Run: p.Check,
		})
	}
	if cfg.Systemd {
		if d.Units == nil {
			return nil, errors.New("checks.systemd is on but no systemd source is available")
		}
		out = append(out, Check{
			ID: "deploy-runner", Label: "Deploy runner",
			Interval: everyMinute, Timeout: systemdTimeout, Run: RunnerUnits(d.Units, RunnerUnitsPattern),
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
	if cfg.Backups {
		if d.BackupUnits == nil {
			return nil, errors.New("checks.backups is on but no systemd source is available")
		}
		now := d.Now
		if now == nil {
			now = time.Now
		}
		out = append(out, Check{
			ID: "backups", Label: "Backups",
			Interval: backupInterval, Timeout: systemdTimeout, Run: Backups(d.BackupUnits, now),
		})
	}
	if cfg.Exec {
		if d.Exec == nil {
			return nil, errors.New("checks.exec is on but this agent cannot run commands")
		}
		out = append(out,
			Check{
				ID: "afraz-async", Label: "Afraz async", Project: afrazProject, Service: "celery-beat",
				Interval: asyncInterval, Timeout: execTimeout,
				Run: ExecCheck(d.Exec, afrazProject, "celery-beat", []string{"python", "manage.py", "async_status", "--check", "--ping"}),
			},
			Check{
				ID: "afraz-search", Label: "Afraz search", Project: afrazProject, Service: "web",
				Interval: searchInterval, Timeout: execTimeout,
				Run: ExecCheck(d.Exec, afrazProject, "web", []string{"python", "manage.py", "search_status"}),
			})
	}
	return out, nil
}
