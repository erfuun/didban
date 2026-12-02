package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/store"
	"didban/internal/logs"
)

var _ CursorStore = (*store.Store)(nil)

const waitLimit = 5 * time.Second

var t0 = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

// recv returns the next value from ch or fails the test after waitLimit.
// The limit only guards against hangs; it never decides an outcome.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitLimit):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

// none fails if ch already holds a value. Callers first synchronise with the
// goroutine that would have sent it.
func none[T any](t *testing.T, ch <-chan T, what string) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected %s: %+v", what, v)
	default:
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// fakeTickers hands every ticker of one period the same unbuffered channel,
// so a fire returns only once a goroutine has taken the tick. Firing twice
// therefore proves the first tick was fully processed.
type fakeTickers struct {
	mu    sync.Mutex
	chans map[time.Duration]chan time.Time
}

func (f *fakeTickers) ch(d time.Duration) chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.chans == nil {
		f.chans = map[time.Duration]chan time.Time{}
	}
	if f.chans[d] == nil {
		f.chans[d] = make(chan time.Time)
	}
	return f.chans[d]
}

func (f *fakeTickers) new(d time.Duration) (<-chan time.Time, func()) { return f.ch(d), func() {} }

func (f *fakeTickers) fire(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case f.ch(d) <- time.Time{}:
	case <-time.After(waitLimit):
		t.Fatalf("nobody took the %v tick", d)
	}
}

func (f *fakeTickers) discover(t *testing.T) { t.Helper(); f.fire(t, defaultDiscoverEvery) }
func (f *fakeTickers) tick(t *testing.T)     { t.Helper(); f.fire(t, assembleEvery) }

type item struct {
	line agentapi.LogLine
	err  error
}

func line(at time.Time, text string) item {
	return item{line: agentapi.LogLine{Time: at, Stream: "stdout", Text: text}}
}

var eof = item{err: io.EOF}

type fakeStream struct {
	ctx    context.Context
	items  chan item
	closed atomic.Bool
	calls  int           // touched only by the puller's reader goroutine
	handed chan struct{} // signalled when Next is re-entered: the previous line reached the follower
}

func (s *fakeStream) Next() (agentapi.LogLine, error) {
	if s.calls++; s.calls > 1 {
		select {
		case s.handed <- struct{}{}:
		default:
		}
	}
	select {
	case it := <-s.items:
		return it.line, it.err
	case <-s.ctx.Done():
		return agentapi.LogLine{}, s.ctx.Err()
	}
}

func (s *fakeStream) Close() error { s.closed.Store(true); return nil }

type follow struct {
	id     string
	since  time.Time
	stream *fakeStream
}

type fakeAgent struct {
	mu         sync.Mutex
	streams    []agentapi.Stream
	streamsErr error
	snap       agentapi.Snapshot
	snapErr    error
	scripts    []chan item // one per FollowLogs call; afterwards streams block
	follows    chan follow
}

func newFakeAgent(scripts ...chan item) *fakeAgent {
	return &fakeAgent{
		streams: []agentapi.Stream{webStream},
		scripts: scripts,
		follows: make(chan follow, 16),
	}
}

var webStream = agentapi.Stream{ID: "afraz-prod-web-1", Project: "afraz-prod", Service: "web", Container: "afraz-prod-web-1", Running: true}

func (a *fakeAgent) setStreams(s ...agentapi.Stream) {
	a.mu.Lock()
	a.streams = s
	a.mu.Unlock()
}

func (a *fakeAgent) Snapshot(context.Context) (agentapi.Snapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snap, a.snapErr
}

func (a *fakeAgent) Streams(context.Context) ([]agentapi.Stream, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]agentapi.Stream(nil), a.streams...), a.streamsErr
}

func (a *fakeAgent) FollowLogs(ctx context.Context, id string, since time.Time) (LogStream, error) {
	a.mu.Lock()
	items := make(chan item)
	if len(a.scripts) > 0 {
		items, a.scripts = a.scripts[0], a.scripts[1:]
	}
	a.mu.Unlock()
	s := &fakeStream{ctx: ctx, items: items, handed: make(chan struct{}, 64)}
	a.follows <- follow{id: id, since: since, stream: s}
	return s, nil
}

// deliver sends one line and returns once the follower has taken it.
func deliver(t *testing.T, f follow, it item) {
	t.Helper()
	select {
	case f.stream.items <- it:
	case <-time.After(waitLimit):
		t.Fatal("stream reader did not take the line")
	}
	recv(t, f.stream.handed, "line handed to the follower")
}

// script returns a pre-filled stream script.
func script(items ...item) chan item {
	ch := make(chan item, len(items))
	for _, it := range items {
		ch <- it
	}
	return ch
}

type outage struct{ from, to time.Time }

type fakeCursors struct {
	mu      sync.Mutex
	cur     map[string]store.Cursor
	loadErr error
	saves   chan store.Cursor
	outages chan outage
	gate    chan struct{} // when set, saves wait until it is closed
}

func (c *fakeCursors) get(stream string) store.Cursor {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur["risweb/"+stream]
}

func (c *fakeCursors) drainSaves() {
	for {
		select {
		case <-c.saves:
		default:
			return
		}
	}
}

func newFakeCursors() *fakeCursors {
	return &fakeCursors{cur: map[string]store.Cursor{}, saves: make(chan store.Cursor, 64), outages: make(chan outage, 8)}
}

func (c *fakeCursors) Cursor(_ context.Context, host, stream string) (store.Cursor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loadErr != nil {
		return store.Cursor{}, c.loadErr
	}
	cur, ok := c.cur[host+"/"+stream]
	if !ok {
		return store.Cursor{}, store.ErrNotFound
	}
	return cur, nil
}

func (c *fakeCursors) SaveCursor(_ context.Context, host, stream string, cur store.Cursor) error {
	c.mu.Lock()
	gate := c.gate
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	c.mu.Lock()
	c.cur[host+"/"+stream] = cur
	c.mu.Unlock()
	c.saves <- cur
	return nil
}

func (c *fakeCursors) AddOutage(_ context.Context, _, _ string, from, to time.Time) error {
	c.outages <- outage{from, to}
	return nil
}

type fakeSink struct {
	events chan logs.Event
	ctxErr atomic.Value // error of the ctx passed with the latest event
}

func newFakeSink() *fakeSink { return &fakeSink{events: make(chan logs.Event, 64)} }

func (s *fakeSink) Handle(ctx context.Context, _ string, _ agentapi.Stream, ev logs.Event) {
	s.ctxErr.Store(fmt.Sprint(ctx.Err()))
	s.events <- ev
}

// syncBuffer is a goroutine-safe log destination.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type harness struct {
	p       *Puller
	agent   *fakeAgent
	cursors *fakeCursors
	sink    *fakeSink
	clock   *fakeClock
	tickers *fakeTickers
	exited  chan string
	log     *syncBuffer
	stop    func()
}

func newHarness(t *testing.T, agent *fakeAgent) *harness {
	t.Helper()
	h := &harness{
		agent:   agent,
		cursors: newFakeCursors(),
		sink:    newFakeSink(),
		clock:   &fakeClock{now: t0},
		tickers: &fakeTickers{},
		exited:  make(chan string, 16),
		log:     &syncBuffer{},
	}
	h.p = &Puller{
		Agent:     Agent{Name: "risweb", API: agent},
		Cursors:   h.cursors,
		Sink:      h.sink,
		Now:       h.clock.Now,
		Log:       slog.New(slog.NewTextHandler(h.log, nil)),
		newTicker: h.tickers.new,
		exited:    func(id string) { h.exited <- id },
	}
	return h
}

// start runs the puller; stop cancels it and waits for Run to return.
func (h *harness) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.p.Run(ctx)
	}()
	var once sync.Once
	h.stop = func() {
		once.Do(func() {
			cancel()
			recv(t, done, "Run to return")
		})
	}
	t.Cleanup(h.stop)
}

func (h *harness) texts(t *testing.T) []string {
	t.Helper()
	var out []string
	for {
		select {
		case ev := <-h.sink.events:
			out = append(out, ev.Text())
		default:
			return out
		}
	}
}

func TestPullerResumesAfterEOFWithoutDuplicates(t *testing.T) {
	t1, t2, t3 := t0.Add(-10*time.Second), t0.Add(-5*time.Second), t0.Add(-time.Second)
	first := make(chan item)
	agent := newFakeAgent(first, script(line(t2, "L2"), line(t2, "L3"), line(t3, "L4")))
	agent.snap.Containers = []agentapi.Container{{Name: webStream.ID, StartedAt: t0.Add(-30 * time.Minute)}}
	h := newHarness(t, agent)
	h.start(t)

	f1 := recv(t, agent.follows, "first follow")
	if !f1.since.Equal(t0.Add(-30 * time.Minute)) {
		t.Fatalf("first since = %v, want StartedAt", f1.since)
	}
	for _, it := range []item{line(t1, "L1"), line(t2, "L2"), line(t2, "L3")} {
		deliver(t, f1, it)
	}
	h.clock.Advance(50 * time.Second) // connected for a while before the container is recreated
	first <- eof
	recv(t, h.exited, "follower exit")
	if f1.stream.ctx.Err() == nil || !f1.stream.closed.Load() {
		t.Fatal("follow ctx must be cancelled and the stream closed after EOF")
	}

	saved := recv(t, h.cursors.saves, "final save")
	want := store.Cursor{Time: t2, SameTimeCount: 2, ConnectedAt: t0.Add(50 * time.Second)}
	if !saved.Time.Equal(want.Time) || saved.SameTimeCount != 2 || !saved.ConnectedAt.Equal(want.ConnectedAt) {
		t.Fatalf("final cursor = %+v, want %+v", saved, want)
	}

	// A restart 35s after the stop is not an outage, though it is 85s after connecting.
	h.clock.Advance(35 * time.Second)
	h.tickers.discover(t)
	f2 := recv(t, agent.follows, "second follow")
	if !f2.since.Equal(t2) {
		t.Fatalf("second since = %v, want cursor time %v", f2.since, t2)
	}
	recv(t, h.cursors.saves, "save on reconnect")
	var got []string
	for range 4 {
		got = append(got, recv(t, h.sink.events, "event").Text())
	}
	h.stop()

	got = append(got, h.texts(t)...)
	if strings.Join(got, ",") != "L1,L2,L3,L4" {
		t.Fatalf("sink saw %q, want L1,L2,L3,L4", got)
	}
	none(t, h.cursors.outages, "outage")
}

func TestPullerFirstRunBackfillsOneHour(t *testing.T) {
	cases := []struct {
		name    string
		started time.Time
		snapErr error
		want    time.Time
	}{
		{"started 3h ago", t0.Add(-3 * time.Hour), nil, t0.Add(-time.Hour)},
		{"started 10m ago", t0.Add(-10 * time.Minute), nil, t0.Add(-10 * time.Minute)},
		{"snapshot fails", time.Time{}, errors.New("agent down"), t0.Add(-time.Hour)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			agent := newFakeAgent()
			agent.snap.Containers = []agentapi.Container{{Name: webStream.ID, StartedAt: c.started}}
			agent.snapErr = c.snapErr
			h := newHarness(t, agent)
			h.start(t)
			f := recv(t, agent.follows, "follow")
			if f.id != webStream.ID || !f.since.Equal(c.want) {
				t.Fatalf("follow(%s, %v), want since %v", f.id, f.since, c.want)
			}
		})
	}
}

func TestPullerRecordsOutageAfterGap(t *testing.T) {
	agent := newFakeAgent()
	h := newHarness(t, agent)
	h.cursors.cur["risweb/"+webStream.ID] = store.Cursor{Time: t0.Add(-6 * time.Minute), SameTimeCount: 1, ConnectedAt: t0.Add(-5 * time.Minute)}
	h.start(t)

	f := recv(t, agent.follows, "follow")
	if !f.since.Equal(t0.Add(-6 * time.Minute)) {
		t.Fatalf("since = %v, want the cursor time", f.since)
	}
	o := recv(t, h.cursors.outages, "outage")
	if !o.from.Equal(t0.Add(-5*time.Minute)) || !o.to.Equal(t0) {
		t.Fatalf("outage = %v..%v, want now-5m..now", o.from, o.to)
	}
	saved := recv(t, h.cursors.saves, "save on connect")
	if !saved.ConnectedAt.Equal(t0) || saved.SameTimeCount != 1 {
		t.Fatalf("saved = %+v, want ConnectedAt=now and the cursor kept", saved)
	}
}

func TestPullerNoOutageForShortGap(t *testing.T) {
	agent := newFakeAgent()
	h := newHarness(t, agent)
	h.cursors.cur["risweb/"+webStream.ID] = store.Cursor{Time: t0.Add(-time.Minute), SameTimeCount: 1, ConnectedAt: t0.Add(-30 * time.Second)}
	h.start(t)
	recv(t, agent.follows, "follow")
	recv(t, h.cursors.saves, "save on connect") // written after the outage decision
	none(t, h.cursors.outages, "outage")
}

func TestPullerStopsFollowerForRemovedStream(t *testing.T) {
	for _, c := range []struct {
		name  string
		after []agentapi.Stream
	}{
		{"removed", nil},
		{"stopped", []agentapi.Stream{{ID: webStream.ID, Running: false}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			agent := newFakeAgent()
			h := newHarness(t, agent)
			h.start(t)
			f := recv(t, agent.follows, "follow")

			agent.setStreams(c.after...)
			h.tickers.discover(t)
			recv(t, f.stream.ctx.Done(), "follow ctx cancelled")
			recv(t, h.exited, "follower exit")
			h.tickers.discover(t) // the previous discovery has finished
			if !f.stream.closed.Load() {
				t.Fatal("stream not closed")
			}
			none(t, agent.follows, "follow of a removed stream")
		})
	}
}

func TestPullerWaitsForRetryDelayAndRunningStream(t *testing.T) {
	agent := newFakeAgent(script(eof), script(eof))
	h := newHarness(t, agent)
	h.start(t)
	f1 := recv(t, agent.follows, "first follow")
	recv(t, h.exited, "first exit")
	if f1.stream.ctx.Err() == nil || !f1.stream.closed.Load() {
		t.Fatal("follow ctx must be cancelled and the stream closed after EOF")
	}

	h.tickers.discover(t)
	h.tickers.discover(t)
	none(t, agent.follows, "follow before RetryDelay")

	h.clock.Advance(defaultRetryDelay)
	h.tickers.discover(t)
	recv(t, agent.follows, "follow after RetryDelay")
	recv(t, h.exited, "second exit")

	agent.setStreams(agentapi.Stream{ID: webStream.ID, Running: false})
	h.clock.Advance(defaultRetryDelay)
	h.tickers.discover(t)
	h.tickers.discover(t)
	none(t, agent.follows, "follow of a stopped stream")
}

func TestPullerKeepsFollowersWhenDiscoveryFails(t *testing.T) {
	agent := newFakeAgent()
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")

	agent.mu.Lock()
	agent.streamsErr = errors.New("agent unreachable")
	agent.mu.Unlock()
	h.tickers.discover(t)
	h.tickers.discover(t)
	if f.stream.ctx.Err() != nil {
		t.Fatal("a failed discovery cancelled a running follower")
	}
}

func TestPullerDoesNotBackfillWhenCursorUnreadable(t *testing.T) {
	agent := newFakeAgent()
	h := newHarness(t, agent)
	h.cursors.loadErr = errors.New("database is locked")
	h.start(t)
	recv(t, h.exited, "follower exit")
	none(t, agent.follows, "follow without a cursor")
}

// Backfilled lines are an hour old on the Docker clock but arrive 10ms apart,
// so the assembler must measure idleness on the hub clock.
func TestPullerTicksAssemblerOnDockerClock(t *testing.T) {
	items := make(chan item)
	agent := newFakeAgent(items)
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")

	base := t0.Add(-time.Hour)
	tb := []string{
		"2026-11-27 09:00:00,000 ERROR django.request Internal Server Error: /inbox",
		"Traceback (most recent call last):",
		`  File "/app/apps/cartable/views.py", line 10, in inbox`,
		"    return scope_for(user)",
		`  File "/app/apps/cartable/selectors.py", line 20, in scope_for`,
		"    raise ValueError(user)",
		"ValueError: 42",
	}
	for i, text := range tb {
		deliver(t, f, line(base.Add(time.Duration(i)*time.Millisecond), text))
		h.clock.Advance(10 * time.Millisecond)
		h.tickers.tick(t)
	}
	items <- eof
	recv(t, h.exited, "follower exit")

	evs := h.texts(t)
	if len(evs) != 1 || evs[0] != strings.Join(tb, "\n") {
		t.Fatalf("want one traceback event, got %d: %q", len(evs), evs)
	}
}

func TestPullerFlushesIdleEventOnHubClock(t *testing.T) {
	items := make(chan item)
	agent := newFakeAgent(items)
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")

	deliver(t, f, line(t0.Add(-time.Hour), "2026-11-27 09:00:00,000 ERROR app failed"))
	h.tickers.tick(t)
	none(t, h.sink.events, "event before idle")
	h.clock.Advance(3 * time.Second)
	h.tickers.tick(t)
	recv(t, h.sink.events, "idle flush")
}

func TestPullerSavesCursorPeriodically(t *testing.T) {
	items := make(chan item)
	agent := newFakeAgent(items)
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")

	lt := t0.Add(-time.Second)
	deliver(t, f, line(lt, "L1"))
	h.tickers.tick(t)
	h.tickers.tick(t)
	none(t, h.cursors.saves, "save before 2s")

	h.clock.Advance(2 * time.Second)
	h.tickers.tick(t)
	got := recv(t, h.cursors.saves, "periodic save")
	if !got.Time.Equal(lt) || got.SameTimeCount != 1 || !got.ConnectedAt.Equal(t0) {
		t.Fatalf("saved %+v", got)
	}
	h.clock.Advance(2 * time.Second)
	h.tickers.tick(t)
	h.tickers.tick(t)
	none(t, h.cursors.saves, "save of an unchanged cursor")

	h.clock.Advance(30 * time.Second)
	h.tickers.tick(t)
	got = recv(t, h.cursors.saves, "ConnectedAt refresh")
	if !got.ConnectedAt.Equal(t0.Add(34 * time.Second)) {
		t.Fatalf("ConnectedAt = %v, want refreshed", got.ConnectedAt)
	}
}

func TestPullerNeverSavesEmptyCursor(t *testing.T) {
	agent := newFakeAgent()
	h := newHarness(t, agent)
	h.start(t)
	recv(t, agent.follows, "follow")
	h.clock.Advance(time.Minute)
	h.tickers.tick(t)
	h.tickers.tick(t)
	h.stop()
	none(t, h.cursors.saves, "save without any line")
}

// Run must return only after every follower has flushed, saved and closed its
// stream; ctx cancellation is a normal end and is not logged as an error.
func TestPullerRunWaitsForFollowersOnCancel(t *testing.T) {
	items := make(chan item)
	agent := newFakeAgent(items)
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")

	lt := t0.Add(-time.Second)
	deliver(t, f, line(lt, "2026-11-27 09:00:00,000 ERROR app failed")) // stays open in the assembler
	h.clock.Advance(time.Second)
	h.stop()

	if !f.stream.closed.Load() {
		t.Fatal("stream not closed before Run returned")
	}
	ev := recv(t, h.sink.events, "flushed event")
	if ev.Lines[0] != "2026-11-27 09:00:00,000 ERROR app failed" {
		t.Fatalf("flushed %q", ev.Text())
	}
	if e := h.sink.ctxErr.Load(); e != "<nil>" {
		t.Fatalf("final flush used a cancelled ctx: %v", e)
	}
	saved := recv(t, h.cursors.saves, "final save")
	// A shutdown keeps the last refreshed ConnectedAt so the gap until the
	// next start is recorded.
	if !saved.Time.Equal(lt) || !saved.ConnectedAt.Equal(t0) {
		t.Fatalf("final save %+v, want ConnectedAt kept at %v", saved, t0)
	}
	if out := h.log.String(); out != "" {
		t.Fatalf("unexpected log output on a normal stop: %q", out)
	}
}

// R19: an outage means the hub was not following a running stream, so a
// container that was stopped for hours is not one.
func TestPullerNoOutageAfterStreamStopped(t *testing.T) {
	for _, viaEOF := range []bool{false, true} {
		t.Run(map[bool]string{false: "stopped while followed", true: "EOF then not running"}[viaEOF], func(t *testing.T) {
			items := make(chan item)
			agent := newFakeAgent(items)
			h := newHarness(t, agent)
			h.start(t)
			f := recv(t, agent.follows, "follow")
			deliver(t, f, line(t0.Add(-time.Second), "L1"))

			agent.setStreams(agentapi.Stream{ID: webStream.ID, Running: false})
			if viaEOF {
				items <- eof
				recv(t, h.exited, "follower exit")
				h.tickers.discover(t)
			} else {
				h.tickers.discover(t)
				recv(t, h.exited, "follower exit")
			}
			h.tickers.discover(t) // the previous discovery has finished
			if cur := h.cursors.get(webStream.ID); cur.Time.IsZero() || !cur.ConnectedAt.IsZero() {
				t.Fatalf("cursor = %+v, want the position kept and ConnectedAt zero", cur)
			}

			h.cursors.drainSaves()
			h.clock.Advance(2 * time.Hour)
			agent.setStreams(webStream)
			h.tickers.discover(t)
			recv(t, agent.follows, "follow after restart")
			recv(t, h.cursors.saves, "save on reconnect") // written after the outage decision
			none(t, h.cursors.outages, "outage for a stopped container")
		})
	}
}

func TestPullerRecordsOutageAfterHubRestart(t *testing.T) {
	items := make(chan item)
	agent := newFakeAgent(items)
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")
	deliver(t, f, line(t0.Add(-time.Second), "L1"))
	h.clock.Advance(10 * time.Second)
	h.stop()

	// A second hub process with the same database, five minutes later.
	h.clock.Advance(5 * time.Minute)
	agent2 := newFakeAgent()
	h2 := newHarness(t, agent2)
	h2.p.Cursors, h2.cursors = h.cursors, h.cursors
	h2.p.Now = h.clock.Now
	h2.start(t)
	recv(t, agent2.follows, "follow after restart")
	o := recv(t, h.cursors.outages, "outage")
	if !o.from.Equal(t0) || !o.to.Equal(t0.Add(5*time.Minute+10*time.Second)) {
		t.Fatalf("outage = %v..%v, want %v..now", o.from, o.to, t0)
	}
}

func TestPullerRecordsOutageAfterAgentError(t *testing.T) {
	items := make(chan item)
	agent := newFakeAgent(items)
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")
	deliver(t, f, line(t0.Add(-time.Second), "L1"))
	h.clock.Advance(10 * time.Second)
	items <- item{err: errors.New("connection reset")}
	recv(t, h.exited, "follower exit")

	agent.mu.Lock()
	agent.streamsErr = errors.New("agent unreachable")
	agent.mu.Unlock()
	h.clock.Advance(5 * time.Minute)
	h.tickers.discover(t)
	h.tickers.discover(t)
	none(t, agent.follows, "follow while the agent is unreachable")

	agent.mu.Lock()
	agent.streamsErr = nil
	agent.mu.Unlock()
	h.tickers.discover(t)
	recv(t, agent.follows, "follow after reconnect")
	o := recv(t, h.cursors.outages, "outage")
	if !o.from.Equal(t0) || !o.to.Equal(t0.Add(5*time.Minute+10*time.Second)) {
		t.Fatalf("outage = %v..%v, want %v..now", o.from, o.to, t0)
	}
}

// R20: a follower that is slow to stop must not hold up discovery, and its
// stream is not followed again until it has fully exited.
func TestPullerDiscoveryDoesNotWaitForStoppingFollower(t *testing.T) {
	worker := agentapi.Stream{ID: "afraz-prod-worker-1", Project: "afraz-prod", Service: "worker", Container: "afraz-prod-worker-1", Running: true}
	jobs := agentapi.Stream{ID: "afraz-prod-jobs-1", Project: "afraz-prod", Service: "jobs", Container: "afraz-prod-jobs-1", Running: true}
	agent := newFakeAgent()
	agent.setStreams(webStream, worker)
	h := newHarness(t, agent)
	h.start(t)
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release) // runs before the harness stop

	follows := map[string]follow{}
	for range 2 {
		f := recv(t, agent.follows, "initial follow")
		follows[f.id] = f
	}
	deliver(t, follows[webStream.ID], line(t0.Add(-time.Second), "L1")) // its final save will block
	h.cursors.mu.Lock()
	h.cursors.gate = gate
	h.cursors.mu.Unlock()

	agent.setStreams(worker, jobs)
	h.tickers.discover(t)
	if f := recv(t, agent.follows, "follow of the new stream"); f.id != jobs.ID {
		t.Fatalf("followed %s, want %s", f.id, jobs.ID)
	}
	recv(t, follows[webStream.ID].stream.ctx.Done(), "removed follower cancelled")

	agent.setStreams(webStream, worker, jobs)
	h.clock.Advance(defaultRetryDelay)
	h.tickers.discover(t)
	h.tickers.discover(t)
	none(t, agent.follows, "follow while the previous follower is stopping")

	release()
	if id := recv(t, h.exited, "follower exit"); id != webStream.ID {
		t.Fatalf("exited %s, want %s", id, webStream.ID)
	}
	h.clock.Advance(defaultRetryDelay)
	h.tickers.discover(t)
	if f := recv(t, agent.follows, "re-follow"); f.id != webStream.ID {
		t.Fatalf("followed %s, want %s", f.id, webStream.ID)
	}
}

// A line the client skipped as oversized must not end the follow: later lines
// arrive, the cursor moves past it, and skips are logged at most once a minute.
func TestPullerSkipsOversizedLineAndKeepsFollowing(t *testing.T) {
	items := make(chan item)
	agent := newFakeAgent(items)
	h := newHarness(t, agent)
	h.start(t)
	f := recv(t, agent.follows, "follow")

	l1, l2 := t0.Add(-2*time.Second), t0.Add(-time.Second)
	tooLong := item{err: agentapi.ErrLineTooLong}
	deliver(t, f, line(l1, "L1"))
	deliver(t, f, tooLong)
	deliver(t, f, tooLong)
	deliver(t, f, line(l2, "L2"))
	h.clock.Advance(2 * time.Second)
	h.tickers.tick(t)
	if got := recv(t, h.cursors.saves, "save"); !got.Time.Equal(l2) || got.SameTimeCount != 1 {
		t.Fatalf("cursor = %+v, want past the skipped line at %v", got, l2)
	}
	none(t, h.exited, "follower exit")
	none(t, agent.follows, "re-follow")
	if n := strings.Count(h.log.String(), "skipped oversized log line"); n != 1 {
		t.Fatalf("logged %d times within a minute, want 1:\n%s", n, h.log.String())
	}

	h.clock.Advance(time.Minute)
	deliver(t, f, tooLong)
	out := h.log.String()
	if n := strings.Count(out, "skipped oversized log line"); n != 2 || !strings.Contains(out, "skipped=2") ||
		!strings.Contains(out, "stream="+webStream.ID) {
		t.Fatalf("want a second record counting 2 skips:\n%s", out)
	}
	h.stop()
	got := h.texts(t)
	if strings.Join(got, ",") != "L1,L2" {
		t.Fatalf("sink saw %q, want L1,L2", got)
	}
}
