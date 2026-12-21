import { useEffect, useState } from "react";
import { Link, useLocation } from "wouter";
import { motion, useReducedMotion } from "motion/react";
import {
  ArrowLeft,
  CheckCircle2,
  Download,
  GitCommitHorizontal,
  Heart,
  Lock,
} from "lucide-react";
import {
  api,
  APIError,
  type InspectResponse,
  type SelectionSpec,
} from "../lib/api";
import {
  formatBytes,
  formatCompactNumber,
  shortSHA,
  type RepoKind,
} from "../lib/format";
import { buildDefaultSelection, parseSelectionJSON } from "../lib/selection";
import { FileSelector } from "../components/FileSelector";
import { StatusBadge } from "../components/StatusBadge";

interface InspectPageProps {
  kind: RepoKind;
  repoId: string;
}

export function InspectPage({ kind, repoId }: InspectPageProps) {
  const reducedMotion = useReducedMotion();
  const [, setLocation] = useLocation();

  const [revision, setRevision] = useState("main");
  const [data, setData] = useState<InspectResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [selection, setSelection] = useState<SelectionSpec>({
    all_files: false,
    include_meta: true,
  });
  const [scheduleCron, setScheduleCron] = useState("0 3 * * 0");
  const [syncEnabled, setSyncEnabled] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError(null);

    api
      .inspectUpstream({ kind, repo_id: repoId, revision })
      .then((res) => {
        if (!active) return;
        setData(res);
        if (res.existing_repo) {
          setSelection(parseSelectionJSON(res.existing_repo.selection_json, res.tree));
          setScheduleCron(res.existing_repo.schedule_cron ?? "");
          setSyncEnabled(res.existing_repo.sync_enabled);
        } else {
          setSelection(buildDefaultSelection(res.tree));
          setScheduleCron("0 3 * * 0");
          setSyncEnabled(true);
        }
      })
      .catch((err) => {
        if (!active) return;
        setError(err instanceof Error ? err.message : "Failed to inspect repository");
      })
      .finally(() => {
        if (active) setLoading(false);
      });

    return () => {
      active = false;
    };
  }, [kind, repoId, revision]);

  const handleCloneAndSync = async (startSync: boolean) => {
    setSubmitError(null);
    setSubmitting(true);
    try {
      const res = await api.createRepo({
        kind,
        repo_id: repoId,
        revision,
        selection,
        schedule_cron: syncEnabled && scheduleCron ? scheduleCron : null,
        sync_enabled: syncEnabled,
        start_sync: startSync,
      });
      if (startSync && res.job) {
        setLocation(`/library/${res.repo.id}`);
      } else {
        setLocation(`/library/${res.repo.id}`);
      }
    } catch (err) {
      setSubmitError(
        err instanceof APIError ? err.message : "Failed to create mirror",
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <motion.div
      initial={reducedMotion ? false : { opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.22, ease: "easeOut" }}
      className="space-y-6"
    >
      {/* Back breadcrumb */}
      <div className="flex items-center justify-between gap-3">
        <Link
          href="/explore"
          className="inline-flex items-center gap-1.5 font-mono text-xs text-zinc-400 transition-colors hover:text-white"
        >
          <ArrowLeft className="size-3.5" strokeWidth={1.75} />
          Back to Explore HF
        </Link>

        <div className="flex items-center gap-2">
          <span className="font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-500">
            Revision
          </span>
          <input
            type="text"
            value={revision}
            onChange={(e) => setRevision(e.target.value)}
            className="matte-input w-28 rounded-lg px-2.5 py-1 font-mono text-xs text-zinc-200"
          />
        </div>
      </div>

      {/* Loading skeleton */}
      {loading && (
        <div className="space-y-4">
          <div className="glass h-32 animate-pulse rounded-2xl p-6" />
          <div className="glass h-64 animate-pulse rounded-2xl p-6" />
        </div>
      )}

      {/* Error */}
      {!loading && error && (
        <div className="glass rounded-2xl border-[#ef4d4d]/30 p-6">
          <p className="font-mono text-xs uppercase tracking-[0.18em] text-[#ef4d4d]">
            Inspection Failed
          </p>
          <p className="mt-2 text-sm text-zinc-200">{error}</p>
          <p className="mt-1 text-xs text-zinc-500">
            If this is a private or gated Hugging Face repository, configure an HF token in{" "}
            <Link href="/settings" className="text-zinc-200 underline">
              Settings
            </Link>
            .
          </p>
        </div>
      )}

      {/* Loaded Inspector */}
      {!loading && data && (
        <>
          {/* Repo Header Card */}
          <div className="glass rounded-2xl p-6">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="rounded-full border border-white/15 bg-white/[0.05] px-2.5 py-0.5 font-mono text-[11px] uppercase text-zinc-300">
                    {kind}
                  </span>
                  {data.info.pipeline_tag && (
                    <span className="rounded-full border border-white/10 bg-white/[0.03] px-2.5 py-0.5 font-mono text-[11px] text-zinc-400">
                      {data.info.pipeline_tag}
                    </span>
                  )}
                  {data.info.gated && (
                    <span className="inline-flex items-center gap-1 rounded-full border border-[#eab308]/30 bg-[#eab308]/10 px-2.5 py-0.5 font-mono text-[11px] text-[#eab308]">
                      <Lock className="size-3" strokeWidth={2} />
                      Gated
                    </span>
                  )}
                </div>

                <h1 className="mt-2.5 break-all font-mono text-xl font-semibold tracking-tight text-white sm:text-2xl">
                  {data.info.id}
                </h1>

                <div className="mt-3 flex flex-wrap items-center gap-4 font-mono text-xs text-zinc-400">
                  <span className="inline-flex items-center gap-1.5">
                    <GitCommitHorizontal className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                    {shortSHA(data.info.sha)}
                  </span>
                  <span>{data.tree.files?.length ?? 0} files</span>
                  <span>{formatBytes(data.tree.total_size)} total</span>
                  <span className="inline-flex items-center gap-1">
                    <Download className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                    {formatCompactNumber(data.info.downloads)}
                  </span>
                  <span className="inline-flex items-center gap-1">
                    <Heart className="size-3.5 text-zinc-500" strokeWidth={1.75} />
                    {formatCompactNumber(data.info.likes)}
                  </span>
                </div>
              </div>

              {data.existing_repo && (
                <div className="flex flex-col items-end gap-2 rounded-xl border border-[#3ec46d]/25 bg-[#3ec46d]/8 px-4 py-3">
                  <div className="flex items-center gap-2">
                    <CheckCircle2 className="size-4 text-[#3ec46d]" strokeWidth={1.75} />
                    <span className="text-xs font-medium text-[#3ec46d]">
                      Already in Deepwell
                    </span>
                    <StatusBadge status={data.existing_repo.status} />
                  </div>
                  <Link
                    href={`/library/${data.existing_repo.id}`}
                    className="font-mono text-xs text-zinc-200 underline hover:text-white"
                  >
                    Open Repo Detail →
                  </Link>
                </div>
              )}
            </div>
          </div>

          {submitError && (
            <div className="rounded-2xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
              {submitError}
            </div>
          )}

          {/* Smart Pre-Download File Selector */}
          <FileSelector
            tree={data.tree}
            selection={selection}
            onSelectionChange={setSelection}
            scheduleCron={scheduleCron}
            onScheduleCronChange={setScheduleCron}
            syncEnabled={syncEnabled}
            onSyncEnabledChange={setSyncEnabled}
            submitLabel={data.existing_repo ? "Update & Sync" : "Clone & Sync"}
            submitting={submitting}
            onSubmit={() => void handleCloneAndSync(true)}
            secondaryAction={{
              label: "Save Without Syncing",
              loading: submitting,
              onClick: () => void handleCloneAndSync(false),
            }}
          />
        </>
      )}
    </motion.div>
  );
}
