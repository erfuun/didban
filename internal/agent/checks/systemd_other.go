//go:build !linux

package checks

import (
	"context"
	"errors"
)

// DBusUnits is unavailable off Linux.
type DBusUnits struct{}

// ListUnits implements UnitSource.
func (DBusUnits) ListUnits(context.Context, string) ([]Unit, error) {
	return nil, errors.New("systemd is only available on Linux")
}
