import { cn } from "@/lib/utils";

interface RepoNameProps {
  repoId: string;
  className?: string;
  size?: "sm" | "md" | "lg";
}

export function RepoName({ repoId, className, size = "md" }: RepoNameProps) {
  const slashIdx = repoId.indexOf("/");
  const namespace = slashIdx > 0 ? repoId.slice(0, slashIdx) : null;
  const name = slashIdx > 0 ? repoId.slice(slashIdx + 1) : repoId;

  const sizeClasses =
    size === "lg"
      ? "text-xl sm:text-2xl tracking-tight"
      : size === "sm"
        ? "text-[13px]"
        : "text-sm";

  return (
    <span
      className={cn(
        "inline-flex max-w-full min-w-0 items-baseline gap-1 overflow-hidden font-medium",
        sizeClasses,
        className,
      )}
    >
      {namespace && (
        <>
          <span className="shrink-0 font-normal text-zinc-400">{namespace}</span>
          <span className="shrink-0 text-zinc-600" aria-hidden="true">
            /
          </span>
        </>
      )}
      <span className="min-w-0 truncate text-ellipsis text-zinc-100">{name}</span>
    </span>
  );
}
