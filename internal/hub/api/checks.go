package api

import (
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/collect"
)

const (
	// A result is stale once it is older than three of its intervals plus
	// this grace, which covers a slow run and a late poll.
	checkStaleGrace = 30 * time.Second
	staleIntervals  = 3
)

// checkViews turns a host's latest check results into views. A result's age is
// counted from the hub's fetch time plus the age the agent reported, so the
// agent's clock never decides anything.
func checkViews(h collect.HostState, now time.Time) []CheckView {
	out := make([]CheckView, 0, len(h.Checks))
	for _, r := range h.Checks {
		updated := h.ChecksAt.Add(-time.Duration(r.AgeSec) * time.Second)
		maxAge := time.Duration(staleIntervals*r.IntervalSec)*time.Second + checkStaleGrace
		v := CheckView{
			ID: r.ID, Label: r.Label, Host: h.Name, Project: r.Project, Service: r.Service,
			Status: checkStatus(r.Status), Summary: r.Summary, Detail: r.Detail,
			Metrics: r.Metrics, UpdatedAt: updated, Stale: now.Sub(updated) > maxAge,
		}
		if v.Metrics == nil {
			v.Metrics = map[string]float64{}
		}
		if v.Stale && v.Status == statusOK {
			v.Status = statusWarn
		}
		out = append(out, v)
	}
	return out
}

func checkStatus(s string) string {
	switch s {
	case agentapi.CheckOK:
		return statusOK
	case agentapi.CheckWarn:
		return statusWarn
	}
	return statusDown // fail, and anything the agent says that the hub does not know
}
