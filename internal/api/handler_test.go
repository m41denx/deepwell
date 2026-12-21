package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/m41den/deepwell/internal/auth"
	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/config"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/mirror"
	"github.com/m41den/deepwell/internal/scheduler"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
)

func setupAPITestServer(t *testing.T, mockHF *httptest.Server) (*Handler, *mirror.Service, *events.Hub, *db.Database) {
	t.Helper()
	dir := t.TempDir()

	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Storage.Type = config.StorageTypeLocal
	cfg.Storage.LocalPath = filepath.Join(dir, "blobs")

	vault, err := crypto.NewVault(dir, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	database, err := db.Open(filepath.Join(dir, "api.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	blobStore, err := store.New(cfg.Storage)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	if mockHF != nil {
		upURL := mockHF.URL
		if _, err := database.SaveRuntimeSettings(context.Background(), vault, db.RuntimeSettingsUpdate{
			UpstreamURL: &upURL,
		}); err != nil {
			t.Fatalf("set upstream url: %v", err)
		}
	}

	upstreamClient := upstream.NewHTTPClient(upstream.Options{
		ConfigProvider: func(ctx context.Context) (string, string, error) {
			return database.GetUpstreamCredentials(ctx, vault)
		},
	})
	clf := classifier.New()
	hub := events.NewHub()
	authSvc := auth.NewService(database, vault)
	mirrorSvc := mirror.NewService(database, vault, blobStore, upstreamClient, clf, hub, filepath.Join(dir, "staging"))
	t.Cleanup(func() { mirrorSvc.Shutdown() })

	sched := scheduler.New(database, vault, mirrorSvc)
	if err := sched.Start(context.Background()); err != nil {
		t.Fatalf("sched.Start: %v", err)
	}
	t.Cleanup(func() { sched.Stop() })

	h := NewHandler(Options{
		Config:            cfg,
		DB:                database,
		Vault:             vault,
		Store:             blobStore,
		Upstream:          upstreamClient,
		Classifier:        clf,
		Auth:              authSvc,
		Mirror:            mirrorSvc,
		Scheduler:         sched,
		Events:            hub,
		HeartbeatInterval: 50 * time.Millisecond,
	})

	return h, mirrorSvc, hub, database
}

func doJSONReq(t *testing.T, h http.Handler, method, target string, body any, cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal req: %v", err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestManagementAPI_FullLifecycle(t *testing.T) {
	q4Data := []byte("gguf-q4-weights-content")
	q4Sum := sha256.Sum256(q4Data)
	q4SHA := hex.EncodeToString(q4Sum[:])

	engramData := []byte("gguf-engram-q8-content")
	engramSum := sha256.Sum256(engramData)
	engramSHA := hex.EncodeToString(engramSum[:])

	readmeData := []byte("# Mock GGUF Repo\n")
	readmeSum := sha256.Sum256(readmeData)
	readmeSHA := hex.EncodeToString(readmeSum[:])

	const commit1 = "1111111111111111111111111111111111111111"

	mockHF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/whoami-v2":
			if r.Header.Get("Authorization") != "Bearer hf_valid_token_987654321" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "hf-operator"})

		case r.URL.Path == "/api/models":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":           "unsloth/Mock-GGUF",
					"author":       "unsloth",
					"downloads":    4200,
					"likes":        99,
					"pipeline_tag": "text-generation",
					"tags":         []string{"gguf"},
				},
			})

		case r.URL.Path == "/api/models/unsloth/Mock-GGUF/revision/main" || r.URL.Path == "/api/models/unsloth/Mock-GGUF":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           "unsloth/Mock-GGUF",
				"sha":          commit1,
				"pipeline_tag": "text-generation",
				"tags":         []string{"gguf"},
				"downloads":    4200,
				"likes":        99,
			})

		case r.URL.Path == "/api/models/unsloth/Mock-GGUF/tree/main" || r.URL.Path == "/api/models/unsloth/Mock-GGUF/tree/"+commit1:
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"type": "file", "path": "README.md", "size": len(readmeData), "oid": readmeSHA},
				{"type": "file", "path": "Mock-Q4_K_M.gguf", "size": len(q4Data), "oid": q4SHA, "lfs": map[string]any{"oid": q4SHA, "size": len(q4Data)}},
				{"type": "file", "path": "engram/Mock-engram-Q8_0.gguf_file", "size": len(engramData), "oid": engramSHA, "lfs": map[string]any{"oid": engramSHA, "size": len(engramData)}},
			})

		case strings.HasSuffix(r.URL.Path, "/README.md"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(readmeData)

		case strings.HasSuffix(r.URL.Path, "/Mock-Q4_K_M.gguf"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(q4Data)

		case strings.HasSuffix(r.URL.Path, "/engram/Mock-engram-Q8_0.gguf_file"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(engramData)

		default:
			http.NotFound(w, r)
		}
	}))
	defer mockHF.Close()

	h, mirrorSvc, _, _ := setupAPITestServer(t, mockHF)

	// 1. Healthz
	rec := doJSONReq(t, h, http.MethodGet, "/healthz", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", rec.Code)
	}

	// 2. Auth status before setup
	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/auth/status", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/status = %d", rec.Code)
	}
	var authStatus struct {
		NeedsSetup    bool `json:"needs_setup"`
		Authenticated bool `json:"authenticated"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &authStatus)
	if !authStatus.NeedsSetup || authStatus.Authenticated {
		t.Fatalf("unexpected initial auth status: %+v", authStatus)
	}

	// Unauthenticated dashboard -> 401
	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/dashboard", nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth dashboard = %d, want 401", rec.Code)
	}

	// 3. First-run setup -> 201 + cookie; 2nd setup -> 403 SIGNUP_CLOSED
	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/setup", map[string]string{
		"username": "admin",
		"password": "strongpassword",
	}, nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}

	rec2 := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/setup", map[string]string{
		"username": "attacker",
		"password": "password",
	}, nil, "")
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("2nd setup status = %d, want 403", rec2.Code)
	}

	// Logout + Login
	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/logout", nil, nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", rec.Code)
	}

	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin",
		"password": "wrong",
	}, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad login status = %d, want 401", rec.Code)
	}

	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin",
		"password": "strongpassword",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatal("expected deepwell_session cookie on login")
	}

	// 4. Settings + origin-bound HF token hygiene + test-upstream
	rec = doJSONReq(t, h, http.MethodPatch, "/api/v1/settings", map[string]any{
		"upstream_url": mockHF.URL,
		"hf_token":     "hf_valid_token_987654321",
	}, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch settings status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var setResp settingsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &setResp)
	if !setResp.HasHFToken || strings.Contains(setResp.HFTokenPreview, "987654") {
		t.Fatalf("unexpected token metadata: %+v", setResp)
	}

	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/settings/test-upstream", nil, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("test-upstream status = %d", rec.Code)
	}
	var testResp struct {
		OK   bool   `json:"ok"`
		User string `json:"user"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.User != "hf-operator" {
		t.Fatalf("unexpected test-upstream resp: %+v", testResp)
	}

	// Change upstream origin WITHOUT supplying a new token -> stored token MUST be cleared
	rec = doJSONReq(t, h, http.MethodPatch, "/api/v1/settings", map[string]any{
		"upstream_url": "https://other-hub.example.com",
	}, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("origin change patch status = %d", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &setResp)
	if setResp.HasHFToken {
		t.Fatal("changing upstream origin must clear stored HF token")
	}

	// Restore mockHF upstream URL for explore/mirror tests
	rec = doJSONReq(t, h, http.MethodPatch, "/api/v1/settings", map[string]any{
		"upstream_url": mockHF.URL,
		"hf_token":     "hf_valid_token_987654321",
	}, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore upstream status = %d", rec.Code)
	}

	// 5. Tokens + self-escalation guard (403)
	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":            "admin-cli",
		"scope":           "admin",
		"expires_in_days": 30,
	}, sessionCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create admin token status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var tokResp struct {
		Token string      `json:"token"`
		Item  db.APIToken `json:"item"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tokResp)
	if !strings.HasPrefix(tokResp.Token, "dw_") || tokResp.Item.ID == 0 {
		t.Fatalf("unexpected token response: %+v", tokResp)
	}

	// Attempting to mint or list tokens using a dw_ admin token MUST fail with 403!
	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":  "escalated",
		"scope": "admin",
	}, nil, tokResp.Token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("self-escalation POST /tokens status = %d, want 403", rec.Code)
	}
	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/tokens", nil, nil, tokResp.Token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("self-escalation GET /tokens status = %d, want 403", rec.Code)
	}

	// Admin dw_ token CAN access normal management routes (e.g. dashboard)
	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/dashboard", nil, nil, tokResp.Token)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin dw_ token dashboard status = %d, want 200", rec.Code)
	}

	// Revoke token via session cookie
	rec = doJSONReq(t, h, http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", tokResp.Item.ID), nil, sessionCookie, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke token status = %d, want 204", rec.Code)
	}

	// 6. Explore Search & Inspect
	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/explore/search?q=Mock&kind=model", nil, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("explore/search status = %d, body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/explore/inspect?kind=model&repo_id=unsloth/Mock-GGUF&revision=main", nil, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("explore/inspect status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var inspectResp mirror.InspectResult
	if err := json.Unmarshal(rec.Body.Bytes(), &inspectResp); err != nil {
		t.Fatalf("unmarshal inspect: %v", err)
	}
	if len(inspectResp.Tree.Quants) != 1 || len(inspectResp.Tree.Engrams) != 1 {
		t.Fatalf("expected 1 quant + 1 engram, got quants=%d engrams=%d", len(inspectResp.Tree.Quants), len(inspectResp.Tree.Engrams))
	}

	// 7. Create Mirror + Sync
	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/repos", map[string]any{
		"kind":       "model",
		"repo_id":    "unsloth/Mock-GGUF",
		"revision":   "main",
		"start_sync": true,
		"selection": map[string]any{
			"quants":       []string{"Q4_K_M"},
			"include_meta": true,
		},
	}, sessionCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create repo status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var createResp struct {
		Repo db.Repository `json:"repo"`
		Job  *db.SyncJob   `json:"job"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createResp)
	if createResp.Repo.ID == 0 || createResp.Job == nil {
		t.Fatalf("expected repo + sync job, got %+v", createResp)
	}

	// Wait for background sync to finish
	mirrorSvc.Wait()

	// Repo detail
	rec = doJSONReq(t, h, http.MethodGet, fmt.Sprintf("/api/v1/repos/%d", createResp.Repo.ID), nil, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get repo detail status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Repo  db.Repository  `json:"repo"`
		Files []db.FileEntry `json:"files"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Repo.Status != db.RepoStatusSynced || len(detail.Files) != 3 {
		t.Fatalf("unexpected repo detail: status=%s files=%d", detail.Repo.Status, len(detail.Files))
	}

	// Dry-run sync
	rec = doJSONReq(t, h, http.MethodPost, fmt.Sprintf("/api/v1/repos/%d/sync", createResp.Repo.ID), map[string]any{
		"dry_run": true,
	}, sessionCookie, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("dry-run sync status = %d, body=%s", rec.Code, rec.Body.String())
	}

	// Pull single unselected engram file
	rec = doJSONReq(t, h, http.MethodPost, fmt.Sprintf("/api/v1/repos/%d/files/pull", createResp.Repo.ID), map[string]string{
		"path": "engram/Mock-engram-Q8_0.gguf_file",
	}, sessionCookie, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("pull single file status = %d, body=%s", rec.Code, rec.Body.String())
	}
	mirrorSvc.Wait()

	// Narrow selection + detach_deselected=true -> GC reclaims detached blob
	rec = doJSONReq(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/repos/%d", createResp.Repo.ID), map[string]any{
		"selection": map[string]any{
			"include_meta": true,
		},
		"detach_deselected": true,
	}, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch repo detach status = %d, body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSONReq(t, h, http.MethodPost, "/api/v1/storage/gc", nil, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("storage/gc status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var gcResp mirror.GCResult
	_ = json.Unmarshal(rec.Body.Bytes(), &gcResp)
	if gcResp.DeletedBlobs != 2 || gcResp.FreedBytes != int64(len(q4Data)+len(engramData)) {
		t.Fatalf("unexpected gc result: %+v", gcResp)
	}

	// List jobs
	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/jobs?limit=10", nil, sessionCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list jobs status = %d", rec.Code)
	}

	// Delete repository
	rec = doJSONReq(t, h, http.MethodDelete, fmt.Sprintf("/api/v1/repos/%d?delete_blobs=true", createResp.Repo.ID), nil, sessionCookie, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete repo status = %d", rec.Code)
	}
}

func TestEventsSSE_HeadersEventAndHeartbeat(t *testing.T) {
	h, _, hub, _ := setupAPITestServer(t, nil)

	// Setup admin to obtain session cookie
	rec := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/setup", map[string]string{
		"username": "admin",
		"password": "password123",
	}, nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d", rec.Code)
	}
	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			sessionCookie = c
		}
	}

	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.AddCookie(sessionCookie)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/events: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}

	scanner := bufio.NewScanner(resp.Body)
	gotConnected := false
	gotEvent := false
	gotHeartbeat := false

	go func() {
		time.Sleep(20 * time.Millisecond)
		hub.Publish(events.Event{
			Type:    events.EventProgress,
			Payload: map[string]any{"job_id": 7, "bytes_done": 1024},
		})
	}()

	for scanner.Scan() {
		line := scanner.Text()
		if line == ": connected" {
			gotConnected = true
		}
		if line == "event: progress" {
			gotEvent = true
		}
		if line == ": heartbeat" {
			gotHeartbeat = true
		}
		if gotConnected && gotEvent && gotHeartbeat {
			cancel()
			break
		}
	}

	if !gotConnected || !gotEvent || !gotHeartbeat {
		t.Fatalf("SSE assertions failed: connected=%v event=%v heartbeat=%v", gotConnected, gotEvent, gotHeartbeat)
	}
}

func TestActivityLogExcludesAuthAndFiltersByCategory(t *testing.T) {
	h, _, _, database := setupAPITestServer(t, nil)

	setupRec := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/setup", map[string]string{
		"username": "admin",
		"password": "password123",
	}, nil, "")
	if setupRec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", setupRec.Code, setupRec.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range setupRec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			cookie = c
			break
		}
	}
	if cookie == nil {
		t.Fatalf("expected session cookie after setup")
	}

	ctx := context.Background()
	_ = database.LogActivity(ctx, db.ActivityLevelInfo, "auth.login", "", "User admin logged in", nil)
	_ = database.LogActivity(ctx, db.ActivityLevelInfo, "settings.updated", "", "Runtime settings updated", nil)
	_ = database.LogActivity(ctx, db.ActivityLevelInfo, "mirror.synced", "unsloth/Qwen4-35B-A3B-GGUF", "Synced 4 files", nil)
	_ = database.LogActivity(ctx, db.ActivityLevelInfo, "pullthrough.cached", "bartowski/Llama-GGUF", "Cached on demand", nil)
	_ = database.LogActivity(ctx, db.ActivityLevelInfo, "storage.gc", "", "Reclaimed 2 blobs", nil)

	rec := doJSONReq(t, h, http.MethodGet, "/api/v1/activity", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/activity status = %d: %s", rec.Code, rec.Body.String())
	}
	var allResp struct {
		Items []db.ActivityLog `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &allResp); err != nil {
		t.Fatalf("decode activity response: %v", err)
	}
	if len(allResp.Items) != 3 {
		t.Fatalf("expected 3 operational events (excluding auth.* & settings.updated), got %d: %+v", len(allResp.Items), allResp.Items)
	}
	for _, item := range allResp.Items {
		if strings.HasPrefix(item.EventType, "auth.") || item.EventType == "settings.updated" {
			t.Fatalf("unexpected non-operational event in activity log: %s", item.EventType)
		}
	}

	// Category filter: pullthrough only
	recPT := doJSONReq(t, h, http.MethodGet, "/api/v1/activity?category=pullthrough", nil, cookie, "")
	if recPT.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/activity?category=pullthrough status = %d", recPT.Code)
	}
	var ptResp struct {
		Items []db.ActivityLog `json:"items"`
	}
	_ = json.Unmarshal(recPT.Body.Bytes(), &ptResp)
	if len(ptResp.Items) != 1 || ptResp.Items[0].EventType != "pullthrough.cached" {
		t.Fatalf("expected 1 pullthrough event, got %+v", ptResp.Items)
	}
}
