package api

import (
	"time"

	"didban/internal/hub/alert"
	"didban/internal/hub/collect"
	"didban/internal/hub/loki"
	"didban/internal/hub/settings"
	"didban/internal/hub/store"
	"didban/internal/stats"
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
	// Units are the host's systemd units, for hosts whose agent reports them.
	Units []UnitView `json:"units"`
}

// UnitView is one systemd unit. Status is ok, warn or down. LogService is the
// service label of the unit's journald logs, empty for units that have none.
type UnitView struct {
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	Description string    `json:"description"`
	Backup      bool      `json:"-"`
	Active      string    `json:"active"`
	Sub         string    `json:"sub"`
	Result      string    `json:"result"`
	ExitCode    int       `json:"exitCode"`
	Status      string    `json:"status"`
	StartedAt   time.Time `json:"startedAt"`
	FinishedAt  time.Time `json:"finishedAt"`
	LastTrigger time.Time `json:"lastTrigger"`
	NextElapse  time.Time `json:"nextElapse"`
	Triggers    string    `json:"triggers"`
	LogService  string    `json:"logService"`
	Stale       bool      `json:"stale"`
}

// ActivityView is the longest query or transaction of a database.
type ActivityView struct {
	DurationSec float64 `json:"durationSec"`
	State       string  `json:"state"`
	Database    string  `json:"database"`
	Application string  `json:"application"`
	Query       string  `json:"query"`
}

// DatabaseView is one database's statistics. Status is ok, warn or down; Stale
// means the numbers stopped arriving.
type DatabaseView struct {
	Name          string  `json:"name"`
	SizeBytes     int64   `json:"sizeBytes"`
	CacheHitRatio float64 `json:"cacheHitRatio"`
	Deadlocks     int64   `json:"deadlocks"`
	TempBytes     int64   `json:"tempBytes"`
}

// PostgresView is the PostgreSQL panel.
type PostgresView struct {
	Status             string         `json:"status"`
	Stale              bool           `json:"stale"`
	Up                 bool           `json:"up"`
	Error              string         `json:"error"`
	Version            string         `json:"version"`
	MaxConnections     int            `json:"maxConnections"`
	ConnectionsTotal   int            `json:"connectionsTotal"`
	ConnectionsPercent float64        `json:"connectionsPercent"`
	Connections        map[string]int `json:"connections"`
	IdleInTransaction  int            `json:"idleInTransaction"`
	WaitingLocks       int            `json:"waitingLocks"`
	LongestQuery       *ActivityView  `json:"longestQuery"`
	LongestXact        *ActivityView  `json:"longestXact"`
	Databases          []DatabaseView `json:"databases"`
	UpdatedAt          time.Time      `json:"updatedAt"`
	// Warning says why Status is warn.
	Warning string `json:"warning"`
}

// BackupView is one backup service with its timer.
type BackupView struct {
	Name       string    `json:"name"` // the service unit
	Status     string    `json:"status"`
	Active     string    `json:"active"`
	Result     string    `json:"result"`
	ExitCode   int       `json:"exitCode"`
	FinishedAt time.Time `json:"finishedAt"`
	NextRun    time.Time `json:"nextRun"`
	LogService string    `json:"logService"`
}

// DatabaseHostView is the Database page's view of one host.
type DatabaseHostView struct {
	Host      string        `json:"host"`
	Reachable bool          `json:"reachable"`
	Stale     bool          `json:"stale"`
	Postgres  *PostgresView `json:"postgres"`
	Backups   []BackupView  `json:"backups"`
	// Checks are the postgres and backups checks of the host.
	Checks []CheckView `json:"checks"`
}

// DatabaseResult answers GET /api/database.
type DatabaseResult struct {
	Hosts []DatabaseHostView `json:"hosts"`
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
	// Source is "docker" or "journald".
	Source string `json:"source"`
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
		Time: e.Time, Level: e.Level, Text: e.Text, Fingerprint: e.Fingerprint, Source: sourceOrDocker(e.Source),
	}
}

// sourceOrDocker names the source of events stored before sources existed.
func sourceOrDocker(s string) string {
	if s == "" {
		return "docker"
	}
	return s
}

func resultView(r loki.Result) LogEvent {
	return LogEvent{
		Host: r.Labels.Host, Project: r.Labels.Project, Service: r.Labels.Service, Container: r.Labels.Container,
		Time: r.Time, Level: r.Level, Text: r.Line, Fingerprint: r.Fingerprint, Source: sourceOrDocker(r.Labels.Source),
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

// FiringView is an alert that is firing now.
type FiringView struct {
	Key        string    `json:"key"`
	Rule       string    `json:"rule"`
	RuleLabel  string    `json:"ruleLabel"`
	Title      string    `json:"title"`
	Link       string    `json:"link"`
	Severity   string    `json:"severity"`
	Since      time.Time `json:"since"`
	NotifiedAt time.Time `json:"notifiedAt"`
	Muted      bool      `json:"muted"`
}

// HistoryView is one row of the alert history.
type HistoryView struct {
	ID         int64     `json:"id"`
	Rule       string    `json:"rule"`
	RuleLabel  string    `json:"ruleLabel"`
	Title      string    `json:"title"`
	Link       string    `json:"link"`
	Severity   string    `json:"severity"`
	Event      bool      `json:"event"`
	FiredAt    time.Time `json:"firedAt"`
	ResolvedAt time.Time `json:"resolvedAt"`
}

// RuleView is a rule with whether it is muted.
type RuleView struct {
	ID         string    `json:"id"`
	Label      string    `json:"label"`
	Muted      bool      `json:"muted"`
	MutedUntil time.Time `json:"mutedUntil"`
}

// MuteView is a mute that is in force.
type MuteView struct {
	Kind          string    `json:"kind"`
	Target        string    `json:"target"`
	Until         time.Time `json:"until"`
	UntilResolved bool      `json:"untilResolved"`
}

// AlertsResult answers GET /api/alerts. Delivery says whether messages go out:
// "on", "off" (alerts are switched off) or "unset" (no bot token or chat yet).
type AlertsResult struct {
	Firing   []FiringView  `json:"firing"`
	History  []HistoryView `json:"history"`
	Rules    []RuleView    `json:"rules"`
	Mutes    []MuteView    `json:"mutes"`
	Delivery string        `json:"delivery"`
}

// SettingsResult answers GET /api/settings.
type SettingsResult struct {
	Telegram   settings.Telegram `json:"telegram"`
	Thresholds alert.Thresholds  `json:"thresholds"`
	Defaults   alert.Thresholds  `json:"defaults"`
	// LinksEnabled says messages carry links, which needs public_url in the hub config.
	LinksEnabled bool `json:"linksEnabled"`
}

// ActionView is one named action of a host. Confirm is the text of the
// confirmation dialog; Command is what runs inside the container, for display.
type ActionView struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Project string   `json:"project"`
	Service string   `json:"service"`
	Kind    string   `json:"kind"` // restart or exec
	Command string   `json:"command"`
	Confirm string   `json:"confirm"`
	Running bool     `json:"running"`
	RunID   int64    `json:"runId"` // the run in progress, 0 when none
	Last    *RunView `json:"last"`  // the most recent run in the history, if any
}

// HostActionsView is the actions of one host. Reachable is false when its
// agent could not be asked, in which case Actions is empty.
type HostActionsView struct {
	Host      string       `json:"host"`
	Reachable bool         `json:"reachable"`
	Actions   []ActionView `json:"actions"`
}

// RunView is one execution of an action. Output is only set on the single-run
// endpoint. State is running, ok, failed or lost.
type RunView struct {
	ID         int64      `json:"id"`
	Host       string     `json:"host"`
	Action     string     `json:"action"`
	Label      string     `json:"label"`
	Project    string     `json:"project"`
	Service    string     `json:"service"`
	Kind       string     `json:"kind"`
	Actor      string     `json:"actor"`
	State      string     `json:"state"`
	ExitCode   int        `json:"exitCode"`
	Error      string     `json:"error"`
	Output     string     `json:"output"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// ActionsResult is GET /api/actions: the actions per host and the recent runs.
type ActionsResult struct {
	Hosts []HostActionsView `json:"hosts"`
	Runs  []RunView         `json:"runs"`
}

// LatencyPoint is the latency percentiles of the runs in one slice of the range.
type LatencyPoint struct {
	Time time.Time `json:"time"`
	P50  float64   `json:"p50"`
	P95  float64   `json:"p95"`
	P99  float64   `json:"p99"`
}

// CheckPerfView is one check's performance over a range. Latency is in
// milliseconds and covers only the runs that measured one (Latency.N), while
// Runs and Failures count every run, so Availability is the share of runs that
// did not fail, 0 to 100.
type CheckPerfView struct {
	ID           string         `json:"id"`
	Label        string         `json:"label"`
	Host         string         `json:"host"`
	Project      string         `json:"project"`
	Service      string         `json:"service"`
	Runs         int            `json:"runs"`
	Failures     int            `json:"failures"`
	Availability float64        `json:"availability"`
	Latency      stats.Summary  `json:"latency"`
	Series       []LatencyPoint `json:"series"`
}

// HostPerfView is the spread of one host's resource use over a range, in
// percent except Load1. Basis says what the percentiles are taken over: "raw"
// for the 15 s samples, or "avg5m" for the 5-minute averages that long ranges
// are served from, where a short spike is averaged away.
type HostPerfView struct {
	Host      string        `json:"host"`
	Reachable bool          `json:"reachable"`
	NumCPU    int           `json:"numCpu"`
	Basis     string        `json:"basis"`
	CPU       stats.Summary `json:"cpu"`
	Load1     stats.Summary `json:"load1"`
	Mem       stats.Summary `json:"mem"`
	Disk      stats.Summary `json:"disk"`
}

// Performance is served by GET /api/performance.
type Performance struct {
	Range  string          `json:"range"`
	From   time.Time       `json:"from"`
	To     time.Time       `json:"to"`
	Checks []CheckPerfView `json:"checks"`
	Hosts  []HostPerfView  `json:"hosts"`
}
