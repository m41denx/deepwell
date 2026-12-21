import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { Link, useLocation } from "wouter";
import {
  AlertTriangle,
  ArrowUpRight,
  Check,
  Compass,
  Copy,
  Database,
  RefreshCw,
  Search,
  Square,
} from "lucide-react";
import {
  api,
  type ActivityLog,
  type DashboardResponse,
  type Repository,
  type SyncJob,
} from "@/lib/api";
import {
  formatBytes,
  formatETA,
  formatRelativeTime,
  formatSpeed,
  inspectRouteFor,
  parseHFInput,
} from "@/lib/format";
import { useSSE } from "@/lib/sse";
import { RepoName } from "@/components/RepoName";
import { StatusBadge } from "@/components/StatusBadge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function DashboardPage() {
  const [, setLocation] = useLocation();
  const { progressByJob, jobUpdates, recentEvents, lastJobEventAt } = useSSE();

  const [data, setData] = useState<DashboardResponse | null>(null);
  const [recentRepos, setRecentRepos] = useState<Repository[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [cancelingId, setCancelingId] = useState<number | null>(null);

  const [quickInput, setQuickInput] = useState("");
  const [copiedEndpoint, setCopiedEndpoint] = useState(false);

  const loadDashboard = useCallback(async () => {
    try {
      const [dash, reposRes] = await Promise.all([api.getDashboard(), api.listRepos()]);
      setData(dash);
      setRecentRepos((reposRes.items ?? []).slice(0, 6));
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load overview");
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
    return combined.slice(0, 12);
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

  const handleQuickJump = (e: FormEvent) => {
    e.preventDefault();
    const raw = quickInput.trim();
    if (!raw) {
      setLocation("/explore");
      return;
    }
    const parsed = parseHFInput(raw);
    if (parsed) {
      setLocation(inspectRouteFor(parsed.kind ?? "model", parsed.repoId));
      return;
    }
    setLocation("/explore");
  };

  const endpointUrl = typeof window !== "undefined" ? window.location.origin : "";

  const handleCopyEndpoint = async () => {
    try {
      await navigator.clipboard.writeText(`export HF_ENDPOINT=${endpointUrl}`);
      setCopiedEndpoint(true);
      window.setTimeout(() => setCopiedEndpoint(false), 1800);
    } catch {
      // ignore
    }
  };

  const stats = data?.stats;
  const activeCount = Math.max(liveActiveJobs.length, stats?.active_jobs ?? 0);
  const parsedQuick = parseHFInput(quickInput);

  return (
    <div className="space-y-8">
      {/* Page Header */}
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Overview</h1>
          <p className="text-sm text-zinc-400">
            Local registry state, active transfers, and upstream preservation status.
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
              Explore Hugging Face
            </Link>
          </Button>
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Unified hyprr Hairline Stats Strip */}
      <div className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-white/[0.09] bg-white/[0.08] lg:grid-cols-4">
        <div className="bg-[#0b0b0e]/90 px-5 py-4 backdrop-blur-xl">
          <p className="text-xs font-medium text-zinc-400">Repositories</p>
          <p className="mt-2 text-[28px] leading-none font-semibold tracking-tight text-zinc-50 tabular-nums">
            {loading ? "—" : (stats?.total_repos ?? 0)}
          </p>
          <p className="mt-2 text-xs text-zinc-500 tabular-nums">
            {stats
              ? `${stats.models_count} models, ${stats.datasets_count} datasets`
              : "Mirrored locally"}
          </p>
        </div>

        <div className="bg-[#0b0b0e]/90 px-5 py-4 backdrop-blur-xl">
          <p className="text-xs font-medium text-zinc-400">Stored volume</p>
          <p className="mt-2 text-[28px] leading-none font-semibold tracking-tight text-zinc-50 tabular-nums">
            {loading ? "—" : formatBytes(stats?.stored_bytes ?? 0)}
          </p>
          <p className="mt-2 text-xs text-zinc-500">
            {stats?.storage_type === "s3" ? "S3 object store" : "Local filesystem"}
          </p>
        </div>

        <div className="bg-[#0b0b0e]/90 px-5 py-4 backdrop-blur-xl">
          <p className="text-xs font-medium text-zinc-400">Active transfers</p>
          <p className="mt-2 flex items-baseline gap-2 text-[28px] leading-none font-semibold tracking-tight text-zinc-50 tabular-nums">
            <span>{loading ? "—" : activeCount}</span>
            {activeCount > 0 && (
              <span className="size-2 rounded-full bg-[#5b9cf3]" aria-hidden="true" />
            )}
          </p>
          <p className="mt-2 text-xs text-zinc-500">
            {activeCount > 0 ? "Sync queue running" : "Queue idle"}
          </p>
        </div>

        <div className="bg-[#0b0b0e]/90 px-5 py-4 backdrop-blur-xl">
          <p className="text-xs font-medium text-zinc-400">Preserved</p>
          <p className="mt-2 flex items-baseline gap-2 text-[28px] leading-none font-semibold tracking-tight text-zinc-50 tabular-nums">
            <span>{loading ? "—" : (stats?.protected_count ?? 0)}</span>
            {(stats?.protected_count ?? 0) > 0 && (
              <span className="size-2 rounded-full bg-[#eab308]" aria-hidden="true" />
            )}
          </p>
          <p className="mt-2 text-xs text-zinc-500">Upstream removed or held</p>
        </div>
      </div>

      {/* Asymmetric 2-Column Workspace */}
      <div className="grid grid-cols-1 gap-8 lg:grid-cols-12">
        {/* Main Column */}
        <div className="space-y-8 lg:col-span-8">
          {/* Active Transfers Section */}
          {liveActiveJobs.length > 0 && (
            <section className="space-y-3">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-medium text-zinc-200">Active transfers</h2>
                <Link
                  href="/jobs"
                  className="text-xs text-zinc-400 transition-colors hover:text-zinc-100"
                >
                  Open queue
                </Link>
              </div>

              <div className="space-y-3">
                {liveActiveJobs.map((job) => {
                  const prog = progressByJob[job.id];
                  const bytesDone = prog ? prog.bytes_done : job.transferred_bytes;
                  const bytesTotal = prog ? prog.bytes_total : job.total_bytes;
                  const pct =
                    bytesTotal > 0 ? Math.min(100, Math.round((bytesDone / bytesTotal) * 100)) : 0;
                  const currentFile = prog?.file || job.current_file || "Preparing transfer...";
                  const repoLabel =
                    prog?.repo_id || job.repository?.repo_id || `Repo #${job.repository_id}`;
                  const completedFiles = prog ? prog.completed_files : job.completed_files;
                  const totalFiles = prog ? prog.total_files : job.total_files;

                  return (
                    <div key={job.id} className="glass rounded-xl p-4">
                      <div className="flex flex-wrap items-start justify-between gap-3">
                        <div className="min-w-0 space-y-1">
                          <div className="flex flex-wrap items-center gap-2.5">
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
                          disabled={cancelingId === job.id}
                          onClick={() => void handleCancelJob(job.id)}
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
                        <span className="flex items-center gap-3">
                          <span>
                            {formatBytes(bytesDone)} / {formatBytes(bytesTotal)} ({pct}%)
                          </span>
                          {totalFiles > 0 && (
                            <span className="text-zinc-500">
                              {completedFiles} of {totalFiles} files
                            </span>
                          )}
                        </span>
                        <span className="font-mono text-[11px] text-zinc-400">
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

          {/* Library Snapshot or Actionable Empty State */}
          <section className="space-y-3">
            <div className="flex items-center justify-between border-b border-white/[0.08] pb-3">
              <h2 className="text-sm font-medium text-zinc-200">Mirrored repositories</h2>
              <Link
                href="/library"
                className="text-xs text-zinc-400 transition-colors hover:text-zinc-100"
              >
                View library
              </Link>
            </div>

            {recentRepos.length === 0 ? (
              <div className="glass rounded-xl p-6">
                <h3 className="text-base font-medium text-zinc-100">Mirror your first repository</h3>
                <p className="mt-1 max-w-lg text-sm text-zinc-400">
                  Paste any Hugging Face repository ID or URL to pick specific GGUF quantizations,
                  engram tables, or dataset splits before downloading.
                </p>

                <form onSubmit={handleQuickJump} className="mt-4 flex flex-col gap-2 sm:flex-row">
                  <div className="relative flex-1">
                    <Search
                      className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-zinc-500"
                      strokeWidth={1.75}
                    />
                    <Input
                      value={quickInput}
                      onChange={(e) => setQuickInput(e.target.value)}
                      placeholder="unsloth/Qwen4-35B-A3B-GGUF or https://huggingface.co/..."
                      className="pl-9"
                    />
                  </div>
                  <Button type="submit" className="shrink-0">
                    {parsedQuick ? (
                      <>
                        Inspect repository
                        <ArrowUpRight className="size-3.5" strokeWidth={2} />
                      </>
                    ) : (
                      "Explore"
                    )}
                  </Button>
                </form>

                <div className="mt-4 flex flex-wrap items-center gap-2 text-xs text-zinc-500">
                  <span>Quick inspect:</span>
                  <Link
                    href="/explore/model/unsloth/Qwen4-35B-A3B-GGUF"
                    className="matte rounded-md px-2.5 py-1 font-mono text-[11px] text-zinc-300 hover:text-white"
                  >
                    unsloth/Qwen4-35B-A3B-GGUF
                  </Link>
                  <Link
                    href="/explore"
                    className="matte rounded-md px-2.5 py-1 text-[11px] text-zinc-300 hover:text-white"
                  >
                    Trending GGUF models
                  </Link>
                </div>
              </div>
            ) : (
              <div className="divide-y divide-white/[0.06]">
                {recentRepos.map((repo) => (
                  <Link
                    key={repo.id}
                    href={`/library/${repo.id}`}
                    className="group flex flex-wrap items-center justify-between gap-3 py-3 transition-colors hover:bg-white/[0.02] -mx-2 px-2 rounded-lg"
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      {repo.kind === "dataset" && (
                        <Database className="size-3.5 shrink-0 text-zinc-500" strokeWidth={1.75} />
                      )}
                      <RepoName repoId={repo.repo_id} />
                    </div>
                    <div className="flex shrink-0 items-center gap-5 text-xs">
                      <StatusBadge status={repo.status} appearance="inline" />
                      <span className="w-20 text-right font-mono text-zinc-400 tabular-nums">
                        {formatBytes(repo.stored_bytes)}
                      </span>
                      <span className="hidden w-20 text-right text-zinc-500 tabular-nums sm:inline">
                        {repo.last_synced_at ? formatRelativeTime(repo.last_synced_at) : "Never"}
                      </span>
                    </div>
                  </Link>
                ))}
              </div>
            )}
          </section>
        </div>

        {/* Right Rail */}
        <aside className="space-y-8 lg:col-span-4">
          {/* Endpoint Box */}
          <section className="glass rounded-xl p-4 space-y-3">
            <div className="flex items-center justify-between">
              <h2 className="text-xs font-medium text-zinc-300">Client endpoint</h2>
              <Badge variant="outline">HF compatible</Badge>
            </div>

            <div className="flex items-center justify-between gap-2 rounded-lg border border-white/[0.08] bg-[#09090b]/80 px-3 py-2">
              <code className="truncate font-mono text-xs text-zinc-200">{endpointUrl}</code>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                onClick={() => void handleCopyEndpoint()}
                title="Copy export HF_ENDPOINT"
              >
                {copiedEndpoint ? (
                  <Check className="size-3.5 text-[#3ec46d]" strokeWidth={2} />
                ) : (
                  <Copy className="size-3.5 text-zinc-400" strokeWidth={1.75} />
                )}
              </Button>
            </div>

            <p className="text-xs leading-relaxed text-zinc-500">
              Set <code className="font-mono text-zinc-300">HF_ENDPOINT</code> in{" "}
              <code className="font-mono text-zinc-300">huggingface_hub</code>, vLLM, or Unsloth
              Studio to serve mirrored weights offline.
            </p>
          </section>

          {/* Activity Feed (Unboxed) */}
          <section className="space-y-3">
            <div className="flex items-center justify-between border-b border-white/[0.08] pb-3">
              <h2 className="text-sm font-medium text-zinc-200">Recent activity</h2>
              <span className="text-xs text-zinc-500 tabular-nums">
                {mergedActivity.length}
              </span>
            </div>

            {mergedActivity.length === 0 ? (
              <p className="py-4 text-xs text-zinc-500">No events recorded yet.</p>
            ) : (
              <div className="divide-y divide-white/[0.06]">
                {mergedActivity.map((item, idx) => (
                  <div
                    key={`${item.id}-${idx}`}
                    className="flex items-start justify-between gap-3 py-2.5 first:pt-0"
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
                      <div className="min-w-0 space-y-0.5">
                        <p className="text-xs leading-snug text-zinc-200">{item.message}</p>
                        <div className="flex flex-wrap items-center gap-2 text-[11px] text-zinc-500">
                          <span className="font-mono">{item.event_type}</span>
                          {item.repo_id && (
                            <span className="truncate font-mono text-zinc-400">{item.repo_id}</span>
                          )}
                          {item.level === "warn" && (
                            <AlertTriangle className="size-3 text-[#eab308]" strokeWidth={1.75} />
                          )}
                        </div>
                      </div>
                    </div>
                    <span className="shrink-0 text-[11px] text-zinc-500 tabular-nums">
                      {formatRelativeTime(item.created_at)}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </section>
        </aside>
      </div>
    </div>
  );
}
