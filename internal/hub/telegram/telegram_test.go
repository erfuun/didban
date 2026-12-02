package telegram

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const tok = "123456:SECRET-token_abc"

// bot is a fake Telegram API.
type bot struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []map[string]any
	paths []string
	// reply decides the answer to call n (1-based).
	reply func(n int, w http.ResponseWriter)
}

func newBot(t *testing.T, reply func(n int, w http.ResponseWriter)) *bot {
	t.Helper()
	b := &bot{reply: reply}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		b.mu.Lock()
		b.calls = append(b.calls, body)
		b.paths = append(b.paths, r.URL.Path)
		n := len(b.calls)
		b.mu.Unlock()
		if b.reply == nil {
			_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
			return
		}
		b.reply(n, w)
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *bot) count() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.calls) }

func client(t *testing.T, cfg Config) (*Client, *[]time.Duration) {
	t.Helper()
	if cfg.Token == "" {
		cfg.Token = tok
	}
	if cfg.ChatID == "" {
		cfg.ChatID = "-1001234"
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return c, &waits
}

func TestSendPostsToTheBotAPI(t *testing.T) {
	b := newBot(t, nil)
	c, _ := client(t, Config{APIBase: b.srv.URL + "/", ThreadID: 77})
	if err := c.Send(context.Background(), "<b>hi</b> & bye"); err != nil {
		t.Fatal(err)
	}
	if b.paths[0] != "/bot"+tok+"/sendMessage" {
		t.Errorf("path = %q", b.paths[0])
	}
	got := b.calls[0]
	if got["chat_id"] != "-1001234" || got["text"] != "<b>hi</b> & bye" || got["parse_mode"] != "HTML" ||
		got["message_thread_id"] != float64(77) || got["disable_web_page_preview"] != true {
		t.Errorf("body = %v", got)
	}
}

func TestSendOmitsThreadAndCutsLongText(t *testing.T) {
	b := newBot(t, nil)
	c, _ := client(t, Config{APIBase: b.srv.URL})
	if err := c.Send(context.Background(), strings.Repeat("é", MaxMessage+100)); err != nil {
		t.Fatal(err)
	}
	if _, has := b.calls[0]["message_thread_id"]; has {
		t.Error("no thread was configured")
	}
	text := b.calls[0]["text"].(string)
	if n := len([]rune(text)); n != MaxMessage || !strings.HasSuffix(text, "…") {
		t.Errorf("text has %d characters", n)
	}
}

func TestSendDoesNotRetryAClientError(t *testing.T) {
	b := newBot(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found ` + tok + `"}`))
	})
	c, waits := client(t, Config{APIBase: b.srv.URL})
	err := c.Send(context.Background(), "x")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 400 || b.count() != 1 || len(*waits) != 0 {
		t.Fatalf("err = %v, calls %d, waits %v", err, b.count(), *waits)
	}
	if strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("the token leaked into %q", err.Error())
	}
	if !strings.Contains(err.Error(), "chat not found") {
		t.Errorf("the reason is missing: %q", err.Error())
	}
}

func TestSendRetriesARateLimitAndServerErrors(t *testing.T) {
	b := newBot(t, func(n int, w http.ResponseWriter) {
		switch n {
		case 1:
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":3}}`))
		case 2:
			w.WriteHeader(502)
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	})
	c, waits := client(t, Config{APIBase: b.srv.URL})
	if err := c.Send(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if b.count() != 3 || len(*waits) != 2 || (*waits)[0] != 3*time.Second || (*waits)[1] != 2*time.Second {
		t.Errorf("calls %d, waits %v", b.count(), *waits)
	}
}

func TestSendGivesUpAfterThreeAttemptsAndOnLongRateLimits(t *testing.T) {
	b := newBot(t, func(_ int, w http.ResponseWriter) { w.WriteHeader(500) })
	c, _ := client(t, Config{APIBase: b.srv.URL})
	if err := c.Send(context.Background(), "x"); err == nil || b.count() != 3 {
		t.Errorf("err = %v, calls %d", err, b.count())
	}

	long := newBot(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":3600}}`))
	})
	c, waits := client(t, Config{APIBase: long.srv.URL})
	if err := c.Send(context.Background(), "x"); err == nil || long.count() != 1 || len(*waits) != 0 {
		t.Errorf("a one hour wait must not be held: err %v, calls %d", err, long.count())
	}
}

func TestSendErrorsNameTheCauseNotTheURL(t *testing.T) {
	b := newBot(t, nil)
	base := b.srv.URL
	b.srv.Close()
	c, _ := client(t, Config{APIBase: base})
	err := c.Send(context.Background(), "x")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, leak := range []string{tok, "SECRET", "/bot", "sendMessage", base} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error %q contains %q", err.Error(), leak)
		}
	}
	if !strings.Contains(err.Error(), "refused") {
		t.Errorf("the cause is missing: %q", err.Error())
	}
}

func TestSendStopsWhenTheContextEnds(t *testing.T) {
	var hits atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// The server only notices a closed connection once the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer slow.Close()
	c, _ := client(t, Config{APIBase: slow.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := c.Send(ctx, "x")
	if err == nil || time.Since(start) > 3*time.Second || strings.Contains(err.Error(), tok) {
		t.Errorf("err = %v after %v", err, time.Since(start))
	}
}

func TestHTTPProxyIsUsed(t *testing.T) {
	var seen atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.URL.String()) // a proxied plain-HTTP request carries the absolute URL
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer proxy.Close()
	c, _ := client(t, Config{APIBase: "http://telegram.invalid", ProxyURL: proxy.URL})
	if err := c.Send(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if got, _ := seen.Load().(string); got != "http://telegram.invalid/bot"+tok+"/sendMessage" {
		t.Errorf("the proxy saw %q", got)
	}
}

// socks5 is a minimal SOCKS5 server (no authentication) that relays to the
// address it is asked for.
func socks5(t *testing.T) (addr string, targets chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	targets = make(chan string, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(c, hdr); err != nil {
					return
				}
				_, _ = io.ReadFull(c, make([]byte, hdr[1]))
				_, _ = c.Write([]byte{5, 0})
				req := make([]byte, 4)
				if _, err := io.ReadFull(c, req); err != nil {
					return
				}
				var host string
				switch req[3] {
				case 1:
					ip := make([]byte, 4)
					_, _ = io.ReadFull(c, ip)
					host = net.IP(ip).String()
				case 3:
					l := make([]byte, 1)
					_, _ = io.ReadFull(c, l)
					name := make([]byte, l[0])
					_, _ = io.ReadFull(c, name)
					host = string(name)
				}
				port := make([]byte, 2)
				_, _ = io.ReadFull(c, port)
				target := net.JoinHostPort(host, itoa(int(binary.BigEndian.Uint16(port))))
				targets <- target
				up, err := net.Dial("tcp", target)
				if err != nil {
					_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go io.Copy(up, c)
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().String(), targets
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestSocks5ProxyIsUsed(t *testing.T) {
	b := newBot(t, nil)
	addr, targets := socks5(t)
	c, _ := client(t, Config{APIBase: b.srv.URL, ProxyURL: "socks5://" + addr})
	if err := c.Send(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-targets:
		if got != strings.TrimPrefix(b.srv.URL, "http://") {
			t.Errorf("the proxy was asked for %q", got)
		}
	default:
		t.Error("the request did not go through the SOCKS5 proxy")
	}
	if b.count() != 1 {
		t.Errorf("calls = %d", b.count())
	}
}

func TestTestReportsPathAndHidesProxyCredentials(t *testing.T) {
	b := newBot(t, nil)
	c, _ := client(t, Config{APIBase: b.srv.URL})
	if r := c.Test(context.Background()); !r.OK || r.Path != "direct" || r.Error != "" {
		t.Errorf("direct = %+v", r)
	}
	c, _ = client(t, Config{APIBase: "http://telegram.invalid", ProxyURL: "http://user:pw@127.0.0.1:1"})
	r := c.Test(context.Background())
	if r.OK || r.Path != "via http://127.0.0.1:1" || r.Error == "" {
		t.Errorf("proxy = %+v", r)
	}
	if strings.Contains(r.Path+r.Error, "pw") || strings.Contains(r.Error, tok) {
		t.Errorf("credentials leaked: %+v", r)
	}
}

func TestValidate(t *testing.T) {
	for in, want := range map[string]string{
		"":                           DefaultAPIBase,
		"https://tapi.bale.ai/":      "https://tapi.bale.ai",
		"https://api.example.com/x/": "https://api.example.com/x",
	} {
		if got, err := ValidateAPIBase(in); err != nil || got != want {
			t.Errorf("ValidateAPIBase(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"http://api.telegram.org", "api.telegram.org", "https://", "https://u:p@x.org", "https://x.org?a=1", "ftp://x.org"} {
		if _, err := ValidateAPIBase(bad); err == nil {
			t.Errorf("ValidateAPIBase(%q) accepted", bad)
		}
	}
	for _, ok := range []string{"", "http://h:3128", "https://h", "socks5://h:1080", "socks5://u:p@h:1080"} {
		if err := ValidateProxy(ok); err != nil {
			t.Errorf("ValidateProxy(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"h:3128", "socks4://h:1", "http://", "http://h/path", "gopher://h"} {
		if err := ValidateProxy(bad); err == nil {
			t.Errorf("ValidateProxy(%q) accepted", bad)
		}
	}
	if _, err := New(Config{ChatID: "1"}); err == nil {
		t.Error("a token is required")
	}
	if _, err := New(Config{Token: "t"}); err == nil {
		t.Error("a chat is required")
	}
	if _, err := New(Config{Token: "t", ChatID: "1", ProxyURL: "bad"}); err == nil {
		t.Error("a bad proxy must be rejected")
	}
}

func TestEscapeAndParseThread(t *testing.T) {
	if got := Escape(`a <b> & "c"`); got != `a &lt;b&gt; &amp; "c"` {
		t.Errorf("Escape = %q", got)
	}
	for in, want := range map[string]int{"": 0, " 12 ": 12, "0": 0} {
		if got, err := ParseThread(in); err != nil || got != want {
			t.Errorf("ParseThread(%q) = %d, %v", in, got, err)
		}
	}
	for _, bad := range []string{"-1", "x", "1.5"} {
		if _, err := ParseThread(bad); err == nil {
			t.Errorf("ParseThread(%q) accepted", bad)
		}
	}
}
