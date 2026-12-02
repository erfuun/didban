package docker

import (
	"bytes"
	"context"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/moby/moby/api/pkg/stdcopy"

	"didban/internal/agentapi"
)

// maxLineBytes bounds one raw log line, timestamp included; the rest of a
// longer line is dropped. JSON escaping can grow the text sixfold on the wire
// ('<' becomes a six-byte unicode escape), and the hub's NDJSON line limit
// allows for that.
const maxLineBytes = agentapi.MaxLineText

// truncatedMarker ends a cut line. It matches the assembler's marker, so the
// error grouper strips it the same way and the assembler does not cut again.
const truncatedMarker = " … [truncated]"

// demuxLines reads Docker's log stream (multiplexed unless the container has
// a TTY), splits it into timestamped lines and sends them to out.
func demuxLines(ctx context.Context, r io.Reader, tty bool, out chan<- agentapi.LogLine) error {
	stdout := &lineWriter{ctx: ctx, stream: "stdout", out: out}
	if tty {
		_, err := io.Copy(stdout, r)
		if err == nil {
			err = stdout.flush()
		}
		return err
	}
	stderr := &lineWriter{ctx: ctx, stream: "stderr", out: out}
	if _, err := stdcopy.StdCopy(stdout, stderr, r); err != nil {
		return err
	}
	if err := stdout.flush(); err != nil {
		return err
	}
	return stderr.flush()
}

// lineWriter turns arbitrary byte chunks into complete lines. Only complete
// lines are emitted, so a trailing newline never yields a phantom blank line;
// a genuinely empty line is emitted with empty Text.
type lineWriter struct {
	ctx      context.Context
	stream   string
	out      chan<- agentapi.LogLine
	buf      []byte
	skipRest bool // current line exceeded maxLineBytes and was cut
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !w.skipRest {
			// A line that reaches the cap is emitted at once, cut, and the
			// rest of it up to the newline is dropped.
			if room := maxLineBytes - len(w.buf); len(chunk) > room {
				w.buf = append(w.buf, chunk[:room]...)
				if err := w.emit(w.buf, true); err != nil {
					return 0, err
				}
				w.buf = w.buf[:0]
				w.skipRest = true
			} else {
				w.buf = append(w.buf, chunk...)
			}
		}
		if i < 0 {
			break
		}
		if !w.skipRest {
			if err := w.emit(w.buf, false); err != nil {
				return 0, err
			}
		}
		w.buf = w.buf[:0]
		w.skipRest = false
		p = p[i+1:]
	}
	return n, nil
}

// flush emits a final line that had no trailing newline.
func (w *lineWriter) flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	err := w.emit(w.buf, false)
	w.buf = w.buf[:0]
	return err
}

// emit sends one line. A cut line is shortened on a rune boundary so that
// its text plus the marker stays within maxLineBytes.
func (w *lineWriter) emit(line []byte, cut bool) error {
	var l agentapi.LogLine
	if cut {
		l = parseLine(w.stream, string(cutAtRune(line, maxLineBytes-len(truncatedMarker))))
		l.Text += truncatedMarker
	} else {
		l = parseLine(w.stream, strings.TrimSuffix(string(line), "\r"))
	}
	select {
	case w.out <- l:
		return nil
	case <-w.ctx.Done():
		return w.ctx.Err()
	}
}

// cutAtRune returns at most n bytes of b without splitting a UTF-8 sequence.
func cutAtRune(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return b[:n]
}

// parseLine splits "<RFC3339Nano timestamp> <text>". A line without a
// parsable timestamp keeps its full text and is stamped with the current time.
func parseLine(stream, line string) agentapi.LogLine {
	l := agentapi.LogLine{Stream: stream}
	stamp, text, _ := strings.Cut(line, " ")
	if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		l.Time, l.Text = t, text
		return l
	}
	l.Time, l.Text = time.Now().UTC(), line
	return l
}
