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
}
