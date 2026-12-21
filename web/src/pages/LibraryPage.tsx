import { useCallback, useEffect, useState } from "react";
import { Link } from "wouter";
import {
  Compass,
  Database,
  RefreshCw,
  Search,
} from "lucide-react";
import { api, type Repository, type StorageStatsResponse } from "@/lib/api";
import { formatBytes, formatRelativeTime, shortSHA } from "@/lib/format";
import { useSSE } from "@/lib/sse";
import { EndpointCard } from "@/components/EndpointCard";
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
  const { lastJobEventAt } = useSSE();

  const [repos, setRepos] = useState<Repository[]>([]);
  const [storageStats, setStorageStats] = useState<StorageStatsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [q, setQ] = useState("");
  const [kind, setKind] = useState("all");
  const [status, setStatus] = useState("all");
  const [origin, setOrigin] = useState("all");
  const [syncingId, setSyncingId] = useState<number | null>(null);

  const loadRepos = useCallback(async () => {
    try {
      const [res, statsRes] = await Promise.all([
        api.listRepos({
          q: q.trim() || undefined,
          kind: kind === "all" ? undefined : kind,
          status: status === "all" ? undefined : status,
          origin: origin === "all" ? undefined : origin,
        }),
        api.getStorageStats(),
      ]);
      setRepos(res.items ?? []);
      setStorageStats(statsRes);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load repositories");
    } finally {
      setLoading(false);
    }
  }, [q, kind, status, origin]);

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

  const hasFilters = q.trim() !== "" || kind !== "all" || status !== "all" || origin !== "all";

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Library</h1>
          <p className="text-sm text-zinc-400">
            Mirrored models and datasets stored locally and served over your Hugging Face endpoint.
          </p>
        </div>

        <div className="flex items-center gap-2">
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
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <StorageBreakdownCard
          storage={storageStats?.storage}
          loading={loading}
          className="lg:col-span-7"
        />
        <EndpointCard publicUrl={storageStats?.public_url} className="lg:col-span-5" />
      </div>

      {/* Unboxed Filter Row */}
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-[minmax(0,1fr)_150px_170px_150px]">
        <div className="relative">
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
              : "Search Hugging Face in Explore to select GGUF quantizations, engram tables, or datasets to mirror locally."}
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
        <div className="border-t border-white/[0.08]">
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
                <TableRow key={repo.id}>
                  <TableCell>
                    <Link
                      href={`/library/${repo.id}`}
                      className="inline-flex items-center gap-2 hover:underline"
                    >
                      {repo.kind === "dataset" && (
                        <Database className="size-3.5 shrink-0 text-zinc-500" strokeWidth={1.75} />
                      )}
                      <RepoName repoId={repo.repo_id} />
                    </Link>
                    {repo.last_error && (
                      <p className="mt-0.5 max-w-md truncate font-mono text-[11px] text-[#ef4d4d]">
                        {repo.last_error}
                      </p>
                    )}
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
                    <div className="inline-flex items-center gap-1.5">
                      <Button
                        type="button"
                        variant="secondary"
                        size="xs"
                        disabled={syncingId === repo.id || repo.status === "syncing"}
                        onClick={() => void handleSyncNow(repo.id)}
                      >
                        <RefreshCw className="size-3" strokeWidth={1.75} />
                        Sync
                      </Button>
                      <Button asChild variant="outline" size="xs">
                        <Link href={`/library/${repo.id}`}>Open</Link>
                      </Button>
                    </div>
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
