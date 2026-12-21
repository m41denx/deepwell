import { useMemo, useState } from "react";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import {
  Check,
  ChevronDown,
  ChevronRight,
  Cpu,
  Database,
  Eye,
  FileCode2,
  FileText,
  Filter,
  Layers,
  RotateCcw,
  Search,
  SlidersHorizontal,
  Sparkles,
} from "lucide-react";
import type { ClassifiedTree, SelectionSpec } from "../lib/api";
import { formatBytes, SCHEDULE_PRESETS } from "../lib/format";
import { resolveSelection } from "../lib/selection";

export interface FileSelectorProps {
  tree: ClassifiedTree;
  selection: SelectionSpec;
  onSelectionChange: (next: SelectionSpec) => void;
  scheduleCron: string;
  onScheduleCronChange: (cron: string) => void;
  syncEnabled: boolean;
  onSyncEnabledChange: (enabled: boolean) => void;
  submitLabel: string;
  submitting?: boolean;
  onSubmit: () => void;
  secondaryAction?: {
    label: string;
    loading?: boolean;
    onClick: () => void;
  };
  showDetachOption?: boolean;
  detachDeselected?: boolean;
  onDetachDeselectedChange?: (v: boolean) => void;
  showAllowPullThroughOption?: boolean;
  allowPullThroughUnselected?: boolean;
  onAllowPullThroughUnselectedChange?: (v: boolean) => void;
}

function toggleInList(list: string[] | undefined, value: string): string[] {
  const curr = list ?? [];
  return curr.includes(value) ? curr.filter((x) => x !== value) : [...curr, value];
}

function parseGlobText(raw: string): string[] {
  return raw
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function CheckboxGlyph({ checked }: { checked: boolean }) {
  return (
    <span
      className={`flex size-4.5 shrink-0 items-center justify-center rounded-md border transition-colors ${
        checked
          ? "border-white bg-white text-zinc-950"
          : "border-white/20 bg-white/[0.03] text-transparent"
      }`}
    >
      <Check className="size-3" strokeWidth={2.5} />
    </span>
  );
}

export function FileSelector({
  tree,
  selection,
  onSelectionChange,
  scheduleCron,
  onScheduleCronChange,
  syncEnabled,
  onSyncEnabledChange,
  submitLabel,
  submitting = false,
  onSubmit,
  secondaryAction,
  showDetachOption = false,
  detachDeselected = false,
  onDetachDeselectedChange,
  showAllowPullThroughOption = false,
  allowPullThroughUnselected = false,
  onAllowPullThroughUnselectedChange,
}: FileSelectorProps) {
  const reducedMotion = useReducedMotion();
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [treeFilter, setTreeFilter] = useState("");
  const [categoryFilter, setCategoryFilter] = useState<string>("all");
  const [customCronMode, setCustomCronMode] = useState(() => {
    if (!syncEnabled || !scheduleCron) return false;
    return !SCHEDULE_PRESETS.some((p) => p.value === scheduleCron);
  });

  const [includeGlobsText, setIncludeGlobsText] = useState(() =>
    (selection.include_globs ?? []).join(", "),
  );
  const [excludeGlobsText, setExcludeGlobsText] = useState(() =>
    (selection.exclude_globs ?? []).join(", "),
  );

  // Compute live resolved selection using exact backend precedence
  const resolved = useMemo(() => resolveSelection(tree, selection), [tree, selection]);

  // Compute what semantic groups + globs alone select (before explicit overrides)
  const baseResolved = useMemo(
    () =>
      resolveSelection(tree, {
        ...selection,
        explicit_add: [],
        explicit_remove: [],
      }),
    [tree, selection],
  );

  const totalFiles = tree.files?.length ?? 0;
  const quants = tree.quants ?? [];
  const engrams = tree.engrams ?? [];
  const mmprojs = tree.mmprojs ?? [];
  const components = tree.components ?? [];
  const datasets = tree.datasets ?? [];
  const metadataFiles = tree.metadata_files ?? [];

  // Group datasets by config name for clean display
  const datasetsByConfig = useMemo(() => {
    const map = new Map<string, typeof datasets>();
    for (const d of datasets) {
      const list = map.get(d.config) ?? [];
      list.push(d);
      map.set(d.config, list);
    }
    return Array.from(map.entries());
  }, [datasets]);

  const filteredTreeFiles = useMemo(() => {
    const q = treeFilter.trim().toLowerCase();
    return (tree.files ?? []).filter((f) => {
      if (categoryFilter !== "all" && f.category !== categoryFilter) return false;
      if (q && !f.path.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [tree.files, treeFilter, categoryFilter]);

  const updateSpec = (patch: Partial<SelectionSpec>) => {
    onSelectionChange({
      ...selection,
      ...patch,
    });
  };

  const handleToggleAllFiles = (all: boolean) => {
    updateSpec({
      all_files: all,
      explicit_add: [],
      explicit_remove: [],
    });
  };

  const handleToggleTreeFile = (filePath: string) => {
    const isCurrentlySelected = resolved.selectedSet.has(filePath);
    const inBase = baseResolved.selectedSet.has(filePath);
    let explicitAdd = [...(selection.explicit_add ?? [])];
    let explicitRemove = [...(selection.explicit_remove ?? [])];

    if (isCurrentlySelected) {
      // User wants to UNCHECK this file
      explicitAdd = explicitAdd.filter((p) => p !== filePath);
      if (inBase && !explicitRemove.includes(filePath)) {
        explicitRemove.push(filePath);
      }
    } else {
      // User wants to CHECK this file
      explicitRemove = explicitRemove.filter((p) => p !== filePath);
      if (!inBase && !explicitAdd.includes(filePath)) {
        explicitAdd.push(filePath);
      }
    }

    updateSpec({
      explicit_add: explicitAdd,
      explicit_remove: explicitRemove,
    });
  };

  const handleScheduleSelect = (val: string) => {
    if (val === "__off__") {
      setCustomCronMode(false);
      onSyncEnabledChange(false);
      onScheduleCronChange("");
    } else if (val === "__custom__") {
      setCustomCronMode(true);
      onSyncEnabledChange(true);
      if (!scheduleCron) onScheduleCronChange("0 3 * * 0");
    } else {
      setCustomCronMode(false);
      onSyncEnabledChange(true);
      onScheduleCronChange(val);
    }
  };

  const currentScheduleValue = !syncEnabled
    ? "__off__"
    : customCronMode
      ? "__custom__"
      : SCHEDULE_PRESETS.some((p) => p.value === scheduleCron && p.value !== "")
        ? scheduleCron
        : scheduleCron
          ? "__custom__"
          : "0 3 * * 0";

  const hasOverrides =
    (selection.explicit_add?.length ?? 0) > 0 ||
    (selection.explicit_remove?.length ?? 0) > 0 ||
    (selection.include_globs?.length ?? 0) > 0 ||
    (selection.exclude_globs?.length ?? 0) > 0;

  return (
    <div className="space-y-5">
      {/* Mode bar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="inline-flex items-center gap-1 rounded-full border border-white/10 bg-white/[0.025] p-1">
          <button
            type="button"
            onClick={() => handleToggleAllFiles(false)}
            className={`rounded-full px-3.5 py-1 text-xs font-medium transition-colors cursor-pointer ${
              !selection.all_files
                ? "bg-white text-zinc-950"
                : "text-zinc-400 hover:text-zinc-100"
            }`}
          >
            Smart Selection
          </button>
          <button
            type="button"
            onClick={() => handleToggleAllFiles(true)}
            className={`rounded-full px-3.5 py-1 text-xs font-medium transition-colors cursor-pointer ${
              selection.all_files
                ? "bg-white text-zinc-950"
                : "text-zinc-400 hover:text-zinc-100"
            }`}
          >
            Mirror Entire Repo ({formatBytes(tree.total_size)})
          </button>
        </div>

        <div className="font-mono text-xs text-zinc-400">
          {resolved.fileCount} / {totalFiles} files · {formatBytes(resolved.totalSize)}
        </div>
      </div>

      {/* 1. GGUF Quantizations */}
      {quants.length > 0 && (
        <section className="glass rounded-2xl p-5">
          <div className="mb-3.5 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5">
              <div className="flex size-8 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <Cpu className="size-4 text-zinc-200" strokeWidth={1.75} />
              </div>
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  GGUF Quantizations
                </p>
                <p className="text-xs text-zinc-500">
                  Multi-part shards are grouped automatically into a single selectable quant.
                </p>
              </div>
            </div>
            <span className="font-mono text-xs text-zinc-500">{quants.length} variants</span>
          </div>

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {quants.map((q) => {
              const checked =
                selection.all_files || (selection.quants ?? []).includes(q.name);
              return (
                <button
                  key={q.name}
                  type="button"
                  disabled={selection.all_files}
                  aria-selected={checked}
                  onClick={() =>
                    updateSpec({ quants: toggleInList(selection.quants, q.name) })
                  }
                  className="matte flex items-center justify-between gap-3 rounded-xl px-3.5 py-3 text-left disabled:opacity-60 cursor-pointer"
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <CheckboxGlyph checked={checked} />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-mono text-sm font-medium text-zinc-100">
                          {q.name}
                        </span>
                        {q.recommended && (
                          <span className="inline-flex items-center gap-1 rounded-full border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-2 py-0.5 font-mono text-[10px] text-[#3ec46d]">
                            <Sparkles className="size-2.5" strokeWidth={2} />
                            Recommended
                          </span>
                        )}
                      </div>
                      <p className="mt-0.5 font-mono text-[11px] text-zinc-500">
                        {q.shard_count > 1
                          ? `${q.shard_count} shards`
                          : "1 file"}
                      </p>
                    </div>
                  </div>
                  <span className="shrink-0 font-mono text-xs text-zinc-300">
                    {formatBytes(q.total_size)}
                  </span>
                </button>
              );
            })}
          </div>
        </section>
      )}

      {/* 2. Engram / PLE Tables */}
      {engrams.length > 0 && (
        <section className="glass rounded-2xl p-5">
          <div className="mb-3.5 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5">
              <div className="flex size-8 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <Layers className="size-4 text-zinc-200" strokeWidth={1.75} />
              </div>
              <div>
                <div className="flex items-center gap-2">
                  <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                    Engram / PLE Tables
                  </p>
                  <span className="rounded-full border border-[#5b9cf3]/30 bg-[#5b9cf3]/10 px-2 py-0.5 font-mono text-[10px] text-[#5b9cf3]">
                    --ple
                  </span>
                </div>
                <p className="text-xs text-zinc-500">
                  Pick engram precision independently from main GGUF weights. Wired automatically into llama-server.
                </p>
              </div>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {engrams.map((eg) => {
              const checked =
                selection.all_files ||
                (selection.engram_quants ?? []).includes(eg.name);
              const firstFile = eg.files[0] ?? "";
              return (
                <button
                  key={eg.name}
                  type="button"
                  disabled={selection.all_files}
                  aria-selected={checked}
                  onClick={() =>
                    updateSpec({
                      engram_quants: toggleInList(selection.engram_quants, eg.name),
                    })
                  }
                  className="matte flex items-center justify-between gap-3 rounded-xl px-3.5 py-3 text-left disabled:opacity-60 cursor-pointer"
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <CheckboxGlyph checked={checked} />
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className="font-mono text-sm font-medium text-zinc-100">
                          engram-{eg.name}
                        </span>
                        <span className="rounded border border-white/10 bg-white/[0.05] px-1.5 py-0.5 font-mono text-[10px] text-zinc-300">
                          --ple
                        </span>
                      </div>
                      <p className="mt-0.5 truncate font-mono text-[11px] text-zinc-500">
                        {eg.files.length > 1
                          ? `${eg.files.length} files`
                          : firstFile}
                      </p>
                    </div>
                  </div>
                  <span className="shrink-0 font-mono text-xs text-zinc-300">
                    {formatBytes(eg.total_size)}
                  </span>
                </button>
              );
            })}
          </div>
        </section>
      )}

      {/* 3. Multimodal Projectors (mmproj) */}
      {mmprojs.length > 0 && (
        <section className="glass rounded-2xl p-5">
          <div className="mb-3.5 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5">
              <div className="flex size-8 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <Eye className="size-4 text-zinc-200" strokeWidth={1.75} />
              </div>
              <div>
                <div className="flex items-center gap-2">
                  <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                    Multimodal Projectors (mmproj)
                  </p>
                  <span className="rounded-full border border-white/15 bg-white/[0.05] px-2 py-0.5 font-mono text-[10px] text-zinc-300">
                    --mmproj
                  </span>
                </div>
                <p className="text-xs text-zinc-500">
                  Required for vision and multimodal inference alongside GGUF weights.
                </p>
              </div>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {mmprojs.map((mp) => {
              const checked =
                selection.all_files ||
                (selection.mmproj_files ?? []).includes(mp.path) ||
                (selection.mmproj_files ?? []).includes(mp.name);
              return (
                <button
                  key={mp.path}
                  type="button"
                  disabled={selection.all_files}
                  aria-selected={checked}
                  onClick={() =>
                    updateSpec({
                      mmproj_files: toggleInList(selection.mmproj_files, mp.path),
                    })
                  }
                  className="matte flex items-center justify-between gap-3 rounded-xl px-3.5 py-3 text-left disabled:opacity-60 cursor-pointer"
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <CheckboxGlyph checked={checked} />
                    <span className="truncate font-mono text-xs font-medium text-zinc-100">
                      {mp.name}
                    </span>
                  </div>
                  <span className="shrink-0 font-mono text-xs text-zinc-300">
                    {formatBytes(mp.size)}
                  </span>
                </button>
              );
            })}
          </div>
        </section>
      )}

      {/* 4. Vision / Audio / Model Components */}
      {components.length > 0 && (
        <section className="glass rounded-2xl p-5">
          <div className="mb-3.5 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5">
              <div className="flex size-8 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <FileCode2 className="size-4 text-zinc-200" strokeWidth={1.75} />
              </div>
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  Vision / Audio / Model Components
                </p>
                <p className="text-xs text-zinc-500">
                  Select safetensors, diffusion, vision, or audio component bundles.
                </p>
              </div>
            </div>
            <span className="font-mono text-xs text-zinc-500">
              {components.length} components
            </span>
          </div>

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {components.map((cg) => {
              const checked =
                selection.all_files || (selection.components ?? []).includes(cg.key);
              return (
                <button
                  key={cg.key}
                  type="button"
                  disabled={selection.all_files}
                  aria-selected={checked}
                  onClick={() =>
                    updateSpec({
                      components: toggleInList(selection.components, cg.key),
                    })
                  }
                  className="matte flex items-center justify-between gap-3 rounded-xl px-3.5 py-3 text-left disabled:opacity-60 cursor-pointer"
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <CheckboxGlyph checked={checked} />
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className="truncate text-sm font-medium text-zinc-100">
                          {cg.label || cg.key}
                        </span>
                        <span className="rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                          {cg.category}
                        </span>
                      </div>
                      <p className="mt-0.5 font-mono text-[11px] text-zinc-500">
                        {cg.files.length} {cg.files.length === 1 ? "file" : "files"}
                      </p>
                    </div>
                  </div>
                  <span className="shrink-0 font-mono text-xs text-zinc-300">
                    {formatBytes(cg.total_size)}
                  </span>
                </button>
              );
            })}
          </div>
        </section>
      )}

      {/* 5. Dataset Configs & Splits */}
      {datasetsByConfig.length > 0 && (
        <section className="glass rounded-2xl p-5">
          <div className="mb-3.5 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5">
              <div className="flex size-8 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <Database className="size-4 text-zinc-200" strokeWidth={1.75} />
              </div>
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  Dataset Configs &amp; Splits
                </p>
                <p className="text-xs text-zinc-500">
                  Choose specific dataset configurations and splits to mirror.
                </p>
              </div>
            </div>
            <span className="font-mono text-xs text-zinc-500">
              {datasets.length} splits
            </span>
          </div>

          <div className="space-y-3">
            {datasetsByConfig.map(([configName, splits]) => (
              <div
                key={configName}
                className="rounded-xl border border-white/[0.08] bg-white/[0.02] p-3.5"
              >
                <div className="mb-2.5 flex items-center justify-between">
                  <span className="font-mono text-xs font-medium text-zinc-300">
                    config: {configName}
                  </span>
                  <span className="font-mono text-[11px] text-zinc-500">
                    {formatBytes(splits.reduce((acc, s) => acc + s.total_size, 0))}
                  </span>
                </div>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  {splits.map((dg) => {
                    const splitKey = `${dg.config}/${dg.split}`;
                    const wantSplits = selection.dataset_splits ?? [];
                    const wantConfigs = selection.dataset_configs ?? [];
                    const checked =
                      selection.all_files ||
                      wantSplits.includes(splitKey) ||
                      wantSplits.includes(dg.split) ||
                      (wantSplits.length === 0 && wantConfigs.includes(dg.config));
                    return (
                      <button
                        key={splitKey}
                        type="button"
                        disabled={selection.all_files}
                        aria-selected={checked}
                        onClick={() =>
                          updateSpec({
                            dataset_configs: [],
                            dataset_splits: toggleInList(
                              selection.dataset_splits,
                              splitKey,
                            ),
                          })
                        }
                        className="matte flex items-center justify-between gap-3 rounded-xl px-3 py-2.5 text-left disabled:opacity-60 cursor-pointer"
                      >
                        <div className="flex min-w-0 items-center gap-2.5">
                          <CheckboxGlyph checked={checked} />
                          <div className="min-w-0">
                            <span className="font-mono text-xs font-medium text-zinc-100">
                              {dg.split}
                            </span>
                            <span className="ml-2 font-mono text-[11px] text-zinc-500">
                              ({dg.files.length} files)
                            </span>
                          </div>
                        </div>
                        <span className="shrink-0 font-mono text-xs text-zinc-300">
                          {formatBytes(dg.total_size)}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        </section>
      )}

      {/* 6. Essential Metadata */}
      {metadataFiles.length > 0 && (
        <section className="glass rounded-2xl p-4">
          <button
            type="button"
            disabled={selection.all_files}
            aria-selected={selection.all_files || selection.include_meta}
            onClick={() => updateSpec({ include_meta: !selection.include_meta })}
            className="flex w-full items-center justify-between gap-3 text-left disabled:opacity-60 cursor-pointer"
          >
            <div className="flex items-center gap-3">
              <CheckboxGlyph checked={selection.all_files || selection.include_meta} />
              <div className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <FileText className="size-4 text-zinc-300" strokeWidth={1.75} />
              </div>
              <div>
                <p className="text-sm font-medium text-zinc-100">
                  Essential Metadata
                </p>
                <p className="font-mono text-[11px] text-zinc-500">
                  README.md, config.json, tokenizer*, chat templates ({metadataFiles.length}{" "}
                  files)
                </p>
              </div>
            </div>
            <span className="shrink-0 font-mono text-xs text-zinc-300">
              {formatBytes(tree.metadata_size)}
            </span>
          </button>
        </section>
      )}

      {/* 7. Collapsible Advanced Section: Globs & Full File Tree */}
      <section className="glass overflow-hidden rounded-2xl">
        <button
          type="button"
          onClick={() => setAdvancedOpen((v) => !v)}
          className="flex w-full items-center justify-between gap-3 px-5 py-4 text-left transition-colors hover:bg-white/[0.02] cursor-pointer"
        >
          <div className="flex items-center gap-2.5">
            {advancedOpen ? (
              <ChevronDown className="size-4 text-zinc-400" strokeWidth={1.75} />
            ) : (
              <ChevronRight className="size-4 text-zinc-400" strokeWidth={1.75} />
            )}
            <SlidersHorizontal className="size-4 text-zinc-300" strokeWidth={1.75} />
            <span className="text-sm font-medium text-zinc-200">
              Advanced: File Tree &amp; Include / Exclude Globs
            </span>
            {hasOverrides && (
              <span className="rounded-full border border-[#5b9cf3]/30 bg-[#5b9cf3]/10 px-2 py-0.5 font-mono text-[10px] text-[#5b9cf3]">
                overrides active
              </span>
            )}
          </div>
          <span className="font-mono text-xs text-zinc-400">
            {resolved.fileCount} of {totalFiles} selected
          </span>
        </button>

        <AnimatePresence initial={false}>
          {advancedOpen && (
            <motion.div
              key="advanced-body"
              initial={reducedMotion ? false : { height: 0, opacity: 0 }}
              animate={{ height: "auto", opacity: 1 }}
              exit={reducedMotion ? undefined : { height: 0, opacity: 0 }}
              transition={{ duration: 0.2, ease: "easeOut" }}
              className="overflow-hidden border-t border-white/[0.08]"
            >
              <div className="space-y-4 p-5">
                {/* Include / Exclude Globs */}
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div>
                    <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                      Include Globs
                    </label>
                    <input
                      type="text"
                      value={includeGlobsText}
                      onChange={(e) => {
                        setIncludeGlobsText(e.target.value);
                        updateSpec({ include_globs: parseGlobText(e.target.value) });
                      }}
                      placeholder="e.g. *.json, **/*.txt"
                      className="matte-input w-full rounded-xl px-3.5 py-2 font-mono text-xs text-zinc-100 placeholder:text-zinc-600"
                    />
                  </div>
                  <div>
                    <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                      Exclude Globs
                    </label>
                    <input
                      type="text"
                      value={excludeGlobsText}
                      onChange={(e) => {
                        setExcludeGlobsText(e.target.value);
                        updateSpec({ exclude_globs: parseGlobText(e.target.value) });
                      }}
                      placeholder="e.g. *imatrix*, **/*.md"
                      className="matte-input w-full rounded-xl px-3.5 py-2 font-mono text-xs text-zinc-100 placeholder:text-zinc-600"
                    />
                  </div>
                </div>

                {/* File Tree Filter Bar */}
                <div className="flex flex-wrap items-center gap-2">
                  <div className="relative flex-1 min-w-[200px]">
                    <Search
                      className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-zinc-500"
                      strokeWidth={1.75}
                    />
                    <input
                      type="text"
                      value={treeFilter}
                      onChange={(e) => setTreeFilter(e.target.value)}
                      placeholder="Filter file tree by path..."
                      className="matte-input w-full rounded-xl py-2 pr-3 pl-9 font-mono text-xs text-zinc-100 placeholder:text-zinc-600"
                    />
                  </div>

                  <div className="relative flex items-center">
                    <Filter
                      className="pointer-events-none absolute left-3 size-3.5 text-zinc-500"
                      strokeWidth={1.75}
                    />
                    <select
                      value={categoryFilter}
                      onChange={(e) => setCategoryFilter(e.target.value)}
                      className="matte-input rounded-xl py-2 pr-3 pl-8 font-mono text-xs text-zinc-200"
                    >
                      <option value="all">All categories</option>
                      <option value="gguf_weight">GGUF Weights</option>
                      <option value="gguf_engram">Engram / PLE</option>
                      <option value="mmproj">MMProj</option>
                      <option value="vision">Vision</option>
                      <option value="audio">Audio</option>
                      <option value="safetensors">Safetensors</option>
                      <option value="dataset_data">Dataset Data</option>
                      <option value="metadata">Metadata</option>
                      <option value="other">Other</option>
                    </select>
                  </div>

                  {hasOverrides && (
                    <button
                      type="button"
                      onClick={() => {
                        setIncludeGlobsText("");
                        setExcludeGlobsText("");
                        updateSpec({
                          include_globs: [],
                          exclude_globs: [],
                          explicit_add: [],
                          explicit_remove: [],
                        });
                      }}
                      className="matte inline-flex items-center gap-1.5 rounded-xl px-3 py-2 font-mono text-xs text-zinc-300 cursor-pointer"
                    >
                      <RotateCcw className="size-3.5" strokeWidth={1.75} />
                      Reset overrides
                    </button>
                  )}
                </div>

                {/* Scrollable File Tree */}
                <div className="max-h-80 overflow-y-auto rounded-xl border border-white/[0.08] bg-black/30 divide-y divide-white/[0.05]">
                  {filteredTreeFiles.length === 0 ? (
                    <div className="px-4 py-8 text-center font-mono text-xs text-zinc-500">
                      No files match the current filter.
                    </div>
                  ) : (
                    filteredTreeFiles.map((file) => {
                      const isChecked = resolved.selectedSet.has(file.path);
                      const isOverridden =
                        (selection.explicit_add ?? []).includes(file.path) ||
                        (selection.explicit_remove ?? []).includes(file.path);

                      return (
                        <button
                          key={file.path}
                          type="button"
                          onClick={() => handleToggleTreeFile(file.path)}
                          className={`flex w-full items-center justify-between gap-3 px-3.5 py-2 text-left transition-colors hover:bg-white/[0.04] cursor-pointer ${
                            isChecked ? "bg-white/[0.02]" : ""
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <CheckboxGlyph checked={isChecked} />
                            <span
                              className={`truncate font-mono text-xs ${
                                isChecked ? "text-zinc-100" : "text-zinc-500"
                              }`}
                            >
                              {file.path}
                            </span>
                            <span className="shrink-0 rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                              {file.category}
                            </span>
                            {isOverridden && (
                              <span className="shrink-0 rounded border border-[#5b9cf3]/30 bg-[#5b9cf3]/10 px-1.5 py-0.5 font-mono text-[10px] text-[#5b9cf3]">
                                manual
                              </span>
                            )}
                          </div>
                          <span className="shrink-0 font-mono text-xs text-zinc-400">
                            {formatBytes(file.size)}
                          </span>
                        </button>
                      );
                    })
                  )}
                </div>
              </div>
            </motion.div>
          )}
        </AnimatePresence>
      </section>

      {/* Optional repo-edit safety & pull-through toggles */}
      {(showDetachOption || showAllowPullThroughOption) && (
        <div className="glass space-y-3 rounded-2xl p-4">
          {showDetachOption && onDetachDeselectedChange && (
            <label className="flex items-start gap-3 cursor-pointer">
              <input
                type="checkbox"
                checked={detachDeselected}
                onChange={(e) => onDetachDeselectedChange(e.target.checked)}
                className="mt-0.5 size-4 rounded border-white/20 bg-white/5 accent-white"
              />
              <div>
                <span className="text-sm font-medium text-zinc-200">
                  Detach local blobs for deselected files
                </span>
                <p className="text-xs text-zinc-500">
                  Off by default for archival safety. When enabled, deselected files in the active snapshot revert to remote so Blob GC can reclaim disk space.
                </p>
              </div>
            </label>
          )}

          {showAllowPullThroughOption && onAllowPullThroughUnselectedChange && (
            <label className="flex items-start gap-3 cursor-pointer">
              <input
                type="checkbox"
                checked={allowPullThroughUnselected}
                onChange={(e) => onAllowPullThroughUnselectedChange(e.target.checked)}
                className="mt-0.5 size-4 rounded border-white/20 bg-white/5 accent-white"
              />
              <div>
                <span className="text-sm font-medium text-zinc-200">
                  Allow pull-through for unselected files
                </span>
                <p className="text-xs text-zinc-500">
                  Expose the full snapshot tree on the HF API and stream-cache unselected files on demand when clients request them.
                </p>
              </div>
            </label>
          )}
        </div>
      )}

      {/* Sticky live summary & CTA footer */}
      <div className="sticky bottom-4 z-30">
        <div className="glass flex flex-col gap-3 rounded-2xl border-white/15 bg-[#0d0d10]/90 p-4 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex flex-wrap items-center gap-3">
            {/* Schedule selector */}
            <div className="flex items-center gap-2">
              <span className="font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                Schedule
              </span>
              <select
                value={currentScheduleValue}
                onChange={(e) => handleScheduleSelect(e.target.value)}
                className="matte-input rounded-xl px-3 py-1.5 font-mono text-xs text-zinc-100"
              >
                <option value="__off__">Off (Manual only)</option>
                <option value="0 */6 * * *">Every 6h</option>
                <option value="0 3 * * *">Daily</option>
                <option value="0 3 * * 0">Weekly</option>
                <option value="__custom__">Custom cron...</option>
              </select>
              {customCronMode && syncEnabled && (
                <input
                  type="text"
                  value={scheduleCron}
                  onChange={(e) => onScheduleCronChange(e.target.value)}
                  placeholder="0 3 * * 0"
                  className="matte-input w-32 rounded-xl px-2.5 py-1.5 font-mono text-xs text-zinc-100"
                />
              )}
            </div>

            <div className="hidden h-5 w-px bg-white/10 sm:block" />

            {/* Live selection totals */}
            <div className="flex items-baseline gap-2 font-mono">
              <span className="text-xs text-zinc-400">Selected:</span>
              <span className="text-sm font-semibold text-white">
                {formatBytes(resolved.totalSize)}
              </span>
              <span className="text-xs text-zinc-500">
                ({resolved.fileCount} {resolved.fileCount === 1 ? "file" : "files"})
              </span>
            </div>
          </div>

          <div className="flex items-center gap-2">
            {secondaryAction && (
              <button
                type="button"
                disabled={secondaryAction.loading}
                onClick={secondaryAction.onClick}
                className="matte inline-flex h-10 items-center justify-center gap-2 rounded-xl px-4 text-sm font-medium text-zinc-200 disabled:opacity-50 cursor-pointer"
              >
                {secondaryAction.label}
              </button>
            )}
            <button
              type="button"
              disabled={submitting || resolved.fileCount === 0}
              onClick={onSubmit}
              className="inline-flex h-10 items-center justify-center gap-2 rounded-xl bg-white px-5 text-sm font-medium text-zinc-950 transition-opacity hover:opacity-90 disabled:opacity-40 cursor-pointer"
            >
              {submitting ? "Working..." : submitLabel}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
