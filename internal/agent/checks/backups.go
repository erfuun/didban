package checks

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"didban/internal/agentapi"
)

// BackupPatterns match the backup units of the database host (spec §7.4).
var BackupPatterns = func() []string {
	var out []string
	for _, p := range agentapi.BackupUnitPrefixes {
		out = append(out, p+"*")
	}
	return out
}()

// BackupMaxAge is how old the newest successful run may be before the check fails.
const BackupMaxAge = 26 * time.Hour

// UnitLister lists systemd units.
type UnitLister interface {
	Units(ctx context.Context) ([]agentapi.Unit, error)
}

// Backups judges the backup units: none configured, a failed run, or no
// success within BackupMaxAge is a failure.
//
// systemd forgets when a service last exited when the host reboots, so after a
// restart the age is unknown until the next run. That is a warning, not a
// failure: the check cannot tell a missed backup from a lost timestamp.
func Backups(src UnitLister, now func() time.Time) func(context.Context) Outcome {
	return func(ctx context.Context) Outcome {
		units, err := src.Units(ctx)
		if err != nil {
			return Outcome{Status: agentapi.CheckFail, Summary: "cannot read systemd: " + err.Error()}
		}
		return judgeBackups(units, now())
	}
}

func judgeBackups(units []agentapi.Unit, now time.Time) Outcome {
	var services, timers []agentapi.Unit
	for _, u := range units {
		switch u.Kind {
		case "service":
			services = append(services, u)
		case "timer":
			timers = append(timers, u)
		}
	}
	if len(services) == 0 {
		return Outcome{Status: agentapi.CheckFail, Summary: "No backups configured",
			Detail: "No loaded unit matches " + strings.Join(BackupPatterns, " or ") + "."}
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Name < services[j].Name })
	sort.Slice(timers, func(i, j int) bool { return timers[i].Name < timers[j].Name })

	var detail, failed []string
	var newestOK time.Time
	for _, s := range services {
		bad := s.Active == "failed" || (s.Result != "" && s.Result != "success" && s.Active != "activating")
		line := fmt.Sprintf("%s: %s", s.Name, s.Active)
		switch {
		case bad:
			failed = append(failed, s.Name+" failed ("+orDash(s.Result, s.Active)+")")
			line += fmt.Sprintf(", result %s", orDash(s.Result, "unknown"))
		case s.Active == "activating":
			line += ", running now"
		case !s.FinishedAt.IsZero():
			line += ", last finished " + ago(now.Sub(s.FinishedAt))
		default:
			line += ", no run since boot"
		}
		if !bad && s.Result == "success" && !s.FinishedAt.IsZero() && s.FinishedAt.After(newestOK) {
			newestOK = s.FinishedAt
		}
		detail = append(detail, line)
	}
	var nextRun time.Time
	for _, tm := range timers {
		line := tm.Name + ": " + tm.Active
		if !tm.NextElapse.IsZero() {
			line += ", next " + inFuture(tm.NextElapse.Sub(now))
			if tm.NextElapse.After(now) && (nextRun.IsZero() || tm.NextElapse.Before(nextRun)) {
				nextRun = tm.NextElapse
			}
		}
		detail = append(detail, line)
	}

	out := Outcome{Detail: strings.Join(detail, "\n"), Metrics: map[string]float64{"units": float64(len(services)), "failed": float64(len(failed))}}
	if !nextRun.IsZero() {
		out.Metrics["next_run_hours"] = nextRun.Sub(now).Hours()
	}
	if !newestOK.IsZero() {
		out.Metrics["last_success_hours"] = now.Sub(newestOK).Hours()
	}
	switch {
	case len(failed) > 0:
		out.Status, out.Summary = agentapi.CheckFail, strings.Join(failed, "; ")
	case !newestOK.IsZero() && now.Sub(newestOK) > BackupMaxAge:
		out.Status = agentapi.CheckFail
		out.Summary = "no successful backup for " + strings.TrimSuffix(ago(now.Sub(newestOK)), " ago")
	case newestOK.IsZero():
		out.Status, out.Summary = agentapi.CheckWarn, "no completed backup run is known since the host booted"
	default:
		out.Status, out.Summary = agentapi.CheckOK, "last success "+ago(now.Sub(newestOK))
	}
	return out
}

func orDash(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func ago(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

func inFuture(d time.Duration) string {
	if d <= 0 {
		return "due now"
	}
	switch {
	case d < time.Hour:
		return fmt.Sprintf("in %d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("in %d h", int(d.Hours()))
	}
	return fmt.Sprintf("in %d days", int(d.Hours()/24))
}

// PostgresUp is the "PostgreSQL is up" check: ping must succeed.
func PostgresUp(ping func(context.Context) error) func(context.Context) Outcome {
	return func(ctx context.Context) Outcome {
		start := time.Now()
		if err := ping(ctx); err != nil {
			return Outcome{Status: agentapi.CheckFail, Summary: "PostgreSQL is down: " + err.Error()}
		}
		ms := time.Since(start).Milliseconds()
		return Outcome{Status: agentapi.CheckOK, Summary: fmt.Sprintf("SELECT 1 answered in %d ms", ms),
			Metrics: map[string]float64{"latency_ms": float64(ms)}}
	}
}
