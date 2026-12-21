import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const badgeVariants = cva(
  "inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium whitespace-nowrap",
  {
    variants: {
      variant: {
        default: "border-white/15 bg-white/10 text-zinc-100",
        secondary: "border-white/10 bg-white/[0.045] text-zinc-300",
        outline: "border-white/10 bg-transparent text-zinc-400",
        success: "border-[#3ec46d]/25 bg-[#3ec46d]/10 text-[#3ec46d]",
        info: "border-[#5b9cf3]/25 bg-[#5b9cf3]/10 text-[#5b9cf3]",
        warning: "border-[#eab308]/25 bg-[#eab308]/10 text-[#eab308]",
        destructive: "border-[#ef4d4d]/25 bg-[#ef4d4d]/10 text-[#ef4d4d]",
      },
    },
    defaultVariants: {
      variant: "secondary",
    },
  },
);

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

function Badge({ className, variant, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />;
}

export { Badge, badgeVariants };
