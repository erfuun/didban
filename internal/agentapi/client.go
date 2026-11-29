package agentapi

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"didban/internal/config"
)

// maxLogLine bounds a single NDJSON log line.
const maxLogLine = 1 << 20

// Error is returned for any non-200 agent response.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("agent returned %d: %s", e.Status, e.Message)
}

// Client talks to one agent over HTTP/1.1 on mutual TLS.
type Client struct {
	http *http.Client
	base string
}

// NewClient dials a unix or tcp agent address (see config.ParseAddress).
// The http.Client has no overall Timeout because FollowLogs streams; callers
// bound each request with a context deadline instead.
func NewClient(address string, tlsCfg *tls.Config) (*Client, error) {
	network, addr, err := config.ParseAddress(address)
	if err != nil {
		return nil, err
	}
	cfg := tlsCfg.Clone()
	cfg.NextProtos = []string{"http/1.1"}

	host := addr
	if network == "unix" {
		// The host is a placeholder; the dialer ignores it and the TLS
		// server name comes from tlsCfg.
		host = "agent"
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig:     cfg,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   false,
	}
	return &Client{http: &http.Client{Transport: tr}, base: "https://" + host}, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values) (*http.Response, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &Error{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	return resp, nil
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	resp, err := c.get(ctx, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

// Info fetches GET /v1/info.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var v Info
	err := c.getJSON(ctx, "/v1/info", &v)
	return v, err
}

// Snapshot fetches GET /v1/snapshot.
func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	var v Snapshot
	err := c.getJSON(ctx, "/v1/snapshot", &v)
	return v, err
}

// Streams fetches GET /v1/streams.
func (c *Client) Streams(ctx context.Context) ([]Stream, error) {
	var v []Stream
	err := c.getJSON(ctx, "/v1/streams", &v)
	return v, err
}

// LogReader reads NDJSON log lines from a followed stream.
type LogReader struct {
	body io.ReadCloser
	sc   *bufio.Scanner
}

// FollowLogs opens GET /v1/logs. The agent requires since and answers 400
// without it, so callers pass a non-zero time. The stream ends with io.EOF
// when the container stops; once ctx is cancelled, Next returns an error.
func (c *Client) FollowLogs(ctx context.Context, streamID string, since time.Time) (*LogReader, error) {
	q := url.Values{"stream": {streamID}}
	if !since.IsZero() {
		q.Set("since", since.UTC().Format(time.RFC3339Nano))
	}
	resp, err := c.get(ctx, "/v1/logs", q)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), maxLogLine)
	return &LogReader{body: resp.Body, sc: sc}, nil
}

// Next returns the next log line, or io.EOF at the end of the stream.
func (r *LogReader) Next() (LogLine, error) {
	var l LogLine
	if !r.sc.Scan() {
		if err := r.sc.Err(); err != nil {
			return l, err
		}
		return l, io.EOF
	}
	if err := json.Unmarshal(r.sc.Bytes(), &l); err != nil {
		return l, fmt.Errorf("decode log line: %w", err)
	}
	return l, nil
}

// Close releases the underlying connection.
func (r *LogReader) Close() error { return r.body.Close() }
