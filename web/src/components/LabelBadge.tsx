import { cn } from "@/lib/utils";
import type { Label as RepoLabel } from "@/lib/api";

export const LABEL_COLORS = [
  { id: "zinc", label: "Zinc", dot: "bg-zinc-400", pill: "border-white/15 bg-white/[0.05] text-zinc-300" },
  { id: "blue", label: "Blue", dot: "bg-[#5b9cf3]", pill: "border-[#5b9cf3]/30 bg-[#5b9cf3]/10 text-[#89b9f7]" },
  { id: "green", label: "Green", dot: "bg-[#3ec46d]", pill: "border-[#3ec46d]/30 bg-[#3ec46d]/10 text-[#6fd893]" },
  { id: "amber", label: "Amber", dot: "bg-[#eab308]", pill: "border-[#eab308]/30 bg-[#eab308]/10 text-[#f3ca4d]" },
  { id: "red", label: "Red", dot: "bg-[#ef4d4d]", pill: "border-[#ef4d4d]/30 bg-[#ef4d4d]/10 text-[#f47b7b]" },
  { id: "purple", label: "Purple", dot: "bg-[#a78bfa]", pill: "border-[#a78bfa]/30 bg-[#a78bfa]/10 text-[#c4b5fd]" },
  { id: "cyan", label: "Cyan", dot: "bg-[#22d3ee]", pill: "border-[#22d3ee]/30 bg-[#22d3ee]/10 text-[#67e8f9]" },
  { id: "pink", label: "Pink", dot: "bg-[#f472b6]", pill: "border-[#f472b6]/30 bg-[#f472b6]/10 text-[#f9a8d4]" },
] as const;

export function getLabelColorStyle(color?: string) {
  return LABEL_COLORS.find((c) => c.id === color) ?? LABEL_COLORS[0];
}

export function LabelBadge({
  label,
  className,
}: {
  label: Pick<RepoLabel, "name" | "color" | "description">;
  className?: string;
}) {
  const style = getLabelColorStyle(label.color);
  return (
    <span
      title={label.description || label.name}
      className={cn(
        "inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium whitespace-nowrap",
        style.pill,
        className,
      )}
    >
      <span className={cn("size-1.5 rounded-full", style.dot)} aria-hidden="true" />
      {label.name}
    </span>
  );
}
