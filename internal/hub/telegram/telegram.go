// Package telegram sends messages through the Telegram Bot API. The bot token
// is part of every request URL, so nothing here may log or return an error
// that still contains it.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultAPIBase is where messages go unless the settings say otherwise.
	DefaultAPIBase = "https://api.telegram.org"

	// MaxMessage is Telegram's limit for one message, in characters.
	MaxMessage = 4096

	attemptTimeout = 15 * time.Second
	maxAttempts    = 3
	maxRetryAfter  = 30 * time.Second
	maxBody        = 64 << 10
)

// Config is everything needed to reach one chat.
type Config struct {
	APIBase  string // default DefaultAPIBase
	ProxyURL string // optional: http, https or socks5
	Token    string
	ChatID   string // a numeric chat ID, or @channelname
	ThreadID int    // 0 for none
}

// Client sends messages. It is safe for concurrent use.
type Client struct {
	cfg  Config
	http *http.Client
	// sleep waits between attempts; tests replace it.
	sleep func(ctx context.Context, d time.Duration) error
}

// ValidateAPIBase checks an API base URL: https, a host, nothing else but an
// optional path. It returns the base without a trailing slash.
func ValidateAPIBase(raw string) (string, error) {
	if raw == "" {
		return DefaultAPIBase, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("the API base must be a URL such as https://api.telegram.org")
	}
	if u.Scheme != "https" {
		return "", errors.New("the API base must use https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the API base must not contain credentials, a query or a fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ValidateProxy checks an optional proxy URL: http, https or socks5.
func ValidateProxy(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("the proxy must be a URL such as socks5://host:1080")
	}
	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return errors.New("the proxy must use http, https or socks5")
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the proxy URL must not contain a path, a query or a fragment")
	}
	return nil
}

// New returns a Client for cfg. It validates the proxy but not the API base,
// which the settings layer has already checked; tests point it at plain HTTP.
func New(cfg Config) (*Client, error) {
	if cfg.APIBase == "" {
		cfg.APIBase = DefaultAPIBase
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	if cfg.Token == "" || cfg.ChatID == "" {
		return nil, errors.New("a bot token and a chat ID are required")
	}
	if err := ValidateProxy(cfg.ProxyURL); err != nil {
		return nil, err
	}
	tr := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: attemptTimeout,
		MaxIdleConns:          2,
		IdleConnTimeout:       30 * time.Second,
	}
	if cfg.ProxyURL != "" {
		p, err := url.Parse(cfg.ProxyURL)
		if err != nil {
			return nil, errors.New("the proxy URL is not valid")
		}
		tr.Proxy = http.ProxyURL(p)
	}
	return &Client{cfg: cfg, http: &http.Client{Transport: tr}, sleep: sleepCtx}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// APIError is an answer from Telegram that says the message was not sent.
type APIError struct {
	Code        int
	Description string
	RetryAfter  time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Telegram answered %d: %s", e.Code, e.Description)
}

// Send delivers text to the configured chat as HTML. It retries a failed
// attempt that is worth retrying (a network error, a 5xx, a rate limit) a
// couple of times. The error never contains the token.
func (c *Client) Send(ctx context.Context, text string) error {
	if r := []rune(text); len(r) > MaxMessage {
		text = string(r[:MaxMessage-1]) + "…"
	}
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		var wait time.Duration
		if wait, err = c.sendOnce(ctx, text); err == nil {
			return nil
		}
		if attempt == maxAttempts || ctx.Err() != nil || wait < 0 {
			break
		}
		if serr := c.sleep(ctx, wait); serr != nil {
			break
		}
	}
	return err
}

// sendOnce makes one attempt. The returned duration is how long to wait
// before the next one, or negative when retrying is pointless.
func (c *Client) sendOnce(ctx context.Context, text string) (time.Duration, error) {
	payload := map[string]any{
		"chat_id":                  c.cfg.ChatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if c.cfg.ThreadID != 0 {
		payload["message_thread_id"] = c.cfg.ThreadID
	}
	body, _ := json.Marshal(payload)

	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.APIBase+"/bot"+c.cfg.Token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return -1, errors.New("the API base is not a valid URL")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return time.Second, c.sanitize(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))

	var reply struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	_ = json.Unmarshal(raw, &reply)
	if resp.StatusCode == http.StatusOK && reply.OK {
		return 0, nil
	}
	code := reply.ErrorCode
	if code == 0 {
		code = resp.StatusCode
	}
	desc := reply.Description
	if desc == "" {
		desc = http.StatusText(resp.StatusCode)
	}
	apiErr := &APIError{Code: code, Description: c.redact(desc)}
	switch {
	case code == http.StatusTooManyRequests:
		apiErr.RetryAfter = time.Duration(reply.Parameters.RetryAfter) * time.Second
		if apiErr.RetryAfter <= 0 {
			apiErr.RetryAfter = 2 * time.Second
		}
		if apiErr.RetryAfter > maxRetryAfter {
			return -1, apiErr // asked to wait too long to hold an alert for
		}
		return apiErr.RetryAfter, apiErr
	case code >= 500:
		return 2 * time.Second, apiErr
	}
	return -1, apiErr
}

// sanitize turns a transport error into text that names the cause but not the
// URL: net/http puts the whole request URL, token included, in url.Error.
func (c *Client) sanitize(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("timed out")
	}
	return errors.New(c.redact(err.Error()))
}

// redact removes the token and anything that looks like a bot URL from s.
func (c *Client) redact(s string) string {
	if c.cfg.Token != "" {
		s = strings.ReplaceAll(s, c.cfg.Token, "***")
	}
	return s
}

// Path describes how messages reach Telegram, without proxy credentials:
// "direct" or "via http://host:port".
func (c *Client) Path() string {
	if c.cfg.ProxyURL == "" {
		return "direct"
	}
	u, err := url.Parse(c.cfg.ProxyURL)
	if err != nil {
		return "via a proxy"
	}
	return "via " + u.Scheme + "://" + u.Host
}

// TestResult is what "send test message" reports.
type TestResult struct {
	OK    bool   `json:"ok"`
	Path  string `json:"path"`
	Error string `json:"error"`
}

// Test sends a short message and reports which path it took and why it failed.
func (c *Client) Test(ctx context.Context) TestResult {
	res := TestResult{Path: c.Path()}
	if err := c.Send(ctx, "✅ <b>Didban</b> can reach this chat. This is a test message."); err != nil {
		res.Error = err.Error()
		return res
	}
	res.OK = true
	return res
}

// Escape makes s safe inside an HTML message.
func Escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// ParseThread reads an optional thread ID from settings text.
func ParseThread(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, errors.New("the thread ID must be a positive number")
	}
	return n, nil
}
