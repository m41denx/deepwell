package mirror

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
)

// --- Mock Hugging Face Hub Server ---

type mockFile struct {
	Path    string
	Content []byte
	LFS     bool
	GitOID  string // optional explicit git OID for non-LFS files
}

func (f mockFile) sha256Hex() string {
	sum := sha256.Sum256(f.Content)
	return hex.EncodeToString(sum[:])
}

func (f mockFile) oid() string {
	if f.GitOID != "" {
		return f.GitOID
	}
	return f.sha256Hex()[:40]
}

type mockHFRepo struct {
	Kind       upstream.RepoKind
	RepoID     string
	SHA        string
	Readme     string
	Files      map[string]mockFile
	StatusCode int // if non-zero (e.g. 404, 451, 403), return this error status
	ErrorCode  string
	ErrorMsg   string
}

type mockHFServer struct {
	mu           sync.Mutex
	repos        map[string]*mockHFRepo // key: "<kind>/<repoID>"
	hits         map[string]int         // key: "<repoID>:<path>"
	rangeHeaders map[string][]string    // key: "<repoID>:<path>"
	truncateOnce map[string]int         // key: "<repoID>:<path>" -> send only N bytes once then stop
	blockCh      map[string]chan struct{}
	server       *httptest.Server
}

func newMockHFServer(t *testing.T) *mockHFServer {
	t.Helper()
	m := &mockHFServer{
		repos:        make(map[string]*mockHFRepo),
		hits:         make(map[string]int),
		rangeHeaders: make(map[string][]string),
		truncateOnce: make(map[string]int),
		blockCh:      make(map[string]chan struct{}),
	}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockHFServer) setRepo(r *mockHFRepo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.repos[string(r.Kind)+"/"+r.RepoID] = r
}

func (m *mockHFServer) hitCount(repoID, filePath string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hits[repoID+":"+filePath]
}

func (m *mockHFServer) resetHits() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hits = make(map[string]int)
}

func (m *mockHFServer) rangesFor(repoID, filePath string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.rangeHeaders[repoID+":"+filePath]))
	copy(out, m.rangeHeaders[repoID+":"+filePath])
	return out
}

func (m *mockHFServer) setTruncateOnce(repoID, filePath string, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.truncateOnce[repoID+":"+filePath] = n
}

func (m *mockHFServer) setBlock(repoID, filePath string, ch chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blockCh[repoID+":"+filePath] = ch
}

func (m *mockHFServer) handle(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path

	// API routes: /api/models/{ns}/{name}[/revision/{rev}|/tree/{rev}]
	if strings.HasPrefix(p, "/api/models/") || strings.HasPrefix(p, "/api/datasets/") {
		kind := upstream.KindModel
		rest := strings.TrimPrefix(p, "/api/models/")
		if strings.HasPrefix(p, "/api/datasets/") {
			kind = upstream.KindDataset
			rest = strings.TrimPrefix(p, "/api/datasets/")
		}

		// Tree endpoint: {repoID}/tree/{rev}
		if idx := strings.Index(rest, "/tree/"); idx > 0 {
			repoID := unescapePath(rest[:idx])
			m.handleTree(w, kind, repoID)
			return
		}
		// RepoInfo endpoint: {repoID}/revision/{rev} or {repoID}
		repoID := rest
		if idx := strings.Index(rest, "/revision/"); idx > 0 {
			repoID = rest[:idx]
		}
		repoID = unescapePath(repoID)
		m.handleRepoInfo(w, kind, repoID)
		return
	}

	// File resolve routes:
	//   /datasets/{ns}/{name}/resolve/{rev}/{path...}
	//   /{ns}/{name}/resolve/{rev}/{path...}
	kind := upstream.KindModel
	trimmed := strings.TrimPrefix(p, "/")
	if strings.HasPrefix(trimmed, "datasets/") {
		kind = upstream.KindDataset
		trimmed = strings.TrimPrefix(trimmed, "datasets/")
	}
	if idx := strings.Index(trimmed, "/resolve/"); idx > 0 {
		repoID := unescapePath(trimmed[:idx])
		afterResolve := trimmed[idx+len("/resolve/"):]
		slash := strings.IndexByte(afterResolve, '/')
		if slash <= 0 {
			http.NotFound(w, r)
			return
		}
		filePath := unescapePath(afterResolve[slash+1:])
		m.handleResolve(w, r, kind, repoID, filePath)
		return
	}

	http.NotFound(w, r)
}

func (m *mockHFServer) lookupRepo(kind upstream.RepoKind, repoID string) *mockHFRepo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.repos[string(kind)+"/"+repoID]
}

func (m *mockHFServer) writeRepoError(w http.ResponseWriter, repo *mockHFRepo) bool {
	if repo == nil {
		w.Header().Set("X-Error-Code", "RepoNotFound")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Repository not found"}`))
		return true
	}
	if repo.StatusCode != 0 {
		if repo.ErrorCode != "" {
			w.Header().Set("X-Error-Code", repo.ErrorCode)
		}
		if repo.ErrorMsg != "" {
			w.Header().Set("X-Error-Message", repo.ErrorMsg)
		}
		w.WriteHeader(repo.StatusCode)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": repo.ErrorMsg})
		return true
	}
	return false
}

func (m *mockHFServer) handleRepoInfo(w http.ResponseWriter, kind upstream.RepoKind, repoID string) {
	repo := m.lookupRepo(kind, repoID)
	if m.writeRepoError(w, repo) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":           repo.RepoID,
		"sha":          repo.SHA,
		"pipeline_tag": "text-generation",
		"tags":         []string{"gguf", "license:apache-2.0"},
		"downloads":    4200,
		"likes":        99,
		"lastModified": "2026-12-21T00:00:00.000Z",
		"cardData":     map[string]any{"license": "apache-2.0"},
	})
}

func (m *mockHFServer) handleTree(w http.ResponseWriter, kind upstream.RepoKind, repoID string) {
	repo := m.lookupRepo(kind, repoID)
	if m.writeRepoError(w, repo) {
		return
	}
	m.mu.Lock()
	items := make([]map[string]any, 0, len(repo.Files))
	for _, f := range repo.Files {
		item := map[string]any{
			"type": "file",
			"path": f.Path,
			"size": int64(len(f.Content)),
			"oid":  f.oid(),
		}
		if f.LFS {
			item["lfs"] = map[string]any{
				"oid":  f.sha256Hex(),
				"size": int64(len(f.Content)),
			}
		}
		items = append(items, item)
	}
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(items)
}

func (m *mockHFServer) handleResolve(w http.ResponseWriter, r *http.Request, kind upstream.RepoKind, repoID, filePath string) {
	repo := m.lookupRepo(kind, repoID)
	if m.writeRepoError(w, repo) {
		return
	}

	m.mu.Lock()
	f, ok := repo.Files[filePath]
	key := repoID + ":" + filePath
	if filePath != "README.md" || r.Header.Get("Range") != "" || ok {
		if ok {
			m.hits[key]++
			if rng := r.Header.Get("Range"); rng != "" {
				m.rangeHeaders[key] = append(m.rangeHeaders[key], rng)
			}
		}
	}
	truncN, shouldTrunc := m.truncateOnce[key]
	if shouldTrunc {
		delete(m.truncateOnce, key)
	}
	blockCh := m.blockCh[key]
	m.mu.Unlock()

	if !ok {
		if filePath == "README.md" && repo.Readme != "" {
			w.Header().Set("Content-Type", "text/markdown")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(repo.Readme))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		return
	}

	if blockCh != nil {
		select {
		case <-blockCh:
		case <-r.Context().Done():
			return
		}
	}

	data := f.Content
	total := int64(len(data))

	// Simulate mid-stream truncation on first attempt (chunked response that ends early).
	if shouldTrunc {
		if truncN > len(data) {
			truncN = len(data)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Linked-Size", strconv.FormatInt(total, 10))
		// Intentionally do not set Content-Length so Go http server finishes cleanly with short body,
		// triggering our incomplete-download preservation of the .part file.
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data[:truncN])
		return
	}

	rngHeader := r.Header.Get("Range")
	if rngHeader != "" {
		rng, hasRange, err := store.ParseRange(rngHeader, total)
		if err != nil {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if hasRange {
			slice := data[rng.Start : rng.End+1]
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rng.Start, rng.End, total))
			w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
			w.Header().Set("X-Linked-Etag", fmt.Sprintf("%q", f.sha256Hex()))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(slice)
			return
		}
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
	w.Header().Set("X-Linked-Etag", fmt.Sprintf("%q", f.sha256Hex()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func unescapePath(s string) string {
	parts := strings.Split(s, "/")
	for i, seg := range parts {
		if u, err := url.PathUnescape(seg); err == nil {
			parts[i] = u
		}
	}
	return strings.Join(parts, "/")
}

// --- Test Harness Helpers ---

type testEnv struct {
	svc        *Service
	database   *db.Database
	vault      *crypto.Vault
	blobStore  *store.LocalStore
	hub        *events.Hub
	mock       *mockHFServer
	stagingDir string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	tmpDir := t.TempDir()

	database, err := db.Open(filepath.Join(tmpDir, "deepwell.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	vault, err := crypto.NewVault(tmpDir, "")
	if err != nil {
		t.Fatalf("new vault: %v", err)
	}

	blobStore, err := store.NewLocal(filepath.Join(tmpDir, "storage"))
	if err != nil {
		t.Fatalf("new local store: %v", err)
	}

	mock := newMockHFServer(t)
	upClient := upstream.NewHTTPClient(upstream.Options{
		ConfigProvider: upstream.StaticConfig(mock.server.URL, ""),
	})

	hub := events.NewHubWithBuffer(256)
	stagingDir := filepath.Join(tmpDir, "staging")

	svc := NewService(database, vault, blobStore, upClient, classifier.New(), hub, stagingDir)
	t.Cleanup(svc.Shutdown)

	return &testEnv{
		svc:        svc,
		database:   database,
		vault:      vault,
		blobStore:  blobStore,
		hub:        hub,
		mock:       mock,
		stagingDir: stagingDir,
	}
}

func waitForJob(t *testing.T, database *db.Database, jobID uint) db.SyncJob {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var job db.SyncJob
		if err := database.First(&job, jobID).Error; err == nil {
			if job.Status == db.JobStatusCompleted || job.Status == db.JobStatusFailed || job.Status == db.JobStatusCanceled {
				return job
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for sync job %d", jobID)
	return db.SyncJob{}
}

func makeLFSFile(path string, content []byte) mockFile {
	return mockFile{Path: path, Content: content, LFS: true}
}

func makeGitFile(path string, content []byte) mockFile {
	return mockFile{Path: path, Content: content, LFS: false}
}

func readBlobBytes(t *testing.T, s store.BlobStore, sha string) []byte {
	t.Helper()
	rc, _, err := s.Open(context.Background(), store.KeyForSHA256(sha), nil)
	if err != nil {
		t.Fatalf("open blob %s: %v", sha, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read blob %s: %v", sha, err)
	}
	return data
}

// --- Tests ---

func TestSplitGGUFAndEngramSelectiveMirror(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	shard1 := makeLFSFile("UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf", bytes.Repeat([]byte("A"), 4096))
	shard2 := makeLFSFile("UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00002-of-00002.gguf", bytes.Repeat([]byte("B"), 4096))
	unselectedQuant := makeLFSFile("Q8_0/Qwen3-Q8_0.gguf", bytes.Repeat([]byte("Q"), 8192))
	engramQ8 := makeLFSFile("engram/Qwen3-engram-Q8_0.gguf_file", bytes.Repeat([]byte("E"), 2048))
	engramBF16 := makeLFSFile("engram/Qwen3-engram-BF16.gguf_file", bytes.Repeat([]byte("F"), 4096))
	mmproj := makeLFSFile("mmproj-BF16.gguf", bytes.Repeat([]byte("M"), 1024))
	readme := makeGitFile("README.md", []byte("# Qwen3 GGUF\nWith engram tables."))
	cfgFile := makeGitFile("config.json", []byte(`{"architectures":["Qwen3ForCausalLM"]}`))

	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "unsloth/Qwen3-GGUF",
		SHA:    "1111111111111111111111111111111111111111",
		Readme: string(readme.Content),
		Files: map[string]mockFile{
			shard1.Path:          shard1,
			shard2.Path:          shard2,
			unselectedQuant.Path: unselectedQuant,
			engramQ8.Path:        engramQ8,
			engramBF16.Path:      engramBF16,
			mmproj.Path:          mmproj,
			readme.Path:          readme,
			cfgFile.Path:         cfgFile,
		},
	})

	// 1. InspectUpstream classifies groups properly and sees no existing repo yet.
	inspected, err := env.svc.InspectUpstream(ctx, upstream.KindModel, "unsloth/Qwen3-GGUF", "main")
	if err != nil {
		t.Fatalf("InspectUpstream: %v", err)
	}
	if inspected.ExistingRepo != nil {
		t.Fatalf("expected ExistingRepo=nil before mirror creation")
	}
	if len(inspected.Tree.Quants) != 2 {
		t.Fatalf("expected 2 quant groups, got %d", len(inspected.Tree.Quants))
	}
	if len(inspected.Tree.Engrams) != 2 {
		t.Fatalf("expected 2 engram groups, got %d", len(inspected.Tree.Engrams))
	}
	if len(inspected.Tree.MMProjs) != 1 {
		t.Fatalf("expected 1 mmproj group, got %d", len(inspected.Tree.MMProjs))
	}

	// Subscribe to SSE events to verify job/progress/activity publications.
	evCh, unsub := env.hub.Subscribe()
	defer unsub()

	// 2. Create selective mirror & start sync.
	repo, job, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:     upstream.KindModel,
		RepoID:   "unsloth/Qwen3-GGUF",
		Revision: "main",
		Selection: classifier.SelectionSpec{
			Quants:       []string{"UD-Q4_K_XL"},
			EngramQuants: []string{"Q8_0"},
			MMProjFiles:  []string{"mmproj-BF16.gguf"},
			IncludeMeta:  true,
		},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}
	if job == nil {
		t.Fatalf("expected sync job to start")
	}

	finalJob := waitForJob(t, env.database, job.ID)
	if finalJob.Status != db.JobStatusCompleted {
		t.Fatalf("expected job completed, got %s (err=%s)", finalJob.Status, finalJob.ErrorMessage)
	}

	// Reload repo and verify synced state.
	var gotRepo db.Repository
	if err := env.database.First(&gotRepo, repo.ID).Error; err != nil {
		t.Fatalf("reload repo: %v", err)
	}
	if gotRepo.Status != db.RepoStatusSynced {
		t.Fatalf("expected repo status synced, got %s", gotRepo.Status)
	}
	if gotRepo.LocalSHA != "1111111111111111111111111111111111111111" {
		t.Fatalf("unexpected LocalSHA: %s", gotRepo.LocalSHA)
	}

	expectedSelectedBytes := int64(len(shard1.Content) + len(shard2.Content) + len(engramQ8.Content) + len(mmproj.Content) + len(readme.Content) + len(cfgFile.Content))
	if gotRepo.TotalSelectedBytes != expectedSelectedBytes || gotRepo.StoredBytes != expectedSelectedBytes {
		t.Fatalf("bytes mismatch: selected=%d stored=%d want=%d", gotRepo.TotalSelectedBytes, gotRepo.StoredBytes, expectedSelectedBytes)
	}

	// Verify unselected files were NEVER downloaded.
	if h := env.mock.hitCount("unsloth/Qwen3-GGUF", unselectedQuant.Path); h != 0 {
		t.Fatalf("unselected quant was downloaded %d times", h)
	}
	if h := env.mock.hitCount("unsloth/Qwen3-GGUF", engramBF16.Path); h != 0 {
		t.Fatalf("unselected engram was downloaded %d times", h)
	}

	// Verify exact stored blob count & content in BlobStore.
	keys, err := env.blobStore.ListKeys(ctx, "blobs/")
	if err != nil {
		t.Fatalf("list blob keys: %v", err)
	}
	if len(keys) != 6 {
		t.Fatalf("expected 6 stored blobs, got %d (%v)", len(keys), keys)
	}
	if got := readBlobBytes(t, env.blobStore, engramQ8.sha256Hex()); !bytes.Equal(got, engramQ8.Content) {
		t.Fatalf("engram blob content mismatch")
	}

	// Verify InspectUpstream now reports ExistingRepo.
	inspected2, err := env.svc.InspectUpstream(ctx, upstream.KindModel, "unsloth/Qwen3-GGUF", "main")
	if err != nil {
		t.Fatalf("InspectUpstream after create: %v", err)
	}
	if inspected2.ExistingRepo == nil || inspected2.ExistingRepo.ID != repo.ID {
		t.Fatalf("expected ExistingRepo ID=%d, got %+v", repo.ID, inspected2.ExistingRepo)
	}

	// Verify dashboard stats.
	stats, err := env.svc.GetDashboardStats(ctx, "local")
	if err != nil {
		t.Fatalf("GetDashboardStats: %v", err)
	}
	if stats.TotalRepos != 1 || stats.ModelsCount != 1 || stats.DatasetsCount != 0 || stats.StoredBytes != expectedSelectedBytes || stats.StorageType != "local" {
		t.Fatalf("unexpected dashboard stats: %+v", stats)
	}

	// Verify SSE hub received progress, job, and activity events.
	seenTypes := map[string]bool{}
	for {
		select {
		case ev := <-evCh:
			seenTypes[ev.Type] = true
		default:
			goto doneDrain
		}
	}
doneDrain:
	if !seenTypes[events.EventJob] || !seenTypes[events.EventProgress] || !seenTypes[events.EventActivity] {
		t.Fatalf("expected job, progress, and activity events, saw: %v", seenTypes)
	}

	// Also verify PullSingleFile pulls an unselected file on demand.
	pullJob, err := env.svc.PullSingleFile(ctx, repo.ID, engramBF16.Path)
	if err != nil {
		t.Fatalf("PullSingleFile: %v", err)
	}
	donePull := waitForJob(t, env.database, pullJob.ID)
	if donePull.Status != db.JobStatusCompleted {
		t.Fatalf("expected pull single file completed, got %s (err=%s)", donePull.Status, donePull.ErrorMessage)
	}
	if got := readBlobBytes(t, env.blobStore, engramBF16.sha256Hex()); !bytes.Equal(got, engramBF16.Content) {
		t.Fatalf("pulled engram content mismatch")
	}
}

func TestResumablePartDownloadRecovery(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	payload := make([]byte, 32*1024)
	for i := range payload {
		payload[i] = byte((i * 31) % 251)
	}
	weight := makeLFSFile("model-Q4_K_M.gguf", payload)

	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "bartowski/Resume-GGUF",
		SHA:    "2222222222222222222222222222222222222222",
		Files: map[string]mockFile{
			weight.Path: weight,
		},
	})

	// First download attempt truncates after 10,000 bytes.
	const partialBytes = 10000
	env.mock.setTruncateOnce("bartowski/Resume-GGUF", weight.Path, partialBytes)

	repo, job1, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:      upstream.KindModel,
		RepoID:    "bartowski/Resume-GGUF",
		Revision:  "main",
		Selection: classifier.SelectionSpec{AllFiles: true},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}

	res1 := waitForJob(t, env.database, job1.ID)
	if res1.Status != db.JobStatusFailed {
		t.Fatalf("expected attempt 1 to fail due to truncation, got %s", res1.Status)
	}

	// Verify .part file exists with exact partial byte length in stagingDir.
	partPath := env.svc.StagingPath(repo.ID, "2222222222222222222222222222222222222222", weight.Path)
	st, err := os.Stat(partPath)
	if err != nil {
		t.Fatalf("expected .part file to remain on disk for resume: %v", err)
	}
	if st.Size() != partialBytes {
		t.Fatalf("expected .part size=%d, got %d", partialBytes, st.Size())
	}

	// Retry job: must resume via Range: bytes=10000- and verify complete SHA-256!
	job2, err := env.svc.RetryJob(ctx, job1.ID)
	if err != nil {
		t.Fatalf("RetryJob: %v", err)
	}
	res2 := waitForJob(t, env.database, job2.ID)
	if res2.Status != db.JobStatusCompleted {
		t.Fatalf("expected resumed job to complete, got %s (err=%s)", res2.Status, res2.ErrorMessage)
	}

	// Verify upstream received the exact Range resume header.
	ranges := env.mock.rangesFor("bartowski/Resume-GGUF", weight.Path)
	if len(ranges) != 1 || ranges[0] != fmt.Sprintf("bytes=%d-", partialBytes) {
		t.Fatalf("expected Range header bytes=%d-, got %v", partialBytes, ranges)
	}

	// Verify .part file was cleaned up and full blob matches payload byte-for-byte.
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected .part file to be removed after commit, err=%v", err)
	}
	if got := readBlobBytes(t, env.blobStore, weight.sha256Hex()); !bytes.Equal(got, payload) {
		t.Fatalf("resumed blob content mismatch")
	}
}

func TestUpstreamTakedownAndRestrictionPreserveLocalBlobs(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	weight := makeLFSFile("model-Q4_K_M.gguf", []byte("precious-model-weights-do-not-delete"))
	readme := makeGitFile("README.md", []byte("# Archived Model"))

	mockRepo := &mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/Takedown-Model",
		SHA:    "3333333333333333333333333333333333333333",
		Files: map[string]mockFile{
			weight.Path: weight,
			readme.Path: readme,
		},
	}
	env.mock.setRepo(mockRepo)

	repo, job1, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:      upstream.KindModel,
		RepoID:    mockRepo.RepoID,
		Revision:  "main",
		Selection: classifier.SelectionSpec{AllFiles: true},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}
	if res := waitForJob(t, env.database, job1.ID); res.Status != db.JobStatusCompleted {
		t.Fatalf("initial sync failed: %s (%s)", res.Status, res.ErrorMessage)
	}

	// Case 1: Upstream returns 451 Unavailable For Legal Reasons.
	env.mock.setRepo(&mockHFRepo{
		Kind:       upstream.KindModel,
		RepoID:     mockRepo.RepoID,
		StatusCode: http.StatusUnavailableForLegalReasons,
		ErrorMsg:   "Repository removed due to DMCA takedown",
	})

	job451, err := env.svc.StartSync(ctx, repo.ID, db.JobTriggerSchedule)
	if err != nil {
		t.Fatalf("StartSync 451: %v", err)
	}
	if res := waitForJob(t, env.database, job451.ID); res.Status != db.JobStatusFailed {
		t.Fatalf("expected job failed on 451, got %s", res.Status)
	}

	var after451 db.Repository
	if err := env.database.First(&after451, repo.ID).Error; err != nil {
		t.Fatalf("reload repo: %v", err)
	}
	if after451.Status != db.RepoStatusUpstreamGone {
		t.Fatalf("expected status upstream_gone on 451, got %s", after451.Status)
	}
	if after451.LocalSHA != mockRepo.SHA {
		t.Fatalf("expected LocalSHA preserved, got %s", after451.LocalSHA)
	}
	if got := readBlobBytes(t, env.blobStore, weight.sha256Hex()); !bytes.Equal(got, weight.Content) {
		t.Fatalf("local blob was altered or removed on 451 takedown")
	}

	// Case 2: Upstream returns 404 Not Found.
	env.mock.setRepo(&mockHFRepo{
		Kind:       upstream.KindModel,
		RepoID:     mockRepo.RepoID,
		StatusCode: http.StatusNotFound,
		ErrorCode:  "RepoNotFound",
		ErrorMsg:   "Repository not found",
	})
	job404, err := env.svc.StartSync(ctx, repo.ID, db.JobTriggerManual)
	if err != nil {
		t.Fatalf("StartSync 404: %v", err)
	}
	_ = waitForJob(t, env.database, job404.ID)

	var after404 db.Repository
	_ = env.database.First(&after404, repo.ID).Error
	if after404.Status != db.RepoStatusUpstreamGone {
		t.Fatalf("expected status upstream_gone on 404, got %s", after404.Status)
	}

	// Verify warning activity log recorded.
	var warnLogs []db.ActivityLog
	if err := env.database.Where("repo_id = ? AND event_type = ?", mockRepo.RepoID, "mirror.upstream_gone").Find(&warnLogs).Error; err != nil {
		t.Fatalf("query activity logs: %v", err)
	}
	if len(warnLogs) < 2 || warnLogs[0].Level != db.ActivityLevelWarn {
		t.Fatalf("expected >=2 warn activity logs for upstream_gone, got %+v", warnLogs)
	}

	// Case 3: Upstream becomes gated (403 GatedRepo) -> upstream_restricted, local blobs preserved.
	env.mock.setRepo(&mockHFRepo{
		Kind:       upstream.KindModel,
		RepoID:     mockRepo.RepoID,
		StatusCode: http.StatusForbidden,
		ErrorCode:  "GatedRepo",
		ErrorMsg:   "Access to this repo is gated",
	})
	job403, err := env.svc.StartSync(ctx, repo.ID, db.JobTriggerManual)
	if err != nil {
		t.Fatalf("StartSync 403: %v", err)
	}
	_ = waitForJob(t, env.database, job403.ID)

	var after403 db.Repository
	_ = env.database.First(&after403, repo.ID).Error
	if after403.Status != db.RepoStatusUpstreamRestricted {
		t.Fatalf("expected status upstream_restricted on 403, got %s", after403.Status)
	}
	if got := readBlobBytes(t, env.blobStore, weight.sha256Hex()); !bytes.Equal(got, weight.Content) {
		t.Fatalf("local blob lost after 403 restriction")
	}

	// Verify ProtectedCount in dashboard stats.
	stats, err := env.svc.GetDashboardStats(ctx, "local")
	if err != nil {
		t.Fatalf("GetDashboardStats: %v", err)
	}
	if stats.ProtectedCount != 1 {
		t.Fatalf("expected ProtectedCount=1, got %d", stats.ProtectedCount)
	}
}

func TestSoftTakedownHoldApproveRollbackAndDeleteSnapshot(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	fileA := makeLFSFile("model-Q4_K_M-00001-of-00002.gguf", []byte("shard-one-bytes"))
	fileB := makeLFSFile("model-Q4_K_M-00002-of-00002.gguf", []byte("shard-two-bytes"))
	readmeV1 := makeGitFile("README.md", []byte("# v1"))

	sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/SoftTakedown-GGUF",
		SHA:    sha1,
		Files: map[string]mockFile{
			fileA.Path:    fileA,
			fileB.Path:    fileB,
			readmeV1.Path: readmeV1,
		},
	})

	repo, job1, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:      upstream.KindModel,
		RepoID:    "org/SoftTakedown-GGUF",
		Revision:  "main",
		Selection: classifier.SelectionSpec{Quants: []string{"Q4_K_M"}, IncludeMeta: true},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}
	if res := waitForJob(t, env.database, job1.ID); res.Status != db.JobStatusCompleted {
		t.Fatalf("initial sync failed: %s", res.ErrorMessage)
	}

	var refBefore db.RepoRef
	if err := env.database.Where("repository_id = ? AND ref_name = ?", repo.ID, "main").First(&refBefore).Error; err != nil {
		t.Fatalf("load ref before: %v", err)
	}
	snap1ID := refBefore.SnapshotID

	// Upstream pushes Commit 2 that drops fileB and replaces README.md + adds a new fileC.
	sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	readmeV2 := makeGitFile("README.md", []byte("# v2 — shard 2 removed"))
	fileC := makeGitFile("config.json", []byte(`{"v":2}`))
	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/SoftTakedown-GGUF",
		SHA:    sha2,
		Files: map[string]mockFile{
			fileA.Path:    fileA,
			readmeV2.Path: readmeV2,
			fileC.Path:    fileC,
		},
	})

	// 1. DryRunSync reports soft-takedown warning without mutating anything.
	dry, err := env.svc.DryRunSync(ctx, repo.ID)
	if err != nil {
		t.Fatalf("DryRunSync: %v", err)
	}
	if !dry.CommitChanged || !dry.SoftTakedownWarn || len(dry.DroppedFiles) != 1 || dry.DroppedFiles[0] != fileB.Path {
		t.Fatalf("unexpected DryRunResult: %+v", dry)
	}

	// 2. Sync holds RepoRef at snap1 and sets PendingSnapshotID + soft_takedown_review.
	job2, err := env.svc.StartSync(ctx, repo.ID, db.JobTriggerSchedule)
	if err != nil {
		t.Fatalf("StartSync commit 2: %v", err)
	}
	if res := waitForJob(t, env.database, job2.ID); res.Status != db.JobStatusCompleted {
		t.Fatalf("expected soft-takedown check job completed, got %s (%s)", res.Status, res.ErrorMessage)
	}

	var repoHeld db.Repository
	_ = env.database.First(&repoHeld, repo.ID).Error
	if repoHeld.Status != db.RepoStatusSoftTakedownReview {
		t.Fatalf("expected status soft_takedown_review, got %s", repoHeld.Status)
	}
	if repoHeld.LocalSHA != sha1 {
		t.Fatalf("LocalSHA must NOT advance during soft takedown: got %s, want %s", repoHeld.LocalSHA, sha1)
	}
	if repoHeld.UpstreamSHA != sha2 {
		t.Fatalf("expected UpstreamSHA=%s, got %s", sha2, repoHeld.UpstreamSHA)
	}

	var refHeld db.RepoRef
	_ = env.database.Where("repository_id = ? AND ref_name = ?", repo.ID, "main").First(&refHeld).Error
	if refHeld.SnapshotID != snap1ID {
		t.Fatalf("RepoRef.SnapshotID must stay pinned at %d, got %d", snap1ID, refHeld.SnapshotID)
	}
	if refHeld.PendingSnapshotID == nil || *refHeld.PendingSnapshotID == 0 {
		t.Fatalf("expected PendingSnapshotID to be set")
	}
	snap2ID := *refHeld.PendingSnapshotID

	// Dropped fileB's blob is still intact!
	if got := readBlobBytes(t, env.blobStore, fileB.sha256Hex()); !bytes.Equal(got, fileB.Content) {
		t.Fatalf("preserved blob for dropped fileB corrupted")
	}

	// 3. ApproveSoftTakedown advances RepoRef to snap2, clears PendingSnapshotID, and syncs new files.
	approvedRepo, err := env.svc.ApproveSoftTakedown(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ApproveSoftTakedown: %v", err)
	}
	if approvedRepo.LocalSHA != sha2 {
		t.Fatalf("expected LocalSHA=%s after approve, got %s", sha2, approvedRepo.LocalSHA)
	}
	// Wait for the triggered sync of new files (readmeV2, fileC) to finish.
	env.svc.Wait()

	var refAfter db.RepoRef
	_ = env.database.Where("repository_id = ? AND ref_name = ?", repo.ID, "main").First(&refAfter).Error
	if refAfter.SnapshotID != snap2ID || refAfter.PendingSnapshotID != nil {
		t.Fatalf("expected ref advanced to %d with nil pending, got %+v", snap2ID, refAfter)
	}
	if got := readBlobBytes(t, env.blobStore, fileC.sha256Hex()); !bytes.Equal(got, fileC.Content) {
		t.Fatalf("expected newly synced fileC blob after approve")
	}

	// 4. DeleteSnapshot refuses deleting the active snapshot (snap2ID).
	if err := env.svc.DeleteSnapshot(ctx, repo.ID, snap2ID); !errors.Is(err, ErrActiveSnapshot) {
		t.Fatalf("expected ErrActiveSnapshot deleting active snapshot, got %v", err)
	}

	// 5. RollbackSnapshot pins back to snap1ID, then DeleteSnapshot succeeds on snap2ID.
	rolled, err := env.svc.RollbackSnapshot(ctx, repo.ID, snap1ID)
	if err != nil {
		t.Fatalf("RollbackSnapshot: %v", err)
	}
	if rolled.LocalSHA != sha1 {
		t.Fatalf("expected LocalSHA=%s after rollback, got %s", sha1, rolled.LocalSHA)
	}
	if err := env.svc.DeleteSnapshot(ctx, repo.ID, snap2ID); err != nil {
		t.Fatalf("DeleteSnapshot inactive snap2: %v", err)
	}
}

func TestUnchangedBlobDedupAcrossCommits(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	weight := makeLFSFile("model-Q4_K_M.gguf", bytes.Repeat([]byte("W"), 16384))
	cfg := makeGitFile("config.json", []byte(`{"hidden_size":4096}`))
	readmeV1 := makeGitFile("README.md", []byte("# v1"))

	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/Dedup-GGUF",
		SHA:    "cccccccccccccccccccccccccccccccccccccccc",
		Files: map[string]mockFile{
			weight.Path:   weight,
			cfg.Path:      cfg,
			readmeV1.Path: readmeV1,
		},
	})

	repo, job1, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:      upstream.KindModel,
		RepoID:    "org/Dedup-GGUF",
		Revision:  "main",
		Selection: classifier.SelectionSpec{AllFiles: true},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}
	if res := waitForJob(t, env.database, job1.ID); res.Status != db.JobStatusCompleted {
		t.Fatalf("initial sync failed: %s", res.ErrorMessage)
	}

	// Reset hit counters and push Commit 2 where weight & config.json are UNCHANGED,
	// README.md is updated, and tokenizer.json is newly added.
	env.mock.resetHits()

	readmeV2 := makeGitFile("README.md", []byte("# v2 updated docs"))
	tokenizer := makeGitFile("tokenizer.json", []byte(`{"version":"1.0"}`))
	sha2 := "dddddddddddddddddddddddddddddddddddddddd"

	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/Dedup-GGUF",
		SHA:    sha2,
		Files: map[string]mockFile{
			weight.Path:    weight, // unchanged LFS SHA-256
			cfg.Path:       cfg,    // unchanged non-LFS git OID + size
			readmeV2.Path:  readmeV2,
			tokenizer.Path: tokenizer,
		},
	})

	// DryRun should report 2 reused files and 2 files to download.
	dry, err := env.svc.DryRunSync(ctx, repo.ID)
	if err != nil {
		t.Fatalf("DryRunSync: %v", err)
	}
	if len(dry.ReusedFiles) != 2 || len(dry.FilesToDownload) != 2 {
		t.Fatalf("expected 2 reused and 2 to download, got reused=%v download=%v", dry.ReusedFiles, dry.FilesToDownload)
	}

	env.mock.resetHits()
	job2, err := env.svc.StartSync(ctx, repo.ID, db.JobTriggerManual)
	if err != nil {
		t.Fatalf("StartSync commit 2: %v", err)
	}
	if res := waitForJob(t, env.database, job2.ID); res.Status != db.JobStatusCompleted {
		t.Fatalf("commit 2 sync failed: %s", res.ErrorMessage)
	}

	// Zero re-download for unchanged LFS weight and unchanged config.json!
	if h := env.mock.hitCount("org/Dedup-GGUF", weight.Path); h != 0 {
		t.Fatalf("expected 0 downloads for unchanged LFS weight, got %d", h)
	}
	if h := env.mock.hitCount("org/Dedup-GGUF", cfg.Path); h != 0 {
		t.Fatalf("expected 0 downloads for unchanged config.json, got %d", h)
	}
	if h := env.mock.hitCount("org/Dedup-GGUF", tokenizer.Path); h != 1 {
		t.Fatalf("expected 1 download for new tokenizer.json, got %d", h)
	}

	var gotRepo db.Repository
	_ = env.database.First(&gotRepo, repo.ID).Error
	if gotRepo.LocalSHA != sha2 || gotRepo.Status != db.RepoStatusSynced {
		t.Fatalf("expected repo synced at %s, got status=%s sha=%s", sha2, gotRepo.Status, gotRepo.LocalSHA)
	}
}

func TestSelectionNarrowingDetachAndGC(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	q4 := makeLFSFile("model-Q4_K_M.gguf", bytes.Repeat([]byte("4"), 4096))
	q8 := makeLFSFile("model-Q8_0.gguf", bytes.Repeat([]byte("8"), 8192))
	readme := makeGitFile("README.md", []byte("# Two quants"))

	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/GC-GGUF",
		SHA:    "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		Files: map[string]mockFile{
			q4.Path:     q4,
			q8.Path:     q8,
			readme.Path: readme,
		},
	})

	repo, job1, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:     upstream.KindModel,
		RepoID:   "org/GC-GGUF",
		Revision: "main",
		Selection: classifier.SelectionSpec{
			Quants:      []string{"Q4_K_M", "Q8_0"},
			IncludeMeta: true,
		},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}
	if res := waitForJob(t, env.database, job1.ID); res.Status != db.JobStatusCompleted {
		t.Fatalf("initial sync failed: %s", res.ErrorMessage)
	}

	// Narrow selection to Q4_K_M only with DetachDeselected=true.
	narrowSpec := classifier.SelectionSpec{
		Quants:      []string{"Q4_K_M"},
		IncludeMeta: true,
	}
	updated, err := env.svc.UpdateMirrorSettings(ctx, repo.ID, UpdateMirrorRequest{
		Selection:        &narrowSpec,
		DetachDeselected: true,
	})
	if err != nil {
		t.Fatalf("UpdateMirrorSettings: %v", err)
	}

	wantRemaining := int64(len(q4.Content) + len(readme.Content))
	if updated.StoredBytes != wantRemaining || updated.TotalSelectedBytes != wantRemaining {
		t.Fatalf("expected StoredBytes=TotalSelectedBytes=%d, got stored=%d selected=%d",
			wantRemaining, updated.StoredBytes, updated.TotalSelectedBytes)
	}

	// Verify q8 FileEntry is now remote with nil BlobSHA256.
	var q8Entry db.FileEntry
	if err := env.database.Where("path = ?", q8.Path).First(&q8Entry).Error; err != nil {
		t.Fatalf("query q8 entry: %v", err)
	}
	if q8Entry.State != db.FileStateRemote || q8Entry.BlobSHA256 != nil || q8Entry.Selected {
		t.Fatalf("expected detached q8 entry remote/nil/unselected, got %+v", q8Entry)
	}

	// RunGC must delete only the unreferenced Q8_0 blob!
	gcRes, err := env.svc.RunGC(ctx)
	if err != nil {
		t.Fatalf("RunGC: %v", err)
	}
	if gcRes.DeletedBlobs != 1 || gcRes.FreedBytes != int64(len(q8.Content)) {
		t.Fatalf("expected GC to delete 1 blob (%d bytes), got %+v", len(q8.Content), gcRes)
	}

	// Verify Q8_0 blob is gone from BlobStore while Q4_K_M & README remain intact.
	if _, err := env.blobStore.Stat(ctx, store.KeyForSHA256(q8.sha256Hex())); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected q8 blob deleted from store, got err=%v", err)
	}
	if got := readBlobBytes(t, env.blobStore, q4.sha256Hex()); !bytes.Equal(got, q4.Content) {
		t.Fatalf("q4 blob should remain intact after GC")
	}

	// DeleteRepository with deleteBlobs=true removes remaining blobs via GC.
	if err := env.svc.DeleteRepository(ctx, repo.ID, true); err != nil {
		t.Fatalf("DeleteRepository: %v", err)
	}
	keys, err := env.blobStore.ListKeys(ctx, "blobs/")
	if err != nil {
		t.Fatalf("list keys after DeleteRepository: %v", err)
	}
	if len(keys) != 0 {
		t.Fatalf("expected 0 blobs remaining after DeleteRepository(deleteBlobs=true), got %v", keys)
	}
}

func TestCancelRunningJob(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	weight := makeLFSFile("slow-Q4_K_M.gguf", []byte("slow-transfer"))
	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/Cancel-GGUF",
		SHA:    "ffffffffffffffffffffffffffffffffffffffff",
		Files: map[string]mockFile{
			weight.Path: weight,
		},
	})

	blockCh := make(chan struct{})
	env.mock.setBlock("org/Cancel-GGUF", weight.Path, blockCh)

	_, job, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:      upstream.KindModel,
		RepoID:    "org/Cancel-GGUF",
		Revision:  "main",
		Selection: classifier.SelectionSpec{AllFiles: true},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}

	// Give worker a moment to enter the blocked download, then cancel.
	time.Sleep(40 * time.Millisecond)
	canceled, err := env.svc.CancelJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("CancelJob: %v", err)
	}
	if canceled.Status != db.JobStatusCanceled {
		t.Fatalf("expected job status canceled, got %s", canceled.Status)
	}

	close(blockCh)
	env.svc.Wait()

	var finalJob db.SyncJob
	_ = env.database.First(&finalJob, job.ID).Error
	if finalJob.Status != db.JobStatusCanceled {
		t.Fatalf("expected final job status canceled, got %s", finalJob.Status)
	}
}

func TestPauseAndResumeJob(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	weight := makeLFSFile("resumable-Q4_K_M.gguf", []byte("resumable-transfer-payload"))
	env.mock.setRepo(&mockHFRepo{
		Kind:   upstream.KindModel,
		RepoID: "org/PauseResume-GGUF",
		SHA:    "1212121212121212121212121212121212121212",
		Files: map[string]mockFile{
			weight.Path: weight,
		},
	})

	blockCh := make(chan struct{})
	env.mock.setBlock("org/PauseResume-GGUF", weight.Path, blockCh)

	_, job, err := env.svc.CreateOrUpdateMirror(ctx, CreateMirrorRequest{
		Kind:      upstream.KindModel,
		RepoID:    "org/PauseResume-GGUF",
		Revision:  "main",
		Selection: classifier.SelectionSpec{AllFiles: true},
		StartSync: true,
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}

	// Let worker enter the blocked download, then pause.
	time.Sleep(40 * time.Millisecond)
	paused, err := env.svc.PauseJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("PauseJob: %v", err)
	}
	if paused.Status != db.JobStatusPaused {
		t.Fatalf("expected job status paused, got %s", paused.Status)
	}

	// Unblock stream and wait for the paused worker to exit cleanly.
	close(blockCh)
	env.svc.Wait()

	var afterPause db.SyncJob
	_ = env.database.First(&afterPause, job.ID).Error
	if afterPause.Status != db.JobStatusPaused {
		t.Fatalf("expected persisted status paused after worker exit, got %s", afterPause.Status)
	}

	// Resume the paused job and confirm it completes cleanly.
	resumed, err := env.svc.ResumeJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("ResumeJob: %v", err)
	}
	if resumed.Status != db.JobStatusQueued && resumed.Status != db.JobStatusRunning {
		t.Fatalf("expected resumed job queued/running, got %s", resumed.Status)
	}

	finalJob := waitForJob(t, env.database, job.ID)
	if finalJob.Status != db.JobStatusCompleted {
		t.Fatalf("expected resumed job completed, got %s (%s)", finalJob.Status, finalJob.ErrorMessage)
	}
	if got := readBlobBytes(t, env.blobStore, weight.sha256Hex()); !bytes.Equal(got, weight.Content) {
		t.Fatalf("expected committed blob after resume")
	}
}
