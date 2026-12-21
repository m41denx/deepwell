package db

import "time"

// Role, token scope, repository, file, job, and activity constants.
const (
	RoleAdmin = "admin"

	TokenScopeRead  = "read"
	TokenScopeAdmin = "admin"

	RepoKindModel   = "model"
	RepoKindDataset = "dataset"

	RepoOriginCurated     = "curated"
	RepoOriginPullThrough = "pull_through"

	RepoStatusPending            = "pending"
	RepoStatusSyncing            = "syncing"
	RepoStatusSynced             = "synced"
	RepoStatusPartial            = "partial"
	RepoStatusUpstreamGone       = "upstream_gone"
	RepoStatusUpstreamRestricted = "upstream_restricted"
	RepoStatusSoftTakedownReview = "soft_takedown_review"
	RepoStatusError              = "error"

	FileStateRemote      = "remote"
	FileStateDownloading = "downloading"
	FileStatePresent     = "present"
	FileStateFailed      = "failed"

	JobTriggerManual      = "manual"
	JobTriggerSchedule    = "schedule"
	JobTriggerPullThrough = "pull_through"
	JobTriggerDryRun      = "dry_run"

	JobStatusQueued    = "queued"
	JobStatusRunning   = "running"
	JobStatusPaused    = "paused"
	JobStatusCompleted = "completed"
	JobStatusFailed    = "failed"
	JobStatusCanceled  = "canceled"

	JobPhaseQueued      = "queued"
	JobPhaseResolving   = "resolving"
	JobPhaseDownloading = "downloading"
	JobPhaseVerifying   = "verifying"
	JobPhaseStoring     = "storing"
	JobPhaseFinalizing  = "finalizing"
	JobPhasePaused      = "paused"
	JobPhaseCompleted   = "completed"
	JobPhaseFailed      = "failed"
	JobPhaseCanceled    = "canceled"

	SyncPolicyPerRepo    = "per_repo"
	SyncPolicyManualOnly = "manual_only"

	ActivityLevelInfo  = "info"
	ActivityLevelWarn  = "warn"
	ActivityLevelError = "error"
)

// User represents a local Deepwell Web UI administrator account.
type User struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Username     string    `gorm:"uniqueIndex;size:128;not null" json:"username"`
	PasswordHash string    `gorm:"not null" json:"-"`
	Role         string    `gorm:"size:32;not null;default:admin" json:"role"`
	CreatedAt    time.Time `json:"created_at"`
}

// APIToken represents a scoped dw_ bearer token for HF clients or automation.
type APIToken struct {
	ID         uint       `gorm:"primaryKey" json:"id"`
	UserID     uint       `gorm:"index;not null" json:"user_id"`
	User       *User      `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Name       string     `gorm:"size:128;not null" json:"name"`
	Prefix     string     `gorm:"size:32;index;not null" json:"prefix"`
	TokenHash  string     `gorm:"uniqueIndex;size:64;not null" json:"-"`
	Scope      string     `gorm:"size:32;not null;default:read" json:"scope"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Setting stores a single key/value runtime configuration entry in SQLite.
type Setting struct {
	Key       string    `gorm:"primaryKey;size:128" json:"key"`
	Value     string    `gorm:"type:text;not null" json:"value"`
	Encrypted bool      `gorm:"not null;default:false" json:"encrypted"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Repository tracks a curated or pull-through mirrored Hugging Face model or dataset.
type Repository struct {
	ID                         uint       `gorm:"primaryKey" json:"id"`
	Kind                       string     `gorm:"uniqueIndex:idx_repo_kind_id;size:32;not null" json:"kind"`
	RepoID                     string     `gorm:"uniqueIndex:idx_repo_kind_id;size:255;not null" json:"repo_id"`
	DefaultRevision            string     `gorm:"size:128;not null;default:main" json:"default_revision"`
	Origin                     string     `gorm:"size:32;index;not null;default:curated" json:"origin"`
	Status                     string     `gorm:"size:64;index;not null;default:pending" json:"status"`
	LastError                  string     `gorm:"type:text" json:"last_error"`
	ScheduleCron               *string    `gorm:"size:128" json:"schedule_cron"`
	SyncEnabled                bool       `gorm:"not null;default:true" json:"sync_enabled"`
	AllowPullThroughUnselected bool       `gorm:"not null;default:false" json:"allow_pull_through_unselected"`
	SelectionJSON              string     `gorm:"type:text" json:"selection_json"`
	CardSummary                string     `gorm:"type:text" json:"card_summary"`
	UpstreamSHA                string     `gorm:"size:64" json:"upstream_sha"`
	LocalSHA                   string     `gorm:"size:64" json:"local_sha"`
	TotalSelectedBytes         int64      `gorm:"not null;default:0" json:"total_selected_bytes"`
	StoredBytes                int64      `gorm:"not null;default:0" json:"stored_bytes"`
	LastSyncedAt               *time.Time `json:"last_synced_at"`
	Labels                     []Label    `gorm:"many2many:repository_labels;constraint:OnDelete:CASCADE" json:"labels,omitempty"`
	CreatedAt                  time.Time  `json:"created_at"`
	UpdatedAt                  time.Time  `json:"updated_at"`
}

// Label is a user-defined tag (e.g. "edge", "cyber", "uncensored") assignable to repositories.
type Label struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	Name        string    `gorm:"uniqueIndex;size:64;not null" json:"name"`
	Color       string    `gorm:"size:32;not null;default:zinc" json:"color"`
	Description string    `gorm:"size:255" json:"description"`
	CreatedAt   time.Time `json:"created_at"`
}

// RepoRef maps a branch, tag, or ref name (e.g., main, refs/convert/parquet)
// to an active local Snapshot and optional pending soft-takedown Snapshot.
type RepoRef struct {
	ID                uint        `gorm:"primaryKey" json:"id"`
	RepositoryID      uint        `gorm:"uniqueIndex:idx_reporef_repo_name;not null" json:"repository_id"`
	Repository        *Repository `gorm:"foreignKey:RepositoryID;constraint:OnDelete:CASCADE" json:"-"`
	RefName           string      `gorm:"uniqueIndex:idx_reporef_repo_name;size:255;not null" json:"ref_name"`
	SnapshotID        uint        `gorm:"index;not null" json:"snapshot_id"`
	PendingSnapshotID *uint       `gorm:"index" json:"pending_snapshot_id"`
	Tracked           bool        `gorm:"not null;default:true" json:"tracked"`
	CheckedAt         *time.Time  `json:"checked_at"`
	UpdatedAt         time.Time   `json:"updated_at"`
}

// Snapshot represents an immutable upstream commit captured for a Repository.
type Snapshot struct {
	ID            uint        `gorm:"primaryKey" json:"id"`
	RepositoryID  uint        `gorm:"uniqueIndex:idx_snapshot_repo_sha;not null" json:"repository_id"`
	Repository    *Repository `gorm:"foreignKey:RepositoryID;constraint:OnDelete:CASCADE" json:"-"`
	CommitSHA     string      `gorm:"uniqueIndex:idx_snapshot_repo_sha;size:64;not null" json:"commit_sha"`
	RawInfoJSON   string      `gorm:"type:text" json:"raw_info_json,omitempty"`
	ReadmeContent string      `gorm:"type:text" json:"readme_content,omitempty"`
	CreatedAt     time.Time   `json:"created_at"`
}

// Blob tracks a content-addressed object stored in BlobStore by SHA-256 digest.
type Blob struct {
	SHA256      string    `gorm:"primaryKey;size:64" json:"sha256"`
	StorageKey  string    `gorm:"size:512;not null" json:"storage_key"`
	Size        int64     `gorm:"not null" json:"size"`
	ContentType string    `gorm:"size:255" json:"content_type"`
	RefCount    int64     `gorm:"not null;default:0" json:"ref_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// FileEntry maps a path inside a Snapshot to its classification, selection state, and Blob.
type FileEntry struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	SnapshotID uint      `gorm:"uniqueIndex:idx_fileentry_snap_path;not null" json:"snapshot_id"`
	Snapshot   *Snapshot `gorm:"foreignKey:SnapshotID;constraint:OnDelete:CASCADE" json:"-"`
	Path       string    `gorm:"uniqueIndex:idx_fileentry_snap_path;size:1024;not null" json:"path"`
	Size       int64     `gorm:"not null;default:0" json:"size"`
	OID        string    `gorm:"size:128;index" json:"oid"`
	LFS        bool      `gorm:"not null;default:false" json:"lfs"`
	BlobSHA256 *string   `gorm:"size:64;index" json:"blob_sha256"`
	Blob       *Blob     `gorm:"foreignKey:BlobSHA256;references:SHA256;constraint:OnDelete:SET NULL" json:"-"`
	State      string    `gorm:"size:32;index;not null;default:remote" json:"state"`
	Category   string    `gorm:"size:32;index" json:"category"`
	GroupKey   string    `gorm:"size:255" json:"group_key"`
	ShardIndex int       `gorm:"not null;default:0" json:"shard_index"`
	ShardTotal int       `gorm:"not null;default:0" json:"shard_total"`
	Selected   bool      `gorm:"not null;default:false" json:"selected"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// SyncJob records a mirror synchronization, dry run, or pull-through transfer job.
type SyncJob struct {
	ID               uint        `gorm:"primaryKey" json:"id"`
	RepositoryID     uint        `gorm:"index;not null" json:"repository_id"`
	Repository       *Repository `gorm:"foreignKey:RepositoryID;constraint:OnDelete:CASCADE" json:"repository,omitempty"`
	Trigger          string      `gorm:"size:32;not null" json:"trigger"`
	Status           string      `gorm:"size:32;index;not null;default:queued" json:"status"`
	Phase            string      `gorm:"size:32;not null;default:queued" json:"phase"`
	TotalFiles       int         `gorm:"not null;default:0" json:"total_files"`
	CompletedFiles   int         `gorm:"not null;default:0" json:"completed_files"`
	TotalBytes       int64       `gorm:"not null;default:0" json:"total_bytes"`
	TransferredBytes int64       `gorm:"not null;default:0" json:"transferred_bytes"`
	CurrentFile      string      `gorm:"size:1024" json:"current_file"`
	ErrorMessage     string      `gorm:"type:text" json:"error_message"`
	SummaryJSON      string      `gorm:"type:text" json:"summary_json"`
	StartedAt        *time.Time  `json:"started_at"`
	FinishedAt       *time.Time  `json:"finished_at"`
	CreatedAt        time.Time   `json:"created_at"`
}

// ActivityLog records chronological operational, security, and sync events.
type ActivityLog struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Level     string    `gorm:"size:16;index;not null;default:info" json:"level"`
	EventType string    `gorm:"size:64;index;not null" json:"event_type"`
	RepoID    string    `gorm:"size:255;index" json:"repo_id"`
	Message   string    `gorm:"type:text;not null" json:"message"`
	MetaJSON  string    `gorm:"type:text" json:"meta_json"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// AllModels returns all GORM models registered for AutoMigrate.
func AllModels() []any {
	return []any{
		&User{},
		&APIToken{},
		&Setting{},
		&Label{},
		&Repository{},
		&RepoRef{},
		&Snapshot{},
		&Blob{},
		&FileEntry{},
		&SyncJob{},
		&ActivityLog{},
	}
}
