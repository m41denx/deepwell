package mirror

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestPartHashCheckpointRoundTripAndStaleRejection(t *testing.T) {
	dir := t.TempDir()
	partPath := filepath.Join(dir, "test.part")

	prefix := []byte("hello deepwell resumable prefix ")
	suffix := []byte("and the remaining gguf weights!")
	full := append(append([]byte{}, prefix...), suffix...)
	expectedFull := sha256.Sum256(full)

	if err := os.WriteFile(partPath, prefix, 0o644); err != nil {
		t.Fatalf("write prefix: %v", err)
	}
	h1 := sha256.New()
	_, _ = h1.Write(prefix)
	savePartHashState(partPath, h1)

	st, err := os.Stat(partPath)
	if err != nil {
		t.Fatalf("stat part: %v", err)
	}

	// Valid checkpoint restores instantly and yields identical full SHA-256.
	h2 := sha256.New()
	if !loadPartHashState(partPath, st.Size(), st.ModTime().UnixNano(), h2) {
		t.Fatal("expected valid checkpoint to load")
	}
	_, _ = h2.Write(suffix)
	got := hex.EncodeToString(h2.Sum(nil))
	if got != hex.EncodeToString(expectedFull[:]) {
		t.Fatalf("sha256 mismatch: got %s, want %s", got, hex.EncodeToString(expectedFull[:]))
	}

	// Stale size must be rejected.
	h3 := sha256.New()
	if loadPartHashState(partPath, st.Size()+1, st.ModTime().UnixNano(), h3) {
		t.Fatal("expected checkpoint with mismatched size to be rejected")
	}

	// Stale mtime must be rejected.
	if loadPartHashState(partPath, st.Size(), st.ModTime().UnixNano()+100, h3) {
		t.Fatal("expected checkpoint with mismatched mtime to be rejected")
	}

	removePartFiles(partPath)
	if _, err := os.Stat(partHashStatePath(partPath)); !os.IsNotExist(err) {
		t.Fatal("expected removePartFiles to delete .sha256state")
	}
}
