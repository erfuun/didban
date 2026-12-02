package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/collect"
)

const (
	connWarnPercent = 80
	xactWarnAfter   = 15 * time.Minute
)

// unitViews turns a host's units into views, sorted by name. Their age is the
// time since the hub fetched them.
func unitViews(h collect.HostState, now time.Time) []UnitView {
	out := make([]UnitView, 0, len(h.Units))
	stale := !h.UnitsAt.IsZero() && now.Sub(h.UnitsAt) > staleAfter
	for _, u := range h.Units {
		v := UnitView{
			Name: u.Name, Kind: u.Kind, Description: u.Description, Active: u.Active, Sub: u.Sub,
			Result: u.Result, ExitCode: u.ExitCode, Status: unitStatus(u),
			StartedAt: u.StartedAt, FinishedAt: u.FinishedAt, LastTrigger: u.LastTrigger,
			NextElapse: u.NextElapse, Triggers: u.Triggers, Stale: stale,
		}
		if u.Kind == "service" {
			v.LogService = agentapi.UnitLabel(u.Name)
		}
		if stale && v.Status == statusOK {
			v.Status = statusWarn
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b UnitView) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// unitStatus judges one unit. A failed service, or one whose last run did not
// succeed, is down. A service that is not running is down too, except a backup
// service, which sits inactive between timer runs.
func unitStatus(u agentapi.Unit) string {
	switch u.Kind {
	case "timer":
		if u.Active == "active" {
			return statusOK
		}
		return statusDown
	case "service":
		badResult := u.Result != "" && u.Result != "success" && u.Active != "activating"
		switch {
		case u.Active == "failed" || badResult:
			return statusDown
		case u.Active == "active":
			return statusOK
		case agentapi.IsBackupUnit(u.Name) && (u.Active == "inactive" || u.Active == "activating"):
			return statusOK
		case u.Active == "inactive":
			return statusDown
		}
		return statusWarn
	}
	if u.Active == "active" {
		return statusOK
	}
	return statusWarn
}

// postgresView derives the panel from the latest statistics.
func postgresView(pg agentapi.Postgres, fetchedAt, now time.Time) *PostgresView {
	v := &PostgresView{
		Up: pg.Up, Error: pg.Error, Version: pg.Version, MaxConnections: pg.MaxConnections,
		Connections: pg.Connections, IdleInTransaction: pg.IdleInTransaction, WaitingLocks: pg.WaitingLocks,
		LongestQuery: activityView(pg.LongestQuery), LongestXact: activityView(pg.LongestXact),
		Databases: []DatabaseView{}, UpdatedAt: pg.CollectedAt,
		Stale: now.Sub(fetchedAt) > staleAfter,
	}
	if v.Connections == nil {
		v.Connections = map[string]int{}
	}
	for _, n := range pg.Connections {
		v.ConnectionsTotal += n
	}
	if pg.MaxConnections > 0 {
		v.ConnectionsPercent = float64(v.ConnectionsTotal) * 100 / float64(pg.MaxConnections)
	}
	for _, d := range pg.Databases {
		v.Databases = append(v.Databases, DatabaseView{
			Name: d.Name, SizeBytes: d.SizeBytes, CacheHitRatio: d.CacheHitRatio,
			Deadlocks: d.Deadlocks, TempBytes: d.TempBytes,
		})
	}
	switch {
	case !pg.Up:
		v.Status = statusDown
	case v.ConnectionsPercent >= connWarnPercent:
		v.Status, v.Warning = statusWarn, fmt.Sprintf("%d of %d connections in use", v.ConnectionsTotal, pg.MaxConnections)
	case pg.LongestXact != nil && time.Duration(pg.LongestXact.DurationSec*float64(time.Second)) >= xactWarnAfter:
		v.Status, v.Warning = statusWarn, "a transaction has been open for "+(time.Duration(pg.LongestXact.DurationSec)*time.Second).Round(time.Minute).String()
	case v.Stale:
		v.Status = statusWarn
	default:
		v.Status = statusOK
	}
	return v
}

func activityView(a *agentapi.PGActivity) *ActivityView {
	if a == nil {
		return nil
	}
	return &ActivityView{DurationSec: a.DurationSec, State: a.State, Database: a.Database, Application: a.Application, Query: a.Query}
}

// backupViews lists the backup services of a host with the next run of their timers.
func backupViews(units []UnitView) []BackupView {
	out := []BackupView{}
	for _, u := range units {
		if u.Kind != "service" || !agentapi.IsBackupUnit(u.Name) {
			continue
		}
		b := BackupView{
			Name: u.Name, Status: u.Status, Active: u.Active, Result: u.Result, ExitCode: u.ExitCode,
			FinishedAt: u.FinishedAt, LogService: u.LogService,
		}
		for _, t := range units {
			if t.Kind == "timer" && (t.Triggers == u.Name || t.Name == strings.TrimSuffix(u.Name, ".service")+".timer") {
				b.NextRun = t.NextElapse
				break
			}
		}
		out = append(out, b)
	}
	return out
}

func (s *server) database(w http.ResponseWriter, _ *http.Request) {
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
	writeJSON(w, http.StatusOK, out)
}
