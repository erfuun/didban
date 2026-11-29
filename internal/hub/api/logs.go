package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"didban/internal/hub/collect"
	"didban/internal/hub/loki"
)

const (
	defaultLogLimit = 500
	defaultLogSpan  = time.Hour
	contextLimit    = 50
	contextSpan     = time.Hour // how far context looks on either side
	queryTimeout    = 30 * time.Second
	liveBuffer      = 256
	// sseWriteTimeout drops a client that stops reading; the server itself
	// has no WriteTimeout because streams are long-lived.
	sseWriteTimeout = 30 * time.Second
)

// invalidQuery wraps a fixed message, never user input, in loki.ErrInvalidQuery.
func invalidQuery(msg string) error {
	return fmt.Errorf("%w: %s", loki.ErrInvalidQuery, msg)
}

// writeInvalidQuery answers 400 with the rule that failed. Every
// ErrInvalidQuery message is a constant of this package or of
// loki.BuildLogQL, which only names fields and limits.
func writeInvalidQuery(w http.ResponseWriter, err error) {
	detail := strings.TrimPrefix(err.Error(), loki.ErrInvalidQuery.Error()+": ")
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_query", "detail": detail})
}

func parseTime(v, name string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, invalidQuery(name + " must be an RFC 3339 time")
	}
	return t, nil
}

// parseLogQuery reads a log filter from the query string and validates it
// with the same rules as the LogQL builder. to defaults to now and from to
// one hour before to.
func parseLogQuery(r *http.Request, now time.Time) (loki.LogQuery, error) {
	v := r.URL.Query()
	q := loki.LogQuery{
		Host: v.Get("host"), Project: v.Get("project"),
		Services: v["service"], Levels: v["level"], Text: v.Get("q"),
		To: now,
	}
	var err error
	if s := v.Get("to"); s != "" {
		if q.To, err = parseTime(s, "to"); err != nil {
			return loki.LogQuery{}, err
		}
	}
	q.From = q.To.Add(-defaultLogSpan)
	if s := v.Get("from"); s != "" {
		if q.From, err = parseTime(s, "from"); err != nil {
			return loki.LogQuery{}, err
		}
	}
	if s := v.Get("limit"); s != "" {
		if q.Limit, err = strconv.Atoi(s); err != nil {
			return loki.LogQuery{}, invalidQuery("limit must be a whole number")
		}
	}
	switch v.Get("regex") {
	case "", "0":
	case "1":
		q.Regex = true
	default:
		return loki.LogQuery{}, invalidQuery("regex must be 0 or 1")
	}
	if _, err := loki.BuildLogQL(q); err != nil {
		return loki.LogQuery{}, err
	}
	if q.Limit == 0 {
		q.Limit = defaultLogLimit
	}
	return q, nil
}

// query runs q under its own deadline: with no server WriteTimeout, a hung
// Loki would otherwise hold the request open.
func (s *server) query(ctx context.Context, q loki.LogQuery) ([]loki.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	return s.Logs.Query(ctx, q)
}

// lokiError answers a failed query. Loki's own text never reaches the client.
func (s *server) lokiError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, loki.ErrInvalidQuery) {
		writeInvalidQuery(w, err)
		return
	}
	if r.Context().Err() == nil {
		s.Log.Error("api: log query", "route", r.Pattern, "err", err)
	}
	writeError(w, http.StatusBadGateway, "logs_unavailable")
}

func (s *server) logs(w http.ResponseWriter, r *http.Request) {
	q, err := parseLogQuery(r, s.Now())
	if err != nil {
		writeInvalidQuery(w, err)
		return
	}
	results, err := s.query(r.Context(), q)
	if err != nil {
		s.lokiError(w, r, err)
		return
	}
	outages, err := s.Store.Outages(r.Context(), q.Host, q.From, q.To)
	if err != nil {
		s.internalError(w, r, "outages", err)
		return
	}
	writeJSON(w, http.StatusOK, LogsResult{
		Events:    resultViews(results),
		Outages:   outageViews(outages),
		Truncated: len(results) == q.Limit,
	})
}

func (s *server) logContext(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	container := v.Get("container")
	if container == "" {
		writeInvalidQuery(w, invalidQuery("container is required"))
		return
	}
	at, err := parseTime(v.Get("time"), "time")
	if err != nil {
		writeInvalidQuery(w, err)
		return
	}
	before := loki.LogQuery{Host: v.Get("host"), Container: container, From: at.Add(-contextSpan), To: at, Limit: contextLimit}
	if _, err := loki.BuildLogQL(before); err != nil {
		writeInvalidQuery(w, err)
		return
	}
	after := before
	after.From, after.To, after.Forward = at, at.Add(contextSpan), true

	older, err := s.query(r.Context(), before)
	if err != nil {
		s.lokiError(w, r, err)
		return
	}
	newer, err := s.query(r.Context(), after)
	if err != nil {
		s.lokiError(w, r, err)
		return
	}
	// The backward query returns newest first; both lists read oldest first.
	slices.Reverse(older)
	writeJSON(w, http.StatusOK, LogContext{Before: resultViews(older), After: resultViews(newer)})
}

// liveFilter applies a log filter to live events. From, To and Limit do not
// apply to a live tail.
type liveFilter struct {
	q  loki.LogQuery
	re *regexp.Regexp
}

func newLiveFilter(q loki.LogQuery) (liveFilter, error) {
	f := liveFilter{q: q}
	if q.Regex && q.Text != "" {
		re, err := regexp.Compile(q.Text)
		if err != nil {
			return liveFilter{}, invalidQuery("text is not a valid regular expression")
		}
		f.re = re
	}
	return f, nil
}

// Match mirrors the LogQL the same filter would build: exact labels, any of
// the services and levels, and a case-sensitive substring or RE2 match.
func (f liveFilter) Match(e collect.LogEvent) bool {
	q := f.q
	switch {
	case e.Host != q.Host,
		q.Project != "" && e.Project != q.Project,
		len(q.Services) > 0 && !slices.Contains(q.Services, e.Service),
		len(q.Levels) > 0 && !slices.Contains(q.Levels, e.Level):
		return false
	case f.re != nil:
		return f.re.MatchString(e.Text)
	}
	return strings.Contains(e.Text, q.Text)
}

func (s *server) liveLogs(w http.ResponseWriter, r *http.Request) {
	q, err := parseLogQuery(r, s.Now())
	if err != nil {
		writeInvalidQuery(w, err)
		return
	}
	filter, err := newLiveFilter(q)
	if err != nil {
		writeInvalidQuery(w, err)
		return
	}
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		writeError(w, http.StatusTooManyRequests, "too_many_streams")
		return
	}
	// Subscribe before the first byte so the client never misses an event
	// published after it saw the stream open.
	events, unsubscribe := s.Live.Subscribe(liveBuffer)
	defer unsubscribe()

	rc := http.NewResponseController(w)
	// A per-write deadline would outlive this response on a kept-alive
	// connection, so it is cleared on the way out.
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	send := func(chunk string) bool {
		if err := rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		if _, err := io.WriteString(w, chunk); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if !send(": connected\n\n") {
		return
	}

	ping := time.NewTicker(s.PingEvery)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			// The session was checked only when the stream opened; re-check it
			// without refreshing it, and fail closed on a store error.
			if ok, err := s.Auth.Active(r.Context()); err != nil || !ok {
				return
			}
			if !send(": ping\n\n") {
				return
			}
		case e, ok := <-events:
			if !ok {
				return
			}
			if !filter.Match(e) {
				continue
			}
			// json.Marshal escapes newlines, so the event is one data line.
			data, err := json.Marshal(liveEventView(e))
			if err != nil {
				continue
			}
			if !send("event: log\ndata: " + string(data) + "\n\n") {
				return
			}
		}
	}
}
