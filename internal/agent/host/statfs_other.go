//go:build !linux

package host

import "errors"

// Statfs is unsupported off Linux; disks are then omitted from host stats.
func Statfs(path string) (total, free uint64, err error) {
	return 0, 0, errors.New("host: statfs unsupported on this platform")
}
