package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/m41den/deepwell/internal/db"
)

func TestLabelsCRUDRepoAssignmentAndClearRecentJobs(t *testing.T) {
	h, _, _, database := setupAPITestServer(t, nil)

	// Bootstrap admin & grab session cookie
	setupRec := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/setup", map[string]any{
		"username": "admin",
		"password": "password1234",
	}, nil, "")
	if setupRec.Code != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setupRec.Code, setupRec.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range setupRec.Result().Cookies() {
		if c.Name == "deepwell_session" {
			cookie = c
			break
		}
	}
	if cookie == nil {
		t.Fatal("missing session cookie")
	}

	// 1. Create label
	rec := doJSONReq(t, h, http.MethodPost, "/api/v1/labels", map[string]any{
		"name":        "uncensored",
		"color":       "red",
		"description": "Abliterated / uncensored models",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create label status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Label db.Label `json:"label"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode label: %v", err)
	}
	if created.Label.Name != "uncensored" || created.Label.Color != "red" {
		t.Fatalf("unexpected label: %+v", created.Label)
	}

	// 2. Seed a repo and attach label
	repo := db.Repository{Kind: db.RepoKindModel, RepoID: "org/test-model", Status: db.RepoStatusSynced}
	if err := database.WithContext(context.Background()).Create(&repo).Error; err != nil {
		t.Fatalf("seed repo: %v", err)
	}
	rec = doJSONReq(t, h, http.MethodPut, "/api/v1/repos/1/labels", map[string]any{
		"label_ids": []uint{created.Label.ID},
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("set repo labels status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Filter repos by label
	rec = doJSONReq(t, h, http.MethodGet, "/api/v1/repos?label=uncensored", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list repos by label status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items []db.Repository `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode repos: %v", err)
	}
	if len(listResp.Items) != 1 || len(listResp.Items[0].Labels) != 1 {
		t.Fatalf("expected 1 repo with 1 label, got %+v", listResp.Items)
	}

	// 4. Clear recent jobs keeps running/paused and deletes completed/failed
	ctx := context.Background()
	_ = database.WithContext(ctx).Create(&db.SyncJob{RepositoryID: repo.ID, Trigger: db.JobTriggerManual, Status: db.JobStatusCompleted}).Error
	_ = database.WithContext(ctx).Create(&db.SyncJob{RepositoryID: repo.ID, Trigger: db.JobTriggerManual, Status: db.JobStatusPaused}).Error
	rec = doJSONReq(t, h, http.MethodDelete, "/api/v1/jobs/recent", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("clear recent jobs status=%d body=%s", rec.Code, rec.Body.String())
	}
	var remaining int64
	_ = database.WithContext(ctx).Model(&db.SyncJob{}).Count(&remaining).Error
	if remaining != 1 {
		t.Fatalf("expected 1 remaining paused job, got %d", remaining)
	}

	// 5. Settings patch accepts global_sync_policy, max_concurrent_jobs, max_parallel_threads, download_speed_limit_mbps
	rec = doJSONReq(t, h, http.MethodPatch, "/api/v1/settings", map[string]any{
		"global_sync_policy":        db.SyncPolicyManualOnly,
		"max_concurrent_jobs":       2,
		"max_parallel_threads":      4,
		"download_speed_limit_mbps": 50.5,
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sr settingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &sr); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if sr.GlobalSyncPolicy != db.SyncPolicyManualOnly || sr.MaxConcurrentJobs != 2 || sr.MaxParallelThreads != 4 || sr.DownloadSpeedLimitMBPS != 50.5 {
		t.Fatalf("unexpected settings response: %+v", sr)
	}
}
