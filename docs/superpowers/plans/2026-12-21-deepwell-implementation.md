# Deepwell Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or `run_workflow` multi-agent orchestration to implement this plan wave-by-wave. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build **Deepwell** — a clean-room MIT, self-hosted Hugging Face mirror and registry for GGUF models (with split shards, engram/PLE tables, vision/audio assets) and datasets, featuring a `hyprr`-styled React/Vite Web UI (no shader wave), SQLite+GORM metadata, Local FS/S3 storage, scheduled takedown-safe sync, and Harbor-style spool-and-tail streaming pull-through.

**Architecture:** Single Go binary embedding the Vite production UI. Content-addressed `BlobStore` (`blobs/sha256/<2>/<sha256>`) over Local FS or S3; SQLite/GORM tracks `Repository`, `RepoRef`, immutable `Snapshot`, `FileEntry`, `Blob`, `SyncJob`, and `ActivityLog`. An `ArtifactResolver` unifies curated mirrors with two-phase streaming pull-through behind Hugging Face Hub-compatible HTTP endpoints (`HF_ENDPOINT`).

**Tech Stack:** Go 1.24+ (`chi/v5`, `gorm.io/gorm`, `glebarez/sqlite`, `minio-go/v7`, `robfig/cron/v3`, `golang.org/x/crypto`, `golang.org/x/sync/singleflight`), React 19, TypeScript, Vite, Tailwind CSS v4, `motion/react`, `lucide-react`, Docker.

**Spec:** [docs/superpowers/specs/2026-12-21-deepwell-design.md](file:///Users/m41den/Documents/GitHub/deepwell/docs/superpowers/specs/2026-12-21-deepwell-design.md)

## Global Constraints
- Clean-room MIT implementation (zero code copied from ELv2 `hangar` or AGPL-3.0 `gitea-mirror`).
- Database is strictly SQLite via GORM using pure-Go driver (`github.com/glebarez/sqlite`, `CGO_ENABLED=0` friendly, WAL mode + busy_timeout + foreign keys).
- Storage supports Local FS and S3-compatible object storage through `store.BlobStore`.
- Plain resumable HTTPS only — deliberately no Xet (`/xet-read-token` returns 404, no `X-Xet-*` headers, no `Content-Encoding`).
- Takedown safety: upstream `404`/`410`/`451` or soft-takedown commits NEVER delete local blobs or advance `main` over dropped selected files without admin approval.
- UI follows `hyprr-web-style`: forced dark `#09090b`, `.glass`, `.matte`, `.grid-lines` under radial mask, Geist + system mono, status colors only, **no background shader wave**, `prefers-reduced-motion` respected.

## Review Focus
1. **Partial mirror `HEAD` vs `GET` semantics:** `HEAD /resolve/` for an absent-but-in-tree file must return `200 OK` with metadata headers (preventing `huggingface_hub` permanent negative caching), while `GET` with pull-through off returns `409 Conflict` + `X-Error-Code: EntryNotFound`. (Pinned in Task 8)
2. **Concurrent streaming pull-through + client disconnect:** Two clients fetching the same uncached file share one upstream stream via `InFlightHub` spool-and-tail; client #1 disconnecting mid-stream must NOT abort caching when `pull_through_continue_on_disconnect=true`. (Pinned in Task 7)
3. **Soft-takedown commit & upstream 404/451:** Upstream returning `404`/`451` marks `upstream_gone` and leaves local snapshots/blobs intact; upstream commit dropping previously mirrored selected files holds `RepoRef.SnapshotID` at the last good snapshot and sets `soft_takedown_review`. (Pinned in Task 6)
4. **Engram + split-shard GGUF classification:** `engram/*-engram-Q8_0.gguf_file` is classified separately from `UD-Q4_K_XL/*-00001-of-00004.gguf` weight shards and `mmproj-BF16.gguf`, with `ExplicitRemove` / `ExcludeGlobs` overriding semantic groups. (Pinned in Task 4)
5. **Origin-bound secret protection & auth boundaries:** Changing upstream URL origin clears/rejects reuse of the stored HF token; registration locks server-side after user #1 (`403 SIGNUP_CLOSED`); `dw_` tokens cannot mint new tokens (`403`); anonymous callers cannot trigger pull-through of gated repos. (Pinned in Tasks 1, 5, 7, 8)

---

## Wave 1: Foundation (Sequential)

### Task 1: Go Module, Config, Crypto, and SQLite/GORM Layer
**Files:**
- Create: `go.mod`, `.gitignore`
- Create: `internal/config/config.go`, `internal/config/config_test.go`
- Create: `internal/crypto/crypto.go`, `internal/crypto/crypto_test.go`
- Create: `internal/db/models.go`, `internal/db/db.go`, `internal/db/settings.go`, `internal/db/db_test.go`

**Interfaces:**
- Produces:
  - `config.Config`, `config.Load(configPath string) (*config.Config, error)`
  - `crypto.Vault` (`Encrypt(plain string) (string, error)`, `Decrypt(cipher string) (string, error)`, `SignSession(payload string) string`, `VerifySession(token string) (string, bool)`, `GenerateAPIToken() (raw, prefix, hash string, err error)`, `HashToken(raw string) string`)
  - `db.Database` (wraps `*gorm.DB`), `db.Open(dsn string) (*db.Database, error)`
  - GORM models: `User`, `APIToken`, `Setting`, `Repository`, `RepoRef`, `Snapshot`, `Blob`, `FileEntry`, `SyncJob`, `ActivityLog`
  - `db.RuntimeSettings` + `db.GetRuntimeSettings(ctx, vault)`, `db.SaveRuntimeSettings(ctx, vault, update)` (enforcing origin-bound HF token hygiene: changing upstream URL origin clears stored token unless a new token is supplied).

- [ ] **Step 1:** Initialize `go.mod` (`module github.com/m41den/deepwell`) and `.gitignore` (ignoring `data/`, `deepwell`, `web/node_modules`, `web/dist`, `internal/web/dist/*` except placeholder).
- [ ] **Step 2:** Implement `internal/config` (YAML optional + `DEEPWELL_*` env overrides) + unit tests.
- [ ] **Step 3:** Implement `internal/crypto` (auto-managed 32-byte `master.key` in data dir or `DEEPWELL_ENCRYPTION_KEY`, AES-256-GCM, HMAC-SHA256 sessions, `dw_` base62 token generator + SHA-256 hash) + unit tests.
- [ ] **Step 4:** Implement `internal/db` (pure-Go `glebarez/sqlite` + GORM WAL/busy_timeout/foreign_keys, all 10 models with indexes/unique constraints, `RuntimeSettings` with write-only secret contract & origin-bound token clearing) + unit tests.
- [ ] **Step 5:** Run `go test -race ./internal/config/... ./internal/crypto/... ./internal/db/...` and commit.

---

## Wave 2: Independent Core Packages (Parallel Multi-Agent)

### Task 2: Pluggable `BlobStore` (Local FS & S3)
**Files:**
- Create: `internal/store/store.go`, `internal/store/local.go`, `internal/store/s3.go`, `internal/store/store_test.go`

**Interfaces:**
- Consumes: `config.StorageConfig`
- Produces:
  - `store.ByteRange`, `store.BlobMeta`, `store.BlobStore` (`Open`, `PutStream`, `PutFile`, `Stat`, `Delete`, `HealthCheck`, `ListKeys`)
  - `store.ParseRange(header string, size int64) (*ByteRange, bool, error)` (handles `a-b`, `a-`, `-n`, returns 416 sentinel `ErrInvalidRange`)
  - `store.KeyForSHA256(sha string) string` (`blobs/sha256/<2>/<sha>`)
  - `store.New(cfg config.StorageConfig) (BlobStore, error)`

- [ ] **Step 1:** Write unit tests in `internal/store/store_test.go` covering `PutStream` atomic commit + SHA-256 & expectedSize verification, `PutFile`, `Open` full & ranged (`a-b`, `a-`, `-n`, out-of-bounds 416), `Stat`, `Delete`, `HealthCheck`, `ListKeys`.
- [ ] **Step 2:** Implement `store.go`, `local.go` (temp file in `.tmp` + `os.Rename`), and `s3.go` (`minio-go/v7` streaming multipart `PutObject`, `GetObject` with `SetRange`, `StatObject`, `RemoveObject`, `BucketExists`).
- [ ] **Step 3:** Run `go test -race ./internal/store/...` and verify PASS.

### Task 3: `UpstreamClient` (Resumable HTTPS Hugging Face Client)
**Files:**
- Create: `internal/upstream/types.go`, `internal/upstream/client.go`, `internal/upstream/client_test.go`

**Interfaces:**
- Consumes: `store.ByteRange`
- Produces:
  - `upstream.RepoKind` (`KindModel`, `KindDataset`), `SearchQuery`, `SearchResult`, `RemoteRepoInfo`, `RemoteFile`, `UpstreamStream`
  - Sentinel errors: `ErrNotFound`, `ErrGated`, `ErrUnauthorized`, `ErrUnavailableLegal` (451), `ErrRateLimited`
  - `upstream.UpstreamClient` interface + `upstream.NewHTTPClient(opts Options) *HTTPClient` (dynamic base URL & token provider closure so Settings changes apply live without restart; strips `Authorization`/`Cookie` on cross-origin redirects; stall-timeout reader).

- [ ] **Step 1:** Write `httptest.Server`-based tests in `internal/upstream/client_test.go` covering `Search` (models/datasets), `RepoInfo`, `ListTree` (recursive + LFS oid/size), `FetchReadme`, `OpenFile` (full + `Range` header), cross-origin redirect credential stripping, and `401`/`403`/`404`/`410`/`451`/`429` error classification.
- [ ] **Step 2:** Implement `types.go` and `client.go`.
- [ ] **Step 3:** Run `go test -race ./internal/upstream/...` and verify PASS.

### Task 4: Smart `FileClassifier` & `SelectionSpec` Engine
**Files:**
- Create: `internal/classifier/types.go`, `internal/classifier/classifier.go`, `internal/classifier/classifier_test.go`

**Interfaces:**
- Consumes: `upstream.RepoKind`, `upstream.RemoteFile`
- Produces:
  - `classifier.FileCategory` (`gguf_weight`, `gguf_engram`, `mmproj`, `vision`, `audio`, `safetensors`, `dataset_data`, `metadata`, `other`)
  - `classifier.QuantGroup`, `EngramGroup`, `ComponentGroup`, `DatasetGroup`, `ClassifiedFile`, `ClassifiedTree`, `SelectionSpec`, `SelectionResult`
  - `classifier.FileClassifier` interface + `classifier.New() *DefaultClassifier`
  - `classifier.MatchGlob(pattern, target string) bool`

- [ ] **Step 1:** Write table-driven tests in `internal/classifier/classifier_test.go` covering:
  - Unsloth split GGUF + Engram repo (`UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00004.gguf`..`00004`, `engram/Model-engram-Q8_0.gguf_file`, `engram/Model-engram-BF16.gguf_file`, `mmproj-BF16.gguf`, `README.md`, `config.json`)
  - Standard single-file GGUF quants (`Q4_K_M`, `Q8_0`, `IQ4_XS`, `MXFP4`, `TQ2_0`)
  - Vision/Audio/Diffusion model (`vae/`, `text_encoder/`, `unet/`, `audio_encoder/`, `*.safetensors`)
  - Dataset with YAML frontmatter `configs:` AND dataset inferred from `data/train-00000-of-00002.parquet`
  - `SelectionSpec` precedence: semantic union + `IncludeGlobs` + `ExplicitAdd` minus `ExcludeGlobs` minus `ExplicitRemove`.
- [ ] **Step 2:** Implement `types.go` and `classifier.go`.
- [ ] **Step 3:** Run `go test -race ./internal/classifier/...` and verify PASS.

### Task 5: `Auth` Service (First-Admin Bootstrap, Sessions & `dw_` Tokens)
**Files:**
- Create: `internal/auth/auth.go`, `internal/auth/auth_test.go`

**Interfaces:**
- Consumes: `db.Database`, `crypto.Vault`
- Produces:
  - `auth.Principal` (`UserID`, `Username`, `Role`, `IsAnonymous`, `ViaToken`, `TokenScope`)
  - `auth.Service` (`NeedsSetup`, `BootstrapAdmin`, `Login`, `Logout`, `CreateToken`, `ListTokens`, `RevokeToken`, `AuthenticateRequest`, `RequireUIAdmin`, `RequireReadOrAnonymous`, `ForbidTokenSelfEscalation`)
  - `auth.FromContext(ctx) Principal`

- [ ] **Step 1:** Write tests in `internal/auth/auth_test.go` covering first-admin setup, server-side `SIGNUP_CLOSED` error on 2nd bootstrap attempt, login/cookie verification, `dw_` token creation/auth/expiry/revocation, read-only token rejection on write endpoints, and self-escalation guard blocking `dw_` tokens from token-minting routes.
- [ ] **Step 2:** Implement `internal/auth/auth.go` using `golang.org/x/crypto/bcrypt` (or argon2id) and `crypto.Vault`.
- [ ] **Step 3:** Run `go test -race ./internal/auth/...` and verify PASS.

---

## Wave 3: Core Mirror & Pull-Through Engines (Parallel Multi-Agent)

### Task 6: `Mirror` Engine, Resumable Worker Pool, SSE Hub, Scheduler & Blob GC
**Files:**
- Create: `internal/mirror/events.go`, `internal/mirror/service.go`, `internal/mirror/gc.go`, `internal/mirror/service_test.go`
- Create: `internal/scheduler/scheduler.go`, `internal/scheduler/scheduler_test.go`

**Interfaces:**
- Consumes: `db.Database`, `crypto.Vault`, `store.BlobStore`, `upstream.UpstreamClient`, `classifier.FileClassifier`
- Produces:
  - `mirror.EventHub` (`Subscribe() (<-chan Event, func())`, `Publish(Event)`)
  - `mirror.Service` (`InspectUpstream`, `CreateOrUpdateMirror`, `StartSync`, `DryRunSync`, `ApproveSoftTakedown`, `RollbackSnapshot`, `DeleteSnapshot`, `DeleteRepository`, `CancelJob`, `RetryJob`, `RunGC`, `PullSingleFile`, `GetDashboardStats`)
  - `scheduler.Scheduler` (`Start(ctx)`, `Stop()`, `Reload(ctx)`)

- [ ] **Step 1:** Write comprehensive tests in `internal/mirror/service_test.go` using mock `httptest` HF server + Local FS `BlobStore` + in-memory/temp SQLite:
  - Curated mirror of split GGUF + engram repo verifies only selected files download and commit to `BlobStore`
  - Resumable `.part` download recovers cleanly when interrupted mid-file
  - Upstream returning `404`/`451` marks `upstream_gone` and preserves all local snapshots & blobs
  - Upstream commit dropping previously mirrored selected file holds `RepoRef.SnapshotID` and sets `soft_takedown_review`; `ApproveSoftTakedown` advances `RepoRef`
  - Unchanged file across new commit reuses existing `Blob` without re-downloading
  - Selection narrowing with `detachDeselected=true` + `RunGC` frees unreferenced blobs while keeping active blobs untouched.
- [ ] **Step 2:** Implement `events.go`, `service.go`, `gc.go`, and `internal/scheduler/scheduler.go`.
- [ ] **Step 3:** Run `go test -race ./internal/mirror/... ./internal/scheduler/...` and verify PASS.

### Task 7: Harbor-Style `PullThrough` (`ArtifactResolver`) + Spool-and-Tail Streamer
**Files:**
- Create: `internal/pullthrough/spool.go`, `internal/pullthrough/resolver.go`, `internal/pullthrough/resolver_test.go`

**Interfaces:**
- Consumes: `db.Database`, `crypto.Vault`, `store.BlobStore`, `upstream.UpstreamClient`, `classifier.FileClassifier`, `mirror.EventHub`, `auth.Principal`
- Produces:
  - `pullthrough.InFlightHub` (coalesces concurrent transfers via temp spool file + `ReadAt` `tailReader` + broadcast channel)
  - `pullthrough.ArtifactResolver` (`ResolveRepo`, `ResolveFile`, `ListRefs`)
  - `pullthrough.ResolvedRepo`, `ResolvedStream`, `ResolveFileRequest`

- [ ] **Step 1:** Write tests in `internal/pullthrough/resolver_test.go` covering:
  - Phase-1 `ResolveRepo` hit (local) vs miss (allowlisted pull-through creates `origin=pull_through` repo + `remote` files) vs disallowed (`ErrNotFound`)
  - Phase-1 TTL revalidation + offline/404 fallback to cached snapshot
  - Anonymous caller blocked from pulling gated upstream repo or when `allow_anonymous_pull_through=false`
  - Phase-2 `ResolveFile` full `GET`: streams bytes live while caching; two concurrent clients share ONE upstream request (`upstreamHits == 1`)
  - Client disconnect mid-stream: background transfer finishes committing to `BlobStore` when `pull_through_continue_on_disconnect=true`
  - Ranged `GET` (`Range: bytes=10-25`): returns exact `206` slice while spooling/caching full verified blob
  - Guardrail exceeded (`max_file_bytes` / `max_total_bytes`): streams through to client without persisting blob.
- [ ] **Step 2:** Implement `spool.go` and `resolver.go`.
- [ ] **Step 3:** Run `go test -race ./internal/pullthrough/...` and verify PASS.

---

## Wave 4: HTTP Layer, CLI Wiring & Web UI (Parallel Multi-Agent)

### Task 8: `hfapi` + Management `api` + Embedded `web` + `cmd/deepwell`
**Files:**
- Create: `internal/hfapi/handler.go`, `internal/hfapi/handler_test.go`
- Create: `internal/api/handler.go`, `internal/api/handler_test.go`
- Create: `internal/web/embed.go`, `internal/web/dist/.gitkeep`
- Create: `cmd/deepwell/main.go`

**Interfaces:**
- Consumes: all `internal/*` packages
- Produces: Complete runnable `deepwell` HTTP server serving:
  - HF Hub API (`/api/whoami-v2`, `/api/models*`, `/api/datasets*`, `/{ns}/{name}/resolve/{rev}/{path}`, `/datasets/{ns}/{name}/resolve/{rev}/{path}`, `/{ns}/{name}/raw/{rev}/{path}`, 404 on `/xet-read-token`)
  - Management REST + SSE API (`/api/v1/auth/*`, `/api/v1/dashboard`, `/api/v1/explore/search`, `/api/v1/explore/inspect`, `/api/v1/repos/*`, `/api/v1/jobs/*`, `/api/v1/events`, `/api/v1/settings`, `/api/v1/tokens`, `/api/v1/storage/gc`)
  - Embedded SPA at `/`

- [ ] **Step 1:** Write `internal/hfapi/handler_test.go` pinning:
  - `whoami-v2` (401 anon, 200 with `dw_` token, 401 invalid bearer with exact `X-Error-Message: Invalid credentials in Authorization header`)
  - Escaped `refs%2Fconvert%2Fparquet` and unencoded `refs/convert/parquet`
  - `POST .../paths-info/{rev}` with both `application/json` and `application/x-www-form-urlencoded` (`paths` & `paths[]`)
  - Partial mirror: `siblings`/`tree` filter to `present` when pull-through off; `HEAD /resolve/` on absent in-tree file returns `200 OK` with metadata headers; `GET /resolve/` returns `409 Conflict` + `X-Error-Code: EntryNotFound`
  - Pull-through `GET /resolve/` streams `200` and `206` with `ETag`, `X-Linked-Etag`, `X-Linked-Size`, `X-Repo-Commit`, no `Content-Encoding`
  - `/api/models/org/name/xet-read-token/main` returns `404`.
- [ ] **Step 2:** Implement `internal/hfapi/handler.go`, `internal/api/handler.go`, `internal/api/handler_test.go`, `internal/web/embed.go`, and `cmd/deepwell/main.go`.
- [ ] **Step 3:** Run `go test -race ./...` and `go build ./cmd/deepwell`.

### Task 9: React + Vite + TypeScript Web UI (`web/`) in `hyprr-web-style`
**Files:**
- Create: `web/package.json`, `web/tsconfig.json`, `web/vite.config.ts`, `web/index.html`, `web/src/index.css`
- Create: `web/src/lib/api.ts`, `web/src/lib/sse.ts`, `web/src/lib/format.ts`
- Create: `web/src/components/Layout.tsx`, `web/src/components/StatusBadge.tsx`, `web/src/components/FileSelector.tsx`, `web/src/components/UseModelModal.tsx`
- Create: `web/src/pages/SetupPage.tsx`, `web/src/pages/LoginPage.tsx`, `web/src/pages/DashboardPage.tsx`, `web/src/pages/ExplorePage.tsx`, `web/src/pages/InspectPage.tsx`, `web/src/pages/LibraryPage.tsx`, `web/src/pages/RepoDetailPage.tsx`, `web/src/pages/JobsPage.tsx`, `web/src/pages/SettingsPage.tsx`
- Create: `web/src/App.tsx`, `web/src/main.tsx`

**Interfaces:**
- Consumes: `/api/v1/*` JSON & SSE endpoints defined in Task 8 (locked contract below)
- Produces: Production static build in `web/dist/` (copied into `internal/web/dist/` for `embed.FS`).

**Exact `/api/v1/*` JSON Contract (shared between Tasks 8 & 9):**
- `GET /api/v1/auth/status` → `{ needs_setup: bool, authenticated: bool, user?: { id, username, role } }`
- `POST /api/v1/auth/setup` `{ username, password }` → `201 { user }` (403 if already set up)
- `POST /api/v1/auth/login` `{ username, password }` → `200 { user }`
- `POST /api/v1/auth/logout` → `204`
- `GET /api/v1/dashboard` → `{ stats: { total_repos, models_count, datasets_count, stored_bytes, active_jobs, protected_count, storage_type }, active_jobs: SyncJob[], recent_activity: ActivityLog[] }`
- `GET /api/v1/explore/search?q=&kind=model|dataset&filter=&sort=&limit=` → `{ items: RemoteRepo[], mirrored_ids: string[] }`
- `GET /api/v1/explore/inspect?kind=model|dataset&repo_id=org/name&revision=main` → `{ info: RemoteRepoInfo, tree: ClassifiedTree, existing_repo?: Repository }`
- `GET /api/v1/repos?kind=&status=&origin=&q=` → `{ items: Repository[] }`
- `POST /api/v1/repos` `{ kind, repo_id, revision, selection, schedule_cron, sync_enabled, start_sync }` → `201 { repo, job? }`
- `GET /api/v1/repos/{id}` → `{ repo, refs, snapshots, files, classified, readme, public_url }`
- `PATCH /api/v1/repos/{id}` `{ selection?, schedule_cron?, sync_enabled?, allow_pull_through_unselected?, detach_deselected? }` → `200 { repo }`
- `POST /api/v1/repos/{id}/sync` `{ dry_run?: bool }` → `202 { job?, dry_run_result? }`
- `POST /api/v1/repos/{id}/approve-advance` → `200 { repo }`
- `POST /api/v1/repos/{id}/snapshots/{snapshot_id}/rollback` → `200 { repo }`
- `DELETE /api/v1/repos/{id}/snapshots/{snapshot_id}` → `204`
- `POST /api/v1/repos/{id}/files/pull` `{ path }` → `202 { job }`
- `DELETE /api/v1/repos/{id}?delete_blobs=bool` → `204`
- `GET /api/v1/jobs?limit=` → `{ items: SyncJob[] }`
- `POST /api/v1/jobs/{id}/cancel` → `200 { job }`
- `POST /api/v1/jobs/{id}/retry` → `202 { job }`
- `GET /api/v1/events` → `text/event-stream` (`event: progress|job|activity`, JSON payload)
- `GET /api/v1/settings` → `{ upstream_url, has_hf_token, hf_token_preview, pull_through_enabled, pull_through_allowlist, pull_through_continue_on_disconnect, pull_through_metadata_ttl_seconds, pull_through_max_file_bytes, pull_through_max_total_bytes, allow_anonymous_hf_read, allow_anonymous_pull_through, default_sync_schedule, max_concurrent_downloads, storage_type, storage_healthy, public_url }`
- `PATCH /api/v1/settings` (partial update; `hf_token: ""` keeps existing, `hf_token: null` clears, non-empty replaces) → `200` updated settings
- `POST /api/v1/settings/test-upstream` → `200 { ok: bool, user?: string, error?: string }`
- `GET /api/v1/tokens`, `POST /api/v1/tokens` `{ name, scope, expires_in_days }`, `DELETE /api/v1/tokens/{id}`
- `POST /api/v1/storage/gc` → `200 { deleted_blobs, freed_bytes }`

- [ ] **Step 1:** Scaffold Vite + React 19 + TS + Tailwind v4 + `motion` + `lucide-react` + `wouter`, with exact `hyprr-web-style` CSS tokens (no shader wave).
- [ ] **Step 2:** Build API client, SSE hook, formatters, and shared `hyprr` components (pill navbar, `.glass`/`.matte` cards, status chips, smart `FileSelector` for GGUF quants / Engram / MMProj / Vision / Audio / Datasets / Advanced file tree & globs, `UseModelModal` with auto-generated `llama-server --ple` snippet).
- [ ] **Step 3:** Build all 9 pages (`Setup`, `Login`, `Dashboard`, `Explore`, `Inspect`, `Library`, `RepoDetail`, `Jobs`, `Settings`).
- [ ] **Step 4:** Run `pnpm typecheck && pnpm build` and verify zero TS/build errors.

---

## Wave 5: Integration, Packaging & Verification

### Task 10: Embed UI, Docker Packaging, Docs & Full End-to-End Verification
**Files:**
- Create: `Dockerfile`, `.dockerignore`, `docker-compose.yml`, `Makefile`, `README.md`
- Sync: `web/dist/*` -> `internal/web/dist/`

- [ ] **Step 1:** Build frontend (`pnpm --dir web build`), copy to `internal/web/dist`, run full `go test -race ./...` and `go build -o deepwell ./cmd/deepwell`.
- [ ] **Step 2:** Create `Makefile`, multi-stage `Dockerfile`, `.dockerignore`, `docker-compose.yml` (Local FS + commented MinIO/S3 profile), and concise `README.md`.
- [ ] **Step 3:** Run live end-to-end smoke verification against the compiled binary (setup -> login -> create `dw_` token -> `GET /api/whoami-v2` -> mirror a mock HF repo with split GGUF + engram file -> verify `HF_ENDPOINT` resolve & Range 206 & `HEAD` 200 & absent `GET` 409 -> verify UI renders cleanly in headless Chromium if installed).
- [ ] **Step 4:** Final clean commits and verify `git status` is clean.
