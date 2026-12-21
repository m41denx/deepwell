package pullthrough

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
)

const spoolChunkSize = 64 * 1024

// TransferKey builds the canonical InFlightHub deduplication key for a file transfer.
func TransferKey(kind upstream.RepoKind, repoID, commitSHA, filePath string) string {
	return fmt.Sprintf("%s/%s/%s/%s", kind, repoID, commitSHA, filePath)
}

// TransferConfig configures a single spool-and-tail upstream file transfer.
type TransferConfig struct {
	// OpenStream opens the upstream file download stream from byte 0.
	OpenStream func(ctx context.Context) (upstream.UpstreamStream, error)
	// BlobStore receives the verified spool file on EOF via PutFile.
	BlobStore store.BlobStore
	// ExpectedSize is the expected complete file size in bytes, or < 0 if unknown.
	ExpectedSize int64
	// ExpectedSHA256 is the optional 64-char hex SHA-256 digest (e.g., LFS OID) to verify before commit.
	ExpectedSHA256 string
	// ContinueOnDisconnect keeps the background download running after all attached readers close.
	ContinueOnDisconnect bool
	// OnComplete runs after PutFile succeeds and before the transfer is marked finished.
	OnComplete func(ctx context.Context, meta store.BlobMeta) error
	// OnError is an optional hook invoked if the transfer terminates with an error.
	OnError func(err error)
}

// TransferMeta holds response metadata discovered once the upstream stream opens.
type TransferMeta struct {
	TotalSize   int64
	ETag        string
	ContentType string
}

// InFlightHub coalesces concurrent in-process pull-through file transfers by key.
// Each active Transfer writes upstream bytes to a temporary spool file while any number
// of attached tailReaders stream full or ranged slices concurrently via ReadAt.
type InFlightHub struct {
	spoolDir string

	mu        sync.Mutex
	transfers map[string]*Transfer
	wg        sync.WaitGroup
}

// NewInFlightHub creates an InFlightHub storing temporary spool files in spoolDir.
// If spoolDir is empty, os.TempDir() is used.
func NewInFlightHub(spoolDir string) *InFlightHub {
	dir := strings.TrimSpace(spoolDir)
	if dir == "" {
		dir = os.TempDir()
	}
	return &InFlightHub{
		spoolDir:  dir,
		transfers: make(map[string]*Transfer),
	}
}

// ActiveCount returns the number of currently active in-flight transfers.
func (h *InFlightHub) ActiveCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.transfers)
}

// Wait blocks until all currently running transfer goroutines have exited or ctx is canceled.
func (h *InFlightHub) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// OpenOrStart joins an existing in-flight transfer for key or starts a new one,
// returning an io.ReadCloser streaming bytes [startOffset, endOffset] (inclusive;
// endOffset < 0 means through EOF) along with upstream stream metadata.
func (h *InFlightHub) OpenOrStart(
	ctx context.Context,
	key string,
	cfg TransferConfig,
	startOffset, endOffset int64,
) (io.ReadCloser, TransferMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, TransferMeta{}, err
	}
	if startOffset < 0 {
		return nil, TransferMeta{}, store.ErrInvalidRange
	}
	if endOffset >= 0 && endOffset < startOffset {
		return nil, TransferMeta{}, store.ErrInvalidRange
	}

	h.mu.Lock()
	t, exists := h.transfers[key]
	if exists {
		t.mu.Lock()
		if !t.cleanedUp {
			t.activeReaders++
			t.mu.Unlock()
			h.mu.Unlock()
		} else {
			t.mu.Unlock()
			exists = false
		}
	}

	if !exists {
		if cfg.OpenStream == nil {
			h.mu.Unlock()
			return nil, TransferMeta{}, errors.New("pullthrough: OpenStream callback is required")
		}
		if cfg.BlobStore == nil {
			h.mu.Unlock()
			return nil, TransferMeta{}, errors.New("pullthrough: BlobStore is required")
		}

		newTransfer, err := h.createTransferLocked(ctx, key, cfg)
		if err != nil {
			h.mu.Unlock()
			return nil, TransferMeta{}, err
		}
		t = newTransfer
		h.transfers[key] = t
		h.wg.Add(1)
		h.mu.Unlock()

		go t.run(cfg)
	}

	// Wait until the upstream stream headers have been received (or failed) so the
	// HTTP layer can emit accurate status codes and headers before streaming bytes.
	select {
	case <-t.ready:
	case <-ctx.Done():
		t.releaseReader()
		return nil, TransferMeta{}, ctx.Err()
	}

	t.mu.Lock()
	openErr := t.openErr
	meta := t.meta
	t.mu.Unlock()

	if openErr != nil {
		t.releaseReader()
		return nil, TransferMeta{}, openErr
	}

	// Clamp or validate requested range once the upstream total size is known.
	if meta.TotalSize >= 0 {
		if endOffset >= 0 || startOffset > 0 {
			if meta.TotalSize == 0 || startOffset >= meta.TotalSize {
				t.releaseReader()
				return nil, TransferMeta{}, store.ErrInvalidRange
			}
			if endOffset < 0 || endOffset >= meta.TotalSize {
				endOffset = meta.TotalSize - 1
			}
		}
	}

	reader := &tailReader{
		ctx:       ctx,
		transfer:  t,
		off:       startOffset,
		endOffset: endOffset,
	}
	return reader, meta, nil
}

func (h *InFlightHub) createTransferLocked(ctx context.Context, key string, cfg TransferConfig) (*Transfer, error) {
	if err := os.MkdirAll(h.spoolDir, 0o755); err != nil {
		return nil, fmt.Errorf("pullthrough: create spool dir: %w", err)
	}

	writeFile, err := os.CreateTemp(h.spoolDir, "spool-*")
	if err != nil {
		return nil, fmt.Errorf("pullthrough: create spool file: %w", err)
	}
	spoolPath := writeFile.Name()

	// Keep a dedicated read-only file descriptor open for concurrent ReadAt calls.
	// On POSIX systems, this descriptor stays valid even after LocalStore.PutFile
	// atomically renames spoolPath into the blob directory.
	readFile, err := os.Open(spoolPath)
	if err != nil {
		_ = writeFile.Close()
		_ = os.Remove(spoolPath)
		return nil, fmt.Errorf("pullthrough: open spool read handle: %w", err)
	}

	baseCtx := context.WithoutCancel(ctx)
	var bgCtx context.Context
	var bgCancel context.CancelFunc
	if cfg.ContinueOnDisconnect {
		bgCtx = baseCtx
		bgCancel = func() {}
	} else {
		bgCtx, bgCancel = context.WithCancel(baseCtx)
	}

	return &Transfer{
		hub:                  h,
		key:                  key,
		spoolPath:            spoolPath,
		writeFile:            writeFile,
		readFile:             readFile,
		bgCtx:                bgCtx,
		cancel:               bgCancel,
		continueOnDisconnect: cfg.ContinueOnDisconnect,
		ready:                make(chan struct{}),
		notify:               make(chan struct{}),
		activeReaders:        1, // caller that initiated the transfer
	}, nil
}

func (h *InFlightHub) removeTransfer(key string, t *Transfer) {
	h.mu.Lock()
	if h.transfers[key] == t {
		delete(h.transfers, key)
	}
	h.mu.Unlock()
}

// Transfer manages a single upstream download writing into a temporary spool file
// and broadcasting write progress to all attached tailReaders.
type Transfer struct {
	hub                  *InFlightHub
	key                  string
	spoolPath            string
	writeFile            *os.File
	readFile             *os.File
	bgCtx                context.Context
	cancel               context.CancelFunc
	continueOnDisconnect bool

	ready chan struct{}

	mu            sync.Mutex
	openErr       error
	meta          TransferMeta
	written       int64
	done          bool
	err           error
	blobMeta      store.BlobMeta
	notify        chan struct{}
	activeReaders int
	cleanedUp     bool
}

// Key returns the transfer's deduplication key.
func (t *Transfer) Key() string {
	return t.key
}

// Meta returns the upstream stream metadata captured once the stream opened.
func (t *Transfer) Meta() TransferMeta {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.meta
}

// Written returns the number of bytes written to the spool file so far.
func (t *Transfer) Written() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.written
}

// Done reports whether the transfer has finished and any terminal error.
func (t *Transfer) Done() (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.done, t.err
}

func (t *Transfer) run(cfg TransferConfig) {
	defer t.hub.wg.Done()
	defer t.cancel()

	writeClosed := false
	closeWrite := func() error {
		if writeClosed {
			return nil
		}
		writeClosed = true
		return t.writeFile.Close()
	}
	defer func() {
		_ = closeWrite()
	}()

	us, err := cfg.OpenStream(t.bgCtx)
	if err != nil {
		t.mu.Lock()
		t.openErr = err
		close(t.ready)
		t.mu.Unlock()

		if cfg.OnError != nil {
			cfg.OnError(err)
		}
		t.finish(err, store.BlobMeta{})
		return
	}
	defer func() {
		if us.Body != nil {
			_ = us.Body.Close()
		}
	}()

	totalSize := cfg.ExpectedSize
	if us.TotalSize >= 0 {
		totalSize = us.TotalSize
	} else if totalSize < 0 && us.Size >= 0 {
		totalSize = us.Size
	}

	t.mu.Lock()
	t.meta = TransferMeta{
		TotalSize:   totalSize,
		ETag:        strings.Trim(strings.TrimSpace(us.ETag), `"`),
		ContentType: us.ContentType,
	}
	close(t.ready)
	t.mu.Unlock()

	hasher := sha256.New()
	buf := make([]byte, spoolChunkSize)
	var written int64

	for {
		n, readErr := us.Body.Read(buf)
		if n > 0 {
			if cfg.ExpectedSize >= 0 && written+int64(n) > cfg.ExpectedSize {
				sizeErr := fmt.Errorf("%w: upstream exceeded expected size %d", store.ErrSizeMismatch, cfg.ExpectedSize)
				if cfg.OnError != nil {
					cfg.OnError(sizeErr)
				}
				t.finish(sizeErr, store.BlobMeta{})
				return
			}

			if err := writeAll(t.writeFile, buf[:n]); err != nil {
				writeErr := fmt.Errorf("pullthrough: write spool: %w", err)
				if cfg.OnError != nil {
					cfg.OnError(writeErr)
				}
				t.finish(writeErr, store.BlobMeta{})
				return
			}
			_, _ = hasher.Write(buf[:n])
			written += int64(n)

			t.mu.Lock()
			t.written = written
			close(t.notify)
			t.notify = make(chan struct{})
			t.mu.Unlock()
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if cfg.OnError != nil {
				cfg.OnError(readErr)
			}
			t.finish(readErr, store.BlobMeta{})
			return
		}
	}

	if cfg.ExpectedSize >= 0 && written != cfg.ExpectedSize {
		sizeErr := fmt.Errorf("%w: got %d, want %d", store.ErrSizeMismatch, written, cfg.ExpectedSize)
		if cfg.OnError != nil {
			cfg.OnError(sizeErr)
		}
		t.finish(sizeErr, store.BlobMeta{})
		return
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	expectedSHA := strings.ToLower(strings.TrimSpace(cfg.ExpectedSHA256))
	if expectedSHA != "" && sum != expectedSHA {
		hashErr := fmt.Errorf("%w: got %s, want %s", store.ErrHashMismatch, sum, expectedSHA)
		if cfg.OnError != nil {
			cfg.OnError(hashErr)
		}
		t.finish(hashErr, store.BlobMeta{})
		return
	}

	if err := t.writeFile.Sync(); err != nil {
		syncErr := fmt.Errorf("pullthrough: sync spool: %w", err)
		if cfg.OnError != nil {
			cfg.OnError(syncErr)
		}
		t.finish(syncErr, store.BlobMeta{})
		return
	}
	if err := closeWrite(); err != nil {
		closeErr := fmt.Errorf("pullthrough: close spool writer: %w", err)
		if cfg.OnError != nil {
			cfg.OnError(closeErr)
		}
		t.finish(closeErr, store.BlobMeta{})
		return
	}

	blobKey := store.KeyForSHA256(sum)
	blobMeta, err := cfg.BlobStore.PutFile(t.bgCtx, blobKey, t.spoolPath, written)
	if err != nil {
		if cfg.OnError != nil {
			cfg.OnError(err)
		}
		t.finish(err, store.BlobMeta{})
		return
	}
	if blobMeta.ContentType == "" || blobMeta.ContentType == "application/octet-stream" {
		if ct := t.Meta().ContentType; ct != "" {
			blobMeta.ContentType = ct
		}
	}

	if cfg.OnComplete != nil {
		if err := cfg.OnComplete(t.bgCtx, blobMeta); err != nil {
			if cfg.OnError != nil {
				cfg.OnError(err)
			}
			t.finish(err, store.BlobMeta{})
			return
		}
	}

	t.finish(nil, blobMeta)
}

func (t *Transfer) finish(err error, blobMeta store.BlobMeta) {
	// Remove from the hub before marking done/cleaning up so no new reader can
	// attach to a cleaned-up transfer, while preserving strict lock ordering
	// (hub.mu is never acquired while holding t.mu).
	t.hub.removeTransfer(t.key, t)

	var needCleanup bool
	t.mu.Lock()
	t.done = true
	t.err = err
	t.blobMeta = blobMeta
	close(t.notify)
	if t.activeReaders == 0 && !t.cleanedUp {
		t.cleanedUp = true
		needCleanup = true
	}
	t.mu.Unlock()

	if needCleanup {
		t.cleanupFiles()
	}
}

func (t *Transfer) releaseReader() {
	var needCleanup bool
	var cancelFn context.CancelFunc

	t.mu.Lock()
	if t.activeReaders > 0 {
		t.activeReaders--
	}
	if t.activeReaders == 0 {
		if !t.continueOnDisconnect && !t.done {
			cancelFn = t.cancel
		}
		if t.done && !t.cleanedUp {
			t.cleanedUp = true
			needCleanup = true
		}
	}
	t.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if needCleanup {
		t.cleanupFiles()
	}
}

func (t *Transfer) cleanupFiles() {
	if t.readFile != nil {
		_ = t.readFile.Close()
	}
	if t.spoolPath != "" {
		// Ignore os.ErrNotExist because LocalStore.PutFile atomically renames spoolPath.
		_ = os.Remove(t.spoolPath)
	}
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

// tailReader implements io.ReadCloser backed by Transfer.readFile.ReadAt,
// streaming [startOffset, endOffset] live as bytes land in the spool file.
type tailReader struct {
	ctx       context.Context
	transfer  *Transfer
	off       int64
	endOffset int64 // inclusive; -1 means read until EOF

	mu     sync.Mutex
	closed bool
}

func (r *tailReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return 0, io.ErrClosedPipe
	}
	if len(p) == 0 {
		return 0, nil
	}
	if r.endOffset >= 0 && r.off > r.endOffset {
		return 0, io.EOF
	}

	for {
		r.transfer.mu.Lock()
		written := r.transfer.written
		done := r.transfer.done
		tErr := r.transfer.err
		notify := r.transfer.notify
		r.transfer.mu.Unlock()

		if r.off < written {
			avail := written - r.off
			if r.endOffset >= 0 {
				rem := r.endOffset - r.off + 1
				if rem <= 0 {
					return 0, io.EOF
				}
				if avail > rem {
					avail = rem
				}
			}

			toRead := len(p)
			if int64(toRead) > avail {
				toRead = int(avail)
			}

			n, err := r.transfer.readFile.ReadAt(p[:toRead], r.off)
			if n > 0 {
				r.off += int64(n)
				if err != nil && !errors.Is(err, io.EOF) {
					return n, err
				}
				return n, nil
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return 0, err
			}
			continue
		}

		if done {
			if tErr != nil {
				return 0, tErr
			}
			return 0, io.EOF
		}

		select {
		case <-notify:
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		}
	}
}

func (r *tailReader) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	r.mu.Unlock()

	r.transfer.releaseReader()
	return nil
}
