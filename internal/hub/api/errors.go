package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"didban/internal/hub/loki"
	"didban/internal/hub/store"
)

const (
	maxBody      = 4 << 10
	sampleWindow = time.Second
	sampleLimit  = 100
)

// storeError maps store sentinel errors to their HTTP answers.
func (s *server) storeError(w http.ResponseWriter, r *http.Request, what string, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, store.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_status")
	default:
		s.internalError(w, r, what, err)
	}
}

func (s *server) errorList(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	f := store.ErrorFilter{Project: v.Get("project")}
	for _, st := range v["status"] {
		f.Statuses = append(f.Statuses, store.GroupStatus(st))
	}
	errs, err := s.errorViews(r.Context(), f, s.Now())
	if err != nil {
		s.storeError(w, r, "list errors", err)
		return
	}
	writeJSON(w, http.StatusOK, errs)
}

func (s *server) errorDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	g, err := s.Store.GetError(r.Context(), id)
	if err != nil {
		s.storeError(w, r, "get error", err)
		return
	}
	now := s.Now()
	hourly, err := s.Store.ErrorHourly(r.Context(), []int64{id}, now)
	if err != nil {
		s.internalError(w, r, "error hourly", err)
		return
	}
	writeJSON(w, http.StatusOK, ErrorDetail{Error: errorView(g, hourly[id]), Sample: s.sample(r.Context(), g)})
}

// sample finds the group's latest occurrence in Loki: same host and
// container, within a second of SampleTime, with the group's fingerprint.
// The occurrence and its Loki entry share one timestamp, so the lookup reads
// forward from SampleTime first; reading from a second earlier would let a
// burst of other lines fill the limit. Only if that finds nothing does it
// read backward over the second before. The sample only illustrates the
// group, so a failed lookup leaves it empty rather than failing the page.
func (s *server) sample(ctx context.Context, g store.ErrorGroup) *LogEvent {
	if g.SampleHost == "" || g.SampleContainer == "" || g.SampleTime.IsZero() {
		return nil
	}
	forward := loki.LogQuery{
		Host: g.SampleHost, Container: g.SampleContainer,
		From: g.SampleTime, To: g.SampleTime.Add(sampleWindow),
		Limit: sampleLimit, Forward: true,
	}
	backward := forward
	backward.From, backward.To, backward.Forward = g.SampleTime.Add(-sampleWindow), g.SampleTime, false
	for _, q := range []loki.LogQuery{forward, backward} {
		results, err := s.query(ctx, q)
		if err != nil {
			if !errors.Is(err, loki.ErrInvalidQuery) && ctx.Err() == nil {
				s.Log.Warn("api: error sample lookup", "err", err)
			}
			return nil
		}
		if v := closestMatch(results, g); v != nil {
			return v
		}
	}
	return nil
}

// closestMatch returns the result with the group's fingerprint nearest to
// its sample time.
func closestMatch(results []loki.Result, g store.ErrorGroup) *LogEvent {
	var best *loki.Result
	for i, res := range results {
		if res.Fingerprint != g.Key {
			continue
		}
		if best == nil || absDur(res.Time.Sub(g.SampleTime)) < absDur(best.Time.Sub(g.SampleTime)) {
			best = &results[i]
		}
	}
	if best == nil {
		return nil
	}
	v := resultView(*best)
	return &v
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

type statusBody struct {
	Status string `json:"status"`
}

func (s *server) errorStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return
	}
	var body statusBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	// A second Decode must hit EOF: dec.More alone accepts a stray "}" or "]".
	var extra json.RawMessage
	if err := dec.Decode(&body); err != nil || dec.Decode(&extra) != io.EOF {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := s.Store.SetErrorStatus(r.Context(), id, store.GroupStatus(body.Status)); err != nil {
		s.storeError(w, r, "set error status", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
