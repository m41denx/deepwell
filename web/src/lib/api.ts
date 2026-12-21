import type { RepoKind } from "./format";

export type FileCategory =
  | "gguf_weight"
  | "gguf_engram"
  | "mmproj"
  | "strata"
  | "basalt"
  | "dspark"
  | "vision"
  | "audio"
  | "safetensors"
  | "dataset_data"
  | "metadata"
  | "other";

export type RepoOrigin = "curated" | "pull_through";

export type RepoStatus =
  | "pending"
  | "syncing"
  | "synced"
  | "partial"
  | "upstream_gone"
  | "upstream_restricted"
  | "soft_takedown_review"
  | "error";

export type FileState = "remote" | "downloading" | "present" | "failed";

export type JobTrigger = "manual" | "schedule" | "pull_through" | "dry_run";
export type JobStatus = "queued" | "running" | "paused" | "completed" | "failed" | "canceled";
export type JobPhase =
  | "queued"
  | "resolving"
  | "downloading"
  | "verifying"
  | "storing"
  | "finalizing"
  | "paused"
  | "completed"
  | "failed"
  | "canceled"
  | "";

export type GlobalSyncPolicy = "per_repo" | "manual_only";

export interface Label {
  id: number;
  name: string;
  color: string;
  description: string;
  created_at?: string;
}

export interface User {
  id: number;
  username: string;
  role: string;
  created_at?: string;
}

export interface AuthStatus {
  needs_setup: boolean;
  authenticated: boolean;
  user?: User;
}

export interface APIToken {
  id: number;
  user_id: number;
  name: string;
  prefix: string;
  scope: "read" | "admin";
  expires_at?: string | null;
  last_used_at?: string | null;
  created_at: string;
}

export interface CreateTokenRequest {
  name: string;
  scope: "read" | "admin";
  expires_in_days?: number;
}

export interface CreateTokenResult {
  rawToken: string;
  token?: APIToken;
}

export interface CardSummary {
  pipeline_tag?: string;
  license?: string;
  tags?: string[];
  gated?: boolean;
  downloads?: number;
  likes?: number;
  last_modified?: string;
}

export interface Repository {
  id: number;
  kind: RepoKind;
  repo_id: string;
  default_revision: string;
  origin: RepoOrigin;
  status: RepoStatus;
  last_error: string;
  schedule_cron: string | null;
  sync_enabled: boolean;
  allow_pull_through_unselected: boolean;
  selection_json: string;
  card_summary: string;
  upstream_sha: string;
  local_sha: string;
  total_selected_bytes: number;
  stored_bytes: number;
  last_synced_at: string | null;
  labels?: Label[];
  created_at: string;
  updated_at: string;
}

export interface RepoRef {
  id: number;
  repository_id: number;
  ref_name: string;
  snapshot_id: number;
  pending_snapshot_id: number | null;
  tracked: boolean;
  checked_at: string | null;
  updated_at: string;
}

export interface Snapshot {
  id: number;
  repository_id: number;
  commit_sha: string;
  raw_info_json?: string;
  readme_content?: string;
  created_at: string;
}

export interface FileEntry {
  id: number;
  snapshot_id: number;
  path: string;
  size: number;
  oid: string;
  lfs: boolean;
  blob_sha256: string | null;
  state: FileState;
  category: FileCategory;
  group_key: string;
  shard_index: number;
  shard_total: number;
  selected: boolean;
  updated_at: string;
}

export interface SyncJob {
  id: number;
  repository_id: number;
  repository?: Repository;
  trigger: JobTrigger;
  status: JobStatus;
  phase?: JobPhase;
  total_files: number;
  completed_files: number;
  total_bytes: number;
  transferred_bytes: number;
  current_file: string;
  error_message: string;
  summary_json: string;
  started_at: string | null;
  finished_at: string | null;
  created_at: string;
}

export interface ActivityLog {
  id: number;
  level: "info" | "warn" | "error";
  event_type: string;
  repo_id: string;
  message: string;
  meta_json: string;
  created_at: string;
}

export interface ProgressEvent {
  job_id: number;
  repository_id: number;
  repo_id: string;
  phase?: JobPhase;
  file: string;
  bytes_done: number;
  bytes_total: number;
  completed_files: number;
  total_files: number;
  speed_bps: number;
  eta_seconds: number;
}

export interface StorageBreakdown {
  storage_type: string;
  path?: string;
  disk_available: boolean;
  disk_total_bytes: number;
  disk_free_bytes: number;
  models_bytes: number;
  datasets_bytes: number;
  other_bytes: number;
}

export interface StorageStatsResponse {
  storage: StorageBreakdown;
  public_url: string;
}

export interface DashboardStats {
  total_repos: number;
  models_count: number;
  datasets_count: number;
  stored_bytes: number;
  active_jobs: number;
  protected_count: number;
  storage_type: string;
  storage?: StorageBreakdown;
}

export interface DashboardResponse {
  stats: DashboardStats;
  active_jobs: SyncJob[];
  recent_activity: ActivityLog[];
  public_url?: string;
}

export interface RemoteRepo {
  id: string;
  kind: RepoKind;
  author: string;
  likes: number;
  downloads: number;
  pipeline_tag: string;
  tags: string[];
  last_modified: string;
  private: boolean;
  gated: boolean;
  license: string;
  num_parameters?: number;
}

export interface RemoteRepoInfo {
  id: string;
  kind: RepoKind;
  sha: string;
  private: boolean;
  gated: boolean;
  pipeline_tag: string;
  tags: string[];
  card_data?: Record<string, unknown>;
  downloads: number;
  likes: number;
  last_modified: string;
}

export interface ClassifiedFile {
  path: string;
  size: number;
  oid?: string;
  lfs: boolean;
  category: FileCategory;
  group_key?: string;
  quant?: string;
  shard_index?: number;
  shard_total?: number;
}

export interface QuantGroup {
  name: string;
  files: string[];
  total_size: number;
  shard_count: number;
  recommended: boolean;
}

export interface EngramGroup {
  name: string;
  files: string[];
  total_size: number;
}

export interface MMProjGroup {
  path: string;
  name: string;
  size: number;
}

export interface ComponentGroup {
  key: string;
  label: string;
  category: FileCategory;
  files: string[];
  total_size: number;
}

export interface DatasetGroup {
  config: string;
  split: string;
  files: string[];
  total_size: number;
}

export interface ClassifiedTree {
  kind: string;
  files: ClassifiedFile[];
  quants: QuantGroup[];
  engrams: EngramGroup[];
  mmprojs: MMProjGroup[];
  components: ComponentGroup[];
  datasets: DatasetGroup[];
  metadata_files: string[];
  metadata_size: number;
  total_size: number;
}

export interface SelectionSpec {
  all_files: boolean;
  quants?: string[];
  engram_quants?: string[];
  mmproj_files?: string[];
  components?: string[];
  dataset_configs?: string[];
  dataset_splits?: string[];
  include_meta: boolean;
  include_globs?: string[];
  exclude_globs?: string[];
  explicit_add?: string[];
  explicit_remove?: string[];
}

export interface ExploreSearchResponse {
  items: RemoteRepo[];
  mirrored_ids: string[];
}

export interface InspectResponse {
  info: RemoteRepoInfo;
  tree: ClassifiedTree;
  readme?: string;
  existing_repo?: Repository | null;
}

export interface CreateRepoRequest {
  kind: RepoKind;
  repo_id: string;
  revision?: string;
  selection: SelectionSpec;
  schedule_cron?: string | null;
  sync_enabled: boolean;
  allow_pull_through_unselected?: boolean;
  start_sync: boolean;
}

export interface UpdateRepoRequest {
  selection?: SelectionSpec;
  schedule_cron?: string | null;
  clear_schedule_cron?: boolean;
  sync_enabled?: boolean;
  allow_pull_through_unselected?: boolean;
  detach_deselected?: boolean;
}

export interface DryRunResult {
  repo_id: string;
  local_sha: string;
  upstream_sha: string;
  commit_changed: boolean;
  up_to_date: boolean;
  files_to_download: string[];
  reused_files: string[];
  dropped_files: string[];
  soft_takedown_warning: boolean;
  bytes_to_download: number;
  total_selected_files: number;
  total_selected_bytes: number;
}

export interface RepoDetailResponse {
  repo: Repository;
  refs: RepoRef[];
  snapshots: Snapshot[];
  files: FileEntry[];
  classified: ClassifiedTree;
  readme: string;
  public_url: string;
}

export interface SettingsResponse {
  upstream_url: string;
  has_hf_token: boolean;
  hf_token_preview: string;
  pull_through_enabled: boolean;
  pull_through_allowlist: string[];
  pull_through_continue_on_disconnect: boolean;
  pull_through_metadata_ttl_seconds: number;
  pull_through_max_file_bytes: number;
  pull_through_max_total_bytes: number;
  allow_anonymous_hf_read: boolean;
  allow_anonymous_pull_through: boolean;
  default_sync_schedule: string;
  global_sync_policy: GlobalSyncPolicy;
  max_concurrent_downloads: number;
  max_concurrent_jobs: number;
  max_parallel_threads: number;
  download_speed_limit_mbps: number;
  storage_type: string;
  storage_healthy: boolean;
  public_url: string;
}

export interface SettingsPatchRequest {
  upstream_url?: string;
  hf_token?: string | null;
  pull_through_enabled?: boolean;
  pull_through_allowlist?: string[];
  pull_through_continue_on_disconnect?: boolean;
  pull_through_metadata_ttl_seconds?: number;
  pull_through_max_file_bytes?: number;
  pull_through_max_total_bytes?: number;
  allow_anonymous_hf_read?: boolean;
  allow_anonymous_pull_through?: boolean;
  default_sync_schedule?: string;
  global_sync_policy?: GlobalSyncPolicy;
  max_concurrent_downloads?: number;
  max_concurrent_jobs?: number;
  max_parallel_threads?: number;
  download_speed_limit_mbps?: number;
}

export interface TestUpstreamResponse {
  ok: boolean;
  user?: string;
  error?: string;
}

export interface GCResult {
  deleted_blobs: number;
  freed_bytes: number;
}

export class APIError extends Error {
  status: number;
  code?: string;

  constructor(status: number, message: string, code?: string) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.code = code;
  }
}

let onUnauthorizedCallback: (() => void) | null = null;

export function setUnauthorizedHandler(cb: (() => void) | null): void {
  onUnauthorizedCallback = cb;
}

async function request<T>(
  path: string,
  init: RequestInit = {},
  options: { skipUnauthorizedHook?: boolean } = {},
): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body !== undefined && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  headers.set("Accept", "application/json");

  const res = await fetch(path, {
    credentials: "same-origin",
    ...init,
    headers,
  });

  if (res.status === 401 && !options.skipUnauthorizedHook && onUnauthorizedCallback) {
    onUnauthorizedCallback();
  }

  if (res.status === 204) {
    return undefined as T;
  }

  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = text;
    }
  }

  if (!res.ok) {
    const obj = parsed && typeof parsed === "object" ? (parsed as Record<string, unknown>) : null;
    const msg =
      (typeof obj?.error === "string" && obj.error) ||
      (typeof obj?.message === "string" && obj.message) ||
      (typeof parsed === "string" && parsed.trim()) ||
      `Request failed (${res.status})`;
    const code = typeof obj?.code === "string" ? obj.code : undefined;
    throw new APIError(res.status, msg, code);
  }

  return parsed as T;
}

function buildQuery(params: Record<string, string | number | boolean | undefined | null>): string {
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== "") {
      sp.set(k, String(v));
    }
  }
  const qs = sp.toString();
  return qs ? `?${qs}` : "";
}

export const api = {
  // Auth
  getAuthStatus(): Promise<AuthStatus> {
    return request<AuthStatus>("/api/v1/auth/status", {}, { skipUnauthorizedHook: true });
  },

  setupAdmin(username: string, password: string): Promise<{ user: User }> {
    return request<{ user: User }>(
      "/api/v1/auth/setup",
      {
        method: "POST",
        body: JSON.stringify({ username, password }),
      },
      { skipUnauthorizedHook: true },
    );
  },

  login(username: string, password: string): Promise<{ user: User }> {
    return request<{ user: User }>(
      "/api/v1/auth/login",
      {
        method: "POST",
        body: JSON.stringify({ username, password }),
      },
      { skipUnauthorizedHook: true },
    );
  },

  logout(): Promise<void> {
    return request<void>("/api/v1/auth/logout", { method: "POST" }, { skipUnauthorizedHook: true });
  },

  // Dashboard
  getDashboard(): Promise<DashboardResponse> {
    return request<DashboardResponse>("/api/v1/dashboard");
  },

  // Explore HF
  searchExplore(params: {
    q?: string;
    kind?: RepoKind;
    filter?: string;
    num_parameters?: string;
    sort?: string;
    limit?: number;
  }): Promise<ExploreSearchResponse> {
    return request<ExploreSearchResponse>(`/api/v1/explore/search${buildQuery(params)}`);
  },

  inspectUpstream(params: {
    kind: RepoKind;
    repo_id: string;
    revision?: string;
  }): Promise<InspectResponse> {
    return request<InspectResponse>(
      `/api/v1/explore/inspect${buildQuery({
        kind: params.kind,
        repo_id: params.repo_id,
        revision: params.revision || "main",
      })}`,
    );
  },

  // Repositories
  listRepos(params: {
    kind?: string;
    status?: string;
    origin?: string;
    label?: string;
    q?: string;
  } = {}): Promise<{ items: Repository[] }> {
    return request<{ items: Repository[] }>(`/api/v1/repos${buildQuery(params)}`);
  },

  createRepo(payload: CreateRepoRequest): Promise<{ repo: Repository; job?: SyncJob }> {
    return request<{ repo: Repository; job?: SyncJob }>("/api/v1/repos", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  getRepo(id: number | string): Promise<RepoDetailResponse> {
    return request<RepoDetailResponse>(`/api/v1/repos/${encodeURIComponent(String(id))}`);
  },

  updateRepo(id: number | string, payload: UpdateRepoRequest): Promise<{ repo: Repository }> {
    return request<{ repo: Repository }>(`/api/v1/repos/${encodeURIComponent(String(id))}`, {
      method: "PATCH",
      body: JSON.stringify(payload),
    });
  },

  syncRepo(
    id: number | string,
    options: { dry_run?: boolean } = {},
  ): Promise<{ job?: SyncJob; dry_run_result?: DryRunResult }> {
    return request<{ job?: SyncJob; dry_run_result?: DryRunResult }>(
      `/api/v1/repos/${encodeURIComponent(String(id))}/sync`,
      {
        method: "POST",
        body: JSON.stringify({ dry_run: Boolean(options.dry_run) }),
      },
    );
  },

  approveAdvance(id: number | string): Promise<{ repo: Repository }> {
    return request<{ repo: Repository }>(
      `/api/v1/repos/${encodeURIComponent(String(id))}/approve-advance`,
      { method: "POST" },
    );
  },

  rollbackSnapshot(repoId: number | string, snapshotId: number): Promise<{ repo: Repository }> {
    return request<{ repo: Repository }>(
      `/api/v1/repos/${encodeURIComponent(String(repoId))}/snapshots/${snapshotId}/rollback`,
      { method: "POST" },
    );
  },

  deleteSnapshot(repoId: number | string, snapshotId: number): Promise<void> {
    return request<void>(
      `/api/v1/repos/${encodeURIComponent(String(repoId))}/snapshots/${snapshotId}`,
      { method: "DELETE" },
    );
  },

  pullSingleFile(repoId: number | string, filePath: string): Promise<{ job: SyncJob }> {
    return request<{ job: SyncJob }>(
      `/api/v1/repos/${encodeURIComponent(String(repoId))}/files/pull`,
      {
        method: "POST",
        body: JSON.stringify({ path: filePath }),
      },
    );
  },

  deleteRepo(id: number | string, deleteBlobs = false): Promise<void> {
    return request<void>(
      `/api/v1/repos/${encodeURIComponent(String(id))}${buildQuery({ delete_blobs: deleteBlobs })}`,
      { method: "DELETE" },
    );
  },

  setRepoLabels(id: number | string, labelIds: number[]): Promise<{ repo: Repository }> {
    return request<{ repo: Repository }>(
      `/api/v1/repos/${encodeURIComponent(String(id))}/labels`,
      {
        method: "PUT",
        body: JSON.stringify({ label_ids: labelIds }),
      },
    );
  },

  // Labels
  listLabels(): Promise<{ items: Label[] }> {
    return request<{ items: Label[] }>("/api/v1/labels");
  },

  createLabel(payload: { name: string; color: string; description?: string }): Promise<{ label: Label }> {
    return request<{ label: Label }>("/api/v1/labels", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  updateLabel(
    id: number,
    payload: { name?: string; color?: string; description?: string },
  ): Promise<{ label: Label }> {
    return request<{ label: Label }>(`/api/v1/labels/${id}`, {
      method: "PATCH",
      body: JSON.stringify(payload),
    });
  },

  deleteLabel(id: number): Promise<void> {
    return request<void>(`/api/v1/labels/${id}`, { method: "DELETE" });
  },

  // Jobs
  listJobs(limit = 50): Promise<{ items: SyncJob[] }> {
    return request<{ items: SyncJob[] }>(`/api/v1/jobs${buildQuery({ limit })}`);
  },

  clearRecentJobs(): Promise<{ deleted: number }> {
    return request<{ deleted: number }>("/api/v1/jobs/recent", { method: "DELETE" });
  },

  pauseJob(id: number): Promise<{ job: SyncJob }> {
    return request<{ job: SyncJob }>(`/api/v1/jobs/${id}/pause`, { method: "POST" });
  },

  resumeJob(id: number): Promise<{ job: SyncJob }> {
    return request<{ job: SyncJob }>(`/api/v1/jobs/${id}/resume`, { method: "POST" });
  },

  cancelJob(id: number): Promise<{ job: SyncJob }> {
    return request<{ job: SyncJob }>(`/api/v1/jobs/${id}/cancel`, { method: "POST" });
  },

  retryJob(id: number): Promise<{ job: SyncJob }> {
    return request<{ job: SyncJob }>(`/api/v1/jobs/${id}/retry`, { method: "POST" });
  },

  // Activity Log
  listActivity(params: {
    category?: string;
    level?: string;
    q?: string;
    limit?: number;
  } = {}): Promise<{ items: ActivityLog[] }> {
    return request<{ items: ActivityLog[] }>(`/api/v1/activity${buildQuery(params)}`);
  },

  // Settings
  getSettings(): Promise<SettingsResponse> {
    return request<SettingsResponse>("/api/v1/settings");
  },

  updateSettings(patch: SettingsPatchRequest): Promise<SettingsResponse> {
    return request<SettingsResponse>("/api/v1/settings", {
      method: "PATCH",
      body: JSON.stringify(patch),
    });
  },

  testUpstream(): Promise<TestUpstreamResponse> {
    return request<TestUpstreamResponse>("/api/v1/settings/test-upstream", {
      method: "POST",
    });
  },

  // API Tokens
  async listTokens(): Promise<APIToken[]> {
    const res = await request<{ items?: APIToken[]; tokens?: APIToken[] } | APIToken[]>(
      "/api/v1/tokens",
    );
    if (Array.isArray(res)) return res;
    return res.items ?? res.tokens ?? [];
  },

  async createToken(payload: CreateTokenRequest): Promise<CreateTokenResult> {
    const res = await request<Record<string, unknown>>("/api/v1/tokens", {
      method: "POST",
      body: JSON.stringify(payload),
    });
    const rawToken =
      (typeof res.raw_token === "string" && res.raw_token) ||
      (typeof res.plain_token === "string" && res.plain_token) ||
      (typeof res.token === "string" && res.token) ||
      (typeof res.secret === "string" && res.secret) ||
      "";
    const tokenObj =
      (res.item && typeof res.item === "object" ? (res.item as APIToken) : undefined) ||
      (res.api_token && typeof res.api_token === "object" ? (res.api_token as APIToken) : undefined) ||
      (res.token && typeof res.token === "object" ? (res.token as APIToken) : undefined);
    return { rawToken, token: tokenObj };
  },

  revokeToken(id: number): Promise<void> {
    return request<void>(`/api/v1/tokens/${id}`, { method: "DELETE" });
  },

  // Storage
  getStorageStats(): Promise<StorageStatsResponse> {
    return request<StorageStatsResponse>("/api/v1/storage/stats");
  },

  runGC(): Promise<GCResult> {
    return request<GCResult>("/api/v1/storage/gc", { method: "POST" });
  },
};

export function parseCardSummary(raw: string | null | undefined): CardSummary {
  if (!raw) return {};
  try {
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? (parsed as CardSummary) : {};
  } catch {
    return {};
  }
}

export function resolveFileDownloadURL(
  publicUrl: string,
  kind: RepoKind,
  repoId: string,
  revision: string,
  filePath: string,
): string {
  const base = (publicUrl || window.location.origin).replace(/\/+$/, "");
  const prefix = kind === "dataset" ? `/datasets/${repoId}` : `/${repoId}`;
  const encodedPath = filePath
    .split("/")
    .map((seg) => encodeURIComponent(seg))
    .join("/");
  return `${base}${prefix}/resolve/${encodeURIComponent(revision || "main")}/${encodedPath}`;
}
