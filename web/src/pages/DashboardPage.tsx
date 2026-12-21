import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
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
import { api, type ActivityLog, type DashboardResponse, type SyncJob } from "@/lib/api";
import { formatBytes, formatETA, formatRelativeTime, formatSpeed } from "@/lib/format";
import { useSSE } from "@/lib/sse";
import { StatusBadge } from "@/components/StatusBadge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

export function DashboardPage() {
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
      const key =
        item.id > 0
          ? `id:${item.id}`
          : `${item.event_type}:${item.created_at}:${item.message}`;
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
    } finally {
      setCancelingId(null);
    }
  };

  const stats = data?.stats;
  const activeCount = Math.max(liveActiveJobs.length, stats?.active_jobs ?? 0);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-white">Dashboard</h1>
          <p className="text-xs text-zinc-400">
            Mirrored repositories, active sync transfers, and recent activity.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={() => void loadDashboard()}
          >
            <RefreshCw className="size-3.5" strokeWidth={1.75} />
            Refresh
          </Button>
          <Button asChild size="sm">
            <Link href="/explore">
              <Compass className="size-3.5" strokeWidth={1.75} />
              Explore HF
            </Link>
          </Button>
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* KPI Strip */}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Card>
          <CardContent className="p-4">
            <div className="flex items-center justify-between text-xs text-zinc-400">
              <span>Repositories</span>
              <FolderArchive className="size-4 text-zinc-500" strokeWidth={1.75} />
            </div>
            <p className="mt-2 font-mono text-2xl font-semibold tabular-nums text-white">
              {loading ? "—" : (stats?.total_repos ?? 0)}
            </p>
            <p className="mt-1 font-mono text-[11px] text-zinc-500">
              {stats ? `${stats.models_count} models · ${stats.datasets_count} datasets` : "—"}
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardContent className="p-4">
            <div className="flex items-center justify-between text-xs text-zinc-400">
              <span>Stored Size</span>
              <HardDrive className="size-4 text-zinc-500" strokeWidth={1.75} />
            </div>
            <p className="mt-2 font-mono text-2xl font-semibold tabular-nums text-white">
              {loading ? "—" : formatBytes(stats?.stored_bytes ?? 0)}
            </p>
            <div className="mt-1 flex items-center gap-1.5">
              <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                {stats?.storage_type === "s3" ? "S3" : "Local FS"}
              </Badge>
              <span className="font-mono text-[11px] text-zinc-500">content-addressed</span>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardContent className="p-4">
            <div className="flex items-center justify-between text-xs text-zinc-400">
              <span>Active Transfers</span>
              <Activity
                className={`size-4 ${activeCount > 0 ? "text-[#5b9cf3]" : "text-zinc-500"}`}
                strokeWidth={1.75}
              />
            </div>
            <p className="mt-2 font-mono text-2xl font-semibold tabular-nums text-white">
              {loading ? "—" : activeCount}
            </p>
            <p className="mt-1 font-mono text-[11px] text-zinc-500">
              {activeCount > 0 ? "running" : "idle"}
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardContent className="p-4">
            <div className="flex items-center justify-between text-xs text-zinc-400">
              <span>Preserved</span>
              <ShieldAlert
                className={`size-4 ${(stats?.protected_count ?? 0) > 0 ? "text-[#eab308]" : "text-zinc-500"}`}
                strokeWidth={1.75}
              />
            </div>
            <p className="mt-2 font-mono text-2xl font-semibold tabular-nums text-white">
              {loading ? "—" : (stats?.protected_count ?? 0)}
            </p>
            <p className="mt-1 font-mono text-[11px] text-zinc-500">
              upstream gone / held
            </p>
          </CardContent>
        </Card>
      </div>

      {/* Active Transfers */}
      <Card>
        <CardHeader className="flex-row items-center justify-between space-y-0 pb-3">
          <CardTitle>Active Transfers</CardTitle>
          <Button asChild variant="ghost" size="sm" className="h-7 px-2 text-xs text-zinc-400">
            <Link href="/jobs">
              View all jobs
              <ArrowRight className="size-3.5" strokeWidth={1.75} />
            </Link>
          </Button>
        </CardHeader>
        <CardContent>
          {liveActiveJobs.length === 0 ? (
            <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-white/10 py-8 text-center">
              <p className="text-sm text-zinc-300">No active transfers</p>
              <p className="mt-1 text-xs text-zinc-500">
                Search Hugging Face to add a repository or trigger a sync from Library.
              </p>
            </div>
          ) : (
            <div className="space-y-3">
              {liveActiveJobs.map((job) => {
                const prog = progressByJob[job.id];
                const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
                const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
                const pct =
                  bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
                const currentFile = prog?.file || job.current_file || "Preparing...";
                const repoLabel =
                  prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;
                const completedFiles = prog ? prog.completed_files : job.completed_files;
                const totalFiles = prog ? prog.total_files : job.total_files;

                return (
                  <div
                    key={job.id}
                    className="rounded-lg border border-white/10 bg-white/[0.02] p-3.5"
                  >
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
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
                        disabled={cancelingId === job.id}
                        onClick={() => void handleCancelJob(job.id)}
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
                        {totalFiles > 0 && ` · ${completedFiles}/${totalFiles} files`}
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
            </div>
          )}
        </CardContent>
      </Card>

      {/* Recent Activity */}
      <Card>
        <CardHeader className="flex-row items-center justify-between space-y-0 pb-3">
          <CardTitle>Recent Activity</CardTitle>
          <span className="font-mono text-xs text-zinc-500 tabular-nums">
            {mergedActivity.length} events
          </span>
        </CardHeader>
        <CardContent>
          {mergedActivity.length === 0 ? (
            <p className="py-6 text-center text-xs text-zinc-500">No events recorded yet.</p>
          ) : (
            <div className="divide-y divide-white/[0.06]">
              {mergedActivity.map((item, idx) => (
                <div
                  key={`${item.id}-${idx}`}
                  className="flex items-start justify-between gap-4 py-2.5 first:pt-0 last:pb-0"
                >
                  <div className="flex min-w-0 items-start gap-2.5">
                    <span
                      className={`mt-1.5 size-1.5 shrink-0 rounded-full ${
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
                          <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                            {item.repo_id}
                          </Badge>
                        )}
                        {item.level === "warn" && (
                          <AlertTriangle className="size-3.5 text-[#eab308]" strokeWidth={1.75} />
                        )}
                      </div>
                      <p className="mt-0.5 text-xs text-zinc-400">{item.message}</p>
                    </div>
                  </div>
                  <span className="shrink-0 font-mono text-[11px] tabular-nums text-zinc-500">
                    {formatRelativeTime(item.created_at)}
                  </span>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
