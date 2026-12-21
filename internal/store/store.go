package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/m41den/deepwell/internal/config"
)

const (
	defaultContentType = "application/octet-stream"
	localTempDirName   = ".tmp"
	sha256KeyPrefix    = "blobs/sha256/"
)

var (
	// ErrNotFound is returned when a requested blob key does not exist.
	ErrNotFound = errors.New("store: blob not found")
	// ErrInvalidRange is returned when a requested byte range is unsatisfiable (HTTP 416) or invalid.
	ErrInvalidRange = errors.New("store: invalid byte range")
	// ErrSizeMismatch is returned when written bytes do not match expectedSize.
	ErrSizeMismatch = errors.New("store: blob size mismatch")
	// ErrHashMismatch is returned when a blob's computed SHA-256 does not match its content-addressed key.
	ErrHashMismatch = errors.New("store: blob sha256 mismatch")
)

// ByteRange represents an inclusive HTTP byte range.
// End == -1 means through the end of the blob (EOF).
type ByteRange struct {
	Start int64 // inclusive
	End   int64 // inclusive; -1 means to EOF
}

// BlobMeta describes a stored blob.
type BlobMeta struct {
	Key         string
	Size        int64
	SHA256      string
	ContentType string
}

// BlobStore abstracts Local FS and S3-compatible object storage identically.
type BlobStore interface {
	Open(ctx context.Context, key string, rng *ByteRange) (io.ReadCloser, BlobMeta, error)
	// PutStream writes atomically (temp+rename on FS; multipart upload on S3)
	// while computing SHA-256 and verifying expectedSize when >= 0.
	PutStream(ctx context.Context, key string, r io.Reader, expectedSize int64) (BlobMeta, error)
	// PutFile moves/uploads an already-staged local file into the store.
	PutFile(ctx context.Context, key string, localPath string, expectedSize int64) (BlobMeta, error)
	Stat(ctx context.Context, key string) (BlobMeta, error)
	Delete(ctx context.Context, key string) error
	HealthCheck(ctx context.Context) error
	ListKeys(ctx context.Context, prefix string) ([]string, error)
}

// KeyForSHA256 returns the canonical content-addressed storage key
// "blobs/sha256/<sha[:2]>/<sha>".
func KeyForSHA256(sha string) string {
	normalized := strings.ToLower(strings.TrimSpace(sha))
	normalized = strings.TrimPrefix(normalized, "sha256:")
	if len(normalized) < 2 {
		return sha256KeyPrefix + normalized
	}
	return sha256KeyPrefix + normalized[:2] + "/" + normalized
}

// ParseRange parses an HTTP Range header (RFC 9110 Section 14.1.2) against a
// resource of length size.
//
// Supported single-range forms:
//   - bytes=a-b
//   - bytes=a-
//   - bytes=-n
//
// Per RFC 9110, empty, unknown-unit, multi-range, or syntactically invalid
// headers are ignored and return (nil, false, nil). Valid single-range headers
// that cannot be satisfied for the given size return (nil, false, ErrInvalidRange).
func ParseRange(header string, size int64) (*ByteRange, bool, error) {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return nil, false, nil
	}

	unit, rangeSet, ok := strings.Cut(trimmed, "=")
	if !ok || !strings.EqualFold(unit, "bytes") {
		return nil, false, nil
	}

	rangeSet = strings.TrimSpace(rangeSet)
	if rangeSet == "" || strings.Contains(rangeSet, ",") {
		return nil, false, nil
	}

	startStr, endStr, ok := strings.Cut(rangeSet, "-")
	if !ok || strings.Contains(endStr, "-") {
		return nil, false, nil
	}

	// Suffix range: bytes=-n
	if startStr == "" {
		if endStr == "" {
			return nil, false, nil
		}
		suffixLen, ok := parseNonNegInt64(endStr)
		if !ok {
			return nil, false, nil
		}
		if size <= 0 || suffixLen == 0 {
			return nil, false, ErrInvalidRange
		}
		start := size - suffixLen
		if start < 0 {
			start = 0
		}
		return &ByteRange{Start: start, End: size - 1}, true, nil
	}

	start, ok := parseNonNegInt64(startStr)
	if !ok {
		return nil, false, nil
	}

	// Open-ended range: bytes=a-
	if endStr == "" {
		if size <= 0 || start >= size {
			return nil, false, ErrInvalidRange
		}
		return &ByteRange{Start: start, End: size - 1}, true, nil
	}

	// Closed range: bytes=a-b
	end, ok := parseNonNegInt64(endStr)
	if !ok {
		return nil, false, nil
	}
	// RFC 9110 Section 14.1.2: an int-range is invalid if last-pos < first-pos.
	if end < start {
		return nil, false, nil
	}
	if size <= 0 || start >= size {
		return nil, false, ErrInvalidRange
	}
	if end >= size {
		end = size - 1
	}

	return &ByteRange{Start: start, End: end}, true, nil
}

// New constructs a BlobStore configured according to cfg.
func New(cfg config.StorageConfig) (BlobStore, error) {
	storageType := strings.ToLower(strings.TrimSpace(cfg.Type))
	switch storageType {
	case "", config.StorageTypeLocal:
		return NewLocal(cfg.LocalPath)
	case config.StorageTypeS3:
		return NewS3(cfg)
	default:
		return nil, fmt.Errorf("store: unsupported storage type %q", cfg.Type)
	}
}

func parseNonNegInt64(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

// resolveRange validates rng against total blob size and returns inclusive
// [start, end] offsets. End == -1 resolves to size - 1.
func resolveRange(rng *ByteRange, size int64) (int64, int64, error) {
	if rng == nil {
		if size <= 0 {
			return 0, -1, nil
		}
		return 0, size - 1, nil
	}
	if rng.Start < 0 || size <= 0 || rng.Start >= size {
		return 0, 0, ErrInvalidRange
	}
	end := rng.End
	if end == -1 {
		end = size - 1
	} else if end < rng.Start {
		return 0, 0, ErrInvalidRange
	} else if end >= size {
		end = size - 1
	}
	return rng.Start, end, nil
}

func validateKey(key string) (string, error) {
	if key == "" || strings.ContainsRune(key, '\x00') || strings.ContainsRune(key, '\\') {
		return "", fmt.Errorf("store: invalid key %q", key)
	}
	if strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return "", fmt.Errorf("store: invalid key %q", key)
	}
	parts := strings.Split(key, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", fmt.Errorf("store: invalid key %q", key)
		}
	}
	if parts[0] == localTempDirName {
		return "", fmt.Errorf("store: reserved key prefix in %q", key)
	}
	return key, nil
}

// sha256FromKey extracts the 64-character lowercase hex SHA-256 digest when key
// has the canonical "blobs/sha256/<2>/<64-hex>" form. Otherwise it returns "".
func sha256FromKey(key string) string {
	if !strings.HasPrefix(key, sha256KeyPrefix) {
		return ""
	}
	rest := strings.TrimPrefix(key, sha256KeyPrefix)
	shard, digest, ok := strings.Cut(rest, "/")
	if !ok || strings.Contains(digest, "/") || len(shard) != 2 || len(digest) != 64 {
		return ""
	}
	if digest[:2] != shard {
		return ""
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return ""
		}
	}
	return digest
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func hashAndVerifyLocalFile(ctx context.Context, key, localPath string, expectedSize int64) (int64, string, error) {
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	if localPath == "" {
		return 0, "", errors.New("store: localPath must not be empty")
	}

	f, err := os.Open(localPath)
	if err != nil {
		return 0, "", fmt.Errorf("store: open local file %q: %w", localPath, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return 0, "", fmt.Errorf("store: stat local file %q: %w", localPath, err)
	}
	if info.IsDir() {
		return 0, "", fmt.Errorf("store: local path %q is a directory", localPath)
	}
	if expectedSize >= 0 && info.Size() != expectedSize {
		return 0, "", fmt.Errorf("%w: got %d, want %d", ErrSizeMismatch, info.Size(), expectedSize)
	}

	h := sha256.New()
	n, err := io.Copy(h, &ctxReader{ctx: ctx, r: f})
	if err != nil {
		return 0, "", fmt.Errorf("store: hash local file %q: %w", localPath, err)
	}
	if expectedSize >= 0 && n != expectedSize {
		return 0, "", fmt.Errorf("%w: got %d, want %d", ErrSizeMismatch, n, expectedSize)
	}

	sum := hex.EncodeToString(h.Sum(nil))
	if expectedSHA := sha256FromKey(key); expectedSHA != "" && sum != expectedSHA {
		return 0, "", fmt.Errorf("%w: got %s, want %s", ErrHashMismatch, sum, expectedSHA)
	}

	return n, sum, nil
}
