import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useLocation } from "wouter";
import {
  AlertTriangle,
  Check,
  Download,
  GitCommitHorizontal,
  Play,
  RefreshCw,
  RotateCcw,
  Search,
  ShieldAlert,
  Tag,
  Terminal,
  Trash2,
} from "lucide-react";
import {
  api,
  resolveFileDownloadURL,
  type DryRunResult,
  type Label as RepoLabel,
  type RepoDetailResponse,
  type SelectionSpec,
} from "@/lib/api";
import {
  formatBytes,
  formatRelativeTime,
  scheduleLabel,
  shortSHA,
} from "@/lib/format";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { parseSelectionJSON } from "@/lib/selection";
import { useSSE } from "@/lib/sse";
import { FileSelector } from "@/components/FileSelector";
import { LabelBadge } from "@/components/LabelBadge";
import { ModelIcon } from "@/components/ModelIcon";
import { ReadmeRenderer } from "@/components/ReadmeRenderer";
import { RepoName } from "@/components/RepoName";
import { StatusBadge } from "@/components/StatusBadge";
import { UseModelModal, UseModelPanel } from "@/components/UseModelModal";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

interface RepoDetailPageProps {
  id: string;
}

export function RepoDetailPage({ id }: RepoDetailPageProps) {
  const [, setLocation] = useLocation();
  const { lastJobEventAt } = useSSE();

  const [detail, setDetail] = useState<RepoDetailResponse | null>(null);
  const [allLabels, setAllLabels] = useState<RepoLabel[]>([]);
  const [savingLabels, setSavingLabels] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  useDocumentTitle(detail ? `${detail.repo.repo_id} — Library` : "Library");

  const [activeTab, setActiveTab] = useState("overview");
  const [useModalOpen, setUseModalOpen] = useState(false);

  const [fileQuery, setFileQuery] = useState("");
  const [fileStateFilter, setFileStateFilter] = useState("all");
  const [pullingPath, setPullingPath] = useState<string | null>(null);

  const [selection, setSelection] = useState<SelectionSpec>({
    all_files: false,
    include_meta: true,
  });
  const [scheduleCron, setScheduleCron] = useState("");
  const [syncEnabled, setSyncEnabled] = useState(true);
  const [detachDeselected, setDetachDeselected] = useState(false);
  const [allowPullThroughUnselected, setAllowPullThroughUnselected] = useState(false);

  const [savingSelection, setSavingSelection] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [dryRunning, setDryRunning] = useState(false);
  const [dryRunResult, setDryRunResult] = useState<DryRunResult | null>(null);
  const [approving, setApproving] = useState(false);
  const [snapshotBusyId, setSnapshotBusyId] = useState<number | null>(null);

  const [deleteConfirmText, setDeleteConfirmText] = useState("");
  const [deleteBlobs, setDeleteBlobs] = useState(false);
  const [deletingRepo, setDeletingRepo] = useState(false);

  const loadDetail = useCallback(async () => {
    try {
      const [res, lblRes] = await Promise.all([api.getRepo(id), api.listLabels()]);
      setDetail(res);
      setAllLabels(lblRes.items ?? []);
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

  const handleToggleRepoLabel = async (labelId: number) => {
    if (!detail) return;
    setSavingLabels(true);
    setError(null);
    try {
      const currentIds = (detail.repo.labels ?? []).map((l) => l.id);
      const nextIds = currentIds.includes(labelId)
        ? currentIds.filter((x) => x !== labelId)
        : [...currentIds, labelId];
      const res = await api.setRepoLabels(detail.repo.id, nextIds);
      setDetail((prev) => (prev ? { ...prev, repo: res.repo } : prev));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update labels");
    } finally {
      setSavingLabels(false);
    }
  };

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
      setError(err instanceof Error ? err.message : "Failed to save settings");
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
      await api.syncRepo(detail.repo.id);
      setNotice("Sync job queued.");
      await loadDetail();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to start sync");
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
      setDryRunResult(res.dry_run_result ?? null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Dry run failed");
    } finally {
      setDryRunning(false);
    }
  };

  const handleApproveAdvance = async () => {
    if (!detail) return;
    setApproving(true);
    setError(null);
    try {
      await api.approveAdvance(detail.repo.id);
      setNotice("Approved advancing to the pending upstream snapshot.");
      await loadDetail();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Approve failed");
    } finally {
      setApproving(false);
    }
  };

  const handlePullSingleFile = async (path: string) => {
    if (!detail) return;
    setPullingPath(path);
    setError(null);
    try {
      await api.pullSingleFile(detail.repo.id, path);
      setNotice(`Queued download for ${path}.`);
      await loadDetail();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to queue file pull");
    } finally {
      setPullingPath(null);
    }
  };

  const handleRollback = async (snapshotId: number) => {
    if (!detail) return;
    setSnapshotBusyId(snapshotId);
    setError(null);
    try {
      await api.rollbackSnapshot(detail.repo.id, snapshotId);
      setNotice("Active ref rolled back to selected snapshot.");
      await loadDetail();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Rollback failed");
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
      setNotice("Snapshot deleted.");
      await loadDetail();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete snapshot");
    } finally {
      setSnapshotBusyId(null);
    }
  };

  const handleDeleteRepo = async () => {
    if (!detail || deleteConfirmText.trim() !== detail.repo.repo_id) return;
    setDeletingRepo(true);
    setError(null);
    try {
      await api.deleteRepo(detail.repo.id, deleteBlobs);
      setLocation("/library");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete repository");
      setDeletingRepo(false);
    }
  };

  if (loading) {
    return (
      <div className="space-y-4 py-10">
        <div className="h-7 w-72 rounded bg-white/[0.06]" />
        <div className="h-4 w-48 rounded bg-white/[0.04]" />
      </div>
    );
  }

  if (!detail) {
    return (
      <div className="glass rounded-xl p-6">
        <p className="text-sm text-[#ef4d4d]">{error ?? "Repository not found"}</p>
        <Button asChild variant="secondary" size="sm" className="mt-4">
          <Link href="/library">Return to library</Link>
        </Button>
      </div>
    );
  }

  const { repo } = detail;
  const presentCount = detail.files.filter((f) => f.state === "present").length;

  return (
    <div className="min-w-0 space-y-6">
      {/* Unboxed Architectural Header */}
      <div className="flex flex-col gap-4 border-b border-white/[0.08] pb-6 lg:flex-row lg:items-end lg:justify-between">
        <div className="min-w-0 space-y-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary" className="capitalize">
              {repo.kind}
            </Badge>
            <StatusBadge status={repo.status} />
            <Badge variant="outline">
              {repo.origin === "pull_through" ? "Pull-through" : "Curated"}
            </Badge>
            {repo.local_sha && (
              <Badge variant="outline" className="font-mono">
                {shortSHA(repo.local_sha)}
              </Badge>
            )}
          </div>

          <div className="flex items-center gap-3">
            <ModelIcon repoId={repo.repo_id} kind={repo.kind} size="lg" />
            <h1 className="min-w-0">
              <RepoName repoId={repo.repo_id} size="lg" className="flex-wrap" />
            </h1>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {(repo.labels ?? []).map((lbl) => (
              <LabelBadge key={lbl.id} label={lbl} />
            ))}
            <Popover>
              <PopoverTrigger asChild>
                <Button type="button" variant="ghost" size="xs" className="h-6 gap-1 px-2 text-[11px] text-zinc-400">
                  <Tag className="size-3" strokeWidth={1.75} />
                  {(repo.labels?.length ?? 0) > 0 ? "Edit labels" : "Add label"}
                </Button>
              </PopoverTrigger>
              <PopoverContent align="start" className="w-60 p-3">
                <div className="flex items-center justify-between border-b border-white/[0.08] pb-2">
                  <span className="text-xs font-medium text-zinc-200">Assign labels</span>
                  <Link href="/settings" className="text-[11px] text-zinc-400 hover:text-zinc-100">
                    Manage
                  </Link>
                </div>
                {allLabels.length === 0 ? (
                  <p className="pt-2.5 text-xs text-zinc-500">
                    No labels defined yet. Create labels in Settings → Labels.
                  </p>
                ) : (
                  <div className="mt-2 space-y-1.5">
                    {allLabels.map((lbl) => {
                      const assigned = (repo.labels ?? []).some((x) => x.id === lbl.id);
                      return (
                        <label
                          key={lbl.id}
                          className="flex cursor-pointer items-center justify-between gap-2 rounded-md px-1.5 py-1 hover:bg-white/[0.04]"
                        >
                          <span className="flex items-center gap-2">
                            <Checkbox
                              checked={assigned}
                              disabled={savingLabels}
                              onCheckedChange={() => void handleToggleRepoLabel(lbl.id)}
                            />
                            <LabelBadge label={lbl} />
                          </span>
                        </label>
                      );
                    })}
                  </div>
                )}
              </PopoverContent>
            </Popover>
          </div>

          <div className="flex flex-wrap items-center gap-5 text-xs text-zinc-400 tabular-nums">
            <span>
              {presentCount} of {detail.files.length} files stored ({formatBytes(repo.stored_bytes)})
            </span>
            <span>Schedule: {scheduleLabel(repo.schedule_cron, repo.sync_enabled)}</span>
            <span>
              Last sync: {repo.last_synced_at ? formatRelativeTime(repo.last_synced_at) : "Never"}
            </span>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="secondary" size="sm" onClick={() => setUseModalOpen(true)}>
            <Terminal className="size-3.5" strokeWidth={1.75} />
            Use this {repo.kind}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={dryRunning}
            onClick={() => void handleDryRun()}
          >
            <Play className="size-3.5" strokeWidth={1.75} />
            {dryRunning ? "Checking..." : "Dry run"}
          </Button>
          <Button
            type="button"
            size="sm"
            disabled={syncing || repo.status === "syncing"}
            onClick={() => void handleSyncNow()}
          >
            <RefreshCw className="size-3.5" strokeWidth={1.75} />
            Sync now
          </Button>
        </div>
      </div>

      {/* Preservation & Review Banners */}
      {repo.status === "upstream_gone" && (
        <div className="flex items-start gap-3 rounded-xl border border-[#eab308]/30 bg-[#eab308]/10 px-4 py-3.5 text-sm text-[#eab308]">
          <ShieldAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
          <div className="space-y-0.5">
            <p className="font-medium">Upstream removed — local snapshot preserved</p>
            <p className="text-xs text-zinc-300">
              Upstream returned 404 or 451. Locally mirrored blobs remain intact and servable over
              HF_ENDPOINT.
            </p>
          </div>
        </div>
      )}

      {repo.status === "soft_takedown_review" && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#eab308]/30 bg-[#eab308]/10 px-4 py-3.5">
          <div className="flex items-start gap-3 text-sm text-[#eab308]">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
            <div className="space-y-0.5">
              <p className="font-medium">Soft-takedown review required</p>
              <p className="text-xs text-zinc-300">
                A new upstream commit dropped previously mirrored files. The active ref is held at
                the last known-good snapshot until approved.
              </p>
            </div>
          </div>
          <Button
            type="button"
            size="sm"
            disabled={approving}
            onClick={() => void handleApproveAdvance()}
          >
            <Check className="size-3.5" strokeWidth={2} />
            {approving ? "Approving..." : "Approve advance"}
          </Button>
        </div>
      )}

      {notice && (
        <div className="rounded-lg border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-4 py-2.5 text-xs text-[#3ec46d]">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-2.5 text-xs text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Dry-Run Result */}
      {dryRunResult && (
        <div className="glass rounded-xl p-4 space-y-1.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-medium text-zinc-200">Dry-run comparison</span>
            <span className="font-mono text-xs text-zinc-400">
              {shortSHA(dryRunResult.local_sha || "none")} to{" "}
              {shortSHA(dryRunResult.upstream_sha || "none")}
            </span>
          </div>
          <p className="text-xs text-zinc-300 tabular-nums">
            {dryRunResult.up_to_date
              ? "Repository is up to date with upstream."
              : `${dryRunResult.files_to_download.length} file(s) to download (${formatBytes(dryRunResult.bytes_to_download)}), ${dryRunResult.reused_files.length} reused.`}
          </p>
          {dryRunResult.soft_takedown_warning && (
            <p className="text-xs text-[#eab308]">
              Warning: {dryRunResult.dropped_files.length} previously mirrored file(s) are missing
              upstream.
            </p>
          )}
        </div>
      )}

      {/* Detail Tabs */}
      <Tabs value={activeTab} onValueChange={setActiveTab}>
        <TabsList>
          <TabsTrigger value="overview">Overview &amp; Use</TabsTrigger>
          <TabsTrigger value="files">Files ({detail.files.length})</TabsTrigger>
          <TabsTrigger value="selection">Selection &amp; Policy</TabsTrigger>
          <TabsTrigger value="snapshots">Snapshots ({detail.snapshots.length})</TabsTrigger>
        </TabsList>

        {/* Overview Tab */}
        <TabsContent value="overview" className="space-y-8">
          <section className="space-y-3">
            <div>
              <h2 className="text-sm font-medium text-zinc-100">Client commands</h2>
              <p className="text-xs text-zinc-400">
                Pre-filled with your DeepWell endpoint and mirrored files.
              </p>
            </div>
            <UseModelPanel repo={repo} files={detail.files} publicUrl={detail.public_url} />
          </section>

          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-sm font-medium text-zinc-100">README.md</h2>
            </div>
            {detail.readme ? (
              <ReadmeRenderer
                content={detail.readme}
                baseResolveUrl={`${(detail.public_url || window.location.origin).replace(/\/+$/, "")}${repo.kind === "dataset" ? "/datasets" : ""}/${repo.repo_id}/resolve/${encodeURIComponent(repo.default_revision || "main")}`}
              />
            ) : (
              <p className="text-xs text-zinc-500">No README cached for this snapshot.</p>
            )}
          </section>
        </TabsContent>

        {/* Files Tab */}
        <TabsContent value="files" className="space-y-4">
          <div className="flex flex-col gap-2 sm:flex-row">
            <div className="relative flex-1">
              <Search
                className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-zinc-500"
                strokeWidth={1.75}
              />
              <Input
                value={fileQuery}
                onChange={(e) => setFileQuery(e.target.value)}
                placeholder="Filter files by path..."
                className="pl-9 font-mono text-xs"
              />
            </div>
            <Select value={fileStateFilter} onValueChange={setFileStateFilter}>
              <SelectTrigger className="w-full sm:w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All states</SelectItem>
                <SelectItem value="present">Stored</SelectItem>
                <SelectItem value="remote">Remote</SelectItem>
                <SelectItem value="downloading">Downloading</SelectItem>
                <SelectItem value="failed">Failed</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="border-t border-white/[0.08]">
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead>Path</TableHead>
                  <TableHead>Category</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead>Size</TableHead>
                  <TableHead className="text-right">Action</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filteredFiles.map((file) => {
                  const downloadURL = resolveFileDownloadURL(
                    detail.public_url,
                    repo.kind,
                    repo.repo_id,
                    repo.default_revision || "main",
                    file.path,
                  );
                  return (
                    <TableRow key={file.id}>
                      <TableCell className="max-w-md truncate font-mono text-xs text-zinc-200">
                        {file.path}
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline" className="font-mono text-[10px]">
                          {file.category || "other"}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        <StatusBadge status={file.state} appearance="inline" />
                      </TableCell>
                      <TableCell className="font-mono text-xs text-zinc-400 tabular-nums">
                        {formatBytes(file.size)}
                      </TableCell>
                      <TableCell className="text-right">
                        {file.state === "present" ? (
                          <Button asChild variant="secondary" size="xs">
                            <a href={downloadURL} download>
                              <Download className="size-3" strokeWidth={1.75} />
                              Download
                            </a>
                          </Button>
                        ) : (
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            disabled={pullingPath === file.path}
                            onClick={() => void handlePullSingleFile(file.path)}
                          >
                            {pullingPath === file.path ? "Queueing..." : "Pull file"}
                          </Button>
                        )}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </div>
        </TabsContent>

        {/* Selection & Policy Tab */}
        <TabsContent value="selection">
          <FileSelector
            tree={detail.classified}
            selection={selection}
            onChange={setSelection}
            scheduleCron={scheduleCron}
            syncEnabled={syncEnabled}
            onScheduleChange={(cron, enabled) => {
              setScheduleCron(cron);
              setSyncEnabled(enabled);
            }}
            submitLabel="Save policy"
            submitting={savingSelection}
            onSubmit={() => void handleSaveSelection()}
            showDetachOption
            detachDeselected={detachDeselected}
            onDetachDeselectedChange={setDetachDeselected}
            showAllowPullThroughOption
            allowPullThroughUnselected={allowPullThroughUnselected}
            onAllowPullThroughUnselectedChange={setAllowPullThroughUnselected}
          />
        </TabsContent>

        {/* Snapshots & Danger Zone Tab */}
        <TabsContent value="snapshots" className="space-y-10">
          <section className="space-y-3">
            <div className="space-y-1">
              <h2 className="flex items-center gap-2 text-sm font-medium text-zinc-100">
                <GitCommitHorizontal className="size-4 text-zinc-400" strokeWidth={1.75} />
                Captured snapshots
              </h2>
              <p className="text-xs text-zinc-400">
                Historical commits preserved in SQLite. Roll back the active ref or remove old
                snapshots before running storage GC.
              </p>
            </div>

            <div className="border-t border-white/[0.08]">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead>Commit SHA</TableHead>
                    <TableHead>Status</TableHead>
                    <TableHead>Captured</TableHead>
                    <TableHead className="text-right">Actions</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {detail.snapshots.map((snap) => {
                    const isActive = activeRef?.snapshot_id === snap.id;
                    const isPending = activeRef?.pending_snapshot_id === snap.id;
                    return (
                      <TableRow key={snap.id}>
                        <TableCell className="font-mono text-xs text-zinc-200">
                          {shortSHA(snap.commit_sha)}
                        </TableCell>
                        <TableCell>
                          {isActive && <Badge variant="success">Active</Badge>}
                          {isPending && <Badge variant="warning">Pending review</Badge>}
                          {!isActive && !isPending && <Badge variant="outline">Historical</Badge>}
                        </TableCell>
                        <TableCell className="text-xs text-zinc-400 tabular-nums">
                          {formatRelativeTime(snap.created_at)}
                        </TableCell>
                        <TableCell className="text-right">
                          {!isActive && (
                            <div className="inline-flex items-center gap-1.5">
                              <Button
                                type="button"
                                variant="secondary"
                                size="xs"
                                disabled={snapshotBusyId === snap.id}
                                onClick={() => void handleRollback(snap.id)}
                              >
                                <RotateCcw className="size-3" strokeWidth={1.75} />
                                Rollback
                              </Button>
                              <Button
                                type="button"
                                variant="destructive"
                                size="xs"
                                disabled={snapshotBusyId === snap.id}
                                onClick={() => void handleDeleteSnapshot(snap.id)}
                              >
                                <Trash2 className="size-3" strokeWidth={1.75} />
                                Delete
                              </Button>
                            </div>
                          )}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          </section>

          <section className="max-w-xl space-y-4 border-t border-[#ef4d4d]/25 pt-6">
            <div className="space-y-1">
              <h2 className="text-sm font-medium text-[#ef4d4d]">Delete repository</h2>
              <p className="text-xs text-zinc-400">
                Type <span className="font-mono text-zinc-200">{repo.repo_id}</span> to confirm
                removing this mirror from DeepWell.
              </p>
            </div>

            <label className="flex cursor-pointer items-center gap-2.5 text-xs text-zinc-300">
              <Checkbox
                checked={deleteBlobs}
                onCheckedChange={(v) => setDeleteBlobs(Boolean(v))}
              />
              <span>Run storage GC immediately to remove unreferenced blobs</span>
            </label>

            <div className="flex flex-col gap-2 sm:flex-row">
              <Input
                value={deleteConfirmText}
                onChange={(e) => setDeleteConfirmText(e.target.value)}
                placeholder={repo.repo_id}
                className="font-mono text-xs"
              />
              <Button
                type="button"
                variant="destructive"
                disabled={deletingRepo || deleteConfirmText.trim() !== repo.repo_id}
                onClick={() => void handleDeleteRepo()}
              >
                <Trash2 className="size-3.5" strokeWidth={1.75} />
                {deletingRepo ? "Deleting..." : "Delete repository"}
              </Button>
            </div>
          </section>
        </TabsContent>
      </Tabs>

      <UseModelModal
        open={useModalOpen}
        onClose={() => setUseModalOpen(false)}
        repo={repo}
        files={detail.files}
        publicUrl={detail.public_url}
      />
    </div>
  );
}
