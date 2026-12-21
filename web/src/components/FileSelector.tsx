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
  RotateCcw,
  Search,
  SlidersHorizontal,
} from "lucide-react";
import type { ClassifiedTree, SelectionSpec } from "@/lib/api";
import { formatBytes, SCHEDULE_PRESETS } from "@/lib/format";
import { resolveSelection } from "@/lib/selection";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Separator } from "@/components/ui/separator";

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
  const components = tree.components ?? [];
  const datasets = tree.datasets ?? [];
  const metadataFiles = tree.metadata_files ?? [];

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
    components.length > 0 ||
    datasets.length > 0;

  return (
    <div className="space-y-4">
      {/* Top Selection Summary / All Files Toggle */}
      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-3 p-4">
          <div className="flex items-center gap-3">
            <Checkbox
              id="sel-all-files"
              checked={selection.all_files}
              onCheckedChange={(v) => toggleAllFiles(Boolean(v))}
            />
            <Label htmlFor="sel-all-files" className="cursor-pointer text-sm text-zinc-100">
              Select all files ({totalFiles} files · {formatBytes(tree.total_size)})
            </Label>
          </div>

          <div className="flex items-center gap-2">
            {((selection.explicit_add?.length ?? 0) > 0 ||
              (selection.explicit_remove?.length ?? 0) > 0) && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => updateSpec({ explicit_add: [], explicit_remove: [] })}
                className="h-7 text-xs text-zinc-400"
              >
                <RotateCcw className="size-3" strokeWidth={1.75} />
                Clear overrides
              </Button>
            )}
            <Badge variant="outline" className="tabular-nums">
              {resolved.fileCount} / {totalFiles} selected · {formatBytes(resolved.totalSize)}
            </Badge>
          </div>
        </CardContent>
      </Card>

      {/* 1. GGUF Quantizations */}
      {quants.length > 0 && (
        <Card>
          <CardHeader className="flex-row items-center justify-between space-y-0 pb-3">
            <CardTitle className="flex items-center gap-2">
              <Cpu className="size-4 text-zinc-400" strokeWidth={1.75} />
              GGUF Quantizations ({quants.length})
            </CardTitle>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="h-7 text-xs text-zinc-400"
              onClick={() => {
                const allNames = quants.map((q) => q.name);
                const allSelected = allNames.every((n) => selection.quants?.includes(n));
                updateSpec({ all_files: false, quants: allSelected ? [] : allNames });
              }}
            >
              {quants.every((q) => selection.quants?.includes(q.name))
                ? "Clear quants"
                : "Select all"}
            </Button>
          </CardHeader>
          <CardContent className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {quants.map((q) => {
              const checked = selection.all_files || (selection.quants ?? []).includes(q.name);
              return (
                <label
                  key={q.name}
                  className={cn(
                    "flex cursor-pointer items-start justify-between gap-2 rounded-lg border px-3 py-2.5 transition-colors",
                    checked
                      ? "border-white/25 bg-white/[0.06]"
                      : "border-white/[0.08] bg-white/[0.015] hover:border-white/16 hover:bg-white/[0.035]",
                  )}
                >
                  <div className="flex min-w-0 items-start gap-2.5">
                    <Checkbox
                      checked={checked}
                      onCheckedChange={() =>
                        updateSpec({
                          all_files: false,
                          quants: toggleInList(selection.quants, q.name),
                        })
                      }
                      className="mt-0.5"
                    />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-mono text-xs font-medium text-white">
                          {q.name}
                        </span>
                        {q.recommended && (
                          <Badge variant="success" className="px-1.5 py-0 text-[10px]">
                            Recommended
                          </Badge>
                        )}
                      </div>
                      <p className="mt-0.5 font-mono text-[11px] text-zinc-400 tabular-nums">
                        {q.shard_count > 1 ? `${q.shard_count} shards` : "1 file"} ·{" "}
                        {formatBytes(q.total_size)}
                      </p>
                    </div>
                  </div>
                </label>
              );
            })}
          </CardContent>
        </Card>
      )}

      {/* 2. Engram / PLE Tables */}
      {engrams.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2">
              <Layers className="size-4 text-zinc-400" strokeWidth={1.75} />
              Engram / PLE Tables ({engrams.length})
              <Badge variant="outline" className="font-mono text-[10px]">
                --ple
              </Badge>
            </CardTitle>
          </CardHeader>
          <CardContent className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {engrams.map((e) => {
              const checked =
                selection.all_files || (selection.engram_quants ?? []).includes(e.name);
              return (
                <label
                  key={e.name}
                  className={cn(
                    "flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors",
                    checked
                      ? "border-white/25 bg-white/[0.06]"
                      : "border-white/[0.08] bg-white/[0.015] hover:border-white/16 hover:bg-white/[0.035]",
                  )}
                >
                  <Checkbox
                    checked={checked}
                    onCheckedChange={() =>
                      updateSpec({
                        all_files: false,
                        engram_quants: toggleInList(selection.engram_quants, e.name),
                      })
                    }
                    className="mt-0.5"
                  />
                  <div className="min-w-0">
                    <span className="font-mono text-xs font-medium text-white">
                      engram-{e.name}
                    </span>
                    <p className="mt-0.5 truncate font-mono text-[11px] text-zinc-400 tabular-nums">
                      {e.files.length} {e.files.length === 1 ? "file" : "files"} ·{" "}
                      {formatBytes(e.total_size)}
                    </p>
                  </div>
                </label>
              );
            })}
          </CardContent>
        </Card>
      )}

      {/* 3. Multimodal Projectors (mmproj) */}
      {mmprojs.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2">
              <Eye className="size-4 text-zinc-400" strokeWidth={1.75} />
              Multimodal Projectors ({mmprojs.length})
            </CardTitle>
          </CardHeader>
          <CardContent className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {mmprojs.map((m) => {
              const list = selection.mmproj_files ?? [];
              const checked =
                selection.all_files || list.includes("*") || list.includes(m.path);
              return (
                <label
                  key={m.path}
                  className={cn(
                    "flex cursor-pointer items-center justify-between gap-2.5 rounded-lg border px-3 py-2.5 transition-colors",
                    checked
                      ? "border-white/25 bg-white/[0.06]"
                      : "border-white/[0.08] bg-white/[0.015] hover:border-white/16",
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
                    <span className="truncate font-mono text-xs text-white">{m.path}</span>
                  </div>
                  <span className="shrink-0 font-mono text-[11px] tabular-nums text-zinc-400">
                    {formatBytes(m.size)}
                  </span>
                </label>
              );
            })}
          </CardContent>
        </Card>
      )}

      {/* 4. Vision / Audio / Safetensors Components */}
      {components.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2">
              <FileCode2 className="size-4 text-zinc-400" strokeWidth={1.75} />
              Model Components ({components.length})
            </CardTitle>
          </CardHeader>
          <CardContent className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {components.map((c) => {
              const checked =
                selection.all_files || (selection.components ?? []).includes(c.key);
              return (
                <label
                  key={c.key}
                  className={cn(
                    "flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors",
                    checked
                      ? "border-white/25 bg-white/[0.06]"
                      : "border-white/[0.08] bg-white/[0.015] hover:border-white/16",
                  )}
                >
                  <Checkbox
                    checked={checked}
                    onCheckedChange={() =>
                      updateSpec({
                        all_files: false,
                        components: toggleInList(selection.components, c.key),
                      })
                    }
                    className="mt-0.5"
                  />
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate font-mono text-xs font-medium text-white">
                        {c.label}
                      </span>
                      <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                        {c.category}
                      </Badge>
                    </div>
                    <p className="mt-0.5 font-mono text-[11px] text-zinc-400 tabular-nums">
                      {c.files.length} files · {formatBytes(c.total_size)}
                    </p>
                  </div>
                </label>
              );
            })}
          </CardContent>
        </Card>
      )}

      {/* 5. Dataset Configs & Splits */}
      {datasetsByConfig.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2">
              <Database className="size-4 text-zinc-400" strokeWidth={1.75} />
              Dataset Configs &amp; Splits
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            {datasetsByConfig.map(([configName, splits]) => {
              const cfgSelected =
                selection.all_files || (selection.dataset_configs ?? []).includes(configName);
              return (
                <div
                  key={configName}
                  className="rounded-lg border border-white/[0.08] bg-white/[0.015] p-3"
                >
                  <div className="flex items-center gap-2.5">
                    <Checkbox
                      checked={cfgSelected}
                      onCheckedChange={() =>
                        updateSpec({
                          all_files: false,
                          dataset_configs: toggleInList(selection.dataset_configs, configName),
                        })
                      }
                    />
                    <span className="font-mono text-xs font-medium text-white">
                      config: {configName}
                    </span>
                  </div>
                  <div className="mt-2.5 grid grid-cols-1 gap-2 sm:grid-cols-3">
                    {splits.map((s) => {
                      const splitChecked =
                        cfgSelected || (selection.dataset_splits ?? []).includes(s.split);
                      return (
                        <label
                          key={`${configName}:${s.split}`}
                          className={cn(
                            "flex cursor-pointer items-center justify-between gap-2 rounded-md border px-2.5 py-1.5 text-xs",
                            splitChecked
                              ? "border-white/25 bg-white/[0.06]"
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
                          <span className="font-mono text-[11px] tabular-nums text-zinc-400">
                            {formatBytes(s.total_size)}
                          </span>
                        </label>
                      );
                    })}
                  </div>
                </div>
              );
            })}
          </CardContent>
        </Card>
      )}

      {/* 6. Essential Metadata */}
      {metadataFiles.length > 0 && (
        <Card>
          <CardContent className="flex items-center justify-between gap-3 p-4">
            <label className="flex cursor-pointer items-center gap-2.5">
              <Checkbox
                checked={selection.all_files || selection.include_meta}
                onCheckedChange={(v) => updateSpec({ include_meta: Boolean(v) })}
              />
              <span className="flex items-center gap-2 text-sm text-zinc-200">
                <FileText className="size-4 text-zinc-400" strokeWidth={1.75} />
                Essential metadata ({metadataFiles.length} files · {formatBytes(tree.metadata_size)})
              </span>
            </label>
            <span className="hidden font-mono text-[11px] text-zinc-500 sm:inline">
              README, config, tokenizer
            </span>
          </CardContent>
        </Card>
      )}

      {/* 7. Advanced: File Tree & Include / Exclude Globs */}
      <Card>
        <button
          type="button"
          onClick={() => setAdvancedOpen((v) => !v)}
          className="flex w-full cursor-pointer items-center justify-between px-5 py-3.5 text-left hover:bg-white/[0.02]"
        >
          <span className="flex items-center gap-2 text-sm font-medium text-zinc-200">
            <SlidersHorizontal className="size-4 text-zinc-400" strokeWidth={1.75} />
            Advanced: File tree &amp; include/exclude globs
          </span>
          <span className="flex items-center gap-2 font-mono text-xs text-zinc-400">
            {resolved.fileCount} of {totalFiles} selected
            {advancedOpen ? (
              <ChevronDown className="size-4" strokeWidth={1.75} />
            ) : (
              <ChevronRight className="size-4" strokeWidth={1.75} />
            )}
          </span>
        </button>

        {(advancedOpen || !hasStructuredGroups) && (
          <CardContent className="space-y-4 border-t border-white/[0.07] pt-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="sel-include-globs">Include globs (comma-separated)</Label>
                <Input
                  id="sel-include-globs"
                  value={includeGlobsText}
                  onChange={(e) => {
                    setIncludeGlobsText(e.target.value);
                    updateSpec({ include_globs: parseGlobText(e.target.value) });
                  }}
                  placeholder="e.g. *.json, engram/*.gguf_file"
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="sel-exclude-globs">Exclude globs (comma-separated)</Label>
                <Input
                  id="sel-exclude-globs"
                  value={excludeGlobsText}
                  onChange={(e) => {
                    setExcludeGlobsText(e.target.value);
                    updateSpec({ exclude_globs: parseGlobText(e.target.value) });
                  }}
                  placeholder="e.g. *imatrix*, *.onnx"
                  className="font-mono text-xs"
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
                  placeholder="Filter file tree..."
                  className="h-8 pl-8 font-mono text-xs"
                />
              </div>
              <Select value={categoryFilter} onValueChange={setCategoryFilter}>
                <SelectTrigger className="h-8 w-full font-mono text-xs sm:w-44">
                  <SelectValue placeholder="Category" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">All categories</SelectItem>
                  <SelectItem value="gguf_weight">gguf_weight</SelectItem>
                  <SelectItem value="gguf_engram">gguf_engram</SelectItem>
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

            <div className="max-h-72 divide-y divide-white/[0.05] overflow-y-auto rounded-lg border border-white/[0.08] bg-[#070709]">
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
                    <span className="flex shrink-0 items-center gap-2">
                      <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                        {f.category}
                      </Badge>
                      <span className="w-20 text-right font-mono text-[11px] tabular-nums text-zinc-400">
                        {formatBytes(f.size)}
                      </span>
                    </span>
                  </label>
                );
              })}
              {filteredTreeFiles.length === 0 && (
                <p className="py-6 text-center font-mono text-xs text-zinc-500">
                  No files match filter.
                </p>
              )}
            </div>
          </CardContent>
        )}
      </Card>

      {/* Extra Policy Options (Repo Detail edit mode) */}
      {(showDetachOption || showAllowPullThroughOption) && (
        <Card>
          <CardContent className="space-y-3 p-4">
            {showAllowPullThroughOption && (
              <label className="flex cursor-pointer items-start gap-2.5 text-xs text-zinc-300">
                <Checkbox
                  checked={allowPullThroughUnselected}
                  onCheckedChange={(v) => onAllowPullThroughUnselectedChange?.(Boolean(v))}
                  className="mt-0.5"
                />
                <span>
                  Allow pull-through to fetch unselected files on demand for this repository.
                </span>
              </label>
            )}
            {showDetachOption && (
              <label className="flex cursor-pointer items-start gap-2.5 text-xs text-zinc-300">
                <Checkbox
                  checked={detachDeselected}
                  onCheckedChange={(v) => onDetachDeselectedChange?.(Boolean(v))}
                  className="mt-0.5"
                />
                <span>
                  Detach local blobs for deselected files so Blob GC can reclaim their disk space.
                </span>
              </label>
            )}
          </CardContent>
        </Card>
      )}

      {/* Sticky Footer Action Bar */}
      <div className="sticky bottom-3 z-20 rounded-xl border border-white/15 bg-[#0d0d10]/95 shadow-[0_20px_50px_-15px_rgba(0,0,0,0.95)] backdrop-blur-xl">
        <div className="flex flex-wrap items-center justify-between gap-3 p-4">
          <div className="flex flex-wrap items-center gap-3">
            <div className="flex items-center gap-2">
              <Label className="text-zinc-400">Schedule</Label>
              <Select value={scheduleSelectValue} onValueChange={handleScheduleSelect}>
                <SelectTrigger className="h-8 w-44 text-xs">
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
                  className="h-8 w-32 font-mono text-xs"
                />
              )}
            </div>

            <Separator orientation="vertical" className="hidden h-5 sm:block" />

            <span className="font-mono text-xs tabular-nums text-zinc-300">
              {resolved.fileCount} files ·{" "}
              <strong className="text-white">{formatBytes(resolved.totalSize)}</strong>
            </span>
          </div>

          <div className="flex items-center gap-2">
            {secondaryAction && (
              <Button
                type="button"
                variant="secondary"
                size="sm"
                disabled={secondaryAction.loading}
                onClick={secondaryAction.onClick}
              >
                {secondaryAction.label}
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              disabled={submitting || resolved.fileCount === 0}
              onClick={onSubmit}
            >
              {submitting ? "Working..." : submitLabel}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
