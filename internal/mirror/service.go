package mirror

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	defaultRevision         = "main"
	progressEmitInterval    = 250 * time.Millisecond
	downloadCopyBufferBytes = 256 * 1024
	hashReadBufferBytes     = 4 * 1024 * 1024
	maxZeroProgressRetries  = 5
)

// Sentinel errors returned by Service operations.
var (
	ErrRepoNotFound      = errors.New("mirror: repository not found")
	ErrSnapshotNotFound  = errors.New("mirror: snapshot not found")
	ErrActiveSnapshot    = errors.New("mirror: cannot delete active snapshot")
	ErrNoPendingSnapshot = errors.New("mirror: no pending soft-takedown snapshot to approve")
	ErrJobNotFound       = errors.New("mirror: sync job not found")
	ErrSyncInProgress    = errors.New("mirror: sync already in progress for repository")
	ErrFileNotFound      = errors.New("mirror: file not found in active snapshot")
	ErrInvalidRequest    = errors.New("mirror: invalid request")
)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// InspectResult holds the live upstream inspection payload for a Hugging Face repository.
type InspectResult struct {
	Info         upstream.RemoteRepoInfo   `json:"info"`
	Tree         classifier.ClassifiedTree `json:"tree"`
	Readme       string                    `json:"readme,omitempty"`
	ExistingRepo *db.Repository            `json:"existing_repo,omitempty"`
}

// CreateMirrorRequest defines parameters for creating or updating a curated mirror.
type CreateMirrorRequest struct {
	Kind                       upstream.RepoKind        `json:"kind"`
	RepoID                     string                   `json:"repo_id"`
	Revision                   string                   `json:"revision"`
	Selection                  classifier.SelectionSpec `json:"selection"`
	ScheduleCron               *string                  `json:"schedule_cron,omitempty"`
	SyncEnabled                *bool                    `json:"sync_enabled,omitempty"`
	AllowPullThroughUnselected *bool                    `json:"allow_pull_through_unselected,omitempty"`
	StartSync                  bool                     `json:"start_sync"`
}

// UpdateMirrorRequest defines partial updates to a mirrored repository's settings.
type UpdateMirrorRequest struct {
	Selection                  *classifier.SelectionSpec `json:"selection,omitempty"`
	ScheduleCron               *string                   `json:"schedule_cron,omitempty"`
	ClearScheduleCron          bool                      `json:"clear_schedule_cron,omitempty"`
	SyncEnabled                *bool                     `json:"sync_enabled,omitempty"`
	AllowPullThroughUnselected *bool                     `json:"allow_pull_through_unselected,omitempty"`
	DetachDeselected           bool                      `json:"detach_deselected,omitempty"`
}

// DryRunResult summarizes what a sync would do without modifying local blobs or refs.
type DryRunResult struct {
	RepoID             string   `json:"repo_id"`
	LocalSHA           string   `json:"local_sha"`
	UpstreamSHA        string   `json:"upstream_sha"`
	CommitChanged      bool     `json:"commit_changed"`
	UpToDate           bool     `json:"up_to_date"`
	FilesToDownload    []string `json:"files_to_download"`
	ReusedFiles        []string `json:"reused_files"`
	DroppedFiles       []string `json:"dropped_files"`
	SoftTakedownWarn   bool     `json:"soft_takedown_warning"`
	BytesToDownload    int64    `json:"bytes_to_download"`
	TotalSelectedFiles int      `json:"total_selected_files"`
	TotalSelectedBytes int64    `json:"total_selected_bytes"`
}

// StorageBreakdown reports Deepwell's stored footprint alongside host disk
// capacity for the volume where mirrored blobs reside.
type StorageBreakdown struct {
	StorageType    string `json:"storage_type"`
	Path           string `json:"path,omitempty"`
	DiskAvailable  bool   `json:"disk_available"`
	DiskTotalBytes int64  `json:"disk_total_bytes"`
	DiskFreeBytes  int64  `json:"disk_free_bytes"`
	ModelsBytes    int64  `json:"models_bytes"`
	DatasetsBytes  int64  `json:"datasets_bytes"`
	OtherBytes     int64  `json:"other_bytes"`
}

// DashboardStats aggregates top-level metrics for the Web UI dashboard.
type DashboardStats struct {
	TotalRepos     int64            `json:"total_repos"`
	ModelsCount    int64            `json:"models_count"`
	DatasetsCount  int64            `json:"datasets_count"`
	StoredBytes    int64            `json:"stored_bytes"`
	ActiveJobs     int64            `json:"active_jobs"`
	ProtectedCount int64            `json:"protected_count"`
	StorageType    string           `json:"storage_type"`
	Storage        StorageBreakdown `json:"storage"`
}

// ProgressEvent is published over events.Hub as EventProgress during active transfers.
type ProgressEvent struct {
	JobID          uint    `json:"job_id"`
	RepositoryID   uint    `json:"repository_id"`
	RepoID         string  `json:"repo_id"`
	Phase          string  `json:"phase"`
	File           string  `json:"file"`
	BytesDone      int64   `json:"bytes_done"`
	BytesTotal     int64   `json:"bytes_total"`
	CompletedFiles int     `json:"completed_files"`
	TotalFiles     int     `json:"total_files"`
	SpeedBPS       float64 `json:"speed_bps"`
	ETASeconds     int64   `json:"eta_seconds"`
}

// CardSummary is persisted as JSON in Repository.CardSummary.
type CardSummary struct {
	PipelineTag  string   `json:"pipeline_tag,omitempty"`
	License      string   `json:"license,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Gated        bool     `json:"gated"`
	Downloads    int      `json:"downloads"`
	Likes        int      `json:"likes"`
	LastModified string   `json:"last_modified,omitempty"`
}

// Service orchestrates upstream inspection, curated mirror creation, resumable
// background synchronization, takedown/soft-takedown safety, snapshot management,
// and unreferenced blob garbage collection.
type Service struct {
	db         *db.Database
	vault      *crypto.Vault
	store      store.BlobStore
	upstream   upstream.UpstreamClient
	classifier classifier.FileClassifier
	hub        *events.Hub
	stagingDir string

	mu         sync.Mutex
	activeJobs map[uint]context.CancelFunc
	activeRepo map[uint]uint // repositoryID -> jobID
	pausedJobs map[uint]bool // jobID -> true when canceled specifically for pause
	wg         sync.WaitGroup
	gcMu       sync.Mutex

	jobSem    *DynamicSemaphore
	threadSem *DynamicSemaphore
	limiter   *BandwidthLimiter
}

// NewService constructs a mirror Service.
func NewService(
	database *db.Database,
	vault *crypto.Vault,
	blobStore store.BlobStore,
	upstreamClient upstream.UpstreamClient,
	fileClassifier classifier.FileClassifier,
	hub *events.Hub,
	stagingDir string,
) *Service {
	if fileClassifier == nil {
		fileClassifier = classifier.New()
	}
	if hub == nil {
		hub = events.NewHub()
	}
	svc := &Service{
		db:         database,
		vault:      vault,
		store:      blobStore,
		upstream:   upstreamClient,
		classifier: fileClassifier,
		hub:        hub,
		stagingDir: stagingDir,
		activeJobs: make(map[uint]context.CancelFunc),
		activeRepo: make(map[uint]uint),
		pausedJobs: make(map[uint]bool),
		jobSem:     NewDynamicSemaphore(db.DefaultMaxConcurrentJobs),
		threadSem:  NewDynamicSemaphore(db.DefaultMaxParallelThreads),
		limiter:    NewBandwidthLimiter(0),
	}
	if database != nil {
		if settings, err := database.GetRuntimeSettings(context.Background(), vault); err == nil {
			svc.ApplyRuntimeSettings(settings)
		}
	}
	return svc
}

// ApplyRuntimeSettings updates live concurrency semaphores and bandwidth limits.
func (s *Service) ApplyRuntimeSettings(settings *db.RuntimeSettings) {
	if settings == nil {
		return
	}
	if settings.MaxConcurrentJobs >= 1 {
		s.jobSem.SetLimit(settings.MaxConcurrentJobs)
	}
	threads := settings.MaxParallelThreads
	if threads < 1 {
		threads = settings.MaxConcurrentDownloads
	}
	if threads >= 1 {
		s.threadSem.SetLimit(threads)
	}
	var bps int64
	if settings.DownloadSpeedLimitMBPS > 0 {
		bps = int64(settings.DownloadSpeedLimitMBPS * 1024 * 1024)
	}
	s.limiter.SetBytesPerSec(bps)
}

func (s *Service) refreshConcurrencySettings(ctx context.Context) {
	if s.db == nil {
		return
	}
	if settings, err := s.db.GetRuntimeSettings(ctx, s.vault); err == nil {
		s.ApplyRuntimeSettings(settings)
	}
}

// Wait blocks until all in-flight asynchronous sync jobs have exited.
func (s *Service) Wait() {
	s.wg.Wait()
}

// Shutdown cancels all running sync jobs and waits for background workers to exit.
func (s *Service) Shutdown() {
	s.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.activeJobs))
	for _, cancel := range s.activeJobs {
		cancels = append(cancels, cancel)
	}
	s.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	s.wg.Wait()
}

// StagingPath returns the deterministic .part staging file path for a file entry.
func (s *Service) StagingPath(repoID uint, commitSHA, filePath string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%s", repoID, commitSHA, filePath)))
	return filepath.Join(s.stagingDir, hex.EncodeToString(sum[:])+".part")
}

// InspectUpstream queries the upstream Hugging Face hub for repository metadata,
// recursive file tree, and README, classifies the files, and checks whether the
// repository is already mirrored in Deepwell.
func (s *Service) InspectUpstream(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (*InspectResult, error) {
	parsedKind, err := upstream.ParseRepoKind(string(kind))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	repoID = strings.Trim(strings.TrimSpace(repoID), "/")
	if repoID == "" {
		return nil, fmt.Errorf("%w: repo_id must not be empty", ErrInvalidRequest)
	}
	rev := normalizeRevision(revision)

	info, err := s.upstream.RepoInfo(ctx, parsedKind, repoID, rev)
	if err != nil {
		return nil, err
	}
	files, err := s.upstream.ListTree(ctx, parsedKind, repoID, rev)
	if err != nil {
		return nil, err
	}

	readme, readmeErr := s.upstream.FetchReadme(ctx, parsedKind, repoID, rev)
	if readmeErr != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	tree := s.classifier.Classify(string(parsedKind), toFileInputs(files), readme)

	res := &InspectResult{
		Info:   info,
		Tree:   tree,
		Readme: readme,
	}

	lookupID := info.ID
	if lookupID == "" {
		lookupID = repoID
	}
	var existing db.Repository
	err = s.db.WithContext(ctx).
		Where("kind = ? AND (repo_id = ? OR repo_id = ?)", string(parsedKind), lookupID, repoID).
		First(&existing).Error
	if err == nil {
		res.ExistingRepo = &existing
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("lookup existing repository: %w", err)
	}

	return res, nil
}

// CreateOrUpdateMirror creates or updates a curated repository mirror, initializes
// its Snapshot, RepoRef, and classified FileEntry rows, and optionally starts a sync.
func (s *Service) CreateOrUpdateMirror(ctx context.Context, req CreateMirrorRequest) (*db.Repository, *db.SyncJob, error) {
	parsedKind, err := upstream.ParseRepoKind(string(req.Kind))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	repoID := strings.Trim(strings.TrimSpace(req.RepoID), "/")
	if repoID == "" {
		return nil, nil, fmt.Errorf("%w: repo_id must not be empty", ErrInvalidRequest)
	}
	rev := normalizeRevision(req.Revision)

	var normalizedCron *string
	if req.ScheduleCron != nil {
		trimmed := strings.TrimSpace(*req.ScheduleCron)
		if trimmed != "" {
			if _, err := cronParser.Parse(trimmed); err != nil {
				return nil, nil, fmt.Errorf("%w: invalid schedule_cron %q: %v", ErrInvalidRequest, trimmed, err)
			}
			normalizedCron = &trimmed
		}
	}

	info, err := s.upstream.RepoInfo(ctx, parsedKind, repoID, rev)
	if err != nil {
		return nil, nil, err
	}
	remoteFiles, err := s.upstream.ListTree(ctx, parsedKind, repoID, rev)
	if err != nil {
		return nil, nil, err
	}
	readme, readmeErr := s.upstream.FetchReadme(ctx, parsedKind, repoID, rev)
	if readmeErr != nil && ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}

	canonicalID := info.ID
	if canonicalID == "" {
		canonicalID = repoID
	}
	commitSHA := strings.TrimSpace(info.SHA)
	if commitSHA == "" {
		commitSHA = "rev:" + rev
	}

	classified := s.classifier.Classify(string(parsedKind), toFileInputs(remoteFiles), readme)
	selResult := s.classifier.ResolveSelection(classified, req.Selection)

	selectionJSONBytes, err := json.Marshal(req.Selection)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal selection spec: %w", err)
	}
	cardSummary := buildCardSummaryJSON(info)

	var repo db.Repository
	var created bool
	now := time.Now().UTC()

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		findErr := tx.Where("kind = ? AND repo_id = ?", string(parsedKind), canonicalID).First(&repo).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			created = true
			syncEnabled := true
			if req.SyncEnabled != nil {
				syncEnabled = *req.SyncEnabled
			}
			allowPT := false
			if req.AllowPullThroughUnselected != nil {
				allowPT = *req.AllowPullThroughUnselected
			}
			repo = db.Repository{
				Kind:                       string(parsedKind),
				RepoID:                     canonicalID,
				DefaultRevision:            rev,
				Origin:                     db.RepoOriginCurated,
				Status:                     db.RepoStatusPending,
				ScheduleCron:               normalizedCron,
				SyncEnabled:                syncEnabled,
				AllowPullThroughUnselected: allowPT,
				SelectionJSON:              string(selectionJSONBytes),
				CardSummary:                cardSummary,
				UpstreamSHA:                commitSHA,
				TotalSelectedBytes:         selResult.TotalSize,
			}
			if err := tx.Create(&repo).Error; err != nil {
				return fmt.Errorf("create repository: %w", err)
			}
			// GORM omits zero-value booleans when a column has default:true; persist false explicitly.
			if !syncEnabled {
				if err := tx.Model(&repo).Update("sync_enabled", false).Error; err != nil {
					return fmt.Errorf("persist sync_enabled=false: %w", err)
				}
				repo.SyncEnabled = false
			}
		} else if findErr != nil {
			return fmt.Errorf("query repository: %w", findErr)
		} else {
			repo.DefaultRevision = rev
			repo.Origin = db.RepoOriginCurated
			repo.SelectionJSON = string(selectionJSONBytes)
			repo.CardSummary = cardSummary
			repo.UpstreamSHA = commitSHA
			repo.TotalSelectedBytes = selResult.TotalSize
			if req.ScheduleCron != nil {
				repo.ScheduleCron = normalizedCron
			}
			if req.SyncEnabled != nil {
				repo.SyncEnabled = *req.SyncEnabled
			}
			if req.AllowPullThroughUnselected != nil {
				repo.AllowPullThroughUnselected = *req.AllowPullThroughUnselected
			}
			if err := tx.Save(&repo).Error; err != nil {
				return fmt.Errorf("update repository: %w", err)
			}
		}

		snap, err := upsertSnapshotTx(tx, repo.ID, commitSHA, string(info.RawJSON), readme)
		if err != nil {
			return err
		}

		if err := populateSnapshotEntriesTx(tx, repo.ID, snap.ID, classified, selResult.SelectedSet); err != nil {
			return err
		}

		var ref db.RepoRef
		refErr := tx.Where("repository_id = ? AND ref_name = ?", repo.ID, rev).First(&ref).Error
		if errors.Is(refErr, gorm.ErrRecordNotFound) {
			ref = db.RepoRef{
				RepositoryID: repo.ID,
				RefName:      rev,
				SnapshotID:   snap.ID,
				Tracked:      true,
				CheckedAt:    &now,
			}
			if err := tx.Create(&ref).Error; err != nil {
				return fmt.Errorf("create repo ref: %w", err)
			}
		} else if refErr != nil {
			return fmt.Errorf("query repo ref: %w", refErr)
		} else {
			ref.SnapshotID = snap.ID
			ref.PendingSnapshotID = nil
			ref.Tracked = true
			ref.CheckedAt = &now
			if err := tx.Save(&ref).Error; err != nil {
				return fmt.Errorf("update repo ref: %w", err)
			}
		}

		if err := recomputeRepoMetricsTx(tx, &repo, snap.ID, true); err != nil {
			return err
		}
		if repo.Status == db.RepoStatusSynced {
			repo.LocalSHA = snap.CommitSHA
			repo.LastSyncedAt = &now
			if err := tx.Save(&repo).Error; err != nil {
				return fmt.Errorf("save synced repository: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	eventType := "mirror.updated"
	msg := fmt.Sprintf("Updated mirror configuration for %s", repo.RepoID)
	if created {
		eventType = "mirror.created"
		msg = fmt.Sprintf("Created mirror for %s (%d selected files)", repo.RepoID, selResult.FileCount)
	}
	s.logActivity(ctx, db.ActivityLevelInfo, eventType, repo.RepoID, msg, map[string]any{
		"repository_id": repo.ID,
		"revision":      rev,
		"selected":      selResult.FileCount,
	})

	if req.StartSync {
		job, err := s.StartSync(ctx, repo.ID, db.JobTriggerManual)
		if err != nil {
			return &repo, nil, err
		}
		return &repo, job, nil
	}

	return &repo, nil, nil
}

// UpdateMirrorSettings updates selection rules, schedule, sync toggle, or
// pull-through policy for an existing repository. When DetachDeselected is true,
// deselected files in the active snapshot have BlobSHA256 cleared and State reset
// to "remote" so subsequent GC can reclaim unreferenced blobs.
func (s *Service) UpdateMirrorSettings(ctx context.Context, repoID uint, req UpdateMirrorRequest) (*db.Repository, error) {
	var normalizedCron *string
	setCron := false
	if req.ClearScheduleCron {
		setCron = true
		normalizedCron = nil
	} else if req.ScheduleCron != nil {
		setCron = true
		trimmed := strings.TrimSpace(*req.ScheduleCron)
		if trimmed != "" {
			if _, err := cronParser.Parse(trimmed); err != nil {
				return nil, fmt.Errorf("%w: invalid schedule_cron %q: %v", ErrInvalidRequest, trimmed, err)
			}
			normalizedCron = &trimmed
		}
	}

	var repo db.Repository
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&repo, repoID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRepoNotFound
			}
			return fmt.Errorf("load repository: %w", err)
		}

		if setCron {
			repo.ScheduleCron = normalizedCron
		}
		if req.SyncEnabled != nil {
			repo.SyncEnabled = *req.SyncEnabled
		}
		if req.AllowPullThroughUnselected != nil {
			repo.AllowPullThroughUnselected = *req.AllowPullThroughUnselected
		}

		activeSnap, err := loadActiveSnapshotTx(tx, &repo)
		if err != nil {
			return err
		}

		if req.Selection != nil {
			rawSel, err := json.Marshal(req.Selection)
			if err != nil {
				return fmt.Errorf("marshal selection spec: %w", err)
			}
			repo.SelectionJSON = string(rawSel)

			if activeSnap != nil {
				var entries []db.FileEntry
				if err := tx.Where("snapshot_id = ?", activeSnap.ID).Find(&entries).Error; err != nil {
					return fmt.Errorf("load active snapshot entries: %w", err)
				}
				inputs := make([]classifier.FileInput, len(entries))
				for i, e := range entries {
					inputs[i] = classifier.FileInput{
						Path: e.Path,
						Size: e.Size,
						OID:  e.OID,
						LFS:  e.LFS,
					}
				}
				tree := s.classifier.Classify(repo.Kind, inputs, activeSnap.ReadmeContent)
				sel := s.classifier.ResolveSelection(tree, *req.Selection)

				for _, e := range entries {
					wantSelected := sel.SelectedSet[e.Path]
					updates := map[string]any{}
					if e.Selected != wantSelected {
						updates["selected"] = wantSelected
					}
					if !wantSelected && req.DetachDeselected {
						updates["blob_sha256"] = nil
						updates["state"] = db.FileStateRemote
					}
					if len(updates) > 0 {
						if err := tx.Model(&db.FileEntry{}).Where("id = ?", e.ID).Updates(updates).Error; err != nil {
							return fmt.Errorf("update file entry %q: %w", e.Path, err)
						}
					}
				}
			}
		} else if req.DetachDeselected && activeSnap != nil {
			if err := tx.Model(&db.FileEntry{}).
				Where("snapshot_id = ? AND selected = ?", activeSnap.ID, false).
				Updates(map[string]any{
					"blob_sha256": nil,
					"state":       db.FileStateRemote,
				}).Error; err != nil {
				return fmt.Errorf("detach deselected entries: %w", err)
			}
		}

		if activeSnap != nil {
			preserveProtected := isProtectedStatus(repo.Status) || repo.Status == db.RepoStatusSyncing
			if err := recomputeRepoMetricsTx(tx, &repo, activeSnap.ID, !preserveProtected); err != nil {
				return err
			}
		} else {
			if err := tx.Save(&repo).Error; err != nil {
				return fmt.Errorf("save repository: %w", err)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	s.logActivity(ctx, db.ActivityLevelInfo, "mirror.settings_updated", repo.RepoID,
		fmt.Sprintf("Updated settings for %s", repo.RepoID), map[string]any{
			"repository_id":     repo.ID,
			"detach_deselected": req.DetachDeselected,
		})

	return &repo, nil
}

// StartSync launches an asynchronous resumable synchronization job for repoID.
func (s *Service) StartSync(ctx context.Context, repoID uint, trigger string) (*db.SyncJob, error) {
	var repo db.Repository
	if err := s.db.WithContext(ctx).First(&repo, repoID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRepoNotFound
		}
		return nil, fmt.Errorf("load repository: %w", err)
	}

	trigger = strings.TrimSpace(trigger)
	if trigger == "" {
		trigger = db.JobTriggerManual
	}

	s.mu.Lock()
	if _, exists := s.activeRepo[repoID]; exists {
		s.mu.Unlock()
		return nil, ErrSyncInProgress
	}

	job := db.SyncJob{
		RepositoryID: repo.ID,
		Trigger:      trigger,
		Status:       db.JobStatusQueued,
		Phase:        db.JobPhaseQueued,
	}
	if err := s.db.WithContext(ctx).Create(&job).Error; err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("create sync job: %w", err)
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	s.activeJobs[job.ID] = cancel
	s.activeRepo[repo.ID] = job.ID
	s.wg.Add(1)
	s.mu.Unlock()

	job.Repository = &repo
	s.publishJob(job)
	slog.Info("mirror sync job queued", "job_id", job.ID, "repo", repo.RepoID, "trigger", trigger)

	go s.runSyncJob(jobCtx, job.ID, repo.ID)

	return &job, nil
}

// DryRunSync queries upstream and computes the delta against the active local
// snapshot without mutating blobs, snapshots, refs, or repository status.
func (s *Service) DryRunSync(ctx context.Context, repoID uint) (*DryRunResult, error) {
	var repo db.Repository
	if err := s.db.WithContext(ctx).First(&repo, repoID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRepoNotFound
		}
		return nil, fmt.Errorf("load repository: %w", err)
	}

	rev := normalizeRevision(repo.DefaultRevision)
	parsedKind := upstream.RepoKind(repo.Kind)

	info, err := s.upstream.RepoInfo(ctx, parsedKind, repo.RepoID, rev)
	if err != nil {
		return nil, err
	}
	remoteFiles, err := s.upstream.ListTree(ctx, parsedKind, repo.RepoID, rev)
	if err != nil {
		return nil, err
	}
	readme, readmeErr := s.upstream.FetchReadme(ctx, parsedKind, repo.RepoID, rev)
	if readmeErr != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	spec := parseSelectionSpec(repo.SelectionJSON)
	classified := s.classifier.Classify(repo.Kind, toFileInputs(remoteFiles), readme)
	sel := s.classifier.ResolveSelection(classified, spec)

	commitSHA := strings.TrimSpace(info.SHA)
	if commitSHA == "" {
		commitSHA = "rev:" + rev
	}

	activeSnap, err := loadActiveSnapshotTx(s.db.WithContext(ctx), &repo)
	if err != nil {
		return nil, err
	}

	var activeEntries []db.FileEntry
	if activeSnap != nil {
		if err := s.db.WithContext(ctx).Where("snapshot_id = ?", activeSnap.ID).Find(&activeEntries).Error; err != nil {
			return nil, fmt.Errorf("load active entries: %w", err)
		}
	}

	newPaths := make(map[string]classifier.ClassifiedFile, len(classified.Files))
	for _, cf := range classified.Files {
		newPaths[cf.Path] = cf
	}

	commitChanged := activeSnap == nil || activeSnap.CommitSHA != commitSHA
	dropped := detectDroppedSelectedFiles(activeEntries, newPaths)
	softTakedown := commitChanged && len(dropped) > 0

	// Build reusable blob lookup from existing blobs and prior present entries.
	blobLookup, err := loadReusableBlobLookupTx(s.db.WithContext(ctx), repo.ID)
	if err != nil {
		return nil, err
	}

	filesToDownload := make([]string, 0)
	reusedFiles := make([]string, 0)
	var bytesToDownload int64

	for _, p := range sel.SelectedPaths {
		cf := newPaths[p]
		if _, ok := blobLookup.match(cf.OID, cf.Size, cf.LFS); ok {
			reusedFiles = append(reusedFiles, p)
		} else {
			filesToDownload = append(filesToDownload, p)
			bytesToDownload += cf.Size
		}
	}

	localSHA := repo.LocalSHA
	if localSHA == "" && activeSnap != nil {
		localSHA = activeSnap.CommitSHA
	}

	res := &DryRunResult{
		RepoID:             repo.RepoID,
		LocalSHA:           localSHA,
		UpstreamSHA:        commitSHA,
		CommitChanged:      commitChanged,
		UpToDate:           !commitChanged && len(filesToDownload) == 0 && !softTakedown,
		FilesToDownload:    filesToDownload,
		ReusedFiles:        reusedFiles,
		DroppedFiles:       dropped,
		SoftTakedownWarn:   softTakedown,
		BytesToDownload:    bytesToDownload,
		TotalSelectedFiles: sel.FileCount,
		TotalSelectedBytes: sel.TotalSize,
	}

	scanMsg := fmt.Sprintf("Scanned %s: up to date at %s", repo.RepoID, shortSHA(commitSHA))
	scanLevel := db.ActivityLevelInfo
	if softTakedown {
		scanLevel = db.ActivityLevelWarn
		scanMsg = fmt.Sprintf("Scanned %s: %d mirrored file(s) dropped upstream", repo.RepoID, len(dropped))
	} else if !res.UpToDate {
		scanMsg = fmt.Sprintf("Scanned %s: %d file(s) to download (%d reused)", repo.RepoID, len(filesToDownload), len(reusedFiles))
	}
	s.logActivity(ctx, scanLevel, "mirror.dry_run", repo.RepoID, scanMsg, map[string]any{
		"repository_id":     repo.ID,
		"local_sha":         localSHA,
		"upstream_sha":      commitSHA,
		"files_to_download": len(filesToDownload),
		"reused_files":      len(reusedFiles),
	})

	return res, nil
}

// ApproveSoftTakedown advances the repository's default RepoRef to its pending
// soft-takedown snapshot, clears PendingSnapshotID, and triggers a sync if any
// newly selected files in the approved snapshot still need to be downloaded.
func (s *Service) ApproveSoftTakedown(ctx context.Context, repoID uint) (*db.Repository, error) {
	var repo db.Repository
	var needsSync bool
	var approvedSHA string

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&repo, repoID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRepoNotFound
			}
			return fmt.Errorf("load repository: %w", err)
		}

		rev := normalizeRevision(repo.DefaultRevision)
		var ref db.RepoRef
		if err := tx.Where("repository_id = ? AND ref_name = ?", repo.ID, rev).First(&ref).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNoPendingSnapshot
			}
			return fmt.Errorf("load repo ref: %w", err)
		}
		if ref.PendingSnapshotID == nil || *ref.PendingSnapshotID == 0 {
			return ErrNoPendingSnapshot
		}

		var pendingSnap db.Snapshot
		if err := tx.Where("id = ? AND repository_id = ?", *ref.PendingSnapshotID, repo.ID).First(&pendingSnap).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSnapshotNotFound
			}
			return fmt.Errorf("load pending snapshot: %w", err)
		}

		now := time.Now().UTC()
		ref.SnapshotID = pendingSnap.ID
		ref.PendingSnapshotID = nil
		ref.CheckedAt = &now
		if err := tx.Save(&ref).Error; err != nil {
			return fmt.Errorf("advance repo ref: %w", err)
		}

		approvedSHA = pendingSnap.CommitSHA
		repo.LocalSHA = pendingSnap.CommitSHA
		repo.UpstreamSHA = pendingSnap.CommitSHA
		repo.LastError = ""

		if err := recomputeRepoMetricsTx(tx, &repo, pendingSnap.ID, true); err != nil {
			return err
		}
		if repo.Status == db.RepoStatusSynced {
			repo.LastSyncedAt = &now
			if err := tx.Save(&repo).Error; err != nil {
				return fmt.Errorf("save repository: %w", err)
			}
		}

		var missingCount int64
		if err := tx.Model(&db.FileEntry{}).
			Where("snapshot_id = ? AND selected = ? AND state <> ?", pendingSnap.ID, true, db.FileStatePresent).
			Count(&missingCount).Error; err != nil {
			return fmt.Errorf("count missing selected files: %w", err)
		}
		needsSync = missingCount > 0
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.logActivity(ctx, db.ActivityLevelInfo, "mirror.soft_takedown_approved", repo.RepoID,
		fmt.Sprintf("Approved soft-takedown advance to commit %s", shortSHA(approvedSHA)), map[string]any{
			"repository_id": repo.ID,
			"commit_sha":    approvedSHA,
			"needs_sync":    needsSync,
		})

	if needsSync {
		if _, err := s.StartSync(ctx, repo.ID, db.JobTriggerManual); err != nil && !errors.Is(err, ErrSyncInProgress) {
			return &repo, err
		}
	}

	return &repo, nil
}

// RollbackSnapshot pins the repository's default RepoRef and LocalSHA back to a
// previously captured historical snapshot.
func (s *Service) RollbackSnapshot(ctx context.Context, repoID uint, snapshotID uint) (*db.Repository, error) {
	var repo db.Repository
	var targetSHA string

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&repo, repoID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRepoNotFound
			}
			return fmt.Errorf("load repository: %w", err)
		}

		var snap db.Snapshot
		if err := tx.Where("id = ? AND repository_id = ?", snapshotID, repo.ID).First(&snap).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSnapshotNotFound
			}
			return fmt.Errorf("load snapshot: %w", err)
		}
		targetSHA = snap.CommitSHA

		rev := normalizeRevision(repo.DefaultRevision)
		var ref db.RepoRef
		refErr := tx.Where("repository_id = ? AND ref_name = ?", repo.ID, rev).First(&ref).Error
		if errors.Is(refErr, gorm.ErrRecordNotFound) {
			now := time.Now().UTC()
			ref = db.RepoRef{
				RepositoryID: repo.ID,
				RefName:      rev,
				SnapshotID:   snap.ID,
				Tracked:      true,
				CheckedAt:    &now,
			}
			if err := tx.Create(&ref).Error; err != nil {
				return fmt.Errorf("create repo ref: %w", err)
			}
		} else if refErr != nil {
			return fmt.Errorf("load repo ref: %w", refErr)
		} else {
			ref.SnapshotID = snap.ID
			ref.PendingSnapshotID = nil
			if err := tx.Save(&ref).Error; err != nil {
				return fmt.Errorf("update repo ref: %w", err)
			}
		}

		repo.LocalSHA = snap.CommitSHA
		updateStatus := repo.Status != db.RepoStatusUpstreamGone && repo.Status != db.RepoStatusUpstreamRestricted
		if updateStatus {
			repo.LastError = ""
		}
		if err := recomputeRepoMetricsTx(tx, &repo, snap.ID, updateStatus); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.logActivity(ctx, db.ActivityLevelInfo, "mirror.snapshot_rollback", repo.RepoID,
		fmt.Sprintf("Rolled back %s to snapshot %s", repo.RepoID, shortSHA(targetSHA)), map[string]any{
			"repository_id": repo.ID,
			"snapshot_id":   snapshotID,
			"commit_sha":    targetSHA,
		})

	return &repo, nil
}

// DeleteSnapshot deletes a historical snapshot and its FileEntry rows.
// Deleting a snapshot currently referenced as active by any RepoRef is refused.
func (s *Service) DeleteSnapshot(ctx context.Context, repoID uint, snapshotID uint) error {
	var repo db.Repository
	var snap db.Snapshot

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&repo, repoID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRepoNotFound
			}
			return fmt.Errorf("load repository: %w", err)
		}

		if err := tx.Where("id = ? AND repository_id = ?", snapshotID, repo.ID).First(&snap).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSnapshotNotFound
			}
			return fmt.Errorf("load snapshot: %w", err)
		}

		var activeCount int64
		if err := tx.Model(&db.RepoRef{}).
			Where("repository_id = ? AND snapshot_id = ?", repo.ID, snap.ID).
			Count(&activeCount).Error; err != nil {
			return fmt.Errorf("check active snapshot refs: %w", err)
		}
		if activeCount > 0 {
			return ErrActiveSnapshot
		}

		// Clear pending pointers if this snapshot was awaiting soft-takedown review.
		res := tx.Model(&db.RepoRef{}).
			Where("repository_id = ? AND pending_snapshot_id = ?", repo.ID, snap.ID).
			Update("pending_snapshot_id", nil)
		if res.Error != nil {
			return fmt.Errorf("clear pending snapshot ref: %w", res.Error)
		}
		if res.RowsAffected > 0 && repo.Status == db.RepoStatusSoftTakedownReview {
			activeSnap, err := loadActiveSnapshotTx(tx, &repo)
			if err != nil {
				return err
			}
			if activeSnap != nil {
				repo.LastError = ""
				if err := recomputeRepoMetricsTx(tx, &repo, activeSnap.ID, true); err != nil {
					return err
				}
			}
		}

		if err := tx.Where("snapshot_id = ?", snap.ID).Delete(&db.FileEntry{}).Error; err != nil {
			return fmt.Errorf("delete snapshot file entries: %w", err)
		}
		if err := tx.Delete(&snap).Error; err != nil {
			return fmt.Errorf("delete snapshot: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	s.logActivity(ctx, db.ActivityLevelInfo, "mirror.snapshot_deleted", repo.RepoID,
		fmt.Sprintf("Deleted historical snapshot %s", shortSHA(snap.CommitSHA)), map[string]any{
			"repository_id": repo.ID,
			"snapshot_id":   snapshotID,
			"commit_sha":    snap.CommitSHA,
		})

	return nil
}

// DeleteRepository removes a repository and all of its refs, snapshots, file
// entries, and sync jobs. If deleteBlobs is true, unreferenced blob GC runs
// immediately afterwards.
func (s *Service) DeleteRepository(ctx context.Context, repoID uint, deleteBlobs bool) error {
	// Cancel any active sync job for this repository before removing records.
	s.mu.Lock()
	activeJobID, hasActive := s.activeRepo[repoID]
	var cancelFn context.CancelFunc
	if hasActive {
		cancelFn = s.activeJobs[activeJobID]
	}
	s.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}

	var repo db.Repository
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&repo, repoID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRepoNotFound
			}
			return fmt.Errorf("load repository: %w", err)
		}

		var snapIDs []uint
		if err := tx.Model(&db.Snapshot{}).Where("repository_id = ?", repo.ID).Pluck("id", &snapIDs).Error; err != nil {
			return fmt.Errorf("list repository snapshots: %w", err)
		}
		if len(snapIDs) > 0 {
			if err := tx.Where("snapshot_id IN ?", snapIDs).Delete(&db.FileEntry{}).Error; err != nil {
				return fmt.Errorf("delete repository file entries: %w", err)
			}
		}
		if err := tx.Where("repository_id = ?", repo.ID).Delete(&db.RepoRef{}).Error; err != nil {
			return fmt.Errorf("delete repository refs: %w", err)
		}
		if err := tx.Where("repository_id = ?", repo.ID).Delete(&db.Snapshot{}).Error; err != nil {
			return fmt.Errorf("delete repository snapshots: %w", err)
		}
		if err := tx.Where("repository_id = ?", repo.ID).Delete(&db.SyncJob{}).Error; err != nil {
			return fmt.Errorf("delete repository jobs: %w", err)
		}
		if err := tx.Delete(&repo).Error; err != nil {
			return fmt.Errorf("delete repository: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	s.logActivity(ctx, db.ActivityLevelInfo, "mirror.deleted", repo.RepoID,
		fmt.Sprintf("Deleted repository %s", repo.RepoID), map[string]any{
			"repository_id": repo.ID,
			"delete_blobs":  deleteBlobs,
		})

	if deleteBlobs {
		if _, err := s.RunGC(ctx); err != nil {
			return err
		}
	}
	return nil
}

// PullSingleFile marks a specific file in the active snapshot as selected and
// launches an async job to download it into the BlobStore.
func (s *Service) PullSingleFile(ctx context.Context, repoID uint, filePath string) (*db.SyncJob, error) {
	filePath = strings.TrimLeft(strings.TrimSpace(filePath), "/")
	if filePath == "" {
		return nil, fmt.Errorf("%w: file path must not be empty", ErrInvalidRequest)
	}

	var repo db.Repository
	var activeSnap *db.Snapshot
	var entry db.FileEntry

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&repo, repoID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRepoNotFound
			}
			return fmt.Errorf("load repository: %w", err)
		}

		var err error
		activeSnap, err = loadActiveSnapshotTx(tx, &repo)
		if err != nil {
			return err
		}
		if activeSnap == nil {
			return ErrSnapshotNotFound
		}

		if err := tx.Where("snapshot_id = ? AND path = ?", activeSnap.ID, filePath).First(&entry).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrFileNotFound
			}
			return fmt.Errorf("load file entry: %w", err)
		}

		// Ensure selection spec persists this explicit addition for future syncs.
		spec := parseSelectionSpec(repo.SelectionJSON)
		spec.ExplicitAdd = appendUniqueString(spec.ExplicitAdd, filePath)
		spec.ExplicitRemove = removeString(spec.ExplicitRemove, filePath)
		if rawSel, err := json.Marshal(spec); err == nil {
			repo.SelectionJSON = string(rawSel)
		}

		if !entry.Selected {
			entry.Selected = true
			if err := tx.Model(&db.FileEntry{}).Where("id = ?", entry.ID).Update("selected", true).Error; err != nil {
				return fmt.Errorf("mark file selected: %w", err)
			}
		}

		preserveProtected := isProtectedStatus(repo.Status) || repo.Status == db.RepoStatusSyncing
		if err := recomputeRepoMetricsTx(tx, &repo, activeSnap.ID, !preserveProtected); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if _, exists := s.activeRepo[repo.ID]; exists {
		s.mu.Unlock()
		return nil, ErrSyncInProgress
	}

	job := db.SyncJob{
		RepositoryID: repo.ID,
		Trigger:      db.JobTriggerManual,
		Status:       db.JobStatusQueued,
		Phase:        db.JobPhaseQueued,
		TotalFiles:   1,
		TotalBytes:   entry.Size,
		CurrentFile:  entry.Path,
	}
	if err := s.db.WithContext(ctx).Create(&job).Error; err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("create pull file job: %w", err)
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	s.activeJobs[job.ID] = cancel
	s.activeRepo[repo.ID] = job.ID
	s.wg.Add(1)
	s.mu.Unlock()

	job.Repository = &repo
	s.publishJob(job)
	slog.Info("single-file pull job queued", "job_id", job.ID, "repo", repo.RepoID, "file", entry.Path)

	go s.runSingleFileJob(jobCtx, job.ID, repo.ID, activeSnap.ID, entry.ID)

	return &job, nil
}

// ClearRecentJobs removes completed, failed, and canceled sync jobs from history.
func (s *Service) ClearRecentJobs(ctx context.Context) (int64, error) {
	res := s.db.WithContext(ctx).
		Where("status IN ?", []string{db.JobStatusCompleted, db.JobStatusFailed, db.JobStatusCanceled}).
		Delete(&db.SyncJob{})
	if res.Error != nil {
		return 0, fmt.Errorf("clear recent jobs: %w", res.Error)
	}
	slog.Info("cleared recent sync jobs", "deleted", res.RowsAffected)
	return res.RowsAffected, nil
}

// PauseJob pauses a queued or running synchronization job while preserving
// partial .part staging files on disk so ResumeJob can continue cleanly.
func (s *Service) PauseJob(ctx context.Context, jobID uint) (*db.SyncJob, error) {
	var job db.SyncJob
	if err := s.db.WithContext(ctx).Preload("Repository").First(&job, jobID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobNotFound
		}
		return nil, fmt.Errorf("load sync job: %w", err)
	}

	if job.Status == db.JobStatusPaused {
		return &job, nil
	}
	if job.Status != db.JobStatusQueued && job.Status != db.JobStatusRunning {
		return nil, fmt.Errorf("%w: only queued or running jobs can be paused", ErrInvalidRequest)
	}

	s.mu.Lock()
	s.pausedJobs[jobID] = true
	cancelFn := s.activeJobs[jobID]
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}

	job.Status = db.JobStatusPaused
	job.Phase = db.JobPhasePaused
	if err := s.db.WithContext(ctx).Model(&db.SyncJob{}).
		Where("id = ? AND status IN ?", job.ID, []string{db.JobStatusQueued, db.JobStatusRunning}).
		Updates(map[string]any{
			"status": db.JobStatusPaused,
			"phase":  db.JobPhasePaused,
		}).Error; err != nil {
		return nil, fmt.Errorf("mark job paused: %w", err)
	}
	s.publishJob(job)

	repoName := ""
	if job.Repository != nil {
		repoName = job.Repository.RepoID
	}
	slog.Info("sync job paused", "job_id", job.ID, "repo", repoName)

	if err := s.db.WithContext(ctx).Preload("Repository").First(&job, jobID).Error; err != nil {
		return nil, fmt.Errorf("reload sync job: %w", err)
	}
	return &job, nil
}

// ResumeJob resumes a paused synchronization job, reusing already committed
// blobs and continuing any partial .part staging files via HTTP Range.
func (s *Service) ResumeJob(ctx context.Context, jobID uint) (*db.SyncJob, error) {
	var job db.SyncJob
	if err := s.db.WithContext(ctx).Preload("Repository").First(&job, jobID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobNotFound
		}
		return nil, fmt.Errorf("load sync job: %w", err)
	}
	if job.Status != db.JobStatusPaused {
		return nil, fmt.Errorf("%w: only paused jobs can be resumed", ErrInvalidRequest)
	}

	var repo db.Repository
	if err := s.db.WithContext(ctx).First(&repo, job.RepositoryID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRepoNotFound
		}
		return nil, fmt.Errorf("load repository: %w", err)
	}

	s.mu.Lock()
	if _, exists := s.activeRepo[repo.ID]; exists {
		s.mu.Unlock()
		return nil, ErrSyncInProgress
	}
	delete(s.pausedJobs, job.ID)

	job.Status = db.JobStatusQueued
	job.Phase = db.JobPhaseQueued
	job.ErrorMessage = ""
	job.FinishedAt = nil
	if err := s.db.WithContext(ctx).Model(&db.SyncJob{}).Where("id = ?", job.ID).Updates(map[string]any{
		"status":        db.JobStatusQueued,
		"phase":         db.JobPhaseQueued,
		"error_message": "",
		"finished_at":   nil,
	}).Error; err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("requeue paused job: %w", err)
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	s.activeJobs[job.ID] = cancel
	s.activeRepo[repo.ID] = job.ID
	s.wg.Add(1)
	s.mu.Unlock()

	job.Repository = &repo
	s.publishJob(job)
	slog.Info("sync job resumed", "job_id", job.ID, "repo", repo.RepoID)

	go s.runSyncJob(jobCtx, job.ID, repo.ID)

	return &job, nil
}

// CancelJob cancels an active, queued, or paused synchronization job.
func (s *Service) CancelJob(ctx context.Context, jobID uint) (*db.SyncJob, error) {
	var job db.SyncJob
	if err := s.db.WithContext(ctx).Preload("Repository").First(&job, jobID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobNotFound
		}
		return nil, fmt.Errorf("load sync job: %w", err)
	}

	s.mu.Lock()
	delete(s.pausedJobs, jobID)
	cancelFn := s.activeJobs[jobID]
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}

	if job.Status == db.JobStatusQueued || job.Status == db.JobStatusRunning || job.Status == db.JobStatusPaused {
		now := time.Now().UTC()
		job.Status = db.JobStatusCanceled
		job.Phase = db.JobPhaseCanceled
		job.FinishedAt = &now
		if err := s.db.WithContext(ctx).Model(&db.SyncJob{}).
			Where("id = ? AND status IN ?", job.ID, []string{db.JobStatusQueued, db.JobStatusRunning, db.JobStatusPaused}).
			Updates(map[string]any{
				"status":      db.JobStatusCanceled,
				"phase":       db.JobPhaseCanceled,
				"finished_at": now,
			}).Error; err != nil {
			return nil, fmt.Errorf("mark job canceled: %w", err)
		}
		s.publishJob(job)

		repoName := ""
		if job.Repository != nil {
			repoName = job.Repository.RepoID
		}
		slog.Info("sync job canceled", "job_id", job.ID, "repo", repoName)
		s.logActivity(ctx, db.ActivityLevelInfo, "mirror.job_canceled", repoName,
			fmt.Sprintf("Canceled sync job #%d", job.ID), map[string]any{
				"job_id":        job.ID,
				"repository_id": job.RepositoryID,
			})
	}

	if err := s.db.WithContext(ctx).Preload("Repository").First(&job, jobID).Error; err != nil {
		return nil, fmt.Errorf("reload sync job: %w", err)
	}
	return &job, nil
}

// RetryJob launches a new synchronization job for the repository associated with jobID.
func (s *Service) RetryJob(ctx context.Context, jobID uint) (*db.SyncJob, error) {
	var prev db.SyncJob
	if err := s.db.WithContext(ctx).First(&prev, jobID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobNotFound
		}
		return nil, fmt.Errorf("load sync job: %w", err)
	}
	return s.StartSync(ctx, prev.RepositoryID, db.JobTriggerManual)
}

// GetDashboardStats computes high-level repository, storage, job, and takedown
// protection counts for the dashboard.
func (s *Service) GetDashboardStats(ctx context.Context, storageType string) (*DashboardStats, error) {
	stats := &DashboardStats{
		StorageType: storageType,
	}
	d := s.db.WithContext(ctx)

	if err := d.Model(&db.Repository{}).Count(&stats.TotalRepos).Error; err != nil {
		return nil, fmt.Errorf("count repositories: %w", err)
	}
	if err := d.Model(&db.Repository{}).Where("kind = ?", db.RepoKindModel).Count(&stats.ModelsCount).Error; err != nil {
		return nil, fmt.Errorf("count models: %w", err)
	}
	if err := d.Model(&db.Repository{}).Where("kind = ?", db.RepoKindDataset).Count(&stats.DatasetsCount).Error; err != nil {
		return nil, fmt.Errorf("count datasets: %w", err)
	}
	if err := d.Model(&db.Blob{}).Select("COALESCE(SUM(size), 0)").Scan(&stats.StoredBytes).Error; err != nil {
		return nil, fmt.Errorf("sum stored bytes: %w", err)
	}
	if err := d.Model(&db.SyncJob{}).
		Where("status IN ?", []string{db.JobStatusQueued, db.JobStatusRunning}).
		Count(&stats.ActiveJobs).Error; err != nil {
		return nil, fmt.Errorf("count active jobs: %w", err)
	}
	if err := d.Model(&db.Repository{}).
		Where("status IN ?", []string{
			db.RepoStatusUpstreamGone,
			db.RepoStatusUpstreamRestricted,
			db.RepoStatusSoftTakedownReview,
		}).
		Count(&stats.ProtectedCount).Error; err != nil {
		return nil, fmt.Errorf("count protected repositories: %w", err)
	}

	breakdown, err := s.GetStorageBreakdown(ctx, storageType)
	if err != nil {
		return nil, err
	}
	stats.Storage = *breakdown

	return stats, nil
}

// GetStorageBreakdown computes stored bytes partitioned by models and datasets
// along with host filesystem capacity/free/other bytes when using local storage.
func (s *Service) GetStorageBreakdown(ctx context.Context, storageType string) (*StorageBreakdown, error) {
	out := &StorageBreakdown{
		StorageType: storageType,
	}
	d := s.db.WithContext(ctx)

	if err := d.Raw(`
		SELECT COALESCE(SUM(b.size), 0)
		FROM blobs b
		WHERE b.sha256 IN (
			SELECT DISTINCT fe.blob_sha256
			FROM file_entries fe
			JOIN snapshots s ON s.id = fe.snapshot_id
			JOIN repositories r ON r.id = s.repository_id
			WHERE r.kind = ? AND fe.blob_sha256 IS NOT NULL AND fe.blob_sha256 != ''
		)
	`, db.RepoKindModel).Scan(&out.ModelsBytes).Error; err != nil {
		return nil, fmt.Errorf("sum model blob bytes: %w", err)
	}

	if err := d.Raw(`
		SELECT COALESCE(SUM(b.size), 0)
		FROM blobs b
		WHERE b.sha256 IN (
			SELECT DISTINCT fe.blob_sha256
			FROM file_entries fe
			JOIN snapshots s ON s.id = fe.snapshot_id
			JOIN repositories r ON r.id = s.repository_id
			WHERE r.kind = ? AND fe.blob_sha256 IS NOT NULL AND fe.blob_sha256 != ''
		)
		AND b.sha256 NOT IN (
			SELECT DISTINCT fe.blob_sha256
			FROM file_entries fe
			JOIN snapshots s ON s.id = fe.snapshot_id
			JOIN repositories r ON r.id = s.repository_id
			WHERE r.kind = ? AND fe.blob_sha256 IS NOT NULL AND fe.blob_sha256 != ''
		)
	`, db.RepoKindDataset, db.RepoKindModel).Scan(&out.DatasetsBytes).Error; err != nil {
		return nil, fmt.Errorf("sum dataset blob bytes: %w", err)
	}

	if localStore, ok := s.store.(*store.LocalStore); ok {
		out.Path = localStore.Root()
		if total, free, statOK := store.DiskUsage(out.Path); statOK && total > 0 {
			out.DiskAvailable = true
			out.DiskTotalBytes = total
			out.DiskFreeBytes = free
			used := total - free
			other := used - out.ModelsBytes - out.DatasetsBytes
			if other < 0 {
				other = 0
			}
			out.OtherBytes = other
		}
	}

	return out, nil
}

// --- Background Sync Execution ---

func (s *Service) unregisterJob(jobID, repoID uint) {
	s.mu.Lock()
	if cancel, ok := s.activeJobs[jobID]; ok {
		cancel()
		delete(s.activeJobs, jobID)
	}
	if cur, ok := s.activeRepo[repoID]; ok && cur == jobID {
		delete(s.activeRepo, repoID)
	}
	s.mu.Unlock()
}

func (s *Service) runSyncJob(jobCtx context.Context, jobID, repoID uint) {
	defer s.wg.Done()
	defer s.unregisterJob(jobID, repoID)

	bgCtx := context.Background()

	var job db.SyncJob
	if err := s.db.WithContext(bgCtx).First(&job, jobID).Error; err != nil {
		return
	}
	if job.Status == db.JobStatusCanceled || job.Status == db.JobStatusPaused || jobCtx.Err() != nil {
		s.finalizeJobCanceled(bgCtx, &job, repoID)
		return
	}

	// Refresh concurrency & speed limits from DB and wait for a model-job slot.
	s.refreshConcurrencySettings(bgCtx)
	if err := s.jobSem.Acquire(jobCtx); err != nil {
		s.finalizeJobCanceled(bgCtx, &job, repoID)
		return
	}
	defer s.jobSem.Release()

	// Re-check status after waiting in the queue.
	if err := s.db.WithContext(bgCtx).First(&job, jobID).Error; err != nil {
		return
	}
	if job.Status == db.JobStatusCanceled || job.Status == db.JobStatusPaused || jobCtx.Err() != nil {
		s.finalizeJobCanceled(bgCtx, &job, repoID)
		return
	}

	now := time.Now().UTC()
	job.Status = db.JobStatusRunning
	job.Phase = db.JobPhaseResolving
	job.StartedAt = &now
	_ = s.db.WithContext(bgCtx).Save(&job).Error

	var repo db.Repository
	if err := s.db.WithContext(bgCtx).First(&repo, repoID).Error; err != nil {
		s.finalizeJobFailed(bgCtx, &job, nil, fmt.Errorf("load repository: %w", err))
		return
	}
	job.Repository = &repo
	s.publishJob(job)
	slog.Info("mirror sync job started", "job_id", job.ID, "repo", repo.RepoID, "max_jobs", s.jobSem.Limit(), "max_threads", s.threadSem.Limit())

	_ = s.db.WithContext(bgCtx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
		"status":     db.RepoStatusSyncing,
		"last_error": "",
	}).Error

	rev := normalizeRevision(repo.DefaultRevision)
	parsedKind := upstream.RepoKind(repo.Kind)

	// 1. Query upstream RepoInfo & ListTree with takedown/restriction protection.
	info, err := s.upstream.RepoInfo(jobCtx, parsedKind, repo.RepoID, rev)
	if err != nil {
		s.handleUpstreamFetchError(bgCtx, jobCtx, &job, &repo, err)
		return
	}
	remoteFiles, err := s.upstream.ListTree(jobCtx, parsedKind, repo.RepoID, rev)
	if err != nil {
		s.handleUpstreamFetchError(bgCtx, jobCtx, &job, &repo, err)
		return
	}
	readme, readmeErr := s.upstream.FetchReadme(jobCtx, parsedKind, repo.RepoID, rev)
	if readmeErr != nil && jobCtx.Err() != nil {
		s.finalizeJobCanceled(bgCtx, &job, repo.ID)
		return
	}

	commitSHA := strings.TrimSpace(info.SHA)
	if commitSHA == "" {
		commitSHA = "rev:" + rev
	}

	spec := parseSelectionSpec(repo.SelectionJSON)
	classified := s.classifier.Classify(repo.Kind, toFileInputs(remoteFiles), readme)
	sel := s.classifier.ResolveSelection(classified, spec)

	// Load current active snapshot and entries.
	activeSnap, err := loadActiveSnapshotTx(s.db.WithContext(bgCtx), &repo)
	if err != nil {
		s.finalizeJobFailed(bgCtx, &job, &repo, err)
		return
	}

	var activeEntries []db.FileEntry
	if activeSnap != nil {
		if err := s.db.WithContext(bgCtx).Where("snapshot_id = ?", activeSnap.ID).Find(&activeEntries).Error; err != nil {
			s.finalizeJobFailed(bgCtx, &job, &repo, fmt.Errorf("load active entries: %w", err))
			return
		}
	}

	newPaths := make(map[string]classifier.ClassifiedFile, len(classified.Files))
	for _, cf := range classified.Files {
		newPaths[cf.Path] = cf
	}

	// 2. Soft-takedown detection: new commit drops any previously present & still-selected file.
	if activeSnap != nil && activeSnap.CommitSHA != commitSHA {
		dropped := detectDroppedSelectedFiles(activeEntries, newPaths)
		if len(dropped) > 0 {
			var pendingSnap *db.Snapshot
			txErr := s.db.WithContext(bgCtx).Transaction(func(tx *gorm.DB) error {
				var err error
				pendingSnap, err = upsertSnapshotTx(tx, repo.ID, commitSHA, string(info.RawJSON), readme)
				if err != nil {
					return err
				}
				if err := populateSnapshotEntriesTx(tx, repo.ID, pendingSnap.ID, classified, sel.SelectedSet); err != nil {
					return err
				}
				checkTime := time.Now().UTC()
				if err := tx.Model(&db.RepoRef{}).
					Where("repository_id = ? AND ref_name = ?", repo.ID, rev).
					Updates(map[string]any{
						"pending_snapshot_id": pendingSnap.ID,
						"checked_at":          checkTime,
					}).Error; err != nil {
					return fmt.Errorf("set pending snapshot ref: %w", err)
				}
				// IMPORTANT: Do NOT advance RepoRef.SnapshotID or Repository.LocalSHA!
				warnMsg := fmt.Sprintf("Upstream commit %s drops %d mirrored file(s): %s",
					shortSHA(commitSHA), len(dropped), summarizePaths(dropped, 5))
				if err := tx.Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
					"status":       db.RepoStatusSoftTakedownReview,
					"upstream_sha": commitSHA,
					"card_summary": buildCardSummaryJSON(info),
					"last_error":   warnMsg,
				}).Error; err != nil {
					return fmt.Errorf("mark soft_takedown_review: %w", err)
				}
				return nil
			})
			if txErr != nil {
				s.finalizeJobFailed(bgCtx, &job, &repo, txErr)
				return
			}

			s.logActivity(bgCtx, db.ActivityLevelWarn, "mirror.soft_takedown", repo.RepoID,
				fmt.Sprintf("Soft-takedown review required: upstream commit %s drops %d mirrored file(s); active snapshot preserved",
					shortSHA(commitSHA), len(dropped)),
				map[string]any{
					"repository_id":       repo.ID,
					"pending_snapshot_id": pendingSnap.ID,
					"upstream_sha":        commitSHA,
					"local_sha":           activeSnap.CommitSHA,
					"dropped_files":       dropped,
				})

			summary, _ := json.Marshal(map[string]any{
				"soft_takedown":       true,
				"pending_snapshot_id": pendingSnap.ID,
				"upstream_sha":        commitSHA,
				"dropped_files":       dropped,
			})
			finished := time.Now().UTC()
			job.Status = db.JobStatusCompleted
			job.Phase = db.JobPhaseCompleted
			job.SummaryJSON = string(summary)
			job.FinishedAt = &finished
			s.unregisterJob(job.ID, repo.ID)
			_ = s.db.WithContext(bgCtx).Save(&job).Error
			s.publishJob(job)
			return
		}
	}

	// 3. Prepare target snapshot & dedup unchanged blobs across commits.
	var targetSnap *db.Snapshot
	var toDownload []db.FileEntry
	var reusedCount int

	txErr := s.db.WithContext(bgCtx).Transaction(func(tx *gorm.DB) error {
		var err error
		targetSnap, err = upsertSnapshotTx(tx, repo.ID, commitSHA, string(info.RawJSON), readme)
		if err != nil {
			return err
		}
		if err := populateSnapshotEntriesTx(tx, repo.ID, targetSnap.ID, classified, sel.SelectedSet); err != nil {
			return err
		}

		// Ensure a RepoRef exists for initial syncs.
		var ref db.RepoRef
		refErr := tx.Where("repository_id = ? AND ref_name = ?", repo.ID, rev).First(&ref).Error
		if errors.Is(refErr, gorm.ErrRecordNotFound) {
			checkTime := time.Now().UTC()
			ref = db.RepoRef{
				RepositoryID: repo.ID,
				RefName:      rev,
				SnapshotID:   targetSnap.ID,
				Tracked:      true,
				CheckedAt:    &checkTime,
			}
			if err := tx.Create(&ref).Error; err != nil {
				return fmt.Errorf("create repo ref: %w", err)
			}
		} else if refErr != nil {
			return fmt.Errorf("query repo ref: %w", refErr)
		}

		var entries []db.FileEntry
		if err := tx.Where("snapshot_id = ? AND selected = ?", targetSnap.ID, true).Order("path ASC").Find(&entries).Error; err != nil {
			return fmt.Errorf("list selected entries: %w", err)
		}
		for _, e := range entries {
			if e.State == db.FileStatePresent {
				reusedCount++
			} else {
				toDownload = append(toDownload, e)
			}
		}

		if err := tx.Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
			"upstream_sha": commitSHA,
			"card_summary": buildCardSummaryJSON(info),
		}).Error; err != nil {
			return fmt.Errorf("update repo upstream metadata: %w", err)
		}
		return nil
	})
	if txErr != nil {
		s.finalizeJobFailed(bgCtx, &job, &repo, txErr)
		return
	}

	// 4. Fast-path: all selected files already present (up to date or 100% deduped).
	if len(toDownload) == 0 {
		s.completeSyncSuccess(bgCtx, &job, &repo, targetSnap, rev, 0, reusedCount)
		return
	}

	// 5. Download missing selected files respecting global max_parallel_threads.
	s.refreshConcurrencySettings(bgCtx)
	maxWorkers := s.threadSem.Limit()
	if maxWorkers < 1 {
		maxWorkers = 1
	}
	if maxWorkers > len(toDownload) {
		maxWorkers = len(toDownload)
	}

	if err := os.MkdirAll(s.stagingDir, 0o755); err != nil {
		s.finalizeJobFailed(bgCtx, &job, &repo, fmt.Errorf("create staging dir: %w", err))
		return
	}

	var totalBytes int64
	for _, e := range toDownload {
		totalBytes += e.Size
	}

	job.TotalFiles = len(toDownload)
	job.TotalBytes = totalBytes
	job.Phase = db.JobPhaseDownloading
	_ = s.db.WithContext(bgCtx).Save(&job).Error
	s.publishJob(job)

	dlResult := s.runDownloadPool(jobCtx, &job, &repo, targetSnap, toDownload, maxWorkers)

	if jobCtx.Err() != nil {
		// Reset any entries still stuck in downloading state.
		_ = s.db.WithContext(bgCtx).Model(&db.FileEntry{}).
			Where("snapshot_id = ? AND state = ?", targetSnap.ID, db.FileStateDownloading).
			Update("state", db.FileStateRemote).Error
		s.finalizeJobCanceled(bgCtx, &job, repo.ID)
		return
	}

	if dlResult.takedownErr != nil {
		s.handleUpstreamFetchError(bgCtx, jobCtx, &job, &repo, dlResult.takedownErr)
		return
	}

	if dlResult.firstErr != nil {
		// Recompute stored bytes on active snapshot (do not advance active ref to incomplete new snapshot).
		_ = s.db.WithContext(bgCtx).Transaction(func(tx *gorm.DB) error {
			var curRepo db.Repository
			if err := tx.First(&curRepo, repo.ID).Error; err != nil {
				return err
			}
			curSnap, err := loadActiveSnapshotTx(tx, &curRepo)
			if err != nil {
				return err
			}
			if curSnap != nil {
				_ = recomputeRepoMetricsTx(tx, &curRepo, curSnap.ID, false)
			}
			status := db.RepoStatusError
			if curRepo.StoredBytes > 0 {
				status = db.RepoStatusPartial
			}
			return tx.Model(&db.Repository{}).Where("id = ?", curRepo.ID).Updates(map[string]any{
				"status":       status,
				"stored_bytes": curRepo.StoredBytes,
				"last_error":   dlResult.firstErr.Error(),
			}).Error
		})

		s.finalizeJobFailed(bgCtx, &job, nil, dlResult.firstErr)
		s.logActivity(bgCtx, db.ActivityLevelError, "mirror.sync_failed", repo.RepoID,
			fmt.Sprintf("Sync failed for %s: %v", repo.RepoID, dlResult.firstErr), map[string]any{
				"repository_id":   repo.ID,
				"job_id":          job.ID,
				"completed_files": dlResult.completedFiles,
				"failed_files":    dlResult.failedFiles,
			})
		return
	}

	s.completeSyncSuccess(bgCtx, &job, &repo, targetSnap, rev, dlResult.completedFiles, reusedCount)
}

func (s *Service) runSingleFileJob(jobCtx context.Context, jobID, repoID, snapshotID, entryID uint) {
	defer s.wg.Done()
	defer s.unregisterJob(jobID, repoID)

	bgCtx := context.Background()

	var job db.SyncJob
	if err := s.db.WithContext(bgCtx).First(&job, jobID).Error; err != nil {
		return
	}
	if job.Status == db.JobStatusCanceled || job.Status == db.JobStatusPaused || jobCtx.Err() != nil {
		s.finalizeJobCanceled(bgCtx, &job, repoID)
		return
	}

	s.refreshConcurrencySettings(bgCtx)
	if err := s.jobSem.Acquire(jobCtx); err != nil {
		s.finalizeJobCanceled(bgCtx, &job, repoID)
		return
	}
	defer s.jobSem.Release()

	if err := s.db.WithContext(bgCtx).First(&job, jobID).Error; err != nil {
		return
	}
	if job.Status == db.JobStatusCanceled || job.Status == db.JobStatusPaused || jobCtx.Err() != nil {
		s.finalizeJobCanceled(bgCtx, &job, repoID)
		return
	}

	now := time.Now().UTC()
	job.Status = db.JobStatusRunning
	job.Phase = db.JobPhaseDownloading
	job.StartedAt = &now
	_ = s.db.WithContext(bgCtx).Save(&job).Error
	s.publishJob(job)

	var repo db.Repository
	var snap db.Snapshot
	var entry db.FileEntry
	if err := s.db.WithContext(bgCtx).First(&repo, repoID).Error; err != nil {
		s.finalizeJobFailed(bgCtx, &job, nil, err)
		return
	}
	if err := s.db.WithContext(bgCtx).First(&snap, snapshotID).Error; err != nil {
		s.finalizeJobFailed(bgCtx, &job, &repo, err)
		return
	}
	if err := s.db.WithContext(bgCtx).First(&entry, entryID).Error; err != nil {
		s.finalizeJobFailed(bgCtx, &job, &repo, err)
		return
	}

	if entry.State == db.FileStatePresent {
		finished := time.Now().UTC()
		job.Status = db.JobStatusCompleted
		job.CompletedFiles = 1
		job.TransferredBytes = entry.Size
		job.FinishedAt = &finished
		_ = s.db.WithContext(bgCtx).Save(&job).Error
		s.publishJob(job)
		return
	}

	// Check if an existing blob can be reused immediately.
	if lookup, err := loadReusableBlobLookupTx(s.db.WithContext(bgCtx), repo.ID); err == nil {
		if sha, ok := lookup.match(entry.OID, entry.Size, entry.LFS); ok {
			_ = s.db.WithContext(bgCtx).Transaction(func(tx *gorm.DB) error {
				if err := tx.Model(&db.FileEntry{}).Where("id = ?", entry.ID).Updates(map[string]any{
					"blob_sha256": sha,
					"state":       db.FileStatePresent,
				}).Error; err != nil {
					return err
				}
				preserveProtected := isProtectedStatus(repo.Status)
				return recomputeRepoMetricsTx(tx, &repo, snap.ID, !preserveProtected)
			})
			finished := time.Now().UTC()
			job.Status = db.JobStatusCompleted
			job.CompletedFiles = 1
			job.TransferredBytes = entry.Size
			job.FinishedAt = &finished
			_ = s.db.WithContext(bgCtx).Save(&job).Error
			s.publishJob(job)
			return
		}
	}

	if err := os.MkdirAll(s.stagingDir, 0o755); err != nil {
		s.finalizeJobFailed(bgCtx, &job, &repo, err)
		return
	}

	dlResult := s.runDownloadPool(jobCtx, &job, &repo, &snap, []db.FileEntry{entry}, 1)
	if jobCtx.Err() != nil {
		_ = s.db.WithContext(bgCtx).Model(&db.FileEntry{}).Where("id = ? AND state = ?", entry.ID, db.FileStateDownloading).Update("state", db.FileStateRemote).Error
		s.finalizeJobCanceled(bgCtx, &job, repo.ID)
		return
	}
	if dlResult.takedownErr != nil {
		s.handleUpstreamFetchError(bgCtx, jobCtx, &job, &repo, dlResult.takedownErr)
		return
	}
	if dlResult.firstErr != nil {
		s.finalizeJobFailed(bgCtx, &job, nil, dlResult.firstErr)
		return
	}

	_ = s.db.WithContext(bgCtx).Transaction(func(tx *gorm.DB) error {
		var curRepo db.Repository
		if err := tx.First(&curRepo, repo.ID).Error; err != nil {
			return err
		}
		preserveProtected := isProtectedStatus(curRepo.Status)
		return recomputeRepoMetricsTx(tx, &curRepo, snap.ID, !preserveProtected)
	})

	finished := time.Now().UTC()
	summary, _ := json.Marshal(map[string]any{
		"file":             entry.Path,
		"downloaded_files": 1,
	})
	job.Status = db.JobStatusCompleted
	job.CompletedFiles = 1
	job.TransferredBytes = job.TotalBytes
	job.SummaryJSON = string(summary)
	job.FinishedAt = &finished
	_ = s.db.WithContext(bgCtx).Save(&job).Error
	s.publishJob(job)

	s.logActivity(bgCtx, db.ActivityLevelInfo, "mirror.file_pulled", repo.RepoID,
		fmt.Sprintf("Pulled %s for %s", entry.Path, repo.RepoID), map[string]any{
			"repository_id": repo.ID,
			"path":          entry.Path,
		})
}

type poolResult struct {
	completedFiles int
	failedFiles    int
	firstErr       error
	takedownErr    error
}

func (s *Service) runDownloadPool(
	parentCtx context.Context,
	job *db.SyncJob,
	repo *db.Repository,
	snap *db.Snapshot,
	entries []db.FileEntry,
	workers int,
) poolResult {
	poolCtx, cancelPool := context.WithCancel(parentCtx)
	defer cancelPool()

	workCh := make(chan db.FileEntry, len(entries))
	for _, e := range entries {
		workCh <- e
	}
	close(workCh)

	startTime := time.Now()
	var (
		transferred atomic.Int64
		completed   atomic.Int64
		failed      atomic.Int64

		errMu       sync.Mutex
		firstErr    error
		takedownErr error

		progMu       sync.Mutex
		lastEmit     time.Time
		currentFile  string
		currentPhase = db.JobPhaseDownloading
		totalBytes   = job.TotalBytes
		totalFiles   = len(entries)
	)

	emitProgress := func(file string, phase string, force bool) {
		progMu.Lock()
		if file != "" {
			currentFile = file
		}
		if phase != "" {
			currentPhase = phase
		}
		now := time.Now()
		if !force && now.Sub(lastEmit) < progressEmitInterval {
			progMu.Unlock()
			return
		}
		lastEmit = now
		curFile := currentFile
		curPhase := currentPhase
		progMu.Unlock()

		doneBytes := transferred.Load()
		doneFiles := int(completed.Load())
		elapsed := time.Since(startTime).Seconds()
		var speedBPS float64
		if elapsed > 0 && doneBytes > 0 && curPhase == db.JobPhaseDownloading {
			speedBPS = float64(doneBytes) / elapsed
		}
		var eta int64
		if speedBPS > 0 && totalBytes > doneBytes {
			eta = int64(float64(totalBytes-doneBytes) / speedBPS)
		}

		// Persist live progress to DB for polling clients.
		_ = s.db.WithContext(context.Background()).Model(&db.SyncJob{}).Where("id = ?", job.ID).Updates(map[string]any{
			"phase":             curPhase,
			"completed_files":   doneFiles,
			"transferred_bytes": doneBytes,
			"current_file":      curFile,
		}).Error

		s.hub.Publish(events.Event{
			Type: events.EventProgress,
			Payload: ProgressEvent{
				JobID:          job.ID,
				RepositoryID:   repo.ID,
				RepoID:         repo.RepoID,
				Phase:          curPhase,
				File:           curFile,
				BytesDone:      doneBytes,
				BytesTotal:     totalBytes,
				CompletedFiles: doneFiles,
				TotalFiles:     totalFiles,
				SpeedBPS:       speedBPS,
				ETASeconds:     eta,
			},
		})
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for entry := range workCh {
				if poolCtx.Err() != nil {
					return
				}

				if err := s.threadSem.Acquire(poolCtx); err != nil {
					return
				}

				_ = s.db.WithContext(context.Background()).Model(&db.FileEntry{}).
					Where("id = ?", entry.ID).
					Update("state", db.FileStateDownloading).Error

				slog.Info("downloading file", "job_id", job.ID, "repo", repo.RepoID, "file", entry.Path, "size", entry.Size)
				emitProgress(entry.Path, db.JobPhaseDownloading, true)

				var fileBytesAccounted int64
				onDelta := func(delta int64) {
					if delta != 0 {
						fileBytesAccounted += delta
						transferred.Add(delta)
						emitProgress(entry.Path, db.JobPhaseDownloading, false)
					}
				}
				onPhase := func(phase string) {
					emitProgress(entry.Path, phase, true)
				}

				err := s.downloadAndCommitEntry(poolCtx, repo, snap, entry, onDelta, onPhase)
				s.threadSem.Release()
				if err != nil {
					if poolCtx.Err() != nil {
						_ = s.db.WithContext(context.Background()).Model(&db.FileEntry{}).
							Where("id = ?", entry.ID).
							Update("state", db.FileStateRemote).Error
						return
					}

					slog.Error("file download failed", "job_id", job.ID, "repo", repo.RepoID, "file", entry.Path, "error", err)
					_ = s.db.WithContext(context.Background()).Model(&db.FileEntry{}).
						Where("id = ?", entry.ID).
						Update("state", db.FileStateFailed).Error
					failed.Add(1)

					errMu.Lock()
					if isUpstreamUnavailableOrRestricted(err) {
						if takedownErr == nil {
							takedownErr = err
						}
						errMu.Unlock()
						cancelPool()
						return
					}
					if firstErr == nil {
						firstErr = fmt.Errorf("download %s: %w", entry.Path, err)
					}
					errMu.Unlock()
					continue
				}

				// Ensure completed file accounts for its full size.
				if entry.Size > fileBytesAccounted {
					transferred.Add(entry.Size - fileBytesAccounted)
				}
				completed.Add(1)
				slog.Info("file stored", "job_id", job.ID, "repo", repo.RepoID, "file", entry.Path)
				emitProgress(entry.Path, db.JobPhaseDownloading, true)
			}
		}()
	}

	wg.Wait()

	job.CompletedFiles = int(completed.Load())
	job.TransferredBytes = transferred.Load()

	return poolResult{
		completedFiles: int(completed.Load()),
		failedFiles:    int(failed.Load()),
		firstErr:       firstErr,
		takedownErr:    takedownErr,
	}
}

func (s *Service) downloadAndCommitEntry(
	ctx context.Context,
	repo *db.Repository,
	snap *db.Snapshot,
	entry db.FileEntry,
	onDelta func(delta int64),
	onPhase func(phase string),
) error {
	partPath := s.StagingPath(repo.ID, snap.CommitSHA, entry.Path)

	var (
		existingLen int64
		existingMod int64
	)
	if st, err := os.Stat(partPath); err == nil && !st.IsDir() {
		existingLen = st.Size()
		existingMod = st.ModTime().UnixNano()
		if entry.Size > 0 && existingLen > entry.Size {
			removePartFiles(partPath)
			existingLen = 0
			existingMod = 0
		}
	}

	expectedSHA := ""
	if entry.LFS && isValidSHA256(entry.OID) {
		expectedSHA = strings.ToLower(entry.OID)
	}

	hasher := sha256.New()

	// If a complete .part file is already on disk, verify and commit without hitting upstream.
	if entry.Size > 0 && existingLen == entry.Size {
		var sum string
		var hashErr error
		if loadPartHashState(partPath, existingLen, existingMod, hasher) {
			sum = hex.EncodeToString(hasher.Sum(nil))
		} else {
			onPhase(db.JobPhaseVerifying)
			sum, hashErr = hashFile(ctx, partPath)
		}
		if hashErr == nil && (expectedSHA == "" || sum == expectedSHA) {
			onDelta(existingLen)
			onPhase(db.JobPhaseStoring)
			if err := s.commitPartFile(ctx, partPath, entry, sum, existingLen, ""); err != nil {
				return err
			}
			_ = os.Remove(partHashStatePath(partPath))
			return nil
		}
		removePartFiles(partPath)
		hasher.Reset()
		existingLen = 0
		existingMod = 0
	}

	// Prepare SHA-256 state for any partial .part file BEFORE opening an HTTP stream
	// so the upstream CDN connection never sits idle during disk verification.
	if existingLen > 0 {
		if loadPartHashState(partPath, existingLen, existingMod, hasher) {
			slog.Info("resuming file instantly from hash checkpoint", "repo", repo.RepoID, "file", entry.Path, "offset", existingLen)
		} else {
			onPhase(db.JobPhaseVerifying)
			slog.Info("hashing existing partial file before resume", "repo", repo.RepoID, "file", entry.Path, "offset", existingLen)
			if err := hashFileInto(ctx, partPath, hasher); err != nil {
				return fmt.Errorf("hash existing part file: %w", err)
			}
		}
		onDelta(existingLen)
	}

	rev := snap.CommitSHA
	if rev == "" || strings.HasPrefix(rev, "rev:") {
		rev = normalizeRevision(repo.DefaultRevision)
	}

	curOffset := existingLen
	expectedSize := entry.Size
	var lastContentType string
	buf := make([]byte, downloadCopyBufferBytes)
	retryBackoffs := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}
	zeroProgressAttempts := 0

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		rangeStart := int64(-1)
		if curOffset > 0 {
			rangeStart = curOffset
		}

		stream, err := s.upstream.OpenFile(ctx, upstream.RepoKind(repo.Kind), repo.RepoID, rev, entry.Path, rangeStart, -1)
		if err != nil {
			// If upstream rejected the range (e.g. 416), discard .part and retry from byte 0.
			var upErr *upstream.UpstreamError
			if curOffset > 0 && errors.As(err, &upErr) && upErr.StatusCode == http.StatusRequestedRangeNotSatisfiable {
				removePartFiles(partPath)
				hasher.Reset()
				onDelta(-curOffset)
				curOffset = 0
				stream, err = s.upstream.OpenFile(ctx, upstream.RepoKind(repo.Kind), repo.RepoID, rev, entry.Path, -1, -1)
			}
			if err != nil {
				if ctx.Err() != nil || isUpstreamUnavailableOrRestricted(err) {
					return err
				}
				zeroProgressAttempts++
				if zeroProgressAttempts > maxZeroProgressRetries {
					return err
				}
				waitDur := retryBackoffs[min(zeroProgressAttempts-1, len(retryBackoffs)-1)]
				slog.Warn("upstream open failed; retrying",
					"repo", repo.RepoID,
					"file", entry.Path,
					"offset", curOffset,
					"attempt", zeroProgressAttempts,
					"backoff", waitDur,
					"error", err,
				)
				if waitErr := sleepWithContext(ctx, waitDur); waitErr != nil {
					return waitErr
				}
				continue
			}
		}

		if stream.ContentType != "" {
			lastContentType = stream.ContentType
		}
		if expectedSize <= 0 && stream.TotalSize >= 0 {
			expectedSize = stream.TotalSize
		}

		var partFile *os.File
		if curOffset > 0 && stream.StatusCode == http.StatusPartialContent {
			partFile, err = os.OpenFile(partPath, os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				_ = stream.Body.Close()
				return fmt.Errorf("open part file for resume: %w", err)
			}
		} else {
			// Full download (either fresh or server ignored Range and returned 200 OK).
			if curOffset > 0 {
				hasher.Reset()
				onDelta(-curOffset)
				curOffset = 0
			}
			_ = os.Remove(partHashStatePath(partPath))
			partFile, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				_ = stream.Body.Close()
				return fmt.Errorf("create part file: %w", err)
			}
		}

		onPhase(db.JobPhaseDownloading)
		var attemptWritten int64
		var streamErr error
		for {
			if ctx.Err() != nil {
				streamErr = ctx.Err()
				break
			}
			n, readErr := stream.Body.Read(buf)
			if n > 0 {
				if s.limiter != nil {
					if waitErr := s.limiter.Wait(ctx, n); waitErr != nil {
						streamErr = waitErr
						break
					}
				}
				chunk := buf[:n]
				if _, wErr := partFile.Write(chunk); wErr != nil {
					streamErr = fmt.Errorf("write part file: %w", wErr)
					break
				}
				_, _ = hasher.Write(chunk)
				attemptWritten += int64(n)
				curOffset += int64(n)
				onDelta(int64(n))
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					streamErr = readErr
				}
				break
			}
		}
		_ = stream.Body.Close()

		syncErr := partFile.Sync()
		closeErr := partFile.Close()

		if streamErr != nil {
			// Persist .part + SHA-256 checkpoint so pause/resume or retry is instant.
			if syncErr == nil && closeErr == nil && curOffset > 0 {
				savePartHashState(partPath, hasher)
			}
			if ctx.Err() != nil || isUpstreamUnavailableOrRestricted(streamErr) {
				return streamErr
			}
			if attemptWritten >= 1024*1024 {
				zeroProgressAttempts = 0
			} else {
				zeroProgressAttempts++
			}
			if zeroProgressAttempts > maxZeroProgressRetries {
				return streamErr
			}
			waitDur := retryBackoffs[min(max(zeroProgressAttempts-1, 0), len(retryBackoffs)-1)]
			slog.Warn("download stream interrupted; resuming from offset",
				"repo", repo.RepoID,
				"file", entry.Path,
				"offset", curOffset,
				"attempt_bytes", attemptWritten,
				"retry", zeroProgressAttempts,
				"backoff", waitDur,
				"error", streamErr,
			)
			if waitErr := sleepWithContext(ctx, waitDur); waitErr != nil {
				return waitErr
			}
			continue
		}

		if syncErr != nil {
			return fmt.Errorf("sync part file: %w", syncErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close part file: %w", closeErr)
		}

		if expectedSize >= 0 && curOffset < expectedSize {
			savePartHashState(partPath, hasher)
			if attemptWritten >= 1024*1024 {
				zeroProgressAttempts = 0
			} else {
				zeroProgressAttempts++
			}
			if zeroProgressAttempts > maxZeroProgressRetries {
				return fmt.Errorf("incomplete download: received %d of %d bytes", curOffset, expectedSize)
			}
			waitDur := retryBackoffs[min(max(zeroProgressAttempts-1, 0), len(retryBackoffs)-1)]
			slog.Warn("download stream ended early; resuming from offset",
				"repo", repo.RepoID,
				"file", entry.Path,
				"offset", curOffset,
				"expected", expectedSize,
				"retry", zeroProgressAttempts,
				"backoff", waitDur,
			)
			if waitErr := sleepWithContext(ctx, waitDur); waitErr != nil {
				return waitErr
			}
			continue
		}

		if expectedSize >= 0 && curOffset > expectedSize {
			removePartFiles(partPath)
			return fmt.Errorf("size mismatch: got %d bytes, expected %d", curOffset, expectedSize)
		}

		break
	}

	onPhase(db.JobPhaseVerifying)
	computedSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && computedSHA != expectedSHA {
		removePartFiles(partPath)
		return fmt.Errorf("sha256 mismatch: got %s, expected %s", computedSHA, expectedSHA)
	}

	onPhase(db.JobPhaseStoring)
	if err := s.commitPartFile(ctx, partPath, entry, computedSHA, curOffset, lastContentType); err != nil {
		return err
	}
	_ = os.Remove(partHashStatePath(partPath))
	return nil
}

func (s *Service) commitPartFile(
	ctx context.Context,
	partPath string,
	entry db.FileEntry,
	computedSHA string,
	finalSize int64,
	contentType string,
) error {
	blobKey := store.KeyForSHA256(computedSHA)
	meta, err := s.store.PutFile(ctx, blobKey, partPath, finalSize)
	if err != nil {
		return fmt.Errorf("commit blob to store: %w", err)
	}
	// LocalStore.PutFile renames partPath away; S3Store leaves it behind, so clean up safely.
	_ = os.Remove(partPath)

	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = meta.ContentType
	}
	if ct == "" {
		ct = "application/octet-stream"
	}

	blob := db.Blob{
		SHA256:      computedSHA,
		StorageKey:  blobKey,
		Size:        finalSize,
		ContentType: ct,
	}

	return s.db.WithContext(context.Background()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&blob).Error; err != nil {
			return fmt.Errorf("upsert blob record: %w", err)
		}
		if err := tx.Model(&db.FileEntry{}).Where("id = ?", entry.ID).Updates(map[string]any{
			"blob_sha256": computedSHA,
			"state":       db.FileStatePresent,
			"size":        finalSize,
		}).Error; err != nil {
			return fmt.Errorf("mark file entry present: %w", err)
		}
		return nil
	})
}

func (s *Service) completeSyncSuccess(
	ctx context.Context,
	job *db.SyncJob,
	repo *db.Repository,
	targetSnap *db.Snapshot,
	rev string,
	downloadedFiles int,
	reusedFiles int,
) {
	job.Phase = db.JobPhaseFinalizing
	_ = s.db.WithContext(ctx).Model(&db.SyncJob{}).Where("id = ?", job.ID).Update("phase", db.JobPhaseFinalizing).Error
	s.hub.Publish(events.Event{
		Type: events.EventProgress,
		Payload: ProgressEvent{
			JobID:          job.ID,
			RepositoryID:   repo.ID,
			RepoID:         repo.RepoID,
			Phase:          db.JobPhaseFinalizing,
			File:           job.CurrentFile,
			BytesDone:      job.TotalBytes,
			BytesTotal:     job.TotalBytes,
			CompletedFiles: job.CompletedFiles,
			TotalFiles:     job.TotalFiles,
		},
	})

	now := time.Now().UTC()
	_ = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var curRepo db.Repository
		if err := tx.First(&curRepo, repo.ID).Error; err != nil {
			return err
		}

		var ref db.RepoRef
		refErr := tx.Where("repository_id = ? AND ref_name = ?", curRepo.ID, rev).First(&ref).Error
		if errors.Is(refErr, gorm.ErrRecordNotFound) {
			ref = db.RepoRef{
				RepositoryID: curRepo.ID,
				RefName:      rev,
				SnapshotID:   targetSnap.ID,
				Tracked:      true,
				CheckedAt:    &now,
			}
			if err := tx.Create(&ref).Error; err != nil {
				return err
			}
		} else if refErr == nil {
			ref.SnapshotID = targetSnap.ID
			ref.PendingSnapshotID = nil
			ref.CheckedAt = &now
			if err := tx.Save(&ref).Error; err != nil {
				return err
			}
		} else {
			return refErr
		}

		curRepo.LocalSHA = targetSnap.CommitSHA
		curRepo.UpstreamSHA = targetSnap.CommitSHA
		curRepo.LastError = ""
		curRepo.LastSyncedAt = &now
		if err := recomputeRepoMetricsTx(tx, &curRepo, targetSnap.ID, true); err != nil {
			return err
		}
		*repo = curRepo
		return nil
	})

	summary, _ := json.Marshal(map[string]any{
		"commit_sha":       targetSnap.CommitSHA,
		"downloaded_files": downloadedFiles,
		"reused_files":     reusedFiles,
		"up_to_date":       downloadedFiles == 0,
	})
	finished := time.Now().UTC()
	job.Status = db.JobStatusCompleted
	job.Phase = db.JobPhaseCompleted
	job.SummaryJSON = string(summary)
	job.FinishedAt = &finished
	job.Repository = repo
	s.unregisterJob(job.ID, repo.ID)
	_ = s.db.WithContext(ctx).Save(job).Error
	s.publishJob(*job)

	slog.Info("mirror sync completed",
		"job_id", job.ID,
		"repo", repo.RepoID,
		"commit", shortSHA(targetSnap.CommitSHA),
		"downloaded", downloadedFiles,
		"reused", reusedFiles,
	)

	msg := fmt.Sprintf("Synced %s at %s (%d downloaded, %d reused)",
		repo.RepoID, shortSHA(targetSnap.CommitSHA), downloadedFiles, reusedFiles)
	if downloadedFiles == 0 {
		msg = fmt.Sprintf("%s is up to date at %s (%d files verified)",
			repo.RepoID, shortSHA(targetSnap.CommitSHA), reusedFiles)
	}
	s.logActivity(ctx, db.ActivityLevelInfo, "mirror.synced", repo.RepoID, msg, map[string]any{
		"repository_id":    repo.ID,
		"job_id":           job.ID,
		"commit_sha":       targetSnap.CommitSHA,
		"downloaded_files": downloadedFiles,
		"reused_files":     reusedFiles,
	})
}

func (s *Service) handleUpstreamFetchError(bgCtx, jobCtx context.Context, job *db.SyncJob, repo *db.Repository, err error) {
	if jobCtx.Err() != nil {
		s.finalizeJobCanceled(bgCtx, job, repo.ID)
		return
	}

	switch {
	case errors.Is(err, upstream.ErrNotFound), errors.Is(err, upstream.ErrUnavailableLegal):
		// Takedown protection: mark upstream_gone and preserve ALL local snapshots & blobs untouched!
		_ = s.db.WithContext(bgCtx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
			"status":     db.RepoStatusUpstreamGone,
			"last_error": err.Error(),
		}).Error
		s.logActivity(bgCtx, db.ActivityLevelWarn, "mirror.upstream_gone", repo.RepoID,
			"Upstream unavailable — local snapshot preserved", map[string]any{
				"repository_id": repo.ID,
				"error":         err.Error(),
			})
		s.finalizeJobFailed(bgCtx, job, nil, err)

	case errors.Is(err, upstream.ErrUnauthorized), errors.Is(err, upstream.ErrGated):
		// Gating/auth restriction: mark upstream_restricted and preserve ALL local snapshots & blobs!
		_ = s.db.WithContext(bgCtx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
			"status":     db.RepoStatusUpstreamRestricted,
			"last_error": err.Error(),
		}).Error
		s.logActivity(bgCtx, db.ActivityLevelWarn, "mirror.upstream_restricted", repo.RepoID,
			"Upstream access restricted — check/update HF token; local snapshot preserved", map[string]any{
				"repository_id": repo.ID,
				"error":         err.Error(),
			})
		s.finalizeJobFailed(bgCtx, job, nil, err)

	default:
		_ = s.db.WithContext(bgCtx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
			"status":     db.RepoStatusError,
			"last_error": err.Error(),
		}).Error
		s.logActivity(bgCtx, db.ActivityLevelError, "mirror.sync_error", repo.RepoID,
			fmt.Sprintf("Sync error for %s: %v", repo.RepoID, err), map[string]any{
				"repository_id": repo.ID,
				"error":         err.Error(),
			})
		s.finalizeJobFailed(bgCtx, job, nil, err)
	}
}

func (s *Service) finalizeJobFailed(ctx context.Context, job *db.SyncJob, repo *db.Repository, err error) {
	now := time.Now().UTC()
	job.Status = db.JobStatusFailed
	job.Phase = db.JobPhaseFailed
	if err != nil {
		job.ErrorMessage = err.Error()
	}
	job.FinishedAt = &now
	if repo != nil {
		_ = s.db.WithContext(ctx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
			"status":     db.RepoStatusError,
			"last_error": job.ErrorMessage,
		}).Error
	}
	s.unregisterJob(job.ID, job.RepositoryID)
	_ = s.db.WithContext(ctx).Save(job).Error
	s.publishJob(*job)
	slog.Error("sync job failed", "job_id", job.ID, "repo_id", job.RepositoryID, "error", job.ErrorMessage)
}

func (s *Service) consumePausedFlag(jobID uint) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pausedJobs[jobID] {
		delete(s.pausedJobs, jobID)
		return true
	}
	return false
}

func (s *Service) finalizeJobCanceled(ctx context.Context, job *db.SyncJob, repoID uint) {
	wasPaused := s.consumePausedFlag(job.ID) || job.Status == db.JobStatusPaused
	s.unregisterJob(job.ID, repoID)
	if wasPaused {
		job.Status = db.JobStatusPaused
		job.Phase = db.JobPhasePaused
		job.FinishedAt = nil
		_ = s.db.WithContext(ctx).Save(job).Error
		s.publishJob(*job)
	} else {
		now := time.Now().UTC()
		job.Status = db.JobStatusCanceled
		job.Phase = db.JobPhaseCanceled
		job.FinishedAt = &now
		_ = s.db.WithContext(ctx).Save(job).Error
		s.publishJob(*job)
	}

	// Restore repository status from its active snapshot if it was marked syncing.
	_ = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var repo db.Repository
		if err := tx.First(&repo, repoID).Error; err != nil {
			return err
		}
		if repo.Status != db.RepoStatusSyncing {
			return nil
		}
		activeSnap, err := loadActiveSnapshotTx(tx, &repo)
		if err != nil {
			return err
		}
		if activeSnap != nil {
			return recomputeRepoMetricsTx(tx, &repo, activeSnap.ID, true)
		}
		return tx.Model(&db.Repository{}).Where("id = ?", repo.ID).Update("status", db.RepoStatusPending).Error
	})
}

func (s *Service) publishJob(job db.SyncJob) {
	s.hub.Publish(events.Event{
		Type:    events.EventJob,
		Payload: job,
	})
}

func (s *Service) logActivity(ctx context.Context, level, eventType, repoID, message string, meta any) {
	if level == "" {
		level = db.ActivityLevelInfo
	}
	var metaJSON string
	switch v := meta.(type) {
	case nil:
	case string:
		metaJSON = v
	case []byte:
		metaJSON = string(v)
	default:
		if b, err := json.Marshal(v); err == nil {
			metaJSON = string(b)
		}
	}

	entry := db.ActivityLog{
		Level:     level,
		EventType: eventType,
		RepoID:    repoID,
		Message:   message,
		MetaJSON:  metaJSON,
	}
	if err := s.db.WithContext(ctx).Create(&entry).Error; err == nil {
		s.hub.Publish(events.Event{
			Type:    events.EventActivity,
			Payload: entry,
		})
	}
}

// --- Database & Classification Helpers ---

func upsertSnapshotTx(tx *gorm.DB, repoID uint, commitSHA, rawInfoJSON, readme string) (*db.Snapshot, error) {
	var snap db.Snapshot
	err := tx.Where("repository_id = ? AND commit_sha = ?", repoID, commitSHA).First(&snap).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		snap = db.Snapshot{
			RepositoryID:  repoID,
			CommitSHA:     commitSHA,
			RawInfoJSON:   rawInfoJSON,
			ReadmeContent: readme,
		}
		if err := tx.Create(&snap).Error; err != nil {
			return nil, fmt.Errorf("create snapshot: %w", err)
		}
		return &snap, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query snapshot: %w", err)
	}
	// Refresh cached info/readme if updated.
	updates := map[string]any{}
	if rawInfoJSON != "" && snap.RawInfoJSON == "" {
		updates["raw_info_json"] = rawInfoJSON
		snap.RawInfoJSON = rawInfoJSON
	}
	if readme != "" && snap.ReadmeContent == "" {
		updates["readme_content"] = readme
		snap.ReadmeContent = readme
	}
	if len(updates) > 0 {
		if err := tx.Model(&snap).Updates(updates).Error; err != nil {
			return nil, fmt.Errorf("update snapshot metadata: %w", err)
		}
	}
	return &snap, nil
}

func populateSnapshotEntriesTx(
	tx *gorm.DB,
	repoID uint,
	snapshotID uint,
	classified classifier.ClassifiedTree,
	selectedSet map[string]bool,
) error {
	var existing []db.FileEntry
	if err := tx.Where("snapshot_id = ?", snapshotID).Find(&existing).Error; err != nil {
		return fmt.Errorf("load existing snapshot entries: %w", err)
	}
	byPath := make(map[string]db.FileEntry, len(existing))
	for _, e := range existing {
		byPath[e.Path] = e
	}

	blobLookup, err := loadReusableBlobLookupTx(tx, repoID)
	if err != nil {
		return err
	}

	for _, cf := range classified.Files {
		selected := selectedSet[cf.Path]
		if cur, ok := byPath[cf.Path]; ok {
			cur.Size = cf.Size
			cur.OID = cf.OID
			cur.LFS = cf.LFS
			cur.Category = string(cf.Category)
			cur.GroupKey = cf.GroupKey
			cur.ShardIndex = cf.ShardIndex
			cur.ShardTotal = cf.ShardTotal
			cur.Selected = selected
			// If entry isn't present yet, see if an existing blob already satisfies it.
			if cur.State != db.FileStatePresent {
				if sha, matched := blobLookup.match(cf.OID, cf.Size, cf.LFS); matched {
					shaCopy := sha
					cur.BlobSHA256 = &shaCopy
					cur.State = db.FileStatePresent
				}
			}
			if err := tx.Save(&cur).Error; err != nil {
				return fmt.Errorf("update file entry %q: %w", cf.Path, err)
			}
			continue
		}

		entry := db.FileEntry{
			SnapshotID: snapshotID,
			Path:       cf.Path,
			Size:       cf.Size,
			OID:        cf.OID,
			LFS:        cf.LFS,
			State:      db.FileStateRemote,
			Category:   string(cf.Category),
			GroupKey:   cf.GroupKey,
			ShardIndex: cf.ShardIndex,
			ShardTotal: cf.ShardTotal,
			Selected:   selected,
		}
		if sha, matched := blobLookup.match(cf.OID, cf.Size, cf.LFS); matched {
			shaCopy := sha
			entry.BlobSHA256 = &shaCopy
			entry.State = db.FileStatePresent
		}
		if err := tx.Create(&entry).Error; err != nil {
			return fmt.Errorf("create file entry %q: %w", cf.Path, err)
		}
	}

	return nil
}

type reusableBlobLookup struct {
	blobsBySHA     map[string]int64
	nonLFSByOIDKey map[string]string // "<oid>|<size>" -> sha256
}

func loadReusableBlobLookupTx(tx *gorm.DB, repoID uint) (*reusableBlobLookup, error) {
	lookup := &reusableBlobLookup{
		blobsBySHA:     make(map[string]int64),
		nonLFSByOIDKey: make(map[string]string),
	}

	var blobs []db.Blob
	if err := tx.Select("sha256", "size").Find(&blobs).Error; err != nil {
		return nil, fmt.Errorf("load blobs for dedup: %w", err)
	}
	for _, b := range blobs {
		lookup.blobsBySHA[strings.ToLower(b.SHA256)] = b.Size
	}

	// Also map non-LFS git OIDs from prior present entries of this repository to their verified blob SHA-256.
	var priorEntries []db.FileEntry
	if err := tx.
		Joins("JOIN snapshots ON snapshots.id = file_entries.snapshot_id").
		Where("snapshots.repository_id = ? AND file_entries.state = ? AND file_entries.blob_sha256 IS NOT NULL",
			repoID, db.FileStatePresent).
		Find(&priorEntries).Error; err != nil {
		return nil, fmt.Errorf("load prior file entries for dedup: %w", err)
	}
	for _, e := range priorEntries {
		if e.OID == "" || e.BlobSHA256 == nil {
			continue
		}
		sha := strings.ToLower(*e.BlobSHA256)
		if _, exists := lookup.blobsBySHA[sha]; exists {
			key := fmt.Sprintf("%s|%d", e.OID, e.Size)
			lookup.nonLFSByOIDKey[key] = sha
		}
	}

	return lookup, nil
}

func (l *reusableBlobLookup) match(oid string, size int64, lfs bool) (string, bool) {
	if lfs && isValidSHA256(oid) {
		sha := strings.ToLower(oid)
		if _, ok := l.blobsBySHA[sha]; ok {
			return sha, true
		}
	}
	if oid != "" {
		key := fmt.Sprintf("%s|%d", oid, size)
		if sha, ok := l.nonLFSByOIDKey[key]; ok {
			return sha, true
		}
	}
	return "", false
}

func loadActiveSnapshotTx(tx *gorm.DB, repo *db.Repository) (*db.Snapshot, error) {
	rev := normalizeRevision(repo.DefaultRevision)
	var ref db.RepoRef
	err := tx.Where("repository_id = ? AND ref_name = ?", repo.ID, rev).First(&ref).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Fall back to any tracked ref if default revision ref doesn't exist yet.
		err = tx.Where("repository_id = ?", repo.ID).Order("id ASC").First(&ref).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("load active repo ref: %w", err)
	}
	if ref.SnapshotID == 0 {
		return nil, nil
	}
	var snap db.Snapshot
	if err := tx.First(&snap, ref.SnapshotID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("load active snapshot: %w", err)
	}
	return &snap, nil
}

func recomputeRepoMetricsTx(tx *gorm.DB, repo *db.Repository, snapshotID uint, updateStatus bool) error {
	var entries []db.FileEntry
	if err := tx.Where("snapshot_id = ?", snapshotID).Find(&entries).Error; err != nil {
		return fmt.Errorf("load entries for metrics: %w", err)
	}

	var totalSelectedBytes int64
	var storedBytes int64
	var selectedCount int
	var selectedPresentCount int
	var presentCount int

	for _, e := range entries {
		if e.Selected {
			selectedCount++
			totalSelectedBytes += e.Size
			if e.State == db.FileStatePresent {
				selectedPresentCount++
			}
		}
		if e.State == db.FileStatePresent {
			presentCount++
			storedBytes += e.Size
		}
	}

	repo.TotalSelectedBytes = totalSelectedBytes
	repo.StoredBytes = storedBytes

	if updateStatus {
		switch {
		case selectedCount > 0 && selectedPresentCount == selectedCount:
			repo.Status = db.RepoStatusSynced
		case selectedCount == 0 && presentCount == 0:
			repo.Status = db.RepoStatusSynced
		case presentCount > 0:
			repo.Status = db.RepoStatusPartial
		default:
			repo.Status = db.RepoStatusPending
		}
	}

	if err := tx.Save(repo).Error; err != nil {
		return fmt.Errorf("save repository metrics: %w", err)
	}
	return nil
}

func detectDroppedSelectedFiles(activeEntries []db.FileEntry, newTree map[string]classifier.ClassifiedFile) []string {
	dropped := make([]string, 0)
	for _, e := range activeEntries {
		if e.State == db.FileStatePresent && e.Selected {
			if _, exists := newTree[e.Path]; !exists {
				dropped = append(dropped, e.Path)
			}
		}
	}
	sort.Strings(dropped)
	return dropped
}

func toFileInputs(files []upstream.RemoteFile) []classifier.FileInput {
	out := make([]classifier.FileInput, len(files))
	for i, f := range files {
		oid := f.OID
		if f.LFS && f.LFSSHA256 != "" {
			oid = f.LFSSHA256
		}
		size := f.Size
		if f.LFS && f.LFSSize > 0 {
			size = f.LFSSize
		}
		out[i] = classifier.FileInput{
			Path: f.Path,
			Size: size,
			OID:  oid,
			LFS:  f.LFS,
		}
	}
	return out
}

func parseSelectionSpec(raw string) classifier.SelectionSpec {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return classifier.SelectionSpec{IncludeMeta: true}
	}
	var spec classifier.SelectionSpec
	if err := json.Unmarshal([]byte(trimmed), &spec); err != nil {
		return classifier.SelectionSpec{IncludeMeta: true}
	}
	return spec
}

func buildCardSummaryJSON(info upstream.RemoteRepoInfo) string {
	var license string
	if info.CardData != nil {
		if lic, ok := info.CardData["license"].(string); ok {
			license = strings.TrimSpace(lic)
		}
	}
	if license == "" {
		for _, tag := range info.Tags {
			if strings.HasPrefix(tag, "license:") {
				license = strings.TrimPrefix(tag, "license:")
				break
			}
		}
	}
	summary := CardSummary{
		PipelineTag:  info.PipelineTag,
		License:      license,
		Tags:         info.Tags,
		Gated:        info.Gated,
		Downloads:    info.Downloads,
		Likes:        info.Likes,
		LastModified: info.LastModified,
	}
	b, err := json.Marshal(summary)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func normalizeRevision(rev string) string {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return defaultRevision
	}
	return rev
}

func isValidSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func isProtectedStatus(status string) bool {
	return status == db.RepoStatusUpstreamGone ||
		status == db.RepoStatusUpstreamRestricted ||
		status == db.RepoStatusSoftTakedownReview
}

func isUpstreamUnavailableOrRestricted(err error) bool {
	return errors.Is(err, upstream.ErrNotFound) ||
		errors.Is(err, upstream.ErrUnavailableLegal) ||
		errors.Is(err, upstream.ErrUnauthorized) ||
		errors.Is(err, upstream.ErrGated)
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func summarizePaths(paths []string, limit int) string {
	if len(paths) <= limit {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s (+%d more)", strings.Join(paths[:limit], ", "), len(paths)-limit)
}

func appendUniqueString(slice []string, val string) []string {
	for _, s := range slice {
		if s == val {
			return slice
		}
	}
	return append(slice, val)
}

func removeString(slice []string, val string) []string {
	out := slice[:0]
	for _, s := range slice {
		if s != val {
			out = append(out, s)
		}
	}
	return out
}

type partHashCheckpoint struct {
	Size      int64  `json:"size"`
	ModTimeNS int64  `json:"mod_time_ns"`
	StateB64  string `json:"state_b64"`
}

func partHashStatePath(partPath string) string {
	return partPath + ".sha256state"
}

func removePartFiles(partPath string) {
	_ = os.Remove(partPath)
	_ = os.Remove(partHashStatePath(partPath))
}

func savePartHashState(partPath string, h hash.Hash) {
	bm, ok := h.(encoding.BinaryMarshaler)
	if !ok {
		return
	}
	st, err := os.Stat(partPath)
	if err != nil || st.IsDir() || st.Size() <= 0 {
		return
	}
	rawState, err := bm.MarshalBinary()
	if err != nil {
		return
	}
	cp := partHashCheckpoint{
		Size:      st.Size(),
		ModTimeNS: st.ModTime().UnixNano(),
		StateB64:  base64.StdEncoding.EncodeToString(rawState),
	}
	payload, err := json.Marshal(cp)
	if err != nil {
		return
	}
	statePath := partHashStatePath(partPath)
	tmpPath := statePath + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmpPath, statePath)
}

func loadPartHashState(partPath string, size, modTimeNS int64, h hash.Hash) bool {
	bu, ok := h.(encoding.BinaryUnmarshaler)
	if !ok {
		return false
	}
	raw, err := os.ReadFile(partHashStatePath(partPath))
	if err != nil {
		return false
	}
	var cp partHashCheckpoint
	if err := json.Unmarshal(raw, &cp); err != nil {
		return false
	}
	if cp.Size != size || cp.ModTimeNS != modTimeNS || cp.StateB64 == "" {
		return false
	}
	stateBytes, err := base64.StdEncoding.DecodeString(cp.StateB64)
	if err != nil {
		return false
	}
	if err := bu.UnmarshalBinary(stateBytes); err != nil {
		h.Reset()
		return false
	}
	return true
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func hashFile(ctx context.Context, path string) (string, error) {
	h := sha256.New()
	if err := hashFileInto(ctx, path, h); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashFileInto(ctx context.Context, path string, w io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, hashReadBufferBytes)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}
