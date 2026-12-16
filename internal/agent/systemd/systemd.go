// Package systemd reads the state of systemd units. It only reads: no unit is
// started, stopped or changed.
package systemd

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"didban/internal/agentapi"
)

// Bus is the part of systemd's D-Bus interface the Reader needs. The real
// implementation is DBus; tests use a fake.
type Bus interface {
	// ListUnits returns the loaded units whose names match any glob pattern.
	ListUnits(ctx context.Context, patterns []string) ([]Listed, error)
	// Properties returns the properties of a unit's own interface, or of its
	// type interface ("Service", "Timer") when typeName is not empty.
	Properties(ctx context.Context, unit, typeName string) (map[string]any, error)
}

// Listed is one row of the unit list.
type Listed struct {
	Name, Description, Active, Sub string
}

// Reader turns the bus view into agentapi units.
type Reader struct {
	Bus            Bus
	Patterns       []string
	BackupPatterns []string
}

// Units returns every loaded unit that matches the patterns, sorted by name.
// A unit whose properties cannot be read is still listed, with only its state.
func (r Reader) Units(ctx context.Context) ([]agentapi.Unit, error) {
	listed, err := r.Bus.ListUnits(ctx, r.Patterns)
	if err != nil {
		return nil, fmt.Errorf("list units: %w", err)
	}
	out := make([]agentapi.Unit, 0, len(listed))
	for _, l := range listed {
		u := agentapi.Unit{
			Name: l.Name, Kind: kindOf(l.Name), Description: l.Description,
			Backup: agentapi.MatchUnitPatterns(l.Name, r.BackupPatterns),
			Active: l.Active, Sub: l.Sub,
		}
		if p, err := r.Bus.Properties(ctx, l.Name, ""); err == nil {
			u.StartedAt = usec(p["ActiveEnterTimestamp"])
		}
		switch u.Kind {
		case "service":
			if p, err := r.Bus.Properties(ctx, l.Name, "Service"); err == nil {
				u.Result, _ = p["Result"].(string)
				u.ExitCode = int(num(p["ExecMainStatus"]))
				u.FinishedAt = usec(p["ExecMainExitTimestamp"])
			}
		case "timer":
			if p, err := r.Bus.Properties(ctx, l.Name, "Timer"); err == nil {
				u.LastTrigger = usec(p["LastTriggerUSec"])
				u.NextElapse = usec(p["NextElapseUSecRealtime"])
				u.Triggers, _ = p["Unit"].(string)
			}
		}
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func kindOf(name string) string {
	switch {
	case strings.HasSuffix(name, ".service"):
		return "service"
	case strings.HasSuffix(name, ".timer"):
		return "timer"
	}
	return "other"
}

// num reads a D-Bus integer of any width.
func num(v any) uint64 {
	switch n := v.(type) {
	case uint64:
		return n
	case uint32:
		return uint64(n)
	case int64:
		if n > 0 {
			return uint64(n)
		}
	case int32:
		if n > 0 {
			return uint64(n)
		}
	}
	return 0
}

// usec converts a systemd timestamp (microseconds since the epoch, 0 for
// never) to a time. systemd uses the maximum value for "never" too.
func usec(v any) time.Time {
	n := num(v)
	if n == 0 || n == ^uint64(0) {
		return time.Time{}
	}
	return time.UnixMicro(int64(n)).UTC()
}
