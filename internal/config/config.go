package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	StorageTypeLocal = "local"
	StorageTypeS3    = "s3"

	defaultListenAddr  = ":8080"
	defaultDataDir     = "./data"
	defaultStorageType = StorageTypeLocal
	defaultConfigFile  = "deepwell.yaml"
)

// ServerConfig holds HTTP listener and public URL settings.
type ServerConfig struct {
	ListenAddr string `yaml:"listen_addr"`
	PublicURL  string `yaml:"public_url"`
}

// StorageConfig configures the content-addressed BlobStore backend.
type StorageConfig struct {
	Type        string `yaml:"type"` // "local" | "s3"
	LocalPath   string `yaml:"local_path"`
	S3Endpoint  string `yaml:"s3_endpoint"`
	S3Bucket    string `yaml:"s3_bucket"`
	S3Region    string `yaml:"s3_region"`
	S3AccessKey string `yaml:"s3_access_key"`
	S3SecretKey string `yaml:"s3_secret_key"`
	S3UseSSL    bool   `yaml:"s3_use_ssl"`
}

// Config is the static boot-time configuration for Deepwell.
type Config struct {
	Server        ServerConfig  `yaml:"server"`
	DataDir       string        `yaml:"data_dir"`
	Storage       StorageConfig `yaml:"storage"`
	EncryptionKey string        `yaml:"encryption_key"`
	AdminUser     string        `yaml:"admin_user"`
	AdminPassword string        `yaml:"admin_password"`
}

// Default returns a Config populated with Deepwell's default values.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			ListenAddr: defaultListenAddr,
		},
		DataDir: defaultDataDir,
		Storage: StorageConfig{
			Type: defaultStorageType,
		},
	}
}

// Load reads Deepwell configuration in precedence order:
// defaults -> optional YAML file -> DEEPWELL_* environment variables.
//
// If configPath is empty, deepwell.yaml in the current working directory is
// loaded if it exists. If configPath is explicitly provided and cannot be read,
// Load returns an error.
func Load(configPath string) (*Config, error) {
	cfg := Default()

	if configPath != "" {
		if err := loadYAMLFile(configPath, cfg); err != nil {
			return nil, err
		}
	} else if _, err := os.Stat(defaultConfigFile); err == nil {
		if err := loadYAMLFile(defaultConfigFile, cfg); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("stat default config %q: %w", defaultConfigFile, err)
	}

	if err := applyEnvOverrides(cfg); err != nil {
		return nil, err
	}

	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func loadYAMLFile(path string, cfg *Config) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config file %q: %w", path, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return fmt.Errorf("parse config file %q: %w", path, err)
	}
	return nil
}

func applyEnvOverrides(cfg *Config) error {
	overrideString(&cfg.Server.ListenAddr, "DEEPWELL_LISTEN_ADDR")
	overrideString(&cfg.Server.PublicURL, "DEEPWELL_PUBLIC_URL")
	overrideString(&cfg.DataDir, "DEEPWELL_DATA_DIR")

	overrideString(&cfg.Storage.Type, "DEEPWELL_STORAGE_TYPE")
	overrideString(&cfg.Storage.LocalPath, "DEEPWELL_STORAGE_LOCAL_PATH")
	overrideString(&cfg.Storage.S3Endpoint, "DEEPWELL_S3_ENDPOINT")
	overrideString(&cfg.Storage.S3Bucket, "DEEPWELL_S3_BUCKET")
	overrideString(&cfg.Storage.S3Region, "DEEPWELL_S3_REGION")
	overrideString(&cfg.Storage.S3AccessKey, "DEEPWELL_S3_ACCESS_KEY")
	overrideString(&cfg.Storage.S3SecretKey, "DEEPWELL_S3_SECRET_KEY")

	if v, ok := os.LookupEnv("DEEPWELL_S3_USE_SSL"); ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return fmt.Errorf("invalid DEEPWELL_S3_USE_SSL %q: %w", v, err)
		}
		cfg.Storage.S3UseSSL = b
	}

	// Support DEEPWELL_ENCRYPTION_KEY as primary, with DEEPWELL_SECRET_KEY as fallback.
	if v, ok := os.LookupEnv("DEEPWELL_ENCRYPTION_KEY"); ok && strings.TrimSpace(v) != "" {
		cfg.EncryptionKey = strings.TrimSpace(v)
	} else if v, ok := os.LookupEnv("DEEPWELL_SECRET_KEY"); ok && strings.TrimSpace(v) != "" {
		cfg.EncryptionKey = strings.TrimSpace(v)
	}

	overrideString(&cfg.AdminUser, "DEEPWELL_ADMIN_USER")
	overrideString(&cfg.AdminPassword, "DEEPWELL_ADMIN_PASSWORD")

	return nil
}

func overrideString(dst *string, envKey string) {
	if v, ok := os.LookupEnv(envKey); ok {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			*dst = trimmed
		}
	}
}

func (c *Config) normalize() {
	c.Server.ListenAddr = strings.TrimSpace(c.Server.ListenAddr)
	c.Server.PublicURL = strings.TrimRight(strings.TrimSpace(c.Server.PublicURL), "/")
	c.DataDir = strings.TrimSpace(c.DataDir)
	c.Storage.Type = strings.ToLower(strings.TrimSpace(c.Storage.Type))
	c.Storage.LocalPath = strings.TrimSpace(c.Storage.LocalPath)
	c.Storage.S3Endpoint = strings.TrimSpace(c.Storage.S3Endpoint)
	c.Storage.S3Bucket = strings.TrimSpace(c.Storage.S3Bucket)
	c.Storage.S3Region = strings.TrimSpace(c.Storage.S3Region)

	if c.Storage.Type == "" {
		c.Storage.Type = defaultStorageType
	}
	if c.Storage.Type == StorageTypeLocal && c.Storage.LocalPath == "" && c.DataDir != "" {
		c.Storage.LocalPath = filepath.Join(c.DataDir, "storage")
	}
}

// Validate verifies required configuration invariants.
func (c *Config) Validate() error {
	if c.Server.ListenAddr == "" {
		return errors.New("server.listen_addr must not be empty")
	}
	if c.DataDir == "" {
		return errors.New("data_dir must not be empty")
	}

	switch c.Storage.Type {
	case StorageTypeLocal:
		if c.Storage.LocalPath == "" {
			return errors.New("storage.local_path must not be empty for local storage")
		}
	case StorageTypeS3:
		if c.Storage.S3Endpoint == "" {
			return errors.New("storage.s3_endpoint is required when storage.type is s3")
		}
		if c.Storage.S3Bucket == "" {
			return errors.New("storage.s3_bucket is required when storage.type is s3")
		}
	default:
		return fmt.Errorf("unsupported storage.type %q (expected %q or %q)", c.Storage.Type, StorageTypeLocal, StorageTypeS3)
	}

	return nil
}

// DBPath returns the SQLite database file path under DataDir.
func (c *Config) DBPath() string {
	return filepath.Join(c.DataDir, "deepwell.db")
}

// StagingDir returns the temporary staging directory path under DataDir.
func (c *Config) StagingDir() string {
	return filepath.Join(c.DataDir, "staging")
}

// MasterKeyPath returns the auto-generated master key file path under DataDir.
func (c *Config) MasterKeyPath() string {
	return filepath.Join(c.DataDir, "master.key")
}
