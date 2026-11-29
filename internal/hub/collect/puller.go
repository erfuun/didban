package collect

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/store"
)

const (
	defaultInitialBackfill = time.Hour
	defaultRetryDelay      = 5 * time.Second
	defaultDiscoverEvery   = 30 * time.Second
	defaultOutageThreshold = 60 * time.Second

	assembleEvery   = 500 * time.Millisecond
	assembleIdle    = 2 * time.Second
	cursorSaveEvery = 2 * time.Second
	connectedEvery  = 30 * time.Second
)

// CursorStore persists log-ingest positions and collection gaps.
// Cursor returns store.ErrNotFound when a stream has no cursor yet.
type CursorStore interface {
	Cursor(ctx context.Context, host, stream string) (store.Cursor, error)
	SaveCursor(ctx context.Context, host, stream string, c store.Cursor) error
	AddOutage(ctx context.Context, host, stream string, from, to time.Time) error
}

// Puller follows every running log stream of one agent, assembles events
// and hands them to Sink, resuming each stream from its saved cursor.
//
// Delivery guarantee: the cursor advances when a line is received, not when
// its event reaches the sink. Events are flushed before every orderly stop,
// but an event still open in the assembler when the hub crashes is lost; a
// restart resumes after it. Lines received but not yet saved (up to two
// seconds' worth) are replayed after a crash: Loki dedupes identical entries,
// but their error occurrences are counted again.
//
// Outages: an outage is time in which the hub was not following a running
// stream. A follower whose stream stopped or disappeared leaves a zero
// ConnectedAt, so the next start records nothing. A hub shutdown or a broken
// connection keeps the last refreshed ConnectedAt (at most 30s old), so the
// gap until the next connect is recorded.
type Puller struct {
	Agent   Agent
	Cursors CursorStore
	Sink    EventSink
	Now     func() time.Time
	Log     *slog.Logger

	InitialBackfill time.Duration // how far back a stream without a cursor starts; default 1h
	RetryDelay      time.Duration // minimum pause before re-following an ended stream; default 5s
	DiscoverEvery   time.Duration // stream discovery interval; default 30s
	OutageThreshold time.Duration // a reconnect gap longer than this is recorded; default 60s

	newTicker func(d time.Duration) (<-chan time.Time, func()) // test hook; nil uses time.NewTicker
	exited    func(id string)                                  // test hook, called after a follower is done
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func (p *Puller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Puller) logger() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

func (p *Puller) ticker(d time.Duration) (<-chan time.Time, func()) {
	if p.newTicker != nil {
		return p.newTicker(d)
	}
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// errStreamGone is the cancel cause for a follower whose stream stopped or
// disappeared from discovery.
var errStreamGone = errors.New("log stream no longer running")

// followerHandle is owned by the Run goroutine. exitedAt and final are
// written by the follower before done is closed, so they may be read once
// done is closed.
type followerHandle struct {
	cancel   context.CancelCauseFunc
	done     chan struct{}
	exitedAt time.Time
	final    store.Cursor // the follower's last cursor
}

// Run discovers streams immediately and then every DiscoverEvery until ctx is
// cancelled. It returns only after every follower has exited.
func (p *Puller) Run(ctx context.Context) {
	tick, stop := p.ticker(orDefault(p.DiscoverEvery, defaultDiscoverEvery))
	defer stop()

	// A handle stays in the map until its follower has exited, even after it
	// was cancelled, so one stream ID never has two followers.
	followers := map[string]*followerHandle{}
	defer func() {
		for _, f := range followers {
			f.cancel(nil)
		}
		for _, f := range followers {
			<-f.done
		}
	}()

	p.discover(ctx, followers)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			p.discover(ctx, followers)
		}
	}
}

// discover reconciles followers with the agent's running streams. A failed
// listing changes nothing: running followers end on their own if the agent
// is really gone. Stopping followers are not waited for.
func (p *Puller) discover(ctx context.Context, followers map[string]*followerHandle) {
	lctx, cancel := context.WithTimeout(ctx, pollTimeout)
	streams, err := p.Agent.API.Streams(lctx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			p.logger().Error("list log streams", "host", p.Agent.Name, "err", err)
		}
		return
	}
	running := map[string]agentapi.Stream{}
	for _, s := range streams {
		if s.Running {
			running[s.ID] = s
		}
	}

	now := p.now()
	retry := orDefault(p.RetryDelay, defaultRetryDelay)
	for id, f := range followers {
		_, listed := running[id]
		select {
		case <-f.done:
			switch {
			case !listed:
				// The stream ended (EOF) and is not running any more.
				p.markDisconnected(ctx, id, f.final)
				delete(followers, id)
			case now.Sub(f.exitedAt) >= retry:
				delete(followers, id) // followed again below
			}
		default:
			if !listed {
				f.cancel(errStreamGone)
			}
		}
	}
	for id, s := range running {
		if _, ok := followers[id]; !ok {
			followers[id] = p.start(ctx, s)
		}
	}
}

// markDisconnected clears ConnectedAt of a stream that stopped, so its next
// start is not an outage.
func (p *Puller) markDisconnected(ctx context.Context, id string, c store.Cursor) {
	if c.Time.IsZero() || c.ConnectedAt.IsZero() {
		return
	}
	c.ConnectedAt = time.Time{}
	sctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()
	if err := p.Cursors.SaveCursor(sctx, p.Agent.Name, id, c); err != nil && ctx.Err() == nil {
		p.logger().Error("save log cursor", "host", p.Agent.Name, "stream", id, "err", err)
	}
}

func (p *Puller) start(ctx context.Context, s agentapi.Stream) *followerHandle {
	fctx, cancel := context.WithCancelCause(ctx)
	h := &followerHandle{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer func() {
			if p.exited != nil {
				p.exited(s.ID)
			}
		}()
		defer close(h.done)
		defer cancel(nil)
		final, err := p.follow(fctx, s)
		// An error after cancellation is the normal end of a stopped follower.
		if err != nil && fctx.Err() == nil {
			p.logger().Error("follow log stream", "host", p.Agent.Name, "stream", s.ID, "err", err)
		}
		h.final, h.exitedAt = final, p.now()
	}()
	return h
}
