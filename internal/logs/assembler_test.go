package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"didban/internal/agentapi"
)

var base = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

type collector struct{ events []Event }

func (c *collector) emit(e Event) { c.events = append(c.events, e) }

func fixture(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "logs", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func feed(a *Assembler, stream string, lines []string) {
	for i, l := range lines {
		a.Add(agentapi.LogLine{Time: base.Add(time.Duration(i) * 10 * time.Millisecond), Stream: stream, Text: l})
	}
}

func TestAssemblerJoinsDjangoTraceback(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	feed(a, "stdout", fixture(t, "afraz-web.log"))
	a.Flush()
	if len(c.events) != 3 {
		t.Fatalf("want 3 events, got %d", len(c.events))
	}
	e := c.events[1]
	if e.Level != Error || e.Format != FormatDjango || e.Truncated {
		t.Fatalf("unexpected event: %+v", e)
	}
	if last := e.Lines[len(e.Lines)-1]; last != "KeyError: 'org_unit'" {
		t.Fatalf("last line %q", last)
	}
	if !e.Time.Equal(base.Add(10 * time.Millisecond)) {
		t.Fatalf("event time %v is not the first line's time", e.Time)
	}
}

func TestAssemblerJoinsCeleryTraceback(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	feed(a, "stderr", fixture(t, "celery-worker.log"))
	a.Flush()
	if len(c.events) != 3 || c.events[1].Format != FormatCelery || c.events[1].Level != Error {
		t.Fatalf("unexpected events: %+v", c.events)
	}
	if !strings.HasSuffix(c.events[1].Text(), "ValueError: bad channel") {
		t.Fatalf("traceback not joined: %q", c.events[1].Text())
	}
}

func TestAssemblerSplitsConsecutiveStarts(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	feed(a, "stdout", []string{
		"2026-11-27 10:00:00,123 INFO a.b one",
		"2026-11-27 10:00:00,124 INFO a.b two",
	})
	a.Flush()
	if len(c.events) != 2 {
		t.Fatalf("want 2 events, got %d", len(c.events))
	}
}

func TestAssemblerAccessLinesAreSingle(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	feed(a, "stdout", []string{
		`203.0.113.7 - - [27/Nov/2026:10:00:00 +0000] "GET /cartable/ HTTP/1.1" 502 157 "-" "x" "-"`,
		"stray continuation-looking line",
	})
	a.Flush()
	if len(c.events) != 2 {
		t.Fatalf("want 2 events, got %d", len(c.events))
	}
	if c.events[0].Level != Error || c.events[0].Format != FormatAccess {
		t.Fatalf("first event: %+v", c.events[0])
	}
	if c.events[1].Format != FormatNone || c.events[1].Level != Unknown {
		t.Fatalf("second event: %+v", c.events[1])
	}
}

func TestAssemblerFlushesOnIdle(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, 2*time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "2026-11-27 10:00:00,123 ERROR a.b boom"})
	a.Tick(base.Add(time.Second))
	if len(c.events) != 0 {
		t.Fatalf("flushed too early: %d", len(c.events))
	}
	a.Tick(base.Add(2*time.Second + 100*time.Millisecond))
	if len(c.events) != 1 {
		t.Fatalf("want 1 event after idle, got %d", len(c.events))
	}
	a.Tick(base.Add(time.Hour))
	if len(c.events) != 1 {
		t.Fatal("event emitted twice")
	}
}

func TestAssemblerIdleUsesLastLineTime(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, 2*time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "2026-11-27 10:00:00,123 ERROR a.b boom"})
	a.Add(agentapi.LogLine{Time: base.Add(3 * time.Second), Stream: "stdout", Text: "Traceback (most recent call last):"})
	a.Tick(base.Add(4 * time.Second))
	if len(c.events) != 0 {
		t.Fatal("idle must be measured from the last added line")
	}
}

func TestAssemblerCapsLines(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "2026-11-27 10:00:00,123 ERROR a.b boom"})
	for i := 0; i < 599; i++ {
		a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "  frame"})
	}
	a.Flush()
	if len(c.events) != 1 {
		t.Fatalf("want 1 event, got %d", len(c.events))
	}
	e := c.events[0]
	if len(e.Lines) != 501 || !e.Truncated {
		t.Fatalf("lines=%d truncated=%v", len(e.Lines), e.Truncated)
	}
	if got := e.Lines[500]; got != "… 100 more lines truncated" {
		t.Fatalf("marker %q", got)
	}
}

func TestAssemblerCapsBytesAndStopsStoring(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "2026-11-27 10:00:00,123 ERROR a.b boom"})
	big := strings.Repeat("x", 10*1024)
	for i := 0; i < 20; i++ {
		a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: big})
	}
	// After truncation even a tiny line is only counted.
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "tiny"})
	a.Flush()
	e := c.events[0]
	if !e.Truncated || len(e.Text()) > 64*1024+100 {
		t.Fatalf("truncated=%v len=%d", e.Truncated, len(e.Text()))
	}
	if strings.Contains(e.Text(), "tiny") {
		t.Fatal("lines after truncation must not be stored")
	}
	if !strings.HasSuffix(e.Text(), "more lines truncated") {
		t.Fatalf("missing marker: %q", e.Lines[len(e.Lines)-1])
	}
}

func TestAssemblerTruncatesHugeLine(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "2026-11-27 10:00:00,123 ERROR a.b " + strings.Repeat("é", 512*1024)})
	a.Flush()
	txt := c.events[0].Text()
	if len(txt) > 64*1024+len(" … [truncated]") {
		t.Fatalf("len %d", len(txt))
	}
	if !strings.HasSuffix(txt, " … [truncated]") || !utf8.ValidString(txt) {
		t.Fatal("bad truncation suffix or invalid UTF-8")
	}
}

func TestAssemblerReplacesInvalidUTF8(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: "\xff\xfe abc"})
	a.Flush()
	if !utf8.ValidString(c.events[0].Text()) {
		t.Fatal("invalid UTF-8 kept")
	}
}

func TestAssemblerKeepsStdoutAndStderrApart(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "stderr", Text: "2026-11-27 10:00:00,123 ERROR a.b boom"})
	a.Add(agentapi.LogLine{Time: base, Stream: "stderr", Text: "Traceback (most recent call last):"})
	a.Add(agentapi.LogLine{Time: base, Stream: "stdout", Text: `1.2.3.4 - - [27/Nov/2026:10:00:00 +0000] "GET / HTTP/1.1" 200 1 "-" "x"`})
	a.Add(agentapi.LogLine{Time: base, Stream: "stderr", Text: "KeyError: 'x'"})
	a.Flush()
	if len(c.events) != 2 {
		t.Fatalf("want 2 events, got %d", len(c.events))
	}
	for _, e := range c.events {
		if e.Stream == "stderr" && len(e.Lines) != 3 {
			t.Fatalf("stderr event has %d lines", len(e.Lines))
		}
		if e.Stream == "stdout" && e.Format != FormatAccess {
			t.Fatalf("stdout event: %+v", e)
		}
	}
}

func TestAssemblerFlushesOpenEventOnNewStart(t *testing.T) {
	c := &collector{}
	a := NewAssembler(c.emit, time.Second)
	feed(a, "stdout", fixture(t, "gunicorn.log"))
	a.Flush()
	if len(c.events) != 4 {
		t.Fatalf("want 4 events, got %d", len(c.events))
	}
	if c.events[0].Format != FormatGunicorn || c.events[0].Level != Critical {
		t.Fatalf("first: %+v", c.events[0])
	}
	if c.events[3].Format != FormatAccess || c.events[3].Level != Error {
		t.Fatalf("last: %+v", c.events[3])
	}
}

func TestAssemblerStateDoesNotLinger(t *testing.T) {
	a := NewAssembler(func(Event) {}, time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "s1", Text: "2026-11-27 10:00:00,123 INFO a.b x"})
	a.Flush()
	if len(a.streams) != 0 {
		t.Fatalf("stream state kept after flush: %d", len(a.streams))
	}
}

func TestAssemblerEmitMayReenter(t *testing.T) {
	var a *Assembler
	a = NewAssembler(func(Event) { a.Tick(base) }, time.Second)
	a.Add(agentapi.LogLine{Time: base, Stream: "s", Text: "2026-11-27 10:00:00,123 INFO a.b x"})
	a.Flush() // must not deadlock
}

func TestClassifyLevels(t *testing.T) {
	cases := []struct {
		in    string
		f     Format
		l     Level
		start bool
	}{
		{"2026-11-27 10:00:00,123 ERROR django.request Internal Server Error: /x/", FormatDjango, Error, true},
		{"2026-11-27 10:00:00,123 DEBUG a.b x", FormatDjango, Debug, true},
		{"[2026-11-27 10:00:00 +0000] [57] [CRITICAL] WORKER TIMEOUT (pid:57)", FormatGunicorn, Critical, true},
		{"[2026-11-27 10:00:00 +0000] [1] [INFO] Starting gunicorn", FormatGunicorn, Info, true},
		{"[2026-11-27 10:00:10,200: WARNING/MainProcess] slow", FormatCelery, Warning, true},
		{`1.2.3.4 - - [27/Nov/2026:10:00:00 +0000] "GET / HTTP/1.1" 502 157 "-" "x"`, FormatAccess, Error, true},
		{`1.2.3.4 - - [27/Nov/2026:10:00:00 +0000] "GET / HTTP/1.1" 404 157 "-" "x"`, FormatAccess, Info, true},
		{"2026/11/27 10:00:00 [warn] 29#29: x", FormatNginxError, Warning, true},
		{"2026/11/27 10:00:00 [error] 29#29: x", FormatNginxError, Error, true},
		{"2026/11/27 10:00:00 [emerg] 29#29: x", FormatNginxError, Critical, true},
		{"2026/11/27 10:00:00 [notice] 29#29: x", FormatNginxError, Info, true},
		{"1:M 27 Nov 2026 10:00:00.123 * Ready", FormatNone, Unknown, false},
		{"Traceback (most recent call last):", FormatNone, Unknown, false},
	}
	for _, tc := range cases {
		f, l, start := Classify(tc.in)
		if f != tc.f || l != tc.l || start != tc.start {
			t.Errorf("%q: got %v/%v/%v want %v/%v/%v", tc.in, f, l, start, tc.f, tc.l, tc.start)
		}
	}
}

func TestStartFields(t *testing.T) {
	cases := []struct {
		in      string
		f       Format
		l       Level
		logger  string
		message string
		ok      bool
	}{
		{"2026-11-27 10:00:05,456 ERROR django.request Internal Server Error: /x/", FormatDjango, Error, "django.request", "Internal Server Error: /x/", true},
		{"[2026-11-27 10:00:00 +0000] [57] [CRITICAL] WORKER TIMEOUT (pid:57)", FormatGunicorn, Critical, "", "WORKER TIMEOUT (pid:57)", true},
		{"[2026-11-27 10:00:10,200: ERROR/ForkPoolWorker-1] Task a.b[u] raised unexpected: ValueError('x')", FormatCelery, Error, "ForkPoolWorker-1", "Task a.b[u] raised unexpected: ValueError('x')", true},
		{"2026/11/27 10:00:00 [error] 29#29: *1 connect() failed", FormatNginxError, Error, "", "29#29: *1 connect() failed", true},
		{`1.2.3.4 - - [27/Nov/2026:10:00:00 +0000] "GET /a?b=1 HTTP/1.1" 502 157 "-" "x"`, FormatAccess, Error, "", "GET /a?b=1 HTTP/1.1", true},
		{"plain line", FormatNone, Unknown, "", "", false},
	}
	for _, tc := range cases {
		f, l, logger, msg, ok := StartFields(tc.in)
		if f != tc.f || l != tc.l || logger != tc.logger || msg != tc.message || ok != tc.ok {
			t.Errorf("%q: got %v/%v/%q/%q/%v", tc.in, f, l, logger, msg, ok)
		}
	}
}

func TestParseAccess(t *testing.T) {
	m, p, s, ok := ParseAccess(`1.2.3.4 - - [27/Nov/2026:10:00:00 +0000] "POST /api/x/?q=1 HTTP/1.1" 500 9 "-" "x"`)
	if !ok || m != "POST" || p != "/api/x/?q=1" || s != 500 {
		t.Fatalf("got %q %q %d %v", m, p, s, ok)
	}
	if _, _, _, ok := ParseAccess("2026-11-27 10:00:00,123 INFO a.b x"); ok {
		t.Fatal("non-access line parsed")
	}
}

func TestLevelHelpers(t *testing.T) {
	if l, ok := ParseLevel("WARNING"); !ok || l != Warning {
		t.Fatal("ParseLevel upper")
	}
	if l, ok := ParseLevel("critical"); !ok || l != Critical {
		t.Fatal("ParseLevel lower")
	}
	if _, ok := ParseLevel("nope"); ok {
		t.Fatal("ParseLevel accepted junk")
	}
	if !Error.IsError() || !Critical.IsError() || Warning.IsError() {
		t.Fatal("IsError")
	}
	if Unknown.String() != "unknown" || Critical.String() != "critical" {
		t.Fatal("String")
	}
}

func TestFormatString(t *testing.T) {
	cases := map[Format]string{FormatNone: "none", FormatDjango: "django", FormatGunicorn: "gunicorn",
		FormatCelery: "celery", FormatAccess: "access", FormatNginxError: "nginx-error", Format(99): "none"}
	for f, want := range cases {
		if got := f.String(); got != want {
			t.Errorf("Format(%d).String() = %q, want %q", f, got, want)
		}
	}
}
