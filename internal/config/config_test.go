package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	// Run in an empty temp dir so a local deepwell.yaml cannot interfere.
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load defaults failed: %v", err)
	}

	if cfg.Server.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q, want :8080", cfg.Server.ListenAddr)
	}
	if cfg.DataDir != "./data" {
		t.Errorf("DataDir = %q, want ./data", cfg.DataDir)
	}
	if cfg.Storage.Type != StorageTypeLocal {
		t.Errorf("Storage.Type = %q, want %q", cfg.Storage.Type, StorageTypeLocal)
	}
	wantLocal := filepath.Join("./data", "storage")
	if cfg.Storage.LocalPath != wantLocal {
		t.Errorf("Storage.LocalPath = %q, want %q", cfg.Storage.LocalPath, wantLocal)
	}
	if cfg.DBPath() != filepath.Join("./data", "deepwell.db") {
		t.Errorf("DBPath = %q, want %q", cfg.DBPath(), filepath.Join("./data", "deepwell.db"))
	}
	if cfg.StagingDir() != filepath.Join("./data", "staging") {
		t.Errorf("StagingDir = %q", cfg.StagingDir())
	}
}

func TestLoadYAMLAndEnvOverrides(t *testing.T) {
	tmpDir := t.TempDir()
	yamlPath := filepath.Join(tmpDir, "deepwell.yaml")
	yamlContent := `
server:
  listen_addr: "127.0.0.1:9090"
  public_url: "https://hf.internal.local/"
data_dir: "/var/lib/deepwell"
storage:
  type: "s3"
  s3_endpoint: "minio.internal:9000"
  s3_bucket: "deepwell-blobs"
  s3_region: "eu-central-1"
  s3_access_key: "yaml-ak"
  s3_secret_key: "yaml-sk"
  s3_use_ssl: true
encryption_key: "yaml-key"
admin_user: "root"
admin_password: "yaml-password"
`
	if err := os.WriteFile(yamlPath, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("write yaml: %v", err)
	}

	// Verify YAML loads cleanly before env overrides.
	cfg, err := Load(yamlPath)
	if err != nil {
		t.Fatalf("Load yaml failed: %v", err)
	}
	if cfg.Server.ListenAddr != "127.0.0.1:9090" {
		t.Errorf("ListenAddr = %q, want 127.0.0.1:9090", cfg.Server.ListenAddr)
	}
	if cfg.Server.PublicURL != "https://hf.internal.local" {
		t.Errorf("PublicURL = %q, want trailing slash trimmed", cfg.Server.PublicURL)
	}
	if cfg.Storage.Type != StorageTypeS3 || !cfg.Storage.S3UseSSL {
		t.Errorf("unexpected storage config: %+v", cfg.Storage)
	}
	if cfg.Storage.S3Region != "eu-central-1" {
		t.Errorf("S3Region = %q, want eu-central-1", cfg.Storage.S3Region)
	}

	// Verify DEEPWELL_* env vars override YAML values.
	t.Setenv("DEEPWELL_LISTEN_ADDR", ":7070")
	t.Setenv("DEEPWELL_PUBLIC_URL", "https://override.local///")
	t.Setenv("DEEPWELL_DATA_DIR", "/tmp/dw-data")
	t.Setenv("DEEPWELL_STORAGE_TYPE", "S3")
	t.Setenv("DEEPWELL_S3_ENDPOINT", "s3.override:9000")
	t.Setenv("DEEPWELL_S3_BUCKET", "override-bucket")
	t.Setenv("DEEPWELL_S3_REGION", "us-west-2")
	t.Setenv("DEEPWELL_S3_ACCESS_KEY", "env-ak")
	t.Setenv("DEEPWELL_S3_SECRET_KEY", "env-sk")
	t.Setenv("DEEPWELL_S3_USE_SSL", "false")
	t.Setenv("DEEPWELL_ENCRYPTION_KEY", "env-enc-key")
	t.Setenv("DEEPWELL_ADMIN_USER", "envadmin")
	t.Setenv("DEEPWELL_ADMIN_PASSWORD", "envpass")

	cfg, err = Load(yamlPath)
	if err != nil {
		t.Fatalf("Load with env overrides failed: %v", err)
	}
	if cfg.Server.ListenAddr != ":7070" {
		t.Errorf("ListenAddr = %q, want :7070", cfg.Server.ListenAddr)
	}
	if cfg.Server.PublicURL != "https://override.local" {
		t.Errorf("PublicURL = %q, want https://override.local", cfg.Server.PublicURL)
	}
	if cfg.DataDir != "/tmp/dw-data" {
		t.Errorf("DataDir = %q, want /tmp/dw-data", cfg.DataDir)
	}
	if cfg.Storage.S3Endpoint != "s3.override:9000" || cfg.Storage.S3Bucket != "override-bucket" {
		t.Errorf("S3 endpoint/bucket not overridden: %+v", cfg.Storage)
	}
	if cfg.Storage.S3UseSSL {
		t.Errorf("S3UseSSL = true, want false")
	}
	if cfg.EncryptionKey != "env-enc-key" {
		t.Errorf("EncryptionKey = %q, want env-enc-key", cfg.EncryptionKey)
	}
	if cfg.AdminUser != "envadmin" || cfg.AdminPassword != "envpass" {
		t.Errorf("Admin credentials not overridden: %q/%q", cfg.AdminUser, cfg.AdminPassword)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	t.Run("missing explicit config file", func(t *testing.T) {
		if _, err := Load(filepath.Join(t.TempDir(), "does-not-exist.yaml")); err == nil {
			t.Fatal("expected error for missing explicit config file")
		}
	})

	t.Run("invalid storage type", func(t *testing.T) {
		t.Setenv("DEEPWELL_STORAGE_TYPE", "gcs")
		if _, err := Load(""); err == nil {
			t.Fatal("expected error for unsupported storage type")
		}
	})

	t.Run("s3 missing bucket", func(t *testing.T) {
		t.Setenv("DEEPWELL_STORAGE_TYPE", "s3")
		t.Setenv("DEEPWELL_S3_ENDPOINT", "localhost:9000")
		if _, err := Load(""); err == nil {
			t.Fatal("expected error for s3 without bucket")
		}
	})

	t.Run("invalid s3_use_ssl bool", func(t *testing.T) {
		t.Setenv("DEEPWELL_S3_USE_SSL", "not-a-bool")
		if _, err := Load(""); err == nil {
			t.Fatal("expected error for invalid DEEPWELL_S3_USE_SSL")
		}
	})
}

func TestLoadDefaultFileAutoDiscovery(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	if err := os.WriteFile(filepath.Join(tmpDir, "deepwell.yaml"), []byte("server:\n  listen_addr: \":8181\"\n"), 0o600); err != nil {
		t.Fatalf("write deepwell.yaml: %v", err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load with auto-discovered deepwell.yaml failed: %v", err)
	}
	if cfg.Server.ListenAddr != ":8181" {
		t.Errorf("ListenAddr = %q, want :8181", cfg.Server.ListenAddr)
	}
}
