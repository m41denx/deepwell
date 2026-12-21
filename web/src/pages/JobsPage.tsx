import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
import { RefreshCw, RotateCcw, Square } from "lucide-react";
import { api, type SyncJob } from "@/lib/api";
import { formatBytes, formatETA, formatRelativeTime, formatSpeed } from "@/lib/format";
import { useSSE } from "@/lib/sse";
import { StatusBadge } from "@/components/StatusBadge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

export function JobsPage() {
  const { progressByJob, jobUpdates, lastJobEventAt } = useSSE();

  const [jobs, setJobs] = useState<SyncJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<number | null>(null);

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
      const prev = map.get(j.id);
      map.set(j.id, prev ? { ...prev, ...j, repository: j.repository ?? prev.repository } : j);
    }
    return Array.from(map.values()).sort((a, b) => b.id - a.id);
  }, [jobs, jobUpdates]);

  const activeJobs = mergedJobs.filter((j) => j.status === "queued" || j.status === "running");
  const historyJobs = mergedJobs.filter((j) => j.status !== "queued" && j.status !== "running");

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
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-white">Jobs</h1>
          <p className="text-xs text-zinc-400">
            Active transfer queue and synchronization history.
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

      {activeJobs.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle>Active Queue ({activeJobs.length})</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            {activeJobs.map((job) => {
              const prog = progressByJob[job.id];
              const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
              const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
              const pct =
                bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
              const currentFile = prog?.file || job.current_file || "Preparing...";
              const repoLabel =
                prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;

              return (
                <div
                  key={job.id}
                  className="rounded-lg border border-white/10 bg-white/[0.02] p-3.5"
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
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
                        <Badge variant="outline">{job.trigger}</Badge>
                      </div>
                      <p className="mt-1 truncate font-mono text-xs text-zinc-400">
                        {currentFile}
                      </p>
                    </div>
                    <Button
                      type="button"
                      variant="secondary"
                      size="sm"
                      disabled={busyId === job.id}
                      onClick={() => void handleCancel(job.id)}
                    >
                      <Square className="size-3" strokeWidth={2} />
                      Cancel
                    </Button>
                  </div>

                  <div className="mt-3 h-1.5 overflow-hidden rounded-full bg-white/[0.08]">
                    <div
                      className="h-full rounded-full bg-[#5b9cf3] transition-[width] duration-200"
                      style={{ width: `${pct}%` }}
                    />
                  </div>

                  <div className="mt-2 flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] tabular-nums text-zinc-400">
                    <span>
                      {formatBytes(bytesDone)} / {formatBytes(bytesTotal)} ({pct}%)
                    </span>
                    <span>
                      {prog && prog.speed_bps > 0
                        ? `${formatSpeed(prog.speed_bps)} · ETA ${formatETA(prog.eta_seconds)}`
                        : job.status}
                    </span>
                  </div>
                </div>
              );
            })}
          </CardContent>
        </Card>
      )}

      <Card className="overflow-hidden">
        <CardHeader className="pb-3">
          <CardTitle>History</CardTitle>
        </CardHeader>
        {loading ? (
          <CardContent className="py-8 text-center text-sm text-zinc-400">
            Loading jobs...
          </CardContent>
        ) : historyJobs.length === 0 ? (
          <CardContent className="py-10 text-center text-xs text-zinc-500">
            No completed jobs yet.
          </CardContent>
        ) : (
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
                      className="font-mono text-xs font-medium text-white hover:underline"
                    >
                      {job.repository?.repo_id || `Repo #${job.repository_id}`}
                    </Link>
                    {job.error_message && (
                      <p className="mt-0.5 max-w-md truncate font-mono text-[11px] text-[#ef4d4d]">
                        {job.error_message}
                      </p>
                    )}
                  </TableCell>
                  <TableCell>
                    <StatusBadge status={job.status} />
                  </TableCell>
                  <TableCell>
                    <Badge variant="outline">{job.trigger}</Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs tabular-nums text-zinc-300">
                    {formatBytes(job.transferred_bytes)}
                    {job.total_files > 0 && (
                      <span className="text-zinc-500">
                        {" "}
                        ({job.completed_files}/{job.total_files})
                      </span>
                    )}
                  </TableCell>
                  <TableCell className="font-mono text-xs tabular-nums text-zinc-400">
                    {formatRelativeTime(job.finished_at ?? job.created_at)}
                  </TableCell>
                  <TableCell className="text-right">
                    {(job.status === "failed" || job.status === "canceled") && (
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        disabled={busyId === job.id}
                        onClick={() => void handleRetry(job.id)}
                        className="h-7 px-2.5 text-xs"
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
        )}
      </Card>
    </div>
  );
}
