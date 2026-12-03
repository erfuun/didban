package actions

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/alert"
	"didban/internal/hub/store"
)

type fakeAgent struct {
	mu       sync.Mutex
	list     []agentapi.Action
	listErr  error
	startErr error
	started  []string
	run      agentapi.ActionRun
	runErr   error
}

func (f *fakeAgent) Actions(context.Context) ([]agentapi.Action, error) { return f.list, f.listErr }

func (f *fakeAgent) StartAction(_ context.Context, id string) (agentapi.ActionRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, id)
	if f.startErr != nil {
		return agentapi.ActionRun{}, f.startErr
	}
	return agentapi.ActionRun{Run: "agent-run-1", Action: id, State: agentapi.RunRunning}, nil
}

func (f *fakeAgent) ActionRun(context.Context, string) (agentapi.ActionRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.run, f.runErr
}

func (f *fakeAgent) set(r agentapi.ActionRun, err error) {
	f.mu.Lock()
	f.run, f.runErr = r, err
	f.mu.Unlock()
}

type memStore struct {
	mu   sync.Mutex
	rows map[int64]store.ActionRun
	next int64
}

func newMem() *memStore { return &memStore{rows: map[int64]store.ActionRun{}} }

func (m *memStore) CreateActionRun(_ context.Context, r store.ActionRun) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	r.ID, r.State = m.next, store.RunRunning // the real store starts every run as running
	m.rows[r.ID] = r
	return r.ID, nil
}

func (m *memStore) UpdateActionRun(_ context.Context, r store.ActionRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[r.ID] = r
	return nil
}

func (m *memStore) GetActionRun(_ context.Context, id int64) (store.ActionRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return store.ActionRun{}, store.ErrNotFound
	}
	return r, nil
}

func (m *memStore) ListActionRuns(context.Context, int) ([]store.ActionRun, error) { return nil, nil }

func (m *memStore) OpenActionRuns(context.Context) ([]store.ActionRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.ActionRun
	for _, r := range m.rows {
		if r.State == store.RunRunning {
			out = append(out, r)
		}
	}
	return out, nil
}

type notes struct {
	mu   sync.Mutex
	sent []string
	err  error
}

func (n *notes) Send(_ context.Context, text string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.err != nil {
		return n.err
	}
	n.sent = append(n.sent, text)
	return nil
}

func (n *notes) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.sent...)
}

var restartWeb = agentapi.Action{ID: "afraz-restart-web", Label: "Restart web", Project: "afraz-prod", Service: "web", Kind: agentapi.ActionRestart, Confirm: "Restart afraz-prod/web."}

func setup(t *testing.T, a *fakeAgent) (*Service, *memStore, *notes) {
	t.Helper()
	st, n := newMem(), &notes{}
	s := &Service{
		Agents: map[string]Agent{"risweb": a}, Store: st, Notify: n, BaseURL: "https://didban.example/",
		FollowEvery: 5 * time.Millisecond, LostAfter: 80 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); s.Wait() })
	if err := s.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	return s, st, n
}

func waitState(t *testing.T, st *memStore, id int64, want string) store.ActionRun {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if r, _ := st.GetActionRun(context.Background(), id); r.State == want {
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	r, _ := st.GetActionRun(context.Background(), id)
	t.Fatalf("run state = %q, want %q", r.State, want)
	return r
}

func TestStartRecordsWhoAndWhatThenFollowsToTheEndAndAnnounces(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	s, st, n := setup(t, a)
	r, err := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if r.Actor != "admin" || r.Host != "risweb" || r.Label != "Restart web" || r.Project != "afraz-prod" || r.AgentRun != "agent-run-1" || r.State != store.RunRunning {
		t.Errorf("recorded = %+v", r)
	}
	a.set(agentapi.ActionRun{State: agentapi.RunRunning, Output: "stopping…"}, nil)
	waitFor(t, func() bool { got, _ := st.GetActionRun(context.Background(), r.ID); return got.Output == "stopping…" })
	a.set(agentapi.ActionRun{State: agentapi.RunOK, Output: "done"}, nil)
	done := waitState(t, st, r.ID, store.RunOK)
	if done.Output != "done" || done.FinishedAt.IsZero() {
		t.Errorf("done = %+v", done)
	}
	waitFor(t, func() bool { return len(n.all()) == 1 })
	msg := n.all()[0]
	for _, want := range []string{"Restarted afraz-prod/web", "(by admin)", `href="https://didban.example/actions/1"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "stopping") || strings.Contains(msg, "done\n") {
		t.Errorf("message carries output: %q", msg)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func TestFailedRunIsRecordedAndAnnounced(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	s, st, n := setup(t, a)
	a.set(agentapi.ActionRun{State: agentapi.RunFailed, ExitCode: 4, Error: "no container for afraz-prod/web", Output: "x"}, nil)
	r, _ := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin")
	done := waitState(t, st, r.ID, store.RunFailed)
	if done.ExitCode != 4 || done.Error != "no container for afraz-prod/web" {
		t.Errorf("done = %+v", done)
	}
	waitFor(t, func() bool { return len(n.all()) == 1 })
	if m := n.all()[0]; !strings.Contains(m, "failed") || !strings.Contains(m, "no container for afraz-prod/web") {
		t.Errorf("message = %q", m)
	}
}

func TestStartRefusesWhatTheAgentDoesNotList(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	s, st, _ := setup(t, a)
	for _, id := range []string{"", "rm -rf", "afraz-restart-web ", "AFRAZ-RESTART-WEB"} {
		if _, err := s.Start(context.Background(), "risweb", id, "admin"); !errors.Is(err, ErrUnknown) {
			t.Errorf("Start(%q) = %v", id, err)
		}
	}
	if _, err := s.Start(context.Background(), "nope", "afraz-restart-web", "admin"); !errors.Is(err, ErrUnknownHost) {
		t.Errorf("unknown host = %v", err)
	}
	if len(a.started) != 0 || len(st.rows) != 0 {
		t.Errorf("something started: %v, rows %d", a.started, len(st.rows))
	}
}

func TestStartMapsAgentAnswers(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	s, st, _ := setup(t, a)
	a.startErr = &agentapi.Error{Status: 409, Message: "busy"}
	if _, err := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin"); !errors.Is(err, ErrBusy) {
		t.Errorf("409 = %v", err)
	}
	a.startErr = errors.New("connection refused")
	if _, err := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
	a.startErr, a.listErr = nil, &agentapi.Error{Status: 404, Message: "not found"}
	if _, err := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no actions = %v", err)
	}
	if len(st.rows) != 0 {
		t.Errorf("a refused start left %d audit rows", len(st.rows))
	}
}

func TestRunIsLostWhenTheAgentStaysAwayOrForgetsIt(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	s, st, n := setup(t, a)
	a.set(agentapi.ActionRun{}, errors.New("connection refused"))
	r, _ := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin")
	lost := waitState(t, st, r.ID, store.RunLost)
	if lost.Error == "" || lost.FinishedAt.IsZero() {
		t.Errorf("lost = %+v", lost)
	}
	waitFor(t, func() bool { return len(n.all()) == 1 })
	if !strings.Contains(n.all()[0], "agent was lost") {
		t.Errorf("message = %q", n.all()[0])
	}

	a.set(agentapi.ActionRun{}, &agentapi.Error{Status: 404, Message: "unknown run"})
	r2, _ := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin")
	waitState(t, st, r2.ID, store.RunLost)
}

func TestResumeFollowsRunsLeftOpenByARestart(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	st, n := newMem(), &notes{}
	id, _ := st.CreateActionRun(context.Background(), store.ActionRun{Host: "risweb", ActionID: "afraz-restart-web", Label: "Restart web",
		Project: "afraz-prod", Service: "web", Kind: agentapi.ActionRestart, Actor: "admin", AgentRun: "old", StartedAt: time.Now()})
	a.set(agentapi.ActionRun{State: agentapi.RunOK, Output: "finished while the hub was down"}, nil)
	s := &Service{Agents: map[string]Agent{"risweb": a}, Store: st, Notify: n, FollowEvery: 5 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	if err := s.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	done := waitState(t, st, id, store.RunOK)
	if done.Output != "finished while the hub was down" {
		t.Errorf("done = %+v", done)
	}
}

func TestShutdownLeavesTheRunOpenForResume(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	st := newMem()
	s := &Service{Agents: map[string]Agent{"risweb": a}, Store: st, FollowEvery: 5 * time.Millisecond, LostAfter: time.Hour,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	_ = s.Resume(ctx)
	a.set(agentapi.ActionRun{State: agentapi.RunRunning}, nil)
	r, _ := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin")
	cancel()
	s.Wait()
	if got, _ := st.GetActionRun(context.Background(), r.ID); got.State != store.RunRunning {
		t.Errorf("state after shutdown = %q", got.State)
	}
}

func TestMissingTelegramDoesNotBreakAnything(t *testing.T) {
	a := &fakeAgent{list: []agentapi.Action{restartWeb}}
	s, st, n := setup(t, a)
	n.err = alert.ErrNotConfigured
	a.set(agentapi.ActionRun{State: agentapi.RunOK}, nil)
	r, _ := s.Start(context.Background(), "risweb", "afraz-restart-web", "admin")
	waitState(t, st, r.ID, store.RunOK)
}

func TestCatalog(t *testing.T) {
	up := &fakeAgent{list: []agentapi.Action{restartWeb}}
	none := &fakeAgent{listErr: &agentapi.Error{Status: 404, Message: "not found"}}
	down := &fakeAgent{listErr: errors.New("connection refused")}
	s := &Service{Agents: map[string]Agent{"risweb": up, "risdb": none, "third": down}}
	got := s.Catalog(context.Background(), []string{"risweb", "risdb", "third", "ghost"})
	if len(got) != 4 || !got[0].Available || len(got[0].Actions) != 1 || got[0].Err != nil {
		t.Errorf("risweb = %+v", got[0])
	}
	if got[1].Available || got[1].Err != nil {
		t.Errorf("risdb (no actions) = %+v", got[1])
	}
	if got[2].Available || got[2].Err != nil {
		t.Errorf("third (down, never offered actions) = %+v", got[2])
	}
	// Once a host has offered actions, being down is worth reporting.
	s.Agents["risweb"] = &fakeAgent{listErr: errors.New("connection refused")}
	if again := s.Catalog(context.Background(), []string{"risweb"}); again[0].Err == nil || again[0].Available {
		t.Errorf("risweb (down after offering) = %+v", again[0])
	}
	if got[3].Available || got[3].Err != nil || got[3].Host != "ghost" {
		t.Errorf("ghost = %+v", got[3])
	}
}

func TestMessageEscapesAndSummarisesWithoutOutput(t *testing.T) {
	r := store.ActionRun{ID: 9, Label: "Rebuild <b>search</b>", Project: "afraz-prod", Service: "web", Kind: agentapi.ActionExec,
		Actor: "admin", State: store.RunFailed, ExitCode: 1, Output: "TRACEBACK secret", StartedAt: at0, FinishedAt: at0.Add(5 * time.Second)}
	m := Message(r, "")
	if strings.Contains(m, "<b>search</b>") || strings.Contains(m, "TRACEBACK") || !strings.Contains(m, "exit 1") || strings.Contains(m, "href") {
		t.Errorf("message = %q", m)
	}
}

var at0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
