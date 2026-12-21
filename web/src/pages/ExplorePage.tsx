import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { Link, useLocation } from "wouter";
import { motion, useReducedMotion } from "motion/react";
import {
  ArrowUpRight,
  CheckCircle2,
  Database,
  Download,
  Heart,
  Lock,
  Search,
  Sparkles,
} from "lucide-react";
import { api, type RemoteRepo } from "../lib/api";
import {
  formatCompactNumber,
  formatRelativeTime,
  inspectRouteFor,
  parseHFInput,
  type RepoKind,
} from "../lib/format";

const QUICK_FILTERS = [
  { id: "", label: "All" },
  { id: "gguf", label: "GGUF" },
  { id: "engram", label: "Engram" },
  { id: "vision", label: "Vision" },
  { id: "audio", label: "Audio" },
] as const;

const SORT_OPTIONS = [
  { value: "trending", label: "Trending" },
  { value: "downloads", label: "Downloads" },
  { value: "lastModified", label: "Updated" },
] as const;

export function ExplorePage() {
  const reducedMotion = useReducedMotion();
  const [, setLocation] = useLocation();

  const [kind, setKind] = useState<RepoKind>("model");
  const [query, setQuery] = useState("");
  const [activeFilter, setActiveFilter] = useState<string>("gguf");
  const [sort, setSort] = useState<string>("trending");

  const [items, setItems] = useState<RemoteRepo[]>([]);
  const [mirroredSet, setMirroredSet] = useState<Set<string>>(new Set());
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const parsedDirect = useMemo(() => parseHFInput(query), [query]);

  const runSearch = useCallback(
    async (opts: { q: string; kind: RepoKind; filter: string; sort: string }) => {
      setLoading(true);
      setError(null);
      try {
        // For "engram", append engram to query if not already present since HF hub tags vary
        let effectiveQuery = opts.q.trim();
        let effectiveFilter = opts.filter;
        if (opts.filter === "engram") {
          effectiveFilter = "";
          if (!effectiveQuery.toLowerCase().includes("engram")) {
            effectiveQuery = effectiveQuery ? `${effectiveQuery} engram` : "engram gguf";
          }
        } else if (opts.filter === "vision") {
          effectiveFilter = opts.kind === "model" ? "image-text-to-text" : "";
        } else if (opts.filter === "audio") {
          effectiveFilter = opts.kind === "model" ? "automatic-speech-recognition" : "";
        } else if (opts.kind === "dataset" && opts.filter === "gguf") {
          effectiveFilter = "";
        }

        const res = await api.searchExplore({
          q: effectiveQuery,
          kind: opts.kind,
          filter: effectiveFilter,
          sort: opts.sort,
          limit: 30,
        });
        setItems(res.items ?? []);
        setMirroredSet(new Set(res.mirrored_ids ?? []));
      } catch (err) {
        setError(err instanceof Error ? err.message : "Search failed");
      } finally {
        setLoading(false);
      }
    },
    [],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void runSearch({ q: query, kind, filter: activeFilter, sort });
    }, 280);
    return () => window.clearTimeout(timer);
  }, [query, kind, activeFilter, sort, runSearch]);

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (parsedDirect) {
      const targetKind = parsedDirect.kind ?? kind;
      setLocation(inspectRouteFor(targetKind, parsedDirect.repoId));
      return;
    }
    void runSearch({ q: query, kind, filter: activeFilter, sort });
  };

  return (
    <motion.div
      initial={reducedMotion ? false : { opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.22, ease: "easeOut" }}
      className="space-y-6"
    >
      {/* Header */}
      <div>
        <p className="font-mono text-xs uppercase tracking-[0.2em] text-zinc-400">
          Explore Upstream
        </p>
        <h1 className="mt-1.5 text-3xl font-semibold tracking-tight text-white">
          Browse Hugging Face.{" "}
          <span className="text-zinc-500">Pick exact quants before pulling.</span>
        </h1>
      </div>

      {/* Search & Filter Panel */}
      <div className="glass space-y-4 rounded-2xl p-5">
        <form onSubmit={handleSubmit} className="flex flex-col gap-2.5 sm:flex-row">
          <div className="relative flex-1">
            <Search
              className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-zinc-500"
              strokeWidth={1.75}
            />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search models (e.g. qwen3 gguf) or paste org/repo or https://huggingface.co/..."
              className="matte-input h-11 w-full rounded-xl pr-4 pl-10 text-sm text-white placeholder:text-zinc-500"
            />
          </div>
          <button
            type="submit"
            className="inline-flex h-11 shrink-0 items-center justify-center gap-2 rounded-xl bg-white px-5 text-sm font-medium text-zinc-950 transition-opacity hover:opacity-90 cursor-pointer"
          >
            {parsedDirect ? (
              <>
                Inspect Repo
                <ArrowUpRight className="size-4" strokeWidth={2} />
              </>
            ) : (
              "Search"
            )}
          </button>
        </form>

        {/* Direct URL / org/repo quick-open banner */}
        {parsedDirect && (
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-4 py-3">
            <div className="flex items-center gap-2.5 text-sm">
              <Sparkles className="size-4 text-[#3ec46d]" strokeWidth={1.75} />
              <span className="text-zinc-200">
                Direct repository detected:{" "}
                <strong className="font-mono text-white">{parsedDirect.repoId}</strong>
                {parsedDirect.revision && (
                  <span className="ml-1.5 font-mono text-xs text-zinc-400">
                    @{parsedDirect.revision}
                  </span>
                )}
              </span>
            </div>
            <Link
              href={inspectRouteFor(parsedDirect.kind ?? kind, parsedDirect.repoId)}
              className="inline-flex items-center gap-1.5 rounded-lg bg-white px-3 py-1.5 text-xs font-medium text-zinc-950"
            >
              Inspect &amp; Select Files
              <ArrowUpRight className="size-3.5" strokeWidth={2} />
            </Link>
          </div>
        )}

        {/* Controls row: Models/Datasets toggle, Quick Filter Chips, Sort */}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            {/* Kind toggle */}
            <div className="inline-flex rounded-full border border-white/10 bg-white/[0.03] p-0.5">
              <button
                type="button"
                onClick={() => setKind("model")}
                className={`rounded-full px-3 py-1 text-xs font-medium transition-colors cursor-pointer ${
                  kind === "model"
                    ? "bg-white text-zinc-950"
                    : "text-zinc-400 hover:text-zinc-100"
                }`}
              >
                Models
              </button>
              <button
                type="button"
                onClick={() => {
                  setKind("dataset");
                  if (activeFilter === "gguf" || activeFilter === "engram") {
                    setActiveFilter("");
                  }
                }}
                className={`rounded-full px-3 py-1 text-xs font-medium transition-colors cursor-pointer ${
                  kind === "dataset"
                    ? "bg-white text-zinc-950"
                    : "text-zinc-400 hover:text-zinc-100"
                }`}
              >
                Datasets
              </button>
            </div>

            {kind === "model" && (
              <div className="flex flex-wrap items-center gap-1.5">
                {QUICK_FILTERS.map((f) => (
                  <button
                    key={f.id || "all"}
                    type="button"
                    aria-selected={activeFilter === f.id}
                    onClick={() => setActiveFilter(f.id)}
                    className="matte rounded-full px-3 py-1 font-mono text-xs text-zinc-300 cursor-pointer"
                  >
                    {f.label}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="flex items-center gap-2">
            <span className="font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-500">
              Sort
            </span>
            <select
              value={sort}
              onChange={(e) => setSort(e.target.value)}
              className="matte-input rounded-xl px-3 py-1.5 font-mono text-xs text-zinc-200"
            >
              {SORT_OPTIONS.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
          </div>
        </div>
      </div>

      {/* Error */}
      {error && (
        <div className="rounded-2xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Results Grid */}
      {loading ? (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {Array.from({ length: 6 }).map((_, i) => (
            <div
              key={i}
              className="glass h-32 animate-pulse rounded-2xl p-5"
            />
          ))}
        </div>
      ) : items.length === 0 ? (
        <div className="glass rounded-2xl py-16 text-center">
          <p className="text-sm text-zinc-300">No repositories matched your search.</p>
          <p className="mt-1 text-xs text-zinc-500">
            Try another query or paste an exact <span className="font-mono text-zinc-300">org/repo</span> ID above.
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {items.map((repo) => {
            const repoKind = (repo.kind || kind) as RepoKind;
            const isMirrored = mirroredSet.has(repo.id);
            return (
              <Link
                key={`${repoKind}:${repo.id}`}
                href={inspectRouteFor(repoKind, repo.id)}
                className="glass group flex flex-col justify-between rounded-2xl p-5 transition-colors hover:border-white/20 hover:bg-white/[0.04]"
              >
                <div>
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5 font-mono text-xs text-zinc-500">
                        {repoKind === "dataset" ? (
                          <Database className="size-3.5" strokeWidth={1.75} />
                        ) : null}
                        <span>{repo.author || repo.id.split("/")[0]}</span>
                      </div>
                      <h3 className="mt-0.5 truncate font-mono text-sm font-medium text-white group-hover:text-white">
                        {repo.id}
                      </h3>
                    </div>

                    <div className="flex shrink-0 items-center gap-1.5">
                      {isMirrored && (
                        <span className="inline-flex items-center gap-1 rounded-full border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-2 py-0.5 font-mono text-[10px] text-[#3ec46d]">
                          <CheckCircle2 className="size-3" strokeWidth={2} />
                          In Deepwell
                        </span>
                      )}
                      {repo.gated && (
                        <span
                          title="Gated repository (requires HF token)"
                          className="inline-flex items-center gap-1 rounded-full border border-[#eab308]/30 bg-[#eab308]/10 px-2 py-0.5 font-mono text-[10px] text-[#eab308]"
                        >
                          <Lock className="size-2.5" strokeWidth={2} />
                          Gated
                        </span>
                      )}
                    </div>
                  </div>

                  {/* Tags / Pipeline / License */}
                  <div className="mt-3 flex flex-wrap items-center gap-1.5">
                    {repo.pipeline_tag && (
                      <span className="rounded-full border border-white/10 bg-white/[0.04] px-2.5 py-0.5 font-mono text-[10px] text-zinc-300">
                        {repo.pipeline_tag}
                      </span>
                    )}
                    {repo.license && (
                      <span className="rounded-full border border-white/10 bg-white/[0.03] px-2.5 py-0.5 font-mono text-[10px] text-zinc-400">
                        {repo.license}
                      </span>
                    )}
                    {(repo.tags ?? [])
                      .filter((t) => /gguf|engram|vision|audio|mlx|safetensors/i.test(t))
                      .slice(0, 3)
                      .map((tag) => (
                        <span
                          key={tag}
                          className="rounded-full border border-white/10 bg-white/[0.03] px-2 py-0.5 font-mono text-[10px] text-zinc-400"
                        >
                          {tag}
                        </span>
                      ))}
                  </div>
                </div>

                {/* Metrics footer */}
                <div className="mt-4 flex items-center justify-between border-t border-white/[0.06] pt-3 font-mono text-[11px] text-zinc-500">
                  <div className="flex items-center gap-3.5">
                    <span className="inline-flex items-center gap-1">
                      <Download className="size-3" strokeWidth={1.75} />
                      {formatCompactNumber(repo.downloads)}
                    </span>
                    <span className="inline-flex items-center gap-1">
                      <Heart className="size-3" strokeWidth={1.75} />
                      {formatCompactNumber(repo.likes)}
                    </span>
                  </div>
                  <span className="inline-flex items-center gap-1 text-zinc-400 group-hover:text-white">
                    {repo.last_modified ? formatRelativeTime(repo.last_modified) : "Inspect"}
                    <ArrowUpRight className="size-3.5" strokeWidth={1.75} />
                  </span>
                </div>
              </Link>
            );
          })}
        </div>
      )}
    </motion.div>
  );
}
