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
  | "completed"
  | "canceled";

interface StatusConfig {
  label: string;
  variant: NonNullable<BadgeProps["variant"]>;
  dot: string;
}

const STATUS_MAP: Record<KnownStatus, StatusConfig> = {
  synced: { label: "Synced", variant: "success", dot: "bg-[#3ec46d]" },
  present: { label: "Present", variant: "success", dot: "bg-[#3ec46d]" },
  completed: { label: "Completed", variant: "success", dot: "bg-[#3ec46d]" },
  syncing: { label: "Syncing", variant: "info", dot: "bg-[#5b9cf3]" },
  running: { label: "Running", variant: "info", dot: "bg-[#5b9cf3]" },
  downloading: { label: "Downloading", variant: "info", dot: "bg-[#5b9cf3]" },
  queued: { label: "Queued", variant: "info", dot: "bg-[#5b9cf3]" },
  partial: { label: "Partial", variant: "warning", dot: "bg-[#eab308]" },
  upstream_gone: { label: "Upstream Gone", variant: "warning", dot: "bg-[#eab308]" },
  upstream_restricted: { label: "Restricted", variant: "warning", dot: "bg-[#eab308]" },
  soft_takedown_review: { label: "Takedown Review", variant: "warning", dot: "bg-[#eab308]" },
  error: { label: "Error", variant: "destructive", dot: "bg-[#ef4d4d]" },
  failed: { label: "Failed", variant: "destructive", dot: "bg-[#ef4d4d]" },
  pending: { label: "Pending", variant: "secondary", dot: "bg-zinc-400" },
  remote: { label: "Remote", variant: "outline", dot: "bg-zinc-500" },
  canceled: { label: "Canceled", variant: "outline", dot: "bg-zinc-500" },
};

interface StatusBadgeProps {
  status: string;
  label?: string;
  className?: string;
}

export function StatusBadge({ status, label, className }: StatusBadgeProps) {
  const key = status.toLowerCase() as KnownStatus;
  const cfg = STATUS_MAP[key] ?? {
    label: status || "Unknown",
    variant: "secondary" as const,
    dot: "bg-zinc-400",
  };

  return (
    <Badge variant={cfg.variant} className={cn("gap-1.5", className)}>
      <span className={cn("size-1.5 shrink-0 rounded-full", cfg.dot)} aria-hidden="true" />
      <span>{label ?? cfg.label}</span>
    </Badge>
  );
}
