package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"didban/internal/hub/collect"
	"didban/internal/hub/store"
)

const (
	staleAfter  = 45 * time.Second // three missed 15 s polls
	sparkSpan   = time.Hour
	sparkStep   = 5 * time.Minute
	topServices = 5
)

// hostRanges are the only ranges the host page offers; each ends at now.
var hostRanges = map[string]time.Duration{
	"1h":  time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
}

func (s *server) hostDetail(w http.ResponseWriter, r *http.Request) {
	span := time.Hour
	if v := r.URL.Query().Get("range"); v != "" {
		var ok bool
		if span, ok = hostRanges[v]; !ok {
			writeError(w, http.StatusBadRequest, "invalid_range")
			return
		}
	}
	name := r.PathValue("host")
	hosts := s.Hosts.Hosts()
	i := slices.IndexFunc(hosts, func(h collect.HostState) bool { return h.Name == name })
	if i < 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	h := hosts[i]
	now := s.Now()
	view, err := s.hostView(r.Context(), h, now)
	if err != nil {
		s.internalError(w, r, "host series", err)
		return
	}
	// Series size is bounded by retention (raw 48 h, rollups 30 days).
	series, err := s.Store.HostSeries(r.Context(), name, now.Add(-span), now)
	if err != nil {
		s.internalError(w, r, "host series", err)
		return
	}
	var svcs []ServiceView
	if h.Snapshot != nil {
		for _, c := range h.Snapshot.Containers {
			svcs = append(svcs, serviceView(name, c, now))
		}
	}
	writeJSON(w, http.StatusOK, HostDetail{
		Host:   view,
		Series: hostPointViews(series),
		TopCPU: topBy(svcs, func(v ServiceView) float64 { return v.CPUPercent }),
		TopMem: topBy(svcs, func(v ServiceView) float64 { return float64(v.MemBytes) }),
	})
}

// topBy returns the topServices largest entries by key, largest first.
func topBy(svcs []ServiceView, key func(ServiceView) float64) []ServiceView {
	out := slices.Clone(svcs)
	slices.SortStableFunc(out, func(a, b ServiceView) int { return cmp.Compare(key(b), key(a)) })
	if out == nil {
		out = []ServiceView{}
	}
	return out[:min(len(out), topServices)]
}

// hostView reports the last known figures, which are kept while a host is
// unreachable so the UI can show them as stale.
func (s *server) hostView(ctx context.Context, h collect.HostState, now time.Time) (HostView, error) {
	v := HostView{
		Name: h.Name, Reachable: h.Reachable, LastSeen: h.LastSeen, LastError: h.LastError,
		Stale: !h.Reachable || now.Sub(h.LastSeen) > staleAfter,
	}
	if h.Snapshot != nil {
		hs := h.Snapshot.Host
		v.CPUPercent, v.Load1, v.NumCPU = hs.CPUPercent, hs.Load1, hs.NumCPU
		v.MemUsedPercent = store.MemUsedPercent(hs)
		v.DiskMaxPercent = store.DiskMaxPercent(hs.Disks)
	}
	points, err := s.Store.HostSeries(ctx, h.Name, now.Add(-sparkSpan), now)
	if err != nil {
		return HostView{}, err
	}
	v.CPUSpark = cpuSpark(points, now)
	v.Units = unitViews(h, now)
	v.Checks = []CheckView{}
	for _, c := range checkViews(h, now) {
		if c.Project == "" {
			v.Checks = append(v.Checks, c)
		}
	}
	return v, nil
}

// cpuSpark averages CPU into fixed 5-minute buckets ending at now, oldest
// first. A bucket without samples is 0.
func cpuSpark(points []store.HostPoint, now time.Time) []float64 {
	n := int(sparkSpan / sparkStep)
	sums, counts := make([]float64, n), make([]int, n)
	start := now.Add(-sparkSpan)
	for _, p := range points {
		i := int(p.Time.Sub(start) / sparkStep)
		if i < 0 {
			continue
		}
		i = min(i, n-1) // a sample exactly at now belongs to the last bucket
		sums[i] += p.CPUPercent
		counts[i]++
	}
	for i := range sums {
		if counts[i] > 0 {
			sums[i] /= float64(counts[i])
		}
	}
	return sums
}
