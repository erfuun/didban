package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/collect"
	"didban/internal/hub/store"
)

const (
	otherLabel   = "Other" // containers without a Compose project
	revisionFrom = "web"   // the service whose revision labels its app
	topErrors    = 5
	topErrorsAge = 24 * time.Hour
)

var openStatuses = []store.GroupStatus{store.StatusNew, store.StatusSeen}

func (s *server) overview(w http.ResponseWriter, r *http.Request) {
	now := s.Now()
	states := s.Hosts.Hosts()
	hosts := make([]HostView, 0, len(states))
	for _, h := range states {
		v, err := s.hostView(r.Context(), h, now)
		if err != nil {
			s.internalError(w, r, "host series", err)
			return
		}
		hosts = append(hosts, v)
	}
	errs, err := s.errorViews(r.Context(), store.ErrorFilter{Statuses: openStatuses, Since: now.Add(-topErrorsAge), Limit: topErrors}, now)
	if err != nil {
		s.internalError(w, r, "list errors", err)
		return
	}
	writeJSON(w, http.StatusOK, Overview{Apps: s.apps(states, now), Hosts: hosts, TopErrors: errs})
}

func (s *server) appDetail(w http.ResponseWriter, r *http.Request) {
	now := s.Now()
	app, ok := s.findApp(r.PathValue("project"), now)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	errs, err := s.errorViews(r.Context(), store.ErrorFilter{Statuses: openStatuses, Project: app.Project}, now)
	if err != nil {
		s.internalError(w, r, "list errors", err)
		return
	}
	writeJSON(w, http.StatusOK, AppDetail{App: app, Errors: errs})
}

func (s *server) serviceDetail(w http.ResponseWriter, r *http.Request) {
	now := s.Now()
	app, ok := s.findApp(r.PathValue("project"), now)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	name := r.PathValue("service")
	i := slices.IndexFunc(app.Services, func(v ServiceView) bool { return v.Service == name })
	if i < 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	// A scaled service has several containers; the first one stands for it.
	svc := app.Services[i]
	series, err := s.Store.ContainerSeries(r.Context(), svc.Host, svc.Container, now.Add(-time.Hour), now)
	if err != nil {
		s.internalError(w, r, "container series", err)
		return
	}
	// The store filters by project only; the largest page is filtered here.
	all, err := s.errorViews(r.Context(), store.ErrorFilter{Statuses: openStatuses, Project: app.Project, Limit: 500}, now)
	if err != nil {
		s.internalError(w, r, "list errors", err)
		return
	}
	errs := make([]ErrorView, 0, len(all))
	for _, e := range all {
		if slices.Contains(e.Services, name) {
			errs = append(errs, e)
		}
	}
	svcChecks := []CheckView{}
	for _, c := range app.Checks {
		if c.Service == name {
			svcChecks = append(svcChecks, c)
		}
	}
	writeJSON(w, http.StatusOK, ServiceDetail{Service: svc, Series: containerPointViews(series), Errors: errs, Checks: svcChecks})
}

// findApp returns the app with this Compose project. Containers without a
// project have no addressable app.
func (s *server) findApp(project string, now time.Time) (AppView, bool) {
	if project == "" {
		return AppView{}, false
	}
	for _, a := range s.apps(s.Hosts.Hosts(), now) {
		if a.Project == project {
			return a, true
		}
	}
	return AppView{}, false
}

// apps groups every known container by Compose project, across hosts. Every
// configured app is listed, in the configured order, even with no containers
// (removed, or its host not yet polled): it then shows as down. Unlisted
// projects follow by name, then Other.
func (s *server) apps(states []collect.HostState, now time.Time) []AppView {
	byProject := map[string][]ServiceView{}
	checks := map[string][]CheckView{}
	for _, h := range states {
		for _, c := range checkViews(h, now) {
			if c.Project != "" {
				checks[c.Project] = append(checks[c.Project], c)
			}
		}
		if h.Snapshot == nil {
			continue
		}
		for _, c := range h.Snapshot.Containers {
			byProject[c.Project] = append(byProject[c.Project], serviceView(h.Name, c, now))
		}
	}

	out := make([]AppView, 0, len(byProject))
	listed := map[string]bool{}
	add := func(project, label string, always bool) {
		svcs, ok := byProject[project]
		if (!ok && len(checks[project]) == 0 && !always) || listed[project] {
			return
		}
		listed[project] = true
		out = append(out, appView(project, label, svcs, checks[project]))
	}
	for _, a := range s.Apps {
		if a.Project != "" {
			add(a.Project, a.Label, true)
		}
	}
	var rest []string
	for _, m := range []map[string]bool{keys(byProject), keys(checks)} {
		for p := range m {
			if p != "" && !listed[p] && !slices.Contains(rest, p) {
				rest = append(rest, p)
			}
		}
	}
	slices.Sort(rest)
	for _, p := range rest {
		add(p, p, false)
	}
	add("", otherLabel, false)
	return out
}

func keys[V any](m map[string]V) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

func appView(project, label string, svcs []ServiceView, checks []CheckView) AppView {
	if checks == nil {
		checks = []CheckView{}
	}
	slices.SortFunc(checks, func(a, b CheckView) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(svcs, func(a, b ServiceView) int {
		return cmp.Or(cmp.Compare(a.Service, b.Service), cmp.Compare(a.Host, b.Host), cmp.Compare(a.Container, b.Container))
	})
	if len(svcs) == 0 {
		return AppView{Project: project, Label: label, Status: statusDown, Services: []ServiceView{}, Checks: checks}
	}
	app := AppView{Project: project, Label: label, Status: statusOK, Services: svcs, Checks: checks}
	for _, c := range checks {
		app.Status = worse(app.Status, c.Status)
	}
	for _, v := range svcs {
		app.Status = worse(app.Status, v.Status)
		if app.Revision == "" && v.Revision != "" {
			app.Revision = v.Revision
		}
	}
	for _, v := range svcs {
		if v.Service == revisionFrom && v.Revision != "" {
			app.Revision = v.Revision
			break
		}
	}
	return app
}

func serviceView(host string, c agentapi.Container, now time.Time) ServiceView {
	v := ServiceView{
		Host: host, Project: c.Project, Service: c.Service, Container: c.Name,
		State: c.State, Health: c.Health, Status: serviceStatus(c),
		RestartCount: c.RestartCount, CPUPercent: c.CPUPercent,
		MemBytes: c.MemBytes, MemLimit: c.MemLimit, Revision: c.Revision,
	}
	if c.State == "running" && !c.StartedAt.IsZero() && now.After(c.StartedAt) {
		v.UptimeSec = int64(now.Sub(c.StartedAt) / time.Second)
	}
	return v
}

func serviceStatus(c agentapi.Container) string {
	switch {
	case c.State != "running":
		return statusDown
	case c.Health == "unhealthy" || c.Health == "starting":
		return statusWarn
	}
	return statusOK
}

var statusRank = map[string]int{statusOK: 0, statusWarn: 1, statusDown: 2}

func worse(a, b string) string {
	if statusRank[b] > statusRank[a] {
		return b
	}
	return a
}

// errorViews lists groups and attaches their last-24h hourly counts.
func (s *server) errorViews(ctx context.Context, f store.ErrorFilter, now time.Time) ([]ErrorView, error) {
	groups, err := s.Store.ListErrors(ctx, f)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	hourly, err := s.Store.ErrorHourly(ctx, ids, now)
	if err != nil {
		return nil, err
	}
	out := make([]ErrorView, 0, len(groups))
	for _, g := range groups {
		out = append(out, errorView(g, hourly[g.ID]))
	}
	return out, nil
}

func errorView(g store.ErrorGroup, hours [24]int) ErrorView {
	v := ErrorView{
		ID: g.ID, Title: g.Title, Project: g.Project, Services: g.Services,
		FirstSeen: g.FirstSeen, LastSeen: g.LastSeen, Count: g.Count,
		Spark24h: hours, Status: string(g.Status),
	}
	if v.Services == nil {
		v.Services = []string{}
	}
	for _, n := range hours {
		v.Count24h += int64(n)
	}
	return v
}
