package store

import "testing"

func TestDiskUsageTempDir(t *testing.T) {
	dir := t.TempDir()
	total, free, ok := DiskUsage(dir)
	if !ok {
		t.Skip("DiskUsage not supported on this platform")
	}
	if total <= 0 {
		t.Fatalf("total = %d, want > 0", total)
	}
	if free < 0 || free > total {
		t.Fatalf("free = %d out of bounds [0, %d]", free, total)
	}
	if _, _, okEmpty := DiskUsage(""); okEmpty {
		t.Fatalf("expected ok=false for empty path")
	}
}
