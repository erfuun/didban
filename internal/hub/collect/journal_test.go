package collect

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/logs"
)

type recordSink struct {
	mu  sync.Mutex
	got []logs.Event
	st  []agentapi.Stream
}

func (r *recordSink) Handle(_ context.Context, _ string, s agentapi.Stream, ev logs.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, ev)
	r.st = append(r.st, s)
}

func TestJournaldLinesAreEventsOfTheirOwn(t *testing.T) {
	sink := &recordSink{}
	st := agentapi.Stream{ID: "unit:pg.service", Source: "journald", Running: true}
	f := &follower{p: &Puller{Sink: sink}, host: "risdb", s: st, sinkCtx: context.Background()}
	f.asm = logs.NewAssembler(func(ev logs.Event) { t.Errorf("the assembler must not see journald lines: %+v", ev) }, time.Second)

	at := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	// Lines that look like the start and the continuation of a Python traceback
	// are still separate entries: journald already joined what belongs together.
	f.add(agentapi.LogLine{Time: at, Stream: "stderr", Level: "error", Text: "2026-12-02 03:00:00,000 ERROR django.request boom"})
	f.add(agentapi.LogLine{Time: at.Add(time.Second), Stream: "stdout", Level: "info", Text: "  File \"x.py\", line 1"})
	f.add(agentapi.LogLine{Time: at.Add(2 * time.Second), Stream: "stdout", Text: "no level given"})

	if len(sink.got) != 3 {
		t.Fatalf("events = %d, want 3", len(sink.got))
	}
	if sink.got[0].Level != logs.Error || sink.got[1].Level != logs.Info || sink.got[2].Level != logs.Unknown {
		t.Errorf("levels = %v %v %v", sink.got[0].Level, sink.got[1].Level, sink.got[2].Level)
	}
	if sink.got[0].Text() != "2026-12-02 03:00:00,000 ERROR django.request boom" || sink.got[0].Format != logs.FormatNone {
		t.Errorf("event = %+v", sink.got[0])
	}
	if sink.st[0].Source != "journald" {
		t.Errorf("stream = %+v", sink.st[0])
	}
	if f.cur.Time != at.Add(2*time.Second) || f.cur.SameTimeCount != 1 {
		t.Errorf("the cursor must advance like any stream: %+v", f.cur)
	}
}

func TestJournaldSkipsLinesAlreadyIngested(t *testing.T) {
	sink := &recordSink{}
	at := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	f := &follower{p: &Puller{Sink: sink}, host: "risdb", s: agentapi.Stream{Source: "journald"}, sinkCtx: context.Background()}
	f.asm = logs.NewAssembler(func(logs.Event) {}, time.Second)
	f.from.Time, f.skip, f.dedupe = at, 2, true // two entries at this microsecond were stored before

	for _, text := range []string{"seen 1", "seen 2", "new at the same time", "later"} {
		ts := at
		if text == "later" {
			ts = at.Add(time.Millisecond)
		}
		f.add(agentapi.LogLine{Time: ts, Text: text})
	}
	var got []string
	for _, e := range sink.got {
		got = append(got, e.Text())
	}
	if strings.Join(got, "|") != "new at the same time|later" {
		t.Errorf("events = %v", got)
	}
}

func TestJournalEventCapsAndCleansText(t *testing.T) {
	ev := journalEvent(agentapi.LogLine{Text: strings.Repeat("a", agentapi.MaxLineText+5) + "\xff", Level: "warning"})
	if !ev.Truncated || len(ev.Text()) != agentapi.MaxLineText || ev.Level != logs.Warning {
		t.Errorf("long = %d bytes, truncated %v, level %v", len(ev.Text()), ev.Truncated, ev.Level)
	}
	if ev := journalEvent(agentapi.LogLine{Text: "bad \xff byte"}); ev.Text() != "bad � byte" {
		t.Errorf("text = %q", ev.Text())
	}
}
