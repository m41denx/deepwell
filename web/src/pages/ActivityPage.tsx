import { useCallback, useEffect, useMemo, useState } from "react";
import { RefreshCw, Search } from "lucide-react";
import { api, type ActivityLog } from "@/lib/api";
import { formatRelativeTime } from "@/lib/format";
import { isOperationalActivityEvent, useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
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
  "mirror.sync_started": "Sync started",
  "mirror.synced": "Synced",
  "mirror.sync_failed": "Sync failed",
  "mirror.sync_error": "Sync error",
  "mirror.dry_run": "Scan",
  "mirror.file_pulled": "File pulled",
  "mirror.job_paused": "Job paused",
  "mirror.job_resumed": "Job resumed",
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
  const { recentEvents, lastJobEventAt } = useSSE();

  const [entries, setEntries] = useState<ActivityLog[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [category, setCategory] = useState<string>("all");
  const [level, setLevel] = useState<string>("all");
  const [q, setQ] = useState<string>("");

  const loadActivity = useCallback(async () => {
    try {
      const res = await api.listActivity({
        category: category === "all" ? undefined : category,
        level: level === "all" ? undefined : level,
        q: q.trim() || undefined,
        limit: 200,
      });
      setEntries(res.items ?? []);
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

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Activity log</h1>
          <p className="text-sm text-zinc-400">
            Operational history of mirroring, scanning, file pulls, pull-through proxying,
            scheduling, and storage maintenance.
          </p>
        </div>

        <Button type="button" variant="secondary" size="sm" onClick={() => void loadActivity()}>
          <RefreshCw className="size-3.5" strokeWidth={1.75} />
          Refresh
        </Button>
      </div>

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
      <div className="border-t border-white/[0.08]">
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
              Mirror syncs, dry-run scans, single-file pulls, pull-through cache hits, and storage
              GC runs will appear here.
            </p>
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead className="w-36">Operation</TableHead>
                <TableHead className="w-64">Repository</TableHead>
                <TableHead>Details</TableHead>
                <TableHead className="w-28 text-right">Time</TableHead>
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
                      <RepoName repoId={item.repo_id} size="sm" />
                    ) : (
                      <span className="text-xs text-zinc-500">System</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <p className="text-xs leading-relaxed text-zinc-300">{item.message}</p>
                    <p className="mt-0.5 font-mono text-[10px] text-zinc-500">{item.event_type}</p>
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
