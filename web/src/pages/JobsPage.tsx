import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
import { RefreshCw, RotateCcw, Square } from "lucide-react";
import { api, type SyncJob } from "@/lib/api";
import { formatBytes, formatETA, formatRelativeTime, formatSpeed } from "@/lib/format";
import { useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { RepoName } from "@/components/RepoName";
import { StatusBadge } from "@/components/StatusBadge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

const HISTORY_FILTERS = [
  { id: "all", label: "All" },
  { id: "completed", label: "Completed" },
  { id: "failed", label: "Failed" },
  { id: "canceled", label: "Canceled" },
] as const;

export function JobsPage() {
  const { progressByJob, jobUpdates, lastJobEventAt } = useSSE();

  const [jobs, setJobs] = useState<SyncJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<number | null>(null);
  const [historyFilter, setHistoryFilter] = useState<string>("all");

  const loadJobs = useCallback(async () => {
    try {
      const res = await api.listJobs(100);
      setJobs(res.items ?? []);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load transfers");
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
      const prev = map.get(j.id);
      map.set(j.id, prev ? { ...prev, ...j, repository: j.repository ?? prev.repository } : j);
    }
    return Array.from(map.values()).sort((a, b) => b.id - a.id);
  }, [jobs, jobUpdates]);

  const activeJobs = mergedJobs.filter((j) => j.status === "queued" || j.status === "running");
  const historyJobs = mergedJobs.filter((j) => {
    if (j.status === "queued" || j.status === "running") return false;
    if (historyFilter !== "all" && j.status !== historyFilter) return false;
    return true;
  });

  const handleCancel = async (id: number) => {
    setBusyId(id);
    try {
      await api.cancelJob(id);
      await loadJobs();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Cancel failed");
    } finally {
      setBusyId(null);
    }
  };

  const handleRetry = async (id: number) => {
    setBusyId(id);
    try {
      await api.retryJob(id);
      await loadJobs();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Retry failed");
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="space-y-8">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Transfers</h1>
          <p className="text-sm text-zinc-400">
            Active download queue and historical synchronization runs.
          </p>
        </div>
        <Button type="button" variant="secondary" size="sm" onClick={() => void loadJobs()}>
          <RefreshCw className="size-3.5" strokeWidth={1.75} />
          Refresh
        </Button>
      </div>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Active Queue */}
      {activeJobs.length > 0 && (
        <section className="space-y-3">
          <h2 className="text-sm font-medium text-zinc-200">
            Active queue ({activeJobs.length})
          </h2>
          <div className="space-y-3">
            {activeJobs.map((job) => {
              const prog = progressByJob[job.id];
              const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
              const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
              const pct =
                bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
              const currentFile = prog?.file || job.current_file || "Preparing transfer...";
              const repoLabel =
                prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;

              return (
                <div key={job.id} className="glass rounded-xl p-4">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2.5">
                        <span className="font-mono text-xs text-zinc-500">#{job.id}</span>
                        <Link
                          href={`/library/${job.repository_id}`}
                          className="hover:underline"
                        >
                          <RepoName repoId={repoLabel} />
                        </Link>
                        <StatusBadge status={job.status} />
                        <Badge variant="outline">{job.trigger}</Badge>
                      </div>
                      <p className="truncate font-mono text-xs text-zinc-400">{currentFile}</p>
                    </div>
                    <Button
                      type="button"
                      variant="secondary"
                      size="xs"
                      disabled={busyId === job.id}
                      onClick={() => void handleCancel(job.id)}
                    >
                      <Square className="size-3" strokeWidth={2} />
                      Cancel
                    </Button>
                  </div>

                  <div className="mt-3.5 h-1.5 overflow-hidden rounded-full bg-white/[0.08]">
                    <div
                      className="h-full rounded-full bg-[#5b9cf3] transition-[width] duration-200"
                      style={{ width: `${pct}%` }}
                    />
                  </div>

                  <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 text-xs text-zinc-400 tabular-nums">
                    <span>
                      {formatBytes(bytesDone)} / {formatBytes(bytesTotal)} ({pct}%)
                    </span>
                    <span className="font-mono text-[11px]">
                      {prog && prog.speed_bps > 0
                        ? `${formatSpeed(prog.speed_bps)}  ETA ${formatETA(prog.eta_seconds)}`
                        : job.status}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      )}

      {/* History */}
      <section className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-sm font-medium text-zinc-200">History</h2>
          <div className="flex flex-wrap items-center gap-1.5">
            {HISTORY_FILTERS.map((f) => (
              <button
                key={f.id}
                type="button"
                aria-selected={historyFilter === f.id}
                onClick={() => setHistoryFilter(f.id)}
                className={cn(
                  "cursor-pointer rounded-full px-3 py-1 text-xs font-medium transition-colors",
                  historyFilter === f.id
                    ? "bg-zinc-100 text-zinc-950"
                    : "matte text-zinc-400 hover:text-zinc-100",
                )}
              >
                {f.label}
              </button>
            ))}
          </div>
        </div>

        {loading ? (
          <div className="space-y-3 border-t border-white/[0.08] pt-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <div key={i} className="h-10 rounded-lg bg-white/[0.03]" />
            ))}
          </div>
        ) : historyJobs.length === 0 ? (
          <div className="border-t border-white/[0.08] py-14 text-center">
            <p className="text-sm text-zinc-300">No transfer history yet.</p>
            <p className="mt-1 text-xs text-zinc-500">
              Completed, failed, and canceled sync runs will appear here.
            </p>
          </div>
        ) : (
          <div className="border-t border-white/[0.08]">
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead>ID</TableHead>
                  <TableHead>Repository</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>Trigger</TableHead>
                  <TableHead>Transferred</TableHead>
                  <TableHead>Finished</TableHead>
                  <TableHead className="text-right">Action</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {historyJobs.map((job) => (
                  <TableRow key={job.id}>
                    <TableCell className="font-mono text-xs text-zinc-500">#{job.id}</TableCell>
                    <TableCell>
                      <Link
                        href={`/library/${job.repository_id}`}
                        className="hover:underline"
                      >
                        <RepoName
                          repoId={job.repository?.repo_id || `Repo #${job.repository_id}`}
                          size="sm"
                        />
                      </Link>
                      {job.error_message && (
                        <p className="mt-0.5 max-w-md truncate font-mono text-[11px] text-[#ef4d4d]">
                          {job.error_message}
                        </p>
                      )}
                    </TableCell>
                    <TableCell>
                      <StatusBadge status={job.status} appearance="inline" />
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline">{job.trigger}</Badge>
                    </TableCell>
                    <TableCell className="font-mono text-xs text-zinc-300 tabular-nums">
                      {formatBytes(job.transferred_bytes)}
                      {job.total_files > 0 && (
                        <span className="text-zinc-500">
                          {" "}
                          ({job.completed_files}/{job.total_files})
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="text-xs text-zinc-400 tabular-nums">
                      {formatRelativeTime(job.finished_at ?? job.created_at)}
                    </TableCell>
                    <TableCell className="text-right">
                      {(job.status === "failed" || job.status === "canceled") && (
                        <Button
                          type="button"
                          variant="secondary"
                          size="xs"
                          disabled={busyId === job.id}
                          onClick={() => void handleRetry(job.id)}
                        >
                          <RotateCcw className="size-3" strokeWidth={1.75} />
                          Retry
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </section>
    </div>
  );
}
