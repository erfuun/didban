package errgroup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"didban/internal/agentapi"
	"didban/internal/logs"
)

var opt = Options{AppRoots: []string{"/app/"}, GroupAccess500: []string{"scholaratlas-prod"}}

func assemble(t *testing.T, lines []string) []logs.Event {
	t.Helper()
	var evs []logs.Event
	a := logs.NewAssembler(func(e logs.Event) { evs = append(evs, e) }, time.Second)
	base := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	for i, l := range lines {
		a.Add(agentapi.LogLine{Time: base.Add(time.Duration(i) * time.Millisecond), Stream: "stdout", Text: l})
	}
	a.Flush()
	return evs
}

func fixture(t *testing.T, name string) []logs.Event {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "logs", name))
	if err != nil {
		t.Fatal(err)
	}
	return assemble(t, strings.Split(strings.TrimRight(string(b), "\n"), "\n"))
}

func django(msg string, body ...string) []string {
	return append([]string{"2026-11-27 10:00:05,456 ERROR django.request " + msg}, body...)
}

func one(t *testing.T, lines []string) logs.Event {
	t.Helper()
	evs := assemble(t, lines)
	if len(evs) != 1 {
		t.Fatalf("want 1 event, got %d", len(evs))
	}
	return evs[0]
}

func mustCompute(t *testing.T, project string, ev logs.Event, o Options) Fingerprint {
	t.Helper()
	fp, ok := Compute(project, ev, o)
	if !ok {
		t.Fatalf("Compute returned false for %q", ev.Lines[0])
	}
	return fp
}

func TestTracebackGroupsByAppFrame(t *testing.T) {
	ev := fixture(t, "afraz-web.log")[1]
	fp := mustCompute(t, "afraz-prod", ev, opt)
	// The fixture's innermost application frame is the selector, not the view.
	if want := "KeyError: 'org_unit' (apps.cartable.selectors:scope_for)"; fp.Title != want {
		t.Fatalf("title = %q, want %q", fp.Title, want)
	}
	if len(fp.Key) != 16 {
		t.Fatalf("key = %q", fp.Key)
	}
}

func TestAppFrameBeatsInnerLibraryFrame(t *testing.T) {
	ev := one(t, django("boom",
		"Traceback (most recent call last):",
		`  File "/app/apps/cartable/views.py", line 42, in inbox`,
		`  File "/app/.venv/lib/python3.12/site-packages/django/db/utils.py", line 9, in inner`,
		"KeyError: 'org_unit'"))
	fp := mustCompute(t, "afraz-prod", ev, opt)
	if want := "KeyError: 'org_unit' (apps.cartable.views:inbox)"; fp.Title != want {
		t.Fatalf("title = %q, want %q", fp.Title, want)
	}
}

func TestSameErrorDifferentIDsSameKey(t *testing.T) {
	mk := func(id, msg string) logs.Event {
		return one(t, django("Internal Server Error: /x/"+id+"/",
			"Traceback (most recent call last):",
			`  File "/app/apps/cartable/views.py", line 42, in inbox`,
			"    run()",
			"KeyError: '"+msg+"'"))
	}
	a := mustCompute(t, "afraz-prod", mk("1", "alpha"), opt)
	b := mustCompute(t, "afraz-prod", mk("2", "beta"), opt)
	if a.Key != b.Key {
		t.Fatalf("keys differ: %s vs %s", a.Key, b.Key)
	}
	if c := mustCompute(t, "other", mk("1", "alpha"), opt); c.Key == a.Key {
		t.Fatal("project must be part of the key")
	}
}

func TestLibraryOnlyTracebackUsesInnermostFrame(t *testing.T) {
	ev := one(t, django("boom",
		"Traceback (most recent call last):",
		`  File "/app/.venv/lib/python3.12/site-packages/django/core/handlers/base.py", line 1, in outer`,
		`  File "/app/.venv/lib/python3.12/site-packages/django/db/utils.py", line 9, in inner`,
		"django.db.utils.OperationalError: connection refused"))
	fp := mustCompute(t, "afraz-prod", ev, opt)
	want := "django.db.utils.OperationalError: connection refused (django.db.utils:inner)"
	if fp.Title != want {
		t.Fatalf("title = %q, want %q", fp.Title, want)
	}
}

func TestChainedTracebackUsesLastBlock(t *testing.T) {
	ev := one(t, django("boom",
		"Traceback (most recent call last):",
		`  File "/app/apps/a/first.py", line 1, in one`,
		"ValueError: first",
		"",
		"During handling of the above exception, another exception occurred:",
		"",
		"Traceback (most recent call last):",
		`  File "/app/apps/a/second.py", line 2, in two`,
		"RuntimeError: second",
		"… 3 more lines truncated"))
	fp := mustCompute(t, "afraz-prod", ev, opt)
	if want := "RuntimeError: second (apps.a.second:two)"; fp.Title != want {
		t.Fatalf("title = %q, want %q", fp.Title, want)
	}
}

func TestTracebackWithoutExceptionLineFallsThrough(t *testing.T) {
	ev := logs.Event{Level: logs.Error, Format: logs.FormatDjango, Lines: django("boom",
		"Traceback (most recent call last):",
		`  File "/app/apps/a/x.py", line 2, in two`,
		"… 5 more lines truncated")}
	fp := mustCompute(t, "afraz-prod", ev, opt)
	if fp.Title != "boom" {
		t.Fatalf("title = %q", fp.Title)
	}
}

func TestAppRootsBoundaryAndSlash(t *testing.T) {
	ev := one(t, django("boom",
		"Traceback (most recent call last):",
		`  File "/app/apps/a/x.py", line 2, in inner`,
		`  File "/application/y.py", line 2, in outer`,
		"ValueError: v"))
	for _, root := range []string{"/app", "/app/"} {
		// The innermost frame is under /application, which must not match /app.
		fp := mustCompute(t, "p", ev, Options{AppRoots: []string{root}})
		if !strings.HasSuffix(fp.Title, "(apps.a.x:inner)") {
			t.Fatalf("root %q: title = %q", root, fp.Title)
		}
	}
}

func TestTitleCappedRuneSafe(t *testing.T) {
	ev := one(t, django("boom",
		"Traceback (most recent call last):",
		`  File "/app/apps/a/x.py", line 2, in f`,
		"ValueError: "+strings.Repeat("خطا", 300)))
	fp := mustCompute(t, "p", ev, opt)
	if n := utf8.RuneCountInString(fp.Title); n > 200 || !utf8.ValidString(fp.Title) {
		t.Fatalf("runes=%d valid=%v", n, utf8.ValidString(fp.Title))
	}
}

func TestWorkerTimeoutGroup(t *testing.T) {
	var ev logs.Event
	for _, e := range fixture(t, "gunicorn.log") {
		if strings.Contains(e.Text(), "WORKER TIMEOUT") {
			ev = e
		}
	}
	fp := mustCompute(t, "afraz-prod", ev, opt)
	if fp.Title != "Gunicorn worker timeout" {
		t.Fatalf("title = %q", fp.Title)
	}
}

func TestAccess500SkippedUnlessProjectListed(t *testing.T) {
	line := func(status string) logs.Event {
		return one(t, []string{`172.18.0.5 - - [27/Nov/2026:10:00:03 +0000] "POST /api/forms/42/submit/?a=1 HTTP/1.1" ` + status + ` 145 "-" "x"`})
	}
	if _, ok := Compute("afraz-prod", line("500"), opt); ok {
		t.Fatal("afraz-prod 500 must be skipped")
	}
	fp := mustCompute(t, "scholaratlas-prod", line("500"), opt)
	if fp.Title != "HTTP 500 POST /api/forms/<n>/submit/" {
		t.Fatalf("title = %q", fp.Title)
	}
	mustCompute(t, "afraz-prod", line("502"), opt)
}

func TestOtherErrorUsesLoggerAndNormalizedMessage(t *testing.T) {
	mk := func(msg string) logs.Event { return one(t, django(msg)) }
	a := mustCompute(t, "p", mk("Failed order 123 for 'bob'"), opt)
	b := mustCompute(t, "p", mk("Failed order 456 for 'amy'"), opt)
	if a.Key != b.Key || a.Title != "Failed order <n> for <s>" {
		t.Fatalf("%+v %+v", a, b)
	}
	// Without a logger name, the format name keys the group.
	ev := one(t, []string{"[2026-11-27 10:00:00 +0000] [1] [ERROR] Worker (pid:57) was sent SIGKILL!"})
	if fp := mustCompute(t, "p", ev, opt); fp.Title != "Worker (pid:<n>) was sent SIGKILL!" {
		t.Fatalf("title = %q", fp.Title)
	}
}

func TestNormalizePath(t *testing.T) {
	if got := NormalizePath("/fa/cartable/123/?page=2"); got != "/fa/cartable/<n>/" {
		t.Fatal(got)
	}
}

func TestNormalizeMessage(t *testing.T) {
	got := NormalizeMessage("id 3f2b8c1e-1111-2222-3333-444455556666 sha deadbeef01 n 7 'x'")
	if want := "id <uuid> sha <hex> n <n> <s>"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestNonErrorReturnsFalse(t *testing.T) {
	ev := fixture(t, "afraz-web.log")[0]
	if _, ok := Compute("afraz-prod", ev, opt); ok {
		t.Fatal("info event must not group")
	}
}

func TestCeleryKeyIgnoresWorkerName(t *testing.T) {
	mk := func(w string) logs.Event {
		return one(t, []string{"[2026-11-27 10:00:00,123: ERROR/" + w + "] Task app.tasks.send[abc] raised unexpected: Boom"})
	}
	a := mustCompute(t, "p", mk("ForkPoolWorker-1"), opt)
	b := mustCompute(t, "p", mk("ForkPoolWorker-2"), opt)
	if a.Key != b.Key {
		t.Fatalf("keys differ: %s vs %s", a.Key, b.Key)
	}
}

func TestNginxErrorRule4(t *testing.T) {
	mk := func(n string) logs.Event {
		return one(t, []string{"2026/11/27 10:00:00 [error] 7#7: *" + n + " upstream timed out"})
	}
	a := mustCompute(t, "p", mk("11"), opt)
	if b := mustCompute(t, "p", mk("22"), opt); a.Key != b.Key || a.Title != "upstream timed out" {
		t.Fatalf("%+v %+v", a, b)
	}
}

// The nginx "pid#tid: *connection " prefix carries no meaning for grouping,
// so neither the title nor the key keeps it.
func TestNginxErrorPrefixStripped(t *testing.T) {
	var ev logs.Event
	for _, e := range fixture(t, "nginx.log") {
		if e.Format == logs.FormatNginxError {
			ev = e
		}
	}
	if len(ev.Lines) == 0 {
		t.Fatal("fixture has no nginx error line")
	}
	a := mustCompute(t, "p", ev, opt)
	if !strings.HasPrefix(a.Title, "connect() failed (<n>: Connection refused) while connecting to upstream") {
		t.Fatalf("title = %q", a.Title)
	}
	other := strings.Replace(ev.Lines[0], "29#29: *1 ", "31#31: *4821 ", 1)
	if b := mustCompute(t, "p", one(t, []string{other}), opt); b.Key != a.Key || b.Title != a.Title {
		t.Fatalf("other worker/connection split the group: %+v vs %+v", b, a)
	}
	// Process-level errors have no connection number.
	boot := one(t, []string{"2026/11/27 10:00:00 [emerg] 1#1: bind() to 0.0.0.0:80 failed"})
	if c := mustCompute(t, "p", boot, opt); c.Title != "bind() to <n>.<n>.<n>.<n>:<n> failed" {
		t.Fatalf("title = %q", c.Title)
	}
	// A message that merely looks similar outside the prefix position is kept.
	mid := one(t, []string{"2026/11/27 10:00:00 [error] upstream 7#7: *3 gone"})
	if c := mustCompute(t, "p", mid, opt); c.Title != "upstream <n>#<n>: *<n> gone" {
		t.Fatalf("title = %q", c.Title)
	}
}

func TestMultiLineExceptionMessageKeepsType(t *testing.T) {
	ev := one(t, django("boom",
		"Traceback (most recent call last):",
		`  File "/app/apps/a/x.py", line 2, in f`,
		"django.db.utils.IntegrityError: duplicate key value",
		"DETAIL:  Key (a)=(1) already exists.",
		"LINE 1: INSERT INTO t",
		"        ^"))
	fp := mustCompute(t, "p", ev, opt)
	if want := "django.db.utils.IntegrityError: duplicate key value (apps.a.x:f)"; fp.Title != want {
		t.Fatalf("title = %q, want %q", fp.Title, want)
	}
}

func TestTruncatedSuffixStrippedFromTitle(t *testing.T) {
	ev := logs.Event{Level: logs.Error, Format: logs.FormatDjango, Lines: django("boom",
		"Traceback (most recent call last):",
		`  File "/app/apps/a/x.py", line 2, in f`,
		"ValueError: long … [truncated]")}
	if fp := mustCompute(t, "p", ev, opt); fp.Title != "ValueError: long (apps.a.x:f)" {
		t.Fatalf("title = %q", fp.Title)
	}
}

func TestTitleCapAt200Runes(t *testing.T) {
	ev := one(t, django(strings.Repeat("خطا", 100)))
	fp := mustCompute(t, "p", ev, opt)
	if n := utf8.RuneCountInString(fp.Title); n != 200 || !utf8.ValidString(fp.Title) {
		t.Fatalf("runes=%d valid=%v", n, utf8.ValidString(fp.Title))
	}
}
