import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useLocation } from "wouter";
import { motion, useReducedMotion } from "motion/react";
import {
  AlertTriangle,
  ArrowLeft,
  CheckCircle2,
  Download,
  FileText,
  GitCommitHorizontal,
  History,
  Play,
  RefreshCw,
  RotateCcw,
  Search,
  ShieldAlert,
  Terminal,
  Trash2,
} from "lucide-react";
import {
  api,
  APIError,
  resolveFileDownloadURL,
  type DryRunResult,
  type RepoDetailResponse,
  type SelectionSpec,
} from "../lib/api";
import {
  formatBytes,
  formatRelativeTime,
  scheduleLabel,
  shortSHA,
} from "../lib/format";
import { parseSelectionJSON } from "../lib/selection";
import { useSSE } from "../lib/sse";
import { FileSelector } from "../components/FileSelector";
import { StatusBadge } from "../components/StatusBadge";
import { UseModelModal, UseModelPanel } from "../components/UseModelModal";

type DetailTab = "overview" | "files" | "sync";

interface RepoDetailPageProps {
  id: string;
}

export function RepoDetailPage({ id }: RepoDetailPageProps) {
  const reducedMotion = useReducedMotion();
  const [, setLocation] = useLocation();
  const { lastJobEventAt } = useSSE();

  const [detail, setDetail] = useState<RepoDetailResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [activeTab, setActiveTab] = useState<DetailTab>("overview");
  const [useModalOpen, setUseModalOpen] = useState(false);

  // Files tab filters
  const [fileQuery, setFileQuery] = useState("");
  const [fileStateFilter, setFileStateFilter] = useState<string>("all");
  const [pullingPath, setPullingPath] = useState<string | null>(null);

  // Selection editor state
  const [selection, setSelection] = useState<SelectionSpec>({
    all_files: false,
    include_meta: true,
  });
  const [scheduleCron, setScheduleCron] = useState("");
  const [syncEnabled, setSyncEnabled] = useState(true);
  const [detachDeselected, setDetachDeselected] = useState(false);
  const [allowPullThroughUnselected, setAllowPullThroughUnselected] = useState(false);

  // Actions state
  const [savingSelection, setSavingSelection] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [dryRunning, setDryRunning] = useState(false);
  const [dryRunResult, setDryRunResult] = useState<DryRunResult | null>(null);
  const [approving, setApproving] = useState(false);
  const [snapshotBusyId, setSnapshotBusyId] = useState<number | null>(null);

  // Danger zone delete
  const [deleteConfirmText, setDeleteConfirmText] = useState("");
  const [deleteBlobs, setDeleteBlobs] = useState(false);
  const [deletingRepo, setDeletingRepo] = useState(false);

  const loadDetail = useCallback(async () => {
    try {
      const res = await api.getRepo(id);
      setDetail(res);
      setSelection(parseSelectionJSON(res.repo.selection_json, res.classified));
      setScheduleCron(res.repo.schedule_cron ?? "");
      setSyncEnabled(res.repo.sync_enabled);
      setAllowPullThroughUnselected(res.repo.allow_pull_through_unselected);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load repository");
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void loadDetail();
  }, [loadDetail, lastJobEventAt]);

  const activeRef = useMemo(() => {
    if (!detail) return null;
    return (
      detail.refs.find((r) => r.ref_name === detail.repo.default_revision) ??
      detail.refs[0] ??
      null
    );
  }, [detail]);

  const filteredFiles = useMemo(() => {
    const q = fileQuery.trim().toLowerCase();
    return (detail?.files ?? []).filter((f) => {
      if (fileStateFilter !== "all" && f.state !== fileStateFilter) return false;
      if (q && !f.path.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [detail?.files, fileQuery, fileStateFilter]);

  const handleSaveSelection = async () => {
    if (!detail) return;
    setSavingSelection(true);
    setError(null);
    setNotice(null);
    try {
      await api.updateRepo(detail.repo.id, {
        selection,
        schedule_cron: syncEnabled && scheduleCron ? scheduleCron : null,
        clear_schedule_cron: !syncEnabled || !scheduleCron,
        sync_enabled: syncEnabled,
        allow_pull_through_unselected: allowPullThroughUnselected,
        detach_deselected: detachDeselected,
      });
      setDetachDeselected(false);
      setNotice("Selection and sync policy saved.");
      await loadDetail();
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to update selection");
    } finally {
      setSavingSelection(false);
    }
  };

  const handleSyncNow = async () => {
    if (!detail) return;
    setSyncing(true);
    setError(null);
    setNotice(null);
    try {
      await api.syncRepo(detail.repo.id, { dry_run: false });
      setNotice("Sync job queued. Live progress is streaming in Jobs.");
      await loadDetail();
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to start sync");
    } finally {
      setSyncing(false);
    }
  };

  const handleDryRun = async () => {
    if (!detail) return;
    setDryRunning(true);
    setError(null);
    try {
      const res = await api.syncRepo(detail.repo.id, { dry_run: true });
      if (res.dry_run_result) {
        setDryRunResult(res.dry_run_result);
      }
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Dry run failed");
    } finally {
      setDryRunning(false);
    }
  };

  const handleApproveAdvance = async () => {
    if (!detail) return;
    setApproving(true);
    setError(null);
    setNotice(null);
    try {
      await api.approveAdvance(detail.repo.id);
      setNotice("Approved advancing to the pending upstream snapshot.");
      await loadDetail();
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to approve advance");
    } finally {
      setApproving(false);
    }
  };

  const handlePullSingleFile = async (filePath: string) => {
    if (!detail) return;
    setPullingPath(filePath);
    setError(null);
    try {
      await api.pullSingleFile(detail.repo.id, filePath);
      setNotice(`Queued download for ${filePath}.`);
      await loadDetail();
    } catch (err) {
      setError(err instanceof APIError ? err.message : `Failed to pull ${filePath}`);
    } finally {
      setPullingPath(null);
    }
  };

  const handleRollbackSnapshot = async (snapshotId: number) => {
    if (!detail) return;
    setSnapshotBusyId(snapshotId);
    setError(null);
    try {
      await api.rollbackSnapshot(detail.repo.id, snapshotId);
      setNotice(`Rolled back active ref to snapshot #${snapshotId}.`);
      await loadDetail();
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Rollback failed");
    } finally {
      setSnapshotBusyId(null);
    }
  };

  const handleDeleteSnapshot = async (snapshotId: number) => {
    if (!detail) return;
    setSnapshotBusyId(snapshotId);
    setError(null);
    try {
      await api.deleteSnapshot(detail.repo.id, snapshotId);
      setNotice(`Deleted snapshot #${snapshotId}. Run Blob GC in Settings to reclaim unreferenced storage.`);
      await loadDetail();
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to delete snapshot");
    } finally {
      setSnapshotBusyId(null);
    }
  };

  const handleDeleteRepo = async () => {
    if (!detail || deleteConfirmText !== detail.repo.repo_id) return;
    setDeletingRepo(true);
    setError(null);
    try {
      await api.deleteRepo(detail.repo.id, deleteBlobs);
      setLocation("/library");
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to delete repository");
      setDeletingRepo(false);
    }
  };

  if (loading) {
    return (
      <div className="space-y-4">
        <div className="glass h-36 animate-pulse rounded-2xl" />
        <div className="glass h-72 animate-pulse rounded-2xl" />
      </div>
    );
  }

  if (!detail) {
    return (
      <div className="glass rounded-2xl p-6">
        <p className="font-mono text-xs uppercase tracking-[0.2em] text-[#ef4d4d]">
          Not Found
        </p>
        <p className="mt-2 text-sm text-zinc-300">{error ?? "Repository not found."}</p>
        <Link
          href="/library"
          className="matte mt-4 inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs text-zinc-200"
        >
          <ArrowLeft className="size-3.5" strokeWidth={1.75} />
          Back to Library
        </Link>
      </div>
    );
  }

  const { repo, snapshots, files, classified, readme, public_url } = detail;
  const presentCount = files.filter((f) => f.state === "present").length;

  return (
    <motion.div
      initial={reducedMotion ? false : { opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.22, ease: "easeOut" }}
      className="space-y-6"
    >
      {/* Breadcrumb */}
      <Link
        href="/library"
        className="inline-flex items-center gap-1.5 font-mono text-xs text-zinc-400 transition-colors hover:text-white"
      >
        <ArrowLeft className="size-3.5" strokeWidth={1.75} />
        Back to Library
      </Link>

      {/* Takedown / Soft-Takedown Safety Banners */}
      {repo.status === "upstream_gone" && (
        <div className="flex flex-wrap items-start gap-3 rounded-2xl border border-[#eab308]/35 bg-[#eab308]/10 p-4">
          <ShieldAlert className="mt-0.5 size-5 shrink-0 text-[#eab308]" strokeWidth={1.75} />
          <div className="flex-1">
            <p className="font-mono text-xs font-semibold uppercase tracking-[0.15em] text-[#eab308]">
              Upstream Gone — Archived Safely
            </p>
            <p className="mt-1 text-sm text-zinc-200">
              Hugging Face returned 404/451 for this repository. Every mirrored snapshot and blob has been preserved intact and remains servable over{" "}
              <span className="font-mono text-white">HF_ENDPOINT</span>.
            </p>
          </div>
        </div>
      )}

      {repo.status === "upstream_restricted" && (
        <div className="flex flex-wrap items-start gap-3 rounded-2xl border border-[#eab308]/35 bg-[#eab308]/10 p-4">
          <AlertTriangle className="mt-0.5 size-5 shrink-0 text-[#eab308]" strokeWidth={1.75} />
          <div className="flex-1">
            <p className="font-mono text-xs font-semibold uppercase tracking-[0.15em] text-[#eab308]">
              Upstream Restricted (401/403) — Local Snapshot Preserved
            </p>
            <p className="mt-1 text-sm text-zinc-200">
              Upstream now requires authentication or gating approval. Update your HF token in{" "}
              <Link href="/settings" className="text-white underline">
                Settings
              </Link>{" "}
              to resume refreshes. Existing local files remain unaffected.
            </p>
          </div>
        </div>
      )}

      {repo.status === "soft_takedown_review" && (
        <div className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-[#eab308]/40 bg-[#eab308]/12 p-4">
          <div className="flex items-start gap-3">
            <ShieldAlert className="mt-0.5 size-5 shrink-0 text-[#eab308]" strokeWidth={1.75} />
            <div>
              <p className="font-mono text-xs font-semibold uppercase tracking-[0.15em] text-[#eab308]">
                Soft Takedown Review — Active Snapshot Pinned
              </p>
              <p className="mt-1 text-sm text-zinc-200">
                Upstream pushed commit{" "}
                <span className="font-mono text-white">{shortSHA(repo.upstream_sha)}</span>{" "}
                which removes one or more previously mirrored selected files. Deepwell kept{" "}
                <span className="font-mono text-white">{repo.default_revision}</span> pinned at{" "}
                <span className="font-mono text-white">{shortSHA(repo.local_sha)}</span> so clients are never broken.
              </p>
            </div>
          </div>
          <button
            type="button"
            disabled={approving}
            onClick={() => void handleApproveAdvance()}
            className="inline-flex h-10 shrink-0 items-center gap-2 rounded-xl bg-white px-4 text-xs font-medium text-zinc-950 transition-opacity hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            <CheckCircle2 className="size-4" strokeWidth={2} />
            {approving ? "Approving..." : "Approve Advance"}
          </button>
        </div>
      )}

      {/* Header Card */}
      <div className="glass rounded-2xl p-6">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <StatusBadge status={repo.status} size="md" />
              <StatusBadge status={repo.origin} hideDot size="md" />
              <span className="rounded-full border border-white/10 bg-white/[0.04] px-2.5 py-0.5 font-mono text-[11px] uppercase text-zinc-300">
                {repo.kind}
              </span>
            </div>

            <h1 className="mt-2.5 break-all font-mono text-xl font-semibold tracking-tight text-white sm:text-2xl">
              {repo.repo_id}
            </h1>

            <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-xs text-zinc-400">
              <span className="inline-flex items-center gap-1.5">
                <GitCommitHorizontal className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                local {shortSHA(repo.local_sha)}
              </span>
              {repo.upstream_sha && repo.upstream_sha !== repo.local_sha && (
                <span className="text-[#eab308]">
                  upstream {shortSHA(repo.upstream_sha)}
                </span>
              )}
              <span>
                {formatBytes(repo.stored_bytes)} stored ({presentCount}/{files.length} files present)
              </span>
              <span>
                schedule: {scheduleLabel(repo.schedule_cron, repo.sync_enabled)}
              </span>
              <span>synced {formatRelativeTime(repo.last_synced_at)}</span>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => setUseModalOpen(true)}
              className="matte inline-flex h-10 items-center gap-2 rounded-xl px-4 text-sm font-medium text-zinc-100 cursor-pointer"
            >
              <Terminal className="size-4" strokeWidth={1.75} />
              Use {repo.kind === "dataset" ? "Dataset" : "Model"}
            </button>
            <button
              type="button"
              disabled={syncing || repo.status === "syncing"}
              onClick={() => void handleSyncNow()}
              className="inline-flex h-10 items-center gap-2 rounded-xl bg-white px-4 text-sm font-medium text-zinc-950 transition-opacity hover:opacity-90 disabled:opacity-50 cursor-pointer"
            >
              <RefreshCw
                className={`size-4 ${syncing ? "animate-spin" : ""}`}
                strokeWidth={1.75}
              />
              Sync Now
            </button>
          </div>
        </div>
      </div>

      {/* Notifications */}
      {notice && (
        <div className="rounded-2xl border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-4 py-3 text-sm text-[#3ec46d]">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-2xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Tabs */}
      <div className="flex flex-wrap items-center gap-1.5" role="tablist">
        {(
          [
            { id: "overview", label: "Overview & Use" },
            { id: "files", label: `Files (${files.length})` },
            { id: "sync", label: `Sync & Selection · Snapshots (${snapshots.length})` },
          ] as const
        ).map((tab) => (
          <button
            key={tab.id}
            type="button"
            role="tab"
            aria-selected={activeTab === tab.id}
            onClick={() => setActiveTab(tab.id)}
            className="matte rounded-xl px-4 py-2 text-sm font-medium text-zinc-300 cursor-pointer"
          >
            {tab.label}
          </button>
        ))}
      </div>

      {/* TAB 1: Overview & Use */}
      {activeTab === "overview" && (
        <div className="space-y-6">
          <section className="glass rounded-2xl p-6">
            <div className="mb-4 flex items-center justify-between gap-2">
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  Air-Gapped &amp; LAN Consumption
                </p>
                <h2 className="mt-0.5 text-lg font-medium tracking-tight text-white">
                  Use This {repo.kind === "dataset" ? "Dataset" : "Model"}
                </h2>
              </div>
              <span className="font-mono text-xs text-zinc-500">
                {public_url || window.location.origin}
              </span>
            </div>

            <UseModelPanel
              publicUrl={public_url}
              kind={repo.kind}
              repoId={repo.repo_id}
              revision={repo.default_revision}
              files={files}
            />
          </section>

          <section className="glass rounded-2xl p-6">
            <div className="mb-4 flex items-center gap-2.5">
              <div className="flex size-8 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <FileText className="size-4 text-zinc-300" strokeWidth={1.75} />
              </div>
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  Repository Card
                </p>
                <h2 className="text-base font-medium text-white">README.md</h2>
              </div>
            </div>

            {readme ? (
              <pre className="max-h-[480px] overflow-auto whitespace-pre-wrap rounded-xl border border-white/[0.08] bg-black/40 p-4 font-mono text-xs leading-relaxed text-zinc-300">
                {readme}
              </pre>
            ) : (
              <p className="py-6 text-center font-mono text-xs text-zinc-500">
                No README.md cached for the active snapshot.
              </p>
            )}
          </section>
        </div>
      )}

      {/* TAB 2: Files */}
      {activeTab === "files" && (
        <section className="glass space-y-4 rounded-2xl p-5">
          <div className="flex flex-wrap items-center gap-2.5">
            <div className="relative flex-1 min-w-[200px]">
              <Search
                className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-zinc-500"
                strokeWidth={1.75}
              />
              <input
                type="text"
                value={fileQuery}
                onChange={(e) => setFileQuery(e.target.value)}
                placeholder="Filter files by path..."
                className="matte-input w-full rounded-xl py-2 pr-3 pl-9 font-mono text-xs text-white placeholder:text-zinc-500"
              />
            </div>

            <div className="flex items-center gap-1.5">
              {(["all", "present", "remote", "downloading", "failed"] as const).map((st) => (
                <button
                  key={st}
                  type="button"
                  aria-selected={fileStateFilter === st}
                  onClick={() => setFileStateFilter(st)}
                  className="matte rounded-full px-3 py-1 font-mono text-[11px] capitalize text-zinc-300 cursor-pointer"
                >
                  {st}
                </button>
              ))}
            </div>
          </div>

          <div className="overflow-x-auto rounded-xl border border-white/[0.08] bg-black/30">
            <table className="w-full text-left font-mono text-xs">
              <thead className="border-b border-white/[0.08] bg-white/[0.02] text-[11px] uppercase tracking-[0.12em] text-zinc-500">
                <tr>
                  <th className="px-4 py-2.5">Path</th>
                  <th className="px-3 py-2.5">Category</th>
                  <th className="px-3 py-2.5">State</th>
                  <th className="px-3 py-2.5 text-right">Size</th>
                  <th className="px-4 py-2.5 text-right">Action</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-white/[0.05]">
                {filteredFiles.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                      No files match the current filter.
                    </td>
                  </tr>
                ) : (
                  filteredFiles.map((file) => {
                    const dlUrl = resolveFileDownloadURL(
                      public_url,
                      repo.kind,
                      repo.repo_id,
                      repo.default_revision,
                      file.path,
                    );
                    return (
                      <tr key={file.id} className="hover:bg-white/[0.02]">
                        <td className="max-w-md truncate px-4 py-2.5 text-zinc-200" title={file.path}>
                          {file.path}
                        </td>
                        <td className="px-3 py-2.5">
                          <span className="rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 text-[10px] text-zinc-400">
                            {file.category}
                          </span>
                          {file.category === "gguf_engram" && (
                            <span className="ml-1.5 rounded border border-[#5b9cf3]/30 bg-[#5b9cf3]/10 px-1.5 py-0.5 text-[10px] text-[#5b9cf3]">
                              --ple
                            </span>
                          )}
                        </td>
                        <td className="px-3 py-2.5">
                          <StatusBadge status={file.state} />
                        </td>
                        <td className="px-3 py-2.5 text-right text-zinc-400">
                          {formatBytes(file.size)}
                        </td>
                        <td className="px-4 py-2.5 text-right">
                          {file.state === "present" ? (
                            <a
                              href={dlUrl}
                              className="matte inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] text-zinc-200"
                            >
                              <Download className="size-3" strokeWidth={1.75} />
                              Download
                            </a>
                          ) : (
                            <button
                              type="button"
                              disabled={pullingPath === file.path || file.state === "downloading"}
                              onClick={() => void handlePullSingleFile(file.path)}
                              className="matte inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] text-zinc-200 disabled:opacity-45 cursor-pointer"
                            >
                              <Play className="size-3" strokeWidth={1.75} />
                              {pullingPath === file.path ? "Pulling..." : "Pull File"}
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {/* TAB 3: Sync & Selection + Snapshots + Danger Zone */}
      {activeTab === "sync" && (
        <div className="space-y-6">
          {/* Dry-run preview panel */}
          {dryRunResult && (
            <section className="glass rounded-2xl border-[#5b9cf3]/30 p-5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-[#5b9cf3]">
                    Dry Run Preview
                  </p>
                  <p className="mt-1 font-mono text-xs text-zinc-300">
                    local {shortSHA(dryRunResult.local_sha)} → upstream{" "}
                    {shortSHA(dryRunResult.upstream_sha)}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setDryRunResult(null)}
                  className="font-mono text-xs text-zinc-400 hover:text-white cursor-pointer"
                >
                  Dismiss
                </button>
              </div>

              {dryRunResult.soft_takedown_warning && (
                <div className="mt-3 rounded-xl border border-[#eab308]/35 bg-[#eab308]/10 px-3.5 py-2.5 text-xs text-[#eab308]">
                  Warning: Upstream drops {dryRunResult.dropped_files.length} previously mirrored file(s). A sync will hold your active ref at the last good snapshot for review.
                </div>
              )}

              <div className="mt-4 grid grid-cols-1 gap-3 font-mono text-xs sm:grid-cols-3">
                <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3">
                  <span className="text-zinc-500">To Download</span>
                  <p className="mt-1 text-base font-semibold text-white">
                    {dryRunResult.files_to_download.length} files (
                    {formatBytes(dryRunResult.bytes_to_download)})
                  </p>
                </div>
                <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3">
                  <span className="text-zinc-500">Reused (Dedup)</span>
                  <p className="mt-1 text-base font-semibold text-[#3ec46d]">
                    {dryRunResult.reused_files.length} files
                  </p>
                </div>
                <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3">
                  <span className="text-zinc-500">Dropped Upstream</span>
                  <p className="mt-1 text-base font-semibold text-[#eab308]">
                    {dryRunResult.dropped_files.length} files
                  </p>
                </div>
              </div>
            </section>
          )}

          {/* File Selector in Edit Mode */}
          <FileSelector
            tree={classified}
            selection={selection}
            onSelectionChange={setSelection}
            scheduleCron={scheduleCron}
            onScheduleCronChange={setScheduleCron}
            syncEnabled={syncEnabled}
            onSyncEnabledChange={setSyncEnabled}
            submitLabel="Save Selection"
            submitting={savingSelection}
            onSubmit={() => void handleSaveSelection()}
            secondaryAction={{
              label: dryRunning ? "Running Dry Run..." : "Dry Run Sync",
              loading: dryRunning,
              onClick: () => void handleDryRun(),
            }}
            showDetachOption
            detachDeselected={detachDeselected}
            onDetachDeselectedChange={setDetachDeselected}
            showAllowPullThroughOption
            allowPullThroughUnselected={allowPullThroughUnselected}
            onAllowPullThroughUnselectedChange={setAllowPullThroughUnselected}
          />

          {/* Snapshots History */}
          <section className="glass rounded-2xl p-6">
            <div className="mb-4 flex items-center gap-2.5">
              <div className="flex size-8 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <History className="size-4 text-zinc-300" strokeWidth={1.75} />
              </div>
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  Immutable Revisions
                </p>
                <h2 className="text-base font-medium text-white">Snapshots</h2>
              </div>
            </div>

            {snapshots.length === 0 ? (
              <p className="font-mono text-xs text-zinc-500">No snapshots recorded yet.</p>
            ) : (
              <div className="divide-y divide-white/[0.06]">
                {snapshots.map((snap) => {
                  const isActive = activeRef?.snapshot_id === snap.id;
                  const isPending = activeRef?.pending_snapshot_id === snap.id;
                  return (
                    <div
                      key={snap.id}
                      className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
                    >
                      <div className="flex flex-wrap items-center gap-2.5 font-mono text-xs">
                        <span className="text-white">{shortSHA(snap.commit_sha)}</span>
                        <span className="text-zinc-500">#{snap.id}</span>
                        {isActive && (
                          <span className="rounded-full border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-2 py-0.5 text-[10px] text-[#3ec46d]">
                            active ({activeRef?.ref_name})
                          </span>
                        )}
                        {isPending && (
                          <span className="rounded-full border border-[#eab308]/35 bg-[#eab308]/10 px-2 py-0.5 text-[10px] text-[#eab308]">
                            pending review
                          </span>
                        )}
                        <span className="text-zinc-500">
                          {formatRelativeTime(snap.created_at)}
                        </span>
                      </div>

                      <div className="flex items-center gap-2">
                        {!isActive && (
                          <button
                            type="button"
                            disabled={snapshotBusyId === snap.id}
                            onClick={() => void handleRollbackSnapshot(snap.id)}
                            className="matte inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 font-mono text-[11px] text-zinc-200 disabled:opacity-45 cursor-pointer"
                          >
                            <RotateCcw className="size-3" strokeWidth={1.75} />
                            Pin / Rollback
                          </button>
                        )}
                        {!isActive && (
                          <button
                            type="button"
                            disabled={snapshotBusyId === snap.id}
                            onClick={() => void handleDeleteSnapshot(snap.id)}
                            className="matte inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 font-mono text-[11px] text-zinc-400 hover:border-[#ef4d4d]/40 hover:text-[#ef4d4d] disabled:opacity-45 cursor-pointer"
                          >
                            <Trash2 className="size-3" strokeWidth={1.75} />
                            Delete
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </section>

          {/* Danger Zone */}
          <section className="glass rounded-2xl border-[#ef4d4d]/25 p-6">
            <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-[#ef4d4d]">
              Danger Zone
            </p>
            <h2 className="mt-1 text-base font-medium text-white">
              Delete Repository Mirror
            </h2>
            <p className="mt-1 text-xs text-zinc-400">
              Removes this repository and its snapshot metadata from Deepwell. Type{" "}
              <span className="font-mono text-zinc-200">{repo.repo_id}</span> below to confirm.
            </p>

            <div className="mt-4 space-y-3">
              <label className="flex items-center gap-2.5 text-xs text-zinc-300 cursor-pointer">
                <input
                  type="checkbox"
                  checked={deleteBlobs}
                  onChange={(e) => setDeleteBlobs(e.target.checked)}
                  className="size-4 rounded border-white/20 bg-white/5 accent-white"
                />
                Also run unreferenced blob cleanup immediately after deleting
              </label>

              <div className="flex flex-wrap items-center gap-2.5">
                <input
                  type="text"
                  value={deleteConfirmText}
                  onChange={(e) => setDeleteConfirmText(e.target.value)}
                  placeholder={repo.repo_id}
                  className="matte-input h-10 flex-1 min-w-[220px] rounded-xl px-3.5 font-mono text-xs text-white placeholder:text-zinc-600"
                />
                <button
                  type="button"
                  disabled={deleteConfirmText !== repo.repo_id || deletingRepo}
                  onClick={() => void handleDeleteRepo()}
                  className="inline-flex h-10 items-center gap-2 rounded-xl border border-[#ef4d4d]/40 bg-[#ef4d4d]/15 px-4 text-xs font-medium text-[#ef4d4d] transition-colors hover:bg-[#ef4d4d]/25 disabled:opacity-40 cursor-pointer"
                >
                  <Trash2 className="size-3.5" strokeWidth={1.75} />
                  {deletingRepo ? "Deleting..." : "Delete Repository"}
                </button>
              </div>
            </div>
          </section>
        </div>
      )}

      {/* Quick Use Modal */}
      <UseModelModal
        open={useModalOpen}
        onClose={() => setUseModalOpen(false)}
        publicUrl={public_url}
        kind={repo.kind}
        repoId={repo.repo_id}
        revision={repo.default_revision}
        files={files}
      />
    </motion.div>
  );
}
