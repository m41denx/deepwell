//go:build windows

package store

// DiskUsage is unavailable on non-Unix builds in this minimal implementation.
func DiskUsage(string) (totalBytes int64, freeBytes int64, ok bool) {
	return 0, 0, false
}
