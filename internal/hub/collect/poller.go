package collect

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"didban/internal/agentapi"
)

const (
	defaultInterval = 15 * time.Second
	pollTimeout     = 10 * time.Second
	saveTimeout     = 5 * time.Second
	rollupEvery     = 5 * time.Minute
)

// LogStream is a followed log stream.
type LogStream interface {
	Next() (agentapi.LogLine, error)
	Close() error
}

// AgentAPI is what the hub needs from one agent. The hub always passes a
// non-zero since to FollowLogs; the adapter forwards it unchanged.
type AgentAPI interface {
	Snapshot(ctx context.Context) (agentapi.Snapshot, error)
	Streams(ctx context.Context) ([]agentapi.Stream, error)
	FollowLogs(ctx context.Context, id string, since time.Time) (LogStream, error)
}

type clientAPI struct{ c *agentapi.Client }

// NewClientAPI adapts an agentapi.Client to AgentAPI.
func NewClientAPI(c *agentapi.Client) AgentAPI { return clientAPI{c} }

func (a clientAPI) Snapshot(ctx context.Context) (agentapi.Snapshot, error) {
	return a.c.Snapshot(ctx)
}

func (a clientAPI) Streams(ctx context.Context) ([]agentapi.Stream, error) {
	return a.c.Streams(ctx)
}

func (a clientAPI) FollowLogs(ctx context.Context, id string, since time.Time) (LogStream, error) {
	r, err := a.c.FollowLogs(ctx, id, since)
	if err != nil {
		return nil, err // avoid a non-nil interface holding a nil *LogReader
	}
	return r, nil
}

// CheckAPI is implemented by agents that serve check results. It is separate
// from AgentAPI so an agent without checks needs nothing extra.
type CheckAPI interface {
	Checks(ctx context.Context) ([]agentapi.CheckResult, error)
}

func (a clientAPI) Checks(ctx context.Context) ([]agentapi.CheckResult, error) {
	return a.c.Checks(ctx)
}

// UnitAPI is implemented by agents that report systemd units.
type UnitAPI interface {
	Units(ctx context.Context) ([]agentapi.Unit, error)
}

// PostgresAPI is implemented by agents that report PostgreSQL statistics.
type PostgresAPI interface {
	Postgres(ctx context.Context) (agentapi.Postgres, error)
}

func (a clientAPI) Actions(ctx context.Context) ([]agentapi.Action, error) { return a.c.Actions(ctx) }

func (a clientAPI) StartAction(ctx context.Context, id string) (agentapi.ActionRun, error) {
	return a.c.StartAction(ctx, id)
}

func (a clientAPI) ActionRun(ctx context.Context, run string) (agentapi.ActionRun, error) {
	return a.c.ActionRun(ctx, run)
}

func (a clientAPI) Units(ctx context.Context) ([]agentapi.Unit, error) { return a.c.Units(ctx) }

func (a clientAPI) Postgres(ctx context.Context) (agentapi.Postgres, error) {
	return a.c.Postgres(ctx)
}

// Agent is one monitored host.
type Agent struct {
	Name string
	API  AgentAPI
}

// MetricsStore is the persistence the poller needs.
type MetricsStore interface {
	SaveSnapshot(ctx context.Context, host string, s agentapi.Snapshot) error
	Rollup(ctx context.Context, now time.Time) error
}

// CheckSaver is implemented by a MetricsStore that also keeps the history of
// check runs for the performance views. It is optional so that a store without
// one still works.
type CheckSaver interface {
	SaveCheckResults(ctx context.Context, host string, fetchedAt time.Time, results []agentapi.CheckResult) error
}

// Poller polls every agent on an interval, updating State and the metrics store.
type Poller struct {
	Agents   []Agent
	Store    MetricsStore
	State    *State
	Interval time.Duration
	Now      func() time.Time
	Log      *slog.Logger

	timeout time.Duration // per-agent poll deadline; zero means pollTimeout
}

func (p *Poller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Poller) logger() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

// PollOnce polls all agents in parallel and waits for them. Each agent gets its
// own deadline so one slow host cannot delay the others.
func (p *Poller) PollOnce(ctx context.Context) {
	timeout := p.timeout
	if timeout <= 0 {
		timeout = pollTimeout
	}
	var wg sync.WaitGroup
	for _, a := range p.Agents {
		p.State.Register(a.Name)
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.pollAgent(ctx, a, timeout)
		}()
	}
	wg.Wait()
}

func (p *Poller) pollAgent(ctx context.Context, a Agent, timeout time.Duration) {
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	snap, err := a.API.Snapshot(pollCtx)
	if err != nil {
		p.State.Fail(a.Name, err, p.now())
		return
	}
	// Samples use the hub clock, not the agent's, so all hosts share one timeline.
	at := p.now()
	snap.Time = at
	p.State.Set(a.Name, snap, at)
	p.pollChecks(pollCtx, a, at)
	p.pollUnits(pollCtx, a, at)
	p.pollPostgres(pollCtx, a, at)
	// The save gets its own deadline from the parent ctx so a slow agent
	// cannot starve it of time.
	saveCtx, saveCancel := context.WithTimeout(ctx, saveTimeout)
	defer saveCancel()
	if err := p.Store.SaveSnapshot(saveCtx, a.Name, snap); err != nil {
		// Storage trouble does not make the host unreachable.
		p.logger().Error("save snapshot", "host", a.Name, "err", err)
	}
}

// pollChecks fetches check results. A failure here is logged, not fatal: the
// host is reachable, and the results it had simply age out. An agent that does
// not know the endpoint (answers 404) has no checks.
func (p *Poller) pollChecks(ctx context.Context, a Agent, at time.Time) {
	ca, ok := a.API.(CheckAPI)
	if !ok {
		return
	}
	res, err := ca.Checks(ctx)
	if err != nil {
		var ae *agentapi.Error
		if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
			p.logger().Warn("fetch checks", "host", a.Name, "err", err)
		}
		return
	}
	p.State.SetChecks(a.Name, res, at)
	if cs, ok := p.Store.(CheckSaver); ok {
		// Like a failed snapshot save, this must not make the host look down.
		saveCtx, cancel := context.WithTimeout(ctx, saveTimeout)
		defer cancel()
		if err := cs.SaveCheckResults(saveCtx, a.Name, at, res); err != nil {
			p.logger().Error("save check results", "host", a.Name, "err", err)
		}
	}
}

// optionalFailed logs a failed fetch of an optional resource. A 404 means the
// agent does not offer it, and a 503 that it has nothing yet: neither is news.
func (p *Poller) optionalFailed(a Agent, what string, err error) {
	var ae *agentapi.Error
	if errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Status == http.StatusServiceUnavailable) {
		return
	}
	p.logger().Warn("fetch "+what, "host", a.Name, "err", err)
}

func (p *Poller) pollUnits(ctx context.Context, a Agent, at time.Time) {
	ua, ok := a.API.(UnitAPI)
	if !ok {
		return
	}
	us, err := ua.Units(ctx)
	if err != nil {
		p.optionalFailed(a, "units", err)
		return
	}
	p.State.SetUnits(a.Name, us, at)
}

func (p *Poller) pollPostgres(ctx context.Context, a Agent, at time.Time) {
	pa, ok := a.API.(PostgresAPI)
	if !ok {
		return
	}
	pg, err := pa.Postgres(ctx)
	if err != nil {
		p.optionalFailed(a, "postgres", err)
		return
	}
	p.State.SetPostgres(a.Name, pg, at)
}

// Run polls immediately and then every Interval, running Rollup every five
// minutes, until ctx is cancelled.
func (p *Poller) Run(ctx context.Context) {
	interval := p.Interval
	if interval <= 0 {
		interval = defaultInterval
	}
	poll := time.NewTicker(interval)
	defer poll.Stop()
	roll := time.NewTicker(rollupEvery)
	defer roll.Stop()

	p.PollOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			p.PollOnce(ctx)
		case <-roll.C:
			if err := p.Store.Rollup(ctx, p.now()); err != nil && ctx.Err() == nil {
				p.logger().Error("metrics rollup", "err", err)
			}
		}
	}
}
