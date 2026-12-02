package systemd

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeBus struct {
	listed []Listed
	props  map[string]map[string]any // "unit|type" -> properties
	err    error
	asked  []string
}

func (f *fakeBus) ListUnits(_ context.Context, patterns []string) ([]Listed, error) {
	f.asked = patterns
	return f.listed, f.err
}

func (f *fakeBus) Properties(_ context.Context, unit, typeName string) (map[string]any, error) {
	p, ok := f.props[unit+"|"+typeName]
	if !ok {
		return nil, errors.New("no such unit")
	}
	return p, nil
}

func TestReaderBuildsServiceAndTimerUnits(t *testing.T) {
	ran := time.Date(2026, 12, 2, 2, 0, 5, 0, time.UTC)
	next := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
	b := &fakeBus{
		listed: []Listed{
			{"afraz-backup-full.timer", "Full backup timer", "active", "waiting"},
			{"afraz-backup-full.service", "Full backup", "inactive", "dead"},
			{"postgresql@16-main.service", "PostgreSQL", "active", "running"},
		},
		props: map[string]map[string]any{
			"afraz-backup-full.service|": {"ActiveEnterTimestamp": uint64(ran.UnixMicro())},
			"afraz-backup-full.service|Service": {
				"Result": "exit-code", "ExecMainStatus": int32(2), "ExecMainExitTimestamp": uint64(ran.Add(time.Minute).UnixMicro()),
			},
			"afraz-backup-full.timer|Timer": {
				"LastTriggerUSec": uint64(ran.UnixMicro()), "NextElapseUSecRealtime": uint64(next.UnixMicro()),
				"Unit": "afraz-backup-full.service",
			},
			"postgresql@16-main.service|Service": {"Result": "success", "ExecMainStatus": int32(0), "ExecMainExitTimestamp": uint64(0)},
		},
	}
	us, err := Reader{Bus: b, Patterns: []string{"afraz-backup-*", "postgresql@16-main.service"}}.Units(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 3 || us[0].Name != "afraz-backup-full.service" || us[1].Name != "afraz-backup-full.timer" || us[2].Name != "postgresql@16-main.service" {
		t.Fatalf("units = %+v", us)
	}
	svc, timer, pg := us[0], us[1], us[2]
	if svc.Kind != "service" || svc.Result != "exit-code" || svc.ExitCode != 2 || !svc.FinishedAt.Equal(ran.Add(time.Minute)) || !svc.StartedAt.Equal(ran) {
		t.Errorf("service = %+v", svc)
	}
	if timer.Kind != "timer" || !timer.LastTrigger.Equal(ran) || !timer.NextElapse.Equal(next) || timer.Triggers != "afraz-backup-full.service" {
		t.Errorf("timer = %+v", timer)
	}
	if !pg.FinishedAt.IsZero() || !pg.StartedAt.IsZero() {
		t.Errorf("a never-happened time must be the zero time: %+v", pg)
	}
	if len(b.asked) != 2 {
		t.Errorf("patterns = %v", b.asked)
	}
}

func TestReaderKeepsUnitsWhenPropertiesFailAndNeverTime(t *testing.T) {
	b := &fakeBus{listed: []Listed{{"x.service", "", "failed", "failed"}, {"y.timer", "", "active", "waiting"}},
		props: map[string]map[string]any{"y.timer|Timer": {"NextElapseUSecRealtime": ^uint64(0)}}}
	us, err := Reader{Bus: b}.Units(context.Background())
	if err != nil || len(us) != 2 {
		t.Fatalf("%v %+v", err, us)
	}
	if us[0].Active != "failed" || us[0].Result != "" {
		t.Errorf("x = %+v", us[0])
	}
	if !us[1].NextElapse.IsZero() {
		t.Errorf("max uint64 means never: %+v", us[1])
	}
}

func TestReaderListError(t *testing.T) {
	if _, err := (Reader{Bus: &fakeBus{err: errors.New("no bus")}}).Units(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}
