import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
import {
  ListChecks,
  Pause,
  Play,
  RotateCcw,
  Trash2,
  X,
} from "lucide-react";
import { api, type SyncJob } from "@/lib/api";
import { formatBytes, formatRelativeTime } from "@/lib/format";
import { describeJobStage, describeJobSubtitle } from "@/lib/jobPhase";
import { useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { ModelIcon } from "@/components/ModelIcon";
import { RepoName } from "@/components/RepoName";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";

export function JobsPopover() {
  const { progressByJob, jobUpdates, activeTransferCount, pausedTransferCount, lastJobEventAt } =
    useSSE();

  const [open, setOpen] = useState(false);
  const [jobs, setJobs] = useState<SyncJob[]>([]);
  const [loading, setLoading] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);
  const [clearing, setClearing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadJobs = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listJobs(25);
      setJobs(res.items ?? []);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load jobs");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadJobs();
  }, [loadJobs, lastJobEventAt]);

  useEffect(() => {
    if (open) {
      void loadJobs();
    }
  }, [open, loadJobs]);

  const mergedJobs = useMemo(() => {
    const map = new Map<number, SyncJob>();
    for (const j of jobs) map.set(j.id, j);
    for (const j of Object.values(jobUpdates)) {
      const prev = map.get(j.id);
      map.set(j.id, prev ? { ...prev, ...j, repository: j.repository ?? prev.repository } : j);
    }
    return Array.from(map.values()).sort((a, b) => b.id - a.id);
  }, [jobs, jobUpdates]);

  const activeJobs = useMemo(
    () =>
      mergedJobs.filter(
        (j) => j.status === "queued" || j.status === "running" || j.status === "paused",
      ),
    [mergedJobs],
  );
  const recentJobs = useMemo(
    () =>
      mergedJobs
        .filter((j) => j.status !== "queued" && j.status !== "running" && j.status !== "paused")
        .slice(0, 8),
    [mergedJobs],
  );

  const runningCount = Math.max(
    activeTransferCount,
    activeJobs.filter((j) => j.status === "queued" || j.status === "running").length,
  );
  const pausedCount = Math.max(
    pausedTransferCount,
    activeJobs.filter((j) => j.status === "paused").length,
  );
  const badgeCount = runningCount + pausedCount;

  const runAction = async (id: number, fn: (jobId: number) => Promise<unknown>) => {
    setBusyId(id);
    setError(null);
    try {
      await fn(id);
      await loadJobs();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Action failed");
    } finally {
      setBusyId(null);
    }
  };

  const handleClearRecent = async () => {
    setClearing(true);
    setError(null);
    try {
      await api.clearRecentJobs();
      setJobs((prev) =>
        prev.filter((j) => j.status === "queued" || j.status === "running" || j.status === "paused"),
      );
      await loadJobs();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to clear recent jobs");
    } finally {
      setClearing(false);
    }
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="secondary"
          size="xs"
          aria-label="Background jobs"
          className="h-8 gap-2 px-2.5 text-xs text-zinc-200 hover:text-white"
        >
          <span className="relative flex items-center justify-center">
            <ListChecks className="size-3.5" strokeWidth={1.75} />
            {runningCount > 0 && (
              <span
                className="absolute -top-0.5 -right-0.5 size-1.5 rounded-full bg-[#5b9cf3]"
                aria-hidden="true"
              />
            )}
            {runningCount === 0 && pausedCount > 0 && (
              <span
                className="absolute -top-0.5 -right-0.5 size-1.5 rounded-full bg-[#eab308]"
                aria-hidden="true"
              />
            )}
          </span>
          <span>Jobs</span>
          {badgeCount > 0 && (
            <span
              className={cn(
                "rounded-full px-1.5 py-0 font-mono text-[10px] font-medium tabular-nums",
                runningCount > 0
                  ? "bg-[#5b9cf3]/15 text-[#5b9cf3]"
                  : "bg-[#eab308]/15 text-[#eab308]",
              )}
            >
              {badgeCount}
            </span>
          )}
        </Button>
      </PopoverTrigger>

      <PopoverContent align="end" className="w-[calc(100vw-1.5rem)] max-w-[420px] p-0">
        {/* Header */}
        <div className="flex items-center justify-between border-b border-white/[0.08] px-4 py-3">
          <div className="flex items-center gap-2">
            <h3 className="text-xs font-medium text-zinc-100">Background jobs</h3>
            {runningCount > 0 ? (
              <Badge variant="info" className="px-1.5 py-0 text-[10px] tabular-nums">
                {runningCount} active
              </Badge>
            ) : pausedCount > 0 ? (
              <Badge variant="warning" className="px-1.5 py-0 text-[10px] tabular-nums">
                {pausedCount} paused
              </Badge>
            ) : null}
          </div>

          <Link
            href="/activity"
            onClick={() => setOpen(false)}
            className="text-xs text-zinc-400 transition-colors hover:text-zinc-100"
          >
            Activity log
          </Link>
        </div>

        {error && (
          <div className="border-b border-[#ef4d4d]/25 bg-[#ef4d4d]/10 px-4 py-2 text-xs text-[#ef4d4d]">
            {error}
          </div>
        )}

        <div className="max-h-[440px] divide-y divide-white/[0.07] overflow-y-auto">
          {/* Active & Paused Jobs */}
          {activeJobs.length > 0 && (
            <div className="divide-y divide-white/[0.06]">
              {activeJobs.map((job) => {
                const prog = progressByJob[job.id];
                const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
                const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
                const pct =
                  bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
                const subtitle = describeJobSubtitle(job, prog);
                const stage = describeJobStage(job, prog, pct);
                const repoLabel =
                  prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;
                const isPaused = job.status === "paused";
                const isQueued = job.status === "queued";
                const isBusy = busyId === job.id;

                return (
                  <div key={job.id} className="space-y-2.5 px-4 py-3.5">
                    <div className="flex items-start justify-between gap-2">
                      <div className="flex min-w-0 flex-1 items-center gap-2.5 overflow-hidden">
                        <ModelIcon
                          repoId={repoLabel}
                          kind={job.repository?.kind}
                          size="md"
                        />
                        <div className="min-w-0 flex-1 space-y-0.5 overflow-hidden">
                          <Link
                            href={`/library/${job.repository_id}`}
                            onClick={() => setOpen(false)}
                            className="block max-w-full min-w-0 overflow-hidden text-ellipsis whitespace-nowrap hover:underline"
                          >
                            <RepoName repoId={repoLabel} size="sm" />
                          </Link>
                          <p className="truncate font-mono text-[11px] text-zinc-500">
                            {subtitle}
                          </p>
                        </div>
                      </div>

                      <div className="flex shrink-0 items-center gap-1">
                        {isPaused ? (
                          <Button
                            type="button"
                            variant="secondary"
                            size="icon-xs"
                            disabled={isBusy}
                            onClick={() => void runAction(job.id, api.resumeJob)}
                            title="Resume job"
                          >
                            <Play className="size-3" strokeWidth={2} />
                          </Button>
                        ) : (
                          <Button
                            type="button"
                            variant="secondary"
                            size="icon-xs"
                            disabled={isBusy}
                            onClick={() => void runAction(job.id, api.pauseJob)}
                            title="Pause job"
                          >
                            <Pause className="size-3" strokeWidth={2} />
                          </Button>
                        )}
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          disabled={isBusy}
                          onClick={() => void runAction(job.id, api.cancelJob)}
                          title="Cancel job"
                          className="text-zinc-400 hover:text-[#ef4d4d]"
                        >
                          <X className="size-3.5" strokeWidth={2} />
                        </Button>
                      </div>
                    </div>

                    <div className="h-1.5 overflow-hidden rounded-full bg-white/[0.08]">
                      <div
                        className={cn(
                          "h-full rounded-full transition-[width] duration-200",
                          isPaused
                            ? "bg-[#eab308]"
                            : isQueued
                              ? "bg-zinc-500"
                              : "bg-[#5b9cf3]",
                        )}
                        style={{ width: `${pct}%` }}
                      />
                    </div>

                    <div className="flex items-center justify-between gap-2 font-mono text-[11px] text-zinc-400 tabular-nums">
                      <span>
                        {bytesTotal > 0
                          ? `${formatBytes(bytesDone)} / ${formatBytes(bytesTotal)} (${pct}%)`
                          : isPaused
                            ? "Paused"
                            : "0 B"}
                      </span>
                      <span className="truncate text-right">{stage}</span>
                    </div>
                  </div>
                );
              })}
            </div>
          )}

          {/* Recent Finished Jobs */}
          {recentJobs.length > 0 && (
            <div>
              <div className="flex items-center justify-between px-4 pt-2.5 pb-1">
                <span className="text-[11px] font-medium text-zinc-500">Recent</span>
                <button
                  type="button"
                  disabled={clearing}
                  onClick={() => void handleClearRecent()}
                  className="inline-flex cursor-pointer items-center gap-1 text-[11px] text-zinc-500 transition-colors hover:text-zinc-200 disabled:opacity-50"
                >
                  <Trash2 className="size-3" strokeWidth={1.75} />
                  {clearing ? "Clearing…" : "Clear"}
                </button>
              </div>
              <div className="divide-y divide-white/[0.05]">
                {recentJobs.map((job) => {
                  const repoLabel = job.repository?.repo_id || `Repo #${job.repository_id}`;
                  return (
                    <div
                      key={job.id}
                      className="flex items-center justify-between gap-3 px-4 py-2.5"
                    >
                      <div className="flex min-w-0 flex-1 items-center gap-2.5 overflow-hidden">
                        <ModelIcon repoId={repoLabel} kind={job.repository?.kind} size="md" />
                        <div className="min-w-0 flex-1 space-y-0.5 overflow-hidden">
                          <Link
                            href={`/library/${job.repository_id}`}
                            onClick={() => setOpen(false)}
                            className="block max-w-full min-w-0 overflow-hidden text-ellipsis whitespace-nowrap hover:underline"
                          >
                            <RepoName repoId={repoLabel} size="sm" />
                          </Link>
                          <div className="flex items-center gap-2 text-[11px] text-zinc-500 tabular-nums">
                            <span
                              className={cn(
                                job.status === "completed"
                                  ? "text-[#3ec46d]"
                                  : job.status === "failed"
                                    ? "text-[#ef4d4d]"
                                    : "text-zinc-400",
                              )}
                            >
                              {job.status}
                            </span>
                            <span className="font-mono">{formatBytes(job.transferred_bytes)}</span>
                            <span>{formatRelativeTime(job.finished_at ?? job.created_at)}</span>
                          </div>
                        </div>
                      </div>

                      {(job.status === "failed" || job.status === "canceled") && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          disabled={busyId === job.id}
                          onClick={() => void runAction(job.id, api.retryJob)}
                          title="Retry job"
                        >
                          <RotateCcw className="size-3.5" strokeWidth={1.75} />
                        </Button>
                      )}
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {/* Empty State */}
          {!loading && activeJobs.length === 0 && recentJobs.length === 0 && (
            <div className="px-4 py-10 text-center">
              <p className="text-xs font-medium text-zinc-300">No background jobs</p>
              <p className="mt-1 text-[11px] text-zinc-500">
                Active syncs, pauses, and recent transfers appear here.
              </p>
            </div>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}
