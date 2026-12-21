import { useCallback, useEffect, useState } from "react";
import { Link, useLocation } from "wouter";
import {
  ArrowLeft,
  Check,
  Database,
  Download,
  ExternalLink,
  Heart,
  Lock,
  RefreshCw,
} from "lucide-react";
import {
  api,
  type InspectResponse,
  type SelectionSpec,
} from "@/lib/api";
import {
  formatCompactNumber,
  shortSHA,
  type RepoKind,
} from "@/lib/format";
import { buildDefaultSelection, parseSelectionJSON } from "@/lib/selection";
import { FileSelector } from "@/components/FileSelector";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";

interface InspectPageProps {
  kind: string;
  ns: string;
  name: string;
}

export function InspectPage({ kind: rawKind, ns, name }: InspectPageProps) {
  const [, setLocation] = useLocation();
  const kind: RepoKind = rawKind === "dataset" ? "dataset" : "model";
  const repoId = `${decodeURIComponent(ns)}/${decodeURIComponent(name)}`;

  const [revision, setRevision] = useState("main");
  const [revisionDraft, setRevisionDraft] = useState("main");
  const [data, setData] = useState<InspectResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [selection, setSelection] = useState<SelectionSpec>({
    all_files: false,
    include_meta: true,
  });
  const [scheduleCron, setScheduleCron] = useState("");
  const [syncEnabled, setSyncEnabled] = useState(true);
  const [submitting, setSubmitting] = useState(false);

  const loadInspect = useCallback(
    async (rev: string) => {
      setLoading(true);
      setError(null);
      try {
        const res = await api.inspectUpstream({ kind, repo_id: repoId, revision: rev });
        setData(res);
        if (res.existing_repo) {
          setSelection(parseSelectionJSON(res.existing_repo.selection_json, res.tree));
          setScheduleCron(res.existing_repo.schedule_cron ?? "");
          setSyncEnabled(res.existing_repo.sync_enabled);
        } else {
          setSelection(buildDefaultSelection(res.tree));
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to inspect upstream repository");
      } finally {
        setLoading(false);
      }
    },
    [kind, repoId],
  );

  useEffect(() => {
    void loadInspect(revision);
  }, [loadInspect, revision]);

  const handleSubmit = async () => {
    setSubmitting(true);
    setError(null);
    try {
      const res = await api.createRepo({
        kind,
        repo_id: repoId,
        revision,
        selection,
        schedule_cron: syncEnabled && scheduleCron ? scheduleCron : null,
        sync_enabled: syncEnabled,
        start_sync: true,
      });
      setLocation(`/library/${res.repo.id}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to start mirror");
    } finally {
      setSubmitting(false);
    }
  };

  const upstreamURL =
    kind === "dataset"
      ? `https://huggingface.co/datasets/${repoId}`
      : `https://huggingface.co/${repoId}`;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Button asChild variant="ghost" size="sm" className="-ml-2 text-zinc-400">
          <Link href="/explore">
            <ArrowLeft className="size-3.5" strokeWidth={1.75} />
            Back to Explore
          </Link>
        </Button>

        <div className="flex items-center gap-2">
          <Input
            value={revisionDraft}
            onChange={(e) => setRevisionDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                setRevision(revisionDraft.trim() || "main");
              }
            }}
            className="h-8 w-36 font-mono text-xs"
            placeholder="main"
            aria-label="Revision"
          />
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={() => setRevision(revisionDraft.trim() || "main")}
          >
            <RefreshCw className="size-3.5" strokeWidth={1.75} />
            Load rev
          </Button>
          <Button asChild variant="outline" size="sm">
            <a href={upstreamURL} target="_blank" rel="noreferrer">
              HF Hub
              <ExternalLink className="size-3" strokeWidth={1.75} />
            </a>
          </Button>
        </div>
      </div>

      {loading ? (
        <Card className="p-8 text-center text-sm text-zinc-400">
          Inspecting <span className="font-mono text-zinc-200">{repoId}</span>@{revision}...
        </Card>
      ) : error && !data ? (
        <Card className="border-[#ef4d4d]/30 bg-[#ef4d4d]/10 p-5">
          <p className="text-sm text-[#ef4d4d]">{error}</p>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={() => void loadInspect(revision)}
            className="mt-3"
          >
            Retry
          </Button>
        </Card>
      ) : data ? (
        <>
          <Card>
            <CardContent className="p-5">
              <div className="flex flex-wrap items-start justify-between gap-4">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="secondary">
                      {kind === "dataset" && <Database className="size-3" strokeWidth={1.75} />}
                      {kind}
                    </Badge>
                    <Badge variant="outline">
                      {data.tree.files.length} files
                    </Badge>
                    {data.info.sha && (
                      <Badge variant="outline">{shortSHA(data.info.sha)}</Badge>
                    )}
                    {data.info.gated && (
                      <Badge variant="warning">
                        <Lock className="size-3" strokeWidth={1.75} />
                        Gated
                      </Badge>
                    )}
                    {data.existing_repo && (
                      <Badge variant="success">
                        <Check className="size-3" strokeWidth={2} />
                        Already in Library
                      </Badge>
                    )}
                  </div>

                  <h1 className="mt-2.5 break-all font-mono text-lg font-semibold text-white sm:text-xl">
                    {repoId}
                  </h1>

                  <div className="mt-2 flex flex-wrap items-center gap-4 font-mono text-xs text-zinc-400 tabular-nums">
                    <span className="inline-flex items-center gap-1">
                      <Download className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                      {formatCompactNumber(data.info.downloads)} downloads
                    </span>
                    <span className="inline-flex items-center gap-1">
                      <Heart className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                      {formatCompactNumber(data.info.likes)} likes
                    </span>
                    {data.info.pipeline_tag && <span>{data.info.pipeline_tag}</span>}
                  </div>
                </div>

                {data.existing_repo && (
                  <Button asChild variant="secondary" size="sm">
                    <Link href={`/library/${data.existing_repo.id}`}>Open in Library</Link>
                  </Button>
                )}
              </div>
            </CardContent>
          </Card>

          {error && (
            <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
              {error}
            </div>
          )}

          <FileSelector
            tree={data.tree}
            selection={selection}
            onChange={setSelection}
            scheduleCron={scheduleCron}
            syncEnabled={syncEnabled}
            onScheduleChange={(cron, enabled) => {
              setScheduleCron(cron);
              setSyncEnabled(enabled);
            }}
            submitLabel={data.existing_repo ? "Update & Sync" : "Clone & Sync"}
            submitting={submitting}
            onSubmit={handleSubmit}
          />
        </>
      ) : null}
    </div>
  );
}
