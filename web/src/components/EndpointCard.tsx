import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

interface EndpointCardProps {
  publicUrl?: string;
  className?: string;
}

export function EndpointCard({ publicUrl, className }: EndpointCardProps) {
  const [copied, setCopied] = useState(false);

  const resolvedUrl =
    (publicUrl && publicUrl.trim()) ||
    (typeof window !== "undefined" ? window.location.origin : "");

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(`export HF_ENDPOINT=${resolvedUrl}`);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard API unavailable
    }
  };

  return (
    <section className={cn("glass flex min-w-0 flex-col justify-between gap-4 rounded-xl p-5", className)}>
      <div className="min-w-0 space-y-3">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-xs font-medium text-zinc-300">Client endpoint</h2>
          <Badge variant="outline">HF compatible</Badge>
        </div>

        <div className="flex min-w-0 items-center justify-between gap-2 rounded-lg border border-white/[0.08] bg-[#09090b]/85 px-3 py-2">
          <code className="min-w-0 truncate font-mono text-xs text-zinc-100">{resolvedUrl}</code>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            onClick={() => void handleCopy()}
            title={`Copy export HF_ENDPOINT=${resolvedUrl}`}
          >
            {copied ? (
              <Check className="size-3.5 text-[#3ec46d]" strokeWidth={2} />
            ) : (
              <Copy className="size-3.5 text-zinc-400" strokeWidth={1.75} />
            )}
          </Button>
        </div>
      </div>

      <p className="text-xs leading-relaxed text-zinc-500">
        Export <code className="font-mono text-zinc-300">HF_ENDPOINT</code> for{" "}
        <code className="font-mono text-zinc-300">huggingface_hub</code>, vLLM, llama.cpp, or
        Unsloth Studio to pull mirrored artifacts locally.
      </p>
    </section>
  );
}
