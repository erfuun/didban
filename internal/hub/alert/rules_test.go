package alert

import (
	"strings"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/collect"
)

var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func label(p string) string {
	return map[string]string{"afraz-prod": "Afraz", "scholaratlas-prod": "ScholarAtlas"}[p]
}

func up(name string, snap *agentapi.Snapshot) collect.HostState {
	return collect.HostState{Name: name, Reachable: true, LastSeen: t0, Snapshot: snap}
}

func ctr(project, service, state string) agentapi.Container {
	return agentapi.Container{ID: "0123456789ab", Name: project + "-" + service + "-1", Project: project, Service: service, State: state}
}

func snapOf(cs ...agentapi.Container) *agentapi.Snapshot {
	return &agentapi.Snapshot{Containers: cs, Host: agentapi.HostStats{MemTotal: 100, MemAvailable: 80, NumCPU: 4}}
}

func eval(t *testing.T, in Input, firing func(string) bool, ev *Evaluator) map[string]Condition {
	t.Helper()
	if ev == nil {
		ev = NewEvaluator()
	}
	in.AppLabel = label
	if in.Now.IsZero() {
		in.Now = t0
	}
	out := map[string]Condition{}
	for _, c := range ev.Conditions(in, DefaultThresholds(), firing) {
		if _, dup := out[c.Key]; dup {
			t.Fatalf("duplicate key %s", c.Key)
		}
		out[c.Key] = c
	}
	return out
}

func TestServiceDown(t *testing.T) {
	web := ctr("afraz-prod", "web", "exited")
	sick := ctr("afraz-prod", "celery", "running")
	sick.Health = "unhealthy"
	starting := ctr("afraz-prod", "beat", "running")
	starting.Health = "starting"
	fine := ctr("afraz-prod", "ok", "running")
	loose := agentapi.Container{Name: "watchtower", State: "exited"}
	got := eval(t, Input{Hosts: []collect.HostState{up("risweb", snapOf(web, sick, starting, fine, loose))}}, nil, nil)

	c, ok := got["service-down:risweb:afraz-prod-web-1"]
	if !ok || c.Title != "Afraz · web is not running (exited)" || c.Hold != time.Minute || c.Severity != Critical || c.Link != "/apps/afraz-prod/web" {
		t.Errorf("exited = %+v", c)
	}
	if c := got["service-down:risweb:afraz-prod-celery-1"]; c.Title != "Afraz · celery is unhealthy" {
		t.Errorf("unhealthy = %+v", c)
	}
	if c := got["service-down:risweb:watchtower"]; c.Title != "watchtower is not running (exited)" || c.Link != "/hosts/risweb" {
		t.Errorf("not a compose service = %+v", c)
	}
	for _, k := range []string{"service-down:risweb:afraz-prod-beat-1", "service-down:risweb:afraz-prod-ok-1"} {
		if _, bad := got[k]; bad {
			t.Errorf("%s must not fire", k)
		}
	}
}

func TestServiceDownIgnoreList(t *testing.T) {
	ev := NewEvaluator()
	th := DefaultThresholds()
	th.IgnoreServices = []string{"afraz-prod/migrate"}
	in := Input{Now: t0, Hosts: []collect.HostState{up("risweb", snapOf(ctr("afraz-prod", "migrate", "exited"), ctr("afraz-prod", "web", "exited")))}}
	got := ev.Conditions(in, th, nil)
	if len(got) != 1 || !strings.Contains(got[0].Key, "web") {
		t.Errorf("conditions = %+v", got)
	}
}

func TestRestartLoop(t *testing.T) {
	ev := NewEvaluator()
	c := ctr("afraz-prod", "web", "running")
	step := func(at time.Duration, restarts int) map[string]Condition {
		c.RestartCount = restarts
		return eval(t, Input{Now: t0.Add(at), Hosts: []collect.HostState{up("risweb", snapOf(c))}}, nil, ev)
	}
	key := "restart-loop:risweb:afraz-prod-web-1"
	step(0, 5) // the counter's starting point is not a loop
	if _, ok := step(time.Minute, 6)[key]; ok {
		t.Error("one restart is not a loop")
	}
	got := step(3*time.Minute, 8)
	if c, ok := got[key]; !ok || c.Title != "Afraz · web restarted 3 times in 10 min" || c.Severity != Critical {
		t.Errorf("3 restarts in 10 min = %+v", got[key])
	}
	// The restarts age out of the window.
	if _, ok := step(20*time.Minute, 8)[key]; ok {
		t.Error("restarts older than the window must not count")
	}
	// A recreated container starts counting from zero again.
	step(21*time.Minute, 0)
	if _, ok := step(22*time.Minute, 1)[key]; ok {
		t.Error("a counter that went back to zero is a new container")
	}
}

func TestDiskHysteresis(t *testing.T) {
	disk := func(pct uint64) collect.HostState {
		s := snapOf()
		s.Host.Disks = []agentapi.Disk{{Mount: "/", Total: 100, Used: pct}, {Mount: "/data", Total: 0, Used: 0}}
		return up("risweb", s)
	}
	key := "disk:risweb:/"
	if _, ok := eval(t, Input{Hosts: []collect.HostState{disk(84)}}, nil, nil)[key]; ok {
		t.Error("84% is below 85")
	}
	got := eval(t, Input{Hosts: []collect.HostState{disk(85)}}, nil, nil)
	if c := got[key]; c.Title != "risweb: / is 85% full" || c.Severity != Warning {
		t.Errorf("85%% = %+v", c)
	}
	if c := eval(t, Input{Hosts: []collect.HostState{disk(96)}}, nil, nil)[key]; c.Severity != Critical {
		t.Errorf("96%% = %+v", c)
	}
	firing := func(k string) bool { return k == key }
	if _, ok := eval(t, Input{Hosts: []collect.HostState{disk(82)}}, firing, nil)[key]; !ok {
		t.Error("an alert that fires stays until clearly below the limit")
	}
	if _, ok := eval(t, Input{Hosts: []collect.HostState{disk(79)}}, firing, nil)[key]; ok {
		t.Error("79% clears it")
	}
	if len(eval(t, Input{Hosts: []collect.HostState{disk(50)}}, nil, nil)) != 0 {
		t.Error("a mount with no size or low use must not fire")
	}
}

func TestMemoryAndLoad(t *testing.T) {
	s := snapOf()
	s.Host = agentapi.HostStats{MemTotal: 1000, MemAvailable: 99, NumCPU: 4, Load5: 6.1}
	got := eval(t, Input{Hosts: []collect.HostState{up("risweb", s)}}, nil, nil)
	if c := got["memory:risweb"]; c.Hold != 5*time.Minute || c.Title != "risweb: only 10% of memory is available" {
		t.Errorf("memory = %+v", c)
	}
	if c := got["load:risweb"]; c.Hold != 10*time.Minute || c.Title != "risweb: load 6.1 on 4 vCPU" {
		t.Errorf("load = %+v", c)
	}
	s.Host = agentapi.HostStats{MemTotal: 1000, MemAvailable: 100, NumCPU: 4, Load5: 6.0}
	if got := eval(t, Input{Hosts: []collect.HostState{up("risweb", s)}}, nil, nil); len(got) != 0 {
		t.Errorf("10%% available and load exactly 1.5x are not over the limit: %+v", got)
	}
}

func TestAgentLostAndSuppression(t *testing.T) {
	down := collect.HostState{Name: "risdb", Reachable: false, LastSeen: t0.Add(-90 * time.Second),
		Snapshot: snapOf(ctr("afraz-prod", "web", "exited"))}
	down.Snapshot.Host.Disks = []agentapi.Disk{{Mount: "/", Total: 100, Used: 99}}
	got := eval(t, Input{Hosts: []collect.HostState{down}}, nil, nil)
	if len(got) != 1 {
		t.Fatalf("an unreachable host says only that it is unreachable: %+v", got)
	}
	c := got["agent:risdb"]
	if c.Rule != RuleAgentLost || c.Severity != Critical || c.Hold != 30*time.Second {
		t.Errorf("agent lost = %+v (the 90 s it was already silent count towards the 2 min)", c)
	}
	down.LastSeen = t0.Add(-10 * time.Minute)
	if c := eval(t, Input{Hosts: []collect.HostState{down}}, nil, nil)["agent:risdb"]; c.Hold != 0 {
		t.Errorf("silent for 10 min must fire at once: %+v", c)
	}
	down.LastSeen = time.Time{}
	if c := eval(t, Input{Hosts: []collect.HostState{down}}, nil, nil)["agent:risdb"]; c.Hold != 2*time.Minute {
		t.Errorf("never heard from: held from the first look: %+v", c)
	}
}

func chk(id, status string, at time.Time) agentapi.CheckResult {
	return agentapi.CheckResult{ID: id, Label: "Afraz health", Project: "afraz-prod", Status: status, Summary: "HTTP 500", At: at, IntervalSec: 60}
}

func withChecks(rs ...agentapi.CheckResult) collect.HostState {
	h := up("risweb", snapOf())
	h.Checks = rs
	return h
}

func TestCheckFailsTwiceInARow(t *testing.T) {
	ev := NewEvaluator()
	key := "check:risweb:afraz-http"
	run := func(r agentapi.CheckResult) map[string]Condition {
		return eval(t, Input{Hosts: []collect.HostState{withChecks(r)}}, nil, ev)
	}
	if _, ok := run(chk("afraz-http", "fail", t0))[key]; ok {
		t.Error("one failure is not enough")
	}
	// Seeing the same run again is not a second failure.
	if _, ok := run(chk("afraz-http", "fail", t0))[key]; ok {
		t.Error("the same run must not count twice")
	}
	c, ok := run(chk("afraz-http", "fail", t0.Add(time.Minute)))[key]
	if !ok || c.Title != "Afraz health is failing: HTTP 500" || c.Severity != Critical || c.Link != "/apps/afraz-prod" {
		t.Errorf("second failure = %+v", c)
	}
	if _, ok := run(chk("afraz-http", "ok", t0.Add(2*time.Minute)))[key]; ok {
		t.Error("an ok run clears it")
	}
	run(chk("afraz-http", "fail", t0.Add(3*time.Minute)))
	if _, ok := run(chk("afraz-http", "warn", t0.Add(4*time.Minute)))[key]; ok {
		t.Error("a warning breaks the streak")
	}
}

func TestCheckRulesThatHaveTheirOwnAlert(t *testing.T) {
	ev := NewEvaluator()
	for _, at := range []time.Time{t0, t0.Add(time.Minute), t0.Add(2 * time.Minute)} {
		got := eval(t, Input{Hosts: []collect.HostState{withChecks(chk("postgres", "fail", at), chk("backups", "fail", at))}}, nil, ev)
		if len(got) != 0 {
			t.Fatalf("postgres and backups have their own rules: %+v", got)
		}
	}
}

func TestCheckStreakSurvivesAHubRestart(t *testing.T) {
	key := "check:risweb:afraz-search"
	firing := func(k string) bool { return k == key }
	// A new evaluator (hub restart) sees the firing alert and a failing check:
	// it must stay firing, not resolve and fire again two runs later.
	got := eval(t, Input{Hosts: []collect.HostState{withChecks(chk("afraz-search", "fail", t0))}}, firing, NewEvaluator())
	if _, ok := got[key]; !ok {
		t.Error("a firing check alert must survive a restart while the check still fails")
	}
	got = eval(t, Input{Hosts: []collect.HostState{withChecks(chk("afraz-search", "ok", t0))}}, firing, NewEvaluator())
	if _, ok := got[key]; ok {
		t.Error("and clear when the check is ok")
	}
}

func TestCertificateDays(t *testing.T) {
	r := chk("afraz-http", "ok", t0)
	for days, want := range map[float64]struct {
		fires bool
		sev   Severity
		text  string
	}{
		52: {false, "", ""},
		22: {false, "", ""},
		21: {true, Warning, "expires in 21 days"},
		7:  {true, Critical, "expires in 7 days"},
		-1: {true, Critical, "has expired"},
	} {
		r.Metrics = map[string]float64{"cert_days": days}
		c, ok := eval(t, Input{Hosts: []collect.HostState{withChecks(r)}}, nil, nil)["cert:risweb:afraz-http"]
		if ok != want.fires || (ok && (c.Severity != want.sev || !strings.Contains(c.Title, want.text))) {
			t.Errorf("%v days: fires %v, %+v", days, ok, c)
		}
	}
}

func dbHost(pg agentapi.Postgres, units ...agentapi.Unit) collect.HostState {
	h := up("risdb", snapOf())
	h.Postgres, h.PostgresAt, h.Units = &pg, t0, units
	return h
}

func TestPostgresRules(t *testing.T) {
	if got := eval(t, Input{Hosts: []collect.HostState{dbHost(agentapi.Postgres{Up: false})}}, nil, nil); got["postgres-down:risdb"].Severity != Critical || got["postgres-down:risdb"].Hold != time.Minute || len(got) != 1 {
		t.Errorf("down = %+v", got)
	}
	busy := agentapi.Postgres{Up: true, MaxConnections: 100, Connections: map[string]int{"active": 50, "idle": 30}}
	if c := eval(t, Input{Hosts: []collect.HostState{dbHost(busy)}}, nil, nil)["postgres-connections:risdb"]; c.Title != "risdb: 80 of 100 PostgreSQL connections are in use" {
		t.Errorf("80%% = %+v", c)
	}
	busy.Connections = map[string]int{"active": 79}
	if len(eval(t, Input{Hosts: []collect.HostState{dbHost(busy)}}, nil, nil)) != 0 {
		t.Error("79 of 100 is below 80%")
	}
	long := agentapi.Postgres{Up: true, MaxConnections: 100, LongestXact: &agentapi.PGActivity{DurationSec: 15 * 60, Database: "afraz", Query: "SELECT secret"}}
	c := eval(t, Input{Hosts: []collect.HostState{dbHost(long)}}, nil, nil)["postgres-transaction:risdb"]
	if c.Title != "risdb: a PostgreSQL transaction has been open for 15 min (database afraz)" || strings.Contains(c.Title, "secret") {
		t.Errorf("long transaction = %+v", c)
	}
	long.LongestXact.DurationSec = 14*60 + 59
	if len(eval(t, Input{Hosts: []collect.HostState{dbHost(long)}}, nil, nil)) != 0 {
		t.Error("just under 15 minutes must not fire")
	}
	h := dbHost(agentapi.Postgres{Up: false})
	h.PostgresAt = t0.Add(-5 * time.Minute)
	if len(eval(t, Input{Hosts: []collect.HostState{h}}, nil, nil)) != 0 {
		t.Error("statistics that stopped arriving must not fire a stale 'down'")
	}
}

func svc(name, active, result string, finished time.Time) agentapi.Unit {
	return agentapi.Unit{Name: name, Kind: "service", Active: active, Result: result, FinishedAt: finished}
}

func TestBackupRules(t *testing.T) {
	ok := agentapi.Postgres{Up: true}
	units := []agentapi.Unit{
		svc("afraz-backup-full.service", "inactive", "success", t0.Add(-5*time.Hour)),
		svc("afraz-backup-diff.service", "inactive", "exit-code", t0.Add(-time.Hour)),
		svc("afraz-pgbackrest-verify.service", "activating", "success", time.Time{}),
		svc("postgresql@16-main.service", "failed", "exit-code", time.Time{}), // not a backup unit
	}
	got := eval(t, Input{Hosts: []collect.HostState{dbHost(ok, units...)}}, nil, nil)
	c := got["backup-failed:risdb:afraz-backup-diff.service"]
	if c.Severity != Critical || c.Title != "risdb: backup afraz-backup-diff failed (exit-code)" || c.Link != "/database" {
		t.Errorf("failed = %+v", c)
	}
	if len(got) != 1 {
		t.Errorf("only the failed backup fires: %+v", got)
	}

	old := []agentapi.Unit{svc("afraz-backup-full.service", "inactive", "success", t0.Add(-27*time.Hour))}
	c = eval(t, Input{Hosts: []collect.HostState{dbHost(ok, old...)}}, nil, nil)["backup-stale:risdb"]
	if c.Title != "risdb: no successful backup in 27 h" {
		t.Errorf("stale = %+v", c)
	}
	exact := []agentapi.Unit{svc("afraz-backup-full.service", "inactive", "success", t0.Add(-26*time.Hour))}
	if got := eval(t, Input{Hosts: []collect.HostState{dbHost(ok, exact...)}}, nil, nil); len(got) != 0 {
		t.Errorf("26 h exactly is fine: %+v", got)
	}
	// Only when backup units exist: none, or an unknown age after a reboot, is quiet.
	if got := eval(t, Input{Hosts: []collect.HostState{dbHost(ok)}}, nil, nil); len(got) != 0 {
		t.Errorf("no backup units: %+v", got)
	}
	unknown := []agentapi.Unit{svc("afraz-backup-full.service", "inactive", "success", time.Time{})}
	if got := eval(t, Input{Hosts: []collect.HostState{dbHost(ok, unknown...)}}, nil, nil); len(got) != 0 {
		t.Errorf("unknown age: %+v", got)
	}
}

func TestErrorBurst(t *testing.T) {
	ev := NewEvaluator()
	g := GroupInfo{ID: 12, Title: "KeyError: 'org_unit' (apps.cartable.selectors:scope_for)", Project: "afraz-prod", Service: "web"}
	for i := 0; i < 19; i++ {
		ev.RecordError(g, t0.Add(time.Duration(i)*time.Second))
	}
	if got := eval(t, Input{Now: t0.Add(30 * time.Second)}, nil, ev); len(got) != 0 {
		t.Fatalf("19 in 5 min: %+v", got)
	}
	ev.RecordError(g, t0.Add(20*time.Second))
	c := eval(t, Input{Now: t0.Add(30 * time.Second)}, nil, ev)["error-burst:12"]
	if c.Link != "/errors/12" || c.Severity != Warning || !strings.Contains(c.Title, "Afraz · web: KeyError") || !strings.Contains(c.Title, "20 times in 5 min") {
		t.Errorf("burst = %+v", c)
	}
	if got := eval(t, Input{Now: t0.Add(6 * time.Minute)}, nil, ev); len(got) != 0 {
		t.Errorf("a burst that is over must clear: %+v", got)
	}
	// The memory of one noisy group is bounded.
	for i := 0; i < 10000; i++ {
		ev.RecordError(g, t0.Add(10*time.Minute))
	}
	if n := len(ev.bursts[12].times); n > 4*20+16 {
		t.Errorf("kept %d timestamps", n)
	}
}

func TestThresholdsValidate(t *testing.T) {
	if err := DefaultThresholds().Validate(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	cases := map[string]func(*Thresholds){
		"diskPercent":      func(t *Thresholds) { t.DiskPercent = 100 },
		"restartCount":     func(t *Thresholds) { t.RestartCount = 1 },
		"loadFactor":       func(t *Thresholds) { t.LoadFactor = 0 },
		"repeatHours":      func(t *Thresholds) { t.RepeatHours = 0 },
		"certDays":         func(t *Thresholds) { t.CertDays = 0 },
		"ignoreServices":   func(t *Thresholds) { t.IgnoreServices = []string{"nosep"} },
		"ignoreServicesWS": func(t *Thresholds) { t.IgnoreServices = []string{"a b/c"} },
	}
	for name, mutate := range cases {
		th := DefaultThresholds()
		mutate(&th)
		if err := th.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
