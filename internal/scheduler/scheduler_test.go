package scheduler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/mirror"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
)

type fakeSyncStarter struct {
	mu       sync.Mutex
	triggers map[uint]int
	lastTrig map[uint]string
	notifyCh chan uint
}

func newFakeSyncStarter() *fakeSyncStarter {
	return &fakeSyncStarter{
		triggers: make(map[uint]int),
		lastTrig: make(map[uint]string),
		notifyCh: make(chan uint, 32),
	}
}

func (f *fakeSyncStarter) StartSync(_ context.Context, repoID uint, trigger string) (*db.SyncJob, error) {
	f.mu.Lock()
	f.triggers[repoID]++
	f.lastTrig[repoID] = trigger
	f.mu.Unlock()

	select {
	case f.notifyCh <- repoID:
	default:
	}

	return &db.SyncJob{RepositoryID: repoID, Trigger: trigger, Status: db.JobStatusQueued}, nil
}

func (f *fakeSyncStarter) count(repoID uint) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.triggers[repoID]
}

func (f *fakeSyncStarter) triggerFor(repoID uint) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastTrig[repoID]
}

func openTestDBAndVault(t *testing.T) (*db.Database, *crypto.Vault, string) {
	t.Helper()
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "scheduler.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	vault, err := crypto.NewVault(dir, "")
	if err != nil {
		t.Fatalf("new vault: %v", err)
	}
	return database, vault, dir
}

func TestSchedulerTriggersEnabledReposAndReloads(t *testing.T) {
	database, vault, _ := openTestDBAndVault(t)
	ctx := context.Background()

	fastCron := "@every 1s"
	repoFast := db.Repository{
		Kind:            db.RepoKindModel,
		RepoID:          "org/fast-model",
		DefaultRevision: "main",
		SyncEnabled:     true,
		ScheduleCron:    &fastCron,
	}
	repoDefault := db.Repository{
		Kind:            db.RepoKindModel,
		RepoID:          "org/default-schedule-model",
		DefaultRevision: "main",
		SyncEnabled:     true,
		ScheduleCron:    nil, // falls back to global default_sync_schedule ("0 3 * * 0")
	}
	repoDisabled := db.Repository{
		Kind:            db.RepoKindModel,
		RepoID:          "org/disabled-model",
		DefaultRevision: "main",
		SyncEnabled:     false,
		ScheduleCron:    &fastCron,
	}
	for _, r := range []*db.Repository{&repoFast, &repoDefault, &repoDisabled} {
		if err := database.Create(r).Error; err != nil {
			t.Fatalf("create repo %s: %v", r.RepoID, err)
		}
	}
	// GORM applies column default:true on Create when SyncEnabled is zero-value false; set explicitly.
	if err := database.Model(&repoDisabled).Update("sync_enabled", false).Error; err != nil {
		t.Fatalf("disable repoDisabled: %v", err)
	}

	starter := newFakeSyncStarter()
	sched := New(database, vault, starter)

	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sched.Stop()

	// Only the 2 SyncEnabled=true repos should be registered.
	if got := sched.ScheduledCount(); got != 2 {
		t.Fatalf("expected 2 scheduled repos, got %d", got)
	}

	// Wait for repoFast (@every 1s) to trigger with trigger="schedule".
	select {
	case triggeredID := <-starter.notifyCh:
		if triggeredID != repoFast.ID {
			t.Fatalf("expected repoFast (%d) to trigger, got %d", repoFast.ID, triggeredID)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for scheduled sync trigger")
	}

	if got := starter.triggerFor(repoFast.ID); got != db.JobTriggerSchedule {
		t.Fatalf("expected trigger %q, got %q", db.JobTriggerSchedule, got)
	}
	if got := starter.count(repoDisabled.ID); got != 0 {
		t.Fatalf("disabled repo must not be triggered, got %d", got)
	}

	// Disable repoFast and enable repoDisabled, then Reload().
	if err := database.Model(&db.Repository{}).Where("id = ?", repoFast.ID).Update("sync_enabled", false).Error; err != nil {
		t.Fatalf("disable repoFast: %v", err)
	}
	if err := database.Model(&db.Repository{}).Where("id = ?", repoDisabled.ID).Update("sync_enabled", true).Error; err != nil {
		t.Fatalf("enable repoDisabled: %v", err)
	}
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if got := sched.ScheduledCount(); got != 2 {
		t.Fatalf("expected 2 scheduled repos after reload, got %d", got)
	}

	// Now repoDisabled should fire on @every 1s.
	deadline := time.After(3 * time.Second)
	for {
		select {
		case id := <-starter.notifyCh:
			if id == repoDisabled.ID {
				goto reloadedOK
			}
		case <-deadline:
			t.Fatalf("timed out waiting for newly enabled repoDisabled to trigger after Reload")
		}
	}
reloadedOK:
	sched.Stop()
	// Stop must be idempotent.
	sched.Stop()
}

func TestSchedulerGlobalDefaultScheduleAndMirrorServiceIntegration(t *testing.T) {
	database, vault, dir := openTestDBAndVault(t)
	ctx := context.Background()

	// Configure fast global default schedule so a repo with nil ScheduleCron fires quickly.
	fastGlobal := "@every 1s"
	if _, err := database.SaveRuntimeSettings(ctx, vault, db.RuntimeSettingsUpdate{
		DefaultSyncSchedule: &fastGlobal,
	}); err != nil {
		t.Fatalf("SaveRuntimeSettings: %v", err)
	}

	// Minimal mock HF upstream serving a single README.md.
	readmeBytes := []byte("# Scheduled Mirror")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/tree/"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"type": "file",
					"path": "README.md",
					"size": len(readmeBytes),
					"oid":  "0123456789abcdef0123456789abcdef01234567",
				},
			})
		case strings.HasPrefix(r.URL.Path, "/api/models/"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":  "org/sched-model",
				"sha": "9999999999999999999999999999999999999999",
			})
		case strings.Contains(r.URL.Path, "/resolve/"):
			w.Header().Set("Content-Type", "text/markdown")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(readmeBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	blobStore, err := store.NewLocal(filepath.Join(dir, "storage"))
	if err != nil {
		t.Fatalf("new local store: %v", err)
	}
	upClient := upstream.NewHTTPClient(upstream.Options{
		ConfigProvider: upstream.StaticConfig(srv.URL, ""),
	})
	svc := mirror.NewService(database, vault, blobStore, upClient, classifier.New(), events.NewHub(), filepath.Join(dir, "staging"))
	defer svc.Shutdown()

	enabled := true
	repo, _, err := svc.CreateOrUpdateMirror(ctx, mirror.CreateMirrorRequest{
		Kind:        upstream.KindModel,
		RepoID:      "org/sched-model",
		Revision:    "main",
		Selection:   classifier.SelectionSpec{IncludeMeta: true},
		SyncEnabled: &enabled,
		StartSync:   false, // wait for scheduler to trigger sync
	})
	if err != nil {
		t.Fatalf("CreateOrUpdateMirror: %v", err)
	}

	sched := New(database, vault, svc)
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start scheduler: %v", err)
	}
	defer sched.Stop()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		var cur db.Repository
		if err := database.First(&cur, repo.ID).Error; err == nil && cur.Status == db.RepoStatusSynced {
			var jobs []db.SyncJob
			_ = database.Where("repository_id = ? AND trigger = ?", repo.ID, db.JobTriggerSchedule).Find(&jobs).Error
			if len(jobs) > 0 {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for scheduler to sync org/sched-model via global default schedule")
}
