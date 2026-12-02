//go:build linux

package checks

import (
	"context"
	"fmt"

	"github.com/coreos/go-systemd/v22/dbus"
)

// DBusUnits reads unit states from systemd over the system bus. It lists
// units; it never starts, stops or changes one.
type DBusUnits struct{}

// ListUnits implements UnitSource.
func (DBusUnits) ListUnits(ctx context.Context, pattern string) ([]Unit, error) {
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect to the system bus: %w", err)
	}
	defer conn.Close()
	st, err := conn.ListUnitsByPatternsContext(ctx, nil, []string{pattern})
	if err != nil {
		return nil, fmt.Errorf("list units: %w", err)
	}
	out := make([]Unit, 0, len(st))
	for _, s := range st {
		out = append(out, Unit{Name: s.Name, Active: s.ActiveState, Sub: s.SubState})
	}
	return out, nil
}
