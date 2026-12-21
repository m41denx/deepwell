import { motion, useReducedMotion } from "motion/react";

export type BadgeVariant =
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
  | "canceled"
  | "curated"
  | "pull_through";

interface BadgeStyle {
  label: string;
  classes: string;
  dotColor: string;
  pulse?: boolean;
}

const STYLES: Record<BadgeVariant, BadgeStyle> = {
  synced: {
    label: "Synced",
    classes: "border-[#3ec46d]/30 bg-[#3ec46d]/10 text-[#3ec46d]",
    dotColor: "bg-[#3ec46d]",
  },
  present: {
    label: "Present",
    classes: "border-[#3ec46d]/30 bg-[#3ec46d]/10 text-[#3ec46d]",
    dotColor: "bg-[#3ec46d]",
  },
  completed: {
    label: "Completed",
    classes: "border-[#3ec46d]/30 bg-[#3ec46d]/10 text-[#3ec46d]",
    dotColor: "bg-[#3ec46d]",
  },
  syncing: {
    label: "Syncing",
    classes: "border-[#5b9cf3]/30 bg-[#5b9cf3]/10 text-[#5b9cf3]",
    dotColor: "bg-[#5b9cf3]",
    pulse: true,
  },
  downloading: {
    label: "Downloading",
    classes: "border-[#5b9cf3]/30 bg-[#5b9cf3]/10 text-[#5b9cf3]",
    dotColor: "bg-[#5b9cf3]",
    pulse: true,
  },
  running: {
    label: "Running",
    classes: "border-[#5b9cf3]/30 bg-[#5b9cf3]/10 text-[#5b9cf3]",
    dotColor: "bg-[#5b9cf3]",
    pulse: true,
  },
  queued: {
    label: "Queued",
    classes: "border-[#5b9cf3]/25 bg-[#5b9cf3]/10 text-[#5b9cf3]",
    dotColor: "bg-[#5b9cf3]",
    pulse: true,
  },
  pull_through: {
    label: "Pull-Through",
    classes: "border-[#5b9cf3]/30 bg-[#5b9cf3]/10 text-[#5b9cf3]",
    dotColor: "bg-[#5b9cf3]",
  },
  partial: {
    label: "Partial",
    classes: "border-[#eab308]/30 bg-[#eab308]/10 text-[#eab308]",
    dotColor: "bg-[#eab308]",
  },
  pending: {
    label: "Pending",
    classes: "border-white/15 bg-white/[0.05] text-zinc-300",
    dotColor: "bg-zinc-400",
  },
  upstream_gone: {
    label: "Upstream Gone",
    classes: "border-[#eab308]/35 bg-[#eab308]/12 text-[#eab308]",
    dotColor: "bg-[#eab308]",
  },
  upstream_restricted: {
    label: "Restricted",
    classes: "border-[#eab308]/35 bg-[#eab308]/12 text-[#eab308]",
    dotColor: "bg-[#eab308]",
  },
  soft_takedown_review: {
    label: "Takedown Review",
    classes: "border-[#eab308]/40 bg-[#eab308]/15 text-[#eab308]",
    dotColor: "bg-[#eab308]",
    pulse: true,
  },
  error: {
    label: "Error",
    classes: "border-[#ef4d4d]/35 bg-[#ef4d4d]/10 text-[#ef4d4d]",
    dotColor: "bg-[#ef4d4d]",
  },
  failed: {
    label: "Failed",
    classes: "border-[#ef4d4d]/35 bg-[#ef4d4d]/10 text-[#ef4d4d]",
    dotColor: "bg-[#ef4d4d]",
  },
  canceled: {
    label: "Canceled",
    classes: "border-white/15 bg-white/[0.04] text-zinc-400",
    dotColor: "bg-zinc-500",
  },
  remote: {
    label: "Remote",
    classes: "border-white/12 bg-white/[0.03] text-zinc-400",
    dotColor: "bg-zinc-500",
  },
  curated: {
    label: "Curated",
    classes: "border-white/15 bg-white/[0.05] text-zinc-200",
    dotColor: "bg-zinc-200",
  },
};

export interface StatusBadgeProps {
  status: string;
  label?: string;
  size?: "sm" | "md";
  hideDot?: boolean;
  className?: string;
}

export function StatusBadge({
  status,
  label,
  size = "sm",
  hideDot = false,
  className = "",
}: StatusBadgeProps) {
  const reducedMotion = useReducedMotion();
  const style = STYLES[status as BadgeVariant] ?? {
    label: status.replace(/_/g, " "),
    classes: "border-white/15 bg-white/[0.05] text-zinc-300",
    dotColor: "bg-zinc-400",
  };

  const sizeClass =
    size === "md" ? "px-2.5 py-1 text-xs gap-2" : "px-2 py-0.5 text-[11px] gap-1.5";

  return (
    <span
      className={`inline-flex items-center rounded-full border font-mono font-medium tracking-tight whitespace-nowrap ${style.classes} ${sizeClass} ${className}`}
    >
      {!hideDot && (
        <span className="relative flex size-1.5 shrink-0 items-center justify-center">
          {style.pulse && !reducedMotion && (
            <motion.span
              className={`absolute inset-0 rounded-full ${style.dotColor}`}
              initial={{ scale: 1, opacity: 0.7 }}
              animate={{ scale: [1, 2.2, 2.2], opacity: [0.7, 0, 0] }}
              transition={{
                duration: 1.8,
                times: [0, 0.7, 1],
                repeat: Infinity,
                ease: "easeInOut",
              }}
            />
          )}
          <span className={`relative size-1.5 rounded-full ${style.dotColor}`} />
        </span>
      )}
      <span>{label ?? style.label}</span>
    </span>
  );
}
