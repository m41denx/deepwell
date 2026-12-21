package pullthrough

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"strings"
	"time"

	"github.com/m41den/deepwell/internal/auth"
	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Sentinel errors returned by ArtifactResolver implementations.
var (
	ErrNotFound          = errors.New("pullthrough: repository not found")
	ErrRevisionNotFound  = errors.New("pullthrough: revision not found")
	ErrEntryNotFound     = errors.New("pullthrough: file entry not found")
	ErrNotPresentLocally = errors.New("pullthrough: file is not present locally and pull-through is disallowed")
	ErrGated             = errors.New("pullthrough: repository is gated")
	ErrUnauthorized      = errors.New("pullthrough: unauthorized")
)

// NotPresentLocallyError wraps ErrNotPresentLocally with snapshot and file metadata
// so hfapi can emit HTTP 409 Conflict with X-Repo-Commit and actionable context.
type NotPresentLocallyError struct {
	RepoID    string
	CommitSHA string
	File      *db.FileEntry
}

// Error implements the error interface.
func (e *NotPresentLocallyError) Error() string {
	filePath := ""
	if e.File != nil {
		filePath = e.File.Path
	}
	return fmt.Sprintf("file %q in %s@%s is not mirrored locally and pull-through is disabled for this repository", filePath, e.RepoID, e.CommitSHA)
}

// Unwrap returns ErrNotPresentLocally for errors.Is checks.
func (e *NotPresentLocallyError) Unwrap() error {
	return ErrNotPresentLocally
}

// ResolveFileRequest specifies a file GET or HEAD resolution request.
type ResolveFileRequest struct {
	Kind      upstream.RepoKind
	RepoID    string
	Revision  string
	Path      string
	Range     *store.ByteRange
	HeadOnly  bool
	Principal auth.Principal
}

// ResolvedRepo holds the resolved local repository, active snapshot, file list,
// and whether Phase-2 streaming pull-through is permitted for uncached files.
type ResolvedRepo struct {
	Repo               *db.Repository
	Snapshot           *db.Snapshot
	Files              []db.FileEntry
	PullThroughAllowed bool
}

// ResolvedStream holds metadata and an optional stream body for a resolved file.
// On HeadOnly requests, Body is nil.
type ResolvedStream struct {
	Body           io.ReadCloser
	File           *db.FileEntry
	CommitSHA      string
	Size           int64
	TotalSize      int64
	RangeStart     int64
	RangeEnd       int64
	Partial        bool
	ETag           string
	ContentType    string
	PresentLocally bool
}

// ArtifactResolver unifies curated local mirrors and two-phase Harbor-style
// streaming pull-through behind the Hugging Face Hub HTTP API.
type ArtifactResolver interface {
	ResolveRepo(ctx context.Context, kind upstream.RepoKind, repoID, revision string, principal auth.Principal) (*ResolvedRepo, error)
	ResolveFile(ctx context.Context, req ResolveFileRequest) (*ResolvedStream, error)
	ListRefs(ctx context.Context, kind upstream.RepoKind, repoID string, principal auth.Principal) ([]db.RepoRef, error)
}

// Options configures a Resolver.
type Options struct {
	DB         *db.Database
	Vault      *crypto.Vault
	Store      store.BlobStore
	Upstream   upstream.UpstreamClient
	Classifier classifier.FileClassifier
	Events     *events.Hub
	SpoolDir   string
	Now        func() time.Time
}

// Resolver is the default implementation of ArtifactResolver.
type Resolver struct {
	db         *db.Database
	vault      *crypto.Vault
	store      store.BlobStore
	upstream   upstream.UpstreamClient
	classifier classifier.FileClassifier
	events     *events.Hub
	hub        *InFlightHub
	sf         singleflight.Group
	now        func() time.Time
}

var _ ArtifactResolver = (*Resolver)(nil)

// NewResolver constructs a Resolver from opts.
func NewResolver(opts Options) *Resolver {
	clf := opts.Classifier
	if clf == nil {
		clf = classifier.New()
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Resolver{
		db:         opts.DB,
		vault:      opts.Vault,
		store:      opts.Store,
		upstream:   opts.Upstream,
		classifier: clf,
		events:     opts.Events,
		hub:        NewInFlightHub(opts.SpoolDir),
		now:        nowFn,
	}
}

// Hub returns the underlying InFlightHub managing active spool-and-tail transfers.
func (r *Resolver) Hub() *InFlightHub {
	return r.hub
}

// ResolveRepo resolves a repository and revision against local SQLite snapshots,
// performing TTL revalidation or Phase-1 pull-through metadata fetch as permitted.
func (r *Resolver) ResolveRepo(
	ctx context.Context,
	kind upstream.RepoKind,
	repoID, revision string,
	principal auth.Principal,
) (*ResolvedRepo, error) {
	parsedKind, err := upstream.ParseRepoKind(string(kind))
	if err != nil {
		return nil, ErrNotFound
	}
	repoID = strings.Trim(strings.TrimSpace(repoID), "/")
	if repoID == "" {
		return nil, ErrNotFound
	}

	settings, err := r.db.GetRuntimeSettings(ctx, r.vault)
	if err != nil {
		return nil, fmt.Errorf("pullthrough: load settings: %w", err)
	}

	var repo db.Repository
	err = r.db.WithContext(ctx).
		Where("kind = ? AND repo_id = ?", string(parsedKind), repoID).
		First(&repo).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("pullthrough: lookup repository: %w", err)
	}

	if err == nil {
		return r.resolveExistingRepo(ctx, parsedKind, &repo, revision, principal, settings)
	}

	return r.resolveMissingRepo(ctx, parsedKind, repoID, revision, principal, settings)
}

func (r *Resolver) resolveExistingRepo(
	ctx context.Context,
	kind upstream.RepoKind,
	repo *db.Repository,
	revision string,
	principal auth.Principal,
	settings *db.RuntimeSettings,
) (*ResolvedRepo, error) {
	if !settings.AllowAnonymousHFRead && !principal.IsAuthenticated() {
		return nil, ErrUnauthorized
	}

	rev := strings.TrimSpace(revision)
	if rev == "" {
		rev = strings.TrimSpace(repo.DefaultRevision)
		if rev == "" {
			rev = "main"
		}
	}

	// 1. Check RepoRef by ref name (main, tags, refs/convert/parquet, etc.).
	var ref db.RepoRef
	refErr := r.db.WithContext(ctx).
		Where("repository_id = ? AND ref_name = ?", repo.ID, rev).
		First(&ref).Error
	if refErr != nil && !errors.Is(refErr, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("pullthrough: lookup ref %q: %w", rev, refErr)
	}

	if refErr == nil {
		var snap db.Snapshot
		if err := r.db.WithContext(ctx).First(&snap, ref.SnapshotID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrRevisionNotFound
			}
			return nil, fmt.Errorf("pullthrough: load snapshot %d: %w", ref.SnapshotID, err)
		}

		// For pull_through repos past TTL, attempt a coalesced upstream revalidation,
		// silently falling back to the cached snapshot on offline / 404 / 451.
		if r.shouldRevalidateRef(repo, &ref, principal, settings) {
			if updated, ok := r.revalidateRef(ctx, kind, repo, &ref, &snap, principal, settings); ok {
				return updated, nil
			}
		}

		return r.buildResolvedRepo(ctx, repo, &snap, settings)
	}

	// 2. Check exact 40-hex Snapshot.CommitSHA (pinned commits work 100% air-gapped).
	if isCommitSHA(rev) {
		var snap db.Snapshot
		snapErr := r.db.WithContext(ctx).
			Where("repository_id = ? AND LOWER(commit_sha) = ?", repo.ID, strings.ToLower(rev)).
			First(&snap).Error
		if snapErr == nil {
			return r.buildResolvedRepo(ctx, repo, &snap, settings)
		}
		if !errors.Is(snapErr, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("pullthrough: lookup snapshot sha %q: %w", rev, snapErr)
		}
	}

	// 3. Revision missing locally: if pull-through is allowed for this repo & caller,
	// attempt to fetch the requested revision from upstream.
	if r.isPullThroughAllowedForRepo(repo, settings) && r.canTriggerPullThrough(principal, settings) && r.upstream != nil {
		return r.fetchAdditionalRevision(ctx, kind, repo, rev, principal, settings)
	}

	return nil, ErrRevisionNotFound
}

func (r *Resolver) shouldRevalidateRef(repo *db.Repository, ref *db.RepoRef, principal auth.Principal, settings *db.RuntimeSettings) bool {
	if r.upstream == nil {
		return false
	}
	if repo.Origin != db.RepoOriginPullThrough {
		return false
	}
	if !settings.PullThroughEnabled || !isAllowlisted(repo.RepoID, settings.PullThroughAllowlist) {
		return false
	}
	if !r.canTriggerPullThrough(principal, settings) {
		return false
	}
	if settings.PullThroughMetadataTTLSeconds <= 0 {
		return false
	}
	if ref.CheckedAt == nil {
		return true
	}
	ttl := time.Duration(settings.PullThroughMetadataTTLSeconds) * time.Second
	return r.now().UTC().Sub(ref.CheckedAt.UTC()) > ttl
}

func (r *Resolver) revalidateRef(
	ctx context.Context,
	kind upstream.RepoKind,
	repo *db.Repository,
	ref *db.RepoRef,
	cachedSnap *db.Snapshot,
	principal auth.Principal,
	settings *db.RuntimeSettings,
) (*ResolvedRepo, bool) {
	sfKey := fmt.Sprintf("revalidate:%s/%s/%s", kind, repo.RepoID, ref.RefName)
	val, err, _ := r.sf.Do(sfKey, func() (any, error) {
		info, infoErr := r.upstream.RepoInfo(ctx, kind, repo.RepoID, ref.RefName)
		if infoErr != nil {
			r.handleRevalidationError(ctx, repo, infoErr)
			return nil, infoErr
		}
		if !principal.IsAuthenticated() && (info.Gated || info.Private) {
			return nil, ErrGated
		}

		now := r.now().UTC()
		newSHA := strings.TrimSpace(info.SHA)
		if newSHA == "" || strings.EqualFold(newSHA, cachedSnap.CommitSHA) {
			// Upstream commit unchanged: refresh CheckedAt and clear upstream_gone if recovered.
			updates := map[string]any{"checked_at": now}
			_ = r.db.WithContext(ctx).Model(&db.RepoRef{}).Where("id = ?", ref.ID).Updates(updates).Error

			var freshRepo db.Repository
			if err := r.db.WithContext(ctx).First(&freshRepo, repo.ID).Error; err == nil {
				if freshRepo.Status == db.RepoStatusUpstreamGone || freshRepo.Status == db.RepoStatusUpstreamRestricted {
					recomputed := r.computeRepoStatus(ctx, cachedSnap.ID)
					_ = r.db.WithContext(ctx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
						"status":     recomputed,
						"last_error": "",
					}).Error
					freshRepo.Status = recomputed
					freshRepo.LastError = ""
				}
				return r.buildResolvedRepo(ctx, &freshRepo, cachedSnap, settings)
			}
			return r.buildResolvedRepo(ctx, repo, cachedSnap, settings)
		}

		// Upstream commit changed: fetch new tree + README and create/reuse snapshot.
		remoteFiles, treeErr := r.upstream.ListTree(ctx, kind, repo.RepoID, newSHA)
		if treeErr != nil {
			r.handleRevalidationError(ctx, repo, treeErr)
			return nil, treeErr
		}
		readme, _ := r.upstream.FetchReadme(ctx, kind, repo.RepoID, newSHA)

		updatedRepo, updatedSnap, saveErr := r.persistSnapshotForExistingRepo(ctx, kind, repo.ID, ref.RefName, info, newSHA, remoteFiles, readme, now, true)
		if saveErr != nil {
			return nil, saveErr
		}
		return r.buildResolvedRepo(ctx, updatedRepo, updatedSnap, settings)
	})
	if err != nil || val == nil {
		return nil, false
	}
	res, ok := val.(*ResolvedRepo)
	return res, ok && res != nil
}

func (r *Resolver) handleRevalidationError(ctx context.Context, repo *db.Repository, err error) {
	switch {
	case errors.Is(err, upstream.ErrNotFound), errors.Is(err, upstream.ErrUnavailableLegal):
		_ = r.db.WithContext(ctx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
			"status":     db.RepoStatusUpstreamGone,
			"last_error": err.Error(),
		}).Error
		repo.Status = db.RepoStatusUpstreamGone
		repo.LastError = err.Error()
		r.recordActivity(ctx, db.ActivityLevelWarn, "mirror.upstream_gone", repo.RepoID,
			"Upstream unavailable during pull-through revalidation — local snapshot preserved",
			map[string]any{"error": err.Error()})

	case errors.Is(err, upstream.ErrUnauthorized), errors.Is(err, upstream.ErrGated):
		_ = r.db.WithContext(ctx).Model(&db.Repository{}).Where("id = ?", repo.ID).Updates(map[string]any{
			"status":     db.RepoStatusUpstreamRestricted,
			"last_error": err.Error(),
		}).Error
		repo.Status = db.RepoStatusUpstreamRestricted
		repo.LastError = err.Error()
	}
}

func (r *Resolver) fetchAdditionalRevision(
	ctx context.Context,
	kind upstream.RepoKind,
	repo *db.Repository,
	rev string,
	principal auth.Principal,
	settings *db.RuntimeSettings,
) (*ResolvedRepo, error) {
	sfKey := fmt.Sprintf("rev:%s/%s/%s/%t", kind, repo.RepoID, rev, principal.IsAuthenticated())
	val, err, _ := r.sf.Do(sfKey, func() (any, error) {
		info, err := r.upstream.RepoInfo(ctx, kind, repo.RepoID, rev)
		if err != nil {
			if errors.Is(err, upstream.ErrNotFound) {
				return nil, ErrRevisionNotFound
			}
			return nil, mapUpstreamError(err)
		}
		if !principal.IsAuthenticated() {
			if info.Gated {
				return nil, ErrGated
			}
			if info.Private {
				return nil, ErrUnauthorized
			}
		}

		commitSHA := strings.TrimSpace(info.SHA)
		if commitSHA == "" {
			commitSHA = rev
		}

		remoteFiles, err := r.upstream.ListTree(ctx, kind, repo.RepoID, commitSHA)
		if err != nil {
			if errors.Is(err, upstream.ErrNotFound) {
				return nil, ErrRevisionNotFound
			}
			return nil, mapUpstreamError(err)
		}
		readme, _ := r.upstream.FetchReadme(ctx, kind, repo.RepoID, commitSHA)

		refName := ""
		if !isCommitSHA(rev) {
			refName = rev
		}
		updatedRepo, updatedSnap, err := r.persistSnapshotForExistingRepo(
			ctx, kind, repo.ID, refName, info, commitSHA, remoteFiles, readme, r.now().UTC(), true,
		)
		if err != nil {
			return nil, err
		}
		return r.buildResolvedRepo(ctx, updatedRepo, updatedSnap, settings)
	})
	if err != nil {
		return nil, err
	}
	return val.(*ResolvedRepo), nil
}

func (r *Resolver) resolveMissingRepo(
	ctx context.Context,
	kind upstream.RepoKind,
	repoID, revision string,
	principal auth.Principal,
	settings *db.RuntimeSettings,
) (*ResolvedRepo, error) {
	if !settings.PullThroughEnabled || r.upstream == nil {
		return nil, ErrNotFound
	}
	if !isAllowlisted(repoID, settings.PullThroughAllowlist) {
		return nil, ErrNotFound
	}
	if !r.canTriggerPullThrough(principal, settings) {
		return nil, ErrUnauthorized
	}

	rev := strings.TrimSpace(revision)
	if rev == "" {
		rev = "main"
	}

	sfKey := fmt.Sprintf("miss:%s/%s/%s/%t", kind, repoID, rev, principal.IsAuthenticated())
	val, err, _ := r.sf.Do(sfKey, func() (any, error) {
		// Re-check local DB in case a concurrent call just populated the repository.
		var existing db.Repository
		if err := r.db.WithContext(ctx).
			Where("kind = ? AND repo_id = ?", string(kind), repoID).
			First(&existing).Error; err == nil {
			return r.resolveExistingRepo(ctx, kind, &existing, rev, principal, settings)
		}

		info, err := r.upstream.RepoInfo(ctx, kind, repoID, rev)
		if err != nil {
			return nil, mapUpstreamError(err)
		}

		// Block anonymous callers from pulling gated or private upstream repos.
		if !principal.IsAuthenticated() {
			if info.Gated {
				return nil, ErrGated
			}
			if info.Private {
				return nil, ErrUnauthorized
			}
		}

		commitSHA := strings.TrimSpace(info.SHA)
		if commitSHA == "" {
			commitSHA = rev
		}

		remoteFiles, err := r.upstream.ListTree(ctx, kind, repoID, commitSHA)
		if err != nil {
			return nil, mapUpstreamError(err)
		}
		readme, _ := r.upstream.FetchReadme(ctx, kind, repoID, commitSHA)

		now := r.now().UTC()
		repo, snap, err := r.createPullThroughRepo(ctx, kind, repoID, rev, info, commitSHA, remoteFiles, readme, now)
		if err != nil {
			return nil, err
		}
		return r.buildResolvedRepo(ctx, repo, snap, settings)
	})
	if err != nil {
		return nil, err
	}
	return val.(*ResolvedRepo), nil
}

func (r *Resolver) createPullThroughRepo(
	ctx context.Context,
	kind upstream.RepoKind,
	repoID, rev string,
	info upstream.RemoteRepoInfo,
	commitSHA string,
	remoteFiles []upstream.RemoteFile,
	readme string,
	now time.Time,
) (*db.Repository, *db.Snapshot, error) {
	classified := r.classifyFiles(kind, remoteFiles, readme)
	cardSummary := buildCardSummary(info)

	var outRepo db.Repository
	var outSnap db.Snapshot

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Handle concurrent creation of a different ref for the same repo gracefully.
		findErr := tx.Where("kind = ? AND repo_id = ?", string(kind), repoID).First(&outRepo).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			defaultRev := "main"
			if rev != "" && !isCommitSHA(rev) {
				defaultRev = rev
			}
			outRepo = db.Repository{
				Kind:            string(kind),
				RepoID:          repoID,
				DefaultRevision: defaultRev,
				Origin:          db.RepoOriginPullThrough,
				Status:          db.RepoStatusPartial,
				SyncEnabled:     false,
				CardSummary:     cardSummary,
				UpstreamSHA:     commitSHA,
				LocalSHA:        commitSHA,
			}
			if err := tx.Create(&outRepo).Error; err != nil {
				return fmt.Errorf("pullthrough: create repository: %w", err)
			}
		} else if findErr != nil {
			return fmt.Errorf("pullthrough: lookup repository in tx: %w", findErr)
		}

		snapErr := tx.Where("repository_id = ? AND commit_sha = ?", outRepo.ID, commitSHA).First(&outSnap).Error
		if errors.Is(snapErr, gorm.ErrRecordNotFound) {
			outSnap = db.Snapshot{
				RepositoryID:  outRepo.ID,
				CommitSHA:     commitSHA,
				RawInfoJSON:   string(info.RawJSON),
				ReadmeContent: readme,
			}
			if err := tx.Create(&outSnap).Error; err != nil {
				return fmt.Errorf("pullthrough: create snapshot: %w", err)
			}
			if err := insertFileEntriesTx(tx, outSnap.ID, remoteFiles, classified, nil); err != nil {
				return err
			}
		} else if snapErr != nil {
			return fmt.Errorf("pullthrough: lookup snapshot in tx: %w", snapErr)
		}

		if !isCommitSHA(rev) {
			refRow := db.RepoRef{
				RepositoryID: outRepo.ID,
				RefName:      rev,
				SnapshotID:   outSnap.ID,
				Tracked:      true,
				CheckedAt:    &now,
				UpdatedAt:    now,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "repository_id"}, {Name: "ref_name"}},
				DoUpdates: clause.AssignmentColumns([]string{"snapshot_id", "checked_at", "updated_at"}),
			}).Create(&refRow).Error; err != nil {
				return fmt.Errorf("pullthrough: upsert ref %q: %w", rev, err)
			}
		}

		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	return &outRepo, &outSnap, nil
}

func (r *Resolver) persistSnapshotForExistingRepo(
	ctx context.Context,
	kind upstream.RepoKind,
	repoID uint,
	refName string,
	info upstream.RemoteRepoInfo,
	commitSHA string,
	remoteFiles []upstream.RemoteFile,
	readme string,
	now time.Time,
	reuseBlobs bool,
) (*db.Repository, *db.Snapshot, error) {
	classified := r.classifyFiles(kind, remoteFiles, readme)
	cardSummary := buildCardSummary(info)

	var outRepo db.Repository
	var outSnap db.Snapshot

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&outRepo, repoID).Error; err != nil {
			return fmt.Errorf("pullthrough: load repository %d: %w", repoID, err)
		}

		var reusable map[string]string
		if reuseBlobs {
			var err error
			reusable, err = collectReusableBlobsTx(tx, repoID)
			if err != nil {
				return err
			}
		}

		snapErr := tx.Where("repository_id = ? AND commit_sha = ?", outRepo.ID, commitSHA).First(&outSnap).Error
		if errors.Is(snapErr, gorm.ErrRecordNotFound) {
			outSnap = db.Snapshot{
				RepositoryID:  outRepo.ID,
				CommitSHA:     commitSHA,
				RawInfoJSON:   string(info.RawJSON),
				ReadmeContent: readme,
			}
			if err := tx.Create(&outSnap).Error; err != nil {
				return fmt.Errorf("pullthrough: create snapshot: %w", err)
			}
			if err := insertFileEntriesTx(tx, outSnap.ID, remoteFiles, classified, reusable); err != nil {
				return err
			}
		} else if snapErr != nil {
			return fmt.Errorf("pullthrough: lookup snapshot: %w", snapErr)
		}

		if refName != "" {
			refRow := db.RepoRef{
				RepositoryID: outRepo.ID,
				RefName:      refName,
				SnapshotID:   outSnap.ID,
				Tracked:      true,
				CheckedAt:    &now,
				UpdatedAt:    now,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "repository_id"}, {Name: "ref_name"}},
				DoUpdates: clause.AssignmentColumns([]string{"snapshot_id", "checked_at", "updated_at"}),
			}).Create(&refRow).Error; err != nil {
				return fmt.Errorf("pullthrough: advance ref %q: %w", refName, err)
			}
		}

		storedBytes, err := computeRepoStoredBytesTx(tx, outRepo.ID)
		if err != nil {
			return err
		}
		status := computeRepoStatusTx(tx, outSnap.ID)

		updates := map[string]any{
			"upstream_sha": commitSHA,
			"local_sha":    commitSHA,
			"card_summary": cardSummary,
			"stored_bytes": storedBytes,
			"status":       status,
			"last_error":   "",
		}
		if err := tx.Model(&db.Repository{}).Where("id = ?", outRepo.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("pullthrough: update repository metadata: %w", err)
		}
		outRepo.UpstreamSHA = commitSHA
		outRepo.LocalSHA = commitSHA
		outRepo.CardSummary = cardSummary
		outRepo.StoredBytes = storedBytes
		outRepo.Status = status
		outRepo.LastError = ""

		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &outRepo, &outSnap, nil
}

// ResolveFile resolves a file for GET or HEAD requests, serving local blobs,
// HEAD metadata without pulling bytes, guardrail pass-through streams, or
// coalesced spool-and-tail streaming pull-through downloads.
func (r *Resolver) ResolveFile(ctx context.Context, req ResolveFileRequest) (*ResolvedStream, error) {
	filePath := strings.TrimLeft(strings.TrimSpace(req.Path), "/")
	if filePath == "" {
		return nil, ErrEntryNotFound
	}

	parsedKind, err := upstream.ParseRepoKind(string(req.Kind))
	if err != nil {
		return nil, ErrNotFound
	}

	resolvedRepo, err := r.ResolveRepo(ctx, parsedKind, req.RepoID, req.Revision, req.Principal)
	if err != nil {
		return nil, err
	}

	var entry db.FileEntry
	err = r.db.WithContext(ctx).
		Where("snapshot_id = ? AND path = ?", resolvedRepo.Snapshot.ID, filePath).
		First(&entry).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrEntryNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("pullthrough: lookup file entry %q: %w", filePath, err)
	}

	commitSHA := resolvedRepo.Snapshot.CommitSHA

	// Case 1: Present locally in BlobStore.
	if entry.State == db.FileStatePresent && entry.BlobSHA256 != nil && *entry.BlobSHA256 != "" {
		return r.serveLocalFile(ctx, &entry, commitSHA, req.Range, req.HeadOnly)
	}

	// Case 2: Not present locally + HEAD request -> return 200 metadata without pulling bytes
	// so huggingface_hub never negative-caches the file for this commit SHA.
	if req.HeadOnly {
		totalSize := entry.Size
		rangeStart, rangeEnd, size, partial, err := resolveRequestedRange(req.Range, totalSize)
		if err != nil {
			return nil, err
		}
		return &ResolvedStream{
			Body:           nil,
			File:           &entry,
			CommitSHA:      commitSHA,
			Size:           size,
			TotalSize:      totalSize,
			RangeStart:     rangeStart,
			RangeEnd:       rangeEnd,
			Partial:        partial,
			ETag:           fileETag(&entry),
			ContentType:    detectContentType(entry.Path, ""),
			PresentLocally: false,
		}, nil
	}

	// Case 3: Not present locally + GET request.
	settings, err := r.db.GetRuntimeSettings(ctx, r.vault)
	if err != nil {
		return nil, fmt.Errorf("pullthrough: load settings: %w", err)
	}

	if !resolvedRepo.PullThroughAllowed || r.upstream == nil {
		return nil, &NotPresentLocallyError{
			RepoID:    resolvedRepo.Repo.RepoID,
			CommitSHA: commitSHA,
			File:      &entry,
		}
	}

	if !r.canTriggerPullThrough(req.Principal, settings) {
		return nil, ErrUnauthorized
	}

	// Block anonymous callers from triggering pull-through on gated or private repos.
	if !req.Principal.IsAuthenticated() {
		gated, private := repoAccessFlags(resolvedRepo.Repo, resolvedRepo.Snapshot)
		if gated {
			return nil, ErrGated
		}
		if private {
			return nil, ErrUnauthorized
		}
	}

	// Validate requested byte range before touching upstream.
	if req.Range != nil && entry.Size >= 0 {
		if _, _, _, _, err := resolveRequestedRange(req.Range, entry.Size); err != nil {
			return nil, err
		}
	}

	// Check max-file / max-total guardrails; if exceeded, pass stream through without caching.
	exceeded, reason, err := r.checkGuardrails(ctx, &entry, settings)
	if err != nil {
		return nil, err
	}
	if exceeded {
		return r.streamPassThrough(ctx, parsedKind, resolvedRepo.Repo, &entry, commitSHA, req.Range, reason)
	}

	// Spool-and-tail streaming pull-through via InFlightHub.
	return r.streamSpoolAndTail(ctx, parsedKind, resolvedRepo.Repo, &entry, commitSHA, req.Range, settings)
}

func (r *Resolver) serveLocalFile(
	ctx context.Context,
	entry *db.FileEntry,
	commitSHA string,
	rng *store.ByteRange,
	headOnly bool,
) (*ResolvedStream, error) {
	blobSHA := *entry.BlobSHA256
	blobKey := store.KeyForSHA256(blobSHA)
	blobCT := ""
	totalSize := entry.Size

	var blob db.Blob
	if err := r.db.WithContext(ctx).Where("sha256 = ?", blobSHA).First(&blob).Error; err == nil {
		if blob.StorageKey != "" {
			blobKey = blob.StorageKey
		}
		if blob.Size > 0 || totalSize == 0 {
			totalSize = blob.Size
		}
		blobCT = blob.ContentType
	}

	if headOnly {
		rangeStart, rangeEnd, size, partial, err := resolveRequestedRange(rng, totalSize)
		if err != nil {
			return nil, err
		}
		return &ResolvedStream{
			Body:           nil,
			File:           entry,
			CommitSHA:      commitSHA,
			Size:           size,
			TotalSize:      totalSize,
			RangeStart:     rangeStart,
			RangeEnd:       rangeEnd,
			Partial:        partial,
			ETag:           fileETag(entry),
			ContentType:    detectContentType(entry.Path, blobCT),
			PresentLocally: true,
		}, nil
	}

	rc, meta, err := r.store.Open(ctx, blobKey, rng)
	if err != nil {
		return nil, fmt.Errorf("pullthrough: open local blob %q: %w", blobKey, err)
	}

	if meta.Size >= 0 {
		totalSize = meta.Size
	}
	rangeStart, rangeEnd, size, partial, err := resolveRequestedRange(rng, totalSize)
	if err != nil {
		_ = rc.Close()
		return nil, err
	}

	ct := blobCT
	if ct == "" {
		ct = meta.ContentType
	}

	return &ResolvedStream{
		Body:           rc,
		File:           entry,
		CommitSHA:      commitSHA,
		Size:           size,
		TotalSize:      totalSize,
		RangeStart:     rangeStart,
		RangeEnd:       rangeEnd,
		Partial:        partial,
		ETag:           fileETag(entry),
		ContentType:    detectContentType(entry.Path, ct),
		PresentLocally: true,
	}, nil
}

func (r *Resolver) checkGuardrails(ctx context.Context, entry *db.FileEntry, settings *db.RuntimeSettings) (bool, string, error) {
	if settings.PullThroughMaxFileBytes > 0 && entry.Size > settings.PullThroughMaxFileBytes {
		return true, fmt.Sprintf("file size %d exceeds pull_through_max_file_bytes %d", entry.Size, settings.PullThroughMaxFileBytes), nil
	}
	if settings.PullThroughMaxTotalBytes > 0 {
		var currentTotal int64
		err := r.db.WithContext(ctx).
			Model(&db.Repository{}).
			Where("origin = ?", db.RepoOriginPullThrough).
			Select("COALESCE(SUM(stored_bytes), 0)").
			Scan(&currentTotal).Error
		if err != nil {
			return false, "", fmt.Errorf("pullthrough: sum pull-through stored bytes: %w", err)
		}
		if currentTotal+entry.Size > settings.PullThroughMaxTotalBytes {
			return true, fmt.Sprintf("pull-through storage %d + %d exceeds pull_through_max_total_bytes %d", currentTotal, entry.Size, settings.PullThroughMaxTotalBytes), nil
		}
	}
	return false, "", nil
}

func (r *Resolver) streamPassThrough(
	ctx context.Context,
	kind upstream.RepoKind,
	repo *db.Repository,
	entry *db.FileEntry,
	commitSHA string,
	rng *store.ByteRange,
	reason string,
) (*ResolvedStream, error) {
	r.recordActivity(ctx, db.ActivityLevelWarn, "pullthrough.guardrail_exceeded", repo.RepoID,
		fmt.Sprintf("Streaming %s directly without caching: %s", entry.Path, reason),
		map[string]any{
			"path":       entry.Path,
			"commit_sha": commitSHA,
			"size":       entry.Size,
			"reason":     reason,
		})

	reqStart := int64(-1)
	reqEnd := int64(-1)
	if rng != nil {
		reqStart = rng.Start
		reqEnd = rng.End
		if entry.Size > 0 && (reqEnd < 0 || reqEnd >= entry.Size) {
			reqEnd = entry.Size - 1
		}
	}

	us, err := r.upstream.OpenFile(ctx, kind, repo.RepoID, commitSHA, entry.Path, reqStart, reqEnd)
	if err != nil {
		if errors.Is(err, upstream.ErrNotFound) {
			return nil, ErrEntryNotFound
		}
		return nil, mapUpstreamError(err)
	}

	totalSize := entry.Size
	if us.TotalSize >= 0 {
		totalSize = us.TotalSize
	} else if rng == nil && us.Size >= 0 {
		totalSize = us.Size
	}

	var rangeStart, rangeEnd, size int64
	var partial bool
	if rng != nil && us.StatusCode == 206 {
		partial = true
		rangeStart = reqStart
		if reqEnd >= 0 {
			rangeEnd = reqEnd
			size = rangeEnd - rangeStart + 1
		} else if us.Size >= 0 {
			size = us.Size
			rangeEnd = rangeStart + size - 1
		} else if totalSize > 0 {
			rangeEnd = totalSize - 1
			size = rangeEnd - rangeStart + 1
		}
	} else {
		partial = false
		rangeStart = 0
		if totalSize > 0 {
			rangeEnd = totalSize - 1
		}
		if us.Size >= 0 {
			size = us.Size
		} else {
			size = totalSize
		}
	}

	etag := fileETag(entry)
	if etag == "" {
		etag = strings.Trim(strings.TrimSpace(us.ETag), `"`)
	}

	return &ResolvedStream{
		Body:           us.Body,
		File:           entry,
		CommitSHA:      commitSHA,
		Size:           size,
		TotalSize:      totalSize,
		RangeStart:     rangeStart,
		RangeEnd:       rangeEnd,
		Partial:        partial,
		ETag:           etag,
		ContentType:    detectContentType(entry.Path, us.ContentType),
		PresentLocally: false,
	}, nil
}

func (r *Resolver) streamSpoolAndTail(
	ctx context.Context,
	kind upstream.RepoKind,
	repo *db.Repository,
	entry *db.FileEntry,
	commitSHA string,
	rng *store.ByteRange,
	settings *db.RuntimeSettings,
) (*ResolvedStream, error) {
	startOff := int64(0)
	endOff := int64(-1)
	if rng != nil {
		s, e, _, _, err := resolveRequestedRange(rng, entry.Size)
		if err != nil {
			return nil, err
		}
		startOff = s
		endOff = e
	}

	expectedSHA := ""
	if entry.LFS && isSHA256Hex(entry.OID) {
		expectedSHA = strings.ToLower(entry.OID)
	}

	expectedSize := entry.Size
	if expectedSize == 0 && entry.OID == "" {
		expectedSize = -1
	}

	// Mark entry downloading (best-effort) if not already present.
	_ = r.db.WithContext(ctx).
		Model(&db.FileEntry{}).
		Where("id = ? AND state = ?", entry.ID, db.FileStateRemote).
		Update("state", db.FileStateDownloading).Error

	key := TransferKey(kind, repo.RepoID, commitSHA, entry.Path)
	cfg := TransferConfig{
		OpenStream: func(bgCtx context.Context) (upstream.UpstreamStream, error) {
			return r.upstream.OpenFile(bgCtx, kind, repo.RepoID, commitSHA, entry.Path, -1, -1)
		},
		BlobStore:            r.store,
		ExpectedSize:         expectedSize,
		ExpectedSHA256:       expectedSHA,
		ContinueOnDisconnect: settings.PullThroughContinueOnDisconnect,
		OnComplete: func(bgCtx context.Context, meta store.BlobMeta) error {
			return r.commitPullThroughBlob(bgCtx, repo.ID, repo.RepoID, entry.SnapshotID, entry.ID, entry.Path, commitSHA, meta)
		},
		OnError: func(err error) {
			_ = r.db.WithContext(context.Background()).
				Model(&db.FileEntry{}).
				Where("id = ? AND state = ?", entry.ID, db.FileStateDownloading).
				Update("state", db.FileStateRemote).Error
		},
	}

	rc, tMeta, err := r.hub.OpenOrStart(ctx, key, cfg, startOff, endOff)
	if err != nil {
		if errors.Is(err, upstream.ErrNotFound) {
			return nil, ErrEntryNotFound
		}
		if errors.Is(err, store.ErrInvalidRange) {
			return nil, err
		}
		return nil, mapUpstreamError(err)
	}

	totalSize := entry.Size
	if tMeta.TotalSize >= 0 {
		totalSize = tMeta.TotalSize
	}

	var rangeStart, rangeEnd, size int64
	var partial bool
	if rng != nil {
		s, e, sz, p, err := resolveRequestedRange(rng, totalSize)
		if err != nil {
			_ = rc.Close()
			return nil, err
		}
		rangeStart, rangeEnd, size, partial = s, e, sz, p
	} else {
		rangeStart = 0
		if totalSize > 0 {
			rangeEnd = totalSize - 1
		}
		size = totalSize
		partial = false
	}

	etag := fileETag(entry)
	if etag == "" {
		etag = tMeta.ETag
	}

	return &ResolvedStream{
		Body:           rc,
		File:           entry,
		CommitSHA:      commitSHA,
		Size:           size,
		TotalSize:      totalSize,
		RangeStart:     rangeStart,
		RangeEnd:       rangeEnd,
		Partial:        partial,
		ETag:           etag,
		ContentType:    detectContentType(entry.Path, tMeta.ContentType),
		PresentLocally: false,
	}, nil
}

func (r *Resolver) commitPullThroughBlob(
	ctx context.Context,
	repoDBID uint,
	repoID string,
	snapshotID uint,
	entryID uint,
	filePath string,
	commitSHA string,
	meta store.BlobMeta,
) error {
	ct := detectContentType(filePath, meta.ContentType)

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		blob := db.Blob{
			SHA256:      meta.SHA256,
			StorageKey:  meta.Key,
			Size:        meta.Size,
			ContentType: ct,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "sha256"}},
			DoNothing: true,
		}).Create(&blob).Error; err != nil {
			return fmt.Errorf("pullthrough: upsert blob %s: %w", meta.SHA256, err)
		}

		if err := tx.Model(&db.FileEntry{}).Where("id = ?", entryID).Updates(map[string]any{
			"blob_sha256": meta.SHA256,
			"state":       db.FileStatePresent,
			"size":        meta.Size,
		}).Error; err != nil {
			return fmt.Errorf("pullthrough: update file entry %d: %w", entryID, err)
		}

		var refCount int64
		if err := tx.Model(&db.FileEntry{}).Where("blob_sha256 = ?", meta.SHA256).Count(&refCount).Error; err != nil {
			return fmt.Errorf("pullthrough: count blob refs: %w", err)
		}
		if err := tx.Model(&db.Blob{}).Where("sha256 = ?", meta.SHA256).Update("ref_count", refCount).Error; err != nil {
			return fmt.Errorf("pullthrough: update blob ref_count: %w", err)
		}

		storedBytes, err := computeRepoStoredBytesTx(tx, repoDBID)
		if err != nil {
			return err
		}
		status := computeRepoStatusTx(tx, snapshotID)

		if err := tx.Model(&db.Repository{}).Where("id = ?", repoDBID).Updates(map[string]any{
			"stored_bytes": storedBytes,
			"status":       status,
		}).Error; err != nil {
			return fmt.Errorf("pullthrough: update repo stored_bytes: %w", err)
		}

		return nil
	})
	if err != nil {
		return err
	}

	r.recordActivity(ctx, db.ActivityLevelInfo, "pullthrough.cached", repoID,
		fmt.Sprintf("Cached %s (%d bytes) via pull-through", filePath, meta.Size),
		map[string]any{
			"path":       filePath,
			"commit_sha": commitSHA,
			"sha256":     meta.SHA256,
			"size":       meta.Size,
		})
	return nil
}

// ListRefs returns all local RepoRef records for the given repository.
func (r *Resolver) ListRefs(
	ctx context.Context,
	kind upstream.RepoKind,
	repoID string,
	principal auth.Principal,
) ([]db.RepoRef, error) {
	parsedKind, err := upstream.ParseRepoKind(string(kind))
	if err != nil {
		return nil, ErrNotFound
	}
	repoID = strings.Trim(strings.TrimSpace(repoID), "/")
	if repoID == "" {
		return nil, ErrNotFound
	}

	settings, err := r.db.GetRuntimeSettings(ctx, r.vault)
	if err != nil {
		return nil, fmt.Errorf("pullthrough: load settings: %w", err)
	}
	if !settings.AllowAnonymousHFRead && !principal.IsAuthenticated() {
		return nil, ErrUnauthorized
	}

	var repo db.Repository
	err = r.db.WithContext(ctx).
		Where("kind = ? AND repo_id = ?", string(parsedKind), repoID).
		First(&repo).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("pullthrough: lookup repository: %w", err)
	}

	refs := make([]db.RepoRef, 0)
	if err := r.db.WithContext(ctx).
		Where("repository_id = ?", repo.ID).
		Order("ref_name ASC").
		Find(&refs).Error; err != nil {
		return nil, fmt.Errorf("pullthrough: list refs: %w", err)
	}
	return refs, nil
}

func (r *Resolver) buildResolvedRepo(
	ctx context.Context,
	repo *db.Repository,
	snap *db.Snapshot,
	settings *db.RuntimeSettings,
) (*ResolvedRepo, error) {
	files := make([]db.FileEntry, 0)
	if err := r.db.WithContext(ctx).
		Where("snapshot_id = ?", snap.ID).
		Order("path ASC").
		Find(&files).Error; err != nil {
		return nil, fmt.Errorf("pullthrough: list snapshot files: %w", err)
	}

	return &ResolvedRepo{
		Repo:               repo,
		Snapshot:           snap,
		Files:              files,
		PullThroughAllowed: r.isPullThroughAllowedForRepo(repo, settings),
	}, nil
}

func (r *Resolver) isPullThroughAllowedForRepo(repo *db.Repository, settings *db.RuntimeSettings) bool {
	if !settings.PullThroughEnabled {
		return false
	}
	if !isAllowlisted(repo.RepoID, settings.PullThroughAllowlist) {
		return false
	}
	return repo.Origin == db.RepoOriginPullThrough || repo.AllowPullThroughUnselected
}

func (r *Resolver) canTriggerPullThrough(principal auth.Principal, settings *db.RuntimeSettings) bool {
	return principal.IsAuthenticated() || settings.AllowAnonymousPullThrough
}

func (r *Resolver) classifyFiles(kind upstream.RepoKind, files []upstream.RemoteFile, readme string) classifier.ClassifiedTree {
	inputs := make([]classifier.FileInput, 0, len(files))
	for _, rf := range files {
		if rf.Type == "directory" {
			continue
		}
		inputs = append(inputs, classifier.FileInput{
			Path: rf.Path,
			Size: effectiveRemoteSize(rf),
			OID:  effectiveRemoteOID(rf),
			LFS:  rf.LFS,
		})
	}
	return r.classifier.Classify(string(kind), inputs, readme)
}

func (r *Resolver) computeRepoStatus(ctx context.Context, snapshotID uint) string {
	return computeRepoStatusTx(r.db.WithContext(ctx), snapshotID)
}

func (r *Resolver) recordActivity(ctx context.Context, level, eventType, repoID, message string, meta map[string]any) {
	_ = r.db.LogActivity(ctx, level, eventType, repoID, message, meta)
	if r.events != nil {
		payload := map[string]any{
			"level":      level,
			"event_type": eventType,
			"repo_id":    repoID,
			"message":    message,
			"meta":       meta,
			"created_at": r.now().UTC(),
		}
		r.events.Publish(events.Event{
			Type:    events.EventActivity,
			Payload: payload,
		})
	}
}

func insertFileEntriesTx(
	tx *gorm.DB,
	snapshotID uint,
	remoteFiles []upstream.RemoteFile,
	classified classifier.ClassifiedTree,
	reusable map[string]string,
) error {
	classByPath := make(map[string]classifier.ClassifiedFile, len(classified.Files))
	for _, cf := range classified.Files {
		classByPath[cf.Path] = cf
	}

	entries := make([]db.FileEntry, 0, len(remoteFiles))
	reusedBlobs := make(map[string]struct{})

	for _, rf := range remoteFiles {
		if rf.Type == "directory" {
			continue
		}
		oid := effectiveRemoteOID(rf)
		size := effectiveRemoteSize(rf)
		cf := classByPath[rf.Path]

		entry := db.FileEntry{
			SnapshotID: snapshotID,
			Path:       rf.Path,
			Size:       size,
			OID:        oid,
			LFS:        rf.LFS,
			State:      db.FileStateRemote,
			Category:   string(cf.Category),
			GroupKey:   cf.GroupKey,
			ShardIndex: cf.ShardIndex,
			ShardTotal: cf.ShardTotal,
			Selected:   false,
		}

		if len(reusable) > 0 {
			if blobSHA := matchReusableBlob(reusable, rf.Path, oid, rf.LFS); blobSHA != "" {
				sha := blobSHA
				entry.BlobSHA256 = &sha
				entry.State = db.FileStatePresent
				reusedBlobs[sha] = struct{}{}
			}
		}

		entries = append(entries, entry)
	}

	if len(entries) > 0 {
		if err := tx.CreateInBatches(entries, 100).Error; err != nil {
			return fmt.Errorf("pullthrough: insert file entries: %w", err)
		}
	}

	for sha := range reusedBlobs {
		var refCount int64
		if err := tx.Model(&db.FileEntry{}).Where("blob_sha256 = ?", sha).Count(&refCount).Error; err == nil {
			_ = tx.Model(&db.Blob{}).Where("sha256 = ?", sha).Update("ref_count", refCount).Error
		}
	}

	return nil
}

// collectReusableBlobsTx builds lookup keys mapping existing present blobs on a repo
// by LFS SHA-256 (or path+OID) so new snapshots reuse unchanged blobs with zero copy.
func collectReusableBlobsTx(tx *gorm.DB, repoID uint) (map[string]string, error) {
	var entries []db.FileEntry
	err := tx.Model(&db.FileEntry{}).
		Joins("JOIN snapshots ON snapshots.id = file_entries.snapshot_id").
		Where("snapshots.repository_id = ? AND file_entries.state = ? AND file_entries.blob_sha256 IS NOT NULL AND file_entries.blob_sha256 != ''", repoID, db.FileStatePresent).
		Find(&entries).Error
	if err != nil {
		return nil, fmt.Errorf("pullthrough: collect reusable blobs: %w", err)
	}

	m := make(map[string]string, len(entries)*2)
	for _, e := range entries {
		if e.BlobSHA256 == nil || *e.BlobSHA256 == "" {
			continue
		}
		blobSHA := *e.BlobSHA256
		if e.LFS && isSHA256Hex(e.OID) {
			m["sha:"+strings.ToLower(e.OID)] = blobSHA
		}
		if e.OID != "" {
			m["oid:"+e.Path+"|"+e.OID] = blobSHA
		}
	}
	return m, nil
}

func matchReusableBlob(reusable map[string]string, filePath, oid string, isLFS bool) string {
	if isLFS && isSHA256Hex(oid) {
		if sha, ok := reusable["sha:"+strings.ToLower(oid)]; ok {
			return sha
		}
	}
	if oid != "" {
		if sha, ok := reusable["oid:"+filePath+"|"+oid]; ok {
			return sha
		}
	}
	return ""
}

func computeRepoStoredBytesTx(tx *gorm.DB, repoID uint) (int64, error) {
	var total int64
	err := tx.Raw(`
		SELECT COALESCE(SUM(b.size), 0)
		FROM blobs b
		WHERE b.sha256 IN (
			SELECT DISTINCT fe.blob_sha256
			FROM file_entries fe
			JOIN snapshots s ON s.id = fe.snapshot_id
			WHERE s.repository_id = ? AND fe.state = ? AND fe.blob_sha256 IS NOT NULL
		)
	`, repoID, db.FileStatePresent).Scan(&total).Error
	if err != nil {
		return 0, fmt.Errorf("pullthrough: compute stored bytes: %w", err)
	}
	return total, nil
}

func computeRepoStatusTx(tx *gorm.DB, snapshotID uint) string {
	var total int64
	var present int64
	_ = tx.Model(&db.FileEntry{}).Where("snapshot_id = ?", snapshotID).Count(&total).Error
	_ = tx.Model(&db.FileEntry{}).Where("snapshot_id = ? AND state = ?", snapshotID, db.FileStatePresent).Count(&present).Error
	if total > 0 && present == total {
		return db.RepoStatusSynced
	}
	return db.RepoStatusPartial
}

func effectiveRemoteOID(rf upstream.RemoteFile) string {
	if rf.LFS && strings.TrimSpace(rf.LFSSHA256) != "" {
		return strings.TrimSpace(rf.LFSSHA256)
	}
	return strings.TrimSpace(rf.OID)
}

func effectiveRemoteSize(rf upstream.RemoteFile) int64 {
	if rf.LFS && rf.LFSSize > 0 {
		return rf.LFSSize
	}
	return rf.Size
}

func isAllowlisted(repoID string, patterns []string) bool {
	for _, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if pat == "*" || pat == "**" {
			return true
		}
		if classifier.MatchGlob(pat, repoID) {
			return true
		}
	}
	return false
}

func isCommitSHA(s string) bool {
	if len(s) != 40 {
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

func isSHA256Hex(s string) bool {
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

func mapUpstreamError(err error) error {
	switch {
	case errors.Is(err, upstream.ErrNotFound), errors.Is(err, upstream.ErrUnavailableLegal):
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	case errors.Is(err, upstream.ErrGated):
		return fmt.Errorf("%w: %v", ErrGated, err)
	case errors.Is(err, upstream.ErrUnauthorized):
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	default:
		return err
	}
}

func fileETag(entry *db.FileEntry) string {
	if entry == nil {
		return ""
	}
	if entry.BlobSHA256 != nil && *entry.BlobSHA256 != "" {
		return *entry.BlobSHA256
	}
	return strings.Trim(strings.TrimSpace(entry.OID), `"`)
}

func detectContentType(filePath, fallback string) string {
	if fallback != "" && fallback != "application/octet-stream" {
		return fallback
	}
	ext := strings.ToLower(path.Ext(filePath))
	switch ext {
	case ".json":
		return "application/json"
	case ".md":
		return "text/markdown; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".yaml", ".yml":
		return "text/yaml; charset=utf-8"
	case ".gguf", ".gguf_file", ".safetensors", ".bin", ".parquet", ".onnx":
		return "application/octet-stream"
	}
	if ext != "" {
		if ct := mime.TypeByExtension(ext); ct != "" {
			return ct
		}
	}
	if fallback != "" {
		return fallback
	}
	return "application/octet-stream"
}

func resolveRequestedRange(rng *store.ByteRange, totalSize int64) (start, end, size int64, partial bool, err error) {
	if rng == nil {
		if totalSize <= 0 {
			return 0, 0, totalSize, false, nil
		}
		return 0, totalSize - 1, totalSize, false, nil
	}
	if rng.Start < 0 || totalSize <= 0 || rng.Start >= totalSize {
		return 0, 0, 0, false, store.ErrInvalidRange
	}
	end = rng.End
	if end == -1 {
		end = totalSize - 1
	} else if end < rng.Start {
		return 0, 0, 0, false, store.ErrInvalidRange
	} else if end >= totalSize {
		end = totalSize - 1
	}
	return rng.Start, end, end - rng.Start + 1, true, nil
}

type repoCardSummary struct {
	PipelineTag string   `json:"pipeline_tag,omitempty"`
	License     string   `json:"license,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Gated       bool     `json:"gated"`
	Private     bool     `json:"private"`
	Downloads   int      `json:"downloads"`
	Likes       int      `json:"likes"`
}

func buildCardSummary(info upstream.RemoteRepoInfo) string {
	summary := repoCardSummary{
		PipelineTag: info.PipelineTag,
		Tags:        info.Tags,
		Gated:       info.Gated,
		Private:     info.Private,
		Downloads:   info.Downloads,
		Likes:       info.Likes,
	}
	if info.CardData != nil {
		if lic, ok := info.CardData["license"].(string); ok {
			summary.License = lic
		}
	}
	b, err := json.Marshal(summary)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func repoAccessFlags(repo *db.Repository, snap *db.Snapshot) (gated, private bool) {
	if repo != nil && strings.TrimSpace(repo.CardSummary) != "" {
		var cs repoCardSummary
		if err := json.Unmarshal([]byte(repo.CardSummary), &cs); err == nil {
			if cs.Gated || cs.Private {
				return cs.Gated, cs.Private
			}
		}
	}
	if snap != nil && strings.TrimSpace(snap.RawInfoJSON) != "" {
		var raw struct {
			Gated   any  `json:"gated"`
			Private bool `json:"private"`
		}
		if err := json.Unmarshal([]byte(snap.RawInfoJSON), &raw); err == nil {
			switch v := raw.Gated.(type) {
			case bool:
				gated = v
			case string:
				norm := strings.ToLower(strings.TrimSpace(v))
				gated = norm != "" && norm != "false" && norm != "0" && norm != "none"
			}
			private = raw.Private
		}
	}
	return gated, private
}
