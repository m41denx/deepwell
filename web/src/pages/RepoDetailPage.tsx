import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useLocation } from "wouter";
import {
  AlertTriangle,
  ArrowLeft,
  Check,
  Download,
  GitCommitHorizontal,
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
  resolveFileDownloadURL,
  type DryRunResult,
  type RepoDetailResponse,
  type SelectionSpec,
} from "@/lib/api";
import {
  formatBytes,
  formatRelativeTime,
  scheduleLabel,
  shortSHA,
} from "@/lib/format";
import { parseSelectionJSON } from "@/lib/selection";
import { useSSE } from "@/lib/sse";
import { FileSelector } from "@/components/FileSelector";
import { StatusBadge } from "@/components/StatusBadge";
import { UseModelModal, UseModelPanel } from "@/components/UseModelModal";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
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
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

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
    return <Card className="p-8 text-center text-sm text-zinc-400">Loading repository...</Card>;
  }

  if (!detail) {
    return (
      <Card className="p-6">
        <p className="text-sm text-[#ef4d4d]">{error ?? "Repository not found"}</p>
        <Button asChild variant="secondary" size="sm" className="mt-4">
          <Link href="/library">Back to Library</Link>
        </Button>
      </Card>
    );
  }

  const { repo } = detail;
  const presentCount = detail.files.filter((f) => f.state === "present").length;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Button asChild variant="ghost" size="sm" className="-ml-2 text-zinc-400">
          <Link href="/library">
            <ArrowLeft className="size-3.5" strokeWidth={1.75} />
            Back to Library
          </Link>
        </Button>

        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="secondary" size="sm" onClick={() => setUseModalOpen(true)}>
            <Terminal className="size-3.5" strokeWidth={1.75} />
            Use this {repo.kind}
          </Button>
          <Button
            type="button"
            variant="secondary"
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

      {/* Header Summary Card */}
      <Card>
        <CardContent className="p-5">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{repo.kind}</Badge>
            <StatusBadge status={repo.status} />
            <Badge variant="outline">
              {repo.origin === "pull_through" ? "pull-through" : "curated"}
            </Badge>
            {repo.local_sha && <Badge variant="outline">{shortSHA(repo.local_sha)}</Badge>}
          </div>

          <h1 className="mt-2.5 break-all font-mono text-lg font-semibold text-white sm:text-xl">
            {repo.repo_id}
          </h1>

          <div className="mt-2 flex flex-wrap items-center gap-4 font-mono text-xs text-zinc-400 tabular-nums">
            <span>
              {presentCount}/{detail.files.length} files stored ({formatBytes(repo.stored_bytes)})
            </span>
            <span>schedule: {scheduleLabel(repo.schedule_cron, repo.sync_enabled)}</span>
            <span>
              last sync: {repo.last_synced_at ? formatRelativeTime(repo.last_synced_at) : "never"}
            </span>
          </div>
        </CardContent>
      </Card>

      {/* Takedown / Preservation Banners */}
      {repo.status === "upstream_gone" && (
        <div className="flex items-start gap-3 rounded-lg border border-[#eab308]/35 bg-[#eab308]/10 px-4 py-3 text-sm text-[#eab308]">
          <ShieldAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
          <div>
            <p className="font-medium">Upstream unavailable — local snapshot preserved</p>
            <p className="mt-0.5 text-xs text-zinc-300">
              Upstream returned 404/451. All locally mirrored blobs remain intact and servable via
              HF_ENDPOINT.
            </p>
          </div>
        </div>
      )}

      {repo.status === "soft_takedown_review" && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-[#eab308]/35 bg-[#eab308]/10 px-4 py-3">
          <div className="flex items-start gap-3 text-sm text-[#eab308]">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
            <div>
              <p className="font-medium">Soft-takedown review required</p>
              <p className="mt-0.5 text-xs text-zinc-300">
                A new upstream commit dropped previously mirrored selected files. The active ref is
                held at the last known-good snapshot until you approve advancing.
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

      {/* Dry-run diff card */}
      {dryRunResult && (
        <Card>
          <CardHeader className="pb-2">
            <CardTitle>Dry-run result</CardTitle>
            <CardDescription className="font-mono">
              local {shortSHA(dryRunResult.local_sha || "none")} → upstream{" "}
              {shortSHA(dryRunResult.upstream_sha || "none")}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-1.5 font-mono text-xs text-zinc-300">
            <p>
              Status:{" "}
              {dryRunResult.up_to_date
                ? "Up to date"
                : `${dryRunResult.files_to_download.length} files to download (${formatBytes(dryRunResult.bytes_to_download)}), ${dryRunResult.reused_files.length} reused`}
            </p>
            {dryRunResult.soft_takedown_warning && (
              <p className="text-[#eab308]">
                Warning: {dryRunResult.dropped_files.length} previously mirrored file(s) dropped
                upstream.
              </p>
            )}
          </CardContent>
        </Card>
      )}

      {/* Detail Tabs */}
      <Tabs value={activeTab} onValueChange={setActiveTab}>
        <TabsList>
          <TabsTrigger value="overview">Overview &amp; Use</TabsTrigger>
          <TabsTrigger value="files">Files ({detail.files.length})</TabsTrigger>
          <TabsTrigger value="sync">Sync, Selection &amp; Snapshots</TabsTrigger>
        </TabsList>

        {/* Overview Tab */}
        <TabsContent value="overview" className="space-y-4">
          <Card>
            <CardHeader className="pb-3">
              <CardTitle>Use this {repo.kind}</CardTitle>
              <CardDescription>
                Copyable commands pre-filled with your Deepwell endpoint and mirrored files.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <UseModelPanel repo={repo} files={detail.files} publicUrl={detail.public_url} />
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="pb-3">
              <CardTitle>Model / Dataset Card (README.md)</CardTitle>
            </CardHeader>
            <CardContent>
              {detail.readme ? (
                <pre className="max-h-[480px] overflow-auto rounded-lg border border-white/[0.08] bg-[#070709] p-4 font-mono text-xs leading-relaxed whitespace-pre-wrap text-zinc-300">
                  {detail.readme}
                </pre>
              ) : (
                <p className="text-xs text-zinc-500">No README cached for this snapshot.</p>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        {/* Files Tab */}
        <TabsContent value="files" className="space-y-3">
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
              <SelectTrigger className="w-full sm:w-40">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All states</SelectItem>
                <SelectItem value="present">Present</SelectItem>
                <SelectItem value="remote">Remote</SelectItem>
                <SelectItem value="downloading">Downloading</SelectItem>
                <SelectItem value="failed">Failed</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <Card className="overflow-hidden">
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
                        <Badge variant="outline">{file.category || "other"}</Badge>
                      </TableCell>
                      <TableCell>
                        <StatusBadge status={file.state} />
                      </TableCell>
                      <TableCell className="font-mono text-xs tabular-nums text-zinc-400">
                        {formatBytes(file.size)}
                      </TableCell>
                      <TableCell className="text-right">
                        {file.state === "present" ? (
                          <Button asChild variant="secondary" size="sm" className="h-7 px-2.5 text-xs">
                            <a href={downloadURL} download>
                              <Download className="size-3" strokeWidth={1.75} />
                              Download
                            </a>
                          </Button>
                        ) : (
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={pullingPath === file.path}
                            onClick={() => void handlePullSingleFile(file.path)}
                            className="h-7 px-2.5 text-xs"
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
          </Card>
        </TabsContent>

        {/* Sync, Selection & Snapshots Tab */}
        <TabsContent value="sync" className="space-y-5">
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

          {/* Snapshots History */}
          <Card className="overflow-hidden">
            <CardHeader className="pb-3">
              <CardTitle className="flex items-center gap-2">
                <GitCommitHorizontal className="size-4 text-zinc-400" strokeWidth={1.75} />
                Snapshots ({detail.snapshots.length})
              </CardTitle>
              <CardDescription>
                Historical commits preserved in SQLite. Roll back the active ref or delete older
                snapshots before running Blob GC.
              </CardDescription>
            </CardHeader>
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
                      <TableCell className="font-mono text-xs tabular-nums text-zinc-400">
                        {formatRelativeTime(snap.created_at)}
                      </TableCell>
                      <TableCell className="text-right">
                        {!isActive && (
                          <div className="inline-flex items-center gap-1.5">
                            <Button
                              type="button"
                              variant="secondary"
                              size="sm"
                              disabled={snapshotBusyId === snap.id}
                              onClick={() => void handleRollback(snap.id)}
                              className="h-7 px-2.5 text-xs"
                            >
                              <RotateCcw className="size-3" strokeWidth={1.75} />
                              Rollback
                            </Button>
                            <Button
                              type="button"
                              variant="destructive"
                              size="sm"
                              disabled={snapshotBusyId === snap.id}
                              onClick={() => void handleDeleteSnapshot(snap.id)}
                              className="h-7 px-2.5 text-xs"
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
          </Card>

          {/* Danger Zone */}
          <Card className="border-[#ef4d4d]/25">
            <CardHeader className="pb-3">
              <CardTitle className="text-[#ef4d4d]">Delete repository</CardTitle>
              <CardDescription>
                Type <span className="font-mono text-zinc-200">{repo.repo_id}</span> to confirm
                removing this repository from Deepwell.
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-3">
              <label className="flex cursor-pointer items-center gap-2.5 text-xs text-zinc-300">
                <Checkbox
                  checked={deleteBlobs}
                  onCheckedChange={(v) => setDeleteBlobs(Boolean(v))}
                />
                <span>Also run Blob GC to delete unreferenced blobs from storage immediately</span>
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
            </CardContent>
          </Card>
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
