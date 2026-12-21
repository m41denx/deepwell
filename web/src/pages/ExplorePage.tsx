import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { Link, useLocation } from "wouter";
import {
  ArrowUpRight,
  Check,
  Download,
  Heart,
  Lock,
  Search,
} from "lucide-react";
import { api, type RemoteRepo } from "@/lib/api";
import {
  formatCompactNumber,
  formatParameters,
  formatRelativeTime,
  inspectRouteFor,
  parseHFInput,
  type RepoKind,
} from "@/lib/format";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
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
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";

const QUICK_FILTERS = [
  { id: "", label: "All" },
  { id: "gguf", label: "GGUF" },
  { id: "engram", label: "Engram" },
  { id: "strata", label: "Strata" },
  { id: "basalt", label: "Basalt" },
  { id: "dspark", label: "DSpark" },
  { id: "vision", label: "Vision" },
  { id: "audio", label: "Audio" },
] as const;

const SORT_OPTIONS = [
  { value: "trendingScore", label: "Trending" },
  { value: "downloads", label: "Downloads" },
  { value: "likes", label: "Likes" },
  { value: "lastModified", label: "Recently updated" },
] as const;

const SIZE_OPTIONS = [
  { value: "all", label: "Any size" },
  { value: "max:8B", label: "< 8B" },
  { value: "min:8B,max:15B", label: "8B – 15B" },
  { value: "min:15B,max:35B", label: "15B – 35B" },
  { value: "min:35B,max:100B", label: "35B – 100B" },
  { value: "min:100B,max:300B", label: "100B – 300B" },
  { value: "min:300B", label: "300B+" },
] as const;

export function ExplorePage() {
  const [, setLocation] = useLocation();

  const [kind, setKind] = useState<RepoKind>("model");
  const [query, setQuery] = useState("");
  const [activeFilter, setActiveFilter] = useState<string>("gguf");
  const [sizeClass, setSizeClass] = useState<string>("all");
  const [sort, setSort] = useState<string>("trendingScore");

  useDocumentTitle(query.trim() ? `Search "${query.trim()}" — Explore` : "Explore");

  const [items, setItems] = useState<RemoteRepo[]>([]);
  const [mirroredSet, setMirroredSet] = useState<Set<string>>(new Set());
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const parsedDirect = useMemo(() => parseHFInput(query), [query]);

  const runSearch = useCallback(
    async (opts: {
      q: string;
      kind: RepoKind;
      filter: string;
      numParameters: string;
      sort: string;
    }) => {
      setLoading(true);
      setError(null);
      try {
        let effectiveQuery = opts.q.trim();
        let effectiveFilter = opts.filter;
        if (opts.filter === "engram") {
          effectiveFilter = "";
          if (!effectiveQuery.toLowerCase().includes("engram")) {
            effectiveQuery = effectiveQuery ? `${effectiveQuery} engram` : "engram gguf";
          }
        } else if (opts.filter === "strata") {
          effectiveFilter = "";
          if (!effectiveQuery.toLowerCase().includes("strata")) {
            effectiveQuery = effectiveQuery ? `${effectiveQuery} strata` : "strata";
          }
        } else if (opts.filter === "basalt") {
          effectiveFilter = "";
          if (!effectiveQuery.toLowerCase().includes("basalt")) {
            effectiveQuery = effectiveQuery ? `${effectiveQuery} basalt` : "basalt";
          }
        } else if (opts.filter === "dspark") {
          effectiveFilter = "";
          if (!effectiveQuery.toLowerCase().includes("dspark")) {
            effectiveQuery = effectiveQuery ? `${effectiveQuery} dspark` : "dspark";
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
          num_parameters:
            opts.kind === "model" && opts.numParameters !== "all"
              ? opts.numParameters
              : undefined,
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
      void runSearch({
        q: query,
        kind,
        filter: activeFilter,
        numParameters: sizeClass,
        sort,
      });
    }, 260);
    return () => window.clearTimeout(timer);
  }, [query, kind, activeFilter, sizeClass, sort, runSearch]);

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (parsedDirect) {
      const targetKind = parsedDirect.kind ?? kind;
      setLocation(inspectRouteFor(targetKind, parsedDirect.repoId));
      return;
    }
    void runSearch({
      q: query,
      kind,
      filter: activeFilter,
      numParameters: sizeClass,
      sort,
    });
  };

  return (
    <div className="min-w-0 space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Explore</h1>
          <p className="text-sm text-zinc-400">
            Search Hugging Face repositories or paste an ID or URL to inspect files before cloning.
          </p>
        </div>

        <Tabs
          value={kind}
          onValueChange={(val) => {
            const next = val as RepoKind;
            setKind(next);
            if (next === "dataset" && (activeFilter === "gguf" || activeFilter === "engram")) {
              setActiveFilter("");
            }
          }}
        >
          <TabsList>
            <TabsTrigger value="model">Models</TabsTrigger>
            <TabsTrigger value="dataset">Datasets</TabsTrigger>
          </TabsList>
        </Tabs>
      </div>

      {/* Unboxed Search & Filter Controls */}
      <div className="space-y-3">
        <form onSubmit={handleSubmit} className="flex flex-col gap-2 sm:flex-row">
          <div className="relative flex-1">
            <Search
              className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-zinc-500"
              strokeWidth={1.75}
            />
            <Input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search Hugging Face or paste org/repo or https://huggingface.co/..."
              className="h-10 pl-10"
            />
          </div>
          {kind === "model" && (
            <Select value={sizeClass} onValueChange={setSizeClass}>
              <SelectTrigger className="h-10 w-full sm:w-36">
                <SelectValue placeholder="Size" />
              </SelectTrigger>
              <SelectContent>
                {SIZE_OPTIONS.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
          <Select value={sort} onValueChange={setSort}>
            <SelectTrigger className="h-10 w-full sm:w-44">
              <SelectValue placeholder="Sort by" />
            </SelectTrigger>
            <SelectContent>
              {SORT_OPTIONS.map((opt) => (
                <SelectItem key={opt.value} value={opt.value}>
                  {opt.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button type="submit" size="lg" className="shrink-0">
            {parsedDirect ? (
              <>
                Inspect
                <ArrowUpRight className="size-4" strokeWidth={2} />
              </>
            ) : (
              "Search"
            )}
          </Button>
        </form>

        <div className="flex flex-wrap items-center justify-between gap-3">
          {kind === "model" ? (
            <div className="flex flex-wrap items-center gap-1.5">
              {QUICK_FILTERS.map((f) => {
                const selected = activeFilter === f.id;
                return (
                  <button
                    key={f.id || "all"}
                    type="button"
                    aria-selected={selected}
                    onClick={() => setActiveFilter(f.id)}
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
          ) : (
            <div />
          )}

          {!loading && !error && (
            <span className="text-xs text-zinc-500 tabular-nums">
              {items.length} {items.length === 1 ? "repository" : "repositories"}
            </span>
          )}
        </div>

        {parsedDirect && (
          <div className="glass flex flex-wrap items-center justify-between gap-3 rounded-xl px-4 py-3 text-sm">
            <div className="flex flex-wrap items-center gap-2 text-zinc-300">
              <span>Direct repository match</span>
              <RepoName repoId={parsedDirect.repoId} />
              {parsedDirect.revision && (
                <Badge variant="outline" className="font-mono">
                  {parsedDirect.revision}
                </Badge>
              )}
            </div>
            <Button asChild size="sm">
              <Link href={inspectRouteFor(parsedDirect.kind ?? kind, parsedDirect.repoId)}>
                Inspect files
                <ArrowUpRight className="size-3.5" strokeWidth={2} />
              </Link>
            </Button>
          </div>
        )}
      </div>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Unboxed Hairline Registry List */}
      <div className="border-t border-white/[0.08]">
        {/* Desktop Column Labels */}
        <div className="hidden grid-cols-[minmax(0,1fr)_210px_140px_28px] items-center gap-4 border-b border-white/[0.07] py-2.5 text-xs font-medium text-zinc-500 md:grid">
          <span>Repository</span>
          <span>Format &amp; task</span>
          <span className="text-right">Activity</span>
          <span />
        </div>

        {loading ? (
          <div className="divide-y divide-white/[0.06]">
            {Array.from({ length: 8 }).map((_, i) => (
              <div key={i} className="flex items-center justify-between py-4">
                <div className="space-y-2">
                  <div className="h-4 w-64 rounded bg-white/[0.06]" />
                  <div className="h-3 w-40 rounded bg-white/[0.04]" />
                </div>
                <div className="h-3.5 w-28 rounded bg-white/[0.04]" />
              </div>
            ))}
          </div>
        ) : items.length === 0 ? (
          <div className="py-16 text-center">
            <p className="text-sm font-medium text-zinc-200">No repositories matched this query.</p>
            <p className="mt-1 text-xs text-zinc-500">
              Paste an exact <span className="font-mono text-zinc-300">org/repo</span> identifier
              above to inspect its file tree directly.
            </p>
          </div>
        ) : (
          <ul className="divide-y divide-white/[0.06]">
            {items.map((repo) => {
              const repoKind = (repo.kind || kind) as RepoKind;
              const isMirrored = mirroredSet.has(repo.id);
              const notableTags = (repo.tags ?? [])
                .filter((t) => /^(gguf|engram|safetensors|onnx|mlx|parquet)$/i.test(t))
                .slice(0, 3);

              return (
                <li key={`${repoKind}:${repo.id}`}>
                  <Link
                    href={inspectRouteFor(repoKind, repo.id)}
                    className="group -mx-3 grid grid-cols-1 items-center gap-3 rounded-lg px-3 py-3.5 transition-colors hover:bg-white/[0.03] md:grid-cols-[minmax(0,1fr)_210px_140px_28px]"
                  >
                    {/* Repo Identity */}
                    <div className="flex min-w-0 items-center gap-3">
                      <ModelIcon repoId={repo.id} kind={repoKind} size="md" />
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <RepoName repoId={repo.id} />
                          {isMirrored && (
                            <Badge variant="success" className="px-1.5 py-0 text-[10px]">
                              <Check className="size-2.5" strokeWidth={2.5} />
                              Mirrored
                            </Badge>
                          )}
                          {repo.gated && (
                            <Badge variant="warning" className="px-1.5 py-0 text-[10px]">
                              <Lock className="size-2.5" strokeWidth={2} />
                              Gated
                            </Badge>
                          )}
                        </div>

                        <div className="flex flex-wrap items-center gap-3 text-xs text-zinc-500">
                          {repo.license && <span>{repo.license}</span>}
                          {repo.last_modified && (
                            <span>Updated {formatRelativeTime(repo.last_modified)}</span>
                          )}
                        </div>
                      </div>
                    </div>

                    {/* Format & Task */}
                    <div className="flex flex-wrap items-center gap-1.5">
                      {repo.num_parameters ? (
                        <Badge variant="default" className="font-mono text-[10px]">
                          {formatParameters(repo.num_parameters)}
                        </Badge>
                      ) : null}
                      {notableTags.map((tag) => (
                        <Badge key={tag} variant="outline" className="font-mono text-[10px]">
                          {tag}
                        </Badge>
                      ))}
                      {repo.pipeline_tag && (
                        <Badge variant="secondary" className="text-[11px]">
                          {repo.pipeline_tag}
                        </Badge>
                      )}
                    </div>

                    {/* Downloads & Likes */}
                    <div className="flex items-center gap-4 text-xs text-zinc-400 tabular-nums md:justify-end">
                      <span className="inline-flex items-center gap-1.5" title="Downloads">
                        <Download className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                        {formatCompactNumber(repo.downloads)}
                      </span>
                      <span className="inline-flex items-center gap-1.5" title="Likes">
                        <Heart className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                        {formatCompactNumber(repo.likes)}
                      </span>
                    </div>

                    {/* Action Indicator */}
                    <div className="hidden justify-end md:flex">
                      <ArrowUpRight
                        className="size-4 text-zinc-600 transition-colors group-hover:text-zinc-200"
                        strokeWidth={1.75}
                      />
                    </div>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </div>
  );
}
