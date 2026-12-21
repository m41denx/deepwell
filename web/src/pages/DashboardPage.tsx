import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
import { motion, useReducedMotion } from "motion/react";
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Compass,
  FolderArchive,
  HardDrive,
  RefreshCw,
  ShieldAlert,
  Square,
} from "lucide-react";
import { api, type ActivityLog, type DashboardResponse, type SyncJob } from "../lib/api";
import { formatBytes, formatETA, formatRelativeTime, formatSpeed } from "../lib/format";
import { useSSE } from "../lib/sse";
import { StatusBadge } from "../components/StatusBadge";

export function DashboardPage() {
  const reducedMotion = useReducedMotion();
  const { progressByJob, jobUpdates, recentEvents, lastJobEventAt } = useSSE();

  const [data, setData] = useState<DashboardResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [cancelingId, setCancelingId] = useState<number | null>(null);

  const loadDashboard = useCallback(async () => {
    try {
      const res = await api.getDashboard();
      setData(res);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load dashboard");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadDashboard();
  }, [loadDashboard, lastJobEventAt]);

  // Merge active jobs from initial REST response with real-time SSE job & progress updates
  const liveActiveJobs = useMemo(() => {
    const map = new Map<number, SyncJob>();
    for (const j of data?.active_jobs ?? []) {
      map.set(j.id, j);
    }
    for (const j of Object.values(jobUpdates)) {
      if (j.status === "queued" || j.status === "running") {
        map.set(j.id, j);
      } else {
        map.delete(j.id);
      }
    }
    return Array.from(map.values()).sort((a, b) => b.id - a.id);
  }, [data?.active_jobs, jobUpdates]);

  const mergedActivity = useMemo(() => {
    const seen = new Set<string>();
    const combined: ActivityLog[] = [];
    for (const item of [...recentEvents, ...(data?.recent_activity ?? [])]) {
      const key = item.id > 0 ? `id:${item.id}` : `${item.event_type}:${item.created_at}:${item.message}`;
      if (seen.has(key)) continue;
      seen.add(key);
      combined.push(item);
    }
    return combined.slice(0, 20);
  }, [recentEvents, data?.recent_activity]);

  const handleCancelJob = async (jobId: number) => {
    setCancelingId(jobId);
    try {
      await api.cancelJob(jobId);
      await loadDashboard();
    } catch {
      // Errors will surface on next reload
    } finally {
      setCancelingId(null);
    }
  };

  const stats = data?.stats;
  const activeCount = Math.max(liveActiveJobs.length, stats?.active_jobs ?? 0);

  return (
    <motion.div
      initial={reducedMotion ? false : { opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.22, ease: "easeOut" }}
      className="space-y-8"
    >
      {/* Header */}
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-mono text-xs uppercase tracking-[0.2em] text-zinc-400">
            Overview
          </p>
          <h1 className="mt-1.5 text-3xl font-semibold tracking-tight text-white">
            Local mirror hub.{" "}
            <span className="text-zinc-500">Always reachable.</span>
          </h1>
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => void loadDashboard()}
            className="matte inline-flex h-10 items-center gap-2 rounded-xl px-4 text-sm text-zinc-300 cursor-pointer"
          >
            <RefreshCw className="size-3.5" strokeWidth={1.75} />
            Refresh
          </button>
          <Link
            href="/explore"
            className="inline-flex h-10 items-center gap-2 rounded-xl bg-white px-4 text-sm font-medium text-zinc-950 transition-opacity hover:opacity-90"
          >
            <Compass className="size-4" strokeWidth={1.75} />
            Explore HF
          </Link>
        </div>
      </div>

      {error && (
        <div className="rounded-2xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* 4-Cell Monochrome Stats Strip */}
      <div className="grid grid-cols-2 gap-px overflow-hidden rounded-2xl border border-white/10 bg-white/10 sm:grid-cols-4">
        <div className="bg-[#09090b]/85 px-5 py-4 backdrop-blur-xl">
          <div className="flex items-center justify-between">
            <span className="font-mono text-[11px] uppercase tracking-[0.16em] text-zinc-400">
              Mirrored Repos
            </span>
            <FolderArchive className="size-4 text-zinc-500" strokeWidth={1.75} />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-white">
            {loading ? "—" : (stats?.total_repos ?? 0)}
          </p>
          <p className="mt-1 font-mono text-[11px] text-zinc-500">
            {stats ? `${stats.models_count} models · ${stats.datasets_count} datasets` : "loading..."}
          </p>
        </div>

        <div className="bg-[#09090b]/85 px-5 py-4 backdrop-blur-xl">
          <div className="flex items-center justify-between">
            <span className="font-mono text-[11px] uppercase tracking-[0.16em] text-zinc-400">
              Stored Size
            </span>
            <HardDrive className="size-4 text-zinc-500" strokeWidth={1.75} />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-white">
            {loading ? "—" : formatBytes(stats?.stored_bytes ?? 0)}
          </p>
          <div className="mt-1 flex items-center gap-1.5">
            <span className="rounded border border-white/10 bg-white/[0.05] px-1.5 py-0.5 font-mono text-[10px] uppercase text-zinc-300">
              {stats?.storage_type === "s3" ? "S3" : "Local FS"}
            </span>
            <span className="font-mono text-[11px] text-zinc-500">deduped blobs</span>
          </div>
        </div>

        <div className="bg-[#09090b]/85 px-5 py-4 backdrop-blur-xl">
          <div className="flex items-center justify-between">
            <span className="font-mono text-[11px] uppercase tracking-[0.16em] text-zinc-400">
              Active Transfers
            </span>
            <Activity
              className={`size-4 ${activeCount > 0 ? "text-[#5b9cf3]" : "text-zinc-500"}`}
              strokeWidth={1.75}
            />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-white">
            {loading ? "—" : activeCount}
          </p>
          <p className="mt-1 font-mono text-[11px] text-zinc-500">
            {activeCount > 0 ? "streaming live via SSE" : "queue idle"}
          </p>
        </div>

        <div className="bg-[#09090b]/85 px-5 py-4 backdrop-blur-xl">
          <div className="flex items-center justify-between">
            <span className="font-mono text-[11px] uppercase tracking-[0.16em] text-zinc-400">
              Protected
            </span>
            <ShieldAlert
              className={`size-4 ${(stats?.protected_count ?? 0) > 0 ? "text-[#eab308]" : "text-zinc-500"}`}
              strokeWidth={1.75}
            />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-white">
            {loading ? "—" : (stats?.protected_count ?? 0)}
          </p>
          <p className="mt-1 font-mono text-[11px] text-zinc-500">
            upstream gone / preserved
          </p>
        </div>
      </div>

      {/* Live Active Transfers */}
      <section className="glass rounded-2xl p-6">
        <div className="mb-4 flex items-center justify-between gap-3">
          <div>
            <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
              Live Queue
            </p>
            <h2 className="mt-0.5 text-lg font-medium tracking-tight text-white">
              Active Transfers
            </h2>
          </div>
          <Link
            href="/jobs"
            className="inline-flex items-center gap-1.5 font-mono text-xs text-zinc-400 transition-colors hover:text-white"
          >
            All jobs
            <ArrowRight className="size-3.5" strokeWidth={1.75} />
          </Link>
        </div>

        {liveActiveJobs.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-white/10 bg-white/[0.015] py-10 text-center">
            <p className="text-sm text-zinc-300">No active transfers right now.</p>
            <p className="mt-1 text-xs text-zinc-500">
              Explore Hugging Face to mirror a GGUF model or dataset, or trigger a manual sync from your Library.
            </p>
            <Link
              href="/explore"
              className="matte mt-4 inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-medium text-zinc-200"
            >
              <Compass className="size-3.5" strokeWidth={1.75} />
              Browse Hugging Face
            </Link>
          </div>
        ) : (
          <div className="space-y-3">
            {liveActiveJobs.map((job) => {
              const prog = progressByJob[job.id];
              const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
              const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
              const pct =
                bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
              const currentFile = prog?.file || job.current_file || "Preparing transfer...";
              const repoLabel = prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;
              const completedFiles = prog ? prog.completed_files : job.completed_files;
              const totalFiles = prog ? prog.total_files : job.total_files;

              return (
                <div
                  key={job.id}
                  className="rounded-xl border border-white/10 bg-white/[0.025] p-4"
                >
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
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
                      disabled={cancelingId === job.id}
                      onClick={() => void handleCancelJob(job.id)}
                      className="matte inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 font-mono text-xs text-zinc-300 hover:border-[#ef4d4d]/40 hover:text-[#ef4d4d] disabled:opacity-50 cursor-pointer"
                    >
                      <Square className="size-3" strokeWidth={2} />
                      Cancel
                    </button>
                  </div>

                  {/* Animated progress bar */}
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
                      {totalFiles > 0 && ` · ${completedFiles}/${totalFiles} files`}
                    </span>
                    <span>
                      {prog && prog.speed_bps > 0
                        ? `${formatSpeed(prog.speed_bps)} · ETA ${formatETA(prog.eta_seconds)}`
                        : job.status === "queued"
                          ? "Queued..."
                          : "Syncing..."}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Recent Activity Feed */}
      <section className="glass rounded-2xl p-6">
        <div className="mb-4 flex items-center justify-between">
          <div>
            <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
              Audit &amp; Health
            </p>
            <h2 className="mt-0.5 text-lg font-medium tracking-tight text-white">
              Recent Activity
            </h2>
          </div>
          <span className="font-mono text-xs text-zinc-500">
            {mergedActivity.length} events
          </span>
        </div>

        {mergedActivity.length === 0 ? (
          <p className="py-6 text-center font-mono text-xs text-zinc-500">
            No operational events recorded yet.
          </p>
        ) : (
          <div className="divide-y divide-white/[0.06]">
            {mergedActivity.map((item, idx) => (
              <div
                key={`${item.id}-${idx}`}
                className="flex items-start justify-between gap-4 py-3 first:pt-0 last:pb-0"
              >
                <div className="flex min-w-0 items-start gap-3">
                  <span
                    className={`mt-1.5 size-2 shrink-0 rounded-full ${
                      item.level === "error"
                        ? "bg-[#ef4d4d]"
                        : item.level === "warn"
                          ? "bg-[#eab308]"
                          : "bg-[#3ec46d]"
                    }`}
                  />
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono text-xs text-zinc-200">
                        {item.event_type}
                      </span>
                      {item.repo_id && (
                        <span className="rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 font-mono text-[10px] text-zinc-300">
                          {item.repo_id}
                        </span>
                      )}
                      {item.level === "warn" && (
                        <AlertTriangle className="size-3.5 text-[#eab308]" strokeWidth={1.75} />
                      )}
                    </div>
                    <p className="mt-0.5 text-sm text-zinc-400">{item.message}</p>
                  </div>
                </div>
                <span className="shrink-0 font-mono text-[11px] text-zinc-500">
                  {formatRelativeTime(item.created_at)}
                </span>
              </div>
            ))}
          </div>
        )}
      </section>
    </motion.div>
  );
}
