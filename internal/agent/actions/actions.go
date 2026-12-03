// Package actions holds the named actions of design spec §7.5: a fixed list
// compiled into the risweb agent. An action is an id the hub may start; what
// runs is decided here, and nothing from a request reaches a command.
package actions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"didban/internal/agentapi"
)

// Errors the server maps to status codes.
var (
	ErrUnknown = errors.New("unknown action")
	ErrBusy    = errors.New("the action is already running")
	ErrNoRun   = errors.New("unknown run")
)

// Backend does the work. dockerexec.Runner is the only implementation, and it
// does not exist in a noexec build.
type Backend interface {
	Restart(ctx context.Context, project, service string) error
	Stream(ctx context.Context, project, service string, argv []string, out io.Writer) (int, error)
}

// Def is one compiled-in action.
type Def struct {
	ID      string
	Label   string
	Project string
	Service string
	Kind    string   // agentapi.ActionRestart or agentapi.ActionExec
	Argv    []string // exec only
	Timeout time.Duration
}

func (d Def) command() string {
	if d.Kind == agentapi.ActionExec {
		return strings.Join(d.Argv, " ")
	}
	return ""
}

func (d Def) confirm() string {
	target := d.Project + "/" + d.Service
	if d.Kind == agentapi.ActionExec {
		return fmt.Sprintf("Run %q inside %s.", d.command(), target)
	}
	return fmt.Sprintf("Restart %s. Requests it is serving right now will be interrupted.", target)
}

const (
	restartTimeout = 2 * time.Minute
	execTimeout    = 30 * time.Minute
	keepRuns       = 20
	outputMarker   = "\n[output truncated]"
)

type run struct {
	mu      sync.Mutex
	r       agentapi.ActionRun
	dropped bool
}

// Write keeps the first MaxRunOutput bytes and never fails, so the exec
// stream is always drained.
func (r *run) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if room := agentapi.MaxRunOutput - len(r.r.Output); room > 0 {
		n := min(room, len(p))
		r.r.Output += string(p[:n])
		r.dropped = r.dropped || n < len(p)
	} else if len(p) > 0 {
		r.dropped = true
	}
	return len(p), nil
}

func (r *run) snapshot() agentapi.ActionRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.r
	if r.dropped {
		out.Output += outputMarker
	}
	return out
}

// Runner starts actions, one at a time per action, and remembers the most
// recent runs so the hub can follow one and find it again after its own restart.
type Runner struct {
	defs    []Def
	backend Backend
	base    context.Context
	now     func() time.Time

	mu     sync.Mutex
	active map[string]string // action id -> run id
	runs   map[string]*run
	order  []string // run ids, oldest first
}

// New returns a Runner. Runs end when ctx does. A nil now means time.Now.
func New(ctx context.Context, defs []Def, b Backend, now func() time.Time) *Runner {
	if now == nil {
		now = time.Now
	}
	return &Runner{
		defs: defs, backend: b, base: ctx, now: now,
		active: map[string]string{}, runs: map[string]*run{},
	}
}

// List returns the actions, with the run in progress for each.
func (r *Runner) List() []agentapi.Action {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]agentapi.Action, 0, len(r.defs))
	for _, d := range r.defs {
		out = append(out, agentapi.Action{
			ID: d.ID, Label: d.Label, Project: d.Project, Service: d.Service, Kind: d.Kind,
			Command: d.command(), Confirm: d.confirm(), Running: r.active[d.ID],
		})
	}
	return out
}

// Start begins the action id and returns its run at once.
func (r *Runner) Start(id string) (agentapi.ActionRun, error) {
	i := slices.IndexFunc(r.defs, func(d Def) bool { return d.ID == id })
	if i < 0 {
		return agentapi.ActionRun{}, ErrUnknown
	}
	d := r.defs[i]
	runID, err := newID()
	if err != nil {
		return agentapi.ActionRun{}, err
	}
	rn := &run{r: agentapi.ActionRun{Run: runID, Action: id, State: agentapi.RunRunning, StartedAt: r.now().UTC()}}

	r.mu.Lock()
	if _, busy := r.active[id]; busy {
		r.mu.Unlock()
		return agentapi.ActionRun{}, ErrBusy
	}
	r.active[id] = runID
	r.runs[runID] = rn
	r.order = append(r.order, runID)
	r.trim()
	r.mu.Unlock()

	go r.execute(d, rn)
	return rn.snapshot(), nil
}

func (r *Runner) execute(d Def, rn *run) {
	limit := restartTimeout
	if d.Kind == agentapi.ActionExec {
		limit = execTimeout
	}
	if d.Timeout > 0 {
		limit = d.Timeout
	}
	ctx, cancel := context.WithTimeout(r.base, limit)
	defer cancel()

	var code int
	var err error
	switch d.Kind {
	case agentapi.ActionExec:
		code, err = r.backend.Stream(ctx, d.Project, d.Service, d.Argv, rn)
	default:
		err = r.backend.Restart(ctx, d.Project, d.Service)
	}

	rn.mu.Lock()
	rn.r.FinishedAt = r.now().UTC()
	rn.r.ExitCode = code
	switch {
	case err != nil:
		rn.r.State = agentapi.RunFailed
		rn.r.Error = err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			rn.r.Error = "timed out after " + limit.String()
		}
	case code != 0:
		rn.r.State = agentapi.RunFailed
	default:
		rn.r.State = agentapi.RunOK
	}
	rn.mu.Unlock()

	r.mu.Lock()
	delete(r.active, d.ID)
	r.mu.Unlock()
}

// Get returns a run by id.
func (r *Runner) Get(runID string) (agentapi.ActionRun, error) {
	r.mu.Lock()
	rn, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return agentapi.ActionRun{}, ErrNoRun
	}
	return rn.snapshot(), nil
}

// trim forgets the oldest finished runs beyond keepRuns. The caller holds r.mu.
func (r *Runner) trim() {
	for len(r.order) > keepRuns {
		id := r.order[0]
		if rn := r.runs[id]; rn != nil {
			rn.mu.Lock()
			running := rn.r.State == agentapi.RunRunning
			rn.mu.Unlock()
			if running {
				return
			}
		}
		delete(r.runs, id)
		r.order = r.order[1:]
	}
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
