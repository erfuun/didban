package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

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
