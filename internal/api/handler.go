package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/m41den/deepwell/internal/auth"
	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/config"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/mirror"
	"github.com/m41den/deepwell/internal/scheduler"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

const (
	defaultHeartbeatInterval = 20 * time.Second
	defaultJobsLimit         = 50
	maxJobsLimit             = 500
	defaultSearchLimit       = 24
	maxSearchLimit           = 100
	maxRequestBodyBytes      = 2 * 1024 * 1024
)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Options configures the internal management REST + SSE API Handler.
type Options struct {
	Config            *config.Config
	DB                *db.Database
	Vault             *crypto.Vault
	Store             store.BlobStore
	Upstream          upstream.UpstreamClient
	Classifier        classifier.FileClassifier
	Auth              *auth.Service
	Mirror            *mirror.Service
	Scheduler         *scheduler.Scheduler
	Events            *events.Hub
	HeartbeatInterval time.Duration
}

// Handler serves Deepwell's management REST API (/api/v1/*), SSE stream (/api/v1/events),
// and health endpoint (/healthz).
type Handler struct {
	cfg               *config.Config
	db                *db.Database
	vault             *crypto.Vault
	store             store.BlobStore
	upstream          upstream.UpstreamClient
	classifier        classifier.FileClassifier
	auth              *auth.Service
	mirror            *mirror.Service
	scheduler         *scheduler.Scheduler
	events            *events.Hub
	heartbeatInterval time.Duration
	router            chi.Router
}

// NewHandler constructs a management API Handler with all routes registered.
func NewHandler(opts Options) *Handler {
	clf := opts.Classifier
	if clf == nil {
		clf = classifier.New()
	}
	hb := opts.HeartbeatInterval
	if hb <= 0 {
		hb = defaultHeartbeatInterval
	}

	h := &Handler{
		cfg:               opts.Config,
		db:                opts.DB,
		vault:             opts.Vault,
		store:             opts.Store,
		upstream:          opts.Upstream,
		classifier:        clf,
		auth:              opts.Auth,
		mirror:            opts.Mirror,
		scheduler:         opts.Scheduler,
		events:            opts.Events,
		heartbeatInterval: hb,
	}
	h.router = h.buildRouter()
	return h
}

// ServeHTTP dispatches management API requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.router.ServeHTTP(w, r)
}

func (h *Handler) buildRouter() chi.Router {
	r := chi.NewRouter()

	r.Get("/healthz", h.handleHealthz)

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(h.auth.AttachPrincipal)

		// Public auth endpoints
		r.Route("/auth", func(r chi.Router) {
			r.Get("/status", h.handleAuthStatus)
			r.Post("/setup", h.handleAuthSetup)
			r.Post("/login", h.handleAuthLogin)
			r.Post("/logout", h.handleAuthLogout)
		})

		// Authenticated admin management endpoints
		r.Group(func(r chi.Router) {
			r.Use(h.auth.RequireAdmin)

			r.Get("/dashboard", h.handleDashboard)

			r.Get("/explore/search", h.handleExploreSearch)
			r.Get("/explore/inspect", h.handleExploreInspect)

			r.Get("/repos", h.handleListRepos)
			r.Post("/repos", h.handleCreateRepo)
			r.Get("/repos/{id}", h.handleGetRepo)
			r.Patch("/repos/{id}", h.handlePatchRepo)
			r.Put("/repos/{id}/labels", h.handleSetRepoLabels)
			r.Delete("/repos/{id}", h.handleDeleteRepo)
			r.Post("/repos/{id}/sync", h.handleSyncRepo)
			r.Post("/repos/{id}/approve-advance", h.handleApproveAdvance)
			r.Post("/repos/{id}/snapshots/{snapshot_id}/rollback", h.handleRollbackSnapshot)
			r.Delete("/repos/{id}/snapshots/{snapshot_id}", h.handleDeleteSnapshot)
			r.Post("/repos/{id}/files/pull", h.handlePullFile)

			r.Get("/labels", h.handleListLabels)
			r.Post("/labels", h.handleCreateLabel)
			r.Patch("/labels/{id}", h.handleUpdateLabel)
			r.Delete("/labels/{id}", h.handleDeleteLabel)

			r.Get("/jobs", h.handleListJobs)
			r.Delete("/jobs/recent", h.handleClearRecentJobs)
			r.Post("/jobs/{id}/pause", h.handlePauseJob)
			r.Post("/jobs/{id}/resume", h.handleResumeJob)
			r.Post("/jobs/{id}/cancel", h.handleCancelJob)
			r.Post("/jobs/{id}/retry", h.handleRetryJob)

			r.Get("/activity", h.handleListActivity)

			r.Get("/events", h.handleEventsSSE)

			r.Get("/settings", h.handleGetSettings)
			r.Patch("/settings", h.handlePatchSettings)
			r.Post("/settings/test-upstream", h.handleTestUpstream)

			r.Get("/storage/stats", h.handleStorageStats)
			r.Post("/storage/gc", h.handleStorageGC)

			// Token management strictly forbids dw_ API token auth (self-escalation guard)
			r.Group(func(r chi.Router) {
				r.Use(h.auth.ForbidTokenAuth)
				r.Get("/tokens", h.handleListTokens)
				r.Post("/tokens", h.handleCreateToken)
				r.Delete("/tokens/{id}", h.handleDeleteToken)
			})
		})
	})

	return r
}

// --- Health ---

func (h *Handler) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	dbHealthy := true
	if h.db != nil {
		if sqlDB, err := h.db.SQLDB(); err != nil || sqlDB.PingContext(ctx) != nil {
			dbHealthy = false
		}
	}

	storageHealthy := true
	if h.store != nil {
		if err := h.store.HealthCheck(ctx); err != nil {
			storageHealthy = false
		}
	}

	status := "ok"
	httpStatus := http.StatusOK
	if !dbHealthy || !storageHealthy {
		status = "degraded"
		httpStatus = http.StatusServiceUnavailable
	}

	writeJSON(w, httpStatus, map[string]any{
		"status":          status,
		"db_healthy":      dbHealthy,
		"storage_healthy": storageHealthy,
		"storage_type":    h.storageType(),
	})
}

// --- Auth ---

type authUserDTO struct {
	ID       uint   `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	needsSetup, err := h.auth.NeedsSetup(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to check setup status", "")
		return
	}

	p := auth.FromContext(r.Context())
	resp := map[string]any{
		"needs_setup":   needsSetup,
		"authenticated": p.IsAuthenticated(),
	}
	if p.IsAuthenticated() {
		resp["user"] = authUserDTO{
			ID:       p.UserID,
			Username: p.Username,
			Role:     p.Role,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	user, err := h.auth.BootstrapAdmin(r.Context(), req.Username, req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrSignupClosed) {
			writeError(w, http.StatusForbidden, err.Error(), "SIGNUP_CLOSED")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	// Automatically sign the newly bootstrapped administrator into the Web UI.
	if _, sessionVal, loginErr := h.auth.Login(r.Context(), req.Username, req.Password); loginErr == nil {
		h.auth.SetSessionCookie(w, r, sessionVal)
	}
	_ = h.db.LogActivity(r.Context(), db.ActivityLevelInfo, "auth.setup", "",
		fmt.Sprintf("Administrator account %q created", user.Username), nil)

	writeJSON(w, http.StatusCreated, map[string]any{
		"user": authUserDTO{
			ID:       user.ID,
			Username: user.Username,
			Role:     user.Role,
		},
	})
}

func (h *Handler) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	user, sessionVal, err := h.auth.Login(r.Context(), req.Username, req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, err.Error(), "INVALID_CREDENTIALS")
			return
		}
		writeError(w, http.StatusInternalServerError, "login failed", "")
		return
	}

	h.auth.SetSessionCookie(w, r, sessionVal)
	_ = h.db.LogActivity(r.Context(), db.ActivityLevelInfo, "auth.login", "",
		fmt.Sprintf("User %q logged in", user.Username), nil)

	writeJSON(w, http.StatusOK, map[string]any{
		"user": authUserDTO{
			ID:       user.ID,
			Username: user.Username,
			Role:     user.Role,
		},
	})
}

func (h *Handler) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	h.auth.ClearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// --- Dashboard ---

func (h *Handler) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	stats, err := h.mirror.GetDashboardStats(ctx, h.storageType())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load dashboard stats", "")
		return
	}

	activeJobs := make([]db.SyncJob, 0)
	if err := h.db.WithContext(ctx).
		Preload("Repository").
		Where("status IN ?", []string{db.JobStatusQueued, db.JobStatusRunning, db.JobStatusPaused}).
		Order("created_at DESC, id DESC").
		Find(&activeJobs).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load active jobs", "")
		return
	}

	recentActivity := make([]db.ActivityLog, 0)
	if err := h.db.WithContext(ctx).
		Where("event_type NOT LIKE ? AND event_type NOT IN ?", "auth.%", []string{
			"settings.updated",
			"mirror.sync_started",
			"mirror.job_paused",
			"mirror.job_resumed",
		}).
		Order("created_at DESC, id DESC").
		Limit(30).
		Find(&recentActivity).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load recent activity", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"stats":           stats,
		"active_jobs":     activeJobs,
		"recent_activity": recentActivity,
		"public_url":      h.resolvePublicURL(r),
	})
}

// --- Explore ---

func (h *Handler) handleExploreSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	rawKind := strings.TrimSpace(q.Get("kind"))
	kind := upstream.KindModel
	if rawKind != "" {
		parsed, err := upstream.ParseRepoKind(rawKind)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
		kind = parsed
	}

	queryStr, inferredKind := normalizeExploreQuery(strings.TrimSpace(q.Get("q")))
	if rawKind == "" && inferredKind != "" {
		kind = inferredKind
	}

	limit := defaultSearchLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}

	items, err := h.upstream.Search(ctx, upstream.SearchQuery{
		Query:         queryStr,
		Kind:          kind,
		Filter:        strings.TrimSpace(q.Get("filter")),
		NumParameters: strings.TrimSpace(q.Get("num_parameters")),
		Sort:          strings.TrimSpace(q.Get("sort")),
		Limit:         limit,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if items == nil {
		items = []upstream.RemoteRepo{}
	}

	mirroredIDs := make([]string, 0)
	if err := h.db.WithContext(ctx).
		Model(&db.Repository{}).
		Where("kind = ?", string(kind)).
		Pluck("repo_id", &mirroredIDs).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to query mirrored repositories", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":        items,
		"mirrored_ids": mirroredIDs,
	})
}

func (h *Handler) handleExploreInspect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	rawKind := strings.TrimSpace(q.Get("kind"))
	kind := upstream.KindModel
	if rawKind != "" {
		parsed, err := upstream.ParseRepoKind(rawKind)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
		kind = parsed
	}

	repoID := strings.Trim(strings.TrimSpace(q.Get("repo_id")), "/")
	if repoID == "" {
		writeError(w, http.StatusBadRequest, "repo_id query parameter is required", "")
		return
	}
	revision := strings.TrimSpace(q.Get("revision"))
	if revision == "" {
		revision = "main"
	}

	result, err := h.mirror.InspectUpstream(ctx, kind, repoID, revision)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// --- Repositories ---

func (h *Handler) handleListRepos(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	query := h.db.WithContext(ctx).Preload("Labels").Model(&db.Repository{})
	if kind := strings.TrimSpace(q.Get("kind")); kind != "" {
		if parsed, err := upstream.ParseRepoKind(kind); err == nil {
			query = query.Where("kind = ?", string(parsed))
		} else {
			query = query.Where("kind = ?", kind)
		}
	}
	if status := strings.TrimSpace(q.Get("status")); status != "" {
		query = query.Where("status = ?", status)
	}
	if origin := strings.TrimSpace(q.Get("origin")); origin != "" {
		query = query.Where("origin = ?", origin)
	}
	if labelFilter := strings.TrimSpace(q.Get("label")); labelFilter != "" {
		if lid, err := strconv.ParseUint(labelFilter, 10, 64); err == nil && lid > 0 {
			query = query.Joins("JOIN repository_labels rl ON rl.repository_id = repositories.id").
				Where("rl.label_id = ?", uint(lid))
		} else {
			query = query.Joins("JOIN repository_labels rl ON rl.repository_id = repositories.id").
				Joins("JOIN labels lbl ON lbl.id = rl.label_id").
				Where("LOWER(lbl.name) = ?", strings.ToLower(labelFilter))
		}
	}
	if search := strings.ToLower(strings.TrimSpace(q.Get("q"))); search != "" {
		query = query.Where("LOWER(repo_id) LIKE ?", "%"+search+"%")
	}

	items := make([]db.Repository, 0)
	if err := query.Order("repositories.updated_at DESC, repositories.id DESC").Find(&items).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list repositories", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func (h *Handler) handleCreateRepo(w http.ResponseWriter, r *http.Request) {
	var req mirror.CreateMirrorRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	repo, job, err := h.mirror.CreateOrUpdateMirror(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	if h.scheduler != nil {
		_ = h.scheduler.Reload(r.Context())
	}

	resp := map[string]any{
		"repo": repo,
	}
	if job != nil {
		resp["job"] = job
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (h *Handler) handleGetRepo(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	var repo db.Repository
	if err := h.db.WithContext(ctx).Preload("Labels").First(&repo, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(w, http.StatusNotFound, "repository not found", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load repository", "")
		return
	}

	refs := make([]db.RepoRef, 0)
	if err := h.db.WithContext(ctx).
		Where("repository_id = ?", repo.ID).
		Order("ref_name ASC").
		Find(&refs).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load repository refs", "")
		return
	}

	snapshots := make([]db.Snapshot, 0)
	if err := h.db.WithContext(ctx).
		Where("repository_id = ?", repo.ID).
		Order("created_at DESC, id DESC").
		Find(&snapshots).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load snapshots", "")
		return
	}

	var activeSnap *db.Snapshot
	defaultRev := strings.TrimSpace(repo.DefaultRevision)
	if defaultRev == "" {
		defaultRev = "main"
	}
	var activeSnapID uint
	for _, ref := range refs {
		if ref.RefName == defaultRev {
			activeSnapID = ref.SnapshotID
			break
		}
	}
	if activeSnapID == 0 && len(refs) > 0 {
		activeSnapID = refs[0].SnapshotID
	}
	for i := range snapshots {
		if snapshots[i].ID == activeSnapID {
			activeSnap = &snapshots[i]
			break
		}
	}
	if activeSnap == nil && len(snapshots) > 0 {
		activeSnap = &snapshots[0]
	}

	files := make([]db.FileEntry, 0)
	readme := ""
	if activeSnap != nil {
		readme = activeSnap.ReadmeContent
		if err := h.db.WithContext(ctx).
			Where("snapshot_id = ?", activeSnap.ID).
			Order("path ASC").
			Find(&files).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load snapshot files", "")
			return
		}
	}

	inputs := make([]classifier.FileInput, len(files))
	for i, f := range files {
		inputs[i] = classifier.FileInput{
			Path: f.Path,
			Size: f.Size,
			OID:  f.OID,
			LFS:  f.LFS,
		}
	}
	classified := h.classifier.Classify(repo.Kind, inputs, readme)

	// Omit large raw metadata blobs from the snapshot summary list.
	leanSnapshots := make([]db.Snapshot, len(snapshots))
	for i, s := range snapshots {
		s.RawInfoJSON = ""
		s.ReadmeContent = ""
		leanSnapshots[i] = s
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"repo":       repo,
		"refs":       refs,
		"snapshots":  leanSnapshots,
		"files":      files,
		"classified": classified,
		"readme":     readme,
		"public_url": h.resolvePublicURL(r),
	})
}

type optionalString struct {
	Set   bool
	Value *string
}

func (o *optionalString) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	o.Value = &s
	return nil
}

func (h *Handler) handlePatchRepo(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Selection                  *classifier.SelectionSpec `json:"selection,omitempty"`
		ScheduleCron               optionalString            `json:"schedule_cron"`
		ClearScheduleCron          bool                      `json:"clear_schedule_cron,omitempty"`
		SyncEnabled                *bool                     `json:"sync_enabled,omitempty"`
		AllowPullThroughUnselected *bool                     `json:"allow_pull_through_unselected,omitempty"`
		DetachDeselected           bool                      `json:"detach_deselected,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	req := mirror.UpdateMirrorRequest{
		Selection:                  body.Selection,
		ClearScheduleCron:          body.ClearScheduleCron,
		SyncEnabled:                body.SyncEnabled,
		AllowPullThroughUnselected: body.AllowPullThroughUnselected,
		DetachDeselected:           body.DetachDeselected,
	}
	if body.ScheduleCron.Set {
		if body.ScheduleCron.Value == nil || strings.TrimSpace(*body.ScheduleCron.Value) == "" {
			req.ClearScheduleCron = true
		} else {
			req.ScheduleCron = body.ScheduleCron.Value
		}
	}

	repo, err := h.mirror.UpdateMirrorSettings(r.Context(), id, req)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	if h.scheduler != nil {
		_ = h.scheduler.Reload(r.Context())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"repo": repo,
	})
}

func (h *Handler) handleDeleteRepo(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	deleteBlobs := false
	if raw := strings.TrimSpace(r.URL.Query().Get("delete_blobs")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid delete_blobs query parameter", "")
			return
		}
		deleteBlobs = b
	}

	if err := h.mirror.DeleteRepository(r.Context(), id, deleteBlobs); err != nil {
		writeServiceError(w, err)
		return
	}

	if h.scheduler != nil {
		_ = h.scheduler.Reload(r.Context())
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleSyncRepo(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	var req struct {
		DryRun bool `json:"dry_run"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	if req.DryRun {
		res, err := h.mirror.DryRunSync(r.Context(), id)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"dry_run_result": res,
		})
		return
	}

	job, err := h.mirror.StartSync(r.Context(), id, db.JobTriggerManual)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job": job,
	})
}

func (h *Handler) handleApproveAdvance(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	repo, err := h.mirror.ApproveSoftTakedown(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repo": repo,
	})
}

func (h *Handler) handleRollbackSnapshot(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}
	snapshotID, ok := parseUintParam(w, r, "snapshot_id")
	if !ok {
		return
	}

	repo, err := h.mirror.RollbackSnapshot(r.Context(), id, snapshotID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repo": repo,
	})
}

func (h *Handler) handleDeleteSnapshot(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}
	snapshotID, ok := parseUintParam(w, r, "snapshot_id")
	if !ok {
		return
	}

	if err := h.mirror.DeleteSnapshot(r.Context(), id, snapshotID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handlePullFile(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	job, err := h.mirror.PullSingleFile(r.Context(), id, req.Path)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job": job,
	})
}

// --- Jobs ---

func (h *Handler) handleListJobs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	limit := defaultJobsLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxJobsLimit {
		limit = maxJobsLimit
	}

	query := h.db.WithContext(ctx).Preload("Repository").Model(&db.SyncJob{})
	if status := strings.TrimSpace(q.Get("status")); status != "" {
		query = query.Where("status = ?", status)
	}
	if rawRepoID := strings.TrimSpace(q.Get("repository_id")); rawRepoID != "" {
		if rid, err := strconv.ParseUint(rawRepoID, 10, 64); err == nil && rid > 0 {
			query = query.Where("repository_id = ?", uint(rid))
		}
	}

	items := make([]db.SyncJob, 0)
	if err := query.Order("created_at DESC, id DESC").Limit(limit).Find(&items).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list sync jobs", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func (h *Handler) handleClearRecentJobs(w http.ResponseWriter, r *http.Request) {
	deleted, err := h.mirror.ClearRecentJobs(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": deleted,
	})
}

// --- Labels ---

var allowedLabelColors = map[string]bool{
	"zinc": true, "blue": true, "green": true, "amber": true,
	"red": true, "purple": true, "cyan": true, "pink": true,
}

func normalizeLabelColor(c string) string {
	c = strings.ToLower(strings.TrimSpace(c))
	if allowedLabelColors[c] {
		return c
	}
	return "zinc"
}

func (h *Handler) handleListLabels(w http.ResponseWriter, r *http.Request) {
	labels := make([]db.Label, 0)
	if err := h.db.WithContext(r.Context()).Order("name ASC").Find(&labels).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list labels", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": labels,
	})
}

func (h *Handler) handleCreateLabel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Color       string `json:"color"`
		Description string `json:"description"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 48 {
		writeError(w, http.StatusBadRequest, "label name must be between 1 and 48 characters", "")
		return
	}
	label := db.Label{
		Name:        name,
		Color:       normalizeLabelColor(req.Color),
		Description: strings.TrimSpace(req.Description),
	}
	if err := h.db.WithContext(r.Context()).Create(&label).Error; err != nil {
		writeError(w, http.StatusConflict, "label already exists or could not be created", "")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"label": label})
}

func (h *Handler) handleUpdateLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}
	var label db.Label
	if err := h.db.WithContext(r.Context()).First(&label, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(w, http.StatusNotFound, "label not found", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load label", "")
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Color       *string `json:"color"`
		Description *string `json:"description"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len(name) > 48 {
			writeError(w, http.StatusBadRequest, "label name must be between 1 and 48 characters", "")
			return
		}
		label.Name = name
	}
	if req.Color != nil {
		label.Color = normalizeLabelColor(*req.Color)
	}
	if req.Description != nil {
		label.Description = strings.TrimSpace(*req.Description)
	}
	if err := h.db.WithContext(r.Context()).Save(&label).Error; err != nil {
		writeError(w, http.StatusConflict, "failed to update label", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"label": label})
}

func (h *Handler) handleDeleteLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	if err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM repository_labels WHERE label_id = ?", id).Error; err != nil {
			return err
		}
		res := tx.Delete(&db.Label{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	}); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(w, http.StatusNotFound, "label not found", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete label", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleSetRepoLabels(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		LabelIDs []uint `json:"label_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	ctx := r.Context()
	var repo db.Repository
	if err := h.db.WithContext(ctx).First(&repo, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(w, http.StatusNotFound, "repository not found", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load repository", "")
		return
	}

	labels := make([]db.Label, 0)
	if len(req.LabelIDs) > 0 {
		if err := h.db.WithContext(ctx).Where("id IN ?", req.LabelIDs).Find(&labels).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load labels", "")
			return
		}
	}
	if err := h.db.WithContext(ctx).Model(&repo).Association("Labels").Replace(labels); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update repository labels", "")
		return
	}
	if err := h.db.WithContext(ctx).Preload("Labels").First(&repo, id).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to reload repository", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo})
}

func (h *Handler) handlePauseJob(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	job, err := h.mirror.PauseJob(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job": job,
	})
}

func (h *Handler) handleResumeJob(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	job, err := h.mirror.ResumeJob(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job": job,
	})
}

func (h *Handler) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	job, err := h.mirror.CancelJob(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job": job,
	})
}

func (h *Handler) handleRetryJob(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	job, err := h.mirror.RetryJob(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job": job,
	})
}

// --- Activity Log ---

func (h *Handler) handleListActivity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	limit := 100
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxJobsLimit {
		limit = maxJobsLimit
	}

	// Exclude interactive HTTP/auth actions and noisy job pause/resume/start toggles
	// so the Activity Log focuses strictly on meaningful mirroring, scanning, pulling,
	// proxying, scheduling, and storage operations.
	query := h.db.WithContext(ctx).Model(&db.ActivityLog{}).
		Where("event_type NOT LIKE ? AND event_type NOT IN ?", "auth.%", []string{
			"settings.updated",
			"mirror.sync_started",
			"mirror.job_paused",
			"mirror.job_resumed",
		})

	if cat := strings.ToLower(strings.TrimSpace(q.Get("category"))); cat != "" && cat != "all" {
		switch cat {
		case "mirror", "pullthrough", "storage", "scheduler":
			query = query.Where("event_type LIKE ?", cat+".%")
		}
	}

	if level := strings.ToLower(strings.TrimSpace(q.Get("level"))); level != "" && level != "all" {
		query = query.Where("level = ?", level)
	}

	if search := strings.ToLower(strings.TrimSpace(q.Get("q"))); search != "" {
		like := "%" + search + "%"
		query = query.Where(
			"LOWER(repo_id) LIKE ? OR LOWER(message) LIKE ? OR LOWER(event_type) LIKE ?",
			like, like, like,
		)
	}

	items := make([]db.ActivityLog, 0)
	if err := query.Order("created_at DESC, id DESC").Limit(limit).Find(&items).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load activity log", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

// --- SSE Events ---

func (h *Handler) handleEventsSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported", "")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	if h.events == nil {
		<-r.Context().Done()
		return
	}

	ch, unsubscribe := h.events.Subscribe()
	defer unsubscribe()

	ticker := time.NewTicker(h.heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			data, err := json.Marshal(ev.Payload)
			if err != nil {
				continue
			}
			evType := ev.Type
			if evType == "" {
				evType = "message"
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evType, data); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// --- Settings ---

type settingsResponse struct {
	UpstreamURL                     string   `json:"upstream_url"`
	HasHFToken                      bool     `json:"has_hf_token"`
	HFTokenPreview                  string   `json:"hf_token_preview"`
	PullThroughEnabled              bool     `json:"pull_through_enabled"`
	PullThroughAllowlist            []string `json:"pull_through_allowlist"`
	PullThroughContinueOnDisconnect bool     `json:"pull_through_continue_on_disconnect"`
	PullThroughMetadataTTLSeconds   int      `json:"pull_through_metadata_ttl_seconds"`
	PullThroughMaxFileBytes         int64    `json:"pull_through_max_file_bytes"`
	PullThroughMaxTotalBytes        int64    `json:"pull_through_max_total_bytes"`
	AllowAnonymousHFRead            bool     `json:"allow_anonymous_hf_read"`
	AllowAnonymousPullThrough       bool     `json:"allow_anonymous_pull_through"`
	DefaultSyncSchedule             string   `json:"default_sync_schedule"`
	GlobalSyncPolicy                string   `json:"global_sync_policy"`
	MaxConcurrentDownloads          int      `json:"max_concurrent_downloads"`
	MaxConcurrentJobs               int      `json:"max_concurrent_jobs"`
	MaxParallelThreads              int      `json:"max_parallel_threads"`
	DownloadSpeedLimitMBPS          float64  `json:"download_speed_limit_mbps"`
	StorageType                     string   `json:"storage_type"`
	StorageHealthy                  bool     `json:"storage_healthy"`
	PublicURL                       string   `json:"public_url"`
}

func (h *Handler) buildSettingsResponse(ctx context.Context, r *http.Request, s *db.RuntimeSettings) settingsResponse {
	storageHealthy := true
	if h.store != nil {
		storageHealthy = h.store.HealthCheck(ctx) == nil
	}
	allowlist := s.PullThroughAllowlist
	if allowlist == nil {
		allowlist = []string{}
	}
	return settingsResponse{
		UpstreamURL:                     s.UpstreamURL,
		HasHFToken:                      s.HasHFToken,
		HFTokenPreview:                  s.HFTokenPreview,
		PullThroughEnabled:              s.PullThroughEnabled,
		PullThroughAllowlist:            allowlist,
		PullThroughContinueOnDisconnect: s.PullThroughContinueOnDisconnect,
		PullThroughMetadataTTLSeconds:   s.PullThroughMetadataTTLSeconds,
		PullThroughMaxFileBytes:         s.PullThroughMaxFileBytes,
		PullThroughMaxTotalBytes:        s.PullThroughMaxTotalBytes,
		AllowAnonymousHFRead:            s.AllowAnonymousHFRead,
		AllowAnonymousPullThrough:       s.AllowAnonymousPullThrough,
		DefaultSyncSchedule:             s.DefaultSyncSchedule,
		GlobalSyncPolicy:                s.GlobalSyncPolicy,
		MaxConcurrentDownloads:          s.MaxConcurrentDownloads,
		MaxConcurrentJobs:               s.MaxConcurrentJobs,
		MaxParallelThreads:              s.MaxParallelThreads,
		DownloadSpeedLimitMBPS:          s.DownloadSpeedLimitMBPS,
		StorageType:                     h.storageType(),
		StorageHealthy:                  storageHealthy,
		PublicURL:                       h.resolvePublicURL(r),
	}
}

func (h *Handler) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := h.db.GetRuntimeSettings(ctx, h.vault)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load settings", "")
		return
	}
	writeJSON(w, http.StatusOK, h.buildSettingsResponse(ctx, r, s))
}

func (h *Handler) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var update db.RuntimeSettingsUpdate
	if err := decodeJSON(r, &update); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	if update.DefaultSyncSchedule != nil {
		trimmed := strings.TrimSpace(*update.DefaultSyncSchedule)
		if trimmed != "" {
			if _, err := cronParser.Parse(trimmed); err != nil {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid default_sync_schedule %q: %v", trimmed, err), "")
				return
			}
		}
	}

	updated, err := h.db.SaveRuntimeSettings(ctx, h.vault, update)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	if h.mirror != nil {
		h.mirror.ApplyRuntimeSettings(updated)
	}
	if h.scheduler != nil {
		_ = h.scheduler.Reload(ctx)
	}
	_ = h.db.LogActivity(ctx, db.ActivityLevelInfo, "settings.updated", "", "Runtime settings updated", nil)

	writeJSON(w, http.StatusOK, h.buildSettingsResponse(ctx, r, updated))
}

func (h *Handler) handleTestUpstream(w http.ResponseWriter, r *http.Request) {
	username, err := h.upstream.TestConnection(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	resp := map[string]any{
		"ok": true,
	}
	if username != "" {
		resp["user"] = username
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- API Tokens ---

func (h *Handler) handleListTokens(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	tokens, err := h.auth.ListTokens(r.Context(), p.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list API tokens", "")
		return
	}
	if tokens == nil {
		tokens = []db.APIToken{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": tokens,
	})
}

func (h *Handler) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())

	var req struct {
		Name          string `json:"name"`
		Scope         string `json:"scope"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	if strings.TrimSpace(req.Scope) == "" {
		req.Scope = db.TokenScopeRead
	}

	rawToken, record, err := h.auth.CreateToken(r.Context(), p.UserID, req.Name, req.Scope, req.ExpiresInDays)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	_ = h.db.LogActivity(r.Context(), db.ActivityLevelInfo, "auth.token_created", "",
		fmt.Sprintf("Created API token %q (scope: %s)", record.Name, record.Scope),
		map[string]any{"token_id": record.ID, "scope": record.Scope})

	writeJSON(w, http.StatusCreated, map[string]any{
		"token": rawToken,
		"item":  record,
	})
}

func (h *Handler) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUintParam(w, r, "id")
	if !ok {
		return
	}

	if err := h.auth.RevokeToken(r.Context(), id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(w, http.StatusNotFound, "API token not found", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to revoke API token", "")
		return
	}

	_ = h.db.LogActivity(r.Context(), db.ActivityLevelInfo, "auth.token_revoked", "",
		fmt.Sprintf("Revoked API token #%d", id), map[string]any{"token_id": id})

	w.WriteHeader(http.StatusNoContent)
}

// --- Storage ---

func (h *Handler) handleStorageStats(w http.ResponseWriter, r *http.Request) {
	breakdown, err := h.mirror.GetStorageBreakdown(r.Context(), h.storageType())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load storage stats", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"storage":    breakdown,
		"public_url": h.resolvePublicURL(r),
	})
}

func (h *Handler) handleStorageGC(w http.ResponseWriter, r *http.Request) {
	res, err := h.mirror.RunGC(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Helpers ---

func (h *Handler) storageType() string {
	if h.cfg != nil && h.cfg.Storage.Type != "" {
		return h.cfg.Storage.Type
	}
	return config.StorageTypeLocal
}

func (h *Handler) resolvePublicURL(r *http.Request) string {
	if h.cfg != nil && strings.TrimSpace(h.cfg.Server.PublicURL) != "" {
		return strings.TrimRight(strings.TrimSpace(h.cfg.Server.PublicURL), "/")
	}
	if r == nil {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		if idx := strings.IndexByte(proto, ','); idx >= 0 {
			proto = strings.TrimSpace(proto[:idx])
		}
		if strings.EqualFold(proto, "https") {
			scheme = "https"
		}
	}
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

func normalizeExploreQuery(q string) (string, upstream.RepoKind) {
	if !strings.HasPrefix(q, "http://") && !strings.HasPrefix(q, "https://") {
		return q, ""
	}
	u, err := url.Parse(q)
	if err != nil {
		return q, ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 3 && parts[0] == "datasets" {
		return parts[1] + "/" + parts[2], upstream.KindDataset
	}
	if len(parts) >= 2 && parts[0] != "datasets" && parts[0] != "spaces" {
		return parts[0] + "/" + parts[1], upstream.KindModel
	}
	return q, ""
}

func parseUintParam(w http.ResponseWriter, r *http.Request, name string) (uint, bool) {
	raw := strings.TrimSpace(chi.URLParam(r, name))
	val, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || val == 0 {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid %s parameter", name), "")
		return 0, false
	}
	return uint(val), true
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes))
	if err != nil {
		return errors.New("failed to read request body")
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return errors.New("request body is empty")
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}
	return nil
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes))
	if err != nil {
		return errors.New("failed to read request body")
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}
	return nil
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mirror.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, err.Error(), "INVALID_REQUEST")
	case errors.Is(err, mirror.ErrRepoNotFound),
		errors.Is(err, mirror.ErrSnapshotNotFound),
		errors.Is(err, mirror.ErrJobNotFound),
		errors.Is(err, mirror.ErrFileNotFound),
		errors.Is(err, upstream.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error(), "NOT_FOUND")
	case errors.Is(err, mirror.ErrSyncInProgress):
		writeError(w, http.StatusConflict, err.Error(), "SYNC_IN_PROGRESS")
	case errors.Is(err, mirror.ErrActiveSnapshot):
		writeError(w, http.StatusConflict, err.Error(), "ACTIVE_SNAPSHOT")
	case errors.Is(err, mirror.ErrNoPendingSnapshot):
		writeError(w, http.StatusConflict, err.Error(), "NO_PENDING_SNAPSHOT")
	case errors.Is(err, upstream.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, err.Error(), "UPSTREAM_UNAUTHORIZED")
	case errors.Is(err, upstream.ErrGated):
		writeError(w, http.StatusForbidden, err.Error(), "UPSTREAM_GATED")
	case errors.Is(err, upstream.ErrUnavailableLegal):
		writeError(w, http.StatusUnavailableForLegalReasons, err.Error(), "UPSTREAM_LEGAL")
	case errors.Is(err, upstream.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, err.Error(), "UPSTREAM_RATE_LIMITED")
	default:
		writeError(w, http.StatusBadGateway, err.Error(), "")
	}
}

func writeError(w http.ResponseWriter, status int, msg, code string) {
	body := map[string]string{"error": msg}
	if code != "" {
		body["code"] = code
	}
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
