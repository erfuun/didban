package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"didban/internal/hub/alert"
	"didban/internal/hub/collect"
	"didban/internal/hub/loki"
	"didban/internal/hub/store"
)

const (
	mcpDefaultLogLimit     = 50
	mcpMaxLogLimit         = 200
	mcpDefaultContextLimit = 25
	mcpMaxContextLimit     = 50
	mcpDefaultErrorLimit   = 25
	mcpMaxErrorLimit       = 100
	mcpDefaultAlertLimit   = 30
	mcpMaxAlertLimit       = 100
	mcpMaxSeriesPoints     = 60
)

func readOnlyAnnotations(title string) *mcp.ToolAnnotations {
	f := false
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		DestructiveHint: &f,
		OpenWorldHint:   &f,
	}
}

// mcpHandler builds the stateless Streamable HTTP MCP endpoint for the hub.
// All registered tools are strictly read-only.
func (s *server) mcpHandler() http.Handler {
	ver := s.Version
	if ver == "" {
		ver = "dev"
	}
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "didban",
		Version: ver,
	}, &mcp.ServerOptions{
		Instructions: "Read-only monitoring tools for Didban: fleet overview, hosts, grouped errors, Loki logs, check performance, PostgreSQL/backups, and alerts.",
		Logger:       s.Log,
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_overview",
		Description: "Return the fleet overview: all apps with their services and checks, all hosts with current CPU/load/memory/disk and systemd units, and the top open error groups from the last 24 hours.",
		Annotations: readOnlyAnnotations("Fleet overview"),
	}, s.mcpGetOverview)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_host",
		Description: "Return detailed status for one host, including a downsampled resource time series, top CPU and memory containers, systemd units, and host checks.",
		Annotations: readOnlyAnnotations("Host detail"),
	}, s.mcpGetHost)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_errors",
		Description: "List grouped log errors. Defaults to open groups (new and seen). Filter by project or status.",
		Annotations: readOnlyAnnotations("List error groups"),
	}, s.mcpListErrors)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_error",
		Description: "Return one error group by ID, including 24-hour hourly counts and the latest sample log entry or traceback from Loki.",
		Annotations: readOnlyAnnotations("Error group detail"),
	}, s.mcpGetError)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "query_logs",
		Description: "Search Docker container and systemd journald logs stored in Loki for a host. Defaults to the last 1 hour and up to 50 lines (max 200).",
		Annotations: readOnlyAnnotations("Query logs"),
	}, s.mcpQueryLogs)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_log_context",
		Description: "Return log lines immediately before and after a timestamp for a specific host and container.",
		Annotations: readOnlyAnnotations("Log context"),
	}, s.mcpGetLogContext)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_performance",
		Description: "Return check latency percentiles (p50, p95, p99), availability, failure counts, and host resource summaries over 1h, 24h, 7d, or 30d.",
		Annotations: readOnlyAnnotations("Performance summary"),
	}, s.mcpGetPerformance)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_database",
		Description: "Return PostgreSQL statistics (connections, locks, longest query/transaction, per-database metrics), backup service/timer states, and database checks.",
		Annotations: readOnlyAnnotations("Database and backups"),
	}, s.mcpGetDatabase)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_alerts",
		Description: "Return currently firing alerts, recent alert history, active mutes, alert rules, and Telegram delivery status.",
		Annotations: readOnlyAnnotations("Alerts and history"),
	}, s.mcpListAlerts)

	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{
		Stateless: true,
		Logger:    s.Log,
	})
}

type emptyInput struct{}

func (s *server) mcpGetOverview(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, Overview, error) {
	now := s.Now()
	states := s.Hosts.Hosts()
	hosts := make([]HostView, 0, len(states))
	for _, h := range states {
		v, err := s.hostView(ctx, h, now)
		if err != nil {
			s.Log.Error("mcp: host series", "err", err)
			return nil, Overview{}, errors.New("failed to load host metrics")
		}
		hosts = append(hosts, v)
	}
	errs, err := s.errorViews(ctx, store.ErrorFilter{Statuses: openStatuses, Since: now.Add(-topErrorsAge), Limit: topErrors}, now)
	if err != nil {
		s.Log.Error("mcp: list errors", "err", err)
		return nil, Overview{}, errors.New("failed to load top errors")
	}
	return nil, Overview{Apps: s.apps(states, now), Hosts: hosts, TopErrors: errs}, nil
}

type getHostInput struct {
	Host  string `json:"host" jsonschema:"Host name as reported in get_overview."`
	Range string `json:"range,omitempty" jsonschema:"Time range for the metric series: 1h, 24h, 7d, or 30d. Defaults to 1h."`
}

func (s *server) mcpGetHost(ctx context.Context, _ *mcp.CallToolRequest, in getHostInput) (*mcp.CallToolResult, HostDetail, error) {
	if in.Host == "" {
		return nil, HostDetail{}, errors.New("host is required")
	}
	span := time.Hour
	if in.Range != "" {
		var ok bool
		if span, ok = hostRanges[in.Range]; !ok {
			return nil, HostDetail{}, errors.New("range must be one of: 1h, 24h, 7d, 30d")
		}
	}
	hosts := s.Hosts.Hosts()
	i := slices.IndexFunc(hosts, func(h collect.HostState) bool { return h.Name == in.Host })
	if i < 0 {
		return nil, HostDetail{}, fmt.Errorf("host %q not found", in.Host)
	}
	h := hosts[i]
	now := s.Now()
	view, err := s.hostView(ctx, h, now)
	if err != nil {
		s.Log.Error("mcp: host view", "host", in.Host, "err", err)
		return nil, HostDetail{}, errors.New("failed to load host metrics")
	}
	series, err := s.Store.HostSeries(ctx, in.Host, now.Add(-span), now)
	if err != nil {
		s.Log.Error("mcp: host series", "host", in.Host, "err", err)
		return nil, HostDetail{}, errors.New("failed to load host series")
	}
	var svcs []ServiceView
	if h.Snapshot != nil {
		for _, c := range h.Snapshot.Containers {
			svcs = append(svcs, serviceView(in.Host, c, now))
		}
	}
	return nil, HostDetail{
		Host:   view,
		Series: downsampleHostPoints(hostPointViews(series), mcpMaxSeriesPoints),
		TopCPU: topBy(svcs, func(v ServiceView) float64 { return v.CPUPercent }),
		TopMem: topBy(svcs, func(v ServiceView) float64 { return float64(v.MemBytes) }),
	}, nil
}

// downsampleHostPoints reduces points to at most maxPoints by uniform stride,
// always preserving the first and last point.
func downsampleHostPoints(points []HostPoint, maxPoints int) []HostPoint {
	if len(points) <= maxPoints || maxPoints < 2 {
		return points
	}
	out := make([]HostPoint, 0, maxPoints)
	last := len(points) - 1
	for i := range maxPoints {
		idx := i * last / (maxPoints - 1)
		out = append(out, points[idx])
	}
	return out
}

type listErrorsInput struct {
	Project  string   `json:"project,omitempty" jsonschema:"Optional Compose project name to filter by."`
	Statuses []string `json:"statuses,omitempty" jsonschema:"Error statuses to include: new, seen, resolved, ignored. Defaults to new and seen."`
	Limit    int      `json:"limit,omitempty" jsonschema:"Maximum number of error groups to return (default 25, max 100)."`
}

type listErrorsOutput struct {
	Errors []ErrorView `json:"errors"`
}

func (s *server) mcpListErrors(ctx context.Context, _ *mcp.CallToolRequest, in listErrorsInput) (*mcp.CallToolResult, listErrorsOutput, error) {
	limit := clampLimit(in.Limit, mcpDefaultErrorLimit, mcpMaxErrorLimit)
	f := store.ErrorFilter{Project: in.Project, Limit: limit}
	if len(in.Statuses) == 0 {
		f.Statuses = openStatuses
	} else {
		for _, st := range in.Statuses {
			f.Statuses = append(f.Statuses, store.GroupStatus(st))
		}
	}
	errs, err := s.errorViews(ctx, f, s.Now())
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			return nil, listErrorsOutput{}, errors.New("status must be one of: new, seen, resolved, ignored")
		}
		s.Log.Error("mcp: list errors", "err", err)
		return nil, listErrorsOutput{}, errors.New("failed to list errors")
	}
	return nil, listErrorsOutput{Errors: errs}, nil
}

type getErrorInput struct {
	ID int64 `json:"id" jsonschema:"Error group ID from list_errors or get_overview."`
}

func (s *server) mcpGetError(ctx context.Context, _ *mcp.CallToolRequest, in getErrorInput) (*mcp.CallToolResult, ErrorDetail, error) {
	if in.ID <= 0 {
		return nil, ErrorDetail{}, errors.New("id must be a positive integer")
	}
	g, err := s.Store.GetError(ctx, in.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrorDetail{}, fmt.Errorf("error group %d not found", in.ID)
		}
		s.Log.Error("mcp: get error", "id", in.ID, "err", err)
		return nil, ErrorDetail{}, errors.New("failed to load error group")
	}
	hourly, err := s.Store.ErrorHourly(ctx, []int64{in.ID}, s.Now())
	if err != nil {
		s.Log.Error("mcp: error hourly", "id", in.ID, "err", err)
		return nil, ErrorDetail{}, errors.New("failed to load error history")
	}
	return nil, ErrorDetail{Error: errorView(g, hourly[in.ID]), Sample: s.sample(ctx, g)}, nil
}

type queryLogsInput struct {
	Host     string   `json:"host" jsonschema:"Host name (required)."`
	Project  string   `json:"project,omitempty" jsonschema:"Optional Compose project name."`
	Services []string `json:"services,omitempty" jsonschema:"Optional service or systemd unit log names."`
	Levels   []string `json:"levels,omitempty" jsonschema:"Optional log levels (e.g. error, warn, info)."`
	Query    string   `json:"q,omitempty" jsonschema:"Optional text substring or RE2 regex filter."`
	Regex    bool     `json:"regex,omitempty" jsonschema:"Treat q as an RE2 regular expression when true."`
	From     string   `json:"from,omitempty" jsonschema:"Start time in RFC 3339 format. Defaults to 1 hour before to."`
	To       string   `json:"to,omitempty" jsonschema:"End time in RFC 3339 format. Defaults to now."`
	Limit    int      `json:"limit,omitempty" jsonschema:"Maximum log entries to return (default 50, max 200)."`
}

func (s *server) mcpQueryLogs(ctx context.Context, _ *mcp.CallToolRequest, in queryLogsInput) (*mcp.CallToolResult, LogsResult, error) {
	now := s.Now()
	q := loki.LogQuery{
		Host:     in.Host,
		Project:  in.Project,
		Services: in.Services,
		Levels:   in.Levels,
		Text:     in.Query,
		Regex:    in.Regex,
		To:       now,
		Limit:    clampLimit(in.Limit, mcpDefaultLogLimit, mcpMaxLogLimit),
	}
	var err error
	if in.To != "" {
		if q.To, err = parseTime(in.To, "to"); err != nil {
			return nil, LogsResult{}, cleanQueryError(err)
		}
	}
	q.From = q.To.Add(-defaultLogSpan)
	if in.From != "" {
		if q.From, err = parseTime(in.From, "from"); err != nil {
			return nil, LogsResult{}, cleanQueryError(err)
		}
	}
	if _, err := loki.BuildLogQL(q); err != nil {
		return nil, LogsResult{}, cleanQueryError(err)
	}
	results, err := s.query(ctx, q)
	if err != nil {
		if errors.Is(err, loki.ErrInvalidQuery) {
			return nil, LogsResult{}, cleanQueryError(err)
		}
		s.Log.Error("mcp: log query", "err", err)
		return nil, LogsResult{}, errors.New("logs unavailable")
	}
	outages, err := s.Store.Outages(ctx, q.Host, q.From, q.To)
	if err != nil {
		s.Log.Error("mcp: outages", "err", err)
		return nil, LogsResult{}, errors.New("failed to load outages")
	}
	return nil, LogsResult{
		Events:    resultViews(results),
		Outages:   outageViews(outages),
		Truncated: len(results) == q.Limit,
	}, nil
}

type getLogContextInput struct {
	Host      string `json:"host" jsonschema:"Host name (required)."`
	Container string `json:"container" jsonschema:"Container or unit name (required)."`
	Time      string `json:"time" jsonschema:"Anchor timestamp in RFC 3339 format (required)."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum lines before and after the timestamp (default 25, max 50)."`
}

func (s *server) mcpGetLogContext(ctx context.Context, _ *mcp.CallToolRequest, in getLogContextInput) (*mcp.CallToolResult, LogContext, error) {
	if in.Container == "" {
		return nil, LogContext{}, errors.New("container is required")
	}
	at, err := parseTime(in.Time, "time")
	if err != nil {
		return nil, LogContext{}, cleanQueryError(err)
	}
	limit := clampLimit(in.Limit, mcpDefaultContextLimit, mcpMaxContextLimit)
	before := loki.LogQuery{Host: in.Host, Container: in.Container, From: at.Add(-contextSpan), To: at, Limit: limit}
	if _, err := loki.BuildLogQL(before); err != nil {
		return nil, LogContext{}, cleanQueryError(err)
	}
	after := before
	after.From, after.To, after.Forward = at, at.Add(contextSpan), true

	older, err := s.query(ctx, before)
	if err != nil {
		if errors.Is(err, loki.ErrInvalidQuery) {
			return nil, LogContext{}, cleanQueryError(err)
		}
		s.Log.Error("mcp: log context before", "err", err)
		return nil, LogContext{}, errors.New("logs unavailable")
	}
	newer, err := s.query(ctx, after)
	if err != nil {
		if errors.Is(err, loki.ErrInvalidQuery) {
			return nil, LogContext{}, cleanQueryError(err)
		}
		s.Log.Error("mcp: log context after", "err", err)
		return nil, LogContext{}, errors.New("logs unavailable")
	}
	slices.Reverse(older)
	return nil, LogContext{Before: resultViews(older), After: resultViews(newer)}, nil
}

type getPerformanceInput struct {
	Range string `json:"range,omitempty" jsonschema:"Time range: 1h, 24h, 7d, or 30d. Defaults to 24h."`
}

func (s *server) mcpGetPerformance(ctx context.Context, _ *mcp.CallToolRequest, in getPerformanceInput) (*mcp.CallToolResult, Performance, error) {
	rangeName := in.Range
	if rangeName == "" {
		rangeName = "24h"
	}
	span, ok := hostRanges[rangeName]
	if !ok {
		return nil, Performance{}, errors.New("range must be one of: 1h, 24h, 7d, 30d")
	}
	now := s.Now()
	from := now.Add(-span)

	perf, err := s.Store.CheckPerformance(ctx, from, now.Add(time.Nanosecond), perfBuckets)
	if err != nil {
		s.Log.Error("mcp: check performance", "err", err)
		return nil, Performance{}, errors.New("failed to load check performance")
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
		points, err := s.Store.HostSeries(ctx, h.Name, from, now)
		if err != nil {
			s.Log.Error("mcp: host performance", "host", h.Name, "err", err)
			return nil, Performance{}, errors.New("failed to load host performance")
		}
		out.Hosts = append(out.Hosts, hostPerf(h, points, basis))
	}
	slices.SortFunc(out.Hosts, func(a, b HostPerfView) int { return cmp.Compare(a.Host, b.Host) })
	return nil, out, nil
}

func (s *server) mcpGetDatabase(_ context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, DatabaseResult, error) {
	now := s.Now()
	out := DatabaseResult{Hosts: []DatabaseHostView{}}
	for _, h := range s.Hosts.Hosts() {
		units := unitViews(h, now)
		backups := backupViews(units)
		var checks []CheckView
		for _, c := range checkViews(h, now) {
			if c.Project == "" && (c.ID == "postgres" || c.ID == "backups") {
				checks = append(checks, c)
			}
		}
		if h.Postgres == nil && len(backups) == 0 && len(checks) == 0 {
			continue
		}
		v := DatabaseHostView{
			Host: h.Name, Reachable: h.Reachable, Stale: !h.Reachable || now.Sub(h.LastSeen) > staleAfter,
			Backups: backups, Checks: checks,
		}
		if v.Checks == nil {
			v.Checks = []CheckView{}
		}
		if h.Postgres != nil {
			v.Postgres = postgresView(*h.Postgres, h.PostgresAt, now)
		}
		out.Hosts = append(out.Hosts, v)
	}
	return nil, out, nil
}

type listAlertsInput struct {
	HistoryLimit int `json:"historyLimit,omitempty" jsonschema:"Maximum alert history entries to return (default 30, max 100)."`
}

func (s *server) mcpListAlerts(ctx context.Context, _ *mcp.CallToolRequest, in listAlertsInput) (*mcp.CallToolResult, AlertsResult, error) {
	now := s.Now()
	limit := clampLimit(in.HistoryLimit, mcpDefaultAlertLimit, mcpMaxAlertLimit)
	out := AlertsResult{Firing: []FiringView{}, History: []HistoryView{}, Rules: []RuleView{}, Mutes: []MuteView{}, Delivery: "unset"}
	if s.Alerts != nil {
		for _, f := range s.Alerts.Snapshot(ctx) {
			out.Firing = append(out.Firing, FiringView{
				Key: f.Key, Rule: f.Rule, RuleLabel: ruleLabel(f.Rule), Title: f.Title, Link: f.Link,
				Severity: string(f.Severity), Since: f.Since, NotifiedAt: f.NotifiedAt, Muted: f.Muted,
			})
		}
	}
	recs, err := s.Store.ListAlertRecords(ctx, limit)
	if err != nil {
		s.Log.Error("mcp: list alert history", "err", err)
		return nil, AlertsResult{}, errors.New("failed to load alert history")
	}
	for _, h := range recs {
		out.History = append(out.History, HistoryView{
			ID: h.ID, Rule: h.Rule, RuleLabel: ruleLabel(h.Rule), Title: h.Title, Link: h.Link,
			Severity: h.Severity, Event: h.Event, FiredAt: h.FiredAt, ResolvedAt: h.ResolvedAt,
		})
	}
	mutes, err := s.Store.ListMutes(ctx, now)
	if err != nil {
		s.Log.Error("mcp: list mutes", "err", err)
		return nil, AlertsResult{}, errors.New("failed to load mutes")
	}
	ruleMute := map[string]store.Mute{}
	for _, m := range mutes {
		out.Mutes = append(out.Mutes, MuteView{Kind: string(m.Kind), Target: m.Target, Until: m.Until, UntilResolved: m.UntilResolved})
		if m.Kind == store.MuteRule {
			ruleMute[m.Target] = m
		}
	}
	for _, ri := range alert.Rules {
		v := RuleView{ID: ri.ID, Label: ri.Label}
		if m, ok := ruleMute[ri.ID]; ok {
			v.Muted, v.MutedUntil = true, m.Until
		}
		out.Rules = append(out.Rules, v)
	}
	if s.Settings != nil {
		if tg, err := s.Settings.Telegram(ctx); err == nil {
			switch {
			case !tg.TokenSet || tg.ChatID == "":
				out.Delivery = "unset"
			case !tg.Enabled:
				out.Delivery = "off"
			default:
				out.Delivery = "on"
			}
		}
	}
	return nil, out, nil
}

func clampLimit(v, def, maxVal int) int {
	if v <= 0 {
		return def
	}
	return min(v, maxVal)
}

func cleanQueryError(err error) error {
	return errors.New(strings.TrimPrefix(err.Error(), loki.ErrInvalidQuery.Error()+": "))
}
