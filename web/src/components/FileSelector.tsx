import { useMemo, useState } from "react";
import {
  ChevronDown,
  ChevronRight,
  Cpu,
  Database,
  Eye,
  FileCode2,
  FileText,
  Layers,
  Package,
  RotateCcw,
  Search,
  SlidersHorizontal,
  Sparkles,
  Zap,
} from "lucide-react";
import type { ClassifiedTree, SelectionSpec } from "@/lib/api";
import { formatBytes, SCHEDULE_PRESETS } from "@/lib/format";
import { resolveSelection } from "@/lib/selection";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

export interface FileSelectorProps {
  tree: ClassifiedTree;
  selection: SelectionSpec;
  onChange: (next: SelectionSpec) => void;
  scheduleCron: string;
  syncEnabled: boolean;
  onScheduleChange: (cron: string, enabled: boolean) => void;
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

const CUSTOM_SCHEDULE = "__custom__";
const OFF_SCHEDULE = "__off__";

export function FileSelector({
  tree,
  selection,
  onChange,
  scheduleCron,
  syncEnabled,
  onScheduleChange,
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

  const resolved = useMemo(() => resolveSelection(tree, selection), [tree, selection]);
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
  const allComponents = tree.components ?? [];
  const basaltPacks = useMemo(
    () => allComponents.filter((c) => c.category === "basalt"),
    [allComponents],
  );
  const strataBundles = useMemo(
    () => allComponents.filter((c) => c.category === "strata"),
    [allComponents],
  );
  const dsparkGroups = useMemo(
    () => allComponents.filter((c) => c.category === "dspark"),
    [allComponents],
  );
  const components = useMemo(
    () =>
      allComponents.filter(
        (c) => c.category !== "basalt" && c.category !== "strata" && c.category !== "dspark",
      ),
    [allComponents],
  );
  const datasets = tree.datasets ?? [];
  const metadataFiles = tree.metadata_files ?? [];

  const maxQuantSize = useMemo(
    () => quants.reduce((acc, q) => Math.max(acc, q.total_size), 1),
    [quants],
  );
  const maxBasaltSize = useMemo(
    () => basaltPacks.reduce((acc, b) => Math.max(acc, b.total_size), 1),
    [basaltPacks],
  );
  const maxStrataSize = useMemo(
    () => strataBundles.reduce((acc, s) => Math.max(acc, s.total_size), 1),
    [strataBundles],
  );

  const breakdown = useMemo(() => {
    let weights = 0;
    let engram = 0;
    let multimodal = 0;
    let other = 0;
    for (const f of tree.files ?? []) {
      if (!resolved.selectedSet.has(f.path)) continue;
      if (
        f.category === "gguf_weight" ||
        f.category === "safetensors" ||
        f.category === "basalt" ||
        f.category === "strata"
      ) {
        weights += f.size;
      } else if (f.category === "gguf_engram" || f.category === "dspark") {
        engram += f.size;
      } else if (f.category === "mmproj" || f.category === "vision" || f.category === "audio") {
        multimodal += f.size;
      } else {
        other += f.size;
      }
    }
    return { weights, engram, multimodal, other };
  }, [tree.files, resolved.selectedSet]);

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
    onChange({
      ...selection,
      ...patch,
    });
  };

  const toggleAllFiles = (checked: boolean) => {
    updateSpec({
      all_files: checked,
      explicit_add: [],
      explicit_remove: [],
    });
  };

  const toggleFileExplicit = (path: string) => {
    const currentlySelected = resolved.selectedSet.has(path);
    const inBase = baseResolved.selectedSet.has(path);
    const addSet = new Set(selection.explicit_add ?? []);
    const remSet = new Set(selection.explicit_remove ?? []);

    if (currentlySelected) {
      addSet.delete(path);
      if (inBase) remSet.add(path);
    } else {
      remSet.delete(path);
      if (!inBase) addSet.add(path);
    }
    updateSpec({
      explicit_add: Array.from(addSet),
      explicit_remove: Array.from(remSet),
    });
  };

  const scheduleSelectValue = !syncEnabled
    ? OFF_SCHEDULE
    : customCronMode
      ? CUSTOM_SCHEDULE
      : !scheduleCron
        ? "default"
        : SCHEDULE_PRESETS.find((p) => p.value !== "" && p.value === scheduleCron)?.value ??
          CUSTOM_SCHEDULE;

  const handleScheduleSelect = (val: string) => {
    if (val === OFF_SCHEDULE) {
      setCustomCronMode(false);
      onScheduleChange("", false);
      return;
    }
    if (val === "default") {
      setCustomCronMode(false);
      onScheduleChange("", true);
      return;
    }
    if (val === CUSTOM_SCHEDULE) {
      setCustomCronMode(true);
      onScheduleChange(scheduleCron || "0 3 * * 0", true);
      return;
    }
    setCustomCronMode(false);
    onScheduleChange(val, true);
  };

  const hasStructuredGroups =
    quants.length > 0 ||
    engrams.length > 0 ||
    mmprojs.length > 0 ||
    basaltPacks.length > 0 ||
    strataBundles.length > 0 ||
    dsparkGroups.length > 0 ||
    components.length > 0 ||
    datasets.length > 0;

  const recommendedQuants = quants.filter((q) => q.recommended).map((q) => q.name);
  const selectedQuantsSummary = selection.all_files
    ? ["All files"]
    : [
        ...(selection.quants ?? []),
        ...(selection.engram_quants ?? []).map((e) => `engram-${e}`),
      ];

  const hasOverrides =
    (selection.explicit_add?.length ?? 0) > 0 || (selection.explicit_remove?.length ?? 0) > 0;

  const breakdownRows = [
    { label: "Weights", bytes: breakdown.weights, color: "bg-zinc-100" },
    { label: "Engram", bytes: breakdown.engram, color: "bg-[#5b9cf3]" },
    { label: "Multimodal", bytes: breakdown.multimodal, color: "bg-[#3ec46d]" },
    { label: "Data & metadata", bytes: breakdown.other, color: "bg-zinc-500" },
  ].filter((r) => r.bytes > 0);

  return (
    <div className="grid grid-cols-1 items-start gap-8 lg:grid-cols-[minmax(0,1fr)_336px]">
      {/* Left Selection Canvas — Unboxed Architectural Sections */}
      <div className="min-w-0 space-y-8">
        {/* Top Master Control Row */}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <label
            htmlFor="sel-all-files"
            className="inline-flex cursor-pointer items-center gap-2.5 text-sm text-zinc-200"
          >
            <Checkbox
              id="sel-all-files"
              checked={selection.all_files}
              onCheckedChange={(v) => toggleAllFiles(Boolean(v))}
            />
            <span>Mirror entire repository</span>
            <span className="text-xs text-zinc-500 tabular-nums">
              ({totalFiles} files, {formatBytes(tree.total_size)})
            </span>
          </label>

          {hasOverrides && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => updateSpec({ explicit_add: [], explicit_remove: [] })}
            >
              <RotateCcw className="size-3" strokeWidth={1.75} />
              Clear file overrides
            </Button>
          )}
        </div>

        {/* 1. GGUF Quantizations */}
        {quants.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Cpu className="size-4 text-zinc-400" strokeWidth={1.75} />
                <h2 className="text-sm font-medium text-zinc-100">GGUF quantizations</h2>
                <span className="text-xs text-zinc-500 tabular-nums">{quants.length}</span>
              </div>

              <div className="flex items-center gap-1.5">
                {recommendedQuants.length > 0 && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => updateSpec({ all_files: false, quants: recommendedQuants })}
                  >
                    Recommended
                  </Button>
                )}
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    const allNames = quants.map((q) => q.name);
                    const allSelected = allNames.every((n) => selection.quants?.includes(n));
                    updateSpec({ all_files: false, quants: allSelected ? [] : allNames });
                  }}
                >
                  {quants.every((q) => selection.quants?.includes(q.name))
                    ? "Clear"
                    : "Select all"}
                </Button>
              </div>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {quants.map((q) => {
                const checked = selection.all_files || (selection.quants ?? []).includes(q.name);
                const sizePct = Math.max(4, Math.round((q.total_size / maxQuantSize) * 100));

                return (
                  <label
                    key={q.name}
                    className={cn(
                      "relative flex cursor-pointer items-center justify-between gap-3 overflow-hidden rounded-lg border px-3.5 py-2.5 transition-[background-color,border-color]",
                      checked
                        ? "border-white/30 bg-white/[0.065] shadow-[inset_0_1px_0_0_rgba(255,255,255,0.08)]"
                        : "border-white/[0.08] bg-white/[0.015] hover:border-white/[0.16] hover:bg-white/[0.035]",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          updateSpec({
                            all_files: false,
                            quants: toggleInList(selection.quants, q.name),
                          })
                        }
                      />
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="truncate font-mono text-[13px] font-medium text-zinc-100">
                            {q.name}
                          </span>
                          {q.recommended && (
                            <span className="size-1.5 shrink-0 rounded-full bg-[#3ec46d]" title="Recommended quantization" />
                          )}
                        </div>
                        <p className="text-[11px] text-zinc-500">
                          {q.shard_count > 1 ? `${q.shard_count} shards` : "Single file"}
                          {q.recommended ? ", recommended" : ""}
                        </p>
                      </div>
                    </div>

                    <span className="shrink-0 font-mono text-xs text-zinc-300 tabular-nums">
                      {formatBytes(q.total_size)}
                    </span>

                    {/* Proportional footprint bar */}
                    <span
                      aria-hidden="true"
                      className="pointer-events-none absolute inset-x-0 bottom-0 h-[2px] bg-white/[0.03]"
                    >
                      <span
                        className={cn(
                          "block h-full transition-colors",
                          checked ? "bg-zinc-200/70" : "bg-white/15",
                        )}
                        style={{ width: `${sizePct}%` }}
                      />
                    </span>
                  </label>
                );
              })}
            </div>
          </section>
        )}

        {/* 1b. Basalt Packs (NVFP4 / MXFP8 / IQ / STQ) */}
        {basaltPacks.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Zap className="size-4 text-zinc-400" strokeWidth={1.75} />
                <h2 className="text-sm font-medium text-zinc-100">Basalt packs</h2>
                <Badge variant="outline" className="font-mono text-[10px]">
                  .basalt
                </Badge>
                <span className="text-xs text-zinc-500 tabular-nums">{basaltPacks.length}</span>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => {
                  const keys = basaltPacks.map((b) => b.key);
                  const allSelected = keys.every((k) => selection.components?.includes(k));
                  const others = (selection.components ?? []).filter((k) => !keys.includes(k));
                  updateSpec({ all_files: false, components: allSelected ? others : [...others, ...keys] });
                }}
              >
                {basaltPacks.every((b) => selection.components?.includes(b.key))
                  ? "Clear"
                  : "Select all"}
              </Button>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {basaltPacks.map((b) => {
                const checked = selection.all_files || (selection.components ?? []).includes(b.key);
                const sizePct = Math.max(4, Math.round((b.total_size / maxBasaltSize) * 100));
                return (
                  <label
                    key={b.key}
                    className={cn(
                      "relative flex cursor-pointer items-center justify-between gap-3 overflow-hidden rounded-lg border px-3.5 py-2.5 transition-[background-color,border-color]",
                      checked
                        ? "border-white/30 bg-white/[0.065] shadow-[inset_0_1px_0_0_rgba(255,255,255,0.08)]"
                        : "border-white/[0.08] bg-white/[0.015] hover:border-white/[0.16] hover:bg-white/[0.035]",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          updateSpec({
                            all_files: false,
                            components: toggleInList(selection.components, b.key),
                          })
                        }
                      />
                      <div className="min-w-0">
                        <span className="block truncate font-mono text-[13px] font-medium text-zinc-100">
                          {b.label}
                        </span>
                        <span className="text-[11px] text-zinc-500">
                          {b.files.length === 1 ? "Single pack" : `${b.files.length} files`}
                        </span>
                      </div>
                    </div>
                    <span className="shrink-0 font-mono text-xs text-zinc-300 tabular-nums">
                      {formatBytes(b.total_size)}
                    </span>
                    <span
                      aria-hidden="true"
                      className="pointer-events-none absolute inset-x-0 bottom-0 h-[2px] bg-white/[0.03]"
                    >
                      <span
                        className={cn(
                          "block h-full transition-colors",
                          checked ? "bg-zinc-200/70" : "bg-white/15",
                        )}
                        style={{ width: `${sizePct}%` }}
                      />
                    </span>
                  </label>
                );
              })}
            </div>
          </section>
        )}

        {/* 1c. Strata Bundles */}
        {strataBundles.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Package className="size-4 text-zinc-400" strokeWidth={1.75} />
                <h2 className="text-sm font-medium text-zinc-100">Strata bundles</h2>
                <Badge variant="outline" className="font-mono text-[10px]">
                  .strata
                </Badge>
                <span className="text-xs text-zinc-500 tabular-nums">{strataBundles.length}</span>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => {
                  const keys = strataBundles.map((s) => s.key);
                  const allSelected = keys.every((k) => selection.components?.includes(k));
                  const others = (selection.components ?? []).filter((k) => !keys.includes(k));
                  updateSpec({ all_files: false, components: allSelected ? others : [...others, ...keys] });
                }}
              >
                {strataBundles.every((s) => selection.components?.includes(s.key))
                  ? "Clear"
                  : "Select all"}
              </Button>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {strataBundles.map((s) => {
                const checked = selection.all_files || (selection.components ?? []).includes(s.key);
                const sizePct = Math.max(4, Math.round((s.total_size / maxStrataSize) * 100));
                return (
                  <label
                    key={s.key}
                    className={cn(
                      "relative flex cursor-pointer items-center justify-between gap-3 overflow-hidden rounded-lg border px-3.5 py-2.5 transition-[background-color,border-color]",
                      checked
                        ? "border-white/30 bg-white/[0.065] shadow-[inset_0_1px_0_0_rgba(255,255,255,0.08)]"
                        : "border-white/[0.08] bg-white/[0.015] hover:border-white/[0.16] hover:bg-white/[0.035]",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          updateSpec({
                            all_files: false,
                            components: toggleInList(selection.components, s.key),
                          })
                        }
                      />
                      <div className="min-w-0">
                        <span className="block truncate font-mono text-[13px] font-medium text-zinc-100">
                          {s.label}
                        </span>
                        <span className="text-[11px] text-zinc-500">
                          {s.files.length === 1 ? "Single bundle" : `${s.files.length} shards`}
                        </span>
                      </div>
                    </div>
                    <span className="shrink-0 font-mono text-xs text-zinc-300 tabular-nums">
                      {formatBytes(s.total_size)}
                    </span>
                    <span
                      aria-hidden="true"
                      className="pointer-events-none absolute inset-x-0 bottom-0 h-[2px] bg-white/[0.03]"
                    >
                      <span
                        className={cn(
                          "block h-full transition-colors",
                          checked ? "bg-zinc-200/70" : "bg-white/15",
                        )}
                        style={{ width: `${sizePct}%` }}
                      />
                    </span>
                  </label>
                );
              })}
            </div>
          </section>
        )}

        {/* 1d. DSpark Speculators & Drafters */}
        {dsparkGroups.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Sparkles className="size-4 text-zinc-400" strokeWidth={1.75} />
                <h2 className="text-sm font-medium text-zinc-100">DSpark speculators</h2>
                <Badge variant="outline" className="font-mono text-[10px]">
                  dspark
                </Badge>
              </div>
              <span className="text-xs text-zinc-500 tabular-nums">{dsparkGroups.length}</span>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {dsparkGroups.map((d) => {
                const checked = selection.all_files || (selection.components ?? []).includes(d.key);
                return (
                  <label
                    key={d.key}
                    className={cn(
                      "flex cursor-pointer items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5 transition-[background-color,border-color]",
                      checked
                        ? "border-white/30 bg-white/[0.065]"
                        : "border-white/[0.08] bg-white/[0.015] hover:border-white/[0.16] hover:bg-white/[0.035]",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          updateSpec({
                            all_files: false,
                            components: toggleInList(selection.components, d.key),
                          })
                        }
                      />
                      <div className="min-w-0">
                        <span className="block truncate font-mono text-[13px] font-medium text-zinc-100">
                          dspark-{d.label}
                        </span>
                        <span className="text-[11px] text-zinc-500">
                          {d.files.length} {d.files.length === 1 ? "file" : "files"}
                        </span>
                      </div>
                    </div>
                    <span className="shrink-0 font-mono text-xs text-zinc-300 tabular-nums">
                      {formatBytes(d.total_size)}
                    </span>
                  </label>
                );
              })}
            </div>
          </section>
        )}

        {/* 2. Engram / PLE Tables */}
        {engrams.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Layers className="size-4 text-zinc-400" strokeWidth={1.75} />
                <h2 className="text-sm font-medium text-zinc-100">Engram / PLE tables</h2>
                <Badge variant="outline" className="font-mono text-[10px]">
                  --ple
                </Badge>
              </div>
              <span className="text-xs text-zinc-500 tabular-nums">{engrams.length}</span>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {engrams.map((e) => {
                const checked =
                  selection.all_files || (selection.engram_quants ?? []).includes(e.name);
                return (
                  <label
                    key={e.name}
                    className={cn(
                      "flex cursor-pointer items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5 transition-[background-color,border-color]",
                      checked
                        ? "border-white/30 bg-white/[0.065]"
                        : "border-white/[0.08] bg-white/[0.015] hover:border-white/[0.16] hover:bg-white/[0.035]",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          updateSpec({
                            all_files: false,
                            engram_quants: toggleInList(selection.engram_quants, e.name),
                          })
                        }
                      />
                      <div className="min-w-0">
                        <span className="block truncate font-mono text-[13px] font-medium text-zinc-100">
                          engram-{e.name}
                        </span>
                        <span className="text-[11px] text-zinc-500">
                          {e.files.length} {e.files.length === 1 ? "file" : "files"}
                        </span>
                      </div>
                    </div>
                    <span className="shrink-0 font-mono text-xs text-zinc-300 tabular-nums">
                      {formatBytes(e.total_size)}
                    </span>
                  </label>
                );
              })}
            </div>
          </section>
        )}

        {/* 3. Multimodal Projectors (mmproj) */}
        {mmprojs.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Eye className="size-4 text-zinc-400" strokeWidth={1.75} />
                <h2 className="text-sm font-medium text-zinc-100">Multimodal projectors</h2>
              </div>
              <span className="text-xs text-zinc-500 tabular-nums">{mmprojs.length}</span>
            </div>

            <div className="grid grid-cols-1 gap-2">
              {mmprojs.map((m) => {
                const list = selection.mmproj_files ?? [];
                const checked =
                  selection.all_files || list.includes("*") || list.includes(m.path);
                return (
                  <label
                    key={m.path}
                    className={cn(
                      "flex cursor-pointer items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5 transition-[background-color,border-color]",
                      checked
                        ? "border-white/30 bg-white/[0.065]"
                        : "border-white/[0.08] bg-white/[0.015] hover:border-white/[0.16]",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() => {
                          const base = list.includes("*") ? mmprojs.map((x) => x.path) : list;
                          updateSpec({
                            all_files: false,
                            mmproj_files: toggleInList(base, m.path),
                          });
                        }}
                      />
                      <span className="truncate font-mono text-xs text-zinc-100">{m.path}</span>
                    </div>
                    <span className="shrink-0 font-mono text-xs text-zinc-400 tabular-nums">
                      {formatBytes(m.size)}
                    </span>
                  </label>
                );
              })}
            </div>
          </section>
        )}

        {/* 4. Model Components */}
        {components.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <FileCode2 className="size-4 text-zinc-400" strokeWidth={1.75} />
                <h2 className="text-sm font-medium text-zinc-100">Model components</h2>
              </div>
              <span className="text-xs text-zinc-500 tabular-nums">{components.length}</span>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {components.map((c) => {
                const checked =
                  selection.all_files || (selection.components ?? []).includes(c.key);
                return (
                  <label
                    key={c.key}
                    className={cn(
                      "flex cursor-pointer items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5 transition-[background-color,border-color]",
                      checked
                        ? "border-white/30 bg-white/[0.065]"
                        : "border-white/[0.08] bg-white/[0.015] hover:border-white/[0.16]",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          updateSpec({
                            all_files: false,
                            components: toggleInList(selection.components, c.key),
                          })
                        }
                      />
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="truncate text-sm font-medium text-zinc-100">
                            {c.label}
                          </span>
                          <Badge variant="outline" className="font-mono text-[10px]">
                            {c.category}
                          </Badge>
                        </div>
                        <span className="text-[11px] text-zinc-500">{c.files.length} files</span>
                      </div>
                    </div>
                    <span className="shrink-0 font-mono text-xs text-zinc-400 tabular-nums">
                      {formatBytes(c.total_size)}
                    </span>
                  </label>
                );
              })}
            </div>
          </section>
        )}

        {/* 5. Dataset Configs & Splits */}
        {datasetsByConfig.length > 0 && (
          <section className="space-y-3 border-t border-white/[0.08] pt-6">
            <div className="flex items-center gap-2">
              <Database className="size-4 text-zinc-400" strokeWidth={1.75} />
              <h2 className="text-sm font-medium text-zinc-100">Dataset configs and splits</h2>
            </div>

            <div className="space-y-3">
              {datasetsByConfig.map(([configName, splits]) => {
                const cfgSelected =
                  selection.all_files || (selection.dataset_configs ?? []).includes(configName);
                return (
                  <div
                    key={configName}
                    className="rounded-lg border border-white/[0.08] bg-white/[0.015] p-3.5"
                  >
                    <label className="inline-flex cursor-pointer items-center gap-2.5">
                      <Checkbox
                        checked={cfgSelected}
                        onCheckedChange={() =>
                          updateSpec({
                            all_files: false,
                            dataset_configs: toggleInList(selection.dataset_configs, configName),
                          })
                        }
                      />
                      <span className="font-mono text-xs font-medium text-zinc-100">
                        {configName}
                      </span>
                    </label>
                    <div className="mt-3 grid grid-cols-1 gap-2 sm:grid-cols-3">
                      {splits.map((s) => {
                        const splitChecked =
                          cfgSelected || (selection.dataset_splits ?? []).includes(s.split);
                        return (
                          <label
                            key={`${configName}:${s.split}`}
                            className={cn(
                              "flex cursor-pointer items-center justify-between gap-2 rounded-md border px-2.5 py-2 text-xs",
                              splitChecked
                                ? "border-white/30 bg-white/[0.065]"
                                : "border-white/[0.08] bg-white/[0.015]",
                            )}
                          >
                            <span className="flex items-center gap-2">
                              <Checkbox
                                checked={splitChecked}
                                onCheckedChange={() =>
                                  updateSpec({
                                    all_files: false,
                                    dataset_splits: toggleInList(selection.dataset_splits, s.split),
                                  })
                                }
                              />
                              <span className="font-mono text-zinc-200">{s.split}</span>
                            </span>
                            <span className="font-mono text-[11px] text-zinc-400 tabular-nums">
                              {formatBytes(s.total_size)}
                            </span>
                          </label>
                        );
                      })}
                    </div>
                  </div>
                );
              })}
            </div>
          </section>
        )}

        {/* 6. Essential Metadata */}
        {metadataFiles.length > 0 && (
          <section className="border-t border-white/[0.08] pt-5">
            <label className="flex cursor-pointer items-center justify-between gap-4">
              <span className="flex items-center gap-2.5 text-sm text-zinc-200">
                <Checkbox
                  checked={selection.all_files || selection.include_meta}
                  onCheckedChange={(v) => updateSpec({ include_meta: Boolean(v) })}
                />
                <FileText className="size-4 text-zinc-400" strokeWidth={1.75} />
                <span>Essential metadata</span>
                <span className="text-xs text-zinc-500">
                  README, config, tokenizer ({metadataFiles.length} files)
                </span>
              </span>
              <span className="shrink-0 font-mono text-xs text-zinc-400 tabular-nums">
                {formatBytes(tree.metadata_size)}
              </span>
            </label>
          </section>
        )}

        {/* 7. Advanced: File Tree & Include / Exclude Globs */}
        <section className="border-t border-white/[0.08] pt-5">
          <button
            type="button"
            onClick={() => setAdvancedOpen((v) => !v)}
            className="flex w-full cursor-pointer items-center justify-between text-left"
          >
            <span className="flex items-center gap-2 text-sm font-medium text-zinc-200">
              <SlidersHorizontal className="size-4 text-zinc-400" strokeWidth={1.75} />
              Advanced file tree and globs
            </span>
            <span className="flex items-center gap-2 text-xs text-zinc-400 tabular-nums">
              {resolved.fileCount} of {totalFiles} selected
              {advancedOpen || !hasStructuredGroups ? (
                <ChevronDown className="size-4" strokeWidth={1.75} />
              ) : (
                <ChevronRight className="size-4" strokeWidth={1.75} />
              )}
            </span>
          </button>

          {(advancedOpen || !hasStructuredGroups) && (
            <div className="mt-4 space-y-4">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="sel-include-globs" className="text-xs text-zinc-400">
                    Include globs
                  </Label>
                  <Input
                    id="sel-include-globs"
                    value={includeGlobsText}
                    onChange={(e) => {
                      setIncludeGlobsText(e.target.value);
                      updateSpec({ include_globs: parseGlobText(e.target.value) });
                    }}
                    placeholder="*.json, engram/*.gguf_file"
                    className="h-8 font-mono text-xs"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="sel-exclude-globs" className="text-xs text-zinc-400">
                    Exclude globs
                  </Label>
                  <Input
                    id="sel-exclude-globs"
                    value={excludeGlobsText}
                    onChange={(e) => {
                      setExcludeGlobsText(e.target.value);
                      updateSpec({ exclude_globs: parseGlobText(e.target.value) });
                    }}
                    placeholder="*imatrix*, *.onnx"
                    className="h-8 font-mono text-xs"
                  />
                </div>
              </div>

              <div className="flex flex-col gap-2 sm:flex-row">
                <div className="relative flex-1">
                  <Search
                    className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-zinc-500"
                    strokeWidth={1.75}
                  />
                  <Input
                    value={treeFilter}
                    onChange={(e) => setTreeFilter(e.target.value)}
                    placeholder="Filter paths..."
                    className="h-8 pl-8 font-mono text-xs"
                  />
                </div>
                <Select value={categoryFilter} onValueChange={setCategoryFilter}>
                  <SelectTrigger className="h-8 w-full text-xs sm:w-44">
                    <SelectValue placeholder="Category" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">All categories</SelectItem>
                    <SelectItem value="gguf_weight">gguf_weight</SelectItem>
                    <SelectItem value="gguf_engram">gguf_engram</SelectItem>
                    <SelectItem value="basalt">basalt</SelectItem>
                    <SelectItem value="strata">strata</SelectItem>
                    <SelectItem value="dspark">dspark</SelectItem>
                    <SelectItem value="mmproj">mmproj</SelectItem>
                    <SelectItem value="vision">vision</SelectItem>
                    <SelectItem value="audio">audio</SelectItem>
                    <SelectItem value="safetensors">safetensors</SelectItem>
                    <SelectItem value="dataset_data">dataset_data</SelectItem>
                    <SelectItem value="metadata">metadata</SelectItem>
                    <SelectItem value="other">other</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="max-h-80 divide-y divide-white/[0.05] overflow-y-auto rounded-lg border border-white/[0.08] bg-[#0c0c0f]">
                {filteredTreeFiles.map((f) => {
                  const checked = resolved.selectedSet.has(f.path);
                  return (
                    <label
                      key={f.path}
                      className="flex cursor-pointer items-center justify-between gap-3 px-3 py-2 text-xs hover:bg-white/[0.03]"
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <Checkbox
                          checked={checked}
                          onCheckedChange={() => toggleFileExplicit(f.path)}
                        />
                        <span className="truncate font-mono text-zinc-200">{f.path}</span>
                      </span>
                      <span className="flex shrink-0 items-center gap-2.5">
                        <Badge variant="outline" className="px-1.5 py-0 font-mono text-[10px]">
                          {f.category}
                        </Badge>
                        <span className="w-20 text-right font-mono text-[11px] text-zinc-400 tabular-nums">
                          {formatBytes(f.size)}
                        </span>
                      </span>
                    </label>
                  );
                })}
                {filteredTreeFiles.length === 0 && (
                  <p className="py-6 text-center text-xs text-zinc-500">
                    No files match this filter.
                  </p>
                )}
              </div>
            </div>
          )}
        </section>
      </div>

      {/* Right Sticky Frosted Glass Mirror Plan Rail */}
      <aside className="glass space-y-5 rounded-2xl p-5 lg:sticky lg:top-20">
        <div className="space-y-1">
          <p className="text-xs font-medium text-zinc-400">Mirror plan</p>
          <div className="flex items-baseline justify-between gap-2">
            <span className="text-3xl font-semibold tracking-tight text-zinc-50 tabular-nums">
              {formatBytes(resolved.totalSize)}
            </span>
            <span className="text-xs text-zinc-400 tabular-nums">
              {resolved.fileCount} of {totalFiles} files
            </span>
          </div>
        </div>

        {/* Composition Bar & Breakdown */}
        {resolved.totalSize > 0 && (
          <div className="space-y-2.5">
            <div className="flex h-1.5 w-full overflow-hidden rounded-full bg-white/[0.08]">
              {breakdownRows.map((row) => (
                <div
                  key={row.label}
                  className={cn("h-full", row.color)}
                  style={{
                    width: `${Math.max(2, (row.bytes / resolved.totalSize) * 100)}%`,
                  }}
                />
              ))}
            </div>
            <div className="space-y-1.5">
              {breakdownRows.map((row) => (
                <div key={row.label} className="flex items-center justify-between text-xs">
                  <span className="flex items-center gap-2 text-zinc-400">
                    <span className={cn("size-1.5 rounded-full", row.color)} />
                    {row.label}
                  </span>
                  <span className="font-mono text-zinc-300 tabular-nums">
                    {formatBytes(row.bytes)}
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}

        {/* Selected Chips */}
        {selectedQuantsSummary.length > 0 && (
          <div className="flex flex-wrap gap-1.5 border-t border-white/[0.08] pt-4">
            {selectedQuantsSummary.slice(0, 6).map((label) => (
              <Badge key={label} variant="secondary" className="font-mono text-[11px]">
                {label}
              </Badge>
            ))}
            {selectedQuantsSummary.length > 6 && (
              <Badge variant="outline" className="text-[11px]">
                +{selectedQuantsSummary.length - 6} more
              </Badge>
            )}
          </div>
        )}

        {/* Schedule Picker */}
        <div className="space-y-2 border-t border-white/[0.08] pt-4">
          <Label className="text-xs text-zinc-400">Refresh schedule</Label>
          <Select value={scheduleSelectValue} onValueChange={handleScheduleSelect}>
            <SelectTrigger className="h-9 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={OFF_SCHEDULE}>Manual only</SelectItem>
              <SelectItem value="default">Global default</SelectItem>
              {SCHEDULE_PRESETS.filter((p) => p.value !== "").map((p) => (
                <SelectItem key={p.value} value={p.value}>
                  {p.label}
                </SelectItem>
              ))}
              <SelectItem value={CUSTOM_SCHEDULE}>Custom cron...</SelectItem>
            </SelectContent>
          </Select>
          {customCronMode && syncEnabled && (
            <Input
              value={scheduleCron}
              onChange={(e) => onScheduleChange(e.target.value, true)}
              placeholder="0 3 * * 0"
              className="h-8 font-mono text-xs"
            />
          )}
        </div>

        {/* Extra Repo Detail Policy Options */}
        {(showDetachOption || showAllowPullThroughOption) && (
          <div className="space-y-3 border-t border-white/[0.08] pt-4">
            {showAllowPullThroughOption && (
              <label className="flex cursor-pointer items-start gap-2.5 text-xs leading-relaxed text-zinc-300">
                <Checkbox
                  checked={allowPullThroughUnselected}
                  onCheckedChange={(v) => onAllowPullThroughUnselectedChange?.(Boolean(v))}
                  className="mt-0.5"
                />
                <span>Allow pull-through to cache unselected files on demand.</span>
              </label>
            )}
            {showDetachOption && (
              <label className="flex cursor-pointer items-start gap-2.5 text-xs leading-relaxed text-zinc-300">
                <Checkbox
                  checked={detachDeselected}
                  onCheckedChange={(v) => onDetachDeselectedChange?.(Boolean(v))}
                  className="mt-0.5"
                />
                <span>Detach deselected local blobs so storage GC can reclaim space.</span>
              </label>
            )}
          </div>
        )}

        {/* Primary Action */}
        <div className="space-y-2 border-t border-white/[0.08] pt-4">
          <Button
            type="button"
            size="lg"
            disabled={submitting || resolved.fileCount === 0}
            onClick={onSubmit}
            className="w-full"
          >
            {submitting ? "Working..." : submitLabel}
          </Button>
          {secondaryAction && (
            <Button
              type="button"
              variant="secondary"
              size="default"
              disabled={secondaryAction.loading}
              onClick={secondaryAction.onClick}
              className="w-full"
            >
              {secondaryAction.label}
            </Button>
          )}
          {resolved.fileCount === 0 && (
            <p className="text-center text-xs text-zinc-500">
              Select at least one file or quantization to continue.
            </p>
          )}
        </div>
      </aside>
    </div>
  );
}
