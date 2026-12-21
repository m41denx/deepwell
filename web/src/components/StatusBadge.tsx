import { Badge, type BadgeProps } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

type KnownStatus =
  | "synced"
  | "syncing"
  | "partial"
  | "pending"
  | "upstream_gone"
  | "upstream_restricted"
  | "soft_takedown_review"
  | "error"
  | "present"
  | "remote"
  | "downloading"
  | "failed"
  | "queued"
  | "running"
  | "paused"
  | "completed"
  | "canceled";

interface StatusConfig {
  label: string;
  variant: NonNullable<BadgeProps["variant"]>;
  dot: string;
  text: string;
}

const STATUS_MAP: Record<KnownStatus, StatusConfig> = {
  synced: { label: "Synced", variant: "success", dot: "bg-[#3ec46d]", text: "text-zinc-200" },
  present: { label: "Stored", variant: "success", dot: "bg-[#3ec46d]", text: "text-zinc-200" },
  completed: { label: "Completed", variant: "success", dot: "bg-[#3ec46d]", text: "text-zinc-200" },
  syncing: { label: "Syncing", variant: "info", dot: "bg-[#5b9cf3]", text: "text-[#5b9cf3]" },
  running: { label: "Running", variant: "info", dot: "bg-[#5b9cf3]", text: "text-[#5b9cf3]" },
  downloading: { label: "Downloading", variant: "info", dot: "bg-[#5b9cf3]", text: "text-[#5b9cf3]" },
  queued: { label: "Queued", variant: "info", dot: "bg-[#5b9cf3]", text: "text-[#5b9cf3]" },
  paused: { label: "Paused", variant: "warning", dot: "bg-[#eab308]", text: "text-[#eab308]" },
  partial: { label: "Partial", variant: "warning", dot: "bg-[#eab308]", text: "text-[#eab308]" },
  upstream_gone: { label: "Preserved", variant: "warning", dot: "bg-[#eab308]", text: "text-[#eab308]" },
  upstream_restricted: { label: "Restricted", variant: "warning", dot: "bg-[#eab308]", text: "text-[#eab308]" },
  soft_takedown_review: { label: "Review required", variant: "warning", dot: "bg-[#eab308]", text: "text-[#eab308]" },
  error: { label: "Error", variant: "destructive", dot: "bg-[#ef4d4d]", text: "text-[#ef4d4d]" },
  failed: { label: "Failed", variant: "destructive", dot: "bg-[#ef4d4d]", text: "text-[#ef4d4d]" },
  pending: { label: "Pending", variant: "secondary", dot: "bg-zinc-400", text: "text-zinc-400" },
  remote: { label: "Remote", variant: "outline", dot: "bg-zinc-600", text: "text-zinc-500" },
  canceled: { label: "Canceled", variant: "outline", dot: "bg-zinc-600", text: "text-zinc-500" },
};

interface StatusBadgeProps {
  status: string;
  label?: string;
  appearance?: "pill" | "inline";
  className?: string;
}

export function StatusBadge({
  status,
  label,
  appearance = "pill",
  className,
}: StatusBadgeProps) {
  const key = status.toLowerCase() as KnownStatus;
  const cfg = STATUS_MAP[key] ?? {
    label: status || "Unknown",
    variant: "secondary" as const,
    dot: "bg-zinc-400",
    text: "text-zinc-400",
  };

  if (appearance === "inline") {
    return (
      <span
        className={cn(
          "inline-flex items-center gap-2 text-xs font-medium whitespace-nowrap",
          cfg.text,
          className,
        )}
      >
        <span className={cn("size-1.5 shrink-0 rounded-full", cfg.dot)} aria-hidden="true" />
        <span>{label ?? cfg.label}</span>
      </span>
    );
  }

  return (
    <Badge variant={cfg.variant} className={cn("gap-1.5", className)}>
      <span className={cn("size-1.5 shrink-0 rounded-full", cfg.dot)} aria-hidden="true" />
      <span>{label ?? cfg.label}</span>
    </Badge>
  );
}
