package collect

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/errgroup"
	"didban/internal/hub/live"
	"didban/internal/hub/loki"
	"didban/internal/hub/store"
	"didban/internal/logs"
)

var (
	_ LokiAdder     = (*loki.Pusher)(nil)
	_ ErrorRecorder = (*store.Store)(nil)
	_ EventSink     = (*Sink)(nil)
)

type fakeLoki struct {
	mu      sync.Mutex
	ok      bool
	entries []loki.Entry
}

func (f *fakeLoki) Add(e loki.Entry) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	return f.ok
}

type fakeRecorder struct {
	mu  sync.Mutex
	err error
	got []store.Occurrence
}

func (f *fakeRecorder) RecordError(_ context.Context, o store.Occurrence) (store.ErrorGroup, store.Change, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, o)
	return store.ErrorGroup{}, store.ChangeNone, f.err
}

var sinkStream = agentapi.Stream{ID: "afraz-prod-web-1", Project: "afraz-prod", Service: "web", Container: "afraz-prod-web-1", Running: true}

func errorEvent() logs.Event {
	return logs.Event{
		Time:   time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC),
		Stream: "stderr",
		Lines:  []string{"2026-11-27 09:00:00,000 ERROR django.request secret-request-body 42"},
		Level:  logs.Error,
		Format: logs.FormatDjango,
	}
}

type sinkFixture struct {
	sink *Sink
	loki *fakeLoki
	rec  *fakeRecorder
	live <-chan LogEvent
	log  *bytes.Buffer
}

func newSinkFixture(t *testing.T, lokiOK bool, recErr error) sinkFixture {
	t.Helper()
	var buf bytes.Buffer
	fx := sinkFixture{
		loki: &fakeLoki{ok: lokiOK},
		rec:  &fakeRecorder{err: recErr},
		log:  &buf,
	}
	fan := &live.Fanout[LogEvent]{}
	ch, unsub := fan.Subscribe(8)
	t.Cleanup(unsub)
	fx.live = ch
	fx.sink = &Sink{Loki: fx.loki, Errors: fx.rec, Live: fan, Opt: errgroup.Options{},
		Log: slog.New(slog.NewTextHandler(&buf, nil))}
	return fx
}

func (fx sinkFixture) published(t *testing.T) LogEvent {
	t.Helper()
	select {
	case ev := <-fx.live:
		return ev
	default:
		t.Fatal("no live event published")
		return LogEvent{}
	}
}

func TestSinkRecordsErrorWhenLokiFull(t *testing.T) {
	fx := newSinkFixture(t, false, nil)
	ev := errorEvent()
	fx.sink.Handle(t.Context(), "risweb", sinkStream, ev)

	if len(fx.rec.got) != 1 {
		t.Fatalf("RecordError calls = %d, want 1", len(fx.rec.got))
	}
	fp, _ := errgroup.Compute(sinkStream.Project, ev, errgroup.Options{})
	want := store.Occurrence{Key: fp.Key, Title: fp.Title, Project: "afraz-prod", Service: "web",
		Host: "risweb", Container: "afraz-prod-web-1", Time: ev.Time}
	if got := fx.rec.got[0]; got != want {
		t.Fatalf("occurrence = %+v, want %+v", got, want)
	}
	if len(fx.loki.entries) != 1 {
		t.Fatalf("Loki.Add calls = %d, want 1", len(fx.loki.entries))
	}
	e := fx.loki.entries[0]
	wantLabels := loki.Labels{Host: "risweb", Project: "afraz-prod", Service: "web", Container: "afraz-prod-web-1", Source: "docker"}
	if e.Labels != wantLabels || !e.Time.Equal(ev.Time) || e.Line != ev.Text() {
		t.Fatalf("entry = %+v", e)
	}
	if e.Meta["level"] != "error" || e.Meta["fingerprint"] != fp.Key || len(e.Meta) != 2 {
		t.Fatalf("meta = %v", e.Meta)
	}
	got := fx.published(t)
	if got.Fingerprint != fp.Key || got.Level != "error" || got.Text != ev.Text() ||
		got.Host != "risweb" || got.Container != "afraz-prod-web-1" || !got.Time.Equal(ev.Time) {
		t.Fatalf("live event = %+v", got)
	}
}

func TestSinkSkipsNonErrors(t *testing.T) {
	fx := newSinkFixture(t, true, nil)
	ev := logs.Event{Time: time.Now(), Stream: "stdout", Lines: []string{"2026-11-27 09:00:00,000 INFO app ready"},
		Level: logs.Info, Format: logs.FormatDjango}
	fx.sink.Handle(t.Context(), "risweb", sinkStream, ev)

	if len(fx.rec.got) != 0 {
		t.Fatalf("RecordError called for an info event")
	}
	if len(fx.loki.entries) != 1 {
		t.Fatalf("Loki.Add calls = %d, want 1", len(fx.loki.entries))
	}
	if m := fx.loki.entries[0].Meta; m["level"] != "info" || len(m) != 1 {
		t.Fatalf("meta = %v, want only level", m)
	}
	if got := fx.published(t); got.Fingerprint != "" || got.Level != "info" {
		t.Fatalf("live event = %+v", got)
	}
}

func TestSinkContinuesWhenRecordErrorFails(t *testing.T) {
	fx := newSinkFixture(t, true, errors.New("database is locked"))
	fx.sink.Handle(t.Context(), "risweb", sinkStream, errorEvent())

	if len(fx.loki.entries) != 1 {
		t.Fatalf("Loki.Add must still run after a RecordError failure")
	}
	fx.published(t)
	out := fx.log.String()
	if !strings.Contains(out, "database is locked") {
		t.Fatalf("failure not logged: %q", out)
	}
	if strings.Contains(out, "secret-request-body") {
		t.Fatalf("log leaked line text: %q", out)
	}
}

// Containers without compose labels have no project or service, which the
// error store rejects; such events still reach Loki and the live view.
func TestSinkSkipsErrorGroupWithoutProject(t *testing.T) {
	fx := newSinkFixture(t, true, nil)
	plain := agentapi.Stream{ID: "adhoc", Container: "adhoc", Running: true}
	fx.sink.Handle(t.Context(), "risweb", plain, errorEvent())

	if len(fx.rec.got) != 0 {
		t.Fatal("RecordError must be skipped without project and service")
	}
	if len(fx.loki.entries) != 1 {
		t.Fatal("Loki.Add must still run")
	}
	fx.published(t)
	if fx.log.Len() != 0 {
		t.Fatalf("unexpected log output: %q", fx.log.String())
	}
}
