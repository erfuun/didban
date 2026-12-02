//go:build !nojournal

package journal

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"didban/internal/agentapi"
)

// Available reports whether this binary can run journalctl.
const Available = true

// maxEntryJSON bounds one JSON entry read from journalctl. Fields are limited
// to MESSAGE and PRIORITY, and a message is cut at MaxLineText later, but
// JSON escaping can make it larger than that.
const maxEntryJSON = 1 << 20

const stderrKeep = 512

func defaultRunner() (runFunc, error) { return runJournalctl, nil }

func runJournalctl(ctx context.Context, bin string, args []string, out chan<- agentapi.LogLine) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	stderr := &tail{max: stderrKeep}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	readErr := readEntries(ctx, stdout, out)
	// Closing the pipe unblocks journalctl if it is still writing.
	_ = stdout.Close()
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case readErr != nil:
		return readErr
	case waitErr != nil:
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			return fmt.Errorf("exit %d: %s", ee.ExitCode(), stderr.String())
		}
		return waitErr
	}
	return nil
}

func readEntries(ctx context.Context, r io.Reader, out chan<- agentapi.LogLine) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var buf []byte
	tooLong := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(chunk) > maxEntryJSON {
				tooLong, buf = true, buf[:0] // drop the oversized entry up to its newline
			} else {
				buf = append(buf, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err == nil || (errors.Is(err, io.EOF) && len(buf) > 0) {
			if !tooLong {
				if line, ok := parseEntry(trimNL(buf)); ok {
					select {
					case out <- line:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
			buf, tooLong = buf[:0], false
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// tail keeps the last max bytes written, for error messages.
type tail struct {
	max int
	b   bytes.Buffer
}

func (t *tail) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= t.max {
		t.b.Reset()
		p = p[len(p)-t.max:]
	} else if over := t.b.Len() + len(p) - t.max; over > 0 {
		t.b.Next(over)
	}
	t.b.Write(p)
	return n, nil
}

func (t *tail) String() string { return string(bytes.TrimSpace(t.b.Bytes())) }
