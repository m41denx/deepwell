# Deepwell — Design Specification

**Date:** 2026-12-21  
**Status:** Approved (refined with clean-room protocol & safety insights from Hangar and Gitea Mirror)  
**License:** MIT (clean-room implementation; conceptually inspired by [Hangar](https://github.com/hangar-hub/hangar) and [Gitea Mirror](https://github.com/RayLabsHQ/gitea-mirror))

---

## 1. Intent & Why

**Deepwell** is a self-hosted Hugging Face mirror and registry for **GGUF models** (including split shards, **engram/PLE** files, and multimodal vision/audio components) and **datasets**.

It exists to solve three concrete problems:
1. **Takedown & regulatory resilience:** Just as `gitea-mirror` protects against mass repository takedowns/DMCAs, Deepwell preserves local archival copies of Hugging Face models and datasets so future takedowns, gating, or policy changes cannot break local infrastructure.
2. **Air-gapped consumption:** Offline machines and isolated clusters can pull mirrored models and datasets directly over LAN using standard Hugging Face tooling (`HF_ENDPOINT`) without internet access.
3. **Zero manual CLI juggling:** Instead of manually running `hf_download` / `huggingface-cli` with brittle glob flags, an operator logs into a clean Web UI, browses Hugging Face live, previews exact GGUF quantizations, engram tables, vision/audio assets, or dataset splits, optionally fine-tunes individual files or globs under an **Advanced** section, clones them once, and keeps them refreshed on a schedule.

Primary consumers are standard Hugging Face-compatible clients: **`huggingface_hub`**, **`vLLM`**, **`llama-server` / `llama.cpp`** (including `--ple` for engram tables), **Unsloth Studio**, **`transformers`**, and **`datasets`**.

---

## 2. Goals, Non-Goals, and Anti-Goals

### Goals
- **Hugging Face Hub HTTP API compatibility (`HF_ENDPOINT`):** Drop-in serving of mirrored models and datasets via plain resumable HTTPS (`Range`, `ETag`, `X-Linked-Etag`, `X-Linked-Size`, `X-Repo-Commit`), with zero Xet dependency.
- **Explore → Select → Mirror Web UI:** Live Hugging Face search inside Deepwell; smart pre-download file classifier separating GGUF weight quantizations (grouping multi-part shards), engram/PLE files, vision/audio/multimodal files, dataset configs/splits, and essential metadata, plus an **Advanced** per-file tree & include/exclude glob editor with live size estimation.
- **Scheduled mirroring & resumable transfers:** Global and per-repo sync schedules, manual "Sync Now" and dry-run previews, resumable HTTPS downloads with live SSE progress.
- **Harbor-style streaming pull-through proxy:** Optional allowlisted pull-through caching that streams uncached files simultaneously to the requesting client and to storage without waiting for the entire file to download first.
- **SQLite + GORM metadata; pluggable Local FS or S3 storage.**
- **Single-binary + Docker deployment** with embedded React/Vite/TypeScript UI in the **hyprr** dark monochrome aesthetic (without the background shader wave).

### Non-Goals (v1)
- **No manual model/file uploads:** Everything enters Deepwell from an upstream Hugging Face-compatible hub.
- **No bare Git / Git-LFS server:** Inference and dataset tools consume the HF HTTP API directly.
- **No Xet chunk protocol:** Deepwell deliberately omits `xet-read-token` and serves plain resumable HTTPS so streaming pull-through works without full-file pre-buffering.
- **No multi-tenant organizations, OIDC/SSO, PRs/discussions, malware pickle scanning, or OpenTelemetry stack.**
- **No Ollama OCI registry endpoint in v1** (the `ArtifactResolver` / `BlobStore` boundary keeps adding one later straightforward).

### Anti-Goals (Failure Modes to Prevent)
- **Never auto-delete mirrored data on upstream removal/DMCA:** If Hugging Face returns `404`, `403`, or `451` (or drops files in a new commit), Deepwell must mark the repo `upstream_gone` / `upstream_restricted` and preserve every previously mirrored snapshot and blob intact.
- **Never serve half-written or corrupt blobs:** Blobs become visible only after atomic commit and size/SHA-256 verification.
- **Never allow unbounded accidental disk fill from pull-through:** Pull-through is off or allowlist-gated by default, with optional max-file / quota guardrails.

---

## 3. Constraints

- **License:** Clean-room **MIT** codebase. No source code copied verbatim from ELv2 (`hangar`) or AGPL-3.0 (`gitea-mirror`).
- **Backend stack:** Go (1.24+), `chi` router, **SQLite** via **GORM** (`gorm.io/gorm` with pure-Go SQLite driver or WAL-configured SQLite), `robfig/cron/v3`, `minio-go/v7` (for S3-compatible storage).
- **Frontend stack:** TypeScript, React 19, Vite, Tailwind CSS v4, `motion/react`, `lucide-react`, Geist + system monospace font.
- **UI visual language (`hyprr-web-style`, no shader wave):** Forced dark monochrome zinc (`oklch(0.145 0 0)` / `#09090b`), `.glass` panels, `.matte` controls, `.grid-lines` under a subtle radial mask, **no WebGL/dithered shader wave**, color reserved strictly for status (`emerald` synced/present, `blue` active/pull-through, `amber` upstream_gone/warning, `red` error), `prefers-reduced-motion` respected.

---

## 4. Architectural Approaches Considered

### Dropped: Split Reverse-Proxy Cache + Separate Mirror Daemon
Running an HTTP proxy cache beside an independent mirror worker splits metadata and storage in two: files fetched via pull-through would not appear in the curated library, multi-GB blobs could be stored twice, and archival preservation across both stores becomes fragile.

### Option A: Content-Addressed `BlobStore` + SQLite Snapshots *(Chosen)*
Blobs are stored by SHA-256 digest (`blobs/sha256/<2-hex>/<sha256>`) on either Local FS or S3. SQLite (GORM) maps `(repo, snapshot_commit, file_path) -> blob_sha256`.
- **Trade-offs:** Identical codepath for Local FS and S3; automatic deduplication across revisions and shared files (tokenizers, configs, unchanged GGUF shards); atomic commit semantics; zero extra storage cost when preserving old snapshots against upstream force-pushes or takedowns. Local disk paths are hash-addressed rather than human-browsable folders, so clients consume files via `HF_ENDPOINT` or Deepwell's direct HTTP URLs.

### Option B: Path-Addressed Mirror Tree (`<kind>/<org>/<repo>/<path>`)
Files are stored at their literal Hugging Face paths on Local FS or S3.
- **Trade-offs:** Directly browsable on Local FS without HTTP, but preserving prior versions across upstream updates/force-pushes duplicates large files or risks overwriting known-good weights, S3 atomic swaps are awkward, and deduplication is lost.

**Decision:** **Option A** — inspired by Hangar's content-addressed LFS store and Harbor's registry model. It makes Local FS and S3 interchangeable, supports safe additive snapshots, and cleanly unifies curated mirrors with streaming pull-through.

---

## 5. System Architecture & Core Interfaces

### 5.1 Repository Layout

```text
deepwell/
├── cmd/deepwell/              # CLI entrypoint (serve, version)
├── internal/
│   ├── config/                # YAML + DEEPWELL_* env loading & validation
│   ├── crypto/                # AES-256-GCM secret encryption & token hashing
│   ├── db/                    # GORM SQLite init (WAL, busy_timeout), models, migrations
│   ├── auth/                  # First-admin bootstrap, cookie sessions, scoped dw_ tokens
│   ├── store/                 # BlobStore interface + LocalFS & S3 implementations
│   ├── upstream/              # UpstreamClient (HF Hub search, info, tree, resumable HTTPS)
│   ├── classifier/            # GGUF quant/shard, Engram/PLE, vision/audio, dataset & glob engine
│   ├── mirror/                # Sync engine, resumable worker pool, SSE event hub, GC
│   ├── pullthrough/           # ArtifactResolver (cache hit, tee-stream miss, Range pass-through)
│   ├── scheduler/             # Cron scheduler for periodic mirror refresh
│   ├── hfapi/                 # Hugging Face Hub compatible HTTP endpoints
│   ├── api/                   # Internal REST + SSE API for the Web UI
│   └── web/                   # Embedded Vite production bundle (embed.FS) + SPA fallback
├── web/                       # React + Vite + TypeScript + Tailwind v4 frontend
├── Dockerfile                 # Multi-stage Node + Go -> minimal runtime image
├── docker-compose.yml         # Local FS quickstart + commented S3/MinIO profile
└── docs/superpowers/specs/
```

### 5.2 Core Go Interfaces

```go
package store

type ByteRange struct {
    Start int64 // inclusive
    End   int64 // inclusive; -1 means to EOF
}

type BlobMeta struct {
    Key         string
    Size        int64
    SHA256      string
    ContentType string
}

// BlobStore abstracts Local FS and S3-compatible object storage identically.
type BlobStore interface {
    Open(ctx context.Context, key string, rng *ByteRange) (io.ReadCloser, BlobMeta, error)
    // PutStream writes atomically (temp+rename on FS; multipart upload on S3)
    // while computing SHA-256 and verifying expectedSize when >= 0.
    PutStream(ctx context.Context, key string, r io.Reader, expectedSize int64) (BlobMeta, error)
    // PutFile moves/uploads an already-staged resumable local file into the store.
    PutFile(ctx context.Context, key string, localPath string, expectedSize int64) (BlobMeta, error)
    Stat(ctx context.Context, key string) (BlobMeta, error)
    Delete(ctx context.Context, key string) error
    HealthCheck(ctx context.Context) error
}
```

```go
package upstream

type RepoKind string // "model" | "dataset"

// UpstreamClient talks to huggingface.co (or another HF-compatible hub) over plain HTTPS.
type UpstreamClient interface {
    Search(ctx context.Context, q SearchQuery) (SearchResult, error)
    RepoInfo(ctx context.Context, kind RepoKind, repoID, revision string) (RemoteRepoInfo, error)
    ListTree(ctx context.Context, kind RepoKind, repoID, revision string) ([]RemoteFile, error)
    OpenFile(ctx context.Context, kind RepoKind, repoID, revision, path string, rng *store.ByteRange) (UpstreamStream, error)
}
```

```go
package classifier

// FileClassifier analyzes a repo tree into structured, selectable groups
// and resolves a SelectionSpec into concrete file paths.
type FileClassifier interface {
    Classify(kind upstream.RepoKind, files []upstream.RemoteFile, readme string) ClassifiedTree
    ResolveSelection(tree ClassifiedTree, spec SelectionSpec) SelectionResult
}
```

```go
package pullthrough

// ArtifactResolver sits behind the HF API and transparently unifies
// curated local mirrors with Harbor-style streaming pull-through.
type ArtifactResolver interface {
    // ResolveRepo returns local metadata or performs Phase-1 pull-through metadata fetch.
    ResolveRepo(ctx context.Context, kind upstream.RepoKind, repoID, revision string) (*ResolvedRepo, error)
    // ResolveFile returns a stream for GET/HEAD /{repo}/resolve/{rev}/{path}.
    ResolveFile(ctx context.Context, req ResolveFileRequest) (*ResolvedStream, error)
}
```

---

## 6. Database Schema (SQLite + GORM)

SQLite runs in `WAL` mode with `busy_timeout=10000`, `foreign_keys=ON`, and `SetMaxOpenConns(1)` for serialized writes (or split read/write pools if needed — builder's call, with GORM auto-migrations on startup).

| Model | Key Columns & Purpose |
|---|---|
| `User` | `ID`, `Username` (unique), `PasswordHash` (argon2id/bcrypt), `Role` (`admin`), `CreatedAt` |
| `APIToken` | `ID`, `UserID`, `Name`, `Prefix` (`dw_xxxx`), `TokenHash` (SHA-256), `Scope` (`read` \| `admin`), `ExpiresAt`, `LastUsedAt`, `CreatedAt` |
| `Setting` | `Key` (PK), `Value` (JSON or encrypted blob), `Encrypted` (bool), `UpdatedAt` — holds upstream HF endpoint, encrypted HF token, pull-through config & allowlist globs, anonymous HF read toggle, default sync schedule, concurrency limit, storage display info |
| `Repository` | `ID`, `Kind` (`model` \| `dataset`), `RepoID` (`namespace/name`, unique with `Kind`), `DefaultRevision` (default `main`), `Origin` (`curated` \| `pull_through`), `Status` (`pending` \| `syncing` \| `synced` \| `partial` \| `upstream_gone` \| `upstream_restricted` \| `soft_takedown_review` \| `error`), `LastError`, `ScheduleCron` (nullable override), `SyncEnabled` (bool), `AllowPullThroughUnselected` (bool, default `false`), `SelectionJSON` (serialized `SelectionSpec`), `CardSummary` (pipeline tag, license, tags, gated flag, downloads), `UpstreamSHA`, `LocalSHA`, `TotalSelectedBytes`, `StoredBytes`, `LastSyncedAt`, `CreatedAt`, `UpdatedAt` |
| `RepoRef` | `ID`, `RepositoryID`, `RefName` (`main`, `fp16`, `refs/convert/parquet`, tags — unique with `RepositoryID`), `SnapshotID` (active local snapshot), `PendingSnapshotID` (nullable — set when a soft-takedown commit awaits admin approval), `Tracked` (bool), `CheckedAt`, `UpdatedAt` |
| `Snapshot` | `ID`, `RepositoryID`, `CommitSHA` (unique per repo), `RawInfoJSON` (cached HF API repo payload), `ReadmeContent`, `CreatedAt` |
| `Blob` | `SHA256` (PK), `StorageKey`, `Size`, `ContentType`, `RefCount` (or computed via `FileEntry`), `CreatedAt` |
| `FileEntry` | `ID`, `SnapshotID`, `Path` (unique per snapshot), `Size`, `OID` (HF git/LFS oid), `LFS` (bool), `BlobSHA256` (nullable FK to `Blob`), `State` (`remote` \| `downloading` \| `present` \| `failed`), `Category` (`gguf_weight` \| `gguf_engram` \| `mmproj` \| `vision` \| `audio` \| `safetensors` \| `dataset_data` \| `metadata` \| `other`), `GroupKey` (e.g. `Q4_K_XL`, `engram:Q8_0`, `config:default/split:train`), `ShardIndex`, `ShardTotal`, `Selected` (bool), `UpdatedAt` |
| `SyncJob` | `ID`, `RepositoryID`, `Trigger` (`manual` \| `schedule` \| `pull_through` \| `dry_run`), `Status` (`queued` \| `running` \| `completed` \| `failed` \| `canceled`), `TotalFiles`, `CompletedFiles`, `TotalBytes`, `TransferredBytes`, `CurrentFile`, `ErrorMessage`, `SummaryJSON`, `StartedAt`, `FinishedAt`, `CreatedAt` |
| `ActivityLog` | `ID`, `Level` (`info` \| `warn` \| `error`), `EventType` (`mirror.synced`, `mirror.upstream_gone`, `pullthrough.cached`, `auth.login`, etc.), `RepoID`, `Message`, `MetaJSON`, `CreatedAt` |

---

## 7. Smart Pre-Download File Classifier & Selection Engine

Before downloading any repo, Deepwell fetches its HF repo metadata + recursive file tree (`GET /api/{models|datasets}/{id}/tree/{rev}?recursive=1`) + `README.md` (if present) and classifies every file deterministically:

### 7.1 Classification Rules
1. **GGUF Engram / PLE Files (`gguf_engram`):**
   - Matches files inside `engram/` directories, or filenames containing `engram` / `ple` with `.gguf` or `.gguf_file` extensions (e.g., `engram/Model-engram-Q8_0.gguf_file`, `Model-engram-BF16.gguf`).
   - Extracted quant tag (e.g., `BF16`, `F16`, `Q8_0`, `Q6_K`, `Q5_1`, `Q4_K_M`, `IQ4_NL`, `UD-Q4_K_XL`). Grouped by engram quant so users can pick main weights and engram precision independently!
2. **Multimodal Projectors (`mmproj`):**
   - Matches `*mmproj*.gguf` (e.g., `mmproj-F16.gguf`, `mmproj-BF16.gguf`, `mmproj-Q8_0.gguf`).
   - Presented as a dedicated toggle/picker (auto-suggested when selecting a GGUF quant in a vision/multimodal repo).
3. **GGUF Model Weights (`gguf_weight`):**
   - Matches remaining `.gguf` files.
   - Detects split shards (`-00001-of-00004.gguf` or directory-grouped shards like `UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00004.gguf`).
   - Extracts canonical quant token (`UD-Q4_K_XL`, `IQ4_XS`, `Q4_K_M`, `Q8_0`, `BF16`, `F16`, etc.) and collapses all shards of the same quant into **one selectable group** displaying shard count and combined byte size (e.g. `UD-Q4_K_XL · 4 shards · 24.8 GB`).
4. **Vision / Image / Audio Model Assets (`vision`, `audio`, `safetensors`):**
   - For non-GGUF / multimodal / diffusion / speech models: detects component folders & filenames (`vae/`, `text_encoder*`, `unet/`, `transformer/`, `scheduler/`, `feature_extractor/`, `audio*`, `vocoder/`, `codec/`, `*.safetensors`, `*.onnx`, `*.bin`) and groups them cleanly by component/precision (`fp16`, `bf16`, `fp8`, `full`) so image/audio models have relevant selectable bundles rather than a flat wall of files.
5. **Dataset Configs & Splits (`dataset_data`):**
   - For `dataset` repos: parses `README.md` YAML frontmatter `configs:` (if present) or infers configs/splits from file paths (`<config>/<split>-00000-of-00004.parquet`, `data/train*.parquet`, `*.jsonl`, `*.arrow`, `*.csv`, `*.tar*`).
   - Allows selecting specific configs and splits (e.g., `default / train`, `default / validation`).
6. **Essential Metadata (`metadata`):**
   - `README.md`, `config.json`, `generation_config.json`, `tokenizer.json`, `tokenizer_config.json`, `special_tokens_map.json`, `vocab.*`, `merges.txt`, `chat_template*`, `preprocessor_config.json`, `model.safetensors.index.json`, `dataset_infos.json`, `LICENSE*`.
   - Checked by default whenever any weight/dataset group is chosen, and overridable in Advanced.

### 7.2 Selection Precedence & Persistence

```go
type SelectionSpec struct {
    AllFiles       bool     `json:"all_files"`
    Quants         []string `json:"quants,omitempty"`          // e.g. ["UD-Q4_K_XL", "Q8_0"]
    EngramQuants   []string `json:"engram_quants,omitempty"`   // e.g. ["Q8_0"]
    MMProjFiles    []string `json:"mmproj_files,omitempty"`    // specific mmproj paths or ["*"]
    Components     []string `json:"components,omitempty"`      // vision/audio/safetensor component keys
    DatasetConfigs []string `json:"dataset_configs,omitempty"`
    DatasetSplits  []string `json:"dataset_splits,omitempty"`
    IncludeMeta    bool     `json:"include_meta"`              // default true
    // Advanced overrides
    IncludeGlobs   []string `json:"include_globs,omitempty"`
    ExcludeGlobs   []string `json:"exclude_globs,omitempty"`
    ExplicitAdd    []string `json:"explicit_add,omitempty"`    // ticked individually in tree
    ExplicitRemove []string `json:"explicit_remove,omitempty"` // unticked individually in tree
}
```

Evaluation order:
1. Build candidate set from semantic selectors (`AllFiles` OR union of selected `Quants`, `EngramQuants`, `MMProjFiles`, `Components`, `DatasetConfigs`/`DatasetSplits`, plus `IncludeMeta` if enabled).
2. Add files matching `IncludeGlobs` and `ExplicitAdd`.
3. Subtract files matching `ExcludeGlobs` and `ExplicitRemove`.

Because `SelectionSpec` is stored semantically on `Repository`, future scheduled syncs automatically pick up renamed or newly added shards belonging to the chosen quant/engram/split without manual reconfiguration.

---

## 8. Harbor-Style Streaming Pull-Through & Hugging Face API

### 8.1 Hugging Face Hub HTTP API Surface

Deepwell exposes standard HF Hub routes directly at its root URL (`HF_ENDPOINT=http://deepwell:8080`):

| Endpoint | Methods | Purpose |
|---|---|---|
| `/api/whoami-v2` | `GET` | Token verification for `huggingface_hub` / `hf` CLI |
| `/api/models`, `/api/datasets` | `GET` | List locally mirrored models/datasets (with `search`, `limit`, `filter`) |
| `/api/models/{ns}/{name}` and `/revision/{rev}` | `GET` | Model info JSON (`id`, `sha`, `siblings`, `cardData`, `gguf`, `tags`) — also single-segment `/api/models/{name}` if mirrored |
| `/api/datasets/{ns}/{name}` and `/revision/{rev}` | `GET` | Dataset info JSON |
| `/api/{models\|datasets}/{ns}/{name}/tree/{rev}[/{subpath}]` | `GET` | Recursive or directory tree listing with `oid`, `size`, `lfs` metadata |
| `/api/{models\|datasets}/{ns}/{name}/paths-info/{rev}` | `POST` | Batch metadata lookup for requested paths (used heavily by `huggingface_hub`) |
| `/api/{models\|datasets}/{ns}/{name}/refs` | `GET` | Branches/tags pointing to cached commit SHAs |
| `/{ns}/{name}/resolve/{rev}/{path...}` | `GET`, `HEAD` | Download/stream model file |
| `/datasets/{ns}/{name}/resolve/{rev}/{path...}` | `GET`, `HEAD` | Download/stream dataset file |
| `/{ns}/{name}/raw/{rev}/{path...}` | `GET`, `HEAD` | Raw file alias (same resolver) |

**Critical HF Compatibility Headers & Wire Quirks (Hangar-verified):**
- `ETag`: `"<sha256>"` (quoted, LFS sha256 or git oid)
- `X-Linked-Etag`: `"<sha256>"`
- `X-Linked-Size`: `<bytes>` (omitted on off-origin redirects for files > 50 GB due to `huggingface_hub`'s `MAX_HTTP_DOWNLOAD_SIZE` check)
- `X-Repo-Commit`: `<commit_sha>`
- `Accept-Ranges: bytes`, `Content-Length`, `Content-Range` (for `206`), `Content-Disposition: attachment; filename="..."`, `X-Content-Type-Options: nosniff`; **never** emit `Content-Encoding`.
- **Escaped-path routing:** Split `r.URL.EscapedPath()` on `/` *before* `url.PathUnescape` per segment so encoded refs (`refs%2Fconvert%2Fparquet`) remain intact; also recognize unencoded 3-segment `refs/convert/{name}` and `refs/pr/{N}`.
- **`POST .../paths-info/{rev}`:** Accept both `application/json` (`{"paths": [...]}`) and `application/x-www-form-urlencoded` (`paths` / `paths[]`).
- **UTC timestamps:** Always `YYYY-MM-DDTHH:MM:SS.sssZ` (never `+00:00`).
- **Error headers:** Emit `X-Error-Code` (`RepoNotFound`, `RevisionNotFound`, `EntryNotFound`, `GatedRepo`), `X-Error-Message`, and JSON `{"error": "..."}`. Invalid Bearer token returns `401` with `X-Error-Message: Invalid credentials in Authorization header`.
- **`HEAD` vs `GET` on absent files in partial mirrors:** `HEAD .../resolve/{rev}/{path}` for a file present in the repo tree **always returns `200 OK`** with metadata headers (returning `404` causes `huggingface_hub` to permanently negative-cache the file for that commit SHA). `GET .../resolve/{rev}/{path}` when absent and pull-through is disallowed returns **`409 Conflict`** with `X-Error-Code: EntryNotFound`, `X-Repo-Commit`, and an actionable message.
- **No Xet:** `/api/.../xet-read-token/...` returns `404` and no `X-Xet-*` headers or `xetHash` fields are emitted, guaranteeing `huggingface_hub` uses standard resumable HTTPS.
- **Redirect & Stall Hygiene:** Upstream `CheckRedirect` strips `Authorization`/`Cookie` on scheme or host/port change; read stall timeout applies only while blocked inside upstream `Read()`.

### 8.2 Two-Phase Streaming Pull-Through & Visibility Rules *(Design Calls)*

Pull-through is controlled by settings:
- `pull_through_enabled` (bool, default `false` until toggled on in Settings)
- `pull_through_allowlist` (glob list like `unsloth/*`, `bartowski/*`, or `*`)
- `pull_through_continue_on_disconnect` (bool, default `true`)
- `pull_through_metadata_ttl_seconds` (int, default `3600`; `0` = pin permanently)
- `pull_through_max_file_bytes` (int64, default `0` = unlimited) and `pull_through_max_total_bytes` (int64, default `0` = unlimited)
- `allow_anonymous_pull_through` (bool, default `false`; separate from `allow_anonymous_hf_read`)

**Visibility & Precedence Rules:**
- **HF API file listing (`/api/{models|datasets}/{id}`, `/tree/{rev}`, `/paths-info/{rev}`):** Deepwell dynamically builds `siblings`/tree responses from `Snapshot` + `FileEntry` rather than serving `RawInfoJSON` verbatim:
  - When pull-through does **not** apply to a repo (pull-through disabled, repo not allowlisted, or `origin=curated` with `AllowPullThroughUnselected=false`): expose **only `state=present` files**, so air-gapped clients (`snapshot_download`, `vLLM`, `llama-server -hf`, `datasets.load_dataset`) never encounter ghost entries that `404`.
  - When pull-through **does** apply (`origin=pull_through` allowlisted, or `curated` with `AllowPullThroughUnselected=true`): expose the full snapshot tree and stream-cache requested `remote` files on demand.
- **Revision resolution (`{rev}`):** `ResolveRepo` and `ResolveFile` resolve `{rev}` against `RepoRef.RefName` (supporting `main`, named branches, tags, `refs/convert/parquet`) OR directly against any cached `Snapshot.CommitSHA` (so pinned commits work air-gapped).
- **Authorization boundary:** `allow_anonymous_hf_read` (default `true`) covers reading already-cached repos on LAN. Triggering new pull-through fetches requires either an authenticated `dw_` token or `allow_anonymous_pull_through=true`. Upstream **gated** repos (`gated != false`) are never pulled anonymously.
- **Guardrails (no auto-eviction):** If a pull-through file exceeds `pull_through_max_file_bytes` or would push total `pull_through` storage past `pull_through_max_total_bytes`, Deepwell **passes the stream through to the client without persisting to `BlobStore`** and logs a `warn` activity event. Cached `pull_through` repos are never auto-evicted; admins can promote one to `curated` or manually delete it + run GC.

1. **Phase 1 — Metadata / Tree Request (`/api/models/...`, `/tree/...`, `/paths-info/...`):**
   - Look up `(kind, repoID, rev)` in SQLite (`RepoRef` or `Snapshot.CommitSHA`).
   - **If found locally:**
     - For `curated` repos, pinned commit SHAs, or when `now - ref.CheckedAt <= TTL` (or `TTL == 0`): return local snapshot immediately (zero upstream latency, 100% air-gapped).
     - For `pull_through` refs past TTL: attempt a `singleflight`-coalesced upstream revalidation; if `UpstreamSHA` changed, create a new `Snapshot` (reusing unchanged blobs by SHA-256) and advance `RepoRef`. If upstream is offline/unreachable or returns `404`/`451`, **silently fall back to the cached local `Snapshot`** (marking `upstream_gone` on `404`/`451`).
   - **If missing locally** AND pull-through is enabled, caller is authorized, and `repoID` matches `pull_through_allowlist`:
     - Coalesce concurrent requests via `singleflight` on `(kind, repoID, rev)`.
     - Call `UpstreamClient.RepoInfo` + `ListTree` (rejecting anonymous callers if `gated != false`), classify files, create `Repository` (`origin=pull_through`, `status=partial`) + `Snapshot` + `RepoRef` + `FileEntry` rows (all `state=remote`).
     - Return valid HF JSON immediately (milliseconds, zero weights downloaded yet).
   - Otherwise → `404 Not Found`.

2. **Phase 2 — File Resolve (`GET` / `HEAD` `.../resolve/{rev}/{path}`):**
   - **Local Hit (`FileEntry.State == present`):**
     - `HEAD`: return headers (`Content-Length`, `ETag`, `X-Linked-Etag`, `X-Linked-Size`, `X-Repo-Commit`, `Accept-Ranges: bytes`).
     - `GET`: stream from `BlobStore.Open(ctx, blobKey, rng)` (`200 OK` or `206 Partial Content`).
   - **Local Miss (`remote` or missing repo) + Pull-Through Allowed for this Repo & Caller:**
     - Ensure Phase-1 metadata exists for `(kind, repoID, rev)`.
     - `HEAD`: return metadata headers from `FileEntry` (or upstream `HEAD`) without pulling bytes.
     - Check guardrails (`max_file_bytes`, `max_total_bytes`); if exceeded, stream directly from upstream without caching.
     - **Spool-and-Tail Streaming `GET` (Full or Ranged):**
       - Check an in-process `InFlightHub` keyed by `(repoID, commitSHA, path)`.
       - If no in-flight transfer exists, create a temporary spool file and launch an upstream download goroutine under `context.WithoutCancel(ctx)` (when `pull_through_continue_on_disconnect=true`):
         - Opens upstream HTTPS `GET` from byte 0 via `UpstreamClient.OpenFile`, streams into the spool file while computing SHA-256 on the fly and broadcasting progress notifications to waiting readers (`close(ch)` + replace channel).
         - On verified EOF (size + SHA-256 match), atomically commits via `BlobStore.PutFile`, updates `Blob` + `FileEntry.State = present` + `Repository.StoredBytes`, and unlinks the spool file once all active readers close.
       - Every requesting client (both the initiator and any concurrent coalesced reader) attaches a **`tailReader`** backed by `spoolFile.ReadAt` starting at `rng.Start` (0 for full `GET`, or exact byte offset for `Range: bytes=X-Y`), blocking on the broadcast channel whenever `offset == written` and returning `200 OK` or `206 Partial Content` with **zero wait for the full model to finish**!
       - If guardrails skip caching, stream the requested full or ranged response directly from upstream without spooling.

---

## 9. Scheduled Sync, Resumable Downloads & Takedown Preservation

### 9.1 Resumable Background Worker Pool
- Configurable concurrency (`max_concurrent_downloads`, default `3`).
- Every mirror sync creates a `SyncJob` and downloads selected files whose `State != present`:
  - **Staging & Resume:** Downloads write to `<data_dir>/staging/<job_or_oid>.part`. On retry or server restart, the worker checks existing `.part` file length and sends `Range: bytes=<offset>-` to resume seamlessly. (If upstream rejects range with `200`, restart from byte 0.)
  - **Verification & Commit:** Computes SHA-256 across the complete file, verifies against upstream LFS `oid` (when LFS) and expected `size`, then calls `BlobStore.PutFile` (atomic rename on Local FS; multipart upload on S3) and removes `.part`.
  - **Live Telemetry:** Emits throttled progress updates (every ~250ms) to an in-memory SSE pub/sub hub (`job_id`, `file`, `bytes_done`, `bytes_total`, `speed_bps`, `eta_seconds`) so the UI shows real-time progress without polling.
  - **Cancellation:** Every running job has a `context.CancelFunc` exposed via `POST /api/v1/jobs/{id}/cancel`.

### 9.2 Scheduled Refresh, Archival Safety & Storage Reclamation *(Design Calls)*
- Built-in `robfig/cron/v3` scheduler checks each `Repository` where `SyncEnabled = true` (using per-repo `ScheduleCron` or falling back to global `default_sync_schedule`, e.g., daily or weekly).
- On sync:
  1. Query `UpstreamClient.RepoInfo` & `ListTree`.
  2. **Takedown / Gating Protection:**
     - If upstream returns `404` or `451`: mark `Repository.Status = upstream_gone`, log a `warn` activity event (`"Upstream unavailable — local snapshot preserved"`), **do not delete or overwrite any local `Snapshot`, `FileEntry`, or `Blob`**.
     - If upstream returns `401`/`403`: mark `Repository.Status = upstream_restricted`, log guidance to check/update the HF token, preserve all local data.
  3. **Soft-Takedown Commit Protection:**
     - If `UpstreamSHA` changed and the new tree **removes any previously mirrored, still-selected file**, Deepwell creates the new `Snapshot` and stores it on `RepoRef.PendingSnapshotID`, marks `Repository.Status = soft_takedown_review`, logs a `warn` event, and **keeps `RepoRef.SnapshotID` / `LocalSHA` pinned at the last known-good snapshot** so active clients keep pulling the preserved files. The admin can review the diff in Repo Detail and explicitly click **Approve Advance** or keep pinned.
  4. **Additive Update (normal advance):**
     - If `UpstreamSHA == LocalSHA` and all selected files are `present`: mark job completed ("up to date").
     - If `UpstreamSHA` changed without dropping selected files: create a new `Snapshot`, re-evaluate `SelectionSpec`, **reuse existing `Blob` records** immediately for unchanged `oid`/SHA-256 files (instant zero-copy dedup!), download only new/modified selected files, and advance `RepoRef.SnapshotID` / `LocalSHA`.
- **Selection Narrowing, Snapshot Pruning & Blob GC:**
  - Editing `SelectionSpec` to deselect a quant/file includes an opt-in checkbox `"Detach local blobs for deselected files"` (default off for safety; when enabled, clears `BlobSHA256` and sets `State=remote` on deselected entries of the active snapshot).
  - Repo Detail → **Snapshots** lists historical snapshots with **Pin / Rollback `main`** and **Delete Snapshot** (disallowed on the active snapshot).
  - **Run Unreferenced Blob GC** deletes any `Blob` row and underlying Local FS / S3 object not referenced by any `FileEntry`.

---

## 10. Security, Auth & Secrets

- **First-run setup (Gitea Mirror style):** When `users` table is empty, Web UI redirects to `/setup` to create the admin account (or auto-bootstraps via `DEEPWELL_ADMIN_USER` / `DEEPWELL_ADMIN_PASSWORD` env vars for headless Docker). Registration is enforced server-side (`403 SIGNUP_CLOSED`) as soon as `userCount > 0`.
- **Web UI auth:** `HttpOnly`, `SameSite=Lax` signed session cookie (HMAC-SHA256 using persistent random secret stored in `<data_dir>/master.key` or `DEEPWELL_SECRET_KEY`).
- **HF Client auth:**
  - Setting `allow_anonymous_hf_read` (default `true` for frictionless air-gapped LAN use; toggleable in Settings).
  - Scoped API tokens (`dw_<32-byte-base62>`), displayed once on creation, stored as SHA-256 hash. Accepted via `Authorization: Bearer dw_...` on both HF API (`/api/whoami-v2`, `/api/models/...`, `/resolve/...`) and Deepwell's management REST API. Requests authenticated with a `dw_` token are blocked (`403`) from minting new API tokens (self-escalation guard).
- **Upstream HF Token Encryption & Origin Binding:** Stored in SQLite `settings` encrypted with **AES-256-GCM** using a 32-byte key derived from `DEEPWELL_ENCRYPTION_KEY` (or auto-generated `<data_dir>/master.key` with `0600` permissions). Write-only GET contract (`has_hf_token: bool` only, never plaintext). Changing the configured upstream URL's origin clears/requires re-entering the stored token so it cannot be exfiltrated to a different host.

---

## 11. Web UI Design (`hyprr-web-style`, No Shader Wave)

### 11.1 Visual Language
- **Palette:** Forced dark mode (`#09090b` / `oklch(0.145 0 0)` background, `oklch(0.985 0 0)` foreground, zinc-400 muted text, `white/8–10%` hairline borders).
- **Backdrop:** Subtle 56px `.grid-lines` under a top-centered radial fade mask — **no background shader wave**.
- **Surfaces:** `.glass` frosted panels for primary cards, inspector drawers, and dialogs; `.matte` for buttons, filter pills, tabs, and inputs; solid white primary buttons with dark text.
- **Typography:** Geist for UI headings (`tracking-tight`), system monospace for eyebrows (`tracking-[0.2em] uppercase`), commit SHAs, file sizes, quant tags, and CLI commands.
- **Status color discipline:** Monochrome everywhere except status pills/indicators:
  - Green (`oklch(0.72 0.19 149)`): Synced / Present / Healthy
  - Blue (`oklch(0.68 0.14 250)`): Syncing / Streaming Pull-Through
  - Amber (`oklch(0.79 0.16 84)`): `Upstream Gone (Archived)` / Partial / Restricted
  - Red (`#ef4d4d`): Failed / Error
- **Motion (`motion/react`):** Subtle enter transitions, animated progress bars, smooth tab/drawer switches, ambient pulse dot on active transfers, strictly respecting `useReducedMotion()`.

### 11.2 Navigation & Key Screens

```text
┌─────────────────────────────────────────────────────────────────────────┐
│  [◉ deepwell]    Dashboard  Explore HF  Library  Jobs  Settings   [● 2] │  <- floating pill navbar
└─────────────────────────────────────────────────────────────────────────┘
```

1. **Dashboard (`/`)**
   - 4-cell monochrome **Stats Strip**: Mirrored Repos, Total Stored Size (with Storage backend badge `Local FS` / `S3`), Active Transfers, Protected (`Upstream Gone`) count.
   - **Active Transfers panel** (`.glass`): live SSE cards with file name, quant tag, progress bar, speed (`MB/s`), ETA, Cancel button.
   - **Recent Activity & Sync Health**: chronological log of completed syncs, pull-through cache hits, and takedown alerts.

2. **Explore Hugging Face (`/explore`)**
   - Search bar (supports typing a query like `qwen3 gguf` OR pasting a direct HF URL / `org/repo` ID).
   - Filter pills (`.matte`): `Models` / `Datasets`, quick tags (`GGUF`, `Engram`, `Vision`, `Audio`), sort (`Trending`, `Downloads`, `Updated`).
   - Result cards showing author/name, likes/downloads, pipeline tag, license, and an **"In Deepwell"** green chip if already mirrored. Clicking any card opens the **Inspect & Mirror** flow.

3. **Inspect & Select Modal / Page (`/explore/:kind/:ns/:name` & edit mode on existing repos)**
   ```text
   ┌───────────────────────────────────────────────────────────────────────┐
   │  unsloth/Qwen3-235B-A22B-GGUF                   [Model]  [214 files]  │
   │  ───────────────────────────────────────────────────────────────────  │
   │  GGUF QUANTIZATIONS                                                   │
   │  [x] UD-Q4_K_XL     4 shards    118.4 GB    [Recommended]             │
   │  [ ] Q6_K           6 shards    172.1 GB                              │
   │  [ ] Q8_0           8 shards    228.6 GB                              │
   │                                                                       │
   │  ENGRAM / PLE TABLES                                                  │
   │  [x] engram-Q8_0    1 file       19.2 GB    (engram/...gguf_file)     │
   │  [ ] engram-BF16    1 file       38.4 GB                              │
   │                                                                       │
   │  MULTIMODAL / VISION / AUDIO                                          │
   │  [x] mmproj-BF16.gguf           842 MB                                │
   │                                                                       │
   │  [x] Essential Metadata (README, config, tokenizer — 4.1 MB)          │
   │                                                                       │
   │  ▸ Advanced: File Tree & Include / Exclude Globs (7 of 214 selected)  │
   │    Include globs: [ *.json, ... ]   Exclude globs: [ *imatrix* ]      │
   │    ☑ UD-Q4_K_XL/Qwen3-...-00001-of-00004.gguf              29.6 GB    │
   │    ☑ engram/Qwen3-engram-Q8_0.gguf_file                    19.2 GB    │
   │  ───────────────────────────────────────────────────────────────────  │
   │  Sync schedule: [ Weekly ▾ ]   Selected: 138.4 GB   [ Clone & Sync ]  │
   └───────────────────────────────────────────────────────────────────────┘
   ```

4. **Library (`/library`) & Repo Detail (`/library/:kind/:ns/:name`)**
   - Filterable table/cards of all mirrored models & datasets (filter by kind, origin `curated` vs `pull-through`, status including `Upstream Gone`).
   - **Repo Detail** tabs:
     - **Overview & Use This Model:** Rendered README card + copyable snippets pre-populated with Deepwell's actual URL:
       - `HF_ENDPOINT` + `huggingface-cli` / Python `huggingface_hub`
       - `vLLM` command
       - `llama-server` command — **automatically including `--ple <engram-file>`** when an engram file is mirrored in the repo!
       - Unsloth Studio / `datasets` snippet
     - **Files:** Full file list with status chips (`Present`, `Remote`, `Downloading`), quant/engram badges, direct HTTP download button, and ability to pull an additional file on-demand.
     - **Sync & Selection:** Edit selection rules (with optional *"Detach local blobs for deselected files"* toggle), change cron schedule, **Sync Now**, **Dry Run**, soft-takedown review banner (**Approve Advance** vs keep pinned), **Snapshots** history with Pin/Rollback & Delete Snapshot, and danger-zone repo delete (explicit confirmation required).

5. **Jobs (`/jobs`)**
   - Live running queue + historical jobs table, expandable per-job summary & error details, Retry & Cancel actions.

6. **Settings (`/settings`)**
   - **Upstream & Token:** HF Upstream URL (default `https://huggingface.co`), encrypted HF Token with "Test Connection" button.
   - **Pull-Through Proxy:** Master toggle, allowlist globs (`*`, `unsloth/*`, etc.), `Continue download on client disconnect` toggle, `Allow anonymous pull-through` toggle, metadata revalidation TTL, and optional max-file / max-total-pull-through byte guardrails.
   - **Storage:** Active backend (`Local FS` path or `S3` endpoint/bucket/region/credentials) + health/usage readout + "Run Unreferenced Blob GC" button.
   - **Access & Tokens:** `Allow anonymous HF API reads` toggle + create/revoke `dw_` API tokens.
   - **Default Schedule & Concurrency:** Global sync cron + max concurrent downloads.

---

## 12. Deployment & Configuration

- **Single binary:** `go build ./cmd/deepwell` embeds `web/dist` via `embed.FS`.
- **Docker:** Multi-stage `Dockerfile` (Node 24 + pnpm builds `web/dist`; Go 1.27 builds static binary; `distroless` or `alpine` with `ca-certificates` runtime image) + `docker-compose.yml` mounting `/data` for SQLite + Local FS blobs/staging.
- **Configuration precedence:** Defaults → `deepwell.yaml` (if present) → `DEEPWELL_*` environment variables → UI-mutable runtime settings persisted in SQLite `settings` table (with storage/server-bind settings controlled via config/env for safety).

Key environment variables:
- `DEEPWELL_LISTEN_ADDR` (default `:8080`)
- `DEEPWELL_PUBLIC_URL` (optional, used in UI copy snippets; falls back to request host)
- `DEEPWELL_DATA_DIR` (default `./data`)
- `DEEPWELL_STORAGE_TYPE` (`local` | `s3`, default `local`)
- `DEEPWELL_S3_ENDPOINT`, `DEEPWELL_S3_BUCKET`, `DEEPWELL_S3_REGION`, `DEEPWELL_S3_ACCESS_KEY`, `DEEPWELL_S3_SECRET_KEY`, `DEEPWELL_S3_USE_SSL`
- `DEEPWELL_ENCRYPTION_KEY` (optional 32-byte hex/base64; auto-generated in `<data_dir>/master.key` if unset)
- `DEEPWELL_ADMIN_USER`, `DEEPWELL_ADMIN_PASSWORD` (optional headless bootstrap)

---

## 13. What Is Left to the Builder

- Exact SQLite Go driver choice (`glebarez/sqlite` pure-Go vs `mattn/go-sqlite3`) — prefer pure-Go (`glebarez/sqlite` / `modernc.org/sqlite`) so cross-compilation and Docker builds require zero CGO.
- Internal package/file granularity and helper structures beyond the core interfaces above.
- Exact regex tables for GGUF quant names (must cover standard `llama.cpp`, `bartowski`, and `unsloth` `UD-*` / `IQ*` / `Q*_K_*` / `BF16` / `F16` / `MXFP4` / `TQ*` naming conventions) and unit test fixtures covering real HF repo trees.
- Frontend routing library (`react-router` or `wouter`) and data-fetching setup (`@tanstack/react-query` or lightweight typed fetch + SSE hook).
- Exact Tailwind v4 component decomposition while faithfully applying the `hyprr-web-style` tokens (`.glass`, `.matte`, `.grid-lines`, Geist, status colors only, no shader wave).
