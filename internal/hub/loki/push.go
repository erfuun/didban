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
	url         string
	hc          *http.Client
	maxBuffered int

	flushEvery, backoffMin, backoffMax, finalTimeout, attemptTimeout time.Duration
	maxBatchBytes                                                    int

	mu      sync.Mutex
	buf     []Entry
	pending []Entry // batch being delivered; still counts as buffered
	dropped atomic.Uint64
	kick    chan struct{}
}

// NewPusher returns a Pusher that holds at most maxBuffered undelivered entries.
func NewPusher(baseURL string, hc *http.Client, maxBuffered int) *Pusher {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Pusher{
		url: strings.TrimRight(baseURL, "/") + "/loki/api/v1/push", hc: hc, maxBuffered: maxBuffered,
		flushEvery: defaultFlushEvery, backoffMin: defaultBackoffMin, backoffMax: defaultBackoffMax,
		finalTimeout: defaultFinalFlush, attemptTimeout: defaultAttempt, maxBatchBytes: defaultBatchBytes,
		kick: make(chan struct{}, 1),
	}
}

// Dropped returns how many entries were discarded (buffer full or rejected by Loki).
func (p *Pusher) Dropped() uint64 { return p.dropped.Load() }

// Add queues an entry. It returns false, and counts a drop, when the buffer
// (including entries in flight) is full.
func (p *Pusher) Add(e Entry) bool {
	p.mu.Lock()
	if len(p.buf)+len(p.pending) >= p.maxBuffered {
		p.mu.Unlock()
		p.dropped.Add(1)
		return false
	}
	p.buf = append(p.buf, e)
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
				p.release()
				break
			}
			if !retry {
				p.dropped.Add(uint64(len(batch)))
				p.release()
				break
			}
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
			p.pending, p.buf = nil, nil
			p.mu.Unlock()
			p.dropped.Add(uint64(lost))
			return
		}
		if err != nil {
			p.dropped.Add(uint64(len(batch)))
		}
		p.release()
	}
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
// Neither log lines nor response bodies are ever logged.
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
		return true, fmt.Errorf("loki push: %w", stripURL(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode <= 299:
		return false, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return true, fmt.Errorf("loki push: status %d", resp.StatusCode)
	default:
		slog.Warn("loki rejected a batch; dropping it", "status", resp.StatusCode, "entries", len(batch))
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
