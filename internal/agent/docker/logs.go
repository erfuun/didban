package docker

import (
	"bytes"
	"context"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"

	"didban/internal/agentapi"
)

// maxLineBytes bounds one log line; the rest of a longer line is dropped.
const maxLineBytes = 1 << 20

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
		if i < 0 {
			if !w.skipRest {
				w.buf = append(w.buf, p...)
				if len(w.buf) > maxLineBytes {
					if err := w.emit(w.buf[:maxLineBytes]); err != nil {
						return 0, err
					}
					w.buf = w.buf[:0]
					w.skipRest = true
				}
			}
			break
		}
		if !w.skipRest {
			w.buf = append(w.buf, p[:i]...)
			if err := w.emit(w.buf); err != nil {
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
	err := w.emit(w.buf)
	w.buf = w.buf[:0]
	return err
}

func (w *lineWriter) emit(line []byte) error {
	l := parseLine(w.stream, strings.TrimSuffix(string(line), "\r"))
	select {
	case w.out <- l:
		return nil
	case <-w.ctx.Done():
		return w.ctx.Err()
	}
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
