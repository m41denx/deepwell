import { useCallback, useEffect, useState } from "react";
import { Link, useLocation } from "wouter";
import {
  Compass,
  RefreshCw,
  Search,
} from "lucide-react";
import {
  api,
  type Label as RepoLabel,
  type Repository,
  type StorageStatsResponse,
} from "@/lib/api";
import { formatBytes, formatRelativeTime, shortSHA } from "@/lib/format";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { useSSE } from "@/lib/sse";
import { EndpointCard } from "@/components/EndpointCard";
import { LabelBadge } from "@/components/LabelBadge";
import { ModelIcon } from "@/components/ModelIcon";
import { RepoName } from "@/components/RepoName";
import { StatusBadge } from "@/components/StatusBadge";
import { StorageBreakdownCard } from "@/components/StorageBreakdownCard";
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

export function LibraryPage() {
  useDocumentTitle("Library");
  const [, setLocation] = useLocation();
  const { lastJobEventAt } = useSSE();

  const [repos, setRepos] = useState<Repository[]>([]);
  const [labels, setLabels] = useState<RepoLabel[]>([]);
  const [storageStats, setStorageStats] = useState<StorageStatsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [q, setQ] = useState("");
  const [kind, setKind] = useState("all");
  const [status, setStatus] = useState("all");
  const [origin, setOrigin] = useState("all");
  const [labelFilter, setLabelFilter] = useState("all");
  const [syncingId, setSyncingId] = useState<number | null>(null);

  const loadRepos = useCallback(async () => {
    try {
      const [res, statsRes, lblRes] = await Promise.all([
        api.listRepos({
          q: q.trim() || undefined,
          kind: kind === "all" ? undefined : kind,
          status: status === "all" ? undefined : status,
          origin: origin === "all" ? undefined : origin,
          label: labelFilter === "all" ? undefined : labelFilter,
        }),
        api.getStorageStats(),
        api.listLabels(),
      ]);
      setRepos(res.items ?? []);
      setStorageStats(statsRes);
      setLabels(lblRes.items ?? []);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load repositories");
    } finally {
      setLoading(false);
    }
  }, [q, kind, status, origin, labelFilter]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadRepos();
    }, 150);
    return () => window.clearTimeout(timer);
  }, [loadRepos, lastJobEventAt]);

  const handleSyncNow = async (repoId: number) => {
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

  const hasFilters =
    q.trim() !== "" ||
    kind !== "all" ||
    status !== "all" ||
    origin !== "all" ||
    labelFilter !== "all";

  return (
    <div className="min-w-0 space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="min-w-0 space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Library</h1>
          <p className="text-sm text-zinc-400">
            Mirrored models and datasets stored locally and served over your Hugging Face endpoint.
          </p>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Button type="button" variant="secondary" size="sm" onClick={() => void loadRepos()}>
            <RefreshCw className="size-3.5" strokeWidth={1.75} />
            Refresh
          </Button>
          <Button asChild size="sm">
            <Link href="/explore">
              <Compass className="size-3.5" strokeWidth={1.75} />
              Add repository
            </Link>
          </Button>
        </div>
      </div>

      {/* Storage Breakdown & Client Endpoint Strip */}
      <div className="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-12">
        <StorageBreakdownCard
          storage={storageStats?.storage}
          loading={loading}
          className="min-w-0 lg:col-span-7"
        />
        <EndpointCard publicUrl={storageStats?.public_url} className="min-w-0 lg:col-span-5" />
      </div>

      {/* Unboxed Filter Row */}
      <div className="grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-[minmax(0,1fr)_135px_155px_140px_145px]">
        <div className="relative min-w-0">
          <Search
            className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-zinc-500"
            strokeWidth={1.75}
          />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Filter by repository ID..."
            className="pl-9"
          />
        </div>

        <Select value={kind} onValueChange={setKind}>
          <SelectTrigger>
            <SelectValue placeholder="Type" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All types</SelectItem>
            <SelectItem value="model">Models</SelectItem>
            <SelectItem value="dataset">Datasets</SelectItem>
          </SelectContent>
        </Select>

        <Select value={status} onValueChange={setStatus}>
          <SelectTrigger>
            <SelectValue placeholder="Status" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All statuses</SelectItem>
            <SelectItem value="synced">Synced</SelectItem>
            <SelectItem value="syncing">Syncing</SelectItem>
            <SelectItem value="partial">Partial</SelectItem>
            <SelectItem value="upstream_gone">Preserved</SelectItem>
            <SelectItem value="soft_takedown_review">Review required</SelectItem>
            <SelectItem value="upstream_restricted">Restricted</SelectItem>
            <SelectItem value="error">Error</SelectItem>
          </SelectContent>
        </Select>

        <Select value={origin} onValueChange={setOrigin}>
          <SelectTrigger>
            <SelectValue placeholder="Origin" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All origins</SelectItem>
            <SelectItem value="curated">Curated</SelectItem>
            <SelectItem value="pull_through">Pull-through</SelectItem>
          </SelectContent>
        </Select>

        <Select value={labelFilter} onValueChange={setLabelFilter}>
          <SelectTrigger>
            <SelectValue placeholder="Label" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All labels</SelectItem>
            {labels.map((lbl) => (
              <SelectItem key={lbl.id} value={lbl.name}>
                {lbl.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Content */}
      {loading ? (
        <div className="space-y-3 border-t border-white/[0.08] pt-4">
          {Array.from({ length: 5 }).map((_, i) => (
            <div key={i} className="h-11 rounded-lg bg-white/[0.03]" />
          ))}
        </div>
      ) : repos.length === 0 ? (
        <div className="glass rounded-2xl px-6 py-14 text-center">
          <p className="text-base font-medium text-zinc-100">
            {hasFilters ? "No matching repositories" : "Your library is empty"}
          </p>
          <p className="mx-auto mt-1.5 max-w-md text-sm text-zinc-400">
            {hasFilters
              ? "Adjust or clear your active filters to view mirrored repositories."
              : "Search Hugging Face in Explore to select GGUF quantizations, Strata/Basalt packs, engram tables, or datasets to mirror locally."}
          </p>
          <div className="mt-5 flex items-center justify-center gap-2">
            {hasFilters ? (
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => {
                  setQ("");
                  setKind("all");
                  setStatus("all");
                  setOrigin("all");
                  setLabelFilter("all");
                }}
              >
                Clear filters
              </Button>
            ) : (
              <Button asChild size="sm">
                <Link href="/explore">
                  <Compass className="size-3.5" strokeWidth={1.75} />
                  Explore Hugging Face
                </Link>
              </Button>
            )}
          </div>
        </div>
      ) : (
        <div className="min-w-0 border-t border-white/[0.08]">
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>Repository</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Origin</TableHead>
                <TableHead>Stored</TableHead>
                <TableHead>Commit</TableHead>
                <TableHead>Last synced</TableHead>
                <TableHead className="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {repos.map((repo) => (
                <TableRow
                  key={repo.id}
                  onClick={() => setLocation(`/library/${repo.id}`)}
                  className="cursor-pointer"
                >
                  <TableCell>
                    <div className="flex items-center gap-2.5">
                      <ModelIcon repoId={repo.repo_id} kind={repo.kind} size="md" />
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <Link
                            href={`/library/${repo.id}`}
                            onClick={(e) => e.stopPropagation()}
                            className="hover:underline"
                          >
                            <RepoName repoId={repo.repo_id} />
                          </Link>
                          {(repo.labels ?? []).map((lbl) => (
                            <LabelBadge key={lbl.id} label={lbl} />
                          ))}
                        </div>
                        {repo.last_error && (
                          <p className="mt-0.5 max-w-sm truncate font-mono text-[11px] text-[#ef4d4d]">
                            {repo.last_error}
                          </p>
                        )}
                      </div>
                    </div>
                  </TableCell>
                  <TableCell>
                    <StatusBadge status={repo.status} appearance="inline" />
                  </TableCell>
                  <TableCell>
                    <Badge variant="outline">
                      {repo.origin === "pull_through" ? "Pull-through" : "Curated"}
                    </Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs text-zinc-300 tabular-nums">
                    {formatBytes(repo.stored_bytes)}
                    {repo.total_selected_bytes > 0 &&
                      repo.stored_bytes < repo.total_selected_bytes && (
                        <span className="text-zinc-500">
                          {" "}
                          / {formatBytes(repo.total_selected_bytes)}
                        </span>
                      )}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-zinc-400">
                    {repo.local_sha ? shortSHA(repo.local_sha) : "—"}
                  </TableCell>
                  <TableCell className="text-xs text-zinc-400 tabular-nums">
                    {repo.last_synced_at ? formatRelativeTime(repo.last_synced_at) : "Never"}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button
                      type="button"
                      variant="secondary"
                      size="xs"
                      disabled={syncingId === repo.id || repo.status === "syncing"}
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleSyncNow(repo.id);
                      }}
                    >
                      <RefreshCw className="size-3" strokeWidth={1.75} />
                      Sync
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}
