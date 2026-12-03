// Package actions runs the named actions of design spec §7.5 on behalf of the
// admin. The hub only ever sends an agent an action id; the agent decides what
// runs. This package records every run (who, when, what, how it ended), follows
// it to the end and announces the outcome on Telegram.
package actions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/alert"
	"didban/internal/hub/store"
	"didban/internal/hub/telegram"
)

// Errors the API maps to responses.
var (
	ErrUnknownHost = errors.New("unknown host")
	ErrUnknown     = errors.New("unknown action")
	ErrBusy        = errors.New("the action is already running")
	ErrUnavailable = errors.New("the agent cannot be reached or has no actions")
	errAgentLost   = errors.New("lost contact with the agent while the action was running")
)

// Agent is what the hub needs from one agent's action endpoints.
type Agent interface {
	Actions(ctx context.Context) ([]agentapi.Action, error)
	StartAction(ctx context.Context, id string) (agentapi.ActionRun, error)
	ActionRun(ctx context.Context, run string) (agentapi.ActionRun, error)
}

// Store is the audit persistence.
type Store interface {
	CreateActionRun(ctx context.Context, r store.ActionRun) (int64, error)
	UpdateActionRun(ctx context.Context, r store.ActionRun) error
	GetActionRun(ctx context.Context, id int64) (store.ActionRun, error)
	ListActionRuns(ctx context.Context, limit int) ([]store.ActionRun, error)
	OpenActionRuns(ctx context.Context) ([]store.ActionRun, error)
}

// Notifier sends an HTML message; *settings.Service is one.
type Notifier interface {
	Send(ctx context.Context, htmlText string) error
}

const (
	requestTimeout = 10 * time.Second
	// A run is followed every followEvery; it is given up as lost when the
	// agent has not answered for lostAfter.
	followEvery = time.Second
	lostAfter   = 2 * time.Minute
	notifyTime  = 20 * time.Second
	// Actor is the only user there is.
	Actor = "admin"
)

// Service starts and follows actions.
type Service struct {
	Agents  map[string]Agent
	Store   Store
	Notify  Notifier // may be nil
	BaseURL string   // the hub's public URL, for the link in a message
	Now     func() time.Time
	Log     *slog.Logger

	// FollowEvery and LostAfter override the defaults in tests.
	FollowEvery time.Duration
	LostAfter   time.Duration

	base context.Context
	wg   sync.WaitGroup

	// offered holds the hosts whose agent has listed actions at least once.
	// A host that is down and never did is not reported as unreachable: it
	// may well have no actions, and the Overview already shows it as down.
	offeredMu sync.Mutex
	offered   map[string]bool
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// HostActions is one host's action list as the agent reports it.
type HostActions struct {
	Host    string
	Actions []agentapi.Action
	// Err is set when the host could not be asked; Available is false when it
	// has no actions at all.
	Err       error
	Available bool
}

// Catalog asks every agent for its actions, in parallel, in the order of
// hosts. An agent that has no actions (404) is reported as not available.
func (s *Service) Catalog(ctx context.Context, hosts []string) []HostActions {
	out := make([]HostActions, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		out[i].Host = h
		a, ok := s.Agents[h]
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, requestTimeout)
			defer cancel()
			list, err := a.Actions(cctx)
			var ae *agentapi.Error
			switch {
			case errors.As(err, &ae) && (ae.Status == 404 || ae.Status == 405):
				// The agent is up and does not offer actions.
			case err != nil:
				out[i].Err = err
			default:
				out[i].Actions, out[i].Available = list, len(list) > 0
				if out[i].Available {
					s.offeredMu.Lock()
					if s.offered == nil {
						s.offered = map[string]bool{}
					}
					s.offered[h] = true
					s.offeredMu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	s.offeredMu.Lock()
	defer s.offeredMu.Unlock()
	for i := range out {
		if out[i].Err != nil && !s.offered[out[i].Host] {
			out[i].Err = nil
		}
	}
	return out
}

// Start runs the action id on host for actor and returns the recorded run.
// The action must be in the agent's own list; the agent checks it again.
func (s *Service) Start(ctx context.Context, host, id, actor string) (store.ActionRun, error) {
	a, ok := s.Agents[host]
	if !ok {
		return store.ActionRun{}, ErrUnknownHost
	}
	rctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	list, err := a.Actions(rctx)
	if err != nil {
		return store.ActionRun{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var def agentapi.Action
	found := false
	for _, d := range list {
		if d.ID == id {
			def, found = d, true
			break
		}
	}
	if !found {
		return store.ActionRun{}, ErrUnknown
	}
	started := s.now()
	ar, err := a.StartAction(rctx, id)
	var ae *agentapi.Error
	switch {
	case errors.As(err, &ae) && ae.Status == 409:
		return store.ActionRun{}, ErrBusy
	case errors.As(err, &ae) && ae.Status == 404:
		return store.ActionRun{}, ErrUnknown
	case err != nil:
		return store.ActionRun{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	r := store.ActionRun{
		Host: host, ActionID: id, Label: def.Label, Project: def.Project, Service: def.Service, Kind: def.Kind,
		Actor: actor, AgentRun: ar.Run, State: store.RunRunning, StartedAt: started,
	}
	// The action is already running: record it even if the caller has gone.
	wctx, wcancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer wcancel()
	if r.ID, err = s.Store.CreateActionRun(wctx, r); err != nil {
		s.log().Error("action started but not recorded", "host", host, "action", id, "run", ar.Run, "err", err)
		return store.ActionRun{}, err
	}
	s.log().Info("action started", "host", host, "action", id, "by", actor, "run", r.ID)
	s.follow(r)
	return r, nil
}

// Resume follows the runs that were open when the hub last stopped, and keeps
// following new ones until ctx ends. Call it once, before serving.
func (s *Service) Resume(ctx context.Context) error {
	s.base = ctx
	open, err := s.Store.OpenActionRuns(ctx)
	if err != nil {
		return err
	}
	for _, r := range open {
		s.follow(r)
	}
	return nil
}

// Wait returns once every followed run has ended or ctx ended.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) follow(r store.ActionRun) {
	ctx := s.base
	if ctx == nil {
		ctx = context.Background()
	}
	s.wg.Go(func() { s.track(ctx, r) })
}

// track polls the agent until the run ends, saving its output as it grows.
func (s *Service) track(ctx context.Context, r store.ActionRun) {
	every, lost := s.FollowEvery, s.LostAfter
	if every <= 0 {
		every = followEvery
	}
	if lost <= 0 {
		lost = lostAfter
	}
	a := s.Agents[r.Host]
	lastOK := s.now()
	for {
		select {
		case <-ctx.Done():
			return // the run stays open; Resume picks it up again
		case <-time.After(every):
		}
		var ar agentapi.ActionRun
		var err error
		if a == nil {
			err = ErrUnknownHost
		} else {
			rctx, cancel := context.WithTimeout(ctx, requestTimeout)
			ar, err = a.ActionRun(rctx, r.AgentRun)
			cancel()
		}
		if err != nil {
			var ae *agentapi.Error
			gone := errors.As(err, &ae) && ae.Status == 404 // the agent restarted and forgot the run
			if gone || s.now().Sub(lastOK) > lost {
				r.State, r.Error, r.FinishedAt = store.RunLost, errAgentLost.Error(), s.now()
				s.finish(ctx, r)
				return
			}
			continue
		}
		lastOK = s.now()
		r.Output = ar.Output
		if ar.State == agentapi.RunRunning {
			s.save(ctx, r)
			continue
		}
		r.State, r.ExitCode, r.Error = store.RunOK, ar.ExitCode, ar.Error
		if ar.State != agentapi.RunOK {
			r.State = store.RunFailed
		}
		r.FinishedAt = s.now()
		s.finish(ctx, r)
		return
	}
}

func (s *Service) save(ctx context.Context, r store.ActionRun) {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	if err := s.Store.UpdateActionRun(sctx, r); err != nil {
		s.log().Error("save action run", "run", r.ID, "err", err)
	}
}

func (s *Service) finish(ctx context.Context, r store.ActionRun) {
	s.save(ctx, r)
	s.log().Info("action finished", "host", r.Host, "action", r.ActionID, "by", r.Actor, "run", r.ID,
		"state", r.State, "exit", r.ExitCode, "took", r.FinishedAt.Sub(r.StartedAt).Round(time.Second))
	if s.Notify == nil {
		return
	}
	nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTime)
	defer cancel()
	if err := s.Notify.Send(nctx, Message(r, s.BaseURL)); err != nil && !errors.Is(err, alert.ErrNotConfigured) {
		// Not configured is the normal state of a hub without Telegram.
		s.log().Warn("action notice not sent", "run", r.ID, "err", err)
	}
}

// Message is the Telegram notice of a finished run. It names what ran and who
// started it, and never carries the output.
func Message(r store.ActionRun, base string) string {
	target := telegram.Escape(r.Project + "/" + r.Service)
	who := telegram.Escape(r.Actor)
	took := r.FinishedAt.Sub(r.StartedAt).Round(time.Second)
	var head string
	switch {
	case r.State == store.RunOK && r.Kind == agentapi.ActionRestart:
		head = fmt.Sprintf("🔧 <b>Restarted %s</b> (by %s) in %s", target, who, took)
	case r.State == store.RunOK:
		head = fmt.Sprintf("🔧 <b>%s</b> on %s finished (by %s) in %s", telegram.Escape(r.Label), target, who, took)
	case r.State == store.RunLost:
		head = fmt.Sprintf("⚠️ <b>%s</b> on %s (by %s): no result, the agent was lost", telegram.Escape(r.Label), target, who)
	default:
		head = fmt.Sprintf("❌ <b>%s</b> on %s failed (by %s) after %s", telegram.Escape(r.Label), target, who, took)
		if r.Error != "" {
			head += ": " + telegram.Escape(oneLine(r.Error))
		} else if r.ExitCode != 0 {
			head += fmt.Sprintf(": exit %d", r.ExitCode)
		}
	}
	if base == "" {
		return head
	}
	return fmt.Sprintf(`%s — <a href="%s">details</a>`, head, telegram.Escape(fmt.Sprintf("%s/actions/%d", strings.TrimRight(base, "/"), r.ID)))
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}
