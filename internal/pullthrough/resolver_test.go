package pullthrough

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/m41den/deepwell/internal/auth"
	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
)

// --- Fake Upstream Client for deterministic pull-through testing ---

type fakeUpstream struct {
	mu sync.Mutex

	repoInfoFn    func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error)
	listTreeFn    func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error)
	fetchReadmeFn func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (string, error)
	openFileFn    func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error)

	repoInfoHits atomic.Int32
	listTreeHits atomic.Int32
	openFileHits atomic.Int32
}

var _ upstream.UpstreamClient = (*fakeUpstream)(nil)

func (f *fakeUpstream) Search(context.Context, upstream.SearchQuery) ([]upstream.RemoteRepo, error) {
	return nil, nil
}

func (f *fakeUpstream) RepoInfo(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
	f.repoInfoHits.Add(1)
	f.mu.Lock()
	fn := f.repoInfoFn
	f.mu.Unlock()
	if fn == nil {
		return upstream.RemoteRepoInfo{}, upstream.ErrNotFound
	}
	return fn(ctx, kind, repoID, revision)
}

func (f *fakeUpstream) ListTree(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
	f.listTreeHits.Add(1)
	f.mu.Lock()
	fn := f.listTreeFn
	f.mu.Unlock()
	if fn == nil {
		return nil, upstream.ErrNotFound
	}
	return fn(ctx, kind, repoID, revision)
}

func (f *fakeUpstream) FetchReadme(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (string, error) {
	f.mu.Lock()
	fn := f.fetchReadmeFn
	f.mu.Unlock()
	if fn == nil {
		return "", upstream.ErrNotFound
	}
	return fn(ctx, kind, repoID, revision)
}

func (f *fakeUpstream) OpenFile(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
	f.openFileHits.Add(1)
	f.mu.Lock()
	fn := f.openFileFn
	f.mu.Unlock()
	if fn == nil {
		return upstream.UpstreamStream{}, upstream.ErrNotFound
	}
	return fn(ctx, kind, repoID, revision, path, rangeStart, rangeEnd)
}

func (f *fakeUpstream) TestConnection(context.Context) (string, error) {
	return "tester", nil
}

// --- Test Harness ---

type testEnv struct {
	db       *db.Database
	store    *store.LocalStore
	upstream *fakeUpstream
	events   *events.Hub
	spoolDir string
	now      time.Time
	nowMu    sync.Mutex
	resolver *Resolver
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	tmpDir := t.TempDir()

	database, err := db.Open(filepath.Join(tmpDir, "deepwell.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	blobStore, err := store.NewLocal(filepath.Join(tmpDir, "blobs"))
	if err != nil {
		t.Fatalf("store.NewLocal: %v", err)
	}

	spoolDir := filepath.Join(tmpDir, "spool")
	up := &fakeUpstream{}
	ev := events.NewHub()

	env := &testEnv{
		db:       database,
		store:    blobStore,
		upstream: up,
		events:   ev,
		spoolDir: spoolDir,
		now:      time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	}

	env.resolver = NewResolver(Options{
		DB:         database,
		Store:      blobStore,
		Upstream:   up,
		Classifier: classifier.New(),
		Events:     ev,
		SpoolDir:   spoolDir,
		Now: func() time.Time {
			env.nowMu.Lock()
			defer env.nowMu.Unlock()
			return env.now
		},
	})
	return env
}

func (e *testEnv) advanceTime(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func (e *testEnv) updateSettings(t *testing.T, update db.RuntimeSettingsUpdate) {
	t.Helper()
	if _, err := e.db.SaveRuntimeSettings(context.Background(), nil, update); err != nil {
		t.Fatalf("SaveRuntimeSettings: %v", err)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func boolPtr(b bool) *bool        { return &b }
func intPtr(i int) *int           { return &i }
func int64Ptr(i int64) *int64     { return &i }
func strSlicePtr(s []string) *[]string { return &s }

func authedPrincipal() auth.Principal {
	return auth.Principal{
		UserID:      1,
		Username:    "admin",
		Role:        db.RoleAdmin,
		IsAnonymous: false,
		ViaToken:    true,
		TokenScope:  db.TokenScopeRead,
	}
}

func anonPrincipal() auth.Principal {
	return auth.Principal{IsAnonymous: true}
}

// gatedChunkReader streams fixed chunks on demand so tests can deterministically
// coordinate concurrent readers, mid-stream disconnects, and ranged early-EOF.
type gatedChunkReader struct {
	ctx      context.Context
	chunks   [][]byte
	gate     <-chan struct{} // each chunk waits for a send/close on gate if non-nil (after chunk 0)
	onChunk  func(idx int)
	idx      int
	offset   int
	canceled atomic.Bool
}

func (g *gatedChunkReader) Read(p []byte) (int, error) {
	if g.ctx != nil {
		select {
		case <-g.ctx.Done():
			g.canceled.Store(true)
			return 0, g.ctx.Err()
		default:
		}
	}
	if g.idx >= len(g.chunks) {
		return 0, io.EOF
	}
	if g.offset == 0 && g.idx > 0 && g.gate != nil {
		select {
		case <-g.gate:
		case <-g.ctx.Done():
			g.canceled.Store(true)
			return 0, g.ctx.Err()
		}
	}

	cur := g.chunks[g.idx]
	n := copy(p, cur[g.offset:])
	g.offset += n
	if g.offset >= len(cur) {
		finishedIdx := g.idx
		g.idx++
		g.offset = 0
		if g.onChunk != nil {
			g.onChunk(finishedIdx)
		}
	}
	return n, nil
}

func (g *gatedChunkReader) Close() error { return nil }

// --- Tests ---

func TestResolveRepo_LocalHit_CuratedRefsAndPinnedSHA(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	commitMain := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	commitParquet := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	content := []byte("hello local curated model")
	digest := sha256Hex(content)
	key := store.KeyForSHA256(digest)

	if _, err := env.store.PutStream(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("PutStream: %v", err)
	}

	repo := db.Repository{
		Kind:            db.RepoKindModel,
		RepoID:          "org/curated-model",
		DefaultRevision: "main",
		Origin:          db.RepoOriginCurated,
		Status:          db.RepoStatusSynced,
		UpstreamSHA:     commitMain,
		LocalSHA:        commitMain,
	}
	if err := env.db.Create(&repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}
	blob := db.Blob{SHA256: digest, StorageKey: key, Size: int64(len(content)), ContentType: "application/octet-stream", RefCount: 1}
	if err := env.db.Create(&blob).Error; err != nil {
		t.Fatalf("create blob: %v", err)
	}
	snapMain := db.Snapshot{RepositoryID: repo.ID, CommitSHA: commitMain, RawInfoJSON: `{"id":"org/curated-model"}`}
	snapParquet := db.Snapshot{RepositoryID: repo.ID, CommitSHA: commitParquet, RawInfoJSON: `{"id":"org/curated-model"}`}
	if err := env.db.Create(&snapMain).Error; err != nil {
		t.Fatalf("create snapMain: %v", err)
	}
	if err := env.db.Create(&snapParquet).Error; err != nil {
		t.Fatalf("create snapParquet: %v", err)
	}
	if err := env.db.Create(&db.RepoRef{RepositoryID: repo.ID, RefName: "main", SnapshotID: snapMain.ID}).Error; err != nil {
		t.Fatalf("create ref main: %v", err)
	}
	if err := env.db.Create(&db.RepoRef{RepositoryID: repo.ID, RefName: "refs/convert/parquet", SnapshotID: snapParquet.ID}).Error; err != nil {
		t.Fatalf("create ref parquet: %v", err)
	}
	if err := env.db.Create(&db.FileEntry{
		SnapshotID: snapMain.ID,
		Path:       "weights.gguf",
		Size:       int64(len(content)),
		OID:        digest,
		LFS:        true,
		BlobSHA256: &digest,
		State:      db.FileStatePresent,
	}).Error; err != nil {
		t.Fatalf("create entry: %v", err)
	}

	// Default revision -> main, anonymous allowed by default.
	res, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "org/curated-model", "", anonPrincipal())
	if err != nil {
		t.Fatalf("ResolveRepo default rev: %v", err)
	}
	if res.Snapshot.CommitSHA != commitMain || len(res.Files) != 1 || res.PullThroughAllowed {
		t.Fatalf("unexpected resolved repo: sha=%s files=%d pt=%v", res.Snapshot.CommitSHA, len(res.Files), res.PullThroughAllowed)
	}

	// Named special ref refs/convert/parquet.
	resParquet, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "org/curated-model", "refs/convert/parquet", anonPrincipal())
	if err != nil {
		t.Fatalf("ResolveRepo parquet ref: %v", err)
	}
	if resParquet.Snapshot.CommitSHA != commitParquet {
		t.Fatalf("got sha %s, want %s", resParquet.Snapshot.CommitSHA, commitParquet)
	}

	// Exact 40-hex commit SHA resolves air-gapped.
	resSHA, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "org/curated-model", commitMain, anonPrincipal())
	if err != nil {
		t.Fatalf("ResolveRepo by commit SHA: %v", err)
	}
	if resSHA.Snapshot.ID != snapMain.ID {
		t.Fatalf("got snapshot %d, want %d", resSHA.Snapshot.ID, snapMain.ID)
	}

	// ListRefs returns both refs sorted.
	refs, err := env.resolver.ListRefs(ctx, upstream.KindModel, "org/curated-model", anonPrincipal())
	if err != nil {
		t.Fatalf("ListRefs: %v", err)
	}
	if len(refs) != 2 || refs[0].RefName != "main" || refs[1].RefName != "refs/convert/parquet" {
		t.Fatalf("unexpected refs: %+v", refs)
	}

	// Disabling anonymous HF read blocks anonymous callers, permits authenticated callers.
	env.updateSettings(t, db.RuntimeSettingsUpdate{AllowAnonymousHFRead: boolPtr(false)})
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "org/curated-model", "main", anonPrincipal()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for anon when allow_anonymous_hf_read=false, got %v", err)
	}
	if _, err := env.resolver.ListRefs(ctx, upstream.KindModel, "org/curated-model", anonPrincipal()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized on ListRefs for anon, got %v", err)
	}
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "org/curated-model", "main", authedPrincipal()); err != nil {
		t.Fatalf("expected authed caller to succeed, got %v", err)
	}

	if env.upstream.repoInfoHits.Load() != 0 {
		t.Fatalf("expected zero upstream hits for curated local hits, got %d", env.upstream.repoInfoHits.Load())
	}
}

func TestResolveRepo_Phase1Miss_AllowlistAuthAndCoalescing(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	commitSHA := "1111111111111111111111111111111111111111"
	ggufSHA := sha256Hex([]byte("fake-gguf-payload"))

	gate := make(chan struct{})
	env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
		<-gate
		return upstream.RemoteRepoInfo{
			ID:          repoID,
			Kind:        kind,
			SHA:         commitSHA,
			PipelineTag: "text-generation",
			Tags:        []string{"gguf"},
			RawJSON:     []byte(`{"id":"unsloth/Qwen3-GGUF","sha":"` + commitSHA + `"}`),
		}, nil
	}
	env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
		return []upstream.RemoteFile{
			{Path: "README.md", Type: "file", Size: 12, OID: "gitoid1"},
			{Path: "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf", Type: "file", Size: 17, OID: "gitoid2", LFS: true, LFSSHA256: ggufSHA, LFSSize: 17},
			{Path: "engram/Qwen3-engram-Q8_0.gguf_file", Type: "file", Size: 32, OID: "gitoid3", LFS: true, LFSSHA256: sha256Hex([]byte("engram")), LFSSize: 32},
		}, nil
	}
	env.upstream.fetchReadmeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (string, error) {
		return "# Qwen3 GGUF", nil
	}

	// 1. Pull-through disabled -> ErrNotFound.
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "unsloth/Qwen3-GGUF", "main", authedPrincipal()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound when pull-through disabled, got %v", err)
	}

	// 2. Pull-through enabled with restrictive allowlist -> non-matching repo returns ErrNotFound.
	env.updateSettings(t, db.RuntimeSettingsUpdate{
		PullThroughEnabled:   boolPtr(true),
		PullThroughAllowlist: strSlicePtr([]string{"unsloth/*"}),
	})
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "other/Model", "main", authedPrincipal()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for non-allowlisted repo, got %v", err)
	}

	// 3. Allowlisted repo + anonymous caller when allow_anonymous_pull_through=false -> ErrUnauthorized.
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "unsloth/Qwen3-GGUF", "main", anonPrincipal()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for anonymous pull-through miss, got %v", err)
	}

	// 4. Concurrent authenticated Phase-1 misses coalesce into ONE upstream RepoInfo call.
	var wg sync.WaitGroup
	results := make([]*ResolvedRepo, 3)
	errs := make([]error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = env.resolver.ResolveRepo(ctx, upstream.KindModel, "unsloth/Qwen3-GGUF", "main", authedPrincipal())
		}(i)
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()

	for i := 0; i < 3; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d failed: %v", i, errs[i])
		}
		if results[i].Repo.Origin != db.RepoOriginPullThrough {
			t.Fatalf("caller %d origin = %s, want pull_through", i, results[i].Repo.Origin)
		}
		if !results[i].PullThroughAllowed {
			t.Fatalf("caller %d expected PullThroughAllowed=true", i)
		}
		if len(results[i].Files) != 3 {
			t.Fatalf("caller %d files = %d, want 3", i, len(results[i].Files))
		}
	}

	if hits := env.upstream.repoInfoHits.Load(); hits != 1 {
		t.Fatalf("expected singleflight coalescing to produce 1 RepoInfo hit, got %d", hits)
	}

	// Verify classification + remote state + LFS SHA-256 stored in OID.
	byPath := make(map[string]db.FileEntry)
	for _, f := range results[0].Files {
		byPath[f.Path] = f
		if f.State != db.FileStateRemote {
			t.Fatalf("file %s state = %s, want remote", f.Path, f.State)
		}
	}
	if byPath["UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf"].Category != string(classifier.CategoryGGUFWeight) {
		t.Fatalf("expected gguf_weight category, got %s", byPath["UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf"].Category)
	}
	if byPath["UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf"].OID != ggufSHA {
		t.Fatalf("expected LFS SHA256 %s in OID, got %s", ggufSHA, byPath["UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf"].OID)
	}
	if byPath["engram/Qwen3-engram-Q8_0.gguf_file"].Category != string(classifier.CategoryGGUFEngram) {
		t.Fatalf("expected gguf_engram category, got %s", byPath["engram/Qwen3-engram-Q8_0.gguf_file"].Category)
	}
}

func TestResolveRepo_AnonymousBlockedOnGatedAndPrivate(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	env.updateSettings(t, db.RuntimeSettingsUpdate{
		PullThroughEnabled:        boolPtr(true),
		PullThroughAllowlist:      strSlicePtr([]string{"*"}),
		AllowAnonymousPullThrough: boolPtr(true),
	})

	commitSHA := "2222222222222222222222222222222222222222"
	payload := []byte("secret-gated-weights")
	payloadSHA := sha256Hex(payload)

	env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
		if repoID == "meta-llama/Private" {
			return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA, Private: true}, nil
		}
		return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA, Gated: true, RawJSON: []byte(`{"id":"meta-llama/Llama-Gated","gated":"auto"}`)}, nil
	}
	env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
		return []upstream.RemoteFile{
			{Path: "model.gguf", Type: "file", Size: int64(len(payload)), OID: "g1", LFS: true, LFSSHA256: payloadSHA, LFSSize: int64(len(payload))},
		}, nil
	}
	env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
		return upstream.UpstreamStream{
			Body:       io.NopCloser(bytes.NewReader(payload)),
			Size:       int64(len(payload)),
			TotalSize:  int64(len(payload)),
			StatusCode: 200,
		}, nil
	}

	// Anonymous blocked on gated repo (Phase 1) and no repository row persisted.
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "meta-llama/Llama-Gated", "main", anonPrincipal()); !errors.Is(err, ErrGated) {
		t.Fatalf("expected ErrGated for anonymous caller on gated repo, got %v", err)
	}
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "meta-llama/Private", "main", anonPrincipal()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for anonymous caller on private repo, got %v", err)
	}

	var count int64
	env.db.Model(&db.Repository{}).Count(&count)
	if count != 0 {
		t.Fatalf("expected 0 repos created after anonymous gated/private rejection, got %d", count)
	}

	// Authenticated caller succeeds in Phase 1.
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "meta-llama/Llama-Gated", "main", authedPrincipal()); err != nil {
		t.Fatalf("expected authenticated caller to resolve gated repo, got %v", err)
	}

	// Anonymous caller still blocked from triggering Phase-2 pull-through GET on that gated repo.
	if _, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind:      upstream.KindModel,
		RepoID:    "meta-llama/Llama-Gated",
		Revision:  "main",
		Path:      "model.gguf",
		Principal: anonPrincipal(),
	}); !errors.Is(err, ErrGated) {
		t.Fatalf("expected ErrGated for anonymous Phase-2 GET on gated repo, got %v", err)
	}
}

func TestResolveRepo_TTLRevalidation_AdvanceAndOffline404Fallback(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	env.updateSettings(t, db.RuntimeSettingsUpdate{
		PullThroughEnabled:            boolPtr(true),
		PullThroughAllowlist:          strSlicePtr([]string{"bartowski/*"}),
		AllowAnonymousPullThrough:     boolPtr(true),
		PullThroughMetadataTTLSeconds: intPtr(60),
	})

	shaV1 := "3333333333333333333333333333333333333333"
	shaV2 := "4444444444444444444444444444444444444444"
	unchangedBytes := []byte("unchanged-config-json")
	unchangedSHA := sha256Hex(unchangedBytes)
	newFileBytes := []byte("new-model-v2")
	newFileSHA := sha256Hex(newFileBytes)

	var currentUpstreamSHA atomic.Value
	currentUpstreamSHA.Store(shaV1)
	var upstreamErr atomic.Value // stores error wrapper

	type errBox struct{ err error }

	env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
		if v := upstreamErr.Load(); v != nil {
			if eb := v.(errBox); eb.err != nil {
				return upstream.RemoteRepoInfo{}, eb.err
			}
		}
		sha := currentUpstreamSHA.Load().(string)
		return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: sha, RawJSON: []byte(`{"sha":"` + sha + `"}`)}, nil
	}
	env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
		if revision == shaV1 {
			return []upstream.RemoteFile{
				{Path: "config.json", Type: "file", Size: int64(len(unchangedBytes)), OID: unchangedSHA, LFS: true, LFSSHA256: unchangedSHA, LFSSize: int64(len(unchangedBytes))},
			}, nil
		}
		return []upstream.RemoteFile{
			{Path: "config.json", Type: "file", Size: int64(len(unchangedBytes)), OID: unchangedSHA, LFS: true, LFSSHA256: unchangedSHA, LFSSize: int64(len(unchangedBytes))},
			{Path: "v2.gguf", Type: "file", Size: int64(len(newFileBytes)), OID: newFileSHA, LFS: true, LFSSHA256: newFileSHA, LFSSize: int64(len(newFileBytes))},
		}, nil
	}
	env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
		return upstream.UpstreamStream{
			Body:       io.NopCloser(bytes.NewReader(unchangedBytes)),
			Size:       int64(len(unchangedBytes)),
			TotalSize:  int64(len(unchangedBytes)),
			StatusCode: 200,
		}, nil
	}

	// Initial Phase-1 fetch + cache config.json via Phase-2.
	stream, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind:      upstream.KindModel,
		RepoID:    "bartowski/Test-GGUF",
		Revision:  "main",
		Path:      "config.json",
		Principal: authedPrincipal(),
	})
	if err != nil {
		t.Fatalf("ResolveFile initial: %v", err)
	}
	got, readErr := io.ReadAll(stream.Body)
	_ = stream.Body.Close()
	if readErr != nil {
		t.Fatalf("read initial config.json: %v", readErr)
	}
	if !bytes.Equal(got, unchangedBytes) {
		t.Fatalf("got %q, want %q", got, unchangedBytes)
	}

	hitsBefore := env.upstream.repoInfoHits.Load()

	// Within TTL (30s < 60s): zero upstream calls.
	env.advanceTime(30 * time.Second)
	res, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "bartowski/Test-GGUF", "main", authedPrincipal())
	if err != nil {
		t.Fatalf("ResolveRepo within TTL: %v", err)
	}
	if env.upstream.repoInfoHits.Load() != hitsBefore || res.Snapshot.CommitSHA != shaV1 {
		t.Fatalf("expected cached hit within TTL, hits=%d sha=%s", env.upstream.repoInfoHits.Load(), res.Snapshot.CommitSHA)
	}

	// Advance past TTL and advance upstream to V2 -> new snapshot created, unchanged config.json blob reused!
	currentUpstreamSHA.Store(shaV2)
	env.advanceTime(45 * time.Second)
	resV2, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "bartowski/Test-GGUF", "main", authedPrincipal())
	if err != nil {
		t.Fatalf("ResolveRepo after TTL advance: %v", err)
	}
	if resV2.Snapshot.CommitSHA != shaV2 || len(resV2.Files) != 2 {
		t.Fatalf("expected snapshot V2 with 2 files, got sha=%s files=%d", resV2.Snapshot.CommitSHA, len(resV2.Files))
	}
	var cfgEntry, v2Entry db.FileEntry
	for _, f := range resV2.Files {
		if f.Path == "config.json" {
			cfgEntry = f
		}
		if f.Path == "v2.gguf" {
			v2Entry = f
		}
	}
	if cfgEntry.State != db.FileStatePresent || cfgEntry.BlobSHA256 == nil || *cfgEntry.BlobSHA256 != unchangedSHA {
		t.Fatalf("expected unchanged config.json to reuse blob %s as present, got state=%s sha=%v", unchangedSHA, cfgEntry.State, cfgEntry.BlobSHA256)
	}
	if v2Entry.State != db.FileStateRemote {
		t.Fatalf("expected new v2.gguf to be remote, got %s", v2Entry.State)
	}

	// Advance past TTL while upstream is offline (network error) -> silently fall back to V2.
	upstreamErr.Store(errBox{err: errors.New("dial tcp: connection refused")})
	env.advanceTime(90 * time.Second)
	resOffline, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "bartowski/Test-GGUF", "main", authedPrincipal())
	if err != nil {
		t.Fatalf("ResolveRepo offline fallback failed: %v", err)
	}
	if resOffline.Snapshot.CommitSHA != shaV2 {
		t.Fatalf("expected fallback to shaV2, got %s", resOffline.Snapshot.CommitSHA)
	}

	// Advance past TTL while upstream returns 404 -> mark upstream_gone and silently return cached V2!
	upstreamErr.Store(errBox{err: upstream.ErrNotFound})
	env.advanceTime(90 * time.Second)
	res404, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "bartowski/Test-GGUF", "main", authedPrincipal())
	if err != nil {
		t.Fatalf("ResolveRepo 404 fallback failed: %v", err)
	}
	if res404.Snapshot.CommitSHA != shaV2 {
		t.Fatalf("expected fallback to shaV2 on 404, got %s", res404.Snapshot.CommitSHA)
	}

	var repoRow db.Repository
	if err := env.db.Where("repo_id = ?", "bartowski/Test-GGUF").First(&repoRow).Error; err != nil {
		t.Fatalf("load repo: %v", err)
	}
	if repoRow.Status != db.RepoStatusUpstreamGone {
		t.Fatalf("expected repo status upstream_gone, got %s", repoRow.Status)
	}

	var goneLogs int64
	env.db.Model(&db.ActivityLog{}).Where("event_type = ?", "mirror.upstream_gone").Count(&goneLogs)
	if goneLogs == 0 {
		t.Fatalf("expected mirror.upstream_gone activity log")
	}
}

func TestResolveFile_PartialMirrorHeadVsGet(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	commitSHA := "5555555555555555555555555555555555555555"
	presentContent := []byte("0123456789abcdef")
	presentSHA := sha256Hex(presentContent)
	key := store.KeyForSHA256(presentSHA)
	if _, err := env.store.PutStream(ctx, key, bytes.NewReader(presentContent), int64(len(presentContent))); err != nil {
		t.Fatalf("PutStream: %v", err)
	}

	repo := db.Repository{
		Kind:                       db.RepoKindModel,
		RepoID:                     "org/partial-curated",
		DefaultRevision:            "main",
		Origin:                     db.RepoOriginCurated,
		Status:                     db.RepoStatusPartial,
		AllowPullThroughUnselected: false,
	}
	if err := env.db.Create(&repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}
	if err := env.db.Create(&db.Blob{SHA256: presentSHA, StorageKey: key, Size: int64(len(presentContent)), ContentType: "application/octet-stream"}).Error; err != nil {
		t.Fatalf("create blob: %v", err)
	}
	snap := db.Snapshot{RepositoryID: repo.ID, CommitSHA: commitSHA}
	if err := env.db.Create(&snap).Error; err != nil {
		t.Fatalf("create snap: %v", err)
	}
	if err := env.db.Create(&db.RepoRef{RepositoryID: repo.ID, RefName: "main", SnapshotID: snap.ID}).Error; err != nil {
		t.Fatalf("create ref: %v", err)
	}
	if err := env.db.Create(&db.FileEntry{
		SnapshotID: snap.ID, Path: "present.bin", Size: int64(len(presentContent)), OID: presentSHA, LFS: true, BlobSHA256: &presentSHA, State: db.FileStatePresent,
	}).Error; err != nil {
		t.Fatalf("create present entry: %v", err)
	}
	if err := env.db.Create(&db.FileEntry{
		SnapshotID: snap.ID, Path: "absent.gguf", Size: 4096, OID: "deadbeef", LFS: true, State: db.FileStateRemote,
	}).Error; err != nil {
		t.Fatalf("create remote entry: %v", err)
	}

	// HEAD on absent file succeeds with PresentLocally=false and Body=nil (never negative-cached!).
	headRes, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind: upstream.KindModel, RepoID: "org/partial-curated", Revision: "main", Path: "absent.gguf", HeadOnly: true, Principal: anonPrincipal(),
	})
	if err != nil {
		t.Fatalf("HEAD absent file: %v", err)
	}
	if headRes.Body != nil || headRes.PresentLocally || headRes.TotalSize != 4096 || headRes.CommitSHA != commitSHA || headRes.ETag != "deadbeef" {
		t.Fatalf("unexpected HEAD result: %+v", headRes)
	}

	// GET on absent file returns ErrNotPresentLocally with CommitSHA & FileEntry details.
	_, err = env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind: upstream.KindModel, RepoID: "org/partial-curated", Revision: "main", Path: "absent.gguf", HeadOnly: false, Principal: anonPrincipal(),
	})
	if !errors.Is(err, ErrNotPresentLocally) {
		t.Fatalf("expected ErrNotPresentLocally, got %v", err)
	}
	var npe *NotPresentLocallyError
	if !errors.As(err, &npe) || npe.CommitSHA != commitSHA || npe.File == nil || npe.File.Path != "absent.gguf" {
		t.Fatalf("expected NotPresentLocallyError with metadata, got %#v", err)
	}

	// Ranged GET on present file returns exact 206 slice.
	getRes, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind: upstream.KindModel, RepoID: "org/partial-curated", Revision: "main", Path: "present.bin",
		Range: &store.ByteRange{Start: 4, End: 9}, Principal: anonPrincipal(),
	})
	if err != nil {
		t.Fatalf("GET ranged present file: %v", err)
	}
	defer getRes.Body.Close()
	slice, err := io.ReadAll(getRes.Body)
	if err != nil {
		t.Fatalf("read ranged body: %v", err)
	}
	if !getRes.Partial || !getRes.PresentLocally || getRes.RangeStart != 4 || getRes.RangeEnd != 9 || getRes.Size != 6 || string(slice) != "456789" {
		t.Fatalf("unexpected ranged present response: partial=%v start=%d end=%d size=%d data=%q",
			getRes.Partial, getRes.RangeStart, getRes.RangeEnd, getRes.Size, string(slice))
	}
}

func TestResolveFile_ConcurrentCoalescedStreaming(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	env.updateSettings(t, db.RuntimeSettingsUpdate{
		PullThroughEnabled:        boolPtr(true),
		PullThroughAllowlist:      strSlicePtr([]string{"unsloth/*"}),
		AllowAnonymousPullThrough: boolPtr(true),
	})

	commitSHA := "6666666666666666666666666666666666666666"
	chunks := [][]byte{
		[]byte("chunk-0-AAAAAAAA"),
		[]byte("chunk-1-BBBBBBBB"),
		[]byte("chunk-2-CCCCCCCC"),
		[]byte("chunk-3-DDDDDDDD"),
	}
	fullPayload := bytes.Join(chunks, nil)
	fullSHA := sha256Hex(fullPayload)

	openGate := make(chan struct{})
	chunkGate := make(chan struct{})

	env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
		return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA}, nil
	}
	env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
		return []upstream.RemoteFile{
			{Path: "model.gguf", Type: "file", Size: int64(len(fullPayload)), OID: "g1", LFS: true, LFSSHA256: fullSHA, LFSSize: int64(len(fullPayload))},
		}, nil
	}
	env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
		<-openGate
		return upstream.UpstreamStream{
			Body:        &gatedChunkReader{ctx: ctx, chunks: chunks, gate: chunkGate},
			Size:        int64(len(fullPayload)),
			TotalSize:   int64(len(fullPayload)),
			StatusCode:  200,
			ContentType: "application/octet-stream",
		}, nil
	}

	evCh, unsub := env.events.Subscribe()
	defer unsub()

	// Pre-populate Phase-1 metadata so all 3 concurrent readers race directly into Phase-2 InFlightHub.
	if _, err := env.resolver.ResolveRepo(ctx, upstream.KindModel, "unsloth/Coalesce-GGUF", "main", authedPrincipal()); err != nil {
		t.Fatalf("Phase-1 ResolveRepo: %v", err)
	}

	const clients = 3
	var wg sync.WaitGroup
	bodies := make([][]byte, clients)
	errs := make([]error, clients)

	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			st, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
				Kind:      upstream.KindModel,
				RepoID:    "unsloth/Coalesce-GGUF",
				Revision:  "main",
				Path:      "model.gguf",
				Principal: authedPrincipal(),
			})
			if err != nil {
				errs[idx] = err
				return
			}
			defer st.Body.Close()
			data, readErr := io.ReadAll(st.Body)
			if readErr != nil {
				errs[idx] = readErr
				return
			}
			bodies[idx] = data
		}(i)
	}

	time.Sleep(25 * time.Millisecond)
	close(openGate)
	// Release chunks 1..3 one by one.
	for i := 1; i < len(chunks); i++ {
		chunkGate <- struct{}{}
	}
	wg.Wait()

	for i := 0; i < clients; i++ {
		if errs[i] != nil {
			t.Fatalf("client %d error: %v", i, errs[i])
		}
		if !bytes.Equal(bodies[i], fullPayload) {
			t.Fatalf("client %d payload mismatch: got %q, want %q", i, bodies[i], fullPayload)
		}
	}

	if hits := env.upstream.openFileHits.Load(); hits != 1 {
		t.Fatalf("expected upstream OpenFile hits == 1, got %d", hits)
	}

	// Wait for hub cleanup and verify blob + DB + event + zero leftover spool files.
	if err := env.resolver.Hub().Wait(ctx); err != nil {
		t.Fatalf("Hub.Wait: %v", err)
	}

	meta, err := env.store.Stat(ctx, store.KeyForSHA256(fullSHA))
	if err != nil {
		t.Fatalf("BlobStore.Stat after coalesced stream: %v", err)
	}
	if meta.Size != int64(len(fullPayload)) {
		t.Fatalf("stored blob size = %d, want %d", meta.Size, len(fullPayload))
	}

	var repo db.Repository
	env.db.Where("repo_id = ?", "unsloth/Coalesce-GGUF").First(&repo)
	if repo.StoredBytes != int64(len(fullPayload)) || repo.Status != db.RepoStatusSynced {
		t.Fatalf("unexpected repo state after cache: stored_bytes=%d status=%s", repo.StoredBytes, repo.Status)
	}

	select {
	case e := <-evCh:
		if e.Type != events.EventActivity {
			t.Fatalf("expected activity event, got %s", e.Type)
		}
	case <-time.After(time.Second):
		t.Fatalf("expected pullthrough.cached SSE activity event")
	}

	assertNoSpoolFiles(t, env.spoolDir)
}

func TestResolveFile_ClientDisconnectMidStream_ContinueAndCancel(t *testing.T) {
	t.Run("continue_on_disconnect_true_commits_in_background", func(t *testing.T) {
		env := newTestEnv(t)
		ctx := context.Background()

		env.updateSettings(t, db.RuntimeSettingsUpdate{
			PullThroughEnabled:              boolPtr(true),
			PullThroughAllowlist:            strSlicePtr([]string{"*"}),
			PullThroughContinueOnDisconnect: boolPtr(true),
		})

		commitSHA := "7777777777777777777777777777777777777777"
		chunks := [][]byte{
			[]byte("first-chunk-1234"),
			[]byte("second-chunk-567"),
			[]byte("third-chunk-8901"),
		}
		fullPayload := bytes.Join(chunks, nil)
		fullSHA := sha256Hex(fullPayload)

		chunkGate := make(chan struct{})
		env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
			return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA}, nil
		}
		env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
			return []upstream.RemoteFile{
				{Path: "weights.gguf", Type: "file", Size: int64(len(fullPayload)), OID: "g1", LFS: true, LFSSHA256: fullSHA, LFSSize: int64(len(fullPayload))},
			}, nil
		}
		env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
			return upstream.UpstreamStream{
				Body:       &gatedChunkReader{ctx: ctx, chunks: chunks, gate: chunkGate},
				Size:       int64(len(fullPayload)),
				TotalSize:  int64(len(fullPayload)),
				StatusCode: 200,
			}, nil
		}

		reqCtx, reqCancel := context.WithCancel(ctx)
		st, err := env.resolver.ResolveFile(reqCtx, ResolveFileRequest{
			Kind: upstream.KindModel, RepoID: "org/disconnect-model", Revision: "main", Path: "weights.gguf", Principal: authedPrincipal(),
		})
		if err != nil {
			t.Fatalf("ResolveFile: %v", err)
		}

		// Read only the first chunk, then simulate client disconnecting mid-stream!
		buf := make([]byte, len(chunks[0]))
		if _, err := io.ReadFull(st.Body, buf); err != nil {
			t.Fatalf("read first chunk: %v", err)
		}
		if !bytes.Equal(buf, chunks[0]) {
			t.Fatalf("first chunk = %q, want %q", buf, chunks[0])
		}
		reqCancel()
		_ = st.Body.Close()

		// Release remaining chunks; background spool should finish committing to BlobStore.
		close(chunkGate)

		waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
		defer waitCancel()
		if err := env.resolver.Hub().Wait(waitCtx); err != nil {
			t.Fatalf("Hub.Wait: %v", err)
		}

		// Subsequent request must hit local BlobStore with zero additional upstream opens.
		st2, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
			Kind: upstream.KindModel, RepoID: "org/disconnect-model", Revision: "main", Path: "weights.gguf", Principal: authedPrincipal(),
		})
		if err != nil {
			t.Fatalf("second ResolveFile: %v", err)
		}
		defer st2.Body.Close()
		got, err := io.ReadAll(st2.Body)
		if err != nil {
			t.Fatalf("read cached body: %v", err)
		}
		if !st2.PresentLocally || !bytes.Equal(got, fullPayload) {
			t.Fatalf("expected local cached hit with full payload; present=%v got=%q", st2.PresentLocally, got)
		}
		if hits := env.upstream.openFileHits.Load(); hits != 1 {
			t.Fatalf("expected 1 total upstream open, got %d", hits)
		}

		assertNoSpoolFiles(t, env.spoolDir)
	})

	t.Run("continue_on_disconnect_false_aborts_transfer", func(t *testing.T) {
		env := newTestEnv(t)
		ctx := context.Background()

		env.updateSettings(t, db.RuntimeSettingsUpdate{
			PullThroughEnabled:              boolPtr(true),
			PullThroughAllowlist:            strSlicePtr([]string{"*"}),
			PullThroughContinueOnDisconnect: boolPtr(false),
		})

		commitSHA := "8888888888888888888888888888888888888888"
		chunks := [][]byte{[]byte("part1"), []byte("part2")}
		fullPayload := bytes.Join(chunks, nil)
		fullSHA := sha256Hex(fullPayload)

		chunkGate := make(chan struct{})
		var readerRef *gatedChunkReader

		env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
			return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA}, nil
		}
		env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
			return []upstream.RemoteFile{
				{Path: "weights.gguf", Type: "file", Size: int64(len(fullPayload)), OID: "g1", LFS: true, LFSSHA256: fullSHA, LFSSize: int64(len(fullPayload))},
			}, nil
		}
		env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
			readerRef = &gatedChunkReader{ctx: ctx, chunks: chunks, gate: chunkGate}
			return upstream.UpstreamStream{
				Body:       readerRef,
				Size:       int64(len(fullPayload)),
				TotalSize:  int64(len(fullPayload)),
				StatusCode: 200,
			}, nil
		}

		reqCtx, reqCancel := context.WithCancel(ctx)
		st, err := env.resolver.ResolveFile(reqCtx, ResolveFileRequest{
			Kind: upstream.KindModel, RepoID: "org/abort-model", Revision: "main", Path: "weights.gguf", Principal: authedPrincipal(),
		})
		if err != nil {
			t.Fatalf("ResolveFile: %v", err)
		}

		buf := make([]byte, len(chunks[0]))
		if _, err := io.ReadFull(st.Body, buf); err != nil {
			t.Fatalf("read chunk 0: %v", err)
		}
		reqCancel()
		_ = st.Body.Close()

		waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
		defer waitCancel()
		if err := env.resolver.Hub().Wait(waitCtx); err != nil {
			t.Fatalf("Hub.Wait: %v", err)
		}

		if !readerRef.canceled.Load() {
			t.Fatalf("expected upstream stream to be canceled when continue_on_disconnect=false")
		}
		if _, err := env.store.Stat(ctx, store.KeyForSHA256(fullSHA)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("expected blob NOT to be committed after abort, got err=%v", err)
		}
		var entry db.FileEntry
		env.db.Where("path = ?", "weights.gguf").First(&entry)
		if entry.State != db.FileStateRemote {
			t.Fatalf("expected file entry reverted to remote, got %s", entry.State)
		}

		assertNoSpoolFiles(t, env.spoolDir)
	})
}

func TestResolveFile_RangedSpoolAndTail206(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	env.updateSettings(t, db.RuntimeSettingsUpdate{
		PullThroughEnabled:              boolPtr(true),
		PullThroughAllowlist:            strSlicePtr([]string{"*"}),
		PullThroughContinueOnDisconnect: boolPtr(true),
	})

	commitSHA := "9999999999999999999999999999999999999999"
	// 64 bytes split into eight 8-byte chunks.
	fullPayload := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ+-")
	fullSHA := sha256Hex(fullPayload)
	var chunks [][]byte
	for i := 0; i < len(fullPayload); i += 8 {
		chunks = append(chunks, fullPayload[i:i+8])
	}

	chunkGate := make(chan struct{})
	env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
		return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA}, nil
	}
	env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
		return []upstream.RemoteFile{
			{Path: "sharded.gguf", Type: "file", Size: int64(len(fullPayload)), OID: "g1", LFS: true, LFSSHA256: fullSHA, LFSSize: int64(len(fullPayload))},
		}, nil
	}
	env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
		// Spool-and-tail must always fetch full upstream from byte 0 (rangeStart == -1).
		if rangeStart != -1 || rangeEnd != -1 {
			t.Errorf("expected full upstream fetch (-1,-1) for spool-and-tail, got (%d,%d)", rangeStart, rangeEnd)
		}
		return upstream.UpstreamStream{
			Body:       &gatedChunkReader{ctx: ctx, chunks: chunks, gate: chunkGate},
			Size:       int64(len(fullPayload)),
			TotalSize:  int64(len(fullPayload)),
			StatusCode: 200,
		}, nil
	}

	st, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind:      upstream.KindModel,
		RepoID:    "unsloth/Ranged-GGUF",
		Revision:  "main",
		Path:      "sharded.gguf",
		Range:     &store.ByteRange{Start: 10, End: 25},
		Principal: authedPrincipal(),
	})
	if err != nil {
		t.Fatalf("ResolveFile ranged: %v", err)
	}
	if !st.Partial || st.RangeStart != 10 || st.RangeEnd != 25 || st.Size != 16 || st.TotalSize != 64 {
		t.Fatalf("unexpected ranged metadata: partial=%v start=%d end=%d size=%d total=%d",
			st.Partial, st.RangeStart, st.RangeEnd, st.Size, st.TotalSize)
	}

	// Release only chunks 1, 2, 3 (bytes 0..31) — chunks 4..7 (bytes 32..63) stay blocked!
	// The ranged tailReader [10..25] MUST complete with io.EOF immediately without waiting for EOF!
	for i := 1; i <= 3; i++ {
		chunkGate <- struct{}{}
	}

	gotSlice, err := io.ReadAll(st.Body)
	if err != nil {
		t.Fatalf("read ranged tailReader: %v", err)
	}
	_ = st.Body.Close()

	wantSlice := fullPayload[10:26]
	if !bytes.Equal(gotSlice, wantSlice) {
		t.Fatalf("ranged slice = %q, want %q", gotSlice, wantSlice)
	}

	// Now release chunks 4..7 and verify background spool commits full verified 64-byte blob.
	close(chunkGate)
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := env.resolver.Hub().Wait(waitCtx); err != nil {
		t.Fatalf("Hub.Wait: %v", err)
	}

	meta, err := env.store.Stat(ctx, store.KeyForSHA256(fullSHA))
	if err != nil || meta.Size != 64 {
		t.Fatalf("expected full 64-byte blob committed after ranged request, meta=%+v err=%v", meta, err)
	}
	assertNoSpoolFiles(t, env.spoolDir)
}

func TestResolveFile_GuardrailPassThroughWithoutCaching(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	commitSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1111"
	smallFile := []byte("small-10b!")
	smallSHA := sha256Hex(smallFile)
	largeFile := []byte("012345678901234567890123456789") // 30 bytes
	largeSHA := sha256Hex(largeFile)

	env.updateSettings(t, db.RuntimeSettingsUpdate{
		PullThroughEnabled:       boolPtr(true),
		PullThroughAllowlist:     strSlicePtr([]string{"*"}),
		PullThroughMaxFileBytes:  int64Ptr(20),
		PullThroughMaxTotalBytes: int64Ptr(15),
	})

	env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
		return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA}, nil
	}
	env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
		return []upstream.RemoteFile{
			{Path: "small.bin", Type: "file", Size: int64(len(smallFile)), OID: "g1", LFS: true, LFSSHA256: smallSHA, LFSSize: int64(len(smallFile))},
			{Path: "small2.bin", Type: "file", Size: int64(len(smallFile)), OID: "g2", LFS: true, LFSSHA256: smallSHA, LFSSize: int64(len(smallFile))},
			{Path: "large.bin", Type: "file", Size: int64(len(largeFile)), OID: "g3", LFS: true, LFSSHA256: largeSHA, LFSSize: int64(len(largeFile))},
		}, nil
	}
	env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
		data := smallFile
		if path == "large.bin" {
			data = largeFile
		}
		if rangeStart >= 0 {
			end := rangeEnd
			if end < 0 || end >= int64(len(data)) {
				end = int64(len(data)) - 1
			}
			slice := data[rangeStart : end+1]
			return upstream.UpstreamStream{
				Body:       io.NopCloser(bytes.NewReader(slice)),
				Size:       int64(len(slice)),
				TotalSize:  int64(len(data)),
				StatusCode: 206,
			}, nil
		}
		return upstream.UpstreamStream{
			Body:       io.NopCloser(bytes.NewReader(data)),
			Size:       int64(len(data)),
			TotalSize:  int64(len(data)),
			StatusCode: 200,
		}, nil
	}

	// 1. large.bin (30 > max_file_bytes=20): streams ranged 206 directly without caching!
	stLarge, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind:      upstream.KindModel,
		RepoID:    "unsloth/Guardrail-GGUF",
		Revision:  "main",
		Path:      "large.bin",
		Range:     &store.ByteRange{Start: 5, End: 14},
		Principal: authedPrincipal(),
	})
	if err != nil {
		t.Fatalf("ResolveFile large pass-through: %v", err)
	}
	gotLarge, err := io.ReadAll(stLarge.Body)
	_ = stLarge.Body.Close()
	if err != nil {
		t.Fatalf("read large pass-through: %v", err)
	}
	if !stLarge.Partial || stLarge.PresentLocally || string(gotLarge) != "5678901234" {
		t.Fatalf("unexpected large pass-through: partial=%v present=%v data=%q", stLarge.Partial, stLarge.PresentLocally, string(gotLarge))
	}
	if _, err := env.store.Stat(ctx, store.KeyForSHA256(largeSHA)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected large.bin NOT to be cached in BlobStore, err=%v", err)
	}

	// 2. small.bin (10 <= max_file_bytes=20, 0+10 <= max_total_bytes=15): caches normally!
	stSmall, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind: upstream.KindModel, RepoID: "unsloth/Guardrail-GGUF", Revision: "main", Path: "small.bin", Principal: authedPrincipal(),
	})
	if err != nil {
		t.Fatalf("ResolveFile small.bin: %v", err)
	}
	_, _ = io.ReadAll(stSmall.Body)
	_ = stSmall.Body.Close()
	if _, err := env.store.Stat(ctx, store.KeyForSHA256(smallSHA)); err != nil {
		t.Fatalf("expected small.bin to be cached, err=%v", err)
	}

	// 3. small2.bin (10 + 10 = 20 > max_total_bytes=15): passes through without caching!
	stSmall2, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind: upstream.KindModel, RepoID: "unsloth/Guardrail-GGUF", Revision: "main", Path: "small2.bin", Principal: authedPrincipal(),
	})
	if err != nil {
		t.Fatalf("ResolveFile small2.bin pass-through: %v", err)
	}
	gotSmall2, _ := io.ReadAll(stSmall2.Body)
	_ = stSmall2.Body.Close()
	if !bytes.Equal(gotSmall2, smallFile) {
		t.Fatalf("small2.bin data mismatch: got %q", gotSmall2)
	}

	var entry2 db.FileEntry
	env.db.Where("path = ?", "small2.bin").First(&entry2)
	if entry2.State != db.FileStateRemote {
		t.Fatalf("expected small2.bin to stay remote when max_total_bytes exceeded, got %s", entry2.State)
	}

	var warnCount int64
	env.db.Model(&db.ActivityLog{}).Where("level = ? AND event_type = ?", db.ActivityLevelWarn, "pullthrough.guardrail_exceeded").Count(&warnCount)
	if warnCount != 2 {
		t.Fatalf("expected 2 guardrail warn activity logs, got %d", warnCount)
	}
}

func TestResolveFile_HashMismatchRejectsCommit(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	env.updateSettings(t, db.RuntimeSettingsUpdate{
		PullThroughEnabled:   boolPtr(true),
		PullThroughAllowlist: strSlicePtr([]string{"*"}),
	})

	commitSHA := "cccccccccccccccccccccccccccccccccccccccc"
	expectedPayload := []byte("valid-data-12345")
	corruptPayload := []byte("WRONG-DATA-12345")
	expectedSHA := sha256Hex(expectedPayload)

	env.upstream.repoInfoFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (upstream.RemoteRepoInfo, error) {
		return upstream.RemoteRepoInfo{ID: repoID, Kind: kind, SHA: commitSHA}, nil
	}
	env.upstream.listTreeFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision string) ([]upstream.RemoteFile, error) {
		return []upstream.RemoteFile{
			{Path: "corrupt.gguf", Type: "file", Size: int64(len(expectedPayload)), OID: "g1", LFS: true, LFSSHA256: expectedSHA, LFSSize: int64(len(expectedPayload))},
		}, nil
	}
	env.upstream.openFileFn = func(ctx context.Context, kind upstream.RepoKind, repoID, revision, path string, rangeStart, rangeEnd int64) (upstream.UpstreamStream, error) {
		return upstream.UpstreamStream{
			Body:       io.NopCloser(bytes.NewReader(corruptPayload)),
			Size:       int64(len(corruptPayload)),
			TotalSize:  int64(len(corruptPayload)),
			StatusCode: 200,
		}, nil
	}

	st, err := env.resolver.ResolveFile(ctx, ResolveFileRequest{
		Kind: upstream.KindModel, RepoID: "org/corrupt", Revision: "main", Path: "corrupt.gguf", Principal: authedPrincipal(),
	})
	if err != nil {
		t.Fatalf("ResolveFile: %v", err)
	}
	_, readErr := io.ReadAll(st.Body)
	_ = st.Body.Close()
	if !errors.Is(readErr, store.ErrHashMismatch) {
		t.Fatalf("expected store.ErrHashMismatch, got %v", readErr)
	}

	if err := env.resolver.Hub().Wait(ctx); err != nil {
		t.Fatalf("Hub.Wait: %v", err)
	}
	if _, err := env.store.Stat(ctx, store.KeyForSHA256(sha256Hex(corruptPayload))); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected corrupt blob NOT committed, err=%v", err)
	}
	var entry db.FileEntry
	env.db.Where("path = ?", "corrupt.gguf").First(&entry)
	if entry.State != db.FileStateRemote {
		t.Fatalf("expected entry state remote after hash mismatch, got %s", entry.State)
	}
	assertNoSpoolFiles(t, env.spoolDir)
}

func assertNoSpoolFiles(t *testing.T, spoolDir string) {
	t.Helper()
	entries, err := os.ReadDir(spoolDir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", spoolDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 leftover spool files in %s, found %d", spoolDir, len(entries))
	}
}
