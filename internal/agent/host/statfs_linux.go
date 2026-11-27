//go:build linux

package host

import "syscall"

// Statfs reports total and available (to unprivileged users) bytes at path.
func Statfs(path string) (total, free uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	// Block counts are in units of Frsize; Bsize is only the preferred I/O size.
	bsize := uint64(st.Frsize)
	if bsize == 0 {
		bsize = uint64(st.Bsize)
	}
	return st.Blocks * bsize, st.Bavail * bsize, nil
}
