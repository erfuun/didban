package alert

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/collect"
)

// Severity orders how loud an alert is.
type Severity string

const (
	Critical Severity = "critical"
	Warning  Severity = "warning"
)

// Rule names. They are the keys of the rule mutes, so they are stable.
const (
	RuleServiceDown = "service-down"
	RuleRestartLoop = "restart-loop"
	RuleNewError    = "new-error"
	RuleErrorBurst  = "error-burst"
	RuleCheckFailed = "check-failed"
	RuleDisk        = "disk"
	RuleMemory      = "memory"
	RuleLoad        = "load"
	RuleAgentLost   = "agent-lost"
	RulePGDown      = "postgres-down"
	RulePGConn      = "postgres-connections"
	RulePGXact      = "postgres-transaction"
	RuleBackupFail  = "backup-failed"
	RuleBackupStale = "backup-stale"
	RuleCert        = "certificate"
)

// RuleInfo describes a rule for the Alerts page.
type RuleInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Rules lists every rule in the order the page shows them.
var Rules = []RuleInfo{
	{RuleServiceDown, "Service down"},
	{RuleRestartLoop, "Restart loop"},
	{RuleNewError, "New or returning error"},
	{RuleErrorBurst, "Error burst"},
	{RuleCheckFailed, "Check failed"},
	{RuleDisk, "Disk nearly full"},
	{RuleMemory, "Low memory"},
	{RuleLoad, "High load"},
	{RuleAgentLost, "Agent lost"},
	{RulePGDown, "PostgreSQL down"},
	{RulePGConn, "PostgreSQL connections"},
	{RulePGXact, "PostgreSQL long transaction"},
	{RuleBackupFail, "Backup failed"},
	{RuleBackupStale, "No recent backup"},
	{RuleCert, "TLS certificate"},
}

// Condition is something that is wrong right now. It becomes an alert once it
// has held for Hold.
type Condition struct {
	Key      string
	Rule     string
	Title    string
	Link     string // a path on the hub, such as /hosts/risweb
	Severity Severity
	Hold     time.Duration
}

// Input is what the rules look at.
type Input struct {
	Now   time.Time
	Hosts []collect.HostState
	// AppLabel names a Compose project; nil or "" falls back to the project.
	AppLabel func(project string) string
}

func (in Input) label(project string) string {
	if in.AppLabel != nil {
		if l := in.AppLabel(project); l != "" {
			return l
		}
	}
	return project
}

// GroupInfo describes an error group for the burst rule and new-error events.
type GroupInfo struct {
	ID      int64
	Title   string
	Project string
	Service string
}

type restartSample struct {
	at    time.Time
	count int
}

type checkStreak struct {
	lastAt time.Time
	streak int
}

type burst struct {
	info  GroupInfo
	times []time.Time
}

// Evaluator turns live state into conditions. It keeps the little history the
// rules need: restart counts, check streaks and error counts per group.
type Evaluator struct {
	mu       sync.Mutex
	th       Thresholds
	firing   func(key string) bool
	restarts map[string][]restartSample
	streaks  map[string]*checkStreak
	bursts   map[int64]*burst
}

// NewEvaluator returns an Evaluator with the default thresholds.
func NewEvaluator() *Evaluator {
	return &Evaluator{
		th:       DefaultThresholds(),
		firing:   func(string) bool { return false },
		restarts: map[string][]restartSample{},
		streaks:  map[string]*checkStreak{},
		bursts:   map[int64]*burst{},
	}
}

// RecordError counts one occurrence of an error group, for the burst rule.
func (e *Evaluator) RecordError(g GroupInfo, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b := e.bursts[g.ID]
	if b == nil {
		b = &burst{}
		e.bursts[g.ID] = b
	}
	b.info = g
	b.times = append(b.times, at)
	// Bound the memory of one very noisy group: more than a few times the
	// threshold adds nothing.
	if limit := 4*e.th.ErrorBurstCount + 16; len(b.times) > limit {
		b.times = b.times[len(b.times)-limit:]
	}
}

// Conditions returns everything that is wrong at in.Now, sorted by key. th
// are the thresholds in force and firing says which alerts are firing now,
// which the rules with hysteresis use.
func (e *Evaluator) Conditions(in Input, th Thresholds, firing func(string) bool) []Condition {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.th = th
	if firing == nil {
		firing = func(string) bool { return false }
	}
	e.firing = firing

	var out []Condition
	for _, h := range in.Hosts {
		out = append(out, e.hostConditions(in, h)...)
	}
	out = append(out, e.burstConditions(in)...)
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func (e *Evaluator) hostConditions(in Input, h collect.HostState) []Condition {
	var out []Condition
	hostLink := "/hosts/" + h.Name

	// A host the hub cannot reach says nothing else: what it last reported is
	// stale, and every other rule would fire on that.
	if !h.Reachable {
		// How long it has been silent counts from the last time it answered, so
		// a host that went quiet before the hub started is not given a fresh
		// grace period. One never heard from is held from the first look.
		hold := mins(e.th.AgentLostMinutes)
		if !h.LastSeen.IsZero() {
			hold = max(0, hold-in.Now.Sub(h.LastSeen))
		}
		out = append(out, Condition{
			Key: "agent:" + h.Name, Rule: RuleAgentLost, Severity: Critical, Link: hostLink,
			Title: h.Name + ": the agent is not reachable", Hold: hold,
		})
		return out
	}

	if s := h.Snapshot; s != nil {
		out = append(out, e.containerConditions(in, h)...)
		out = append(out, e.resourceConditions(in, h)...)
	}
	out = append(out, e.checkConditions(in, h)...)
	out = append(out, e.postgresConditions(in, h)...)
	out = append(out, e.backupConditions(in, h)...)
	return out
}

func (e *Evaluator) containerConditions(in Input, h collect.HostState) []Condition {
	var out []Condition
	seen := map[string]bool{}
	for _, c := range h.Snapshot.Containers {
		who := c.Name
		link := "/hosts/" + h.Name
		if c.Project != "" && c.Service != "" {
			who = in.label(c.Project) + " · " + c.Service
			link = "/apps/" + c.Project + "/" + c.Service
		}
		key := h.Name + ":" + c.Name
		seen[key] = true

		if !e.th.ignored(c.Project, c.Service) {
			switch {
			case c.State != "running":
				out = append(out, Condition{
					Key: "service-down:" + key, Rule: RuleServiceDown, Severity: Critical, Link: link,
					Title: fmt.Sprintf("%s is not running (%s)", who, c.State), Hold: mins(e.th.ServiceDownMinutes),
				})
			case c.Health == "unhealthy":
				out = append(out, Condition{
					Key: "service-down:" + key, Rule: RuleServiceDown, Severity: Critical, Link: link,
					Title: who + " is unhealthy", Hold: mins(e.th.ServiceDownMinutes),
				})
			}
		}

		// Restart loop: how many restarts in the window.
		window := mins(e.th.RestartWindowMin)
		samples := e.restarts[key]
		if n := len(samples); n > 0 && c.RestartCount < samples[n-1].count {
			samples = nil // the container was recreated and its counter started over
		}
		samples = append(samples, restartSample{in.Now, c.RestartCount})
		for len(samples) > 1 && in.Now.Sub(samples[0].at) > window {
			samples = samples[1:]
		}
		e.restarts[key] = samples
		if n := c.RestartCount - samples[0].count; n >= e.th.RestartCount {
			out = append(out, Condition{
				Key: "restart-loop:" + key, Rule: RuleRestartLoop, Severity: Critical, Link: link,
				Title: fmt.Sprintf("%s restarted %d times in %d min", who, n, e.th.RestartWindowMin),
			})
		}
	}
	// Forget containers that are gone, so a removed one cannot fire later.
	prefix := h.Name + ":"
	for k := range e.restarts {
		if strings.HasPrefix(k, prefix) && !seen[k] {
			delete(e.restarts, k)
		}
	}
	return out
}

func (e *Evaluator) resourceConditions(in Input, h collect.HostState) []Condition {
	var out []Condition
	hs := h.Snapshot.Host
	link := "/hosts/" + h.Name

	for _, d := range hs.Disks {
		if d.Total == 0 {
			continue
		}
		pct := float64(d.Used) * 100 / float64(d.Total)
		key := "disk:" + h.Name + ":" + d.Mount
		limit := float64(e.th.DiskPercent)
		if e.firing(key) {
			limit -= 5 // stay firing until clearly below, so a flapping mount is one alert
		}
		if pct >= limit {
			sev := Warning
			if pct >= 95 {
				sev = Critical
			}
			out = append(out, Condition{
				Key: key, Rule: RuleDisk, Severity: sev, Link: link,
				Title: fmt.Sprintf("%s: %s is %.0f%% full", h.Name, d.Mount, pct),
			})
		}
	}

	if hs.MemTotal > 0 {
		avail := float64(hs.MemAvailable) * 100 / float64(hs.MemTotal)
		if avail < float64(e.th.MemAvailPercent) {
			out = append(out, Condition{
				Key: "memory:" + h.Name, Rule: RuleMemory, Severity: Warning, Link: link,
				Title: fmt.Sprintf("%s: only %.0f%% of memory is available", h.Name, avail),
				Hold:  mins(e.th.MemMinutes),
			})
		}
	}

	if hs.NumCPU > 0 && hs.Load5 > e.th.LoadFactor*float64(hs.NumCPU) {
		out = append(out, Condition{
			Key: "load:" + h.Name, Rule: RuleLoad, Severity: Warning, Link: link,
			Title: fmt.Sprintf("%s: load %.1f on %d vCPU", h.Name, hs.Load5, hs.NumCPU),
			Hold:  mins(e.th.LoadMinutes),
		})
	}
	return out
}

// checksHandledElsewhere never raise the generic "check failed" alert, because
// a rule of their own covers them.
var checksHandledElsewhere = map[string]bool{"postgres": true, "backups": true}

func (e *Evaluator) checkConditions(in Input, h collect.HostState) []Condition {
	var out []Condition
	for _, r := range h.Checks {
		key := h.Name + ":" + r.ID
		link := "/hosts/" + h.Name
		if r.Project != "" {
			link = "/apps/" + r.Project
		}

		// A check is failing once it has failed several runs in a row. A run
		// is identified by the time the agent stamped on it.
		st := e.streaks[key]
		if st == nil {
			st = &checkStreak{}
			// After a hub restart this check may already be firing; counting
			// from zero would resolve it and fire it again two runs later.
			if e.firing("check:" + key) {
				st.streak = e.th.CheckFailStreak - 1
			}
			e.streaks[key] = st
		}
		if !r.At.Equal(st.lastAt) {
			st.lastAt = r.At
			if r.Status == agentapi.CheckFail {
				st.streak++
			} else {
				st.streak = 0
			}
		}
		if !checksHandledElsewhere[r.ID] && st.streak >= e.th.CheckFailStreak {
			sev := Warning
			if strings.HasSuffix(r.ID, "-http") {
				sev = Critical
			}
			out = append(out, Condition{
				Key: "check:" + key, Rule: RuleCheckFailed, Severity: sev, Link: link,
				Title: fmt.Sprintf("%s is failing: %s", checkName(r), cut(r.Summary, 100)),
			})
		}

		if days, ok := r.Metrics["cert_days"]; ok && int(days) <= e.th.CertDays {
			sev := Warning
			if days <= 7 {
				sev = Critical
			}
			title := fmt.Sprintf("%s: the certificate expires in %d days", checkName(r), int(days))
			if days < 0 {
				title = checkName(r) + ": the certificate has expired"
			}
			out = append(out, Condition{Key: "cert:" + key, Rule: RuleCert, Severity: sev, Link: link, Title: title})
		}
	}
	return out
}

func checkName(r agentapi.CheckResult) string {
	if r.Label != "" {
		return r.Label
	}
	return r.ID
}

func (e *Evaluator) postgresConditions(in Input, h collect.HostState) []Condition {
	pg := h.Postgres
	if pg == nil || in.Now.Sub(h.PostgresAt) > 2*time.Minute {
		return nil
	}
	if !pg.Up {
		return []Condition{{
			Key: "postgres-down:" + h.Name, Rule: RulePGDown, Severity: Critical, Link: "/database",
			Title: h.Name + ": PostgreSQL is down", Hold: time.Minute,
		}}
	}
	var out []Condition
	total := 0
	for _, n := range pg.Connections {
		total += n
	}
	if pg.MaxConnections > 0 && total*100 >= pg.MaxConnections*e.th.PGConnPercent {
		out = append(out, Condition{
			Key: "postgres-connections:" + h.Name, Rule: RulePGConn, Severity: Warning, Link: "/database",
			Title: fmt.Sprintf("%s: %d of %d PostgreSQL connections are in use", h.Name, total, pg.MaxConnections),
			Hold:  time.Minute,
		})
	}
	if x := pg.LongestXact; x != nil && x.DurationSec >= float64(e.th.PGXactMinutes*60) {
		title := fmt.Sprintf("%s: a PostgreSQL transaction has been open for %d min", h.Name, int(x.DurationSec/60))
		if x.Database != "" {
			title += " (database " + x.Database + ")"
		}
		out = append(out, Condition{
			Key: "postgres-transaction:" + h.Name, Rule: RulePGXact, Severity: Warning, Link: "/database", Title: title,
		})
	}
	return out
}

func (e *Evaluator) backupConditions(in Input, h collect.HostState) []Condition {
	var out []Condition
	var newest time.Time
	haveUnits := false
	for _, u := range h.Units {
		if u.Kind != "service" || !agentapi.IsBackupUnit(u.Name) {
			continue
		}
		haveUnits = true
		bad := u.Active == "failed" || (u.Result != "" && u.Result != "success" && u.Active != "activating")
		if bad {
			why := u.Result
			if why == "" {
				why = u.Active
			}
			out = append(out, Condition{
				Key: "backup-failed:" + h.Name + ":" + u.Name, Rule: RuleBackupFail, Severity: Critical, Link: "/database",
				Title: fmt.Sprintf("%s: backup %s failed (%s)", h.Name, strings.TrimSuffix(u.Name, ".service"), why),
			})
			continue
		}
		if u.Result == "success" && u.FinishedAt.After(newest) {
			newest = u.FinishedAt
		}
	}
	// Without a known last success (systemd forgets it on reboot) there is
	// nothing to compare, so only a known old success fires.
	if haveUnits && !newest.IsZero() && in.Now.Sub(newest) > time.Duration(e.th.BackupMaxHours)*time.Hour {
		out = append(out, Condition{
			Key: "backup-stale:" + h.Name, Rule: RuleBackupStale, Severity: Critical, Link: "/database",
			Title: fmt.Sprintf("%s: no successful backup in %d h", h.Name, int(in.Now.Sub(newest).Hours())),
		})
	}
	return out
}

func (e *Evaluator) burstConditions(in Input) []Condition {
	var out []Condition
	window := mins(e.th.ErrorBurstWindow)
	for id, b := range e.bursts {
		i := 0
		for i < len(b.times) && in.Now.Sub(b.times[i]) > window {
			i++
		}
		b.times = b.times[i:]
		if len(b.times) == 0 {
			delete(e.bursts, id)
			continue
		}
		if len(b.times) >= e.th.ErrorBurstCount {
			out = append(out, Condition{
				Key: fmt.Sprintf("error-burst:%d", id), Rule: RuleErrorBurst, Severity: Warning,
				Link: fmt.Sprintf("/errors/%d", id),
				Title: fmt.Sprintf("%s: %s (%d times in %d min)", groupWho(in, b.info), cut(b.info.Title, 100),
					len(b.times), e.th.ErrorBurstWindow),
			})
		}
	}
	return out
}

func groupWho(in Input, g GroupInfo) string {
	if g.Service == "" {
		return in.label(g.Project)
	}
	return in.label(g.Project) + " · " + g.Service
}

// cut shortens s to at most n runes, marking the cut.
func cut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
