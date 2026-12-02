// Package alert decides when something is worth a message, keeps track of what
// is firing, and tells Telegram once on firing and once on recovery.
package alert

import (
	"fmt"
	"strings"
	"time"
)

// Thresholds are the numbers behind the default rules of design spec §10.
// Units are in the field names so the Settings form and the JSON agree.
type Thresholds struct {
	ServiceDownMinutes int     `json:"serviceDownMinutes"` // a container down or unhealthy this long
	RestartCount       int     `json:"restartCount"`       // restarts...
	RestartWindowMin   int     `json:"restartWindowMinutes"`
	ErrorBurstCount    int     `json:"errorBurstCount"` // events of one error group...
	ErrorBurstWindow   int     `json:"errorBurstWindowMinutes"`
	CheckFailStreak    int     `json:"checkFailStreak"` // consecutive failed runs of a check
	DiskPercent        int     `json:"diskPercent"`     // a mount at least this full
	MemAvailPercent    int     `json:"memAvailPercent"` // available memory below this...
	MemMinutes         int     `json:"memMinutes"`      // ...for this long
	LoadFactor         float64 `json:"loadFactor"`      // 5-minute load above factor × vCPU...
	LoadMinutes        int     `json:"loadMinutes"`     // ...for this long
	AgentLostMinutes   int     `json:"agentLostMinutes"`
	PGConnPercent      int     `json:"pgConnPercent"`
	PGXactMinutes      int     `json:"pgXactMinutes"`
	BackupMaxHours     int     `json:"backupMaxHours"`
	CertDays           int     `json:"certDays"`
	RepeatHours        int     `json:"repeatHours"` // how often a still-firing alert is repeated
	// IgnoreServices lists "project/service" pairs that the service-down rule
	// skips, for containers that are meant to exit (migration jobs and the like).
	IgnoreServices []string `json:"ignoreServices"`
}

// DefaultThresholds are the values of the spec.
func DefaultThresholds() Thresholds {
	return Thresholds{
		ServiceDownMinutes: 1,
		RestartCount:       3, RestartWindowMin: 10,
		ErrorBurstCount: 20, ErrorBurstWindow: 5,
		CheckFailStreak: 2,
		DiskPercent:     85,
		MemAvailPercent: 10, MemMinutes: 5,
		LoadFactor: 1.5, LoadMinutes: 10,
		AgentLostMinutes: 2,
		PGConnPercent:    80, PGXactMinutes: 15,
		BackupMaxHours: 26,
		CertDays:       21,
		RepeatHours:    2,
		IgnoreServices: []string{},
	}
}

type bounds struct {
	name     string
	v        int
	min, max int
}

// Validate checks every number against a range that makes sense for it.
func (t Thresholds) Validate() error {
	for _, b := range []bounds{
		{"serviceDownMinutes", t.ServiceDownMinutes, 0, 1440},
		{"restartCount", t.RestartCount, 2, 1000},
		{"restartWindowMinutes", t.RestartWindowMin, 1, 1440},
		{"errorBurstCount", t.ErrorBurstCount, 2, 100000},
		{"errorBurstWindowMinutes", t.ErrorBurstWindow, 1, 60},
		{"checkFailStreak", t.CheckFailStreak, 1, 20},
		{"diskPercent", t.DiskPercent, 50, 99},
		{"memAvailPercent", t.MemAvailPercent, 1, 50},
		{"memMinutes", t.MemMinutes, 0, 1440},
		{"loadMinutes", t.LoadMinutes, 0, 1440},
		{"agentLostMinutes", t.AgentLostMinutes, 1, 1440},
		{"pgConnPercent", t.PGConnPercent, 10, 100},
		{"pgXactMinutes", t.PGXactMinutes, 1, 10080},
		{"backupMaxHours", t.BackupMaxHours, 1, 24 * 30},
		{"certDays", t.CertDays, 1, 365},
		{"repeatHours", t.RepeatHours, 1, 24 * 7},
	} {
		if b.v < b.min || b.v > b.max {
			return fmt.Errorf("%s must be between %d and %d", b.name, b.min, b.max)
		}
	}
	if t.LoadFactor < 0.1 || t.LoadFactor > 100 {
		return fmt.Errorf("loadFactor must be between 0.1 and 100")
	}
	if len(t.IgnoreServices) > 100 {
		return fmt.Errorf("ignoreServices lists too many entries")
	}
	for _, s := range t.IgnoreServices {
		p, svc, ok := strings.Cut(s, "/")
		if !ok || p == "" || svc == "" || len(s) > 128 || strings.ContainsAny(s, " \t\r\n") {
			return fmt.Errorf("ignoreServices entry %q must look like project/service", s)
		}
	}
	return nil
}

func mins(n int) time.Duration { return time.Duration(n) * time.Minute }

func (t Thresholds) ignored(project, service string) bool {
	key := project + "/" + service
	for _, s := range t.IgnoreServices {
		if s == key {
			return true
		}
	}
	return false
}
