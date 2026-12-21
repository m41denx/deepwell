//go:build !windows

package store

import (
	"strings"
	"syscall"
)

// DiskUsage returns the total and user-available free bytes on the filesystem
// containing path. Returns ok=false if path is empty or statfs fails.
func DiskUsage(path string) (totalBytes int64, freeBytes int64, ok bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return 0, 0, false
	}

	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}

	bsize := uint64(st.Bsize)
	if bsize == 0 || st.Blocks == 0 {
		return 0, 0, false
	}

	total := st.Blocks * bsize
	free := st.Bavail * bsize
	if free > total {
		free = total
	}
	return int64(total), int64(free), true
}
