package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/mirror"
	"github.com/robfig/cron/v3"
)

// SyncStarter triggers a scheduled synchronization for a repository.
// *mirror.Service implements this interface.
type SyncStarter interface {
	StartSync(ctx context.Context, repoID uint, trigger string) (*db.SyncJob, error)
}

// Verify *mirror.Service implements SyncStarter at compile time.
var _ SyncStarter = (*mirror.Service)(nil)

// Scheduler evaluates enabled repositories on their per-repo ScheduleCron
// (falling back to the global default_sync_schedule) and triggers mirror syncs.
type Scheduler struct {
	db      *db.Database
	vault   *crypto.Vault
	starter SyncStarter

	mu      sync.Mutex
	cron    *cron.Cron
	entryID map[uint]cron.EntryID
	started bool
	ctx     context.Context
	cancel  context.CancelFunc
}

// New constructs a Scheduler backed by database, vault, and starter (typically *mirror.Service).
func New(database *db.Database, vault *crypto.Vault, starter SyncStarter) *Scheduler {
	return &Scheduler{
		db:      database,
		vault:   vault,
		starter: starter,
		entryID: make(map[uint]cron.EntryID),
	}
}

// Start loads scheduled repositories from the database and starts the cron loop.
// Calling Start on an already-started scheduler reloads schedules cleanly.
func (s *Scheduler) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started {
		return s.reloadLocked(ctx)
	}

	s.ctx, s.cancel = context.WithCancel(ctx)
	s.cron = newCronRunner()
	s.entryID = make(map[uint]cron.EntryID)

	if err := s.reloadLocked(ctx); err != nil {
		s.cancel()
		s.cron = nil
		return err
	}

	s.cron.Start()
	s.started = true
	return nil
}

// Stop halts the cron loop, waits for any in-flight trigger callbacks to finish,
// and releases resources. Stop is idempotent.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	c := s.cron
	cancel := s.cancel
	s.started = false
	s.cron = nil
	s.entryID = make(map[uint]cron.EntryID)
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if c != nil {
		stopCtx := c.Stop()
		<-stopCtx.Done()
	}
}

// Reload refreshes all registered cron entries from the database and runtime settings.
func (s *Scheduler) Reload(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.started || s.cron == nil {
		return nil
	}
	return s.reloadLocked(ctx)
}

// ScheduledCount returns the number of repositories currently registered on the cron schedule.
func (s *Scheduler) ScheduledCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entryID)
}

func (s *Scheduler) reloadLocked(ctx context.Context) error {
	settings, err := s.db.GetRuntimeSettings(ctx, s.vault)
	if err != nil {
		return fmt.Errorf("scheduler: load runtime settings: %w", err)
	}

	var repos []db.Repository
	if err := s.db.WithContext(ctx).
		Where("sync_enabled = ?", true).
		Order("id ASC").
		Find(&repos).Error; err != nil {
		return fmt.Errorf("scheduler: load enabled repositories: %w", err)
	}

	// Remove all previous entries from the active cron runner.
	for repoID, eid := range s.entryID {
		s.cron.Remove(eid)
		delete(s.entryID, repoID)
	}

	if settings.GlobalSyncPolicy == db.SyncPolicyManualOnly {
		slog.Info("scheduler reloaded: global policy is manual_only; automatic syncs disabled")
		return nil
	}

	defaultSpec := strings.TrimSpace(settings.DefaultSyncSchedule)

	for _, repo := range repos {
		spec := defaultSpec
		if repo.ScheduleCron != nil && strings.TrimSpace(*repo.ScheduleCron) != "" {
			spec = strings.TrimSpace(*repo.ScheduleCron)
		}
		if spec == "" {
			continue
		}

		rID := repo.ID
		repoName := repo.RepoID
		eid, err := s.cron.AddFunc(spec, func() {
			s.triggerRepo(rID, repoName)
		})
		if err != nil {
			_ = s.db.LogActivity(ctx, db.ActivityLevelWarn, "scheduler.invalid_cron", repoName,
				fmt.Sprintf("Skipping invalid cron schedule %q for %s: %v", spec, repoName, err),
				map[string]any{
					"repository_id": rID,
					"schedule":      spec,
				})
			continue
		}
		s.entryID[rID] = eid
	}

	slog.Info("scheduler reloaded", "scheduled_repos", len(s.entryID), "global_policy", settings.GlobalSyncPolicy)
	return nil
}

func (s *Scheduler) triggerRepo(repoID uint, repoName string) {
	s.mu.Lock()
	runCtx := s.ctx
	s.mu.Unlock()

	if runCtx == nil || runCtx.Err() != nil {
		return
	}

	slog.Info("scheduled sync triggered", "repo_id", repoID, "repo", repoName)
	_, err := s.starter.StartSync(runCtx, repoID, db.JobTriggerSchedule)
	if err == nil || errors.Is(err, mirror.ErrSyncInProgress) || errors.Is(err, mirror.ErrRepoNotFound) {
		return
	}

	slog.Error("scheduled sync trigger failed", "repo_id", repoID, "repo", repoName, "error", err)

	_ = s.db.LogActivity(context.Background(), db.ActivityLevelError, "scheduler.trigger_failed", repoName,
		fmt.Sprintf("Scheduled sync trigger failed for %s: %v", repoName, err),
		map[string]any{
			"repository_id": repoID,
			"error":         err.Error(),
		})
}

func newCronRunner() *cron.Cron {
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	return cron.New(cron.WithParser(parser))
}
