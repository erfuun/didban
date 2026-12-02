//go:build linux

package systemd

import (
	"context"
	"fmt"

	"github.com/coreos/go-systemd/v22/dbus"
)

// DBus reads from the system bus. It connects per call, so a restarted
// systemd never leaves it holding a dead connection.
type DBus struct{}

func (DBus) ListUnits(ctx context.Context, patterns []string) ([]Listed, error) {
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect to the system bus: %w", err)
	}
	defer conn.Close()
	st, err := conn.ListUnitsByPatternsContext(ctx, nil, patterns)
	if err != nil {
		return nil, err
	}
	out := make([]Listed, 0, len(st))
	for _, s := range st {
		out = append(out, Listed{Name: s.Name, Description: s.Description, Active: s.ActiveState, Sub: s.SubState})
	}
	return out, nil
}

func (DBus) Properties(ctx context.Context, unit, typeName string) (map[string]any, error) {
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect to the system bus: %w", err)
	}
	defer conn.Close()
	if typeName == "" {
		return conn.GetUnitPropertiesContext(ctx, unit)
	}
	return conn.GetUnitTypePropertiesContext(ctx, unit, typeName)
}
