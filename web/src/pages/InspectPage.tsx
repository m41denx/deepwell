import { useCallback, useEffect, useState } from "react";
import { Link, useLocation } from "wouter";
import {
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
  formatBytes,
  formatCompactNumber,
  shortSHA,
  type RepoKind,
} from "@/lib/format";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { buildDefaultSelection, parseSelectionJSON } from "@/lib/selection";
import { FileSelector } from "@/components/FileSelector";
import { ModelIcon } from "@/components/ModelIcon";
import { ReadmeRenderer } from "@/components/ReadmeRenderer";
import { RepoName } from "@/components/RepoName";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

interface InspectPageProps {
  kind: string;
  ns: string;
  name: string;
}

export function InspectPage({ kind: rawKind, ns, name }: InspectPageProps) {
  const [, setLocation] = useLocation();
  const kind: RepoKind = rawKind === "dataset" ? "dataset" : "model";
  const repoId = `${decodeURIComponent(ns)}/${decodeURIComponent(name)}`;

  useDocumentTitle(`${repoId} — Inspect`);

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
  const [activeTab, setActiveTab] = useState("files");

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
    <div className="min-w-0 space-y-6">
      {loading ? (
        <div className="space-y-4 py-10">
          <div className="h-7 w-80 rounded bg-white/[0.06]" />
          <div className="h-4 w-56 rounded bg-white/[0.04]" />
          <p className="pt-2 text-xs text-zinc-500">
            Fetching upstream tree for <span className="font-mono text-zinc-300">{repoId}</span>{" "}
            ({revision})...
          </p>
        </div>
      ) : error && !data ? (
        <div className="rounded-xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 p-5">
          <p className="text-sm text-[#ef4d4d]">{error}</p>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={() => void loadInspect(revision)}
            className="mt-3"
          >
            Retry inspection
          </Button>
        </div>
      ) : data ? (
        <>
          {/* Unboxed Architectural Header */}
          <div className="flex flex-col gap-4 border-b border-white/[0.08] pb-6 lg:flex-row lg:items-end lg:justify-between">
            <div className="min-w-0 space-y-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant="secondary" className="capitalize">
                  {kind === "dataset" && <Database className="size-3" strokeWidth={1.75} />}
                  {kind}
                </Badge>
                {data.info.pipeline_tag && (
                  <Badge variant="outline">{data.info.pipeline_tag}</Badge>
                )}
                {data.info.sha && (
                  <Badge variant="outline" className="font-mono">
                    {shortSHA(data.info.sha)}
                  </Badge>
                )}
                {data.info.gated && (
                  <Badge variant="warning">
                    <Lock className="size-3" strokeWidth={1.75} />
                    Gated
                  </Badge>
                )}
                {data.existing_repo && (
                  <Badge variant="success">
                    <Check className="size-3" strokeWidth={2.2} />
                    In library
                  </Badge>
                )}
              </div>

              <div className="flex items-center gap-3">
                <ModelIcon repoId={repoId} kind={kind} size="lg" />
                <h1 className="min-w-0">
                  <RepoName repoId={repoId} size="lg" className="flex-wrap" />
                </h1>
              </div>

              <div className="flex flex-wrap items-center gap-5 text-xs text-zinc-400 tabular-nums">
                <span>{data.tree.files.length} files</span>
                <span>{formatBytes(data.tree.total_size)} total</span>
                <span className="inline-flex items-center gap-1.5">
                  <Download className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                  {formatCompactNumber(data.info.downloads)} downloads
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <Heart className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                  {formatCompactNumber(data.info.likes)} likes
                </span>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {data.existing_repo && (
                <Button asChild variant="secondary" size="sm">
                  <Link href={`/library/${data.existing_repo.id}`}>Open in library</Link>
                </Button>
              )}
              <Input
                value={revisionDraft}
                onChange={(e) => setRevisionDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    setRevision(revisionDraft.trim() || "main");
                  }
                }}
                className="h-8 w-32 font-mono text-xs"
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

          {error && (
            <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
              {error}
            </div>
          )}

          {data.readme ? (
            <Tabs value={activeTab} onValueChange={setActiveTab}>
              <TabsList>
                <TabsTrigger value="files">Files &amp; Selection</TabsTrigger>
                <TabsTrigger value="readme">README.md</TabsTrigger>
              </TabsList>

              <TabsContent value="files">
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
              </TabsContent>

              <TabsContent value="readme">
                <ReadmeRenderer
                  content={data.readme}
                  baseResolveUrl={`${upstreamURL}/resolve/${encodeURIComponent(revision)}`}
                />
              </TabsContent>
            </Tabs>
          ) : (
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
          )}
        </>
      ) : null}
    </div>
  );
}
