//go:build !noexec

package dockerexec

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// fakeDaemon answers just the calls Run makes: list, exec create, exec start
// (hijacked, multiplexed stream) and exec inspect.
type fakeDaemon struct {
	mu         sync.Mutex
	listQuery  string
	cmd        []string
	containers string
	exit       int
	frames     [][]byte
	hang       bool
	restarted  []string // container ids, and the t query of each restart
	listAll    string
}

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func (d *fakeDaemon) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/restart") && r.Method == http.MethodPost:
			d.restarted = append(d.restarted, p+"?"+r.URL.RawQuery)
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(p, "/containers/json"):
			d.listQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(d.containers))
		case strings.HasSuffix(p, "/exec") && r.Method == http.MethodPost:
			var body struct{ Cmd []string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			d.cmd = body.Cmd
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"exec1"}`))
		case strings.HasSuffix(p, "/exec/exec1/start"):
			conn, buf, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.multiplexed-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			for _, f := range d.frames {
				_, _ = buf.Write(f)
			}
			_ = buf.Flush()
			if d.hang {
				time.Sleep(300 * time.Millisecond)
			}
			// End the stream like a daemon does: half-close, then wait for the
			// client to hang up, so unread bytes never turn the close into a reset.
			if tc, ok := conn.(interface{ CloseWrite() error }); ok {
				_ = tc.CloseWrite()
			}
			_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
			_, _ = io.Copy(io.Discard, conn)
		case strings.HasSuffix(p, "/exec/exec1/json"):
			_, _ = w.Write([]byte(`{"ID":"exec1","Running":false,"ExitCode":` + string(rune('0'+d.exit)) + `}`))
		default:
			http.NotFound(w, r)
		}
	})
}

func newTestRunner(t *testing.T, d *fakeDaemon) *Runner {
	t.Helper()
	srv := httptest.NewServer(d.handler())
	t.Cleanup(srv.Close)
	cli, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.47"))
	if err != nil {
		t.Fatal(err)
	}
	return &Runner{cli: cli}
}

func TestRunReturnsExitCodeAndOutput(t *testing.T) {
	d := &fakeDaemon{
		containers: `[{"Id":"abc123"}]`, exit: 2,
		frames: [][]byte{frame(1, "out line\n"), frame(2, "err line\n")},
	}
	r := newTestRunner(t, d)
	code, out, err := r.Run(context.Background(), "afraz-prod", "web", []string{"python", "manage.py", "search_status"}, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if code != 2 || !strings.Contains(out, "out line") || !strings.Contains(out, "err line") {
		t.Errorf("code %d, out %q", code, out)
	}
	if strings.Join(d.cmd, " ") != "python manage.py search_status" {
		t.Errorf("cmd = %v", d.cmd)
	}
	for _, want := range []string{"com.docker.compose.project%3Dafraz-prod", "com.docker.compose.service%3Dweb", "running"} {
		if !strings.Contains(d.listQuery, want) {
			t.Errorf("list query %q lacks %q", d.listQuery, want)
		}
	}
}

func TestRunCapsOutput(t *testing.T) {
	d := &fakeDaemon{containers: `[{"Id":"abc"}]`, frames: [][]byte{frame(1, strings.Repeat("x", 500))}}
	_, out, err := newTestRunner(t, d).Run(context.Background(), "p", "s", []string{"c"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, "[output truncated]") || len(out) > 100+len("\n[output truncated]") {
		t.Errorf("out len %d: %q", len(out), out)
	}
}

func TestRunWithoutContainerOrCommand(t *testing.T) {
	r := newTestRunner(t, &fakeDaemon{containers: `[]`})
	if _, _, err := r.Run(context.Background(), "p", "s", []string{"c"}, 10); err == nil || !strings.Contains(err.Error(), "no running container for p/s") {
		t.Errorf("err = %v", err)
	}
	if _, _, err := r.Run(context.Background(), "p", "s", nil, 10); err == nil {
		t.Error("empty argv must fail")
	}
}

func TestRunStopsWhenContextEnds(t *testing.T) {
	d := &fakeDaemon{containers: `[{"Id":"abc"}]`, hang: true}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err := newTestRunner(t, d).Run(ctx, "p", "s", []string{"c"}, 10)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("err = %v after %v", err, time.Since(start))
	}
}

func TestStreamWritesOutputAsItComes(t *testing.T) {
	d := &fakeDaemon{containers: `[{"Id":"abc"}]`, exit: 1, frames: [][]byte{frame(1, "a\n"), frame(2, "b\n")}}
	var sb strings.Builder
	code, err := newTestRunner(t, d).Stream(context.Background(), "p", "s", []string{"cmd", "--flag"}, &sb)
	if err != nil || code != 1 || sb.String() != "a\nb\n" {
		t.Errorf("code %d, out %q, err %v", code, sb.String(), err)
	}
	if strings.Join(d.cmd, " ") != "cmd --flag" {
		t.Errorf("cmd = %v", d.cmd)
	}
}

func TestRestartTargetsTheServiceContainerInAnyState(t *testing.T) {
	d := &fakeDaemon{containers: `[{"Id":"abc123"}]`}
	r := newTestRunner(t, d)
	if err := r.Restart(context.Background(), "afraz-prod", "web"); err != nil {
		t.Fatal(err)
	}
	if len(d.restarted) != 1 || !strings.Contains(d.restarted[0], "/containers/abc123/restart") || !strings.Contains(d.restarted[0], "t=30") {
		t.Errorf("restarted = %v", d.restarted)
	}
	for _, want := range []string{"com.docker.compose.project%3Dafraz-prod", "com.docker.compose.service%3Dweb", "all=1"} {
		if !strings.Contains(d.listQuery, want) {
			t.Errorf("list query %q lacks %q", d.listQuery, want)
		}
	}
	if strings.Contains(d.listQuery, "running") {
		t.Errorf("restart must find stopped containers too: %q", d.listQuery)
	}
}

func TestRestartWithoutContainer(t *testing.T) {
	d := &fakeDaemon{containers: `[]`}
	err := newTestRunner(t, d).Restart(context.Background(), "p", "s")
	if err == nil || !strings.Contains(err.Error(), "no container for p/s") || len(d.restarted) != 0 {
		t.Errorf("err = %v, restarted %v", err, d.restarted)
	}
}
