//go:build !linux

package systemd

import (
	"context"
	"errors"
)

var errNotLinux = errors.New("systemd is only available on Linux")

// DBus is unavailable off Linux.
type DBus struct{}

func (DBus) ListUnits(context.Context, []string) ([]Listed, error) { return nil, errNotLinux }
func (DBus) Properties(context.Context, string, string) (map[string]any, error) {
	return nil, errNotLinux
}
