package api

import (
	"encoding/json"
	"errors"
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
	errs, err := s.errorViews(r, f, s.Now())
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
	writeJSON(w, http.StatusOK, ErrorDetail{Error: errorView(g, hourly[id]), Sample: s.sample(r, g)})
}

// sample finds the group's latest occurrence in Loki: same host and
// container, within a second of SampleTime, with the group's fingerprint.
// The sample only illustrates the group, so a failed lookup leaves it empty
// rather than failing the page.
func (s *server) sample(r *http.Request, g store.ErrorGroup) *LogEvent {
	if g.SampleHost == "" || g.SampleContainer == "" || g.SampleTime.IsZero() {
		return nil
	}
	q := loki.LogQuery{
		Host: g.SampleHost, Container: g.SampleContainer,
		From: g.SampleTime.Add(-sampleWindow), To: g.SampleTime.Add(sampleWindow),
		Limit: sampleLimit, Forward: true,
	}
	results, err := s.query(r.Context(), q)
	if err != nil {
		if !errors.Is(err, loki.ErrInvalidQuery) && r.Context().Err() == nil {
			s.Log.Warn("api: error sample lookup", "err", err)
		}
		return nil
	}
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
	if err := dec.Decode(&body); err != nil || dec.More() {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := s.Store.SetErrorStatus(r.Context(), id, store.GroupStatus(body.Status)); err != nil {
		s.storeError(w, r, "set error status", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
