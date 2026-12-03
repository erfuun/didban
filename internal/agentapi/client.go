package agentapi

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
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

// Checks fetches GET /v1/checks: the latest result of each check the agent runs.
func (c *Client) Checks(ctx context.Context) ([]CheckResult, error) {
	var v []CheckResult
	err := c.getJSON(ctx, "/v1/checks", &v)
	return v, err
}

// Units fetches GET /v1/units: the state of the systemd units the agent reports.
func (c *Client) Units(ctx context.Context) ([]Unit, error) {
	var v []Unit
	err := c.getJSON(ctx, "/v1/units", &v)
	return v, err
}

// Postgres fetches GET /v1/postgres. An agent without a database answers 404
// and one that has not collected yet answers 503; both come back as *Error.
func (c *Client) Postgres(ctx context.Context) (Postgres, error) {
	var v Postgres
	err := c.getJSON(ctx, "/v1/postgres", &v)
	return v, err
}

// Actions fetches GET /v1/actions: the agent's compiled-in action list. An
// agent without actions answers 404, which comes back as *Error.
func (c *Client) Actions(ctx context.Context) ([]Action, error) {
	var v []Action
	err := c.getJSON(ctx, "/v1/actions", &v)
	return v, err
}

// ActionRun fetches GET /v1/actions/runs/{run}.
func (c *Client) ActionRun(ctx context.Context, run string) (ActionRun, error) {
	var v ActionRun
	err := c.getJSON(ctx, "/v1/actions/runs/"+url.PathEscape(run), &v)
	return v, err
}

// StartAction asks the agent to run one of its actions: POST /v1/actions/run/{id}.
// The id is the only thing sent; the agent decides what runs. 404 means an
// unknown action and 409 one that is already running; both are *Error.
func (c *Client) StartAction(ctx context.Context, id string) (ActionRun, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/actions/run/"+url.PathEscape(id), nil)
	if err != nil {
		return ActionRun{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return ActionRun{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return ActionRun{}, &Error{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	var v ActionRun
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v)
	return v, err
}

// ErrLineTooLong is returned by Next for a line longer than the client
// accepts. The line has been skipped; Next may be called again.
var ErrLineTooLong = errors.New("log line too long; skipped")

// LogReader reads NDJSON log lines from a followed stream.
type LogReader struct {
	body io.ReadCloser
	br   *bufio.Reader
	line []byte // reused across lines; never larger than maxLogLine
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
	return &LogReader{body: resp.Body, br: bufio.NewReaderSize(resp.Body, 64*1024)}, nil
}

// Next returns the next log line, or io.EOF at the end of the stream. A line
// over maxLogLine yields ErrLineTooLong and the stream continues after it.
func (r *LogReader) Next() (LogLine, error) {
	var l LogLine
	b, err := r.readLine()
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return l, fmt.Errorf("decode log line: %w", err)
	}
	return l, nil
}

// readLine returns the next line without its newline. An oversized line is
// discarded up to its newline rather than buffered: json.Encoder escapes
// newlines inside strings, so a raw newline always ends one NDJSON value and
// reading resumes in sync. A final line without a newline is still returned.
func (r *LogReader) readLine() ([]byte, error) {
	r.line = r.line[:0]
	tooLong := false
	for {
		chunk, err := r.br.ReadSlice('\n')
		if !tooLong {
			if len(r.line)+len(chunk) > maxLogLine+1 { // +1 for the newline
				tooLong = true
				r.line = r.line[:0]
			} else {
				r.line = append(r.line, chunk...)
			}
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case err == nil:
			if tooLong {
				return nil, ErrLineTooLong
			}
			return r.line[:len(r.line)-1], nil
		case errors.Is(err, io.EOF) && tooLong:
			return nil, ErrLineTooLong
		case errors.Is(err, io.EOF) && len(r.line) > 0:
			return r.line, nil
		default:
			return nil, err
		}
	}
}

// Close releases the underlying connection.
func (r *LogReader) Close() error { return r.body.Close() }
