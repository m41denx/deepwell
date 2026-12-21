package db

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/m41den/deepwell/internal/crypto"
)

func openTestDB(t *testing.T) *Database {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "deepwell.db")
	d, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dbPath, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestOpenPragmasAndModels(t *testing.T) {
	d := openTestDB(t)

	var journalMode string
	if err := d.Raw("PRAGMA journal_mode;").Scan(&journalMode).Error; err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var busyTimeout int
	if err := d.Raw("PRAGMA busy_timeout;").Scan(&busyTimeout).Error; err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if busyTimeout != 10000 {
		t.Errorf("busy_timeout = %d, want 10000", busyTimeout)
	}

	var fk int
	if err := d.Raw("PRAGMA foreign_keys;").Scan(&fk).Error; err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}

	// Smoke-test foreign keys and unique constraints across core models.
	repo := Repository{
		Kind:   RepoKindModel,
		RepoID: "unsloth/Qwen3-GGUF",
		Origin: RepoOriginCurated,
		Status: RepoStatusPending,
	}
	if err := d.Create(&repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}

	// Duplicate (kind, repo_id) must fail unique constraint.
	dup := Repository{Kind: RepoKindModel, RepoID: "unsloth/Qwen3-GGUF"}
	if err := d.Create(&dup).Error; err == nil {
		t.Error("expected unique constraint error for duplicate (kind, repo_id)")
	}

	snap := Snapshot{RepositoryID: repo.ID, CommitSHA: "abc1234"}
	if err := d.Create(&snap).Error; err != nil {
		t.Fatalf("create snapshot: %v", err)
	}

	ref := RepoRef{RepositoryID: repo.ID, RefName: "main", SnapshotID: snap.ID}
	if err := d.Create(&ref).Error; err != nil {
		t.Fatalf("create repo_ref: %v", err)
	}

	sha := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	blob := Blob{SHA256: sha, StorageKey: "blobs/sha256/e3/" + sha, Size: 128}
	if err := d.Create(&blob).Error; err != nil {
		t.Fatalf("create blob: %v", err)
	}

	entry := FileEntry{
		SnapshotID: snap.ID,
		Path:       "engram/model-engram-Q8_0.gguf_file",
		Size:       128,
		BlobSHA256: &sha,
		State:      FileStatePresent,
		Category:   "gguf_engram",
		GroupKey:   "engram:Q8_0",
		Selected:   true,
	}
	if err := d.Create(&entry).Error; err != nil {
		t.Fatalf("create file_entry: %v", err)
	}

	job := SyncJob{
		RepositoryID: repo.ID,
		Trigger:      JobTriggerManual,
		Status:       JobStatusQueued,
	}
	if err := d.Create(&job).Error; err != nil {
		t.Fatalf("create sync_job: %v", err)
	}

	// Deleting repo should cascade to snapshots, refs, file entries, and sync jobs.
	if err := d.Delete(&repo).Error; err != nil {
		t.Fatalf("delete repo: %v", err)
	}
	var entryCount int64
	d.Model(&FileEntry{}).Count(&entryCount)
	if entryCount != 0 {
		t.Errorf("expected cascade delete of FileEntry, got %d remaining", entryCount)
	}
}

func TestLogActivity(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()

	err := d.LogActivity(ctx, ActivityLevelWarn, "mirror.upstream_gone", "org/model", "Upstream returned 404", map[string]any{
		"status_code": 404,
	})
	if err != nil {
		t.Fatalf("LogActivity: %v", err)
	}

	var logEntry ActivityLog
	if err := d.First(&logEntry).Error; err != nil {
		t.Fatalf("query activity log: %v", err)
	}
	if logEntry.Level != ActivityLevelWarn || logEntry.EventType != "mirror.upstream_gone" {
		t.Errorf("unexpected log entry: %+v", logEntry)
	}
	if !strings.Contains(logEntry.MetaJSON, `"status_code":404`) {
		t.Errorf("MetaJSON = %q, want status_code 404", logEntry.MetaJSON)
	}
}

func TestRuntimeSettingsOriginBoundSecretProtection(t *testing.T) {
	d := openTestDB(t)
	vault, err := crypto.NewVault(t.TempDir(), "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	ctx := context.Background()

	// 1. Defaults before anything is saved.
	s, err := d.GetRuntimeSettings(ctx, vault)
	if err != nil {
		t.Fatalf("GetRuntimeSettings defaults: %v", err)
	}
	if s.UpstreamURL != DefaultUpstreamURL || s.HasHFToken || !s.AllowAnonymousHFRead || s.PullThroughEnabled {
		t.Errorf("unexpected default settings: %+v", s)
	}

	// 2. Save HF token and pull-through config.
	ptEnabled := true
	allowlist := []string{"unsloth/*", " bartowski/* ", ""}
	s, err = d.SaveRuntimeSettings(ctx, vault, RuntimeSettingsUpdate{
		HFToken:              SetSecret("hf_supersecretvalue1234"),
		PullThroughEnabled:   &ptEnabled,
		PullThroughAllowlist: &allowlist,
	})
	if err != nil {
		t.Fatalf("SaveRuntimeSettings initial: %v", err)
	}
	if !s.HasHFToken {
		t.Fatal("expected HasHFToken=true")
	}
	if s.HFTokenPreview != "hf_••••1234" {
		t.Errorf("HFTokenPreview = %q, want hf_••••1234", s.HFTokenPreview)
	}
	if len(s.PullThroughAllowlist) != 2 || s.PullThroughAllowlist[1] != "bartowski/*" {
		t.Errorf("PullThroughAllowlist = %v, want [unsloth/* bartowski/*]", s.PullThroughAllowlist)
	}

	// Verify JSON serialization never leaks the plaintext token.
	encoded, _ := json.Marshal(s)
	if strings.Contains(string(encoded), "supersecretvalue") {
		t.Fatalf("plaintext token leaked into RuntimeSettings JSON: %s", encoded)
	}

	// Verify token stored encrypted in SQLite and decrypts properly.
	var rawRow Setting
	if err := d.Where("key = ?", settingKeyHFToken).First(&rawRow).Error; err != nil {
		t.Fatalf("query raw setting: %v", err)
	}
	if !rawRow.Encrypted || strings.Contains(rawRow.Value, "supersecretvalue") {
		t.Errorf("expected encrypted token row, got encrypted=%v value=%q", rawRow.Encrypted, rawRow.Value)
	}
	dec, err := d.GetDecryptedHFToken(ctx, vault)
	if err != nil || dec != "hf_supersecretvalue1234" {
		t.Fatalf("GetDecryptedHFToken = (%q, %v), want hf_supersecretvalue1234", dec, err)
	}

	// 3. Same-origin URL update (adding default :443 or trailing slash) preserves token.
	sameOrigin := "https://HUGGINGFACE.CO:443/"
	s, err = d.SaveRuntimeSettings(ctx, vault, RuntimeSettingsUpdate{
		UpstreamURL: &sameOrigin,
	})
	if err != nil {
		t.Fatalf("SaveRuntimeSettings same origin: %v", err)
	}
	if !s.HasHFToken {
		t.Error("expected HF token to be preserved when upstream origin did not change")
	}

	// 4. Changing upstream origin WITHOUT providing a new HFToken MUST clear stored token!
	otherHost := "https://mirror.example.com"
	s, err = d.SaveRuntimeSettings(ctx, vault, RuntimeSettingsUpdate{
		UpstreamURL: &otherHost,
	})
	if err != nil {
		t.Fatalf("SaveRuntimeSettings different host: %v", err)
	}
	if s.HasHFToken || s.HFTokenPreview != "" {
		t.Errorf("expected HF token to be cleared on origin change, got has=%v preview=%q", s.HasHFToken, s.HFTokenPreview)
	}
	dec, err = d.GetDecryptedHFToken(ctx, vault)
	if err != nil || dec != "" {
		t.Errorf("expected empty decrypted token after origin change, got (%q, %v)", dec, err)
	}

	// 5. Changing upstream origin WITH a new HFToken in the same update stores the new token.
	thirdHost := "https://hub.internal.lan:8443"
	s, err = d.SaveRuntimeSettings(ctx, vault, RuntimeSettingsUpdate{
		UpstreamURL: &thirdHost,
		HFToken:     SetSecret("hf_internal_token_9999"),
	})
	if err != nil {
		t.Fatalf("SaveRuntimeSettings new host + new token: %v", err)
	}
	if !s.HasHFToken || s.HFTokenPreview != "hf_••••9999" {
		t.Errorf("expected new token stored for new origin, got has=%v preview=%q", s.HasHFToken, s.HFTokenPreview)
	}

	// 6. Scheme downgrade (https -> http on same host) counts as origin change and clears token.
	downgrade := "http://hub.internal.lan:8443"
	s, err = d.SaveRuntimeSettings(ctx, vault, RuntimeSettingsUpdate{
		UpstreamURL: &downgrade,
	})
	if err != nil {
		t.Fatalf("SaveRuntimeSettings scheme downgrade: %v", err)
	}
	if s.HasHFToken {
		t.Error("expected HF token to be cleared on scheme change")
	}
}

func TestSecretUpdateJSONSemantics(t *testing.T) {
	d := openTestDB(t)
	vault, _ := crypto.NewVault(t.TempDir(), "")
	ctx := context.Background()

	// Seed a token.
	if _, err := d.SaveRuntimeSettings(ctx, vault, RuntimeSettingsUpdate{
		HFToken: SetSecret("hf_initial_secret_5678"),
	}); err != nil {
		t.Fatalf("seed token: %v", err)
	}

	// Empty string "" keeps existing token.
	var keepUpdate RuntimeSettingsUpdate
	if err := json.Unmarshal([]byte(`{"hf_token":""}`), &keepUpdate); err != nil {
		t.Fatalf("unmarshal empty string: %v", err)
	}
	s, err := d.SaveRuntimeSettings(ctx, vault, keepUpdate)
	if err != nil {
		t.Fatalf("save keepUpdate: %v", err)
	}
	if !s.HasHFToken || s.HFTokenPreview != "hf_••••5678" {
		t.Errorf("hf_token=\"\" should keep existing token, got has=%v preview=%q", s.HasHFToken, s.HFTokenPreview)
	}

	// Omitted field keeps existing token.
	var omittedUpdate RuntimeSettingsUpdate
	if err := json.Unmarshal([]byte(`{"max_concurrent_downloads":5}`), &omittedUpdate); err != nil {
		t.Fatalf("unmarshal omitted: %v", err)
	}
	s, err = d.SaveRuntimeSettings(ctx, vault, omittedUpdate)
	if err != nil {
		t.Fatalf("save omittedUpdate: %v", err)
	}
	if !s.HasHFToken || s.MaxConcurrentDownloads != 5 {
		t.Errorf("omitted hf_token should keep existing token, got has=%v conc=%d", s.HasHFToken, s.MaxConcurrentDownloads)
	}

	// Explicit JSON null clears existing token.
	var clearUpdate RuntimeSettingsUpdate
	if err := json.Unmarshal([]byte(`{"hf_token":null}`), &clearUpdate); err != nil {
		t.Fatalf("unmarshal null: %v", err)
	}
	s, err = d.SaveRuntimeSettings(ctx, vault, clearUpdate)
	if err != nil {
		t.Fatalf("save clearUpdate: %v", err)
	}
	if s.HasHFToken || s.HFTokenPreview != "" {
		t.Errorf("hf_token=null should clear token, got has=%v preview=%q", s.HasHFToken, s.HFTokenPreview)
	}
}
