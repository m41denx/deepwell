import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "wouter";
import { Pause, Play, RefreshCw, Search, Square } from "lucide-react";
import { api, type ActivityLog, type SyncJob } from "@/lib/api";
import { formatBytes, formatRelativeTime } from "@/lib/format";
import { describeJobStage, describeJobSubtitle } from "@/lib/jobPhase";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { isOperationalActivityEvent, useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { ModelIcon } from "@/components/ModelIcon";
import { RepoName } from "@/components/RepoName";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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

const CATEGORY_FILTERS = [
  { id: "all", label: "All" },
  { id: "mirror", label: "Mirroring" },
  { id: "pullthrough", label: "Pull-through" },
  { id: "storage", label: "Storage" },
  { id: "scheduler", label: "Scheduler" },
] as const;

const EVENT_LABELS: Record<string, string> = {
  "mirror.created": "Mirror added",
  "mirror.updated": "Selection updated",
  "mirror.settings_updated": "Policy updated",
  "mirror.deleted": "Mirror deleted",
  "mirror.synced": "Synced",
  "mirror.sync_failed": "Sync failed",
  "mirror.sync_error": "Sync error",
  "mirror.dry_run": "Scan",
  "mirror.file_pulled": "File pulled",
  "mirror.job_canceled": "Job canceled",
  "mirror.upstream_gone": "Upstream removed",
  "mirror.upstream_restricted": "Upstream restricted",
  "mirror.soft_takedown": "Soft-takedown held",
  "mirror.soft_takedown_approved": "Advance approved",
  "mirror.snapshot_rollback": "Snapshot rollback",
  "mirror.snapshot_deleted": "Snapshot deleted",
  "pullthrough.cached": "Proxy cached",
  "pullthrough.guardrail_exceeded": "Proxy limit",
  "storage.gc": "Storage GC",
  "scheduler.invalid_cron": "Invalid cron",
  "scheduler.trigger_failed": "Schedule failed",
};

function labelForEvent(eventType: string): string {
  return EVENT_LABELS[eventType] ?? eventType.replace(/[._]/g, " ");
}

function categoryOfEvent(eventType: string): string {
  const dot = eventType.indexOf(".");
  return dot > 0 ? eventType.slice(0, dot) : "other";
}

export function ActivityPage() {
  useDocumentTitle("Activity Log");
  const { recentEvents, progressByJob, jobUpdates, lastJobEventAt } = useSSE();

  const [entries, setEntries] = useState<ActivityLog[]>([]);
  const [jobs, setJobs] = useState<SyncJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyJobId, setBusyJobId] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [category, setCategory] = useState<string>("all");
  const [level, setLevel] = useState<string>("all");
  const [q, setQ] = useState<string>("");

  const loadActivity = useCallback(async () => {
    try {
      const [res, jobsRes] = await Promise.all([
        api.listActivity({
          category: category === "all" ? undefined : category,
          level: level === "all" ? undefined : level,
          q: q.trim() || undefined,
          limit: 200,
        }),
        api.listJobs(30),
      ]);
      setEntries(res.items ?? []);
      setJobs(jobsRes.items ?? []);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load activity log");
    } finally {
      setLoading(false);
    }
  }, [category, level, q]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadActivity();
    }, 150);
    return () => window.clearTimeout(timer);
  }, [loadActivity, lastJobEventAt]);

  const activeJobs = useMemo(() => {
    const map = new Map<number, SyncJob>();
    for (const j of jobs) {
      if (j.status === "queued" || j.status === "running" || j.status === "paused") {
        map.set(j.id, j);
      }
    }
    for (const j of Object.values(jobUpdates)) {
      if (j.status === "queued" || j.status === "running" || j.status === "paused") {
        const prev = map.get(j.id);
        map.set(j.id, prev ? { ...prev, ...j, repository: j.repository ?? prev.repository } : j);
      } else {
        map.delete(j.id);
      }
    }
    return Array.from(map.values()).sort((a, b) => b.id - a.id);
  }, [jobs, jobUpdates]);

  const mergedEntries = useMemo(() => {
    const queryLower = q.trim().toLowerCase();
    const seen = new Set<string>();
    const combined: ActivityLog[] = [];

    for (const item of [...recentEvents, ...entries]) {
      if (!isOperationalActivityEvent(item.event_type)) continue;
      if (category !== "all" && categoryOfEvent(item.event_type) !== category) continue;
      if (level !== "all" && item.level !== level) continue;
      if (queryLower) {
        const hay = `${item.repo_id} ${item.message} ${item.event_type}`.toLowerCase();
        if (!hay.includes(queryLower)) continue;
      }

      const key =
        item.id > 0
          ? `id:${item.id}`
          : `${item.event_type}:${item.created_at}:${item.message}`;
      if (seen.has(key)) continue;
      seen.add(key);
      combined.push(item);
    }
    return combined;
  }, [recentEvents, entries, category, level, q]);

  const handleJobAction = async (id: number, fn: (jobId: number) => Promise<unknown>) => {
    setBusyJobId(id);
    try {
      await fn(id);
      await loadActivity();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Job action failed");
    } finally {
      setBusyJobId(null);
    }
  };

  return (
    <div className="min-w-0 space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Activity log</h1>
          <p className="text-sm text-zinc-400">
            Live background transfers and operational history of mirroring, scanning, file pulls,
            pull-through proxying, and storage maintenance.
          </p>
        </div>

        <Button type="button" variant="secondary" size="sm" onClick={() => void loadActivity()}>
          <RefreshCw className="size-3.5" strokeWidth={1.75} />
          Refresh
        </Button>
      </div>

      {/* Live Active Jobs Section */}
      {activeJobs.length > 0 && (
        <section className="space-y-3">
          <div className="flex items-center gap-2">
            <h2 className="text-xs font-medium tracking-wide text-zinc-400 uppercase">
              In progress
            </h2>
            <Badge variant="info" className="px-1.5 py-0 text-[10px] tabular-nums">
              {activeJobs.length}
            </Badge>
          </div>

          <div className="space-y-2.5">
            {activeJobs.map((job) => {
              const prog = progressByJob[job.id];
              const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
              const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
              const pct =
                bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
              const repoLabel =
                prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;
              const subtitle = describeJobSubtitle(job, prog);
              const stage = describeJobStage(job, prog, pct);
              const isPaused = job.status === "paused";

              return (
                <div key={job.id} className="glass min-w-0 overflow-hidden rounded-xl p-4">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex min-w-0 flex-1 items-center gap-3 overflow-hidden">
                      <ModelIcon repoId={repoLabel} kind={job.repository?.kind} size="card" />
                      <div className="min-w-0 flex-1 space-y-0.5 overflow-hidden">
                        <Link
                          href={`/library/${job.repository_id}`}
                          className="block max-w-full min-w-0 overflow-hidden text-ellipsis whitespace-nowrap hover:underline"
                        >
                          <RepoName repoId={repoLabel} size="sm" />
                        </Link>
                        <p className="truncate font-mono text-[11px] text-zinc-500">{subtitle}</p>
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-1.5">
                      {isPaused ? (
                        <Button
                          type="button"
                          variant="secondary"
                          size="xs"
                          title="Resume job"
                          aria-label="Resume job"
                          className="size-7 px-0 sm:w-auto sm:px-2.5"
                          disabled={busyJobId === job.id}
                          onClick={() => void handleJobAction(job.id, api.resumeJob)}
                        >
                          <Play className="size-3" strokeWidth={2} />
                          <span className="hidden sm:inline">Resume</span>
                        </Button>
                      ) : (
                        <Button
                          type="button"
                          variant="secondary"
                          size="xs"
                          title="Pause job"
                          aria-label="Pause job"
                          className="size-7 px-0 sm:w-auto sm:px-2.5"
                          disabled={busyJobId === job.id}
                          onClick={() => void handleJobAction(job.id, api.pauseJob)}
                        >
                          <Pause className="size-3" strokeWidth={2} />
                          <span className="hidden sm:inline">Pause</span>
                        </Button>
                      )}
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        title="Cancel job"
                        aria-label="Cancel job"
                        className="size-7 px-0 sm:w-auto sm:px-2.5"
                        disabled={busyJobId === job.id}
                        onClick={() => void handleJobAction(job.id, api.cancelJob)}
                      >
                        <Square className="size-3" strokeWidth={2} />
                        <span className="hidden sm:inline">Cancel</span>
                      </Button>
                    </div>
                  </div>

                  <div className="mt-3 h-1.5 overflow-hidden rounded-full bg-white/[0.08]">
                    <div
                      className={cn(
                        "h-full rounded-full transition-[width] duration-200",
                        isPaused
                          ? "bg-[#eab308]"
                          : job.status === "queued"
                            ? "bg-zinc-500"
                            : "bg-[#5b9cf3]",
                      )}
                      style={{ width: `${pct}%` }}
                    />
                  </div>

                  <div className="mt-2 flex items-center justify-between gap-2 font-mono text-[11px] text-zinc-400 tabular-nums">
                    <span>
                      {bytesTotal > 0
                        ? `${formatBytes(bytesDone)} / ${formatBytes(bytesTotal)} (${pct}%)`
                        : isPaused
                          ? "Paused"
                          : "0 B"}
                    </span>
                    <span>{stage}</span>
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      )}

      {/* Unboxed Filter Controls */}
      <div className="space-y-3">
        <div className="flex flex-col gap-2 sm:flex-row">
          <div className="relative flex-1">
            <Search
              className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-zinc-500"
              strokeWidth={1.75}
            />
            <Input
              value={q}
              onChange={(e) => setQ(e.target.value)}
              placeholder="Filter by repository, event, or message..."
              className="pl-9"
            />
          </div>
          <Select value={level} onValueChange={setLevel}>
            <SelectTrigger className="w-full sm:w-40">
              <SelectValue placeholder="Severity" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All levels</SelectItem>
              <SelectItem value="info">Info</SelectItem>
              <SelectItem value="warn">Warnings</SelectItem>
              <SelectItem value="error">Errors</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-1.5">
            {CATEGORY_FILTERS.map((f) => {
              const selected = category === f.id;
              return (
                <button
                  key={f.id}
                  type="button"
                  aria-selected={selected}
                  onClick={() => setCategory(f.id)}
                  className={cn(
                    "cursor-pointer rounded-full px-3 py-1 text-xs font-medium transition-colors",
                    selected
                      ? "bg-zinc-100 text-zinc-950"
                      : "matte text-zinc-400 hover:text-zinc-100",
                  )}
                >
                  {f.label}
                </button>
              );
            })}
          </div>

          {!loading && (
            <span className="text-xs text-zinc-500 tabular-nums">
              {mergedEntries.length} {mergedEntries.length === 1 ? "event" : "events"}
            </span>
          )}
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Activity Table */}
      <div className="min-w-0 border-t border-white/[0.08]">
        {loading ? (
          <div className="space-y-3 pt-4">
            {Array.from({ length: 6 }).map((_, i) => (
              <div key={i} className="h-10 rounded-lg bg-white/[0.03]" />
            ))}
          </div>
        ) : mergedEntries.length === 0 ? (
          <div className="py-16 text-center">
            <p className="text-sm font-medium text-zinc-200">No operational activity recorded</p>
            <p className="mt-1 text-xs text-zinc-500">
              Completed syncs, scans, single-file pulls, pull-through cache hits, and storage GC
              runs will appear here.
            </p>
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>Operation</TableHead>
                <TableHead>Repository</TableHead>
                <TableHead>Details</TableHead>
                <TableHead className="text-right">Time</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {mergedEntries.map((item, idx) => (
                <TableRow key={`${item.id}-${idx}`}>
                  <TableCell>
                    <div className="inline-flex items-center gap-2">
                      <span
                        className={cn(
                          "size-1.5 shrink-0 rounded-full",
                          item.level === "error"
                            ? "bg-[#ef4d4d]"
                            : item.level === "warn"
                              ? "bg-[#eab308]"
                              : "bg-[#3ec46d]",
                        )}
                        aria-hidden="true"
                      />
                      <Badge
                        variant={
                          item.level === "error"
                            ? "destructive"
                            : item.level === "warn"
                              ? "warning"
                              : "secondary"
                        }
                        className="text-[11px]"
                      >
                        {labelForEvent(item.event_type)}
                      </Badge>
                    </div>
                  </TableCell>
                  <TableCell>
                    {item.repo_id ? (
                      <div className="inline-flex items-center gap-2">
                        <ModelIcon repoId={item.repo_id} size="sm" />
                        <RepoName repoId={item.repo_id} size="sm" />
                      </div>
                    ) : (
                      <span className="text-xs text-zinc-500">System</span>
                    )}
                  </TableCell>
                  <TableCell className="max-w-md truncate text-xs text-zinc-300" title={item.message}>
                    {item.message}
                  </TableCell>
                  <TableCell
                    className="text-right text-xs text-zinc-400 tabular-nums"
                    title={item.created_at}
                  >
                    {formatRelativeTime(item.created_at)}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </div>
    </div>
  );
}
