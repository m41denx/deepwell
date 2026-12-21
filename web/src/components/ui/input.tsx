import * as React from "react";
import { cn } from "@/lib/utils";

function Input({ className, type, ...props }: React.ComponentProps<"input">) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        "flex h-9 w-full min-w-0 rounded-lg border border-white/10 bg-white/[0.03] px-3 py-1.5 text-sm text-zinc-100 shadow-[inset_0_1px_0_0_rgba(255,255,255,0.04)] transition-[color,border-color,background-color,box-shadow] outline-none placeholder:text-zinc-500 selection:bg-white/20 selection:text-white hover:border-white/16 focus-visible:border-white/28 focus-visible:bg-white/[0.045] focus-visible:ring-2 focus-visible:ring-white/15 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-[#ef4d4d]/60 aria-invalid:ring-2 aria-invalid:ring-[#ef4d4d]/20",
        className,
      )}
      {...props}
    />
  );
}

export { Input };
