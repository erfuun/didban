package checks

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/config"
)

var (
	t0              = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	testBackupGlobs = []string{"pgbackrest-*", "backup-*"}
)

func svc(name, active, result string, finished time.Time) agentapi.Unit {
	return agentapi.Unit{Name: name, Kind: "service", Backup: true, Active: active, Sub: "dead", Result: result, FinishedAt: finished}
}

func tmr(name string, next time.Time) agentapi.Unit {
	return agentapi.Unit{Name: name, Kind: "timer", Backup: true, Active: "active", Sub: "waiting", NextElapse: next}
}

func TestJudgeBackups(t *testing.T) {
	cases := []struct {
		name   string
		units  []agentapi.Unit
		status string
		in     string
	}{
		{"none configured", nil, agentapi.CheckFail, "No backups configured"},
		{"only timers", []agentapi.Unit{tmr("backup-full.timer", t0.Add(time.Hour))}, agentapi.CheckFail, "No backups configured"},
		{"fresh success", []agentapi.Unit{
			svc("backup-full.service", "inactive", "success", t0.Add(-5*time.Hour)),
			tmr("backup-full.timer", t0.Add(7*time.Hour)),
		}, agentapi.CheckOK, "last success 5 h ago"},
		{"newest success counts", []agentapi.Unit{
			svc("backup-diff.service", "inactive", "success", t0.Add(-30*time.Hour)),
			svc("backup-full.service", "inactive", "success", t0.Add(-2*time.Hour)),
		}, agentapi.CheckOK, "2 h ago"},
		{"too old", []agentapi.Unit{svc("backup-full.service", "inactive", "success", t0.Add(-27*time.Hour))}, agentapi.CheckFail, "no successful backup for 27 h"},
		{"exactly at the limit is fine", []agentapi.Unit{svc("backup-full.service", "inactive", "success", t0.Add(-BackupMaxAge))}, agentapi.CheckOK, ""},
		{"failed result", []agentapi.Unit{
			svc("backup-full.service", "inactive", "exit-code", t0.Add(-time.Hour)),
			svc("backup-diff.service", "inactive", "success", t0.Add(-time.Hour)),
		}, agentapi.CheckFail, "backup-full.service failed (exit-code)"},
		{"failed state", []agentapi.Unit{svc("pgbackrest-verify.service", "failed", "", time.Time{})}, agentapi.CheckFail, "pgbackrest-verify.service failed (failed)"},
		{"running now is not a failure", []agentapi.Unit{
			svc("backup-full.service", "activating", "success", t0.Add(-2*time.Hour)),
		}, agentapi.CheckOK, ""},
		{"after a reboot the age is unknown", []agentapi.Unit{
			svc("backup-full.service", "inactive", "success", time.Time{}),
			tmr("backup-full.timer", t0.Add(time.Hour)),
		}, agentapi.CheckWarn, "since the host booted"},
	}
	for _, c := range cases {
		o := judgeBackups(c.units, testBackupGlobs, t0)
		if o.Status != c.status || !strings.Contains(o.Summary, c.in) {
			t.Errorf("%s: %q %q, want %q containing %q", c.name, o.Status, o.Summary, c.status, c.in)
		}
	}
}

func TestJudgeBackupsMetricsAndDetail(t *testing.T) {
	o := judgeBackups([]agentapi.Unit{
		svc("backup-full.service", "inactive", "success", t0.Add(-5*time.Hour)),
		tmr("backup-full.timer", t0.Add(7*time.Hour)),
		tmr("backup-diff.timer", t0.Add(90*time.Minute)),
	}, testBackupGlobs, t0)
	if o.Metrics["units"] != 1 || o.Metrics["failed"] != 0 || o.Metrics["last_success_hours"] != 5 || o.Metrics["next_run_hours"] != 1.5 {
		t.Errorf("metrics = %v", o.Metrics)
	}
	for _, want := range []string{"backup-full.service: inactive, last finished 5 h ago", "backup-diff.timer: active, next in 1 h", "backup-full.timer: active, next in 7 h"} {
		if !strings.Contains(o.Detail, want) {
			t.Errorf("detail lacks %q:\n%s", want, o.Detail)
		}
	}
}

type fakeLister2 struct {
	us  []agentapi.Unit
	err error
}

func (f fakeLister2) Units(context.Context) ([]agentapi.Unit, error) { return f.us, f.err }

func TestBackupsCheckReadsUnitsAndReportsErrors(t *testing.T) {
	run := Backups(fakeLister2{us: []agentapi.Unit{svc("backup-full.service", "inactive", "success", t0.Add(-time.Hour))}}, testBackupGlobs, func() time.Time { return t0 })
	if o := run(context.Background()); o.Status != agentapi.CheckOK {
		t.Errorf("ok = %+v", o)
	}
	run = Backups(fakeLister2{err: errors.New("no bus")}, testBackupGlobs, func() time.Time { return t0 })
	if o := run(context.Background()); o.Status != agentapi.CheckFail || !strings.Contains(o.Summary, "no bus") {
		t.Errorf("err = %+v", o)
	}
}

func TestPostgresUp(t *testing.T) {
	if o := PostgresUp(func(context.Context) error { return nil })(context.Background()); o.Status != agentapi.CheckOK || o.Metrics["latency_ms"] < 0 {
		t.Errorf("up = %+v", o)
	}
	o := PostgresUp(func(context.Context) error { return errors.New("connection refused") })(context.Background())
	if o.Status != agentapi.CheckFail || !strings.Contains(o.Summary, "PostgreSQL is down: connection refused") {
		t.Errorf("down = %+v", o)
	}
}

func TestCatalogPostgresAndBackups(t *testing.T) {
	cs, err := Catalog(config.Checks{Postgres: true, Backups: testBackupGlobs}, Deps{
		PGPing: func(context.Context) error { return nil }, BackupUnits: fakeLister2{},
	})
	if err != nil || len(cs) != 2 || cs[0].ID != "postgres" || cs[0].Interval != 30*time.Second || cs[1].ID != "backups" || cs[1].Interval != 5*time.Minute {
		t.Fatalf("catalog = %+v, %v", cs, err)
	}
	if _, err := Catalog(config.Checks{Postgres: true}, Deps{}); err == nil {
		t.Error("postgres without a connection must fail")
	}
	if _, err := Catalog(config.Checks{Backups: testBackupGlobs}, Deps{}); err == nil {
		t.Error("backups without a source must fail")
	}
}
