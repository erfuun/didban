package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf8"

	"didban/internal/agentapi"
)

// frame builds one Docker multiplexed frame (1 = stdout, 2 = stderr).
func frame(buf *bytes.Buffer, stream byte, payload string) {
	hdr := []byte{stream, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(payload)))
	buf.Write(hdr)
	buf.WriteString(payload)
}

func collect(t *testing.T, mux []byte, tty bool) []agentapi.LogLine {
	t.Helper()
	out := make(chan agentapi.LogLine, 16)
	if err := demuxLines(context.Background(), bytes.NewReader(mux), tty, out); err != nil {
		t.Fatal(err)
	}
	close(out)
	var lines []agentapi.LogLine
	for l := range out {
		lines = append(lines, l)
	}
	return lines
}

func TestDemuxLinesSplitsStreamsAndTimestamps(t *testing.T) {
	var buf bytes.Buffer
	frame(&buf, 1, "2026-11-20T08:00:00.5Z hello\n2026-11-20T08:00:01Z \n")
	frame(&buf, 2, "2026-11-20T08:00:02Z bo") // partial line split across frames
	frame(&buf, 2, "om\r\n")

	lines := collect(t, buf.Bytes(), false)
	if len(lines) != 3 {
		t.Fatalf("got %d lines: %+v", len(lines), lines)
	}
	if lines[0].Text != "hello" || lines[0].Stream != "stdout" || lines[0].Time.IsZero() {
		t.Fatalf("line0 = %+v", lines[0])
	}
	if lines[1].Text != "" || lines[1].Stream != "stdout" {
		t.Fatalf("line1 = %+v", lines[1])
	}
	if lines[2].Text != "boom" || lines[2].Stream != "stderr" {
		t.Fatalf("line2 = %+v", lines[2])
	}
}

func TestDemuxLinesTTYIsRawStdout(t *testing.T) {
	lines := collect(t, []byte("2026-11-20T08:00:00Z tty line\n"), true)
	if len(lines) != 1 || lines[0].Text != "tty line" || lines[0].Stream != "stdout" {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestDemuxLinesNoTrailingBlank(t *testing.T) {
	var buf bytes.Buffer
	frame(&buf, 1, "2026-11-20T08:00:00Z a\n")
	if lines := collect(t, buf.Bytes(), false); len(lines) != 1 {
		t.Fatalf("lines = %+v", lines)
	}
}

// One frame can carry a whole huge line plus its newline, so the cap must
// hold on that path too, not only while a line is still open.
func TestDemuxLinesCapsLongLineInOneFrame(t *testing.T) {
	const ts = "2026-11-20T08:00:00Z "
	var buf bytes.Buffer
	frame(&buf, 1, ts+strings.Repeat("<", 2<<20)+"\n"+ts+"after\n")

	lines := collect(t, buf.Bytes(), false)
	if len(lines) != 2 {
		t.Fatalf("got %d lines", len(lines))
	}
	got := lines[0].Text
	if len(got) > agentapi.MaxLineText || !strings.HasSuffix(got, truncatedMarker) || lines[0].Time.IsZero() {
		t.Fatalf("long line: %d bytes, marker %v, time %v", len(got), strings.HasSuffix(got, truncatedMarker), lines[0].Time)
	}
	if lines[1].Text != "after" {
		t.Fatalf("line after the long one = %q", lines[1].Text)
	}
}

func TestDemuxLinesCapsLongLineAcrossFrames(t *testing.T) {
	const ts = "2026-11-20T08:00:00Z "
	var buf bytes.Buffer
	frame(&buf, 2, ts+strings.Repeat("x", agentapi.MaxLineText))
	frame(&buf, 2, strings.Repeat("y", 1000)+"\n")
	frame(&buf, 2, ts+"after\n")

	lines := collect(t, buf.Bytes(), false)
	if len(lines) != 2 || len(lines[0].Text) > agentapi.MaxLineText ||
		!strings.HasSuffix(lines[0].Text, truncatedMarker) || lines[1].Text != "after" {
		t.Fatalf("lines = %d, first %d bytes", len(lines), len(lines[0].Text))
	}
}

// The cut must not split a multi-byte rune.
func TestDemuxLinesCutsOnRuneBoundary(t *testing.T) {
	const ts = "2026-11-20T08:00:00Z "
	cut := agentapi.MaxLineText - len(truncatedMarker)
	// The 3-byte rune starts one byte before the cut.
	raw := ts + strings.Repeat("a", cut-1-len(ts)) + "€" + strings.Repeat("b", 4096)
	var buf bytes.Buffer
	frame(&buf, 1, raw+"\n")

	lines := collect(t, buf.Bytes(), false)
	got := lines[0].Text
	if !utf8.ValidString(got) {
		t.Fatal("truncated text is not valid UTF-8")
	}
	if want := strings.Repeat("a", cut-1-len(ts)) + truncatedMarker; got != want {
		t.Fatalf("text = %d bytes ending %q, want %d bytes", len(got), got[len(got)-20:], len(want))
	}
}
