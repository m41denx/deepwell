import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
import {
  ListChecks,
  Pause,
  Play,
  RotateCcw,
  X,
} from "lucide-react";
import { api, type SyncJob } from "@/lib/api";
import { formatBytes, formatETA, formatRelativeTime, formatSpeed } from "@/lib/format";
import { useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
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

  // Load once on mount and whenever job SSE events arrive or popover opens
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
        .slice(0, 6),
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

      <PopoverContent align="end" className="w-[380px] p-0 sm:w-[420px]">
        {/* Header */}
        <div className="flex items-center justify-between border-b border-white/[0.08] px-4 py-3">
          <div className="flex items-center gap-2">
            <h3 className="text-xs font-medium text-zinc-100">Background jobs</h3>
            {runningCount > 0 ? (
              <Badge variant="info" className="px-1.5 py-0 text-[10px] tabular-nums">
                {runningCount} running
              </Badge>
            ) : pausedCount > 0 ? (
              <Badge variant="warning" className="px-1.5 py-0 text-[10px] tabular-nums">
                {pausedCount} paused
              </Badge>
            ) : (
              <span className="text-[11px] text-zinc-500">Idle</span>
            )}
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
                const currentFile = prog?.file || job.current_file || "Preparing...";
                const repoLabel =
                  prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;
                const isPaused = job.status === "paused";
                const isBusy = busyId === job.id;

                return (
                  <div key={job.id} className="space-y-2.5 px-4 py-3.5">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0 space-y-1">
                        <div className="flex items-center gap-2">
                          <span
                            className={cn(
                              "size-2 shrink-0 rounded-full",
                              isPaused ? "bg-[#eab308]" : "bg-[#5b9cf3]",
                            )}
                            title={isPaused ? "Paused" : job.status === "queued" ? "Queued" : "Downloading"}
                            aria-label={isPaused ? "Paused" : job.status}
                          />
                          <Link
                            href={`/library/${job.repository_id}`}
                            onClick={() => setOpen(false)}
                            className="min-w-0 truncate hover:underline"
                          >
                            <RepoName repoId={repoLabel} size="sm" />
                          </Link>
                        </div>
                        <p className="truncate pl-4 font-mono text-[11px] text-zinc-500">
                          {currentFile}
                        </p>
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
                          isPaused ? "bg-[#eab308]" : "bg-[#5b9cf3]",
                        )}
                        style={{ width: `${pct}%` }}
                      />
                    </div>

                    <div className="flex items-center justify-between gap-2 font-mono text-[11px] text-zinc-400 tabular-nums">
                      <span>
                        {formatBytes(bytesDone)} / {formatBytes(bytesTotal)} ({pct}%)
                      </span>
                      <span>
                        {isPaused
                          ? "paused"
                          : prog && prog.speed_bps > 0
                            ? `${formatSpeed(prog.speed_bps)}  ETA ${formatETA(prog.eta_seconds)}`
                            : job.status}
                      </span>
                    </div>
                  </div>
                );
              })}
            </div>
          )}

          {/* Recent Finished Jobs */}
          {recentJobs.length > 0 && (
            <div>
              <div className="px-4 pt-2.5 pb-1 text-[11px] font-medium text-zinc-500">
                Recent
              </div>
              <div className="divide-y divide-white/[0.05]">
                {recentJobs.map((job) => (
                  <div
                    key={job.id}
                    className="flex items-center justify-between gap-3 px-4 py-2.5"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex items-center gap-2">
                        <span
                          className={cn(
                            "size-1.5 shrink-0 rounded-full",
                            job.status === "completed"
                              ? "bg-[#3ec46d]"
                              : job.status === "failed"
                                ? "bg-[#ef4d4d]"
                                : "bg-zinc-500",
                          )}
                          title={job.status}
                          aria-label={job.status}
                        />
                        <Link
                          href={`/library/${job.repository_id}`}
                          onClick={() => setOpen(false)}
                          className="min-w-0 truncate hover:underline"
                        >
                          <RepoName
                            repoId={job.repository?.repo_id || `Repo #${job.repository_id}`}
                            size="sm"
                          />
                        </Link>
                      </div>
                      <div className="flex items-center gap-2.5 pl-3.5 text-[11px] text-zinc-500 tabular-nums">
                        <span className="font-mono">{formatBytes(job.transferred_bytes)}</span>
                        <span>{formatRelativeTime(job.finished_at ?? job.created_at)}</span>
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
                ))}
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
