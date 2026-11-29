package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"didban/internal/hub/collect"
	"didban/internal/hub/loki"
)

// openStream connects to the live endpoint and waits for the opening comment,
// which is written only after the subscription exists.
func (e *env) openStream(query string) (*http.Response, *bufio.Reader) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	e.t.Cleanup(cancel)
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+"/api/live/logs?"+query, nil)
	r.AddCookie(e.cookie)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		e.t.Fatalf("stream status %d: %s", resp.StatusCode, body)
	}
	br := bufio.NewReader(resp.Body)
	if line, err := br.ReadString('\n'); err != nil || !strings.HasPrefix(line, ":") {
		e.t.Fatalf("opening line %q, %v", line, err)
	}
	if line, err := br.ReadString('\n'); err != nil || line != "\n" {
		e.t.Fatalf("opening comment not terminated: %q, %v", line, err)
	}
	return resp, br
}

// readEvent returns the next SSE event, skipping comments.
func readEvent(t *testing.T, br *bufio.Reader) (name, data string) {
	t.Helper()
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read stream: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && name != "":
			return name, data
		}
	}
}

func TestLiveLogsFiltersByService(t *testing.T) {
	e := newEnv(t)
	resp, br := e.openStream("host=risweb&project=afraz-prod&service=web")
	for k, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no",
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	base := collect.LogEvent{Host: "risweb", Project: "afraz-prod", Container: "c", Time: e.now, Level: "info"}
	worker, web := base, base
	worker.Service, worker.Text = "worker", "from worker"
	web.Service, web.Text = "web", "from web\nsecond line"
	e.live.Publish(worker)
	e.live.Publish(web)

	name, data := readEvent(t, br)
	var ev eventWire
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		t.Fatalf("data %q: %v", data, err)
	}
	if name != "log" || ev.Service != "web" || ev.Text != "from web\nsecond line" {
		t.Errorf("event %s = %+v, want only the web event", name, ev)
	}
}

func TestLiveLogsPingsAndLimitsStreams(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.PingEvery = 20 * time.Millisecond })
	_, br := e.openStream("host=risweb")
	if line, _ := br.ReadString('\n'); line != ": ping\n" {
		t.Errorf("line %q, want a ping comment", line)
	}
	for range maxStreams - 1 {
		e.openStream("host=risweb")
	}
	if got := decode[apiError](t, e.get("/api/live/logs?host=risweb"), http.StatusTooManyRequests); got.Error != "too_many_streams" {
		t.Errorf("stream over the limit: %+v", got)
	}
	if got := decode[apiError](t, e.get("/api/live/logs?host=risweb&level=loud"), http.StatusBadRequest); got.Error != "invalid_query" {
		t.Errorf("invalid live filter: %+v", got)
	}
}

func TestLiveFilterMatch(t *testing.T) {
	ev := collect.LogEvent{Host: "risweb", Project: "afraz-prod", Service: "web", Level: "error", Text: "GET /x 500 took 12ms"}
	for _, c := range []struct {
		q    loki.LogQuery
		want bool
	}{
		{loki.LogQuery{Host: "risweb"}, true},
		{loki.LogQuery{Host: "risdb"}, false},
		{loki.LogQuery{Host: "risweb", Project: "other"}, false},
		{loki.LogQuery{Host: "risweb", Services: []string{"worker", "web"}}, true},
		{loki.LogQuery{Host: "risweb", Services: []string{"worker"}}, false},
		{loki.LogQuery{Host: "risweb", Levels: []string{"warning", "error"}}, true},
		{loki.LogQuery{Host: "risweb", Levels: []string{"info"}}, false},
		{loki.LogQuery{Host: "risweb", Text: "500 took"}, true},
		{loki.LogQuery{Host: "risweb", Text: "500 TOOK"}, false},
		{loki.LogQuery{Host: "risweb", Text: `took \d+ms$`, Regex: true}, true},
		{loki.LogQuery{Host: "risweb", Text: `^POST`, Regex: true}, false},
	} {
		f, err := newLiveFilter(c.q)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Match(ev); got != c.want {
			t.Errorf("%+v: Match = %v, want %v", c.q, got, c.want)
		}
	}
}

// waitClosed fails unless the server ends the stream within a second.
func waitClosed(t *testing.T, br *bufio.Reader) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, br)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stream still open after its session ended")
	}
}

func TestLiveStreamEndsWithItsSession(t *testing.T) {
	t.Run("logout", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.PingEvery = 20 * time.Millisecond })
		_, br := e.openStream("host=risweb")
		if resp := e.do(http.MethodPost, "/api/logout", ""); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("logout status %d", resp.StatusCode)
		}
		waitClosed(t, br)
	})
	t.Run("idle expiry", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.PingEvery = 20 * time.Millisecond })
		_, br := e.openStream("host=risweb")
		// Pings alone must not keep the session alive.
		time.Sleep(60 * time.Millisecond)
		e.clock.Advance(12*time.Hour + time.Second)
		waitClosed(t, br)
	})
}
