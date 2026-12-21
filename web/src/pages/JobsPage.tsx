import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
import { motion, useReducedMotion } from "motion/react";
import {
  ChevronDown,
  ChevronRight,
  RefreshCw,
  RotateCw,
  Square,
} from "lucide-react";
import { api, type SyncJob } from "../lib/api";
import {
  formatBytes,
  formatETA,
  formatRelativeTime,
  formatSpeed,
} from "../lib/format";
import { useSSE } from "../lib/sse";
import { StatusBadge } from "../components/StatusBadge";

export function JobsPage() {
  const reducedMotion = useReducedMotion();
  const { progressByJob, jobUpdates, lastJobEventAt } = useSSE();

  const [jobs, setJobs] = useState<SyncJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [busyJobId, setBusyJobId] = useState<number | null>(null);
  const [expandedId, setExpandedId] = useState<number | null>(null);

  const loadJobs = useCallback(async () => {
    try {
      const res = await api.listJobs(100);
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

  const mergedJobs = useMemo(() => {
    const map = new Map<number, SyncJob>();
    for (const j of jobs) map.set(j.id, j);
    for (const j of Object.values(jobUpdates)) {
      const existing = map.get(j.id);
      map.set(j.id, { ...existing, ...j, repository: j.repository ?? existing?.repository });
    }
    return Array.from(map.values()).sort((a, b) => b.id - a.id);
  }, [jobs, jobUpdates]);

  const activeJobs = useMemo(
    () => mergedJobs.filter((j) => j.status === "queued" || j.status === "running"),
    [mergedJobs],
  );
  const historyJobs = useMemo(
    () => mergedJobs.filter((j) => j.status !== "queued" && j.status !== "running"),
    [mergedJobs],
  );

  const handleCancel = async (jobId: number) => {
    setBusyJobId(jobId);
    try {
      await api.cancelJob(jobId);
      await loadJobs();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to cancel job");
    } finally {
      setBusyJobId(null);
    }
  };

  const handleRetry = async (jobId: number) => {
    setBusyJobId(jobId);
    try {
      await api.retryJob(jobId);
      await loadJobs();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to retry job");
    } finally {
      setBusyJobId(null);
    }
  };

  return (
    <motion.div
      initial={reducedMotion ? false : { opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.22, ease: "easeOut" }}
      className="space-y-6"
    >
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-mono text-xs uppercase tracking-[0.2em] text-zinc-400">
            Transfer Queue
          </p>
          <h1 className="mt-1.5 text-3xl font-semibold tracking-tight text-white">
            Sync Jobs.{" "}
            <span className="text-zinc-500">Resumable, verified transfers.</span>
          </h1>
        </div>
        <button
          type="button"
          onClick={() => void loadJobs()}
          className="matte inline-flex h-10 items-center gap-2 rounded-xl px-4 text-sm text-zinc-300 cursor-pointer"
        >
          <RefreshCw className="size-3.5" strokeWidth={1.75} />
          Refresh
        </button>
      </div>

      {error && (
        <div className="rounded-2xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Active Queue */}
      <section className="glass rounded-2xl p-6">
        <div className="mb-4 flex items-center justify-between">
          <div>
            <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
              In Progress
            </p>
            <h2 className="mt-0.5 text-lg font-medium text-white">
              Active Queue ({activeJobs.length})
            </h2>
          </div>
        </div>

        {activeJobs.length === 0 ? (
          <p className="rounded-xl border border-dashed border-white/10 py-8 text-center font-mono text-xs text-zinc-500">
            No running or queued transfer jobs.
          </p>
        ) : (
          <div className="space-y-3">
            {activeJobs.map((job) => {
              const prog = progressByJob[job.id];
              const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
              const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
              const pct =
                bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
              const currentFile = prog?.file || job.current_file || "Starting transfer...";
              const repoLabel =
                prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;

              return (
                <div
                  key={job.id}
                  className="rounded-xl border border-white/10 bg-white/[0.025] p-4"
                >
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-mono text-xs text-zinc-500">#{job.id}</span>
                        <Link
                          href={`/library/${job.repository_id}`}
                          className="font-mono text-sm font-medium text-white hover:underline"
                        >
                          {repoLabel}
                        </Link>
                        <StatusBadge status={job.status} />
                        <span className="rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                          {job.trigger}
                        </span>
                      </div>
                      <p className="mt-1 truncate font-mono text-xs text-zinc-400">
                        {currentFile}
                      </p>
                    </div>
                    <button
                      type="button"
                      disabled={busyJobId === job.id}
                      onClick={() => void handleCancel(job.id)}
                      className="matte inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 font-mono text-xs text-zinc-300 hover:border-[#ef4d4d]/40 hover:text-[#ef4d4d] disabled:opacity-45 cursor-pointer"
                    >
                      <Square className="size-3" strokeWidth={2} />
                      Cancel
                    </button>
                  </div>

                  <div className="mt-3 h-1.5 overflow-hidden rounded-full bg-white/[0.08]">
                    <motion.div
                      className="h-full rounded-full bg-[#5b9cf3]"
                      initial={false}
                      animate={{ width: `${pct}%` }}
                      transition={reducedMotion ? { duration: 0 } : { duration: 0.25, ease: "easeOut" }}
                    />
                  </div>

                  <div className="mt-2 flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] text-zinc-400">
                    <span>
                      {formatBytes(bytesDone)} / {formatBytes(bytesTotal)} ({pct}%)
                      {(prog?.total_files ?? job.total_files) > 0 &&
                        ` · ${prog?.completed_files ?? job.completed_files}/${prog?.total_files ?? job.total_files} files`}
                    </span>
                    <span>
                      {prog && prog.speed_bps > 0
                        ? `${formatSpeed(prog.speed_bps)} · ETA ${formatETA(prog.eta_seconds)}`
                        : job.status === "queued"
                          ? "Waiting for worker slot..."
                          : "Transferring..."}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Historical Jobs */}
      <section className="glass rounded-2xl p-6">
        <div className="mb-4 flex items-center justify-between">
          <div>
            <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
              History
            </p>
            <h2 className="mt-0.5 text-lg font-medium text-white">
              Past Jobs ({historyJobs.length})
            </h2>
          </div>
        </div>

        {loading ? (
          <div className="h-32 animate-pulse rounded-xl bg-white/[0.03]" />
        ) : historyJobs.length === 0 ? (
          <p className="py-8 text-center font-mono text-xs text-zinc-500">
            No completed or failed jobs yet.
          </p>
        ) : (
          <div className="divide-y divide-white/[0.06]">
            {historyJobs.map((job) => {
              const expanded = expandedId === job.id;
              const repoLabel = job.repository?.repo_id || `Repo #${job.repository_id}`;
              const canRetry = job.status === "failed" || job.status === "canceled";

              return (
                <div key={job.id} className="py-3 first:pt-0 last:pb-0">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <button
                        type="button"
                        onClick={() => setExpandedId(expanded ? null : job.id)}
                        aria-label="Toggle job details"
                        className="text-zinc-500 hover:text-zinc-200 cursor-pointer"
                      >
                        {expanded ? (
                          <ChevronDown className="size-4" strokeWidth={1.75} />
                        ) : (
                          <ChevronRight className="size-4" strokeWidth={1.75} />
                        )}
                      </button>
                      <span className="font-mono text-xs text-zinc-500">#{job.id}</span>
                      <Link
                        href={`/library/${job.repository_id}`}
                        className="truncate font-mono text-xs font-medium text-zinc-100 hover:underline"
                      >
                        {repoLabel}
                      </Link>
                      <StatusBadge status={job.status} />
                      <span className="rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                        {job.trigger}
                      </span>
                    </div>

                    <div className="flex items-center gap-3 font-mono text-[11px] text-zinc-400">
                      <span>
                        {job.completed_files}/{job.total_files} files ·{" "}
                        {formatBytes(job.transferred_bytes || job.total_bytes)}
                      </span>
                      <span className="text-zinc-500">
                        {formatRelativeTime(job.finished_at ?? job.created_at)}
                      </span>
                      {canRetry && (
                        <button
                          type="button"
                          disabled={busyJobId === job.id}
                          onClick={() => void handleRetry(job.id)}
                          className="matte inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] text-zinc-200 disabled:opacity-45 cursor-pointer"
                        >
                          <RotateCw className="size-3" strokeWidth={1.75} />
                          Retry
                        </button>
                      )}
                    </div>
                  </div>

                  {expanded && (
                    <div className="mt-3 ml-6 space-y-2 rounded-xl border border-white/[0.08] bg-black/40 p-3.5 font-mono text-xs">
                      {job.error_message && (
                        <div className="text-[#ef4d4d]">
                          Error: {job.error_message}
                        </div>
                      )}
                      {job.summary_json && (
                        <pre className="overflow-x-auto whitespace-pre-wrap text-[11px] text-zinc-300">
                          {job.summary_json}
                        </pre>
                      )}
                      {!job.error_message && !job.summary_json && (
                        <p className="text-zinc-500">
                          Completed {job.completed_files} of {job.total_files} files (
                          {formatBytes(job.transferred_bytes)}).
                        </p>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>
    </motion.div>
  );
}
