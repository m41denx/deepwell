package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// LocalStore implements BlobStore over the local filesystem using atomic
// temp-file + os.Rename commits.
type LocalStore struct {
	root     string
	tmpDir   string
	renameFn func(oldpath, newpath string) error
}

var _ BlobStore = (*LocalStore)(nil)

// NewLocal initializes a LocalStore rooted at root, creating the root and
// internal temporary staging directories if they do not exist.
func NewLocal(root string) (*LocalStore, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("store: local root path must not be empty")
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("store: resolve local root %q: %w", root, err)
	}

	tmpDir := filepath.Join(absRoot, localTempDirName)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("store: create local store directories: %w", err)
	}

	return &LocalStore{
		root:     absRoot,
		tmpDir:   tmpDir,
		renameFn: os.Rename,
	}, nil
}

// Root returns the absolute filesystem path of the local store root.
func (s *LocalStore) Root() string {
	return s.root
}

func (s *LocalStore) resolvePath(key string) (string, error) {
	validKey, err := validateKey(key)
	if err != nil {
		return "", err
	}
	fullPath := filepath.Join(s.root, filepath.FromSlash(validKey))
	rel, err := filepath.Rel(s.root, fullPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("store: key %q escapes store root", key)
	}
	return fullPath, nil
}

// Open opens a blob for reading. If rng is non-nil, only the resolved inclusive
// byte range is readable while BlobMeta.Size remains the full blob size.
func (s *LocalStore) Open(ctx context.Context, key string, rng *ByteRange) (io.ReadCloser, BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, BlobMeta{}, err
	}

	fullPath, err := s.resolvePath(key)
	if err != nil {
		return nil, BlobMeta{}, err
	}

	f, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, BlobMeta{}, ErrNotFound
		}
		return nil, BlobMeta{}, fmt.Errorf("store: open %q: %w", key, err)
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, BlobMeta{}, fmt.Errorf("store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, BlobMeta{}, ErrNotFound
	}

	meta := BlobMeta{
		Key:         key,
		Size:        info.Size(),
		SHA256:      sha256FromKey(key),
		ContentType: defaultContentType,
	}

	if rng == nil {
		return f, meta, nil
	}

	start, end, err := resolveRange(rng, info.Size())
	if err != nil {
		_ = f.Close()
		return nil, BlobMeta{}, err
	}

	sr := io.NewSectionReader(f, start, end-start+1)
	return &sectionReadCloser{SectionReader: sr, closer: f}, meta, nil
}

type sectionReadCloser struct {
	*io.SectionReader
	closer io.Closer
}

func (s *sectionReadCloser) Close() error {
	return s.closer.Close()
}

// PutStream streams r into a temporary file under .tmp, computes SHA-256,
// verifies expectedSize (when >= 0) and content-addressed SHA-256 (when key is
// under blobs/sha256/...), syncs, and atomically renames into place.
func (s *LocalStore) PutStream(ctx context.Context, key string, r io.Reader, expectedSize int64) (BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return BlobMeta{}, err
	}
	if r == nil {
		return BlobMeta{}, errors.New("store: reader must not be nil")
	}

	dstPath, err := s.resolvePath(key)
	if err != nil {
		return BlobMeta{}, err
	}

	if err := os.MkdirAll(s.tmpDir, 0o755); err != nil {
		return BlobMeta{}, fmt.Errorf("store: ensure tmp dir: %w", err)
	}

	tmpFile, err := os.CreateTemp(s.tmpDir, "blob-*")
	if err != nil {
		return BlobMeta{}, fmt.Errorf("store: create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()

	committed := false
	closed := false
	defer func() {
		if !closed {
			_ = tmpFile.Close()
		}
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	src := io.Reader(&ctxReader{ctx: ctx, r: r})
	if expectedSize >= 0 {
		// Read up to expectedSize+1 bytes so oversized streams fail fast without filling disk.
		src = io.LimitReader(src, expectedSize+1)
	}

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmpFile, hasher), src)
	if err != nil {
		return BlobMeta{}, fmt.Errorf("store: write temp blob %q: %w", key, err)
	}

	if expectedSize >= 0 && written != expectedSize {
		return BlobMeta{}, fmt.Errorf("%w: got %d, want %d", ErrSizeMismatch, written, expectedSize)
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA := sha256FromKey(key); expectedSHA != "" && sum != expectedSHA {
		return BlobMeta{}, fmt.Errorf("%w: got %s, want %s", ErrHashMismatch, sum, expectedSHA)
	}

	if err := tmpFile.Chmod(0o644); err != nil {
		return BlobMeta{}, fmt.Errorf("store: chmod temp blob %q: %w", key, err)
	}
	if err := tmpFile.Sync(); err != nil {
		return BlobMeta{}, fmt.Errorf("store: sync temp blob %q: %w", key, err)
	}
	if err := tmpFile.Close(); err != nil {
		closed = true
		return BlobMeta{}, fmt.Errorf("store: close temp blob %q: %w", key, err)
	}
	closed = true

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return BlobMeta{}, fmt.Errorf("store: create parent dir for %q: %w", key, err)
	}
	if err := s.rename(tmpPath, dstPath); err != nil {
		return BlobMeta{}, fmt.Errorf("store: commit blob %q: %w", key, err)
	}
	committed = true

	return BlobMeta{
		Key:         key,
		Size:        written,
		SHA256:      sum,
		ContentType: defaultContentType,
	}, nil
}

// PutFile verifies localPath's size and SHA-256 and atomically moves it into
// the store. If localPath resides on a different filesystem (EXDEV), it falls
// back to streaming through PutStream and removes localPath on success.
func (s *LocalStore) PutFile(ctx context.Context, key string, localPath string, expectedSize int64) (BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return BlobMeta{}, err
	}

	dstPath, err := s.resolvePath(key)
	if err != nil {
		return BlobMeta{}, err
	}

	size, sum, err := hashAndVerifyLocalFile(ctx, key, localPath, expectedSize)
	if err != nil {
		return BlobMeta{}, err
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return BlobMeta{}, fmt.Errorf("store: create parent dir for %q: %w", key, err)
	}

	if err := s.rename(localPath, dstPath); err != nil {
		if !isCrossDeviceError(err) {
			return BlobMeta{}, fmt.Errorf("store: rename %q to %q: %w", localPath, key, err)
		}

		f, openErr := os.Open(localPath)
		if openErr != nil {
			return BlobMeta{}, fmt.Errorf("store: reopen %q for cross-fs copy: %w", localPath, openErr)
		}
		meta, copyErr := s.PutStream(ctx, key, f, size)
		_ = f.Close()
		if copyErr != nil {
			return BlobMeta{}, copyErr
		}
		_ = os.Remove(localPath)
		return meta, nil
	}

	_ = os.Chmod(dstPath, 0o644)

	return BlobMeta{
		Key:         key,
		Size:        size,
		SHA256:      sum,
		ContentType: defaultContentType,
	}, nil
}

// Stat returns metadata for key or ErrNotFound if it does not exist.
func (s *LocalStore) Stat(ctx context.Context, key string) (BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return BlobMeta{}, err
	}

	fullPath, err := s.resolvePath(key)
	if err != nil {
		return BlobMeta{}, err
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return BlobMeta{}, ErrNotFound
		}
		return BlobMeta{}, fmt.Errorf("store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		return BlobMeta{}, ErrNotFound
	}

	return BlobMeta{
		Key:         key,
		Size:        info.Size(),
		SHA256:      sha256FromKey(key),
		ContentType: defaultContentType,
	}, nil
}

// Delete removes key from the local store. Deleting a nonexistent key is a
// no-op (matching S3 RemoveObject semantics).
func (s *LocalStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	fullPath, err := s.resolvePath(key)
	if err != nil {
		return err
	}

	err = os.Remove(fullPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: delete %q: %w", key, err)
	}
	return nil
}

// HealthCheck verifies that the local store root and temp directory are
// accessible and writable.
func (s *LocalStore) HealthCheck(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	info, err := os.Stat(s.root)
	if err != nil {
		return fmt.Errorf("store: local healthcheck stat root: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("store: local root %q is not a directory", s.root)
	}

	if err := os.MkdirAll(s.tmpDir, 0o755); err != nil {
		return fmt.Errorf("store: local healthcheck ensure tmp dir: %w", err)
	}

	probe, err := os.CreateTemp(s.tmpDir, "health-*")
	if err != nil {
		return fmt.Errorf("store: local healthcheck create probe: %w", err)
	}
	probePath := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(probePath)
		return fmt.Errorf("store: local healthcheck close probe: %w", err)
	}
	if err := os.Remove(probePath); err != nil {
		return fmt.Errorf("store: local healthcheck remove probe: %w", err)
	}
	return nil
}

// ListKeys returns all stored keys matching prefix in sorted lexicographical
// order, excluding internal temporary files under .tmp.
func (s *LocalStore) ListKeys(ctx context.Context, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if strings.ContainsRune(prefix, '\x00') || strings.ContainsRune(prefix, '\\') {
		return nil, fmt.Errorf("store: invalid prefix %q", prefix)
	}

	var keys []string
	err := filepath.WalkDir(s.root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == s.root {
			return nil
		}

		rel, err := filepath.Rel(s.root, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)

		if d.IsDir() {
			if relSlash == localTempDirName {
				return filepath.SkipDir
			}
			return nil
		}

		if prefix == "" || strings.HasPrefix(relSlash, prefix) {
			keys = append(keys, relSlash)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: list keys: %w", err)
	}

	slices.Sort(keys)
	return keys, nil
}

func (s *LocalStore) rename(oldpath, newpath string) error {
	if s.renameFn != nil {
		return s.renameFn(oldpath, newpath)
	}
	return os.Rename(oldpath, newpath)
}

func isCrossDeviceError(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}
