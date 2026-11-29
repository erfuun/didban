package collect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/store"
	"didban/internal/logs"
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

// followerHandle is owned by the Run goroutine. exitedAt is written by the
// follower before done is closed, so it may be read once done is closed.
type followerHandle struct {
	cancel   context.CancelFunc
	done     chan struct{}
	exitedAt time.Time
}

// Run discovers streams immediately and then every DiscoverEvery until ctx is
// cancelled. It returns only after every follower has exited.
func (p *Puller) Run(ctx context.Context) {
	tick, stop := p.ticker(orDefault(p.DiscoverEvery, defaultDiscoverEvery))
	defer stop()

	followers := map[string]*followerHandle{}
	defer func() {
		for _, f := range followers {
			f.cancel()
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
// is really gone.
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
	var stopping []*followerHandle
	for id, f := range followers {
		_, listed := running[id]
		select {
		case <-f.done:
			// An ended follower is forgotten once its stream is gone or the
			// retry delay has passed; a listed stream is then followed again.
			if !listed || now.Sub(f.exitedAt) >= retry {
				delete(followers, id)
			}
		default:
			if !listed {
				f.cancel()
				stopping = append(stopping, f)
				delete(followers, id)
			}
		}
	}
	for _, f := range stopping {
		<-f.done
	}
	for id, s := range running {
		if _, ok := followers[id]; !ok {
			followers[id] = p.start(ctx, s)
		}
	}
}

func (p *Puller) start(ctx context.Context, s agentapi.Stream) *followerHandle {
	fctx, cancel := context.WithCancel(ctx)
	h := &followerHandle{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer func() {
			if p.exited != nil {
				p.exited(s.ID)
			}
		}()
		defer close(h.done)
		defer cancel()
		// An error after cancellation is the normal end of a stopped follower.
		if err := p.follow(fctx, s); err != nil && fctx.Err() == nil {
			p.logger().Error("follow log stream", "host", p.Agent.Name, "stream", s.ID, "err", err)
		}
		h.exitedAt = p.now()
	}()
	return h
}

// follow runs one connection to a stream until EOF, an error or ctx ends.
func (p *Puller) follow(ctx context.Context, s agentapi.Stream) error {
	host := p.Agent.Name
	lctx, cancel := context.WithTimeout(ctx, saveTimeout)
	cur, err := p.Cursors.Cursor(lctx, host, s.ID)
	cancel()
	found := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		// Backfilling without the cursor would replay lines already ingested.
		return fmt.Errorf("load cursor: %w", err)
	}

	// The agent rejects a follow without since, so it is never zero.
	since := cur.Time
	if since.IsZero() {
		since = p.backfillSince(ctx, s)
	}

	// The per-follow ctx is always cancelled on return: the agent's and
	// Docker's log goroutines only stop when the request ends.
	fctx, cancelFollow := context.WithCancel(ctx)
	defer cancelFollow()
	ls, err := p.Agent.API.FollowLogs(fctx, s.ID, since)
	if err != nil {
		return fmt.Errorf("follow logs: %w", err)
	}

	f := &follower{p: p, host: host, s: s, cur: cur, sinkCtx: ctx}
	if found && !cur.Time.IsZero() {
		f.from, f.skip, f.dedupe = cur, cur.SameTimeCount, true
	}
	f.asm = logs.NewAssembler(func(ev logs.Event) { p.Sink.Handle(f.sinkCtx, host, s, ev) }, assembleIdle)
	f.connected(ctx, found)

	lines := make(chan agentapi.LogLine)
	errc := make(chan error, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		readLines(fctx, ls, lines, errc)
	}()

	tick, stopTick := p.ticker(assembleEvery)
	var ferr error
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case l := <-lines:
			f.add(l)
		case err := <-errc:
			if !errors.Is(err, io.EOF) {
				ferr = err
			}
			break loop
		case <-tick:
			f.tick(ctx)
		}
	}
	stopTick()
	cancelFollow()
	<-readerDone
	_ = ls.Close()
	f.stop(ctx)
	return ferr
}

// backfillSince is where a stream without a cursor starts: InitialBackfill
// ago, or the container start if that is later.
func (p *Puller) backfillSince(ctx context.Context, s agentapi.Stream) time.Time {
	since := p.now().Add(-orDefault(p.InitialBackfill, defaultInitialBackfill))
	sctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	snap, err := p.Agent.API.Snapshot(sctx)
	if err != nil {
		return since
	}
	for _, c := range snap.Containers {
		if c.Name == s.ID && c.StartedAt.After(since) {
			return c.StartedAt
		}
	}
	return since
}

// readLines forwards lines until the stream ends; the final error (io.EOF
// included) goes to errc, which must have room for one value.
func readLines(ctx context.Context, ls LogStream, lines chan<- agentapi.LogLine, errc chan<- error) {
	for {
		l, err := ls.Next()
		if err != nil {
			errc <- err
			return
		}
		select {
		case lines <- l:
		case <-ctx.Done():
			return
		}
	}
}

// follower is the state of one connection. It is used only by the goroutine
// running follow, so it needs no locking; the assembler's emit callback also
// runs on that goroutine.
type follower struct {
	p       *Puller
	host    string
	s       agentapi.Stream
	asm     *logs.Assembler
	sinkCtx context.Context

	cur      store.Cursor // position after the last received line
	from     store.Cursor // cursor at connect time, for dedupe
	skip     int          // lines at from.Time still to skip
	dedupe   bool
	dirty    bool
	lastSave time.Time

	gotLine     bool
	lastDocker  time.Time // Docker time of the last line
	lastArrival time.Time // hub time the last line arrived
}

// connected records an outage if the previous connection ended too long ago,
// then marks the stream as connected now.
func (f *follower) connected(ctx context.Context, found bool) {
	now := f.p.now()
	threshold := orDefault(f.p.OutageThreshold, defaultOutageThreshold)
	if found && !f.cur.ConnectedAt.IsZero() && now.Sub(f.cur.ConnectedAt) > threshold {
		octx, cancel := context.WithTimeout(ctx, saveTimeout)
		err := f.p.Cursors.AddOutage(octx, f.host, f.s.ID, f.cur.ConnectedAt, now)
		cancel()
		if err != nil && ctx.Err() == nil {
			f.p.logger().Error("record log outage", "host", f.host, "stream", f.s.ID, "err", err)
		}
	}
	f.cur.ConnectedAt = now
	f.lastSave = now
	f.dirty = true
	f.save(ctx, now)
}

func (f *follower) add(l agentapi.LogLine) {
	if f.dedupe {
		// Docker's since may replay lines already ingested.
		if l.Time.Before(f.from.Time) {
			return
		}
		if f.skip > 0 && l.Time.Equal(f.from.Time) {
			f.skip--
			return
		}
	}
	if l.Time.Equal(f.cur.Time) {
		f.cur.SameTimeCount++
	} else {
		f.cur.Time, f.cur.SameTimeCount = l.Time, 1
	}
	f.dirty = true
	f.gotLine, f.lastDocker, f.lastArrival = true, l.Time, f.p.now()
	f.asm.Add(l)
}

func (f *follower) tick(ctx context.Context) {
	now := f.p.now()
	// The assembler compares against Docker line times. During backfill those
	// are old, so idleness is measured on the hub clock since the last arrival
	// and translated onto the Docker clock.
	if f.gotLine {
		f.asm.Tick(f.lastDocker.Add(now.Sub(f.lastArrival)))
	}
	if now.Sub(f.cur.ConnectedAt) >= connectedEvery {
		f.cur.ConnectedAt = now
		f.dirty = true
	}
	if f.dirty && now.Sub(f.lastSave) >= cursorSaveEvery {
		f.save(ctx, now)
	}
}

// stop flushes open events and saves the final cursor. The follower ctx is
// usually cancelled by now, so both use a short detached deadline.
func (f *follower) stop(ctx context.Context) {
	base := context.WithoutCancel(ctx)
	sctx, cancel := context.WithTimeout(base, saveTimeout)
	f.sinkCtx = sctx
	f.asm.Flush()
	cancel()
	now := f.p.now()
	f.cur.ConnectedAt = now
	f.dirty = true
	f.save(base, now)
}

// save writes the cursor. A stream that has not delivered a line yet has no
// position, so nothing is written. A failed save stays dirty for the next try.
func (f *follower) save(ctx context.Context, now time.Time) {
	if !f.dirty || f.cur.Time.IsZero() {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, saveTimeout)
	err := f.p.Cursors.SaveCursor(sctx, f.host, f.s.ID, f.cur)
	cancel()
	f.lastSave = now
	if err != nil {
		if ctx.Err() == nil {
			f.p.logger().Error("save log cursor", "host", f.host, "stream", f.s.ID, "err", err)
		}
		return
	}
	f.dirty = false
}
