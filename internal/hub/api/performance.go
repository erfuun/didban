package api

import (
	"cmp"
	"net/http"
	"slices"
	"time"

	"didban/internal/hub/collect"
	"didban/internal/hub/store"
	"didban/internal/stats"
)

// perfBuckets is how many slices a check's latency series is cut into. It
// equals CHART_POINTS in web/src/chartData.ts, the most points the charts draw,
// so the UI never has to average percentiles (an average of p99s hides spikes).
const perfBuckets = 10

// rawSpan is the longest range served from raw host samples; longer ranges
// come from 5-minute averages (see store.HostSeries).
const rawSpan = 48 * time.Hour

func (s *server) performance(w http.ResponseWriter, r *http.Request) {
	rangeName := r.URL.Query().Get("range")
	if rangeName == "" {
		rangeName = "24h"
	}
	span, ok := hostRanges[rangeName]
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_range")
		return
	}
	now := s.Now()
	from := now.Add(-span)

	// Checks use [from, to) so the range end is exclusive; +1ns keeps a run
	// that happened exactly now.
	perf, err := s.Store.CheckPerformance(r.Context(), from, now.Add(time.Nanosecond), perfBuckets)
	if err != nil {
		s.internalError(w, r, "check performance", err)
		return
	}
	hosts := s.Hosts.Hosts()
	labels := map[[2]string]CheckView{}
	for _, h := range hosts {
		for _, c := range checkViews(h, now) {
			labels[[2]string{h.Name, c.ID}] = c
		}
	}
	out := Performance{Range: rangeName, From: from.UTC(), To: now.UTC(), Checks: []CheckPerfView{}, Hosts: []HostPerfView{}}
	for _, p := range perf {
		v := CheckPerfView{
			ID: p.ID, Label: p.ID, Host: p.Host, Runs: p.Runs, Failures: p.Failures,
			Availability: p.Availability(), Latency: p.Latency, Series: []LatencyPoint{},
		}
		if c, ok := labels[[2]string{p.Host, p.ID}]; ok {
			v.Label, v.Project, v.Service = c.Label, c.Project, c.Service
		}
		for _, b := range p.Series {
			v.Series = append(v.Series, LatencyPoint{Time: b.Time, P50: b.P50, P95: b.P95, P99: b.P99})
		}
		out.Checks = append(out.Checks, v)
	}

	basis := "raw"
	if span > rawSpan {
		basis = "avg5m"
	}
	for _, h := range hosts {
		points, err := s.Store.HostSeries(r.Context(), h.Name, from, now)
		if err != nil {
			s.internalError(w, r, "host performance", err)
			return
		}
		out.Hosts = append(out.Hosts, hostPerf(h, points, basis))
	}
	slices.SortFunc(out.Hosts, func(a, b HostPerfView) int { return cmp.Compare(a.Host, b.Host) })
	writeJSON(w, http.StatusOK, out)
}

func hostPerf(h collect.HostState, points []store.HostPoint, basis string) HostPerfView {
	n := len(points)
	cpu, load, mem, disk := make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)
	for i, p := range points {
		cpu[i], load[i], mem[i], disk[i] = p.CPUPercent, p.Load1, p.MemUsedPercent, p.DiskMaxPercent
	}
	v := HostPerfView{
		Host: h.Name, Reachable: h.Reachable, Basis: basis,
		CPU: stats.Summarize(cpu), Load1: stats.Summarize(load), Mem: stats.Summarize(mem), Disk: stats.Summarize(disk),
	}
	if h.Snapshot != nil {
		v.NumCPU = h.Snapshot.Host.NumCPU
	}
	return v
}
