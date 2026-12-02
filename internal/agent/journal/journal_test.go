//go:build !nojournal

package journal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"didban/internal/agentapi"
)

type fakeLister struct {
	us  []agentapi.Unit
	err error
}

func (f fakeLister) Units(context.Context) ([]agentapi.Unit, error) { return f.us, f.err }

func TestStreamsOfferServiceUnitsAlwaysRunning(t *testing.T) {
	s, err := New(fakeLister{us: []agentapi.Unit{
		{Name: "postgresql@16-main.service", Kind: "service", Active: "active"},
		{Name: "afraz-backup-full.service", Kind: "service", Active: "inactive"},
		{Name: "afraz-backup-full.timer", Kind: "timer", Active: "active"},
		{Name: "-evil.service", Kind: "service"},
		{Name: "bad name.service", Kind: "service"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Streams(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("streams = %+v", got)
	}
	pg := got[0]
	if pg.ID != "unit:postgresql@16-main.service" || pg.Service != "postgresql-16-main" || pg.Container != "postgresql-16-main" ||
		pg.Source != "journald" || pg.Unit != "postgresql@16-main.service" || !pg.Running {
		t.Errorf("pg = %+v", pg)
	}
	if !got[1].Running {
		t.Error("an inactive oneshot unit must still be followed")
	}
}

func TestLabel(t *testing.T) {
	for in, want := range map[string]string{
		"postgresql@16-main.service":          "postgresql-16-main",
		"Afraz-Backup_full.service":           "afraz-backup_full",
		"a:b.service":                         "a-b",
		strings.Repeat("x", 100) + ".service": strings.Repeat("x", 63),
	} {
		if got := Label(in); got != want {
			t.Errorf("Label(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestArgsAreFixedAndAttached(t *testing.T) {
	since := time.Date(2026, 11, 27, 9, 10, 3, 123456789, time.FixedZone("x", 3600*3+1800))
	got := args("postgresql@16-main.service", since, true)
	want := []string{
		"--no-pager", "--quiet", "--output=json", "--output-fields=MESSAGE,PRIORITY",
		"--unit=postgresql@16-main.service", "--since=2026-11-27 05:40:03.123456 UTC", "--follow",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("args =\n%q\nwant\n%q", got, want)
	}
	if a := args("x.service", since, false); strings.Contains(strings.Join(a, " "), "--follow") {
		t.Error("--follow without follow")
	}
	for _, a := range got {
		if !strings.HasPrefix(a, "--") {
			t.Errorf("argument %q is not an attached flag", a)
		}
	}
}

func TestParseEntry(t *testing.T) {
	l, ok := parseEntry([]byte(`{"__REALTIME_TIMESTAMP":"1796234288340169","PRIORITY":"3","MESSAGE":"boom","_CMDLINE":"secret --token x"}`))
	if !ok || l.Text != "boom" || l.Level != "error" || l.Stream != "stderr" || l.Time.UnixMicro() != 1796234288340169 {
		t.Errorf("entry = %+v ok=%v", l, ok)
	}
	for prio, want := range map[string]string{"0": "error", "4": "warning", "5": "info", "6": "info", "7": "debug", "": "info", "x": "info", "9": "info"} {
		l, _ := parseEntry([]byte(`{"__REALTIME_TIMESTAMP":"1","PRIORITY":"` + prio + `","MESSAGE":"m"}`))
		if l.Level != want {
			t.Errorf("priority %q -> %q, want %q", prio, l.Level, want)
		}
	}
	// Binary messages arrive as arrays of byte values.
	l, ok = parseEntry([]byte(`{"__REALTIME_TIMESTAMP":"5","MESSAGE":[104,105,255]}`))
	if !ok || l.Text != "hi�" {
		t.Errorf("binary message = %+v", l)
	}
	for _, bad := range []string{``, `not json`, `{"MESSAGE":"x"}`, `{"__REALTIME_TIMESTAMP":"abc","MESSAGE":"x"}`, `{"__REALTIME_TIMESTAMP":"0","MESSAGE":"x"}`} {
		if _, ok := parseEntry([]byte(bad)); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	long := `{"__REALTIME_TIMESTAMP":"7","MESSAGE":"` + strings.Repeat("é", agentapi.MaxLineText) + `"}`
	l, _ = parseEntry([]byte(long))
	if len(l.Text) > agentapi.MaxLineText || !strings.HasSuffix(l.Text, truncatedMarker) {
		t.Errorf("long text %d bytes", len(l.Text))
	}
}

// fakeJournalctl writes a script that records its arguments and prints lines.
func fakeJournalctl(t *testing.T, output string, hang bool) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\ncat <<'EOF'\n" + output + "\nEOF\n"
	if hang {
		body += "exec sleep 30\n"
	}
	bin = filepath.Join(dir, "journalctl")
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, argsFile
}

func drain(t *testing.T, lines <-chan agentapi.LogLine, errs <-chan error) ([]agentapi.LogLine, error) {
	t.Helper()
	var out []agentapi.LogLine
	timeout := time.After(10 * time.Second)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				return out, <-errs
			}
			out = append(out, l)
		case <-timeout:
			t.Fatal("stream did not end")
		}
	}
}

func TestLogsRunsTheCommandAndParses(t *testing.T) {
	bin, argsFile := fakeJournalctl(t, strings.Join([]string{
		`{"__REALTIME_TIMESTAMP":"1000001","PRIORITY":"6","MESSAGE":"one"}`,
		`garbage`,
		`{"__REALTIME_TIMESTAMP":"1000002","PRIORITY":"3","MESSAGE":"two"}`,
	}, "\n"), false)
	s, _ := New(fakeLister{})
	s.Bin = bin
	since := time.UnixMicro(1000001).UTC()
	lines, errs := s.Logs(context.Background(), "unit:afraz-backup-full.service", since, false)
	got, err := drain(t, lines, errs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "one" || got[1].Text != "two" || got[1].Level != "error" {
		t.Errorf("lines = %+v", got)
	}
	rec, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(rec), "--unit=afraz-backup-full.service") || !strings.Contains(string(rec), "--since=1970-01-01 00:00:01.000001 UTC") {
		t.Errorf("args = %q", rec)
	}
}

func TestLogsRejectsBadStreamIDs(t *testing.T) {
	s, _ := New(fakeLister{})
	s.Bin = "/nonexistent/journalctl-must-not-run"
	for _, id := range []string{"unit:", "unit:--help", "unit:-x.service", "unit:a b.service", "unit:../x.service", "unit:x.timer", "web", "unit:x.service\n--follow"} {
		lines, errs := s.Logs(context.Background(), id, time.Now(), false)
		_, err := drain(t, lines, errs)
		if err != ErrBadStream {
			t.Errorf("%q: err = %v, want ErrBadStream", id, err)
		}
	}
}

func TestLogsStopsTheProcessWhenContextEnds(t *testing.T) {
	bin, _ := fakeJournalctl(t, `{"__REALTIME_TIMESTAMP":"1","MESSAGE":"x"}`, true)
	s, _ := New(fakeLister{})
	s.Bin = bin
	ctx, cancel := context.WithCancel(context.Background())
	lines, errs := s.Logs(ctx, "unit:a.service", time.Now(), true)
	if l := <-lines; l.Text != "x" {
		t.Fatalf("line = %+v", l)
	}
	start := time.Now()
	cancel()
	if _, err := drain(t, lines, errs); err != nil {
		t.Errorf("a cancelled stream is not an error: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %v to stop", time.Since(start))
	}
}

func TestLogsReportsFailure(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "journalctl")
	_ = os.WriteFile(bin, []byte("#!/bin/sh\necho 'Failed to parse timestamp' >&2\nexit 1\n"), 0o755)
	s, _ := New(fakeLister{})
	s.Bin = bin
	lines, errs := s.Logs(context.Background(), "unit:a.service", time.Now(), false)
	_, err := drain(t, lines, errs)
	if err == nil || !strings.Contains(err.Error(), "exit 1") || !strings.Contains(err.Error(), "Failed to parse timestamp") {
		t.Errorf("err = %v", err)
	}
	s.Bin = filepath.Join(dir, "missing")
	lines, errs = s.Logs(context.Background(), "unit:a.service", time.Now(), false)
	if _, err := drain(t, lines, errs); err == nil {
		t.Error("a missing binary must be an error")
	}
}

// TestRealJournalctl reads entries written to a real journald. It needs
// DIDBAN_TEST_JOURNAL=1 with journald running and `systemd-cat` available;
// entries are written under the identifier didbantest, so a wrapper swaps
// the --unit filter (which needs a real systemd unit) for --identifier.
func TestRealJournalctl(t *testing.T) {
	if os.Getenv("DIDBAN_TEST_JOURNAL") == "" {
		t.Skip("DIDBAN_TEST_JOURNAL is not set")
	}
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "journalctl")
	script := "#!/bin/sh\nfor a in \"$@\"; do shift; case \"$a\" in --unit=*) set -- \"$@\" --identifier=didbantest;; *) set -- \"$@\" \"$a\";; esac; done\nexec journalctl \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	for _, m := range []struct{ prio, msg string }{{"err", "real error entry"}, {"info", "real info entry"}} {
		cmd := exec.Command("systemd-cat", "-t", "didbantest", "-p", m.prio)
		cmd.Stdin = strings.NewReader(m.msg + "\n")
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(500 * time.Millisecond)

	s, _ := New(fakeLister{})
	s.Bin = wrapper
	lines, errs := s.Logs(context.Background(), "unit:didbantest.service", before, false)
	got, err := drain(t, lines, errs)
	if err != nil {
		t.Fatal(err)
	}
	var errLine, infoLine *agentapi.LogLine
	for i := range got {
		switch got[i].Text {
		case "real error entry":
			errLine = &got[i]
		case "real info entry":
			infoLine = &got[i]
		}
	}
	if errLine == nil || errLine.Level != "error" || errLine.Stream != "stderr" || infoLine == nil || infoLine.Level != "info" {
		t.Fatalf("lines = %+v", got)
	}
	if !infoLine.Time.After(before) || infoLine.Time.Before(errLine.Time) {
		t.Errorf("times: %v %v", errLine.Time, infoLine.Time)
	}
	// --since is inclusive: resuming exactly at an entry's time returns it again,
	// which is what the hub's same-timestamp skip count expects.
	lines, errs = s.Logs(context.Background(), "unit:didbantest.service", errLine.Time, false)
	again, err := drain(t, lines, errs)
	if err != nil || len(again) < 2 || again[0].Text != "real error entry" {
		t.Errorf("resume at %v returned %+v (%v)", errLine.Time, again, err)
	}
}
