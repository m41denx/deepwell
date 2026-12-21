package hfapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/m41den/deepwell/internal/auth"
	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/pullthrough"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
)

type testEnv struct {
	db       *db.Database
	vault    *crypto.Vault
	store    store.BlobStore
	authSvc  *auth.Service
	resolver *pullthrough.Resolver
	handler  *Handler
	adminTok string
	readTok  string
}

func setupTestEnv(t *testing.T, upstreamServer *httptest.Server) *testEnv {
	t.Helper()
	dir := t.TempDir()

	vault, err := crypto.NewVault(dir, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	database, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	blobStore, err := store.NewLocal(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatalf("store.NewLocal: %v", err)
	}

	authSvc := auth.NewService(database, vault)
	user, err := authSvc.BootstrapAdmin(context.Background(), "alice", "secret123")
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	adminTok, _, err := authSvc.CreateToken(context.Background(), user.ID, "ci-admin", db.TokenScopeAdmin, 0)
	if err != nil {
		t.Fatalf("CreateToken admin: %v", err)
	}
	readTok, _, err := authSvc.CreateToken(context.Background(), user.ID, "lan-reader", db.TokenScopeRead, 0)
	if err != nil {
		t.Fatalf("CreateToken read: %v", err)
	}

	var upClient upstream.UpstreamClient
	if upstreamServer != nil {
		upURL := upstreamServer.URL
		_, err = database.SaveRuntimeSettings(context.Background(), vault, db.RuntimeSettingsUpdate{
			UpstreamURL: &upURL,
		})
		if err != nil {
			t.Fatalf("SaveRuntimeSettings: %v", err)
		}
		upClient = upstream.NewHTTPClient(upstream.Options{
			ConfigProvider: func(ctx context.Context) (string, string, error) {
				return database.GetUpstreamCredentials(ctx, vault)
			},
		})
	}

	resolver := pullthrough.NewResolver(pullthrough.Options{
		DB:         database,
		Vault:      vault,
		Store:      blobStore,
		Upstream:   upClient,
		Classifier: classifier.New(),
		Events:     events.NewHub(),
		SpoolDir:   filepath.Join(dir, "spool"),
	})

	h := NewHandler(Options{
		DB:       database,
		Vault:    vault,
		Auth:     authSvc,
		Resolver: resolver,
	})

	return &testEnv{
		db:       database,
		vault:    vault,
		store:    blobStore,
		authSvc:  authSvc,
		resolver: resolver,
		handler:  h,
		adminTok: adminTok,
		readTok:  readTok,
	}
}

func seedBlob(t *testing.T, env *testEnv, data []byte, ct string) db.Blob {
	t.Helper()
	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])
	key := store.KeyForSHA256(shaHex)
	if _, err := env.store.PutStream(context.Background(), key, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatalf("PutStream: %v", err)
	}
	b := db.Blob{
		SHA256:      shaHex,
		StorageKey:  key,
		Size:        int64(len(data)),
		ContentType: ct,
		RefCount:    1,
	}
	if err := env.db.Create(&b).Error; err != nil {
		t.Fatalf("create blob row: %v", err)
	}
	return b
}

func TestWhoamiV2(t *testing.T) {
	env := setupTestEnv(t, nil)

	t.Run("anonymous returns 401", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/whoami-v2", nil)
		env.handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if got := rec.Header().Get("X-Error-Message"); got != invalidCredentialsMessage {
			t.Fatalf("X-Error-Message = %q, want %q", got, invalidCredentialsMessage)
		}
	})

	t.Run("invalid bearer returns 401 with exact HF error header", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/whoami-v2", nil)
		req.Header.Set("Authorization", "Bearer dw_bogus_invalid_token")
		env.handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if got := rec.Header().Get("X-Error-Message"); got != "Invalid credentials in Authorization header" {
			t.Fatalf("X-Error-Message = %q", got)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode json: %v", err)
		}
		if body["error"] != "Invalid credentials in Authorization header" {
			t.Fatalf("error = %q", body["error"])
		}
	})

	t.Run("valid read dw_ token returns 200 with access_token auth block", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/whoami-v2", nil)
		req.Header.Set("Authorization", "Bearer "+env.readTok)
		env.handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var body struct {
			Type string `json:"type"`
			Name string `json:"name"`
			Auth struct {
				Type        string `json:"type"`
				AccessToken struct {
					DisplayName string `json:"displayName"`
					Role        string `json:"role"`
				} `json:"accessToken"`
			} `json:"auth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body.Type != "user" || body.Name != "alice" {
			t.Fatalf("unexpected user: %+v", body)
		}
		if body.Auth.Type != "access_token" || body.Auth.AccessToken.Role != "read" || body.Auth.AccessToken.DisplayName != "lan-reader" {
			t.Fatalf("unexpected auth block: %+v", body.Auth)
		}
	})
}

func TestListModelsAndDatasets(t *testing.T) {
	env := setupTestEnv(t, nil)

	repos := []db.Repository{
		{Kind: db.RepoKindModel, RepoID: "unsloth/Qwen3-GGUF", DefaultRevision: "main", Origin: db.RepoOriginCurated, Status: db.RepoStatusSynced, LocalSHA: "1111111111111111111111111111111111111111"},
		{Kind: db.RepoKindModel, RepoID: "bartowski/Llama-3-GGUF", DefaultRevision: "main", Origin: db.RepoOriginCurated, Status: db.RepoStatusSynced, LocalSHA: "2222222222222222222222222222222222222222"},
		{Kind: db.RepoKindDataset, RepoID: "allenai/dolma-sample", DefaultRevision: "main", Origin: db.RepoOriginCurated, Status: db.RepoStatusSynced, LocalSHA: "3333333333333333333333333333333333333333"},
	}
	for i := range repos {
		if err := env.db.Create(&repos[i]).Error; err != nil {
			t.Fatalf("seed repo: %v", err)
		}
	}

	// List models with search & limit
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/models?search=qwen&limit=1", nil)
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var models []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &models); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(models) != 1 || models[0]["id"] != "unsloth/Qwen3-GGUF" {
		t.Fatalf("unexpected models: %+v", models)
	}
	if lm, _ := models[0]["lastModified"].(string); !strings.HasSuffix(lm, "Z") {
		t.Fatalf("lastModified = %q, expected UTC Z suffix", lm)
	}

	// List datasets
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/datasets", nil)
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var datasets []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &datasets); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(datasets) != 1 || datasets[0]["id"] != "allenai/dolma-sample" {
		t.Fatalf("unexpected datasets: %+v", datasets)
	}

	// Disable anonymous HF reads -> 401 anon, 200 with bearer token
	f := false
	if _, err := env.db.SaveRuntimeSettings(context.Background(), env.vault, db.RuntimeSettingsUpdate{
		AllowAnonymousHFRead: &f,
	}); err != nil {
		t.Fatalf("SaveRuntimeSettings: %v", err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/models", nil)
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anon status with allow_anonymous_hf_read=false = %d, want 401", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/models", nil)
	req.Header.Set("Authorization", "Bearer "+env.readTok)
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth status = %d, want 200", rec.Code)
	}
}

func TestPartialMirrorVisibility_Head200_Get409_PathsInfo_Tree_Refs_Xet404(t *testing.T) {
	env := setupTestEnv(t, nil)

	const commitSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const convertSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const prSHA = "cccccccccccccccccccccccccccccccccccccccc"

	readmeData := []byte("---\nlicense: apache-2.0\ntags:\n  - gguf\n---\n# Qwen3\n")
	readmeBlob := seedBlob(t, env, readmeData, "text/markdown; charset=utf-8")

	weightData := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	weightBlob := seedBlob(t, env, weightData, "application/octet-stream")

	repo := db.Repository{
		Kind:                       db.RepoKindModel,
		RepoID:                     "unsloth/Qwen3-GGUF",
		DefaultRevision:            "main",
		Origin:                     db.RepoOriginCurated,
		Status:                     db.RepoStatusPartial,
		AllowPullThroughUnselected: false,
		LocalSHA:                   commitSHA,
		UpstreamSHA:                commitSHA,
	}
	if err := env.db.Create(&repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}

	rawInfo := `{"id":"unsloth/Qwen3-GGUF","sha":"` + commitSHA + `","lastModified":"2026-12-20T12:00:00+00:00","xetHash":"should-be-stripped","tags":["gguf","qwen3"],"siblings":[{"rfilename":"ghost.gguf"}]}`
	snap := db.Snapshot{
		RepositoryID:  repo.ID,
		CommitSHA:     commitSHA,
		RawInfoJSON:   rawInfo,
		ReadmeContent: string(readmeData),
	}
	if err := env.db.Create(&snap).Error; err != nil {
		t.Fatalf("create snap: %v", err)
	}

	convertSnap := db.Snapshot{
		RepositoryID: repo.ID,
		CommitSHA:    convertSHA,
	}
	if err := env.db.Create(&convertSnap).Error; err != nil {
		t.Fatalf("create convert snap: %v", err)
	}

	prSnap := db.Snapshot{
		RepositoryID: repo.ID,
		CommitSHA:    prSHA,
	}
	if err := env.db.Create(&prSnap).Error; err != nil {
		t.Fatalf("create pr snap: %v", err)
	}

	now := time.Now().UTC()
	refs := []db.RepoRef{
		{RepositoryID: repo.ID, RefName: "main", SnapshotID: snap.ID, Tracked: true, CheckedAt: &now},
		{RepositoryID: repo.ID, RefName: "refs/tags/v1.0", SnapshotID: snap.ID, Tracked: true, CheckedAt: &now},
		{RepositoryID: repo.ID, RefName: "refs/convert/parquet", SnapshotID: convertSnap.ID, Tracked: true, CheckedAt: &now},
		{RepositoryID: repo.ID, RefName: "refs/pr/42", SnapshotID: prSnap.ID, Tracked: true, CheckedAt: &now},
	}
	for i := range refs {
		if err := env.db.Create(&refs[i]).Error; err != nil {
			t.Fatalf("create ref: %v", err)
		}
	}

	readmeSHA := readmeBlob.SHA256
	weightSHA := weightBlob.SHA256
	entries := []db.FileEntry{
		{
			SnapshotID: snap.ID, Path: "README.md", Size: int64(len(readmeData)),
			OID: readmeSHA, LFS: false, BlobSHA256: &readmeSHA, State: db.FileStatePresent, Selected: true,
		},
		{
			SnapshotID: snap.ID, Path: "UD-Q4_K_XL/model-00001-of-00002.gguf", Size: int64(len(weightData)),
			OID: weightSHA, LFS: true, BlobSHA256: &weightSHA, State: db.FileStatePresent, Selected: true,
		},
		{
			SnapshotID: snap.ID, Path: "Q8_0/model-Q8_0.gguf", Size: 4096,
			OID: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", LFS: true, BlobSHA256: nil, State: db.FileStateRemote, Selected: false,
		},
		{
			SnapshotID: snap.ID, Path: "huge-60gb.gguf", Size: 60_000_000_000,
			OID: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", LFS: true, BlobSHA256: nil, State: db.FileStateRemote, Selected: false,
		},
		// File under refs/convert/parquet
		{
			SnapshotID: convertSnap.ID, Path: "default/train/0000.parquet", Size: int64(len(weightData)),
			OID: weightSHA, LFS: true, BlobSHA256: &weightSHA, State: db.FileStatePresent, Selected: true,
		},
		// File under refs/pr/42
		{
			SnapshotID: prSnap.ID, Path: "pr-file.txt", Size: int64(len(readmeData)),
			OID: readmeSHA, LFS: false, BlobSHA256: &readmeSHA, State: db.FileStatePresent, Selected: true,
		},
	}
	for i := range entries {
		if err := env.db.Create(&entries[i]).Error; err != nil {
			t.Fatalf("create file entry: %v", err)
		}
	}

	t.Run("repo info builds dynamic siblings from present files only, UTC Z, cardData, no xetHash", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/models/unsloth/Qwen3-GGUF", nil)
		env.handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("X-Repo-Commit"); got != commitSHA {
			t.Fatalf("X-Repo-Commit = %q, want %q", got, commitSHA)
		}

		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if _, hasXet := body["xetHash"]; hasXet {
			t.Fatal("xetHash must be stripped from repo info")
		}
		lm, _ := body["lastModified"].(string)
		if !strings.HasSuffix(lm, "Z") || strings.Contains(lm, "+00:00") {
			t.Fatalf("lastModified = %q, want UTC Z format", lm)
		}
		if body["sha"] != commitSHA {
			t.Fatalf("sha = %v, want %s", body["sha"], commitSHA)
		}
		cardData, ok := body["cardData"].(map[string]any)
		if !ok || cardData["license"] != "apache-2.0" {
			t.Fatalf("expected cardData from README frontmatter, got %#v", body["cardData"])
		}
		sibs, _ := body["siblings"].([]any)
		if len(sibs) != 2 {
			t.Fatalf("siblings count = %d, want 2 (present only): %+v", len(sibs), sibs)
		}
	})

	t.Run("tree non-recursive and recursive", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/models/unsloth/Qwen3-GGUF/tree/main", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var nonRec []hfTreeEntry
		if err := json.Unmarshal(rec.Body.Bytes(), &nonRec); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(nonRec) != 2 {
			t.Fatalf("non-recursive tree = %+v, want README.md and UD-Q4_K_XL dir", nonRec)
		}
		if nonRec[0].Path != "README.md" || nonRec[0].Type != "file" || nonRec[1].Path != "UD-Q4_K_XL" || nonRec[1].Type != "directory" {
			t.Fatalf("unexpected non-recursive tree entries: %+v", nonRec)
		}

		// Recursive
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/models/unsloth/Qwen3-GGUF/tree/main?recursive=1", nil)
		env.handler.ServeHTTP(rec, req)
		var recEntries []hfTreeEntry
		if err := json.Unmarshal(rec.Body.Bytes(), &recEntries); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(recEntries) != 2 || recEntries[1].Path != "UD-Q4_K_XL/model-00001-of-00002.gguf" || recEntries[1].LFS == nil {
			t.Fatalf("unexpected recursive tree entries: %+v", recEntries)
		}
	})

	t.Run("escaped refs%2Fconvert%2Fparquet and unencoded refs/convert/parquet + refs/pr/42", func(t *testing.T) {
		// Encoded revision info
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/models/unsloth/Qwen3-GGUF/revision/refs%2Fconvert%2Fparquet", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("encoded revision status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Repo-Commit") != convertSHA {
			t.Fatalf("X-Repo-Commit = %q, want %q", rec.Header().Get("X-Repo-Commit"), convertSHA)
		}

		// Unencoded 3-segment tree
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/models/unsloth/Qwen3-GGUF/tree/refs/convert/parquet/default/train?recursive=1", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("unencoded tree status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var tree []hfTreeEntry
		_ = json.Unmarshal(rec.Body.Bytes(), &tree)
		if len(tree) != 1 || tree[0].Path != "default/train/0000.parquet" {
			t.Fatalf("unexpected convert tree: %+v", tree)
		}

		// Encoded resolve
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/unsloth/Qwen3-GGUF/resolve/refs%2Fconvert%2Fparquet/default/train/0000.parquet", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != string(weightData) {
			t.Fatalf("encoded resolve status=%d body=%q", rec.Code, rec.Body.String())
		}

		// Unencoded refs/pr/42 resolve
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/unsloth/Qwen3-GGUF/resolve/refs/pr/42/pr-file.txt", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != string(readmeData) {
			t.Fatalf("unencoded pr resolve status=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("paths-info accepts JSON, form paths, and form paths[]", func(t *testing.T) {
		// 1. JSON
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/models/unsloth/Qwen3-GGUF/paths-info/main",
			strings.NewReader(`{"paths":["README.md","Q8_0/model-Q8_0.gguf"]}`))
		req.Header.Set("Content-Type", "application/json")
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("json paths-info status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var items []hfTreeEntry
		_ = json.Unmarshal(rec.Body.Bytes(), &items)
		if len(items) != 1 || items[0].Path != "README.md" {
			t.Fatalf("json paths-info = %+v, want only present README.md", items)
		}

		// 2. Form-urlencoded paths
		form := url.Values{}
		form.Add("paths", "README.md")
		form.Add("paths", "UD-Q4_K_XL/model-00001-of-00002.gguf")
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/models/unsloth/Qwen3-GGUF/paths-info/main",
			strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("form paths status = %d", rec.Code)
		}
		items = nil
		_ = json.Unmarshal(rec.Body.Bytes(), &items)
		if len(items) != 2 {
			t.Fatalf("form paths count = %d, want 2: %+v", len(items), items)
		}

		// 3. Form-urlencoded paths[]
		formBracket := url.Values{}
		formBracket.Add("paths[]", "UD-Q4_K_XL/model-00001-of-00002.gguf")
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/models/unsloth/Qwen3-GGUF/paths-info/main",
			strings.NewReader(formBracket.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("form paths[] status = %d", rec.Code)
		}
		items = nil
		_ = json.Unmarshal(rec.Body.Bytes(), &items)
		if len(items) != 1 || items[0].Path != "UD-Q4_K_XL/model-00001-of-00002.gguf" {
			t.Fatalf("form paths[] = %+v", items)
		}
	})

	t.Run("refs lists branches, tags, converts", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/models/unsloth/Qwen3-GGUF/refs", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("refs status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var refsResp hfRefsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &refsResp); err != nil {
			t.Fatalf("unmarshal refs: %v", err)
		}
		if len(refsResp.Branches) < 1 || len(refsResp.Tags) != 1 || len(refsResp.Converts) != 1 {
			t.Fatalf("unexpected refs: %+v", refsResp)
		}
		if refsResp.Converts[0].Name != "parquet" || refsResp.Converts[0].TargetCommit != convertSHA {
			t.Fatalf("unexpected convert ref: %+v", refsResp.Converts[0])
		}
	})

	t.Run("xet-read-token explicitly returns 404", func(t *testing.T) {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(method, "/api/models/unsloth/Qwen3-GGUF/xet-read-token/main", nil)
			env.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s xet-read-token status = %d, want 404", method, rec.Code)
			}
			for k := range rec.Header() {
				if strings.HasPrefix(strings.ToLower(k), "x-xet-") {
					t.Fatalf("unexpected Xet header %s", k)
				}
			}
		}
	})

	t.Run("HEAD on absent in-tree file returns 200 OK with metadata headers, GET returns 409 Conflict", func(t *testing.T) {
		// HEAD on absent in-tree file -> 200 OK (prevents huggingface_hub permanent negative caching)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodHead, "/unsloth/Qwen3-GGUF/resolve/main/Q8_0/model-Q8_0.gguf", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HEAD absent status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("X-Repo-Commit") != commitSHA {
			t.Fatalf("X-Repo-Commit = %q", rec.Header().Get("X-Repo-Commit"))
		}
		if rec.Header().Get("ETag") != `"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"` {
			t.Fatalf("ETag = %q", rec.Header().Get("ETag"))
		}
		if rec.Header().Get("X-Linked-Etag") != rec.Header().Get("ETag") {
			t.Fatalf("X-Linked-Etag = %q", rec.Header().Get("X-Linked-Etag"))
		}
		if rec.Header().Get("X-Linked-Size") != "4096" {
			t.Fatalf("X-Linked-Size = %q, want 4096", rec.Header().Get("X-Linked-Size"))
		}
		if rec.Header().Get("Accept-Ranges") != "bytes" {
			t.Fatalf("Accept-Ranges = %q", rec.Header().Get("Accept-Ranges"))
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("X-Content-Type-Options = %q", rec.Header().Get("X-Content-Type-Options"))
		}
		if !strings.Contains(rec.Header().Get("Content-Disposition"), "model-Q8_0.gguf") {
			t.Fatalf("Content-Disposition = %q", rec.Header().Get("Content-Disposition"))
		}
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("Content-Encoding must be empty, got %q", rec.Header().Get("Content-Encoding"))
		}

		// HEAD on >50GB file omits X-Linked-Size
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodHead, "/unsloth/Qwen3-GGUF/resolve/main/huge-60gb.gguf", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HEAD >50GB status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("X-Linked-Size"); got != "" {
			t.Fatalf("X-Linked-Size must be omitted for >50GB files, got %q", got)
		}

		// GET on absent in-tree file with pull-through off -> 409 Conflict
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/unsloth/Qwen3-GGUF/resolve/main/Q8_0/model-Q8_0.gguf", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("GET absent status = %d, want 409", rec.Code)
		}
		if rec.Header().Get("X-Error-Code") != "EntryNotFound" {
			t.Fatalf("X-Error-Code = %q, want EntryNotFound", rec.Header().Get("X-Error-Code"))
		}
		if rec.Header().Get("X-Repo-Commit") != commitSHA {
			t.Fatalf("X-Repo-Commit = %q, want %q", rec.Header().Get("X-Repo-Commit"), commitSHA)
		}
		if rec.Header().Get("X-Error-Message") == "" {
			t.Fatal("X-Error-Message must be set on 409")
		}
		var errBody map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["error"] == "" {
			t.Fatalf("expected JSON error body, got %s", rec.Body.String())
		}
	})

	t.Run("GET present file supports 200, 206 ranges (closed/open/suffix), 416, and /raw/ alias", func(t *testing.T) {
		// Full 200 via /raw/ alias
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/unsloth/Qwen3-GGUF/raw/main/UD-Q4_K_XL/model-00001-of-00002.gguf", nil)
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != string(weightData) {
			t.Fatalf("raw 200 status=%d body=%q", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("unexpected Content-Encoding: %q", rec.Header().Get("Content-Encoding"))
		}

		// Closed Range 206
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/unsloth/Qwen3-GGUF/resolve/main/UD-Q4_K_XL/model-00001-of-00002.gguf", nil)
		req.Header.Set("Range", "bytes=0-9")
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("range 0-9 status = %d, want 206", rec.Code)
		}
		if rec.Body.String() != "0123456789" {
			t.Fatalf("range 0-9 body = %q", rec.Body.String())
		}
		if got := rec.Header().Get("Content-Range"); got != fmt.Sprintf("bytes 0-9/%d", len(weightData)) {
			t.Fatalf("Content-Range = %q", got)
		}

		// Suffix Range 206
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/unsloth/Qwen3-GGUF/resolve/main/UD-Q4_K_XL/model-00001-of-00002.gguf", nil)
		req.Header.Set("Range", "bytes=-5")
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusPartialContent || rec.Body.String() != "VWXYZ" {
			t.Fatalf("suffix range status=%d body=%q", rec.Code, rec.Body.String())
		}

		// Invalid Range 416
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/unsloth/Qwen3-GGUF/resolve/main/UD-Q4_K_XL/model-00001-of-00002.gguf", nil)
		req.Header.Set("Range", "bytes=9999-")
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("invalid range status = %d, want 416", rec.Code)
		}
		if got := rec.Header().Get("Content-Range"); got != fmt.Sprintf("bytes */%d", len(weightData)) {
			t.Fatalf("416 Content-Range = %q", got)
		}
	})
}

func TestPullThroughStreaming200And206(t *testing.T) {
	payload := []byte("HELLO_PULLTHROUGH_STREAMING_GGUF_BYTES_0123456789")
	sum := sha256.Sum256(payload)
	payloadSHA := hex.EncodeToString(sum[:])
	const commitSHA = "fedcba9876543210fedcba9876543210fedcba98"

	mockHF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/datasets/org/ds/revision/main" || r.URL.Path == "/api/datasets/org/ds":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           "org/ds",
				"sha":          commitSHA,
				"private":      false,
				"gated":        false,
				"lastModified": "2026-12-21T01:02:03.000Z",
			})
		case r.URL.Path == "/api/datasets/org/ds/tree/"+commitSHA:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"type": "file",
					"path": "data/train-00000-of-00001.parquet",
					"oid":  payloadSHA,
					"size": len(payload),
					"lfs": map[string]any{
						"oid":         payloadSHA,
						"size":        len(payload),
						"pointerSize": 135,
					},
				},
			})
		case r.URL.Path == "/datasets/org/ds/resolve/"+commitSHA+"/README.md":
			http.NotFound(w, r)
		case r.URL.Path == "/datasets/org/ds/resolve/"+commitSHA+"/data/train-00000-of-00001.parquet":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("ETag", `"`+payloadSHA+`"`)
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, bytes.NewReader(payload))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockHF.Close()

	env := setupTestEnv(t, mockHF)
	ptEnabled := true
	allowAnonPT := true
	allowlist := []string{"org/*"}
	if _, err := env.db.SaveRuntimeSettings(context.Background(), env.vault, db.RuntimeSettingsUpdate{
		PullThroughEnabled:        &ptEnabled,
		PullThroughAllowlist:      &allowlist,
		AllowAnonymousPullThrough: &allowAnonPT,
	}); err != nil {
		t.Fatalf("SaveRuntimeSettings: %v", err)
	}

	// Phase 1: repo info exposes full tree because pull-through applies
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/datasets/org/ds", nil)
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Phase-1 dataset info status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var info map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	sibs, _ := info["siblings"].([]any)
	if len(sibs) != 1 {
		t.Fatalf("pull-through siblings count = %d, want 1", len(sibs))
	}

	// Phase 2: ranged GET streams 206 live while caching full file
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/datasets/org/ds/resolve/main/data/train-00000-of-00001.parquet", nil)
	req.Header.Set("Range", "bytes=6-16")
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("pull-through range status = %d, want 206; body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "PULLTHROUGH" {
		t.Fatalf("pull-through range body = %q, want PULLTHROUGH", rec.Body.String())
	}
	if rec.Header().Get("X-Repo-Commit") != commitSHA {
		t.Fatalf("X-Repo-Commit = %q", rec.Header().Get("X-Repo-Commit"))
	}
	if rec.Header().Get("X-Linked-Etag") != `"`+payloadSHA+`"` {
		t.Fatalf("X-Linked-Etag = %q", rec.Header().Get("X-Linked-Etag"))
	}
	if rec.Header().Get("X-Linked-Size") != fmt.Sprintf("%d", len(payload)) {
		t.Fatalf("X-Linked-Size = %q", rec.Header().Get("X-Linked-Size"))
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("Content-Encoding must be empty")
	}

	// Subsequent full GET returns 200 OK with full payload
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/datasets/org/ds/resolve/main/data/train-00000-of-00001.parquet", nil)
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != string(payload) {
		t.Fatalf("full GET status=%d body=%q", rec.Code, rec.Body.String())
	}
}
