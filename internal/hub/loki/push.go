package loki

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	batchSize         = 500
	defaultFlushEvery = time.Second
	defaultBackoffMin = time.Second
	defaultBackoffMax = 30 * time.Second
	defaultFinalFlush = 5 * time.Second
	defaultAttempt    = 15 * time.Second
	defaultBatchBytes = 4 << 20 // stays below the default Loki ingestion burst size
)

// Labels are the Loki stream labels used by the hub.
type Labels struct {
	Host, Project, Service, Container, Source string
}

func (l Labels) toMap() map[string]string {
	m := map[string]string{}
	for k, v := range map[string]string{
		"host": l.Host, "project": l.Project, "service": l.Service,
		"container": l.Container, "source": l.Source,
	} {
		if v != "" { // Loki rejects empty label values.
			m[k] = v
		}
	}
	return m
}

// Entry is one log event to push. Meta carries structured metadata
// (level, fingerprint).
type Entry struct {
	Labels Labels
	Time   time.Time
	Line   string
	Meta   map[string]string
}

// Pusher buffers entries and delivers them to Loki in batches.
type Pusher struct {
	// Log receives delivery problems; nil uses slog.Default().
	Log *slog.Logger

	url         string
	logURL      string // url with any password masked; the only form that is logged
	hc          *http.Client
	maxBuffered int
	maxBytes    int

	flushEvery, backoffMin, backoffMax, finalTimeout, attemptTimeout time.Duration
	maxBatchBytes                                                    int

	mu      sync.Mutex
	buf     []Entry
	pending []Entry // batch being delivered; still counts as buffered
	bytes   int     // size of buf and pending, see entrySize
	dropped atomic.Uint64
	kick    chan struct{}

	failingSince time.Time // start of the current delivery outage; Run goroutine only
}

// NewPusher returns a Pusher that holds at most maxBuffered undelivered
// entries, and at most maxBytes of them as counted by entrySize.
func NewPusher(baseURL string, hc *http.Client, maxBuffered, maxBytes int) *Pusher {
	if hc == nil {
		hc = http.DefaultClient
	}
	pushURL := strings.TrimRight(baseURL, "/") + "/loki/api/v1/push"
	return &Pusher{
		url: pushURL, logURL: redactURL(pushURL), hc: hc, maxBuffered: maxBuffered, maxBytes: maxBytes,
		flushEvery: defaultFlushEvery, backoffMin: defaultBackoffMin, backoffMax: defaultBackoffMax,
		finalTimeout: defaultFinalFlush, attemptTimeout: defaultAttempt, maxBatchBytes: defaultBatchBytes,
		kick: make(chan struct{}, 1),
	}
}

// redactURL masks the password of a URL that carries userinfo. An
// unparsable URL is not echoed at all, since it may still hold a secret.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid URL)"
	}
	return u.Redacted()
}

func (p *Pusher) logger() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

// entrySize approximates the memory an entry holds: its line and label values.
func entrySize(e Entry) int {
	l := e.Labels
	return len(e.Line) + len(l.Host) + len(l.Project) + len(l.Service) + len(l.Container) + len(l.Source)
}

// Dropped returns how many entries were discarded (buffer full or rejected by Loki).
func (p *Pusher) Dropped() uint64 { return p.dropped.Load() }

// Add queues an entry. It returns false, and counts a drop, when the buffer
// (including entries in flight) is full by count or by bytes.
func (p *Pusher) Add(e Entry) bool {
	size := entrySize(e)
	p.mu.Lock()
	if len(p.buf)+len(p.pending) >= p.maxBuffered || p.bytes+size > p.maxBytes {
		p.mu.Unlock()
		p.dropped.Add(1)
		return false
	}
	p.buf = append(p.buf, e)
	p.bytes += size
	full := len(p.buf) >= batchSize
	p.mu.Unlock()
	if full {
		select {
		case p.kick <- struct{}{}:
		default:
		}
	}
	return true
}

// Run delivers entries until ctx is cancelled, then makes one last bounded
// flush attempt.
func (p *Pusher) Run(ctx context.Context) {
	t := time.NewTicker(p.flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			p.finalFlush()
			return
		case <-t.C:
		case <-p.kick:
		}
		p.drain(ctx)
	}
}

// next returns the batch to deliver, reusing a batch that failed earlier.
func (p *Pusher) next() []Entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil && len(p.buf) > 0 {
		// Cut by count and by line bytes so one batch never exceeds what
		// Loki accepts; a single oversized entry still goes out alone.
		n, size := 0, 0
		for n < len(p.buf) && n < batchSize {
			size += len(p.buf[n].Line)
			if n > 0 && size > p.maxBatchBytes {
				break
			}
			n++
		}
		p.pending = append([]Entry(nil), p.buf[:n]...)
		p.buf = p.buf[n:]
	}
	return p.pending
}

func (p *Pusher) release() {
	p.mu.Lock()
	for _, e := range p.pending {
		p.bytes -= entrySize(e)
	}
	p.pending = nil
	p.mu.Unlock()
}

// drain delivers everything buffered, retrying retryable failures with backoff.
func (p *Pusher) drain(ctx context.Context) {
	for ctx.Err() == nil {
		batch := p.next()
		if batch == nil {
			return
		}
		backoff := p.backoffMin
		for {
			retry, err := p.post(ctx, batch)
			if err == nil {
				p.noteRecovered()
				p.release()
				break
			}
			if !retry {
				p.dropped.Add(uint64(len(batch)))
				p.release()
				break
			}
			p.noteFailing(err)
			select {
			case <-ctx.Done():
				return // the batch stays pending for the final flush
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, p.backoffMax)
		}
	}
}

// finalFlush makes a single attempt per remaining batch under a short timeout.
func (p *Pusher) finalFlush() {
	ctx, cancel := context.WithTimeout(context.Background(), p.finalTimeout)
	defer cancel()
	for {
		batch := p.next()
		if batch == nil {
			return
		}
		retry, err := p.post(ctx, batch)
		if err != nil && retry {
			// Giving up: whatever is left will never be delivered.
			p.mu.Lock()
			lost := len(p.pending) + len(p.buf)
			p.pending, p.buf, p.bytes = nil, nil, 0
			p.mu.Unlock()
			p.dropped.Add(uint64(lost))
			p.logger().Warn("loki final flush failed; entries lost", "url", p.logURL, "lost", lost, "err", err)
			return
		}
		if err != nil {
			p.dropped.Add(uint64(len(batch)))
		}
		p.release()
	}
}

// noteFailing logs the first retryable failure of an outage with its cause.
// The cause may name the Loki URL, which is fine in the server log once its
// password is masked; request bodies and log lines are never logged.
func (p *Pusher) noteFailing(err error) {
	if !p.failingSince.IsZero() {
		return
	}
	p.failingSince = time.Now()
	p.mu.Lock()
	buffered := len(p.buf) + len(p.pending)
	p.mu.Unlock()
	p.logger().Warn("loki push failing; retrying with backoff", "url", p.logURL, "err", err, "buffered", buffered)
}

// noteRecovered logs the end of an outage once a push succeeds again.
func (p *Pusher) noteRecovered() {
	if p.failingSince.IsZero() {
		return
	}
	p.logger().Info("loki push recovered", "url", p.logURL,
		"down_for", time.Since(p.failingSince).Round(time.Second), "dropped_total", p.Dropped())
	p.failingSince = time.Time{}
}

type pushStream struct {
	Stream map[string]string `json:"stream"`
	Values [][]any           `json:"values"`
}

func buildPushBody(batch []Entry) ([]byte, error) {
	sorted := append([]Entry(nil), batch...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Time.Before(sorted[j].Time) })
	idx := map[Labels]int{}
	var streams []pushStream
	for _, e := range sorted {
		i, ok := idx[e.Labels]
		if !ok {
			i = len(streams)
			idx[e.Labels] = i
			streams = append(streams, pushStream{Stream: e.Labels.toMap()})
		}
		meta := e.Meta
		if meta == nil {
			meta = map[string]string{}
		}
		streams[i].Values = append(streams[i].Values,
			[]any{strconv.FormatInt(e.Time.UnixNano(), 10), e.Line, meta})
	}
	return json.Marshal(map[string]any{"streams": streams})
}

// post sends one batch. retry reports whether a failure is worth retrying:
// network errors, 429 and 5xx are; other 4xx answers never succeed.
// The error keeps the transport cause for the server log only; neither log
// lines nor response bodies are ever logged.
func (p *Pusher) post(ctx context.Context, batch []Entry) (retry bool, err error) {
	body, err := buildPushBody(batch)
	if err != nil {
		return false, err
	}
	// A silent Loki or proxy must not stall the pipeline: bound every attempt.
	ctx, cancel := context.WithTimeout(ctx, p.attemptTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.hc.Do(req)
	if err != nil {
		return true, fmt.Errorf("loki push: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode <= 299:
		return false, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return true, fmt.Errorf("loki push: status %d", resp.StatusCode)
	default:
		p.logger().Warn("loki rejected a batch; dropping it", "status", resp.StatusCode, "entries", len(batch))
		return false, fmt.Errorf("loki push: status %d", resp.StatusCode)
	}
}

// stripURL reduces a transport error to a message that is safe to surface.
// *url.Error and net.OpError embed the internal Loki address and, for
// queries, the user search text, so only context outcomes are preserved.
func stripURL(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	}
	return errors.New("connection failed")
}
