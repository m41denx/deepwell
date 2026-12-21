import { useCallback, useEffect, useState } from "react";
import { Link } from "wouter";
import {
  Compass,
  Database,
  RefreshCw,
  Search,
} from "lucide-react";
import { api, type Repository } from "@/lib/api";
import { formatBytes, formatRelativeTime, shortSHA } from "@/lib/format";
import { useSSE } from "@/lib/sse";
import { StatusBadge } from "@/components/StatusBadge";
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
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [q, setQ] = useState("");
  const [kind, setKind] = useState("all");
  const [status, setStatus] = useState("all");
  const [origin, setOrigin] = useState("all");
  const [syncingId, setSyncingId] = useState<number | null>(null);

  const loadRepos = useCallback(async () => {
    try {
      const res = await api.listRepos({
        q: q.trim() || undefined,
        kind: kind === "all" ? undefined : kind,
        status: status === "all" ? undefined : status,
        origin: origin === "all" ? undefined : origin,
      });
      setRepos(res.items ?? []);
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

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-white">Library</h1>
          <p className="text-xs text-zinc-400">
            Mirrored models and datasets stored in Deepwell ({repos.length}).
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

      {/* Filter bar */}
      <Card className="p-3.5">
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-5">
          <div className="relative sm:col-span-2">
            <Search
              className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-zinc-500"
              strokeWidth={1.75}
            />
            <Input
              value={q}
              onChange={(e) => setQ(e.target.value)}
              placeholder="Filter by repo ID..."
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
              <SelectItem value="upstream_gone">Upstream Gone</SelectItem>
              <SelectItem value="soft_takedown_review">Takedown Review</SelectItem>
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
      </Card>

      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      {/* Repository Table */}
      <Card className="overflow-hidden">
        {loading ? (
          <div className="p-8 text-center text-sm text-zinc-400">Loading library...</div>
        ) : repos.length === 0 ? (
          <div className="py-14 text-center">
            <p className="text-sm text-zinc-300">No repositories found.</p>
            <p className="mt-1 text-xs text-zinc-500">
              Add a model or dataset from Explore to start mirroring.
            </p>
            <Button asChild variant="secondary" size="sm" className="mt-4">
              <Link href="/explore">
                <Compass className="size-3.5" strokeWidth={1.75} />
                Explore Hugging Face
              </Link>
            </Button>
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>Repository</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Origin</TableHead>
                <TableHead>Stored</TableHead>
                <TableHead>Commit</TableHead>
                <TableHead>Last Sync</TableHead>
                <TableHead className="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {repos.map((repo) => (
                <TableRow key={repo.id}>
                  <TableCell>
                    <Link
                      href={`/library/${repo.id}`}
                      className="inline-flex items-center gap-2 font-mono text-sm font-medium text-white hover:underline"
                    >
                      {repo.kind === "dataset" && (
                        <Database className="size-3.5 shrink-0 text-zinc-400" strokeWidth={1.75} />
                      )}
                      <span>{repo.repo_id}</span>
                    </Link>
                    {repo.last_error && (
                      <p className="mt-0.5 max-w-md truncate font-mono text-[11px] text-[#ef4d4d]">
                        {repo.last_error}
                      </p>
                    )}
                  </TableCell>
                  <TableCell>
                    <StatusBadge status={repo.status} />
                  </TableCell>
                  <TableCell>
                    <Badge variant="outline">
                      {repo.origin === "pull_through" ? "pull-through" : "curated"}
                    </Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs tabular-nums text-zinc-300">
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
                  <TableCell className="font-mono text-xs tabular-nums text-zinc-400">
                    {repo.last_synced_at ? formatRelativeTime(repo.last_synced_at) : "Never"}
                  </TableCell>
                  <TableCell className="text-right">
                    <div className="inline-flex items-center gap-1.5">
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        disabled={syncingId === repo.id || repo.status === "syncing"}
                        onClick={() => void handleSyncNow(repo.id)}
                        className="h-7 px-2.5 text-xs"
                      >
                        <RefreshCw className="size-3" strokeWidth={1.75} />
                        Sync
                      </Button>
                      <Button asChild variant="outline" size="sm" className="h-7 px-2.5 text-xs">
                        <Link href={`/library/${repo.id}`}>Open</Link>
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>
    </div>
  );
}
