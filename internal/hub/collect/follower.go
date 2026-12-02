package collect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/store"
	"didban/internal/logs"
)

// follow runs one connection to a stream until EOF, an error or ctx ends,
// and returns the stream's last cursor.
func (p *Puller) follow(ctx context.Context, s agentapi.Stream) (store.Cursor, error) {
	host := p.Agent.Name
	lctx, cancel := context.WithTimeout(ctx, saveTimeout)
	cur, err := p.Cursors.Cursor(lctx, host, s.ID)
	cancel()
	found := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		// Backfilling without the cursor would replay lines already ingested.
		return store.Cursor{}, fmt.Errorf("load cursor: %w", err)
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
		return cur, fmt.Errorf("follow logs: %w", err)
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
	skips := &skipLog{p: p, host: host, stream: s.ID}
	go func() {
		defer close(readerDone)
		readLines(fctx, ls, lines, errc, skips.skip)
	}()

	tick, stopTick := p.ticker(assembleEvery)
	var ferr error
	eof := false
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case l := <-lines:
			f.add(l)
		case err := <-errc:
			if eof = errors.Is(err, io.EOF); !eof {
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
	f.stop(ctx, eof)
	return f.cur, ferr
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
// included) goes to errc, which must have room for one value. A line the
// client skipped as oversized is reported to onSkip and reading goes on:
// ending the follow would reconnect at the same cursor and hit it again.
func readLines(ctx context.Context, ls LogStream, lines chan<- agentapi.LogLine, errc chan<- error, onSkip func()) {
	for {
		l, err := ls.Next()
		if errors.Is(err, agentapi.ErrLineTooLong) {
			onSkip()
			continue
		}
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

// skipLogEvery rate-limits the oversized-line warning of one stream.
const skipLogEvery = time.Minute

// skipLog reports skipped oversized lines: the first at once, later ones as a
// count at most once per skipLogEvery. Only the reader goroutine uses it. The
// line content is never logged.
type skipLog struct {
	p            *Puller
	host, stream string
	pending      int
	last         time.Time
}

func (s *skipLog) skip() {
	s.pending++
	now := s.p.now()
	if !s.last.IsZero() && now.Sub(s.last) < skipLogEvery {
		return
	}
	s.p.logger().Warn("skipped oversized log line", "host", s.host, "stream", s.stream, "skipped", s.pending)
	s.pending, s.last = 0, now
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
	if f.s.Source == "journald" {
		// journald keeps a multi-line message in one entry, so every line is
		// already a whole event, and it carries its own level.
		f.p.Sink.Handle(f.sinkCtx, f.host, f.s, journalEvent(l))
		return
	}
	f.asm.Add(l)
}

// journalEvent turns one journald entry into an event.
func journalEvent(l agentapi.LogLine) logs.Event {
	lvl, _ := logs.ParseLevel(l.Level)
	text, cut := l.Text, false
	if len(text) > agentapi.MaxLineText {
		text, cut = text[:agentapi.MaxLineText], true
	}
	return logs.Event{
		Time: l.Time, Stream: l.Stream, Lines: []string{strings.ToValidUTF8(text, "�")},
		Level: lvl, Format: logs.FormatNone, Truncated: cut,
	}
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
//
// ConnectedAt records how long the stream was followed: a stream that was
// stopped or removed clears it (no outage follows), EOF sets it to now (the
// next discovery clears it if the stream is not running), and a shutdown or
// a broken connection keeps the last refresh so the gap is recorded.
func (f *follower) stop(ctx context.Context, eof bool) {
	base := context.WithoutCancel(ctx)
	sctx, cancel := context.WithTimeout(base, saveTimeout)
	f.sinkCtx = sctx
	f.asm.Flush()
	cancel()
	now := f.p.now()
	switch {
	case errors.Is(context.Cause(ctx), errStreamGone):
		f.cur.ConnectedAt = time.Time{}
		f.dirty = true
	case eof:
		f.cur.ConnectedAt = now
		f.dirty = true
	}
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
