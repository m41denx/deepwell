import { useCallback, useEffect, useState } from "react";
import { Link } from "wouter";
import { motion, useReducedMotion } from "motion/react";
import {
  ArrowUpRight,
  Compass,
  Database,
  RefreshCw,
  Search,
  SlidersHorizontal,
} from "lucide-react";
import { api, parseCardSummary, type Repository } from "../lib/api";
import {
  formatBytes,
  formatRelativeTime,
  inspectRouteFor,
  scheduleLabel,
  shortSHA,
} from "../lib/format";
import { useSSE } from "../lib/sse";
import { StatusBadge } from "../components/StatusBadge";

const STATUS_FILTERS = [
  { value: "", label: "All Statuses" },
  { value: "synced", label: "Synced" },
  { value: "syncing", label: "Syncing" },
  { value: "partial", label: "Partial" },
  { value: "upstream_gone", label: "Upstream Gone" },
  { value: "soft_takedown_review", label: "Soft Takedown" },
  { value: "upstream_restricted", label: "Restricted" },
  { value: "error", label: "Error" },
] as const;

export function LibraryPage() {
  const reducedMotion = useReducedMotion();
  const { lastJobEventAt } = useSSE();

  const [items, setItems] = useState<Repository[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [kindFilter, setKindFilter] = useState<string>("");
  const [originFilter, setOriginFilter] = useState<string>("");
  const [statusFilter, setStatusFilter] = useState<string>("");
  const [search, setSearch] = useState<string>("");
  const [syncingId, setSyncingId] = useState<number | null>(null);

  const loadRepos = useCallback(async () => {
    setError(null);
    try {
      const res = await api.listRepos({
        kind: kindFilter || undefined,
        origin: originFilter || undefined,
        status: statusFilter || undefined,
        q: search.trim() || undefined,
      });
      setItems(res.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load library");
    } finally {
      setLoading(false);
    }
  }, [kindFilter, originFilter, statusFilter, search]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadRepos();
    }, 150);
    return () => window.clearTimeout(timer);
  }, [loadRepos, lastJobEventAt]);

  const handleQuickSync = async (repoId: number) => {
    setSyncingId(repoId);
    try {
      await api.syncRepo(repoId);
      await loadRepos();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to trigger sync");
    } finally {
      setSyncingId(null);
    }
  };

  return (
    <motion.div
      initial={reducedMotion ? false : { opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.22, ease: "easeOut" }}
      className="space-y-6"
    >
      {/* Header */}
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-mono text-xs uppercase tracking-[0.2em] text-zinc-400">
            Local Registry
          </p>
          <h1 className="mt-1.5 text-3xl font-semibold tracking-tight text-white">
            Mirrored Library.{" "}
            <span className="text-zinc-500">Served locally over HF_ENDPOINT.</span>
          </h1>
        </div>
        <Link
          href="/explore"
          className="inline-flex h-10 items-center gap-2 rounded-xl bg-white px-4 text-sm font-medium text-zinc-950 transition-opacity hover:opacity-90"
        >
          <Compass className="size-4" strokeWidth={1.75} />
          Add Mirror
        </Link>
      </div>

      {/* Filters */}
      <div className="glass space-y-3 rounded-2xl p-4">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="relative flex-1 min-w-[220px]">
            <Search
              className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-zinc-500"
              strokeWidth={1.75}
            />
            <input
              type="text"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Filter mirrored repositories..."
              className="matte-input h-10 w-full rounded-xl pr-4 pl-10 text-sm text-white placeholder:text-zinc-500"
            />
          </div>

          <select
            value={kindFilter}
            onChange={(e) => setKindFilter(e.target.value)}
            className="matte-input h-10 rounded-xl px-3 font-mono text-xs text-zinc-200"
          >
            <option value="">All Kinds</option>
            <option value="model">Models</option>
            <option value="dataset">Datasets</option>
          </select>

          <select
            value={originFilter}
            onChange={(e) => setOriginFilter(e.target.value)}
            className="matte-input h-10 rounded-xl px-3 font-mono text-xs text-zinc-200"
          >
            <option value="">All Origins</option>
            <option value="curated">Curated</option>
            <option value="pull_through">Pull-Through</option>
          </select>

          <select
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
            className="matte-input h-10 rounded-xl px-3 font-mono text-xs text-zinc-200"
          >
            {STATUS_FILTERS.map((s) => (
              <option key={s.value || "all"} value={s.value}>
                {s.label}
              </option>
            ))}
          </select>
        </div>

        {/* Quick status pills */}
        <div className="flex flex-wrap items-center gap-1.5">
          {[
            { value: "", label: "All" },
            { value: "synced", label: "Synced" },
            { value: "upstream_gone", label: "Upstream Gone" },
            { value: "soft_takedown_review", label: "Soft Takedown" },
          ].map((pill) => (
            <button
              key={pill.value || "all"}
              type="button"
              aria-selected={statusFilter === pill.value}
              onClick={() => setStatusFilter(pill.value)}
              className="matte rounded-full px-3 py-1 font-mono text-[11px] text-zinc-300 cursor-pointer"
            >
              {pill.label}
            </button>
          ))}
        </div>
      </div>

      {error && (
        <div className="rounded-2xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Repository list */}
      {loading ? (
        <div className="space-y-3">
          {Array.from({ length: 4 }).map((_, i) => (
            <div key={i} className="glass h-24 animate-pulse rounded-2xl" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <div className="glass rounded-2xl py-16 text-center">
          <p className="text-sm text-zinc-300">No repositories in your library yet.</p>
          <p className="mt-1 text-xs text-zinc-500">
            Search Hugging Face to clone GGUF models, engram tables, or datasets into Deepwell.
          </p>
          <Link
            href="/explore"
            className="mt-4 inline-flex h-10 items-center gap-2 rounded-xl bg-white px-4 text-sm font-medium text-zinc-950"
          >
            <Compass className="size-4" strokeWidth={1.75} />
            Explore Hugging Face
          </Link>
        </div>
      ) : (
        <div className="space-y-3">
          {items.map((repo) => {
            const card = parseCardSummary(repo.card_summary);
            const pct =
              repo.total_selected_bytes > 0
                ? Math.min(
                    100,
                    Math.round((repo.stored_bytes / repo.total_selected_bytes) * 100),
                  )
                : repo.status === "synced"
                  ? 100
                  : 0;

            return (
              <div
                key={repo.id}
                className="glass flex flex-col gap-4 rounded-2xl p-5 transition-colors hover:border-white/20 sm:flex-row sm:items-center sm:justify-between"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Link
                      href={`/library/${repo.id}`}
                      className="truncate font-mono text-sm font-semibold text-white hover:underline sm:text-base"
                    >
                      {repo.repo_id}
                    </Link>
                    <StatusBadge status={repo.status} />
                    <StatusBadge status={repo.origin} hideDot />
                    <span className="inline-flex items-center gap-1 rounded-full border border-white/10 bg-white/[0.04] px-2 py-0.5 font-mono text-[10px] uppercase text-zinc-400">
                      {repo.kind === "dataset" && (
                        <Database className="size-2.5" strokeWidth={2} />
                      )}
                      {repo.kind}
                    </span>
                  </div>

                  <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-xs text-zinc-400">
                    <span>
                      {formatBytes(repo.stored_bytes)}
                      {repo.total_selected_bytes > 0
                        ? ` / ${formatBytes(repo.total_selected_bytes)} (${pct}%)`
                        : ""}
                    </span>
                    <span className="text-zinc-600">·</span>
                    <span>sha {shortSHA(repo.local_sha || repo.upstream_sha)}</span>
                    <span className="text-zinc-600">·</span>
                    <span>
                      schedule: {scheduleLabel(repo.schedule_cron, repo.sync_enabled)}
                    </span>
                    <span className="text-zinc-600">·</span>
                    <span>synced {formatRelativeTime(repo.last_synced_at)}</span>
                    {card.pipeline_tag && (
                      <>
                        <span className="text-zinc-600">·</span>
                        <span className="text-zinc-300">{card.pipeline_tag}</span>
                      </>
                    )}
                  </div>

                  {repo.last_error && (
                    <p className="mt-2 truncate font-mono text-xs text-[#ef4d4d]">
                      {repo.last_error}
                    </p>
                  )}
                </div>

                <div className="flex shrink-0 items-center gap-2">
                  <button
                    type="button"
                    disabled={syncingId === repo.id || repo.status === "syncing"}
                    onClick={() => void handleQuickSync(repo.id)}
                    className="matte inline-flex h-9 items-center gap-1.5 rounded-xl px-3 font-mono text-xs text-zinc-200 disabled:opacity-45 cursor-pointer"
                  >
                    <RefreshCw
                      className={`size-3.5 ${syncingId === repo.id ? "animate-spin" : ""}`}
                      strokeWidth={1.75}
                    />
                    Sync Now
                  </button>

                  <Link
                    href={inspectRouteFor(repo.kind, repo.repo_id)}
                    title="Inspect live upstream tree"
                    className="matte inline-flex h-9 items-center gap-1.5 rounded-xl px-3 font-mono text-xs text-zinc-300"
                  >
                    <SlidersHorizontal className="size-3.5" strokeWidth={1.75} />
                    Inspect
                  </Link>

                  <Link
                    href={`/library/${repo.id}`}
                    className="inline-flex h-9 items-center gap-1 rounded-xl bg-white px-3.5 text-xs font-medium text-zinc-950 transition-opacity hover:opacity-90"
                  >
                    Open
                    <ArrowUpRight className="size-3.5" strokeWidth={2} />
                  </Link>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </motion.div>
  );
}
