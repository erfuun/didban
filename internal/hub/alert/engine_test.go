package alert

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/collect"
	"didban/internal/hub/store"
)

type fakeNotifier struct {
	mu   sync.Mutex
	sent []string
	err  error
}

func (f *fakeNotifier) Send(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, text)
	return nil
}

func (f *fakeNotifier) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.sent) }
func (f *fakeNotifier) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		return ""
	}
	return f.sent[len(f.sent)-1]
}

type fx struct {
	t     *testing.T
	st    *store.Store
	path  string
	notif *fakeNotifier
	eng   *Engine
	now   time.Time
	ctx   context.Context
}

func newFx(t *testing.T) *fx {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &fx{t: t, st: st, path: path, notif: &fakeNotifier{}, now: t0, ctx: context.Background()}
	f.eng = f.newEngine(st)
	return f
}

func (f *fx) newEngine(st *store.Store) *Engine {
	return &Engine{
		Store: st, Notify: f.notif, Eval: NewEvaluator(), Now: func() time.Time { return f.now },
		BaseURL: "https://hub.example:8443",
	}
}

// tick advances the clock by d and evaluates hosts.
func (f *fx) tick(d time.Duration, hosts ...collect.HostState) {
	f.t.Helper()
	f.now = f.now.Add(d)
	f.eng.Tick(f.ctx, Input{Now: f.now, Hosts: hosts, AppLabel: label})
}

// down is a host whose web container is not running.
func down() collect.HostState {
	return up("risweb", snapOf(ctr("afraz-prod", "web", "exited")))
}

func healthy() collect.HostState { return up("risweb", snapOf(ctr("afraz-prod", "web", "running"))) }

func TestFiresAfterItHeldThenStaysQuietThenRecoversOnce(t *testing.T) {
	f := newFx(t)
	f.tick(0, down())
	if f.notif.count() != 0 {
		t.Fatal("a condition must hold for a minute before it fires")
	}
	f.tick(30*time.Second, down())
	if f.notif.count() != 0 {
		t.Fatal("30 s is not a minute")
	}
	f.tick(30*time.Second, down())
	if f.notif.count() != 1 {
		t.Fatalf("messages = %d, want 1", f.notif.count())
	}
	msg := f.notif.last()
	for _, want := range []string{"🔴", "1 alert firing", `<a href="https://hub.example:8443/apps/afraz-prod/web">Afraz · web is not running (exited)</a>`} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	// Ticking on while it still fires says nothing more.
	for i := 0; i < 20; i++ {
		f.tick(15*time.Second, down())
	}
	if f.notif.count() != 1 {
		t.Errorf("a still-firing alert must not repeat before 2 h: %d messages", f.notif.count())
	}
	f.tick(15*time.Second, healthy())
	if f.notif.count() != 2 || !strings.Contains(f.notif.last(), "✅") || !strings.Contains(f.notif.last(), "Recovered") {
		t.Fatalf("recovery: %d messages, last %q", f.notif.count(), f.notif.last())
	}
	f.tick(15*time.Second, healthy())
	if f.notif.count() != 2 {
		t.Error("the recovery is sent once")
	}
	if len(f.eng.Snapshot(f.ctx)) != 0 {
		t.Error("nothing is firing after recovery")
	}
}

func TestRepeatsAStillFiringAlertAtMostEveryTwoHours(t *testing.T) {
	f := newFx(t)
	f.tick(0, down())
	f.tick(time.Minute, down())
	if f.notif.count() != 1 {
		t.Fatal("setup")
	}
	f.tick(time.Hour+59*time.Minute, down())
	if f.notif.count() != 1 {
		t.Errorf("1 h 59 min: %d messages", f.notif.count())
	}
	f.tick(2*time.Minute, down())
	if f.notif.count() != 2 || !strings.Contains(f.notif.last(), "Still firing") {
		t.Errorf("2 h: %d messages, %q", f.notif.count(), f.notif.last())
	}
	f.tick(time.Minute, down())
	if f.notif.count() != 2 {
		t.Error("the reminder clock restarts from the reminder")
	}
}

func TestSimultaneousAlertsShareOneMessage(t *testing.T) {
	f := newFx(t)
	s := snapOf(ctr("afraz-prod", "web", "exited"), ctr("afraz-prod", "celery", "exited"), ctr("scholaratlas-prod", "worker", "exited"))
	h := up("risweb", s)
	f.tick(0, h)
	f.tick(time.Minute, h)
	if f.notif.count() != 1 {
		t.Fatalf("messages = %d, want one for all of them", f.notif.count())
	}
	if m := f.notif.last(); !strings.Contains(m, "3 alerts firing") || strings.Count(m, "• ") != 3 {
		t.Errorf("message:\n%s", m)
	}
}

func TestAlertThatNeverHeldIsNeverAnnounced(t *testing.T) {
	f := newFx(t)
	f.tick(0, down())
	f.tick(30*time.Second, healthy()) // gone before a minute
	f.tick(time.Minute, healthy())
	if f.notif.count() != 0 || len(f.eng.Snapshot(f.ctx)) != 0 {
		t.Errorf("a blip is silent: %d messages", f.notif.count())
	}
	// Pending is measured from the first look, so a return starts over.
	f.tick(0, down())
	f.tick(50*time.Second, down())
	if f.notif.count() != 0 {
		t.Error("the earlier blip must not count towards the hold")
	}
}

func TestNoRecoveryForAnAlertNobodyHeardAbout(t *testing.T) {
	f := newFx(t)
	f.notif.err = ErrNotConfigured
	f.tick(0, down())
	f.tick(time.Minute, down())
	f.tick(time.Minute, healthy())
	f.notif.err = nil
	f.tick(time.Minute, healthy())
	if f.notif.count() != 0 {
		t.Errorf("a firing that was never announced has no recovery: %q", f.notif.last())
	}
}

func TestNotConfiguredKeepsAlertsUntilTelegramIsSetUp(t *testing.T) {
	f := newFx(t)
	f.notif.err = ErrNotConfigured
	f.tick(0, down())
	f.tick(time.Minute, down())
	f.tick(time.Hour, down())
	if f.notif.count() != 0 {
		t.Fatal("setup")
	}
	f.notif.err = nil
	f.tick(15*time.Second, down())
	if f.notif.count() != 1 || !strings.Contains(f.notif.last(), "not running") {
		t.Errorf("once configured it says what is wrong now: %d messages", f.notif.count())
	}
}

func TestFailedSendIsRetriedWithBackoffAndNothingIsLost(t *testing.T) {
	f := newFx(t)
	f.notif.err = errors.New("timed out")
	f.tick(0, down())
	f.tick(time.Minute, down()) // fires; the send fails
	if f.notif.count() != 0 {
		t.Fatal("setup")
	}
	if rows, _ := f.st.ListAlertStates(f.ctx); len(rows) != 1 || !rows[0].NotifiedAt.IsZero() {
		t.Errorf("a failed send must not mark the alert as announced: %+v", rows)
	}
	f.notif.err = nil
	f.tick(30*time.Second, down()) // inside the one-minute backoff
	if f.notif.count() != 0 {
		t.Error("the backoff must hold the retry back")
	}
	f.tick(31*time.Second, down())
	if f.notif.count() != 1 {
		t.Errorf("after the backoff it is sent: %d", f.notif.count())
	}
}

func TestBackoffGrowsAndIsCapped(t *testing.T) {
	f := newFx(t)
	f.notif.err = errors.New("down")
	f.tick(0, down())
	f.tick(time.Minute, down())
	var gaps []time.Duration
	for i := 0; i < 7; i++ {
		before := f.eng.nextSend
		gaps = append(gaps, before.Sub(f.now))
		f.now = f.eng.nextSend
		f.tick(0, down())
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for i := range want {
		if gaps[i] != want[i] {
			t.Errorf("gap %d = %v, want %v (all %v)", i, gaps[i], want[i], gaps)
		}
	}
}

func TestRecoveryIsNotLostWhenTheSendFails(t *testing.T) {
	f := newFx(t)
	f.tick(0, down())
	f.tick(time.Minute, down())
	f.notif.err = errors.New("down")
	f.tick(time.Minute, healthy()) // recovers, but the message cannot go out
	if rows, _ := f.st.ListAlertStates(f.ctx); len(rows) != 1 || rows[0].ResolvedAt.IsZero() {
		t.Fatalf("the resolved alert must wait for its message: %+v", rows)
	}
	if len(f.eng.Snapshot(f.ctx)) != 0 {
		t.Error("but it is no longer shown as firing")
	}
	f.notif.err = nil
	f.tick(11*time.Minute, healthy())
	if f.notif.count() != 2 || !strings.Contains(f.notif.last(), "Recovered") {
		t.Errorf("recovery after the outage: %d messages", f.notif.count())
	}
	if rows, _ := f.st.ListAlertStates(f.ctx); len(rows) != 0 {
		t.Errorf("sent, so gone: %+v", rows)
	}
}

func TestRestartDoesNotAnnounceTwiceAndStillRecovers(t *testing.T) {
	f := newFx(t)
	f.tick(0, down())
	f.tick(time.Minute, down())
	if f.notif.count() != 1 {
		t.Fatal("setup")
	}
	// A new hub process, same database.
	st2, err := store.Open(f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	f.eng = f.newEngine(st2)
	f.tick(15*time.Second, down())
	f.tick(15*time.Second, down())
	if f.notif.count() != 1 {
		t.Errorf("a restart must not announce the alert again: %d messages", f.notif.count())
	}
	if got := f.eng.Snapshot(f.ctx); len(got) != 1 || got[0].NotifiedAt.IsZero() {
		t.Errorf("firing after restart = %+v", got)
	}
	f.tick(15*time.Second, healthy())
	if f.notif.count() != 2 || !strings.Contains(f.notif.last(), "Recovered") {
		t.Errorf("it must still recover: %d messages", f.notif.count())
	}
}

func TestTitleChangesDoNotAnnounceAgain(t *testing.T) {
	f := newFx(t)
	disk := func(pct uint64) collect.HostState {
		s := snapOf()
		s.Host.Disks = []agentapi.Disk{{Mount: "/", Total: 100, Used: pct}}
		return up("risweb", s)
	}
	f.tick(0, disk(90))
	if f.notif.count() != 1 {
		t.Fatal("setup")
	}
	f.tick(time.Minute, disk(91))
	f.tick(time.Minute, disk(93))
	if f.notif.count() != 1 {
		t.Error("91% then 93% is the same alert")
	}
	if got := f.eng.Snapshot(f.ctx); len(got) != 1 || !strings.Contains(got[0].Title, "93%") {
		t.Errorf("the page shows the current figure: %+v", got)
	}
}

func TestHistoryRecordsFiringAndResolution(t *testing.T) {
	f := newFx(t)
	f.tick(0, down())
	f.tick(time.Minute, down())
	f.tick(10*time.Minute, healthy())
	recs, err := f.st.ListAlertRecords(f.ctx, 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("history = %+v, %v", recs, err)
	}
	r := recs[0]
	if r.Rule != RuleServiceDown || r.Event || !r.FiredAt.Equal(t0.Add(time.Minute)) || !r.ResolvedAt.Equal(t0.Add(11*time.Minute)) {
		t.Errorf("record = %+v", r)
	}
}

func TestRuleMuteSilencesMessagesNotDetection(t *testing.T) {
	f := newFx(t)
	if err := f.st.SaveMute(f.ctx, store.Mute{Kind: store.MuteRule, Target: RuleServiceDown, Until: t0.Add(time.Hour), CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	f.tick(0, down())
	f.tick(time.Minute, down())
	if f.notif.count() != 0 {
		t.Fatal("a muted rule sends nothing")
	}
	if got := f.eng.Snapshot(f.ctx); len(got) != 1 || !got[0].Muted {
		t.Errorf("it still shows as firing, muted: %+v", got)
	}
	// When the mute ends, a still-firing alert is announced.
	f.tick(time.Hour, down())
	if f.notif.count() != 1 {
		t.Errorf("after the mute: %d messages", f.notif.count())
	}
}

func TestMuteUntilResolvedSilencesTheRecoveryAndEndsThere(t *testing.T) {
	f := newFx(t)
	f.tick(0, down())
	f.tick(time.Minute, down())
	key := "service-down:risweb:afraz-prod-web-1"
	if err := f.st.SaveMute(f.ctx, store.Mute{Kind: store.MuteAlert, Target: key, UntilResolved: true, CreatedAt: f.now}); err != nil {
		t.Fatal(err)
	}
	f.tick(3*time.Hour, down()) // would repeat, but is muted
	if f.notif.count() != 1 {
		t.Errorf("muted: %d messages", f.notif.count())
	}
	f.tick(time.Minute, healthy())
	f.tick(time.Minute, healthy())
	if f.notif.count() != 1 {
		t.Errorf("muted until resolved: the recovery is silent too (%d messages)", f.notif.count())
	}
	if ms, _ := f.st.ListMutes(f.ctx, f.now); len(ms) != 0 {
		t.Errorf("the mute ends when the alert does: %+v", ms)
	}
	// So the next time it fires, it is announced.
	f.tick(0, down())
	f.tick(time.Minute, down())
	if f.notif.count() != 2 {
		t.Errorf("a new firing after the mute: %d messages", f.notif.count())
	}
}

func TestNewErrorIsAnnouncedOnceAndRecorded(t *testing.T) {
	f := newFx(t)
	f.eng.Event(f.ctx, Event{Key: "new-error:12", Rule: RuleNewError, Severity: Warning,
		Title: "Afraz · web: KeyError: 'org_unit'", Link: "/errors/12"})
	f.tick(15*time.Second, healthy())
	if f.notif.count() != 1 {
		t.Fatalf("messages = %d", f.notif.count())
	}
	m := f.notif.last()
	if !strings.Contains(m, "🆕") || !strings.Contains(m, `href="https://hub.example:8443/errors/12"`) || !strings.Contains(m, "KeyError: &#39;org_unit&#39;") && !strings.Contains(m, "KeyError: 'org_unit'") {
		t.Errorf("message:\n%s", m)
	}
	f.tick(15*time.Second, healthy())
	if f.notif.count() != 1 {
		t.Error("an event is announced once")
	}
	recs, _ := f.st.ListAlertRecords(f.ctx, 5)
	if len(recs) != 1 || !recs[0].Event || recs[0].Rule != RuleNewError {
		t.Errorf("history = %+v", recs)
	}
}

func TestMutedRuleDropsItsEventsAndEventsShareAMessage(t *testing.T) {
	f := newFx(t)
	if err := f.st.SaveMute(f.ctx, store.Mute{Kind: store.MuteRule, Target: RuleNewError, Until: t0.Add(time.Hour), CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	f.eng.Event(f.ctx, Event{Key: "new-error:1", Rule: RuleNewError, Title: "x", Link: "/errors/1"})
	f.tick(15*time.Second, healthy())
	f.tick(2*time.Hour, healthy())
	if f.notif.count() != 0 {
		t.Errorf("a muted rule's events are dropped, not held back: %d messages", f.notif.count())
	}

	f2 := newFx(t)
	f2.eng.Event(f2.ctx, Event{Key: "new-error:1", Rule: RuleNewError, Title: "first", Link: "/errors/1"})
	f2.eng.Event(f2.ctx, Event{Key: "new-error:2", Rule: RuleNewError, Title: "second", Link: "/errors/2"})
	f2.tick(0, down())
	f2.tick(time.Minute, down())
	if f2.notif.count() != 2 {
		t.Fatalf("expected the events, then the alert: %d", f2.notif.count())
	}
}

func TestEventQueueIsBounded(t *testing.T) {
	f := newFx(t)
	f.notif.err = errors.New("down")
	for i := 0; i < 200; i++ {
		f.eng.Event(f.ctx, Event{Key: "e", Rule: RuleNewError, Title: "t"})
	}
	if n := len(f.eng.events); n != maxQueuedEvents {
		t.Errorf("queued %d events", n)
	}
}

func TestAgentLostSuppressesTheRestAndRecovers(t *testing.T) {
	f := newFx(t)
	gone := collect.HostState{Name: "risdb", Reachable: false, LastSeen: f.now.Add(-time.Hour), Snapshot: snapOf(ctr("x-prod", "db", "exited"))}
	f.tick(0, gone)
	if f.notif.count() != 1 {
		t.Fatalf("silent for an hour fires at once: %d", f.notif.count())
	}
	if m := f.notif.last(); !strings.Contains(m, "risdb: the agent is not reachable") || strings.Contains(m, "not running") {
		t.Errorf("only the agent alert, not what its stale data says:\n%s", m)
	}
	back := up("risdb", snapOf())
	back.LastSeen = f.now
	f.tick(15*time.Second, back)
	if !strings.Contains(f.notif.last(), "Recovered") {
		t.Errorf("last = %q", f.notif.last())
	}
}

func TestHeartbeatText(t *testing.T) {
	f := newFx(t)
	db := dbHost(agentapi.Postgres{Up: true}, svc("afraz-backup-full.service", "inactive", "success", f.now.Add(-5*time.Hour)))
	in := Input{Now: f.now, Hosts: []collect.HostState{healthy(), db}, AppLabel: label}
	text := f.eng.HeartbeatText(f.ctx, in, HeartbeatExtra{NewErrors24h: 3})
	for _, want := range []string{"🟢", "Didban daily summary", "Hosts: 2 of 2 reporting", "Services: 1 of 1 running", "Alerts: none firing", "Backups: risdb: last success 5 h ago", "Errors: 3 new in the last 24 h"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary lacks %q:\n%s", want, text)
		}
	}

	noBackups := dbHost(agentapi.Postgres{Up: true})
	in.Hosts = []collect.HostState{healthy(), noBackups}
	text = f.eng.HeartbeatText(f.ctx, in, HeartbeatExtra{})
	if !strings.Contains(text, "🟠") || !strings.Contains(text, "Backups: risdb: No backups configured") {
		t.Errorf("no backup units is flagged:\n%s", text)
	}

	f.tick(0, down())
	f.tick(time.Minute, down())
	text = f.eng.HeartbeatText(f.ctx, Input{Now: f.now, Hosts: []collect.HostState{down()}, AppLabel: label}, HeartbeatExtra{})
	if !strings.Contains(text, "🔴") || !strings.Contains(text, "Alerts: 1 firing") || !strings.Contains(text, "Afraz · web is not running") {
		t.Errorf("firing alerts are listed:\n%s", text)
	}
	// A host without a database has no backups line.
	if text := f.eng.HeartbeatText(f.ctx, Input{Now: f.now, Hosts: []collect.HostState{healthy()}}, HeartbeatExtra{}); strings.Contains(text, "Backups") {
		t.Errorf("web host:\n%s", text)
	}
}

func TestHeartbeatDue(t *testing.T) {
	tehran, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t.Skip("no tz database")
	}
	at := 8 * time.Hour
	day := func(h, m int) time.Time { return time.Date(2026, 12, 2, h, m, 0, 0, tehran) }
	cases := []struct {
		name string
		now  time.Time
		last string
		due  bool
	}{
		{"before 08:00", day(7, 59), "", false},
		{"at 08:00", day(8, 0), "", true},
		{"within the window", day(9, 59), "", true},
		{"after the window", day(10, 0), "", false},
		{"already sent today", day(8, 30), "2026-12-02", false},
		{"sent yesterday", day(8, 30), "2026-12-01", true},
	}
	for _, c := range cases {
		if due, today := HeartbeatDue(c.now.UTC(), at, tehran, c.last); due != c.due || today != "2026-12-02" {
			t.Errorf("%s: due %v (today %s), want %v", c.name, due, today, c.due)
		}
	}
}

type memSettings struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memSettings) GetSetting(_ context.Context, k string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	if !ok {
		return "", store.ErrNotFound
	}
	return v, nil
}

func (s *memSettings) SetSetting(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

func TestRunHeartbeatSendsOncePerDay(t *testing.T) {
	f := newFx(t)
	f.now = time.Date(2026, 12, 2, 8, 5, 0, 0, time.UTC)
	settings := &memSettings{m: map[string]string{}}
	ctx, cancel := context.WithCancel(context.Background())
	build := func(context.Context) (Input, HeartbeatExtra) { return Input{Now: f.now}, HeartbeatExtra{} }

	done := make(chan struct{})
	go func() { f.eng.RunHeartbeat(ctx, settings, 8*time.Hour, time.UTC, build); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for f.notif.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if f.notif.count() != 1 || settings.m[heartbeatSetting] != "2026-12-02" {
		t.Fatalf("sent %d, remembered %q", f.notif.count(), settings.m[heartbeatSetting])
	}

	// A restart on the same day must not send a second summary.
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() { f.eng.RunHeartbeat(ctx2, settings, 8*time.Hour, time.UTC, build); close(done2) }()
	time.Sleep(150 * time.Millisecond)
	cancel2()
	<-done2
	if f.notif.count() != 1 {
		t.Errorf("a restart sent another summary: %d", f.notif.count())
	}
}

func TestAlertsThatFireInDifferentTicksAreSeparateMessages(t *testing.T) {
	f := newFx(t)
	s := snapOf()
	s.Host.Disks = []agentapi.Disk{{Mount: "/", Total: 100, Used: 97}} // no hold: fires at once
	s.Containers = []agentapi.Container{ctr("afraz-prod", "web", "exited")}
	h := up("risweb", s)
	f.tick(0, h)
	f.tick(time.Minute, h)
	if f.notif.count() != 2 {
		t.Errorf("the disk alert fires at once and the container a minute later: %d messages", f.notif.count())
	}
}
