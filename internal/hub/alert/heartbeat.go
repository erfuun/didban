package alert

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/collect"
	"didban/internal/hub/store"
)

// HeartbeatExtra is what the summary needs besides live state.
type HeartbeatExtra struct {
	NewErrors24h int
}

// heartbeatWindow is how long after the scheduled time a missed summary is
// still sent, for a hub that was restarting at 08:00.
const heartbeatWindow = 2 * time.Hour

// HeartbeatText builds the daily summary: short, with no log text, and with
// the state of the backups, which stay on it even when nothing else is wrong.
// If this message does not arrive, Didban itself is down.
func (e *Engine) HeartbeatText(ctx context.Context, in Input, extra HeartbeatExtra) string {
	firing := e.Snapshot(ctx)
	hostsUp, services, running := 0, 0, 0
	for _, h := range in.Hosts {
		if h.Reachable {
			hostsUp++
		}
		if h.Snapshot != nil {
			for _, c := range h.Snapshot.Containers {
				services++
				if c.State == "running" {
					running++
				}
			}
		}
	}
	var backups []string
	backupsRed := false
	for _, h := range in.Hosts {
		if line, red, ok := backupSummary(h, in.Now); ok {
			backups = append(backups, line)
			backupsRed = backupsRed || red
		}
	}

	icon := "🟢"
	switch {
	case len(firing) > 0 || backupsRed || hostsUp < len(in.Hosts):
		icon = "🟠"
		for _, f := range firing {
			if f.Severity == Critical {
				icon = "🔴"
			}
		}
	}

	lines := []string{
		icon + " <b>Didban daily summary</b>",
		fmt.Sprintf("Hosts: %d of %d reporting", hostsUp, len(in.Hosts)),
		fmt.Sprintf("Services: %d of %d running", running, services),
	}
	if len(firing) == 0 {
		lines = append(lines, "Alerts: none firing")
	} else {
		lines = append(lines, "Alerts: "+plural(len(firing), "firing", "firing"))
		for i, f := range firing {
			if i == 5 {
				lines = append(lines, fmt.Sprintf("… and %d more", len(firing)-5))
				break
			}
			lines = append(lines, item{title: f.Title, link: f.Link, sev: f.Severity}.line(e.BaseURL))
		}
	}
	for _, b := range backups {
		lines = append(lines, "Backups: "+b)
	}
	lines = append(lines, fmt.Sprintf("Errors: %d new in the last 24 h", extra.NewErrors24h))
	return strings.Join(lines, "\n")
}

// backupSummary reports one database host's backups. ok is false for a host
// that has no database. red marks the cases the spec shows in red.
func backupSummary(h collect.HostState, now time.Time) (line string, red, ok bool) {
	var newest time.Time
	var failed []string
	haveUnits := false
	for _, u := range h.Units {
		if u.Kind != "service" || !agentapi.IsBackupUnit(u.Name) {
			continue
		}
		haveUnits = true
		if u.Active == "failed" || (u.Result != "" && u.Result != "success" && u.Active != "activating") {
			failed = append(failed, strings.TrimSuffix(u.Name, ".service"))
		} else if u.Result == "success" && u.FinishedAt.After(newest) {
			newest = u.FinishedAt
		}
	}
	if h.Postgres == nil && !haveUnits {
		return "", false, false
	}
	switch {
	case !haveUnits:
		return h.Name + ": No backups configured", true, true
	case len(failed) > 0:
		return fmt.Sprintf("%s: failed (%s)", h.Name, strings.Join(failed, ", ")), true, true
	case newest.IsZero():
		return h.Name + ": last success unknown since boot", false, true
	}
	return fmt.Sprintf("%s: last success %s", h.Name, ago(now.Sub(newest))), false, true
}

// Heartbeat sends the daily summary now, whatever is muted.
func (e *Engine) Heartbeat(ctx context.Context, in Input, extra HeartbeatExtra) error {
	return e.Notify.Send(ctx, e.HeartbeatText(ctx, in, extra))
}

// SettingStore is where the heartbeat remembers which day it last reported.
type SettingStore interface {
	GetSetting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

const heartbeatSetting = "heartbeat_last"

// HeartbeatDue reports whether the summary for now's day should go out: it is
// past the scheduled time, within heartbeatWindow of it, and not sent today.
// at is the time of day in loc. last is the date of the last summary, or "".
func HeartbeatDue(now time.Time, at time.Duration, loc *time.Location, last string) (due bool, today string) {
	local := now.In(loc)
	today = local.Format("2006-01-02")
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	scheduled := midnight.Add(at)
	return last != today && !local.Before(scheduled) && local.Sub(scheduled) < heartbeatWindow, today
}

// RunHeartbeat checks every minute whether the summary is due and sends it.
// It records the day only after a successful send, so a failed one is tried
// again on the next minute until the window closes, and a restart does not
// send a second summary for the same day. build gathers the numbers.
func (e *Engine) RunHeartbeat(ctx context.Context, settings SettingStore, at time.Duration, loc *time.Location,
	build func(ctx context.Context) (Input, HeartbeatExtra)) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		last, err := settings.GetSetting(ctx, heartbeatSetting)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			e.logger().Error("read heartbeat date", "err", err)
		} else if due, today := HeartbeatDue(e.now(), at, loc, last); due {
			in, extra := build(ctx)
			switch err := e.Heartbeat(ctx, in, extra); {
			case err == nil:
				if serr := settings.SetSetting(ctx, heartbeatSetting, today); serr != nil {
					e.logger().Error("save heartbeat date", "err", serr)
				}
			case !errors.Is(err, ErrNotConfigured):
				e.logger().Warn("send daily summary", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
