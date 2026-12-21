package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/m41den/deepwell/internal/config"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestKeyForSHA256(t *testing.T) {
	hash := sha256Hex([]byte("deepwell"))
	got := KeyForSHA256(strings.ToUpper(hash))
	want := "blobs/sha256/" + hash[:2] + "/" + hash
	if got != want {
		t.Fatalf("KeyForSHA256() = %q, want %q", got, want)
	}

	gotPrefixed := KeyForSHA256("  sha256:" + hash + " ")
	if gotPrefixed != want {
		t.Fatalf("KeyForSHA256(prefixed) = %q, want %q", gotPrefixed, want)
	}

	if gotShort := KeyForSHA256("a"); gotShort != "blobs/sha256/a" {
		t.Fatalf("KeyForSHA256(short) = %q, want %q", gotShort, "blobs/sha256/a")
	}
}

func TestParseRange(t *testing.T) {
	tests := []struct {
		name    string
		header  string
		size    int64
		want    *ByteRange
		wantOK  bool
		wantErr error
	}{
		// Empty / ignored / malformed (RFC 9110)
		{name: "empty", header: "", size: 100, wantOK: false},
		{name: "whitespace", header: "   ", size: 100, wantOK: false},
		{name: "unsupported unit", header: "items=0-5", size: 100, wantOK: false},
		{name: "missing equals", header: "bytes 0-5", size: 100, wantOK: false},
		{name: "multi range", header: "bytes=0-1, 4-5", size: 100, wantOK: false},
		{name: "empty range set", header: "bytes=", size: 100, wantOK: false},
		{name: "dash only", header: "bytes=-", size: 100, wantOK: false},
		{name: "non numeric", header: "bytes=abc-def", size: 100, wantOK: false},
		{name: "extra dash", header: "bytes=1-2-3", size: 100, wantOK: false},
		{name: "plus sign", header: "bytes=+0-5", size: 100, wantOK: false},
		{name: "reversed range ignored per RFC 9110", header: "bytes=10-5", size: 100, wantOK: false},

		// Valid closed ranges: bytes=a-b
		{name: "closed exact", header: "bytes=0-9", size: 100, want: &ByteRange{Start: 0, End: 9}, wantOK: true},
		{name: "closed single byte", header: "bytes=5-5", size: 10, want: &ByteRange{Start: 5, End: 5}, wantOK: true},
		{name: "closed uppercase unit", header: "BYTES=2-4", size: 10, want: &ByteRange{Start: 2, End: 4}, wantOK: true},
		{name: "closed clamped to eof", header: "bytes=5-999", size: 10, want: &ByteRange{Start: 5, End: 9}, wantOK: true},
		{name: "closed last byte", header: "bytes=9-9", size: 10, want: &ByteRange{Start: 9, End: 9}, wantOK: true},

		// Valid open-ended ranges: bytes=a-
		{name: "open from start", header: "bytes=0-", size: 10, want: &ByteRange{Start: 0, End: 9}, wantOK: true},
		{name: "open middle", header: "bytes=6-", size: 10, want: &ByteRange{Start: 6, End: 9}, wantOK: true},
		{name: "open last byte", header: "bytes=9-", size: 10, want: &ByteRange{Start: 9, End: 9}, wantOK: true},

		// Valid suffix ranges: bytes=-n
		{name: "suffix normal", header: "bytes=-4", size: 10, want: &ByteRange{Start: 6, End: 9}, wantOK: true},
		{name: "suffix exact size", header: "bytes=-10", size: 10, want: &ByteRange{Start: 0, End: 9}, wantOK: true},
		{name: "suffix exceeds size", header: "bytes=-500", size: 10, want: &ByteRange{Start: 0, End: 9}, wantOK: true},

		// Unsatisfiable ranges (HTTP 416 -> ErrInvalidRange)
		{name: "closed start at size", header: "bytes=10-15", size: 10, wantErr: ErrInvalidRange},
		{name: "closed start past size", header: "bytes=50-60", size: 10, wantErr: ErrInvalidRange},
		{name: "open start at size", header: "bytes=10-", size: 10, wantErr: ErrInvalidRange},
		{name: "open on empty resource", header: "bytes=0-", size: 0, wantErr: ErrInvalidRange},
		{name: "closed on empty resource", header: "bytes=0-0", size: 0, wantErr: ErrInvalidRange},
		{name: "suffix zero", header: "bytes=-0", size: 10, wantErr: ErrInvalidRange},
		{name: "suffix on empty resource", header: "bytes=-5", size: 0, wantErr: ErrInvalidRange},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := ParseRange(tc.header, tc.size)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParseRange(%q, %d) err = %v, want %v", tc.header, tc.size, err, tc.wantErr)
				}
				if ok || got != nil {
					t.Fatalf("ParseRange(%q, %d) = (%+v, %v), want (nil, false) on error", tc.header, tc.size, got, ok)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRange(%q, %d) unexpected err = %v", tc.header, tc.size, err)
			}
			if ok != tc.wantOK {
				t.Fatalf("ParseRange(%q, %d) ok = %v, want %v", tc.header, tc.size, ok, tc.wantOK)
			}
			if tc.want == nil {
				if got != nil {
					t.Fatalf("ParseRange(%q, %d) = %+v, want nil", tc.header, tc.size, got)
				}
				return
			}
			if got == nil || *got != *tc.want {
				t.Fatalf("ParseRange(%q, %d) = %+v, want %+v", tc.header, tc.size, got, tc.want)
			}
		})
	}
}

func TestLocalStorePutStreamOpenStatDelete(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	st, err := New(config.StorageConfig{
		Type:      config.StorageTypeLocal,
		LocalPath: root,
	})
	if err != nil {
		t.Fatalf("New(local) err = %v", err)
	}

	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	hash := sha256Hex(payload)
	key := KeyForSHA256(hash)

	// PutStream with exact expectedSize.
	meta, err := st.PutStream(ctx, key, bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("PutStream() err = %v", err)
	}
	if meta.Key != key || meta.Size != int64(len(payload)) || meta.SHA256 != hash || meta.ContentType != defaultContentType {
		t.Fatalf("PutStream() meta = %+v, unexpected fields", meta)
	}

	// Ensure .tmp directory has no leftover files.
	tmpEntries, err := os.ReadDir(filepath.Join(root, localTempDirName))
	if err != nil {
		t.Fatalf("ReadDir(.tmp) err = %v", err)
	}
	if len(tmpEntries) != 0 {
		t.Fatalf("expected empty .tmp dir, found %d entries", len(tmpEntries))
	}

	// Stat returns matching metadata.
	statMeta, err := st.Stat(ctx, key)
	if err != nil {
		t.Fatalf("Stat() err = %v", err)
	}
	if statMeta != meta {
		t.Fatalf("Stat() = %+v, want %+v", statMeta, meta)
	}

	// Full Open.
	rc, openMeta, err := st.Open(ctx, key, nil)
	if err != nil {
		t.Fatalf("Open(nil) err = %v", err)
	}
	gotBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll() err = %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("Open(nil) data = %q, want %q", gotBytes, payload)
	}
	if openMeta.Size != int64(len(payload)) || openMeta.SHA256 != hash {
		t.Fatalf("Open(nil) meta = %+v", openMeta)
	}

	// Ranged Open: closed, open-ended (End == -1), clamped, and ParseRange suffix.
	rangeTests := []struct {
		name string
		rng  *ByteRange
		want string
	}{
		{name: "closed", rng: &ByteRange{Start: 0, End: 9}, want: "0123456789"},
		{name: "middle", rng: &ByteRange{Start: 10, End: 15}, want: "abcdef"},
		{name: "open ended -1", rng: &ByteRange{Start: 30, End: -1}, want: "uvwxyz"},
		{name: "clamped past eof", rng: &ByteRange{Start: 32, End: 999}, want: "wxyz"},
		{name: "single byte", rng: &ByteRange{Start: 10, End: 10}, want: "a"},
	}

	for _, tc := range rangeTests {
		t.Run("range_"+tc.name, func(t *testing.T) {
			rrc, rmeta, err := st.Open(ctx, key, tc.rng)
			if err != nil {
				t.Fatalf("Open(%+v) err = %v", tc.rng, err)
			}
			b, readErr := io.ReadAll(rrc)
			_ = rrc.Close()
			if readErr != nil {
				t.Fatalf("ReadAll err = %v", readErr)
			}
			if string(b) != tc.want {
				t.Fatalf("Open(%+v) = %q, want %q", tc.rng, string(b), tc.want)
			}
			if rmeta.Size != int64(len(payload)) {
				t.Fatalf("Open(%+v) meta.Size = %d, want full size %d", tc.rng, rmeta.Size, len(payload))
			}
		})
	}

	// Unsatisfiable / invalid ranges on Open return ErrInvalidRange.
	badRanges := []*ByteRange{
		{Start: int64(len(payload)), End: -1},
		{Start: -1, End: 5},
		{Start: 10, End: 5},
		{Start: 0, End: -2},
	}
	for _, br := range badRanges {
		if _, _, err := st.Open(ctx, key, br); !errors.Is(err, ErrInvalidRange) {
			t.Fatalf("Open(%+v) err = %v, want ErrInvalidRange", br, err)
		}
	}

	// Delete removes blob and subsequent Stat/Open return ErrNotFound.
	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("Delete() err = %v", err)
	}
	if _, err := st.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Stat(deleted) err = %v, want ErrNotFound", err)
	}
	if _, _, err := st.Open(ctx, key, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open(deleted) err = %v, want ErrNotFound", err)
	}
	// Deleting again is idempotent.
	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("Delete(nonexistent) err = %v, want nil", err)
	}
}

func TestLocalStorePutStreamErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal() err = %v", err)
	}

	// Short stream vs expectedSize.
	_, err = st.PutStream(ctx, "test/short.bin", strings.NewReader("abc"), 10)
	if !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("PutStream(short) err = %v, want ErrSizeMismatch", err)
	}
	if _, statErr := st.Stat(ctx, "test/short.bin"); !errors.Is(statErr, ErrNotFound) {
		t.Fatalf("failed short PutStream must not commit blob, stat err = %v", statErr)
	}

	// Oversized stream vs expectedSize.
	_, err = st.PutStream(ctx, "test/long.bin", strings.NewReader("0123456789"), 5)
	if !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("PutStream(long) err = %v, want ErrSizeMismatch", err)
	}
	if _, statErr := st.Stat(ctx, "test/long.bin"); !errors.Is(statErr, ErrNotFound) {
		t.Fatalf("failed oversized PutStream must not commit blob, stat err = %v", statErr)
	}

	// Unknown expectedSize (-1) succeeds and reports actual size.
	meta, err := st.PutStream(ctx, "test/unknown.bin", strings.NewReader("hello world"), -1)
	if err != nil {
		t.Fatalf("PutStream(-1) err = %v", err)
	}
	if meta.Size != 11 || meta.SHA256 != sha256Hex([]byte("hello world")) {
		t.Fatalf("PutStream(-1) meta = %+v", meta)
	}

	// Content-addressed key with wrong payload returns ErrHashMismatch and cleans up.
	wrongKey := KeyForSHA256(sha256Hex([]byte("expected content")))
	_, err = st.PutStream(ctx, wrongKey, strings.NewReader("different content"), int64(len("different content")))
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("PutStream(wrong hash) err = %v, want ErrHashMismatch", err)
	}
	if _, statErr := st.Stat(ctx, wrongKey); !errors.Is(statErr, ErrNotFound) {
		t.Fatalf("hash-mismatched blob must not exist, stat err = %v", statErr)
	}

	// Path traversal keys are rejected.
	for _, badKey := range []string{"", "../escape", "a/../b", "/leading", "trailing/", ".tmp/sneaky", "a\\b"} {
		if _, err := st.PutStream(ctx, badKey, strings.NewReader("x"), 1); err == nil {
			t.Fatalf("PutStream(%q) expected error for invalid key", badKey)
		}
	}

	// Verify .tmp has no leaked files after all errors.
	tmpEntries, err := os.ReadDir(filepath.Join(root, localTempDirName))
	if err != nil {
		t.Fatalf("ReadDir(.tmp) err = %v", err)
	}
	if len(tmpEntries) != 0 {
		t.Fatalf("expected 0 leaked temp files, found %d", len(tmpEntries))
	}
}

func TestLocalStorePutFileAndCrossFSFallback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal() err = %v", err)
	}

	// Standard same-FS atomic rename.
	payload1 := []byte("staged model shard content")
	hash1 := sha256Hex(payload1)
	key1 := KeyForSHA256(hash1)
	stage1 := filepath.Join(t.TempDir(), "shard1.part")
	if err := os.WriteFile(stage1, payload1, 0o600); err != nil {
		t.Fatalf("WriteFile err = %v", err)
	}

	// Size mismatch must fail before moving source file.
	if _, err := st.PutFile(ctx, key1, stage1, int64(len(payload1)+1)); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("PutFile(wrong size) err = %v, want ErrSizeMismatch", err)
	}
	if _, err := os.Stat(stage1); err != nil {
		t.Fatalf("source file should remain intact after size mismatch: %v", err)
	}

	// Hash mismatch must fail before moving source file.
	badKey := KeyForSHA256(sha256Hex([]byte("other")))
	if _, err := st.PutFile(ctx, badKey, stage1, int64(len(payload1))); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("PutFile(wrong hash) err = %v, want ErrHashMismatch", err)
	}

	// Valid PutFile succeeds.
	meta1, err := st.PutFile(ctx, key1, stage1, int64(len(payload1)))
	if err != nil {
		t.Fatalf("PutFile() err = %v", err)
	}
	if meta1.Size != int64(len(payload1)) || meta1.SHA256 != hash1 {
		t.Fatalf("PutFile() meta = %+v", meta1)
	}

	rc, _, err := st.Open(ctx, key1, nil)
	if err != nil {
		t.Fatalf("Open(key1) err = %v", err)
	}
	got1, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got1, payload1) {
		t.Fatalf("Open(key1) = %q, want %q", got1, payload1)
	}

	// Cross-filesystem EXDEV fallback path.
	payload2 := []byte("cross-filesystem staged content")
	hash2 := sha256Hex(payload2)
	key2 := KeyForSHA256(hash2)
	stage2 := filepath.Join(t.TempDir(), "shard2.part")
	if err := os.WriteFile(stage2, payload2, 0o600); err != nil {
		t.Fatalf("WriteFile err = %v", err)
	}

	// Simulate EXDEV only on the direct stage2 -> dst rename, allowing .tmp -> dst rename.
	st.renameFn = func(oldpath, newpath string) error {
		if oldpath == stage2 {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		return os.Rename(oldpath, newpath)
	}

	meta2, err := st.PutFile(ctx, key2, stage2, int64(len(payload2)))
	if err != nil {
		t.Fatalf("PutFile(EXDEV fallback) err = %v", err)
	}
	if meta2.Size != int64(len(payload2)) || meta2.SHA256 != hash2 {
		t.Fatalf("PutFile(EXDEV fallback) meta = %+v", meta2)
	}
	if _, err := os.Stat(stage2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stage2 removed after EXDEV fallback, stat err = %v", err)
	}

	rc2, _, err := st.Open(ctx, key2, nil)
	if err != nil {
		t.Fatalf("Open(key2) err = %v", err)
	}
	got2, _ := io.ReadAll(rc2)
	_ = rc2.Close()
	if !bytes.Equal(got2, payload2) {
		t.Fatalf("Open(key2) = %q, want %q", got2, payload2)
	}
}

func TestLocalStoreListKeysHealthCheckAndEmptyBlob(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal() err = %v", err)
	}

	if err := st.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck() err = %v", err)
	}

	// Put an empty 0-byte blob.
	emptyHash := sha256Hex(nil)
	emptyKey := KeyForSHA256(emptyHash)
	emptyMeta, err := st.PutStream(ctx, emptyKey, bytes.NewReader(nil), 0)
	if err != nil {
		t.Fatalf("PutStream(empty) err = %v", err)
	}
	if emptyMeta.Size != 0 || emptyMeta.SHA256 != emptyHash {
		t.Fatalf("PutStream(empty) meta = %+v", emptyMeta)
	}
	rc, openMeta, err := st.Open(ctx, emptyKey, nil)
	if err != nil {
		t.Fatalf("Open(empty, nil) err = %v", err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if len(b) != 0 || openMeta.Size != 0 {
		t.Fatalf("Open(empty) len=%d size=%d", len(b), openMeta.Size)
	}
	if _, _, err := st.Open(ctx, emptyKey, &ByteRange{Start: 0, End: -1}); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("Open(empty, range) err = %v, want ErrInvalidRange", err)
	}

	// Seed a stray file in .tmp to ensure ListKeys ignores .tmp.
	if err := os.WriteFile(filepath.Join(root, localTempDirName, "in-progress"), []byte("tmp"), 0o600); err != nil {
		t.Fatalf("WriteFile(.tmp) err = %v", err)
	}

	for _, k := range []string{"blobs/sha256/aa/file1", "blobs/sha256/bb/file2", "other/item"} {
		if _, err := st.PutStream(ctx, k, strings.NewReader("data-"+k), -1); err != nil {
			t.Fatalf("PutStream(%q) err = %v", k, err)
		}
	}

	allKeys, err := st.ListKeys(ctx, "")
	if err != nil {
		t.Fatalf("ListKeys(\"\") err = %v", err)
	}
	wantAll := []string{
		"blobs/sha256/aa/file1",
		"blobs/sha256/bb/file2",
		emptyKey,
		"other/item",
	}
	slices.Sort(wantAll)
	if !slices.Equal(allKeys, wantAll) {
		t.Fatalf("ListKeys(\"\") = %v, want %v", allKeys, wantAll)
	}

	blobKeys, err := st.ListKeys(ctx, "blobs/sha256/aa/")
	if err != nil {
		t.Fatalf("ListKeys(prefix) err = %v", err)
	}
	if !slices.Equal(blobKeys, []string{"blobs/sha256/aa/file1"}) {
		t.Fatalf("ListKeys(prefix) = %v", blobKeys)
	}

	// HealthCheck fails if root is deleted.
	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("RemoveAll err = %v", err)
	}
	if err := st.HealthCheck(ctx); err == nil {
		t.Fatalf("HealthCheck(deleted root) expected error")
	}
}

func TestLocalStoreConcurrentPutSameKey(t *testing.T) {
	ctx := context.Background()
	st, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal() err = %v", err)
	}

	payload := bytes.Repeat([]byte("deepwell-concurrent-"), 256)
	key := KeyForSHA256(sha256Hex(payload))

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, putErr := st.PutStream(ctx, key, bytes.NewReader(payload), int64(len(payload)))
			if putErr != nil {
				errs <- putErr
			}
		}()
	}
	wg.Wait()
	close(errs)

	for putErr := range errs {
		t.Fatalf("concurrent PutStream err = %v", putErr)
	}

	rc, meta, err := st.Open(ctx, key, nil)
	if err != nil {
		t.Fatalf("Open() err = %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, payload) || meta.Size != int64(len(payload)) {
		t.Fatalf("corrupted blob after concurrent PutStream")
	}
}

func TestNewAndS3ConfigValidation(t *testing.T) {
	if _, err := New(config.StorageConfig{Type: "invalid"}); err == nil {
		t.Fatalf("New(invalid) expected error")
	}
	if _, err := New(config.StorageConfig{Type: config.StorageTypeLocal, LocalPath: ""}); err == nil {
		t.Fatalf("New(local empty path) expected error")
	}
	if _, err := New(config.StorageConfig{Type: config.StorageTypeS3, S3Endpoint: "", S3Bucket: "b"}); err == nil {
		t.Fatalf("New(s3 empty endpoint) expected error")
	}
	if _, err := New(config.StorageConfig{Type: config.StorageTypeS3, S3Endpoint: "localhost:9000", S3Bucket: ""}); err == nil {
		t.Fatalf("New(s3 empty bucket) expected error")
	}

	// Stub HTTP server to verify S3Store construction and BucketExists HealthCheck.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/deepwell-test/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method == http.MethodHead && r.URL.Path == "/missing-bucket/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	st, err := New(config.StorageConfig{
		Type:        config.StorageTypeS3,
		S3Endpoint:  srv.URL, // includes http:// scheme, verified stripped cleanly
		S3Bucket:    "deepwell-test",
		S3Region:    "us-east-1",
		S3AccessKey: "testkey",
		S3SecretKey: "testsecret",
		S3UseSSL:    true, // overridden to false by explicit http:// scheme
	})
	if err != nil {
		t.Fatalf("New(s3) err = %v", err)
	}
	if err := st.HealthCheck(context.Background()); err != nil {
		t.Fatalf("S3Store.HealthCheck(existing) err = %v", err)
	}

	missingSt, err := NewS3(config.StorageConfig{
		Type:        config.StorageTypeS3,
		S3Endpoint:  strings.TrimPrefix(srv.URL, "http://"),
		S3Bucket:    "missing-bucket",
		S3Region:    "us-east-1",
		S3AccessKey: "testkey",
		S3SecretKey: "testsecret",
		S3UseSSL:    false,
	})
	if err != nil {
		t.Fatalf("NewS3(missing) err = %v", err)
	}
	if err := missingSt.HealthCheck(context.Background()); err == nil {
		t.Fatalf("S3Store.HealthCheck(missing) expected error")
	}
}
