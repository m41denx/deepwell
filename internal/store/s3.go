package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/m41den/deepwell/internal/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Store implements BlobStore over an S3-compatible object store using
// github.com/minio/minio-go/v7.
type S3Store struct {
	client *minio.Client
	bucket string
}

var _ BlobStore = (*S3Store)(nil)

// NewS3 initializes an S3Store from cfg.
func NewS3(cfg config.StorageConfig) (*S3Store, error) {
	endpoint, useSSL := normalizeS3Endpoint(cfg.S3Endpoint, cfg.S3UseSSL)
	if endpoint == "" {
		return nil, errors.New("store: s3 endpoint must not be empty")
	}
	bucket := strings.TrimSpace(cfg.S3Bucket)
	if bucket == "" {
		return nil, errors.New("store: s3 bucket must not be empty")
	}

	var creds *credentials.Credentials
	if cfg.S3AccessKey != "" || cfg.S3SecretKey != "" {
		creds = credentials.NewStaticV4(cfg.S3AccessKey, cfg.S3SecretKey, "")
	} else {
		creds = credentials.NewChainCredentials([]credentials.Provider{
			&credentials.EnvAWS{},
			&credentials.EnvMinio{},
			&credentials.IAM{},
		})
	}

	client, err := minio.New(endpoint, &minio.Options{
		Creds:  creds,
		Secure: useSSL,
		Region: strings.TrimSpace(cfg.S3Region),
	})
	if err != nil {
		return nil, fmt.Errorf("store: init s3 client: %w", err)
	}

	return &S3Store{
		client: client,
		bucket: bucket,
	}, nil
}

func normalizeS3Endpoint(raw string, useSSL bool) (string, bool) {
	ep := strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(strings.ToLower(ep), "https://"):
		ep = ep[len("https://"):]
		useSSL = true
	case strings.HasPrefix(strings.ToLower(ep), "http://"):
		ep = ep[len("http://"):]
		useSSL = false
	}
	ep = strings.TrimRight(ep, "/")
	return ep, useSSL
}

// Open opens an object from S3 for reading. If rng is non-nil, the range is
// validated against the full object size and applied via SetRange while
// BlobMeta.Size reports the full object size.
func (s *S3Store) Open(ctx context.Context, key string, rng *ByteRange) (io.ReadCloser, BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, BlobMeta{}, err
	}

	validKey, err := validateKey(key)
	if err != nil {
		return nil, BlobMeta{}, err
	}

	if rng != nil {
		meta, err := s.Stat(ctx, validKey)
		if err != nil {
			return nil, BlobMeta{}, err
		}

		start, end, err := resolveRange(rng, meta.Size)
		if err != nil {
			return nil, BlobMeta{}, err
		}

		var opts minio.GetObjectOptions
		if err := opts.SetRange(start, end); err != nil {
			return nil, BlobMeta{}, fmt.Errorf("%w: %v", ErrInvalidRange, err)
		}

		obj, err := s.client.GetObject(ctx, s.bucket, validKey, opts)
		if err != nil {
			return nil, BlobMeta{}, mapS3Error(err)
		}
		if _, err := obj.Stat(); err != nil {
			_ = obj.Close()
			return nil, BlobMeta{}, mapS3Error(err)
		}
		return obj, meta, nil
	}

	obj, err := s.client.GetObject(ctx, s.bucket, validKey, minio.GetObjectOptions{})
	if err != nil {
		return nil, BlobMeta{}, mapS3Error(err)
	}

	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		return nil, BlobMeta{}, mapS3Error(err)
	}

	return obj, metaFromObjectInfo(validKey, info), nil
}

// PutStream uploads r to S3 via PutObject (streaming multipart when size is
// unknown or >= 16 MiB), computing SHA-256 and verifying expectedSize when >= 0.
func (s *S3Store) PutStream(ctx context.Context, key string, r io.Reader, expectedSize int64) (BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return BlobMeta{}, err
	}
	if r == nil {
		return BlobMeta{}, errors.New("store: reader must not be nil")
	}

	validKey, err := validateKey(key)
	if err != nil {
		return BlobMeta{}, err
	}

	hr := &hashCountReader{
		r: r,
		h: sha256.New(),
	}

	uploadSize := int64(-1)
	if expectedSize >= 0 {
		uploadSize = expectedSize
	}

	info, err := s.client.PutObject(ctx, s.bucket, validKey, hr, uploadSize, minio.PutObjectOptions{
		ContentType: defaultContentType,
	})
	if err != nil {
		if expectedSize >= 0 && hr.n != expectedSize && ctx.Err() == nil && isShortReadError(err) {
			return BlobMeta{}, fmt.Errorf("%w: got %d, want %d", ErrSizeMismatch, hr.n, expectedSize)
		}
		return BlobMeta{}, fmt.Errorf("store: s3 put stream %q: %w", validKey, err)
	}

	if expectedSize >= 0 {
		if hr.n != expectedSize || info.Size != expectedSize {
			s.bestEffortRemove(validKey)
			return BlobMeta{}, fmt.Errorf("%w: got %d, want %d", ErrSizeMismatch, hr.n, expectedSize)
		}
		// Ensure the underlying reader did not have unconsumed trailing bytes.
		var extra [1]byte
		n, readErr := r.Read(extra[:])
		if n > 0 {
			s.bestEffortRemove(validKey)
			return BlobMeta{}, fmt.Errorf("%w: stream exceeded expected size %d", ErrSizeMismatch, expectedSize)
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			s.bestEffortRemove(validKey)
			return BlobMeta{}, fmt.Errorf("store: verify stream EOF for %q: %w", validKey, readErr)
		}
	}

	sum := hex.EncodeToString(hr.h.Sum(nil))
	if expectedSHA := sha256FromKey(validKey); expectedSHA != "" && sum != expectedSHA {
		s.bestEffortRemove(validKey)
		return BlobMeta{}, fmt.Errorf("%w: got %s, want %s", ErrHashMismatch, sum, expectedSHA)
	}

	return BlobMeta{
		Key:         validKey,
		Size:        hr.n,
		SHA256:      sum,
		ContentType: defaultContentType,
	}, nil
}

// PutFile verifies localPath's size and SHA-256 and uploads it to S3 using
// FPutObject.
func (s *S3Store) PutFile(ctx context.Context, key string, localPath string, expectedSize int64) (BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return BlobMeta{}, err
	}

	validKey, err := validateKey(key)
	if err != nil {
		return BlobMeta{}, err
	}

	size, sum, err := hashAndVerifyLocalFile(ctx, validKey, localPath, expectedSize)
	if err != nil {
		return BlobMeta{}, err
	}

	info, err := s.client.FPutObject(ctx, s.bucket, validKey, localPath, minio.PutObjectOptions{
		ContentType: defaultContentType,
		UserMetadata: map[string]string{
			"sha256": sum,
		},
	})
	if err != nil {
		return BlobMeta{}, fmt.Errorf("store: s3 fput %q: %w", validKey, err)
	}
	if expectedSize >= 0 && info.Size != expectedSize {
		s.bestEffortRemove(validKey)
		return BlobMeta{}, fmt.Errorf("%w: got %d, want %d", ErrSizeMismatch, info.Size, expectedSize)
	}

	return BlobMeta{
		Key:         validKey,
		Size:        size,
		SHA256:      sum,
		ContentType: defaultContentType,
	}, nil
}

// Stat retrieves object metadata from S3, mapping missing objects to ErrNotFound.
func (s *S3Store) Stat(ctx context.Context, key string) (BlobMeta, error) {
	if err := ctx.Err(); err != nil {
		return BlobMeta{}, err
	}

	validKey, err := validateKey(key)
	if err != nil {
		return BlobMeta{}, err
	}

	info, err := s.client.StatObject(ctx, s.bucket, validKey, minio.StatObjectOptions{})
	if err != nil {
		return BlobMeta{}, mapS3Error(err)
	}
	return metaFromObjectInfo(validKey, info), nil
}

// Delete removes key from S3. Deleting a nonexistent key succeeds.
func (s *S3Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	validKey, err := validateKey(key)
	if err != nil {
		return err
	}

	err = s.client.RemoveObject(ctx, s.bucket, validKey, minio.RemoveObjectOptions{})
	if err != nil {
		if errors.Is(mapS3Error(err), ErrNotFound) {
			return nil
		}
		return fmt.Errorf("store: s3 delete %q: %w", validKey, err)
	}
	return nil
}

// HealthCheck verifies that the configured S3 bucket exists and is reachable.
func (s *S3Store) HealthCheck(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("store: s3 healthcheck: %w", err)
	}
	if !exists {
		return fmt.Errorf("store: s3 bucket %q does not exist", s.bucket)
	}
	return nil
}

// ListKeys returns all object keys in the bucket matching prefix in sorted
// lexicographical order.
func (s *S3Store) ListKeys(ctx context.Context, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	listCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		keys    []string
		listErr error
	)

	ch := s.client.ListObjects(listCtx, s.bucket, minio.ListObjectsOptions{
		Prefix:    prefix,
		Recursive: true,
	})
	// Drain channel completely even on error/cancellation to avoid goroutine leaks.
	for obj := range ch {
		if obj.Err != nil {
			if listErr == nil {
				listErr = obj.Err
				cancel()
			}
			continue
		}
		if listErr == nil {
			keys = append(keys, obj.Key)
		}
	}
	if listErr != nil {
		return nil, fmt.Errorf("store: s3 list keys: %w", listErr)
	}

	slices.Sort(keys)
	return keys, nil
}

func (s *S3Store) bestEffortRemove(key string) {
	_ = s.client.RemoveObject(context.Background(), s.bucket, key, minio.RemoveObjectOptions{})
}

type hashCountReader struct {
	r io.Reader
	h hash.Hash
	n int64
}

func (hc *hashCountReader) Read(p []byte) (int, error) {
	n, err := hc.r.Read(p)
	if n > 0 {
		hc.n += int64(n)
		_, _ = hc.h.Write(p[:n])
	}
	return n, err
}

func metaFromObjectInfo(key string, info minio.ObjectInfo) BlobMeta {
	sha := sha256FromKey(key)
	if sha == "" {
		for k, v := range info.UserMetadata {
			if strings.EqualFold(k, "sha256") || strings.EqualFold(k, "x-amz-meta-sha256") {
				sha = strings.ToLower(strings.TrimSpace(v))
				break
			}
		}
	}
	ct := info.ContentType
	if ct == "" {
		ct = defaultContentType
	}
	return BlobMeta{
		Key:         key,
		Size:        info.Size,
		SHA256:      sha,
		ContentType: ct,
	}
}

func mapS3Error(err error) error {
	if err == nil {
		return nil
	}
	resp := minio.ToErrorResponse(err)
	switch {
	case resp.StatusCode == http.StatusNotFound,
		resp.Code == "NoSuchKey",
		resp.Code == "NotFound":
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable,
		resp.Code == "InvalidRange":
		return fmt.Errorf("%w: %w", ErrInvalidRange, err)
	default:
		return err
	}
}

func isShortReadError(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unexpected eof") || strings.Contains(msg, "short read")
}
