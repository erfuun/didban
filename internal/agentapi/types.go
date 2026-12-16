// Package agentapi defines the wire contract between the hub and its agents
// and the hub-side client for it.
package agentapi

import "time"

// Version is the agent API version; all endpoints live under /v1/.
const Version = "1"

// Info is served by GET /v1/info.
type Info struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Capabilities []string `json:"capabilities"`
}

// Disk is the usage of one mounted filesystem.
type Disk struct {
	Mount string `json:"mount"`
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}

// HostStats are host-level resource figures.
type HostStats struct {
	CPUPercent   float64 `json:"cpu_percent"`
	Load1        float64 `json:"load1"`
	Load5        float64 `json:"load5"`
	Load15       float64 `json:"load15"`
	NumCPU       int     `json:"num_cpu"`
	MemTotal     uint64  `json:"mem_total"`
	MemAvailable uint64  `json:"mem_available"`
	SwapTotal    uint64  `json:"swap_total"`
	SwapFree     uint64  `json:"swap_free"`
	Disks        []Disk  `json:"disks"`
	NetRxBytes   uint64  `json:"net_rx_bytes"`
	NetTxBytes   uint64  `json:"net_tx_bytes"`
	UptimeSec    uint64  `json:"uptime_sec"`
}

// Container describes one container. State is one of
// running|exited|restarting|paused|created|dead; Health is one of
// healthy|unhealthy|starting or empty. ID is 12 characters.
type Container struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Project      string    `json:"project"`
	Service      string    `json:"service"`
	Image        string    `json:"image"`
	Revision     string    `json:"revision"`
	State        string    `json:"state"`
	Health       string    `json:"health"`
	StartedAt    time.Time `json:"started_at"`
	RestartCount int       `json:"restart_count"`
	CPUPercent   float64   `json:"cpu_percent"`
	MemBytes     uint64    `json:"mem_bytes"`
	MemLimit     uint64    `json:"mem_limit"`
	// StatsAt is when CPU and memory were sampled; zero if never.
	StatsAt time.Time `json:"stats_at"`
}

// Snapshot is served by GET /v1/snapshot.
type Snapshot struct {
	Time       time.Time   `json:"time"`
	Host       HostStats   `json:"host"`
	Containers []Container `json:"containers"`
}

// Stream is one followable log stream, served by GET /v1/streams.
// ID is the container name.
type Stream struct {
	ID        string `json:"id"`
	Project   string `json:"project"`
	Service   string `json:"service"`
	Container string `json:"container"`
	Running   bool   `json:"running"`
	// Source is "docker" or "journald"; an agent that predates it sends "".
	Source string `json:"source,omitempty"`
	// Unit is the systemd unit of a journald stream.
	Unit string `json:"unit,omitempty"`
}

// MaxLineText bounds LogLine.Text in bytes: the agent truncates longer lines.
// It matches the assembler's line cap, and even fully JSON-escaped (six bytes
// per byte) a line stays well inside the client's NDJSON line limit.
const MaxLineText = 64 << 10

// LogLine is one NDJSON line of GET /v1/logs. Stream is "stdout" or "stderr".
type LogLine struct {
	Time   time.Time `json:"time"`
	Stream string    `json:"stream"`
	Text   string    `json:"text"`
	// Level is set when the source knows it (journald does): error, warning,
	// info or debug. Empty means the hub reads it from the text.
	Level string `json:"level,omitempty"`
}

// Check statuses. A failed probe is "fail"; "warn" means degraded or close to a limit.
const (
	CheckOK   = "ok"
	CheckWarn = "warn"
	CheckFail = "fail"
)

// CheckResult is the latest outcome of one compiled-in check, served in a list
// by GET /v1/checks. The hub cannot start a check or choose what it runs: the
// agent schedules them itself.
type CheckResult struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Project string `json:"project"` // Compose project the check belongs to; empty for the host
	Service string `json:"service"` // Compose service, when the check is about one
	Status  string `json:"status"`
	Summary string `json:"summary"` // one line
	Detail  string `json:"detail"`  // longer text, at most MaxCheckDetail bytes
	// Metrics are named figures such as "cert_days".
	Metrics map[string]float64 `json:"metrics"`
	At      time.Time          `json:"at"`
	// AgeSec is how old the result was when the agent served it, on the
	// agent's own clock, so the hub need not trust that clock to judge staleness.
	AgeSec      int64 `json:"age_sec"`
	DurationMS  int64 `json:"duration_ms"`
	IntervalSec int   `json:"interval_sec"`
}

// MaxCheckDetail bounds CheckResult.Detail in bytes.
const MaxCheckDetail = 16 << 10

// Unit is the state of one systemd unit, served in a list by GET /v1/units.
// A time that never happened is the zero time.
type Unit struct {
	Name        string `json:"name"` // full unit name, e.g. backup-full.service
	Kind        string `json:"kind"` // service, timer or other
	Description string `json:"description"`
	Backup      bool   `json:"backup,omitempty"` // true when the unit matches checks.backups on the agent
	Active      string `json:"active"`           // ActiveState: active, inactive, failed, activating, ...
	Sub         string `json:"sub"`              // SubState: running, dead, failed, waiting, ...
	// Result is a service's outcome of its last run: success, exit-code,
	// timeout, signal, ... Empty for other kinds.
	Result      string    `json:"result"`
	ExitCode    int       `json:"exit_code"`   // services: status of the main process of the last run
	StartedAt   time.Time `json:"started_at"`  // when the unit last became active
	FinishedAt  time.Time `json:"finished_at"` // services: when the main process last exited
	LastTrigger time.Time `json:"last_trigger"`
	NextElapse  time.Time `json:"next_elapse"` // timers: when it fires next
	Triggers    string    `json:"triggers"`    // timers: the unit it starts
}

// MaxQueryText bounds the query text of a PGActivity in characters.
const MaxQueryText = 200

// PGActivity is one backend, as the longest query or transaction.
type PGActivity struct {
	DurationSec float64 `json:"duration_sec"`
	State       string  `json:"state"`
	Database    string  `json:"database"`
	Application string  `json:"application"`
	Query       string  `json:"query"` // the first MaxQueryText characters
}

// PGDatabase is one database's size and counters since the statistics reset.
type PGDatabase struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	// CacheHitRatio is the share of block reads served from cache, 0 to 1;
	// 1 when nothing was read.
	CacheHitRatio float64 `json:"cache_hit_ratio"`
	Deadlocks     int64   `json:"deadlocks"`
	TempBytes     int64   `json:"temp_bytes"`
}

// Postgres is served by GET /v1/postgres. When Up is false only Error and
// CollectedAt are meaningful.
type Postgres struct {
	Up             bool           `json:"up"`
	Error          string         `json:"error"`
	Version        string         `json:"version"`
	MaxConnections int            `json:"max_connections"`
	Connections    map[string]int `json:"connections"` // client backends by state
	// IdleInTransaction counts backends idle in a transaction, aborted ones too.
	IdleInTransaction int          `json:"idle_in_transaction"`
	WaitingLocks      int          `json:"waiting_locks"`
	LongestQuery      *PGActivity  `json:"longest_query"`
	LongestXact       *PGActivity  `json:"longest_xact"`
	Databases         []PGDatabase `json:"databases"`
	CollectedAt       time.Time    `json:"collected_at"`
}

// Action kinds.
const (
	ActionRestart = "restart" // restart the service's container
	ActionExec    = "exec"    // run one fixed command inside it
)

// Action is one entry of the agent's compiled-in action list, served by
// GET /v1/actions. Command is for display only: nothing the hub or a user
// sends ever reaches the agent as a command.
type Action struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Project string `json:"project"`
	Service string `json:"service"`
	Kind    string `json:"kind"`
	Command string `json:"command,omitempty"`
	// Confirm names exactly what will happen; the UI shows it in the dialog.
	Confirm string `json:"confirm"`
	// Running is the id of the run in progress, empty when none is.
	Running string `json:"running,omitempty"`
}

// Run states.
const (
	RunRunning = "running"
	RunOK      = "ok"
	RunFailed  = "failed"
)

// MaxRunOutput bounds the output an agent keeps for one run.
const MaxRunOutput = 64 << 10

// ActionRun is one execution of an action, served by
// POST /v1/actions/run/{id} (202) and GET /v1/actions/runs/{run}.
type ActionRun struct {
	Run        string    `json:"run"`
	Action     string    `json:"action"`
	State      string    `json:"state"`
	ExitCode   int       `json:"exit_code"`
	Error      string    `json:"error,omitempty"`
	Output     string    `json:"output"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
}
