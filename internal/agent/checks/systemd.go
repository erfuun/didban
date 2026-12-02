package checks

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"didban/internal/agentapi"
)

// Unit is the state of one systemd unit.
type Unit struct {
	Name   string
	Active string // ActiveState: active, inactive, failed, activating, ...
	Sub    string // SubState: running, dead, failed, ...
}

// UnitSource lists units by name pattern. It is read-only.
type UnitSource interface {
	ListUnits(ctx context.Context, pattern string) ([]Unit, error)
}

// RunnerUnitsPattern matches the GitHub Actions runner services.
const RunnerUnitsPattern = "actions.runner.*"

// RunnerUnits checks that every unit matching the pattern is active.
func RunnerUnits(src UnitSource, pattern string) func(context.Context) Outcome {
	return func(ctx context.Context) Outcome {
		units, err := src.ListUnits(ctx, pattern)
		if err != nil {
			return Outcome{Status: agentapi.CheckFail, Summary: "cannot read systemd: " + err.Error()}
		}
		if len(units) == 0 {
			return Outcome{Status: agentapi.CheckWarn, Summary: "no " + pattern + " units found"}
		}
		sort.Slice(units, func(i, j int) bool { return units[i].Name < units[j].Name })
		var bad, detail []string
		for _, u := range units {
			detail = append(detail, fmt.Sprintf("%s: %s (%s)", u.Name, u.Active, u.Sub))
			if u.Active != "active" {
				bad = append(bad, fmt.Sprintf("%s is %s", u.Name, u.Active))
			}
		}
		out := Outcome{
			Status: agentapi.CheckOK, Detail: strings.Join(detail, "\n"),
			Summary: fmt.Sprintf("%d runner units active", len(units)),
			Metrics: map[string]float64{"units": float64(len(units)), "inactive": float64(len(bad))},
		}
		if len(bad) > 0 {
			out.Status, out.Summary = agentapi.CheckFail, strings.Join(bad, "; ")
		}
		return out
	}
}
