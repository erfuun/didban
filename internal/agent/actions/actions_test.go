package actions

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"didban/internal/agentapi"
)

type call struct {
	kind, project, service string
	argv                   []string
}

// fakeBackend records every call. Stream blocks until release is closed.
type fakeBackend struct {
	mu      sync.Mutex
	calls   []call
	started chan struct{}
	release chan struct{}
	text    string
	code    int
	err     error
}

func newFake() *fakeBackend {
	return &fakeBackend{started: make(chan struct{}, 8), release: make(chan struct{})}
}

func (f *fakeBackend) Restart(_ context.Context, project, service string) error {
	f.mu.Lock()
	f.calls = append(f.calls, call{kind: "restart", project: project, service: service})
	f.mu.Unlock()
	return f.err
}

func (f *fakeBackend) Stream(ctx context.Context, project, service string, argv []string, out io.Writer) (int, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{kind: "exec", project: project, service: service, argv: argv})
	f.mu.Unlock()
	_, _ = io.WriteString(out, f.text)
	f.started <- struct{}{}
	select {
	case <-f.release:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return f.code, f.err
}

func waitDone(t *testing.T, r *Runner, run string) agentapi.ActionRun {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, err := r.Get(run)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != agentapi.RunRunning {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return agentapi.ActionRun{}
}

var defs = []Def{
	{ID: "restart-web", Label: "Restart web", Project: "p", Service: "web", Kind: agentapi.ActionRestart},
	{ID: "reindex", Label: "Reindex", Project: "p", Service: "web", Kind: agentapi.ActionExec, Argv: []string{"python", "manage.py", "search_reindex"}},
}

func TestRestartRunsTheCompiledTargetOnly(t *testing.T) {
	f := newFake()
	r := New(context.Background(), defs, f, nil)
	run, err := r.Start("restart-web")
	if err != nil || run.State != agentapi.RunRunning || run.Run == "" {
		t.Fatalf("start = %+v, %v", run, err)
	}
	done := waitDone(t, r, run.Run)
	if done.State != agentapi.RunOK || done.FinishedAt.IsZero() {
		t.Errorf("done = %+v", done)
	}
	if len(f.calls) != 1 || f.calls[0].kind != "restart" || f.calls[0].project != "p" || f.calls[0].service != "web" {
		t.Errorf("calls = %+v", f.calls)
	}
}

func TestExecStreamsOutputWhileRunningAndReportsExit(t *testing.T) {
	f := newFake()
	f.text, f.code = "indexing…\n", 3
	r := New(context.Background(), defs, f, nil)
	run, _ := r.Start("reindex")
	<-f.started
	mid, _ := r.Get(run.Run)
	if mid.State != agentapi.RunRunning || mid.Output != "indexing…\n" {
		t.Errorf("mid = %+v", mid)
	}
	if got := r.List()[1].Running; got != run.Run {
		t.Errorf("Running = %q, want %q", got, run.Run)
	}
	close(f.release)
	done := waitDone(t, r, run.Run)
	if done.State != agentapi.RunFailed || done.ExitCode != 3 {
		t.Errorf("done = %+v", done)
	}
	if !slices.Equal(f.calls[0].argv, []string{"python", "manage.py", "search_reindex"}) {
		t.Errorf("argv = %v", f.calls[0].argv)
	}
	if r.List()[1].Running != "" {
		t.Error("still marked running")
	}
}

func TestOneRunAtATimePerAction(t *testing.T) {
	f := newFake()
	r := New(context.Background(), defs, f, nil)
	first, _ := r.Start("reindex")
	<-f.started
	if _, err := r.Start("reindex"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start err = %v", err)
	}
	// Another action is independent.
	if _, err := r.Start("restart-web"); err != nil {
		t.Errorf("other action: %v", err)
	}
	close(f.release)
	waitDone(t, r, first.Run)
	if _, err := r.Start("reindex"); err != nil {
		t.Errorf("start after finish: %v", err)
	}
}

func TestUnknownActionAndRun(t *testing.T) {
	r := New(context.Background(), defs, newFake(), nil)
	for _, id := range []string{"", "nope", "p/web", "restart-web --all", "REINDEX"} {
		if _, err := r.Start(id); !errors.Is(err, ErrUnknown) {
			t.Errorf("Start(%q) = %v", id, err)
		}
	}
	if _, err := r.Get("nope"); !errors.Is(err, ErrNoRun) {
		t.Errorf("Get = %v", err)
	}
}

func TestBackendErrorFailsTheRun(t *testing.T) {
	f := newFake()
	f.err = errors.New("no container for p/web")
	r := New(context.Background(), defs, f, nil)
	run, _ := r.Start("restart-web")
	done := waitDone(t, r, run.Run)
	if done.State != agentapi.RunFailed || done.Error != "no container for p/web" {
		t.Errorf("done = %+v", done)
	}
}

func TestTimeoutIsReported(t *testing.T) {
	f := newFake()
	d := []Def{{ID: "slow", Label: "Slow", Project: "p", Service: "s", Kind: agentapi.ActionExec, Argv: []string{"x"}, Timeout: 50 * time.Millisecond}}
	r := New(context.Background(), d, f, nil)
	run, _ := r.Start("slow")
	done := waitDone(t, r, run.Run)
	if done.State != agentapi.RunFailed || !strings.HasPrefix(done.Error, "timed out after") {
		t.Errorf("done = %+v", done)
	}
}

func TestOutputIsCapped(t *testing.T) {
	f := newFake()
	f.text = strings.Repeat("x", agentapi.MaxRunOutput+500)
	r := New(context.Background(), defs, f, nil)
	run, _ := r.Start("reindex")
	<-f.started
	close(f.release)
	done := waitDone(t, r, run.Run)
	if !strings.HasSuffix(done.Output, outputMarker) || len(done.Output) != agentapi.MaxRunOutput+len(outputMarker) {
		t.Errorf("output len %d", len(done.Output))
	}
}

func TestOldRunsAreForgotten(t *testing.T) {
	f := newFake()
	r := New(context.Background(), defs, f, nil)
	var first string
	for i := range keepRuns + 5 {
		run, err := r.Start("restart-web")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = run.Run
		}
		waitDone(t, r, run.Run)
	}
	if _, err := r.Get(first); !errors.Is(err, ErrNoRun) {
		t.Errorf("oldest run still known: %v", err)
	}
	if len(r.runs) > keepRuns+1 {
		t.Errorf("%d runs kept", len(r.runs))
	}
}

// The catalog is the whole attack surface: pin its shape.
func TestCatalogIsFixedAndWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range Catalog() {
		if seen[d.ID] {
			t.Errorf("duplicate id %s", d.ID)
		}
		seen[d.ID] = true
		if d.Project == "" || d.Service == "" || d.Label == "" {
			t.Errorf("%s is incomplete: %+v", d.ID, d)
		}
		switch d.Kind {
		case agentapi.ActionRestart:
			if len(d.Argv) != 0 {
				t.Errorf("%s: restart with argv", d.ID)
			}
		case agentapi.ActionExec:
			if len(d.Argv) == 0 {
				t.Errorf("%s: exec without argv", d.ID)
			}
		default:
			t.Errorf("%s: kind %q", d.ID, d.Kind)
		}
	}
	for _, id := range []string{"afraz-restart-web", "afraz-search-reindex", "afraz-sync-scholaratlas-isi", "scholaratlas-restart-worker-jcr"} {
		if !seen[id] {
			t.Errorf("missing %s", id)
		}
	}
}

func TestConfirmNamesWhatRuns(t *testing.T) {
	r := New(context.Background(), defs, newFake(), nil)
	l := r.List()
	if !strings.Contains(l[0].Confirm, "Restart p/web") {
		t.Errorf("confirm = %q", l[0].Confirm)
	}
	if !strings.Contains(l[1].Confirm, "python manage.py search_reindex") || !strings.Contains(l[1].Confirm, "p/web") {
		t.Errorf("confirm = %q", l[1].Confirm)
	}
}
