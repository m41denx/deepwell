import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { Link, useLocation } from "wouter";
import {
  ArrowUpRight,
  Check,
  Database,
  Download,
  Heart,
  Lock,
  Search,
} from "lucide-react";
import { api, type RemoteRepo } from "@/lib/api";
import {
  formatCompactNumber,
  formatRelativeTime,
  inspectRouteFor,
  parseHFInput,
  type RepoKind,
} from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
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
  { id: "vision", label: "Vision" },
  { id: "audio", label: "Audio" },
] as const;

const SORT_OPTIONS = [
  { value: "trendingScore", label: "Trending" },
  { value: "downloads", label: "Downloads" },
  { value: "likes", label: "Likes" },
  { value: "lastModified", label: "Recently updated" },
] as const;

export function ExplorePage() {
  const [, setLocation] = useLocation();

  const [kind, setKind] = useState<RepoKind>("model");
  const [query, setQuery] = useState("");
  const [activeFilter, setActiveFilter] = useState<string>("gguf");
  const [sort, setSort] = useState<string>("trendingScore");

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
    }, 260);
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
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-white">Explore</h1>
          <p className="text-xs text-zinc-400">
            Search upstream Hugging Face repositories or open any repo ID / URL directly.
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

      {/* Search & Filter Toolbar */}
      <Card className="p-4 space-y-3">
        <form onSubmit={handleSubmit} className="flex flex-col gap-2 sm:flex-row">
          <div className="relative flex-1">
            <Search
              className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-zinc-500"
              strokeWidth={1.75}
            />
            <Input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search Hugging Face or paste org/repo or https://huggingface.co/..."
              className="pl-9"
            />
          </div>
          <Select value={sort} onValueChange={setSort}>
            <SelectTrigger className="w-full sm:w-44">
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
          <Button type="submit" className="shrink-0">
            {parsedDirect ? (
              <>
                Inspect
                <ArrowUpRight className="size-3.5" strokeWidth={2} />
              </>
            ) : (
              "Search"
            )}
          </Button>
        </form>

        {kind === "model" && (
          <div className="flex flex-wrap items-center gap-1.5">
            {QUICK_FILTERS.map((f) => {
              const selected = activeFilter === f.id;
              return (
                <Button
                  key={f.id || "all"}
                  type="button"
                  size="sm"
                  variant={selected ? "default" : "secondary"}
                  onClick={() => setActiveFilter(f.id)}
                  className="h-7 px-2.5 font-mono text-xs"
                >
                  {f.label}
                </Button>
              );
            })}
          </div>
        )}

        {parsedDirect && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-white/12 bg-white/[0.04] px-3.5 py-2.5 text-xs">
            <span className="text-zinc-300">
              Open repository directly:{" "}
              <span className="font-mono font-medium text-white">{parsedDirect.repoId}</span>
              {parsedDirect.revision && (
                <span className="ml-1 font-mono text-zinc-400">@{parsedDirect.revision}</span>
              )}
            </span>
            <Button asChild size="sm" className="h-7 px-3 text-xs">
              <Link href={inspectRouteFor(parsedDirect.kind ?? kind, parsedDirect.repoId)}>
                Inspect files
                <ArrowUpRight className="size-3.5" strokeWidth={2} />
              </Link>
            </Button>
          </div>
        )}
      </Card>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Hangar-style dense scannable results list */}
      <Card className="overflow-hidden">
        {loading ? (
          <div className="divide-y divide-white/[0.06]">
            {Array.from({ length: 8 }).map((_, i) => (
              <div key={i} className="flex items-center justify-between px-4 py-3.5">
                <div className="space-y-2">
                  <div className="h-4 w-56 rounded bg-white/[0.06]" />
                  <div className="h-3 w-36 rounded bg-white/[0.04]" />
                </div>
                <div className="h-3 w-24 rounded bg-white/[0.04]" />
              </div>
            ))}
          </div>
        ) : items.length === 0 ? (
          <div className="py-14 text-center">
            <p className="text-sm text-zinc-300">No repositories matched your query.</p>
            <p className="mt-1 text-xs text-zinc-500">
              Paste an exact <span className="font-mono text-zinc-300">org/repo</span> ID above to inspect it directly.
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
                    className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3 transition-colors hover:bg-white/[0.03]"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        {repoKind === "dataset" && (
                          <Database className="size-3.5 shrink-0 text-zinc-400" strokeWidth={1.75} />
                        )}
                        <span className="truncate font-mono text-sm font-medium text-white">
                          {repo.id}
                        </span>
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

                      <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs text-zinc-400">
                        {repo.pipeline_tag && (
                          <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">
                            {repo.pipeline_tag}
                          </Badge>
                        )}
                        {notableTags.map((tag) => (
                          <Badge key={tag} variant="outline" className="px-1.5 py-0 text-[10px]">
                            {tag}
                          </Badge>
                        ))}
                        {repo.license && (
                          <span className="font-mono text-[11px] text-zinc-500">
                            {repo.license}
                          </span>
                        )}
                        {repo.last_modified && (
                          <span className="font-mono text-[11px] text-zinc-500">
                            · updated {formatRelativeTime(repo.last_modified)}
                          </span>
                        )}
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-4 font-mono text-xs tabular-nums text-zinc-400">
                      <span className="inline-flex items-center gap-1" title="Downloads">
                        <Download className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                        {formatCompactNumber(repo.downloads)}
                      </span>
                      <span className="inline-flex items-center gap-1" title="Likes">
                        <Heart className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                        {formatCompactNumber(repo.likes)}
                      </span>
                      <ArrowUpRight className="size-4 text-zinc-500" strokeWidth={1.75} />
                    </div>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}
      </Card>
    </div>
  );
}
