package logs

import (
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"didban/internal/agentapi"
)

// Memory-safety bounds: request paths in logs are attacker-controlled.
const (
	maxEventLines = 500
	maxEventBytes = 64 * 1024
	maxLineBytes  = 64 * 1024
	lineSuffix    = " … [truncated]"
)

// streamState is the open event of one stream. Once truncated, further lines
// are only counted (dropped), so state size is bounded by the caps.
type streamState struct {
	ev      Event
	bytes   int
	dropped int
	last    time.Time // Docker time of the last line added
}

// Assembler joins physical lines into Events, one open event per stream.
//
// Add, Tick and Flush are safe for concurrent use. emit is always called
// outside the internal lock, so it may call back into the Assembler; events
// from concurrent callers may be emitted in any relative order.
type Assembler struct {
	emit    func(Event)
	idle    time.Duration
	mu      sync.Mutex
	streams map[string]*streamState
}

// NewAssembler returns an Assembler that flushes events idle for longer than idle.
func NewAssembler(emit func(Event), idle time.Duration) *Assembler {
	return &Assembler{emit: emit, idle: idle, streams: map[string]*streamState{}}
}

// sanitize makes a line valid UTF-8 and bounds it to maxLineBytes. Cutting the
// raw input first keeps the cost bounded for huge lines.
func sanitize(s string) (string, bool) {
	cut := false
	if len(s) > maxLineBytes {
		s, cut = s[:maxLineBytes], true
	}
	s = strings.ToValidUTF8(s, "�")
	if len(s) > maxLineBytes {
		n := maxLineBytes
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s, cut = s[:n], true
	}
	if cut {
		s += lineSuffix
	}
	return s, cut
}

// Add feeds one line; completed events are emitted.
func (a *Assembler) Add(line agentapi.LogLine) {
	text, cut := sanitize(line.Text)
	f, lvl, start := Classify(text)

	var out []Event
	a.mu.Lock()
	st := a.streams[line.Stream]
	switch {
	case st != nil && !start && st.ev.Format.acceptsContinuation():
		st.last = line.Time
		st.append(text, cut)
	default:
		if st != nil {
			out = append(out, st.finish())
			delete(a.streams, line.Stream)
		}
		ev := Event{Time: line.Time, Stream: line.Stream, Lines: []string{text}, Level: lvl, Format: f, Truncated: cut}
		if f.acceptsContinuation() {
			a.streams[line.Stream] = &streamState{ev: ev, bytes: len(text), last: line.Time}
		} else {
			out = append(out, ev)
		}
	}
	a.mu.Unlock()
	a.send(out)
}

func (s *streamState) append(text string, cut bool) {
	// Once truncated, further lines are counted, never stored.
	if s.ev.Truncated || len(s.ev.Lines) >= maxEventLines || s.bytes+len(text)+1 > maxEventBytes {
		s.ev.Truncated = true
		s.dropped++
		return
	}
	s.ev.Lines = append(s.ev.Lines, text)
	s.bytes += len(text) + 1
	if cut {
		s.ev.Truncated = true
	}
}

func (s *streamState) finish() Event {
	if s.dropped > 0 {
		s.ev.Lines = append(s.ev.Lines, fmt.Sprintf("… %d more lines truncated", s.dropped))
	}
	return s.ev
}

// Tick flushes events whose last line is older than the idle duration,
// measured against now. now and line times must share a clock (Docker time).
func (a *Assembler) Tick(now time.Time) {
	var out []Event
	a.mu.Lock()
	for k, st := range a.streams {
		if now.Sub(st.last) > a.idle {
			out = append(out, st.finish())
			delete(a.streams, k)
		}
	}
	a.mu.Unlock()
	a.send(out)
}

// Flush emits every open event.
func (a *Assembler) Flush() {
	var out []Event
	a.mu.Lock()
	for k, st := range a.streams {
		out = append(out, st.finish())
		delete(a.streams, k)
	}
	a.mu.Unlock()
	a.send(out)
}

func (a *Assembler) send(evs []Event) {
	for _, e := range evs {
		a.emit(e)
	}
}
