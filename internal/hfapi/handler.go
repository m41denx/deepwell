package hfapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/m41den/deepwell/internal/auth"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/pullthrough"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
	"gopkg.in/yaml.v3"
)

const (
	// hfTimeFormat is the exact UTC timestamp format expected by huggingface_hub (always Z, never +00:00).
	hfTimeFormat = "2006-01-02T15:04:05.000Z"

	// invalidCredentialsMessage matches huggingface_hub's exact expected error text.
	invalidCredentialsMessage = "Invalid credentials in Authorization header"

	// maxLinkedSizeBytes is the 50 GB threshold above which X-Linked-Size is omitted
	// to satisfy huggingface_hub's MAX_HTTP_DOWNLOAD_SIZE safety check.
	maxLinkedSizeBytes int64 = 50_000_000_000

	defaultListLimit = 100
	maxListLimit     = 1000
	maxPathsInfoBody = 4 * 1024 * 1024
)

// Options configures a Hugging Face Hub API Handler.
type Options struct {
	DB       *db.Database
	Vault    *crypto.Vault
	Auth     *auth.Service
	Resolver pullthrough.ArtifactResolver
}

// Handler serves the Hugging Face Hub compatible HTTP API (`HF_ENDPOINT`).
type Handler struct {
	db       *db.Database
	vault    *crypto.Vault
	auth     *auth.Service
	resolver pullthrough.ArtifactResolver
}

// NewHandler creates a Hugging Face Hub HTTP API handler.
func NewHandler(opts Options) *Handler {
	return &Handler{
		db:       opts.DB,
		vault:    opts.Vault,
		auth:     opts.Auth,
		resolver: opts.Resolver,
	}
}

// IsHFPath reports whether escapedPath should be dispatched to the Hugging Face Hub API handler.
func IsHFPath(escapedPath string) bool {
	if escapedPath == "/api/whoami-v2" ||
		escapedPath == "/api/models" || strings.HasPrefix(escapedPath, "/api/models/") ||
		escapedPath == "/api/datasets" || strings.HasPrefix(escapedPath, "/api/datasets/") {
		return true
	}
	if strings.Contains(escapedPath, "/resolve/") || strings.Contains(escapedPath, "/raw/") {
		return true
	}
	return false
}

// ServeHTTP authenticates the request and dispatches using escaped-path segment routing
// so percent-encoded revisions like refs%2Fconvert%2Fparquet remain intact.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.auth != nil {
		principal, err := h.auth.AuthenticateRequest(r)
		if err != nil {
			if errors.Is(err, auth.ErrUnauthorized) {
				writeHFError(w, http.StatusUnauthorized, "InvalidCredentials", invalidCredentialsMessage, "")
				return
			}
			writeHFError(w, http.StatusInternalServerError, "InternalError", "Internal authentication error", "")
			return
		}
		r = r.WithContext(auth.WithPrincipal(r.Context(), principal))
	}

	segs, err := splitEscapedPath(r.URL.EscapedPath())
	if err != nil {
		writeHFError(w, http.StatusBadRequest, "BadRequest", "Invalid URL path encoding", "")
		return
	}
	if len(segs) == 0 {
		writeHFError(w, http.StatusNotFound, "RepoNotFound", "Not found", "")
		return
	}

	if segs[0] == "api" {
		h.routeAPI(w, r, segs[1:])
		return
	}

	h.routeResolveOrRaw(w, r, segs)
}

func (h *Handler) routeAPI(w http.ResponseWriter, r *http.Request, segs []string) {
	if len(segs) == 0 {
		writeHFError(w, http.StatusNotFound, "EntryNotFound", "Not found", "")
		return
	}

	if segs[0] == "whoami-v2" && len(segs) == 1 {
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, "GET")
			return
		}
		h.handleWhoami(w, r)
		return
	}

	var kind upstream.RepoKind
	switch segs[0] {
	case "models":
		kind = upstream.KindModel
	case "datasets":
		kind = upstream.KindDataset
	default:
		writeHFError(w, http.StatusNotFound, "EntryNotFound", "Endpoint not found", "")
		return
	}

	rest := segs[1:]
	if len(rest) == 0 {
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, "GET")
			return
		}
		h.handleListRepos(w, r, kind)
		return
	}

	repoID, action, after, ok := parseAPIRepoRoute(rest)
	if !ok {
		writeHFError(w, http.StatusNotFound, "RepoNotFound", "Repository path not found", "")
		return
	}

	switch action {
	case "":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, "GET")
			return
		}
		h.handleRepoInfo(w, r, kind, repoID, "")

	case "revision":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, "GET")
			return
		}
		rev, _, ok := parseRevisionAndSubpath(after, false)
		if !ok || rev == "" {
			writeHFError(w, http.StatusNotFound, "RevisionNotFound", "Revision not specified", "")
			return
		}
		h.handleRepoInfo(w, r, kind, repoID, rev)

	case "tree":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, "GET")
			return
		}
		rev, subpath, ok := parseRevisionAndSubpath(after, true)
		if !ok || rev == "" {
			writeHFError(w, http.StatusNotFound, "RevisionNotFound", "Revision not specified", "")
			return
		}
		h.handleTree(w, r, kind, repoID, rev, subpath)

	case "paths-info":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, "POST")
			return
		}
		rev, _, ok := parseRevisionAndSubpath(after, false)
		if !ok || rev == "" {
			writeHFError(w, http.StatusNotFound, "RevisionNotFound", "Revision not specified", "")
			return
		}
		h.handlePathsInfo(w, r, kind, repoID, rev)

	case "refs":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, "GET")
			return
		}
		if len(after) > 0 {
			writeHFError(w, http.StatusNotFound, "EntryNotFound", "Invalid refs path", "")
			return
		}
		h.handleRefs(w, r, kind, repoID)

	case "xet-read-token":
		// Explicitly reject Xet token requests so huggingface_hub uses plain resumable HTTPS.
		writeHFError(w, http.StatusNotFound, "EntryNotFound", "Xet storage is not enabled on this server", "")

	default:
		writeHFError(w, http.StatusNotFound, "EntryNotFound", "Endpoint not found", "")
	}
}

func (h *Handler) routeResolveOrRaw(w http.ResponseWriter, r *http.Request, segs []string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeMethodNotAllowed(w, "GET, HEAD")
		return
	}

	kind := upstream.KindModel
	rest := segs
	if len(segs) > 0 {
		switch segs[0] {
		case "datasets":
			kind = upstream.KindDataset
			rest = segs[1:]
		case "models":
			kind = upstream.KindModel
			rest = segs[1:]
		}
	}

	var repoID string
	var after []string

	switch {
	case len(rest) >= 4 && (rest[2] == "resolve" || rest[2] == "raw"):
		repoID = rest[0] + "/" + rest[1]
		after = rest[3:]
	case len(rest) >= 3 && (rest[1] == "resolve" || rest[1] == "raw"):
		repoID = rest[0]
		after = rest[2:]
	default:
		writeHFError(w, http.StatusNotFound, "EntryNotFound", "Not found", "")
		return
	}

	rev, filePath, ok := parseRevisionAndSubpath(after, true)
	if !ok || rev == "" || filePath == "" {
		writeHFError(w, http.StatusNotFound, "EntryNotFound", "File path not found", "")
		return
	}

	h.handleResolveFile(w, r, kind, repoID, rev, filePath)
}

func (h *Handler) handleWhoami(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !p.IsAuthenticated() {
		writeHFError(w, http.StatusUnauthorized, "InvalidCredentials", invalidCredentialsMessage, "")
		return
	}

	tokenRole := "write"
	displayName := "session"
	if p.ViaToken {
		if p.TokenName != "" {
			displayName = p.TokenName
		} else {
			displayName = "api_token"
		}
		if p.TokenScope == db.TokenScopeRead {
			tokenRole = "read"
		}
	}

	resp := map[string]any{
		"type":     "user",
		"id":       strconv.FormatUint(uint64(p.UserID), 10),
		"name":     p.Username,
		"fullname": p.Username,
		"isPro":    false,
		"orgs":     []any{},
		"auth": map[string]any{
			"type": "access_token",
			"accessToken": map[string]any{
				"displayName": displayName,
				"role":        tokenRole,
			},
		},
	}

	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleListRepos(w http.ResponseWriter, r *http.Request, kind upstream.RepoKind) {
	ctx := r.Context()
	p := auth.FromContext(ctx)

	if h.db != nil {
		settings, err := h.db.GetRuntimeSettings(ctx, h.vault)
		if err != nil {
			writeHFError(w, http.StatusInternalServerError, "InternalError", "Failed to load settings", "")
			return
		}
		if !settings.AllowAnonymousHFRead && !p.IsAuthenticated() {
			writeHFError(w, http.StatusUnauthorized, "InvalidCredentials", invalidCredentialsMessage, "")
			return
		}
	}

	q := r.URL.Query()
	search := strings.ToLower(strings.TrimSpace(q.Get("search")))
	filter := strings.ToLower(strings.TrimSpace(q.Get("filter")))
	limit := defaultListLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}

	query := h.db.WithContext(ctx).Model(&db.Repository{}).Where("kind = ?", string(kind))
	if search != "" {
		pattern := "%" + search + "%"
		query = query.Where("LOWER(repo_id) LIKE ? OR LOWER(card_summary) LIKE ?", pattern, pattern)
	}
	if filter != "" {
		pattern := "%" + filter + "%"
		query = query.Where("LOWER(card_summary) LIKE ?", pattern)
	}

	var repos []db.Repository
	if err := query.Order("updated_at DESC, id DESC").Limit(limit).Find(&repos).Error; err != nil {
		writeHFError(w, http.StatusInternalServerError, "InternalError", "Failed to list repositories", "")
		return
	}

	items := make([]map[string]any, 0, len(repos))
	for _, repo := range repos {
		items = append(items, buildListRepoItem(repo))
	}

	writeJSON(w, http.StatusOK, items)
}

func (h *Handler) handleRepoInfo(w http.ResponseWriter, r *http.Request, kind upstream.RepoKind, repoID, rev string) {
	ctx := r.Context()
	p := auth.FromContext(ctx)

	resolved, err := h.resolver.ResolveRepo(ctx, kind, repoID, rev, p)
	if err != nil {
		writeResolverError(w, err)
		return
	}

	visible := filterVisibleFiles(resolved.Files, resolved.PullThroughAllowed)
	payload := buildRepoInfoPayload(resolved, visible)

	if resolved.Snapshot != nil && resolved.Snapshot.CommitSHA != "" {
		w.Header().Set("X-Repo-Commit", resolved.Snapshot.CommitSHA)
	}
	writeJSON(w, http.StatusOK, payload)
}

func (h *Handler) handleTree(w http.ResponseWriter, r *http.Request, kind upstream.RepoKind, repoID, rev, subpath string) {
	ctx := r.Context()
	p := auth.FromContext(ctx)

	resolved, err := h.resolver.ResolveRepo(ctx, kind, repoID, rev, p)
	if err != nil {
		writeResolverError(w, err)
		return
	}

	visible := filterVisibleFiles(resolved.Files, resolved.PullThroughAllowed)
	recursive := isTruthyParam(r.URL.Query().Get("recursive"))
	cleanSub := strings.Trim(subpath, "/")

	entries := make([]hfTreeEntry, 0)
	dirs := make(map[string]struct{})
	matchedAny := false

	for _, f := range visible {
		rel := f.Path
		if cleanSub != "" {
			prefix := cleanSub + "/"
			if !strings.HasPrefix(f.Path, prefix) {
				continue
			}
			rel = strings.TrimPrefix(f.Path, prefix)
		}
		matchedAny = true

		if recursive {
			entries = append(entries, buildTreeFileEntry(f))
			continue
		}

		if idx := strings.IndexByte(rel, '/'); idx >= 0 {
			dirSeg := rel[:idx]
			dirPath := dirSeg
			if cleanSub != "" {
				dirPath = cleanSub + "/" + dirSeg
			}
			if _, seen := dirs[dirPath]; !seen {
				dirs[dirPath] = struct{}{}
				entries = append(entries, hfTreeEntry{
					Type: "directory",
					OID:  "",
					Size: 0,
					Path: dirPath,
				})
			}
			continue
		}

		entries = append(entries, buildTreeFileEntry(f))
	}

	if cleanSub != "" && !matchedAny {
		commitSHA := ""
		if resolved.Snapshot != nil {
			commitSHA = resolved.Snapshot.CommitSHA
		}
		writeHFError(w, http.StatusNotFound, "EntryNotFound", fmt.Sprintf("Path %q not found", cleanSub), commitSHA)
		return
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})

	if resolved.Snapshot != nil && resolved.Snapshot.CommitSHA != "" {
		w.Header().Set("X-Repo-Commit", resolved.Snapshot.CommitSHA)
	}
	writeJSON(w, http.StatusOK, entries)
}

func (h *Handler) handlePathsInfo(w http.ResponseWriter, r *http.Request, kind upstream.RepoKind, repoID, rev string) {
	ctx := r.Context()
	p := auth.FromContext(ctx)

	requestedPaths, err := parsePathsInfoBody(r)
	if err != nil {
		writeHFError(w, http.StatusBadRequest, "BadRequest", err.Error(), "")
		return
	}

	resolved, err := h.resolver.ResolveRepo(ctx, kind, repoID, rev, p)
	if err != nil {
		writeResolverError(w, err)
		return
	}

	visible := filterVisibleFiles(resolved.Files, resolved.PullThroughAllowed)
	byPath := make(map[string]db.FileEntry, len(visible))
	dirSet := make(map[string]struct{})
	for _, f := range visible {
		byPath[f.Path] = f
		dir := path.Dir(f.Path)
		for dir != "." && dir != "/" && dir != "" {
			dirSet[dir] = struct{}{}
			next := path.Dir(dir)
			if next == dir {
				break
			}
			dir = next
		}
	}

	out := make([]hfTreeEntry, 0, len(requestedPaths))
	seen := make(map[string]struct{}, len(requestedPaths))
	for _, rawPath := range requestedPaths {
		clean := strings.Trim(strings.TrimSpace(rawPath), "/")
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}

		if f, ok := byPath[clean]; ok {
			out = append(out, buildTreeFileEntry(f))
		} else if _, isDir := dirSet[clean]; isDir {
			out = append(out, hfTreeEntry{
				Type: "directory",
				Path: clean,
				Size: 0,
			})
		}
	}

	if resolved.Snapshot != nil && resolved.Snapshot.CommitSHA != "" {
		w.Header().Set("X-Repo-Commit", resolved.Snapshot.CommitSHA)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) handleRefs(w http.ResponseWriter, r *http.Request, kind upstream.RepoKind, repoID string) {
	ctx := r.Context()
	p := auth.FromContext(ctx)

	refs, err := h.resolver.ListRefs(ctx, kind, repoID, p)
	if err != nil {
		writeResolverError(w, err)
		return
	}

	snapIDs := make([]uint, 0, len(refs))
	for _, ref := range refs {
		if ref.SnapshotID != 0 {
			snapIDs = append(snapIDs, ref.SnapshotID)
		}
	}

	shaBySnap := make(map[uint]string, len(snapIDs))
	if len(snapIDs) > 0 && h.db != nil {
		var snaps []db.Snapshot
		if err := h.db.WithContext(ctx).Select("id", "commit_sha").Where("id IN ?", snapIDs).Find(&snaps).Error; err == nil {
			for _, s := range snaps {
				shaBySnap[s.ID] = s.CommitSHA
			}
		}
	}

	resp := hfRefsResponse{
		Branches: make([]hfRefItem, 0),
		Tags:     make([]hfRefItem, 0),
		Converts: make([]hfRefItem, 0),
	}

	for _, ref := range refs {
		sha := shaBySnap[ref.SnapshotID]
		switch {
		case strings.HasPrefix(ref.RefName, "refs/convert/"):
			resp.Converts = append(resp.Converts, hfRefItem{
				Name:         strings.TrimPrefix(ref.RefName, "refs/convert/"),
				Ref:          ref.RefName,
				TargetCommit: sha,
			})
		case strings.HasPrefix(ref.RefName, "refs/tags/"):
			resp.Tags = append(resp.Tags, hfRefItem{
				Name:         strings.TrimPrefix(ref.RefName, "refs/tags/"),
				Ref:          ref.RefName,
				TargetCommit: sha,
			})
		case strings.HasPrefix(ref.RefName, "refs/heads/"):
			resp.Branches = append(resp.Branches, hfRefItem{
				Name:         strings.TrimPrefix(ref.RefName, "refs/heads/"),
				Ref:          ref.RefName,
				TargetCommit: sha,
			})
		default:
			resp.Branches = append(resp.Branches, hfRefItem{
				Name:         ref.RefName,
				Ref:          "refs/heads/" + ref.RefName,
				TargetCommit: sha,
			})
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleResolveFile(w http.ResponseWriter, r *http.Request, kind upstream.RepoKind, repoID, rev, filePath string) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	headOnly := r.Method == http.MethodHead

	rng, knownTotal, rangeErr := h.parseRequestRange(ctx, r.Header.Get("Range"), kind, repoID, rev, filePath, p)
	if rangeErr != nil {
		if errors.Is(rangeErr, store.ErrInvalidRange) {
			writeRangeNotSatisfiable(w, knownTotal)
			return
		}
		writeResolverError(w, rangeErr)
		return
	}

	stream, err := h.resolver.ResolveFile(ctx, pullthrough.ResolveFileRequest{
		Kind:      kind,
		RepoID:    repoID,
		Revision:  rev,
		Path:      filePath,
		Range:     rng,
		HeadOnly:  headOnly,
		Principal: p,
	})
	if err != nil {
		if errors.Is(err, store.ErrInvalidRange) {
			// Probe total size for an accurate RFC 9110 Content-Range: bytes */<total> header.
			total := knownTotal
			if total < 0 {
				if meta, metaErr := h.resolver.ResolveFile(ctx, pullthrough.ResolveFileRequest{
					Kind:      kind,
					RepoID:    repoID,
					Revision:  rev,
					Path:      filePath,
					HeadOnly:  true,
					Principal: p,
				}); metaErr == nil && meta != nil {
					total = meta.TotalSize
				}
			}
			writeRangeNotSatisfiable(w, total)
			return
		}
		writeResolverError(w, err)
		return
	}
	if stream.Body != nil {
		defer stream.Body.Close()
	}

	hdr := w.Header()
	hdr.Del("Content-Encoding")
	if stream.CommitSHA != "" {
		hdr.Set("X-Repo-Commit", stream.CommitSHA)
	}
	if quoted := quoteETag(stream.ETag); quoted != "" {
		hdr.Set("ETag", quoted)
		hdr.Set("X-Linked-Etag", quoted)
	}
	if stream.TotalSize >= 0 && stream.TotalSize <= maxLinkedSizeBytes {
		hdr.Set("X-Linked-Size", strconv.FormatInt(stream.TotalSize, 10))
	}
	hdr.Set("Accept-Ranges", "bytes")
	hdr.Set("X-Content-Type-Options", "nosniff")

	ct := stream.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	hdr.Set("Content-Type", ct)

	baseName := path.Base(filePath)
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": baseName})
	if disp == "" {
		disp = fmt.Sprintf("attachment; filename=%q", baseName)
	}
	hdr.Set("Content-Disposition", disp)

	status := http.StatusOK
	if stream.Partial {
		status = http.StatusPartialContent
		hdr.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", stream.RangeStart, stream.RangeEnd, stream.TotalSize))
		if stream.Size >= 0 {
			hdr.Set("Content-Length", strconv.FormatInt(stream.Size, 10))
		}
	} else if stream.Size >= 0 {
		hdr.Set("Content-Length", strconv.FormatInt(stream.Size, 10))
	}

	w.WriteHeader(status)
	if !headOnly && stream.Body != nil {
		_, _ = io.Copy(w, stream.Body)
	}
}

// parseRequestRange parses the HTTP Range header. For suffix ranges ("bytes=-N"),
// it performs a zero-byte metadata lookup to obtain TotalSize so store.ParseRange
// can compute exact byte offsets.
func (h *Handler) parseRequestRange(
	ctx context.Context,
	rangeHeader string,
	kind upstream.RepoKind,
	repoID, rev, filePath string,
	p auth.Principal,
) (*store.ByteRange, int64, error) {
	trimmed := strings.TrimSpace(rangeHeader)
	if trimmed == "" {
		return nil, -1, nil
	}

	unit, rangeSet, ok := strings.Cut(trimmed, "=")
	if !ok || !strings.EqualFold(strings.TrimSpace(unit), "bytes") {
		return nil, -1, nil
	}
	rangeSet = strings.TrimSpace(rangeSet)
	if rangeSet == "" || strings.Contains(rangeSet, ",") {
		return nil, -1, nil
	}

	startStr, endStr, ok := strings.Cut(rangeSet, "-")
	if !ok || strings.Contains(endStr, "-") {
		return nil, -1, nil
	}

	// Suffix range (bytes=-N): resolve total size via HeadOnly probe first.
	if startStr == "" {
		if endStr == "" {
			return nil, -1, nil
		}
		meta, err := h.resolver.ResolveFile(ctx, pullthrough.ResolveFileRequest{
			Kind:      kind,
			RepoID:    repoID,
			Revision:  rev,
			Path:      filePath,
			HeadOnly:  true,
			Principal: p,
		})
		if err != nil {
			return nil, -1, err
		}
		rng, hasRange, err := store.ParseRange(trimmed, meta.TotalSize)
		if err != nil {
			return nil, meta.TotalSize, err
		}
		if !hasRange {
			return nil, meta.TotalSize, nil
		}
		return rng, meta.TotalSize, nil
	}

	start, ok := parseNonNegInt64(startStr)
	if !ok {
		return nil, -1, nil
	}
	if endStr == "" {
		return &store.ByteRange{Start: start, End: -1}, -1, nil
	}
	end, ok := parseNonNegInt64(endStr)
	if !ok || end < start {
		// Per RFC 9110, syntactically invalid ranges are ignored.
		return nil, -1, nil
	}
	return &store.ByteRange{Start: start, End: end}, -1, nil
}

// --- Routing & Parsing Helpers ---

func splitEscapedPath(escapedPath string) ([]string, error) {
	trimmed := strings.TrimPrefix(escapedPath, "/")
	if trimmed == "" {
		return nil, nil
	}
	rawParts := strings.Split(trimmed, "/")
	if len(rawParts) > 0 && rawParts[len(rawParts)-1] == "" {
		rawParts = rawParts[:len(rawParts)-1]
	}
	segs := make([]string, 0, len(rawParts))
	for _, raw := range rawParts {
		unescaped, err := url.PathUnescape(raw)
		if err != nil {
			return nil, err
		}
		segs = append(segs, unescaped)
	}
	return segs, nil
}

func isAPIAction(seg string) bool {
	switch seg {
	case "revision", "tree", "paths-info", "refs", "xet-read-token":
		return true
	default:
		return false
	}
}

func parseAPIRepoRoute(rest []string) (repoID, action string, after []string, ok bool) {
	switch len(rest) {
	case 0:
		return "", "", nil, false
	case 1:
		return rest[0], "", nil, true
	case 2:
		if isAPIAction(rest[1]) {
			return rest[0], rest[1], nil, true
		}
		return rest[0] + "/" + rest[1], "", nil, true
	default:
		if isAPIAction(rest[2]) {
			return rest[0] + "/" + rest[1], rest[2], rest[3:], true
		}
		if isAPIAction(rest[1]) {
			return rest[0], rest[1], rest[2:], true
		}
		return "", "", nil, false
	}
}

// parseRevisionAndSubpath extracts the revision (handling both percent-encoded single
// segments like "refs/convert/parquet" and unencoded 3-segment "refs/convert/{name}"
// or "refs/pr/{N}") and any trailing subpath when allowSubpath is true.
func parseRevisionAndSubpath(after []string, allowSubpath bool) (rev, subpath string, ok bool) {
	if len(after) == 0 {
		return "", "", false
	}

	if after[0] == "refs" && len(after) >= 3 && (after[1] == "convert" || after[1] == "pr" || after[1] == "heads" || after[1] == "tags") {
		rev = strings.Join(after[:3], "/")
		rem := after[3:]
		if !allowSubpath {
			if len(rem) > 0 {
				return "", "", false
			}
			return rev, "", true
		}
		return rev, strings.Join(rem, "/"), true
	}

	if !allowSubpath {
		return strings.Join(after, "/"), "", true
	}

	return after[0], strings.Join(after[1:], "/"), true
}

func parsePathsInfoBody(r *http.Request) ([]string, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPathsInfoBody))
	if err != nil {
		return nil, errors.New("failed to read request body")
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return []string{}, nil
	}

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	isJSON := strings.Contains(ct, "application/json") || (ct == "" && trimmed[0] == '{')

	if isJSON {
		var payload struct {
			Paths json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(trimmed, &payload); err != nil {
			return nil, errors.New("invalid JSON body")
		}
		if len(payload.Paths) == 0 || bytes.Equal(bytes.TrimSpace(payload.Paths), []byte("null")) {
			return []string{}, nil
		}
		var list []string
		if err := json.Unmarshal(payload.Paths, &list); err == nil {
			return list, nil
		}
		var single string
		if err := json.Unmarshal(payload.Paths, &single); err == nil {
			return []string{single}, nil
		}
		return nil, errors.New("paths must be a string or array of strings")
	}

	// application/x-www-form-urlencoded (supports both paths=... and paths[]=...)
	vals, err := url.ParseQuery(string(trimmed))
	if err != nil {
		return nil, errors.New("invalid form body")
	}
	var out []string
	out = append(out, vals["paths"]...)
	out = append(out, vals["paths[]"]...)
	return out, nil
}

// --- Payload Builders ---

type hfTreeLFS struct {
	OID         string `json:"oid"`
	Size        int64  `json:"size"`
	PointerSize int    `json:"pointerSize"`
}

type hfTreeEntry struct {
	Type string     `json:"type"`
	OID  string     `json:"oid,omitempty"`
	Size int64      `json:"size"`
	Path string     `json:"path"`
	LFS  *hfTreeLFS `json:"lfs,omitempty"`
}

type hfSiblingLFS struct {
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	PointerSize int    `json:"pointerSize"`
}

type hfSibling struct {
	RFilename string        `json:"rfilename"`
	Size      int64         `json:"size,omitempty"`
	BlobID    string        `json:"blobId,omitempty"`
	LFS       *hfSiblingLFS `json:"lfs,omitempty"`
}

type hfRefItem struct {
	Name         string `json:"name"`
	Ref          string `json:"ref"`
	TargetCommit string `json:"targetCommit"`
}

type hfRefsResponse struct {
	Branches []hfRefItem `json:"branches"`
	Tags     []hfRefItem `json:"tags"`
	Converts []hfRefItem `json:"converts"`
}

func filterVisibleFiles(files []db.FileEntry, pullThroughAllowed bool) []db.FileEntry {
	if pullThroughAllowed {
		return files
	}
	out := make([]db.FileEntry, 0, len(files))
	for _, f := range files {
		if f.State == db.FileStatePresent {
			out = append(out, f)
		}
	}
	return out
}

func buildTreeFileEntry(f db.FileEntry) hfTreeEntry {
	oid := effectiveOID(f)
	entry := hfTreeEntry{
		Type: "file",
		OID:  oid,
		Size: f.Size,
		Path: f.Path,
	}
	if f.LFS {
		lfsOID := oid
		if f.BlobSHA256 != nil && *f.BlobSHA256 != "" {
			lfsOID = *f.BlobSHA256
		}
		entry.LFS = &hfTreeLFS{
			OID:         lfsOID,
			Size:        f.Size,
			PointerSize: 135,
		}
	}
	return entry
}

func buildRepoInfoPayload(resolved *pullthrough.ResolvedRepo, visible []db.FileEntry) map[string]any {
	payload := make(map[string]any)

	if resolved.Snapshot != nil && strings.TrimSpace(resolved.Snapshot.RawInfoJSON) != "" {
		_ = json.Unmarshal([]byte(resolved.Snapshot.RawInfoJSON), &payload)
	}
	stripXetFields(payload)

	repo := resolved.Repo
	snap := resolved.Snapshot

	payload["_id"] = repo.RepoID
	payload["id"] = repo.RepoID
	if repo.Kind == db.RepoKindModel {
		payload["modelId"] = repo.RepoID
	}
	if idx := strings.IndexByte(repo.RepoID, '/'); idx > 0 {
		payload["author"] = repo.RepoID[:idx]
	}

	if snap != nil && snap.CommitSHA != "" {
		payload["sha"] = snap.CommitSHA
	} else if repo.LocalSHA != "" {
		payload["sha"] = repo.LocalSHA
	}

	// Always emit UTC Z timestamps.
	fallbackTime := repo.UpdatedAt
	if snap != nil && !snap.CreatedAt.IsZero() {
		fallbackTime = snap.CreatedAt
	}
	if lm, ok := payload["lastModified"].(string); ok && lm != "" {
		payload["lastModified"] = normalizeHFTime(lm, fallbackTime)
	} else {
		payload["lastModified"] = formatHFTime(fallbackTime)
	}
	if ca, ok := payload["createdAt"].(string); ok && ca != "" {
		payload["createdAt"] = normalizeHFTime(ca, repo.CreatedAt)
	} else if !repo.CreatedAt.IsZero() {
		payload["createdAt"] = formatHFTime(repo.CreatedAt)
	}

	if _, exists := payload["private"]; !exists {
		payload["private"] = false
	}
	if _, exists := payload["gated"]; !exists {
		payload["gated"] = false
	}
	payload["disabled"] = false

	// Populate card summary fallbacks if RawInfoJSON did not include them.
	if repo.CardSummary != "" {
		var cs struct {
			PipelineTag string   `json:"pipeline_tag"`
			License     string   `json:"license"`
			Tags        []string `json:"tags"`
			Gated       bool     `json:"gated"`
			Downloads   int      `json:"downloads"`
			Likes       int      `json:"likes"`
		}
		if err := json.Unmarshal([]byte(repo.CardSummary), &cs); err == nil {
			if _, ok := payload["pipeline_tag"]; !ok && cs.PipelineTag != "" {
				payload["pipeline_tag"] = cs.PipelineTag
			}
			if _, ok := payload["tags"]; !ok && len(cs.Tags) > 0 {
				payload["tags"] = cs.Tags
			}
			if _, ok := payload["downloads"]; !ok {
				payload["downloads"] = cs.Downloads
			}
			if _, ok := payload["likes"]; !ok {
				payload["likes"] = cs.Likes
			}
		}
	}
	if _, ok := payload["tags"]; !ok {
		payload["tags"] = []string{}
	}

	if _, ok := payload["cardData"]; !ok && snap != nil && snap.ReadmeContent != "" {
		if cardData := parseReadmeFrontmatter(snap.ReadmeContent); len(cardData) > 0 {
			payload["cardData"] = cardData
		}
	}

	siblings := make([]hfSibling, 0, len(visible))
	for _, f := range visible {
		oid := effectiveOID(f)
		sib := hfSibling{
			RFilename: f.Path,
			Size:      f.Size,
			BlobID:    oid,
		}
		if f.LFS {
			sha := oid
			if f.BlobSHA256 != nil && *f.BlobSHA256 != "" {
				sha = *f.BlobSHA256
			}
			sib.LFS = &hfSiblingLFS{
				SHA256:      sha,
				Size:        f.Size,
				PointerSize: 135,
			}
		}
		siblings = append(siblings, sib)
	}
	payload["siblings"] = siblings

	return payload
}

func buildListRepoItem(repo db.Repository) map[string]any {
	item := map[string]any{
		"_id":          repo.RepoID,
		"id":           repo.RepoID,
		"sha":          repo.LocalSHA,
		"lastModified": formatHFTime(repo.UpdatedAt),
		"private":      false,
		"gated":        false,
		"disabled":     false,
		"downloads":    0,
		"likes":        0,
		"tags":         []string{},
	}
	if repo.Kind == db.RepoKindModel {
		item["modelId"] = repo.RepoID
	}
	if idx := strings.IndexByte(repo.RepoID, '/'); idx > 0 {
		item["author"] = repo.RepoID[:idx]
	}
	if repo.CardSummary != "" {
		var cs struct {
			PipelineTag  string   `json:"pipeline_tag"`
			Tags         []string `json:"tags"`
			Gated        bool     `json:"gated"`
			Private      bool     `json:"private"`
			Downloads    int      `json:"downloads"`
			Likes        int      `json:"likes"`
			LastModified string   `json:"last_modified"`
		}
		if err := json.Unmarshal([]byte(repo.CardSummary), &cs); err == nil {
			if cs.PipelineTag != "" {
				item["pipeline_tag"] = cs.PipelineTag
			}
			if len(cs.Tags) > 0 {
				item["tags"] = cs.Tags
			}
			item["gated"] = cs.Gated
			item["private"] = cs.Private
			item["downloads"] = cs.Downloads
			item["likes"] = cs.Likes
			if cs.LastModified != "" {
				item["lastModified"] = normalizeHFTime(cs.LastModified, repo.UpdatedAt)
			}
		}
	}
	return item
}

func stripXetFields(m map[string]any) {
	if m == nil {
		return
	}
	for k, v := range m {
		if strings.Contains(strings.ToLower(k), "xet") {
			delete(m, k)
			continue
		}
		if sub, ok := v.(map[string]any); ok {
			stripXetFields(sub)
		}
	}
}

func parseReadmeFrontmatter(readme string) map[string]any {
	trimmed := strings.TrimSpace(readme)
	if !strings.HasPrefix(trimmed, "---") {
		return nil
	}
	rest := trimmed[3:]
	rest = strings.TrimPrefix(rest, "\r")
	if !strings.HasPrefix(rest, "\n") {
		return nil
	}
	rest = rest[1:]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return nil
	}
	front := rest[:idx]
	var out map[string]any
	if err := yaml.Unmarshal([]byte(front), &out); err != nil {
		return nil
	}
	return out
}

func effectiveOID(f db.FileEntry) string {
	if f.OID != "" {
		return f.OID
	}
	if f.BlobSHA256 != nil {
		return *f.BlobSHA256
	}
	return ""
}

func formatHFTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now().UTC()
	}
	return t.UTC().Format(hfTimeFormat)
}

func normalizeHFTime(raw string, fallback time.Time) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return formatHFTime(fallback)
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000Z",
		"2006-01-02T15:04:05",
	} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC().Format(hfTimeFormat)
		}
	}
	return formatHFTime(fallback)
}

func quoteETag(raw string) string {
	trimmed := strings.Trim(strings.TrimSpace(raw), `"`)
	if trimmed == "" {
		return ""
	}
	return `"` + trimmed + `"`
}

func isTruthyParam(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func parseNonNegInt64(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

// --- Error & JSON Writers ---

func writeResolverError(w http.ResponseWriter, err error) {
	var npe *pullthrough.NotPresentLocallyError
	if errors.As(err, &npe) {
		writeHFError(w, http.StatusConflict, "EntryNotFound", npe.Error(), npe.CommitSHA)
		return
	}

	switch {
	case errors.Is(err, pullthrough.ErrNotFound):
		writeHFError(w, http.StatusNotFound, "RepoNotFound", "Repository not found", "")
	case errors.Is(err, pullthrough.ErrRevisionNotFound):
		writeHFError(w, http.StatusNotFound, "RevisionNotFound", "Revision not found", "")
	case errors.Is(err, pullthrough.ErrEntryNotFound):
		writeHFError(w, http.StatusNotFound, "EntryNotFound", "Entry not found", "")
	case errors.Is(err, pullthrough.ErrGated):
		writeHFError(w, http.StatusForbidden, "GatedRepo", "Access to this gated repository is restricted", "")
	case errors.Is(err, pullthrough.ErrUnauthorized):
		writeHFError(w, http.StatusUnauthorized, "InvalidCredentials", invalidCredentialsMessage, "")
	case errors.Is(err, store.ErrInvalidRange):
		writeRangeNotSatisfiable(w, -1)
	default:
		writeHFError(w, http.StatusBadGateway, "UpstreamError", err.Error(), "")
	}
}

func writeRangeNotSatisfiable(w http.ResponseWriter, totalSize int64) {
	if totalSize >= 0 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", totalSize))
	} else {
		w.Header().Set("Content-Range", "bytes */*")
	}
	writeHFError(w, http.StatusRequestedRangeNotSatisfiable, "RangeNotSatisfiable", "Requested byte range is not satisfiable", "")
}

func writeHFError(w http.ResponseWriter, status int, code, msg, commitSHA string) {
	if code != "" {
		w.Header().Set("X-Error-Code", code)
	}
	if msg != "" {
		w.Header().Set("X-Error-Message", msg)
	}
	if commitSHA != "" {
		w.Header().Set("X-Repo-Commit", commitSHA)
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeHFError(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "Method not allowed", "")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
