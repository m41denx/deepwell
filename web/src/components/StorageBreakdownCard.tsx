import type { StorageBreakdown } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";

interface StorageBreakdownCardProps {
  storage?: StorageBreakdown | null;
  loading?: boolean;
  compact?: boolean;
  className?: string;
}

export function StorageBreakdownCard({
  storage,
  loading = false,
  compact = false,
  className,
}: StorageBreakdownCardProps) {
  const isLocalDisk = Boolean(storage?.disk_available && storage.disk_total_bytes > 0);
  const modelsBytes = storage?.models_bytes ?? 0;
  const datasetsBytes = storage?.datasets_bytes ?? 0;
  const otherBytes = storage?.other_bytes ?? 0;
  const freeBytes = storage?.disk_free_bytes ?? 0;
  const totalBytes = isLocalDisk
    ? storage!.disk_total_bytes
    : Math.max(modelsBytes + datasetsBytes, 0);

  const segments = isLocalDisk
    ? [
        { key: "models", label: "Models", bytes: modelsBytes, bar: "bg-zinc-100", dot: "bg-zinc-100" },
        { key: "datasets", label: "Datasets", bytes: datasetsBytes, bar: "bg-[#5b9cf3]", dot: "bg-[#5b9cf3]" },
        { key: "other", label: "Other", bytes: otherBytes, bar: "bg-zinc-600", dot: "bg-zinc-600" },
        {
          key: "free",
          label: "Free",
          bytes: freeBytes,
          bar: "bg-transparent",
          dot: "bg-[#3ec46d]/75",
        },
      ]
    : [
        { key: "models", label: "Models", bytes: modelsBytes, bar: "bg-zinc-100", dot: "bg-zinc-100" },
        { key: "datasets", label: "Datasets", bytes: datasetsBytes, bar: "bg-[#5b9cf3]", dot: "bg-[#5b9cf3]" },
      ];

  const barSegments = segments.filter((s) => s.key !== "free" && s.bytes > 0 && totalBytes > 0);

  return (
    <section className={cn("glass flex flex-col justify-between gap-4 rounded-xl p-5", className)}>
      <div className="space-y-3">
        <div className="flex items-center justify-between gap-2">
          <div className="min-w-0">
            <h2 className="text-xs font-medium text-zinc-300">Disk storage</h2>
          </div>
          <Badge variant="outline">
            {storage?.storage_type === "s3" ? "S3 bucket" : "Local volume"}
          </Badge>
        </div>

        <div className="flex flex-wrap items-baseline justify-between gap-2">
          {loading ? (
            <div className="h-7 w-32 rounded bg-white/[0.06]" />
          ) : isLocalDisk ? (
            <>
              <span className="text-2xl font-semibold tracking-tight text-zinc-50 tabular-nums">
                {formatBytes(freeBytes)}{" "}
                <span className="text-sm font-normal text-zinc-400">free</span>
              </span>
              <span className="font-mono text-xs text-zinc-500 tabular-nums">
                {formatBytes(totalBytes)} total
              </span>
            </>
          ) : (
            <>
              <span className="text-2xl font-semibold tracking-tight text-zinc-50 tabular-nums">
                {formatBytes(totalBytes)}{" "}
                <span className="text-sm font-normal text-zinc-400">stored</span>
              </span>
              <span className="text-xs text-zinc-500">Object storage</span>
            </>
          )}
        </div>

        {/* Stacked Volume Composition Bar */}
        <div className="flex h-2 w-full overflow-hidden rounded-full bg-white/[0.07]">
          {barSegments.map((seg) => {
            const pct = (seg.bytes / totalBytes) * 100;
            return (
              <div
                key={seg.key}
                className={cn("h-full transition-[width] duration-300", seg.bar)}
                style={{ width: `${Math.max(pct, 0.8)}%` }}
                title={`${seg.label}: ${formatBytes(seg.bytes)}`}
              />
            );
          })}
        </div>
      </div>

      {/* Breakdown Legend */}
      <div
        className={cn(
          "grid grid-cols-2 gap-x-4 gap-y-2",
          !compact && "sm:grid-cols-4",
        )}
      >
        {segments.map((seg) => (
          <div key={seg.key} className="min-w-0 space-y-0.5">
            <div className="flex items-center gap-1.5 text-[11px] text-zinc-400">
              <span className={cn("size-1.5 shrink-0 rounded-full", seg.dot)} />
              <span className="truncate">{seg.label}</span>
            </div>
            <p className="pl-3 font-mono text-xs text-zinc-200 tabular-nums">
              {loading ? "—" : formatBytes(seg.bytes)}
            </p>
          </div>
        ))}
      </div>
    </section>
  );
}
