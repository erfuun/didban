package api

import (
	"time"

	"didban/internal/hub/collect"
	"didban/internal/hub/loki"
	"didban/internal/hub/store"
)

// The wire types below are mirrored in web/src/api/types.ts; their JSON names
// are part of the browser contract. Times encode as RFC 3339 and every slice
// encodes as [] rather than null.

// Status is the derived health of a service or app.
const (
	statusOK   = "ok"
	statusWarn = "warn"
	statusDown = "down"
)

// CheckView is the latest result of one agent check. Status is ok, warn or
// down. A result that has stopped arriving is Stale and shows as at least warn.
type CheckView struct {
	ID        string             `json:"id"`
	Label     string             `json:"label"`
	Host      string             `json:"host"`
	Project   string             `json:"project"`
	Service   string             `json:"service"`
	Status    string             `json:"status"`
	Summary   string             `json:"summary"`
	Detail    string             `json:"detail"`
	Metrics   map[string]float64 `json:"metrics"`
	UpdatedAt time.Time          `json:"updatedAt"`
	Stale     bool               `json:"stale"`
}

// AppView is one Compose project with its services and checks. Its Status is
// the worst of both.
type AppView struct {
	Project  string        `json:"project"`
	Label    string        `json:"label"`
	Revision string        `json:"revision"`
	Status   string        `json:"status"`
	Services []ServiceView `json:"services"`
	Checks   []CheckView   `json:"checks"`
}

// ServiceView is one container as the UI shows it.
type ServiceView struct {
	Host         string  `json:"host"`
	Project      string  `json:"project"`
	Service      string  `json:"service"`
	Container    string  `json:"container"`
	State        string  `json:"state"`
	Health       string  `json:"health"`
	Status       string  `json:"status"`
	UptimeSec    int64   `json:"uptimeSec"`
	RestartCount int     `json:"restartCount"`
	CPUPercent   float64 `json:"cpuPercent"`
	MemBytes     uint64  `json:"memBytes"`
	MemLimit     uint64  `json:"memLimit"`
	Revision     string  `json:"revision"`
}

// HostView is the last known condition of one agent host.
type HostView struct {
	Name           string    `json:"name"`
	Reachable      bool      `json:"reachable"`
	Stale          bool      `json:"stale"`
	LastSeen       time.Time `json:"lastSeen"`
	LastError      string    `json:"lastError"`
	CPUPercent     float64   `json:"cpuPercent"`
	MemUsedPercent float64   `json:"memUsedPercent"`
	DiskMaxPercent float64   `json:"diskMaxPercent"`
	Load1          float64   `json:"load1"`
	NumCPU         int       `json:"numCpu"`
	CPUSpark       []float64 `json:"cpuSpark"`
	// Checks are the host's own checks, those that belong to no Compose project.
	Checks []CheckView `json:"checks"`
}

// ErrorView is one error group with its last-24h activity.
type ErrorView struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Project   string    `json:"project"`
	Services  []string  `json:"services"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
	Count     int64     `json:"count"`
	Count24h  int64     `json:"count24h"`
	Spark24h  [24]int   `json:"spark24h"`
	Status    string    `json:"status"`
}

// LogEvent is the wire form of collect.LogEvent.
type LogEvent struct {
	Host        string    `json:"host"`
	Project     string    `json:"project"`
	Service     string    `json:"service"`
	Container   string    `json:"container"`
	Time        time.Time `json:"time"`
	Level       string    `json:"level"`
	Text        string    `json:"text"`
	Fingerprint string    `json:"fingerprint"`
}

// Outage is the wire form of store.Outage.
type Outage struct {
	Host   string    `json:"host"`
	Stream string    `json:"stream"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
}

// HostPoint is the wire form of store.HostPoint.
type HostPoint struct {
	Time           time.Time `json:"time"`
	CPUPercent     float64   `json:"cpuPercent"`
	Load1          float64   `json:"load1"`
	MemUsedPercent float64   `json:"memUsedPercent"`
	DiskMaxPercent float64   `json:"diskMaxPercent"`
}

// ContainerPoint is the wire form of store.ContainerPoint.
type ContainerPoint struct {
	Time         time.Time `json:"time"`
	CPUPercent   float64   `json:"cpuPercent"`
	MemBytes     uint64    `json:"memBytes"`
	RestartCount int       `json:"restartCount"`
}

// Overview answers GET /api/overview.
type Overview struct {
	Apps      []AppView   `json:"apps"`
	Hosts     []HostView  `json:"hosts"`
	TopErrors []ErrorView `json:"topErrors"`
}

// AppDetail answers GET /api/apps/{project}.
type AppDetail struct {
	App    AppView     `json:"app"`
	Errors []ErrorView `json:"errors"`
}

// ServiceDetail answers GET /api/apps/{project}/{service}.
type ServiceDetail struct {
	Service ServiceView      `json:"service"`
	Series  []ContainerPoint `json:"series"`
	Errors  []ErrorView      `json:"errors"`
	Checks  []CheckView      `json:"checks"`
}

// HostDetail answers GET /api/hosts/{host}.
type HostDetail struct {
	Host   HostView      `json:"host"`
	Series []HostPoint   `json:"series"`
	TopCPU []ServiceView `json:"topCpu"`
	TopMem []ServiceView `json:"topMem"`
}

// LogsResult answers GET /api/logs.
type LogsResult struct {
	Events    []LogEvent `json:"events"`
	Outages   []Outage   `json:"outages"`
	Truncated bool       `json:"truncated"`
}

// LogContext answers GET /api/logs/context. Both lists are in time order.
type LogContext struct {
	Before []LogEvent `json:"before"`
	After  []LogEvent `json:"after"`
}

// ErrorDetail answers GET /api/errors/{id}. Sample is null when no matching
// line could be found.
type ErrorDetail struct {
	Error  ErrorView `json:"error"`
	Sample *LogEvent `json:"sample"`
}

func liveEventView(e collect.LogEvent) LogEvent {
	return LogEvent{
		Host: e.Host, Project: e.Project, Service: e.Service, Container: e.Container,
		Time: e.Time, Level: e.Level, Text: e.Text, Fingerprint: e.Fingerprint,
	}
}

func resultView(r loki.Result) LogEvent {
	return LogEvent{
		Host: r.Labels.Host, Project: r.Labels.Project, Service: r.Labels.Service, Container: r.Labels.Container,
		Time: r.Time, Level: r.Level, Text: r.Line, Fingerprint: r.Fingerprint,
	}
}

func resultViews(rs []loki.Result) []LogEvent {
	out := make([]LogEvent, 0, len(rs))
	for _, r := range rs {
		out = append(out, resultView(r))
	}
	return out
}

func outageViews(os []store.Outage) []Outage {
	out := make([]Outage, 0, len(os))
	for _, o := range os {
		out = append(out, Outage{Host: o.Host, Stream: o.Stream, From: o.From, To: o.To})
	}
	return out
}

func hostPointViews(ps []store.HostPoint) []HostPoint {
	out := make([]HostPoint, 0, len(ps))
	for _, p := range ps {
		out = append(out, HostPoint{
			Time: p.Time, CPUPercent: p.CPUPercent, Load1: p.Load1,
			MemUsedPercent: p.MemUsedPercent, DiskMaxPercent: p.DiskMaxPercent,
		})
	}
	return out
}

func containerPointViews(ps []store.ContainerPoint) []ContainerPoint {
	out := make([]ContainerPoint, 0, len(ps))
	for _, p := range ps {
		out = append(out, ContainerPoint{Time: p.Time, CPUPercent: p.CPUPercent, MemBytes: p.MemBytes, RestartCount: p.RestartCount})
	}
	return out
}
