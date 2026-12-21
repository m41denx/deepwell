package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Database wraps a GORM SQLite handle configured for Deepwell.
type Database struct {
	*gorm.DB
}

// Open initializes a pure-Go SQLite database via GORM with WAL mode,
// busy_timeout=10000, foreign_keys=ON, and runs schema auto-migrations.
func Open(dsn string) (*Database, error) {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return nil, errors.New("database dsn must not be empty")
	}

	isMemory := trimmed == ":memory:" || strings.Contains(trimmed, "mode=memory")
	if !isMemory && !strings.HasPrefix(trimmed, "file:") {
		dir := filepath.Dir(trimmed)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create database directory %q: %w", dir, err)
			}
		}
	}

	driverDSN := withSQLitePragmas(trimmed, isMemory)
	gormDB, err := gorm.Open(sqlite.Open(driverDSN), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}

	sqlDB, err := gormDB.DB()
	if err != nil {
		return nil, fmt.Errorf("get underlying sql.DB: %w", err)
	}
	// Serialize writes on a single connection to eliminate SQLITE_BUSY under
	// concurrent mirror/pull-through goroutines and keep :memory: DBs persistent.
	sqlDB.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA busy_timeout = 10000;",
		"PRAGMA foreign_keys = ON;",
	}
	if !isMemory {
		pragmas = append([]string{
			"PRAGMA journal_mode = WAL;",
			"PRAGMA synchronous = NORMAL;",
		}, pragmas...)
	}
	for _, stmt := range pragmas {
		if err := gormDB.Exec(stmt).Error; err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("execute %q: %w", stmt, err)
		}
	}

	if err := gormDB.AutoMigrate(AllModels()...); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("auto-migrate schema: %w", err)
	}

	return &Database{DB: gormDB}, nil
}

func withSQLitePragmas(dsn string, isMemory bool) string {
	if dsn == ":memory:" {
		return dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	params := []string{
		"_pragma=busy_timeout(10000)",
		"_pragma=foreign_keys(1)",
	}
	if !isMemory {
		params = append(params, "_pragma=journal_mode(WAL)", "_pragma=synchronous(NORMAL)")
	}
	return dsn + sep + strings.Join(params, "&")
}

// SQLDB returns the underlying *sql.DB connection pool.
func (d *Database) SQLDB() (*sql.DB, error) {
	return d.DB.DB()
}

// Close closes the underlying SQLite database connection.
func (d *Database) Close() error {
	sqlDB, err := d.DB.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// LogActivity appends an entry to the activity_logs table.
// meta may be nil, a JSON string, []byte, or any JSON-marshalable value.
func (d *Database) LogActivity(ctx context.Context, level, eventType, repoID, message string, meta any) error {
	if level == "" {
		level = ActivityLevelInfo
	}

	var metaJSON string
	switch v := meta.(type) {
	case nil:
		metaJSON = ""
	case string:
		metaJSON = v
	case []byte:
		metaJSON = string(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("marshal activity meta: %w", err)
		}
		metaJSON = string(b)
	}

	entry := ActivityLog{
		Level:     level,
		EventType: eventType,
		RepoID:    repoID,
		Message:   message,
		MetaJSON:  metaJSON,
	}
	if err := d.WithContext(ctx).Create(&entry).Error; err != nil {
		return fmt.Errorf("insert activity log: %w", err)
	}
	return nil
}
