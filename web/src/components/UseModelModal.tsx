import { useEffect, useMemo, useState } from "react";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { Check, Copy, Terminal, X } from "lucide-react";
import type { FileEntry } from "../lib/api";
import type { RepoKind } from "../lib/format";
import { buildUsageSnippets } from "../lib/snippets";

type SnippetTab = "llama" | "hf" | "vllm" | "unsloth";

export interface UseModelPanelProps {
  publicUrl: string;
  kind: RepoKind;
  repoId: string;
  revision?: string;
  files: FileEntry[];
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard API fallback
      const el = document.createElement("textarea");
      el.value = text;
      document.body.appendChild(el);
      el.select();
      document.execCommand("copy");
      document.body.removeChild(el);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    }
  };

  return (
    <button
      type="button"
      onClick={() => void handleCopy()}
      className="matte inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 font-mono text-[11px] text-zinc-300 cursor-pointer"
    >
      {copied ? (
        <>
          <Check className="size-3.5 text-[#3ec46d]" strokeWidth={2} />
          <span className="text-[#3ec46d]">Copied</span>
        </>
      ) : (
        <>
          <Copy className="size-3.5" strokeWidth={1.75} />
          <span>Copy</span>
        </>
      )}
    </button>
  );
}

export function UseModelPanel({
  publicUrl,
  kind,
  repoId,
  revision = "main",
  files,
}: UseModelPanelProps) {
  const resolvedUrl = publicUrl || (typeof window !== "undefined" ? window.location.origin : "http://localhost:8080");
  const snippets = useMemo(
    () =>
      buildUsageSnippets({
        publicUrl: resolvedUrl,
        kind,
        repoId,
        revision,
        files,
      }),
    [resolvedUrl, kind, repoId, revision, files],
  );

  const defaultTab: SnippetTab =
    kind === "dataset"
      ? "unsloth"
      : snippets.artifacts.primaryGGUF || snippets.artifacts.engramFile
        ? "llama"
        : "hf";

  const [activeTab, setActiveTab] = useState<SnippetTab>(defaultTab);

  const tabs: { id: SnippetTab; label: string; badge?: string }[] =
    kind === "dataset"
      ? [
          { id: "unsloth", label: "Python datasets" },
          { id: "hf", label: "HF CLI & Hub" },
        ]
      : [
          {
            id: "llama",
            label: "llama-server",
            badge: snippets.artifacts.engramFile ? "--ple" : undefined,
          },
          { id: "hf", label: "HF CLI & Python" },
          { id: "vllm", label: "vLLM" },
          { id: "unsloth", label: "Unsloth Studio" },
        ];

  return (
    <div className="space-y-4">
      {/* Detected artifact badges */}
      {kind === "model" &&
        (snippets.artifacts.primaryGGUF ||
          snippets.artifacts.engramFile ||
          snippets.artifacts.mmprojFile) && (
          <div className="flex flex-wrap items-center gap-2 rounded-xl border border-white/[0.08] bg-white/[0.02] px-3.5 py-2.5 text-xs">
            <span className="font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-500">
              Detected
            </span>
            {snippets.artifacts.primaryGGUF && (
              <span className="rounded-full border border-[#3ec46d]/25 bg-[#3ec46d]/10 px-2.5 py-0.5 font-mono text-[11px] text-[#3ec46d]">
                GGUF{snippets.artifacts.primaryGGUFIsSplit ? " (split shard 00001)" : ""}
              </span>
            )}
            {snippets.artifacts.engramFile && (
              <span className="rounded-full border border-[#5b9cf3]/30 bg-[#5b9cf3]/10 px-2.5 py-0.5 font-mono text-[11px] text-[#5b9cf3]">
                --ple {snippets.artifacts.engramFile.split("/").pop()}
              </span>
            )}
            {snippets.artifacts.mmprojFile && (
              <span className="rounded-full border border-white/15 bg-white/[0.06] px-2.5 py-0.5 font-mono text-[11px] text-zinc-200">
                --mmproj {snippets.artifacts.mmprojFile.split("/").pop()}
              </span>
            )}
          </div>
        )}

      {/* Tab strip */}
      <div className="flex flex-wrap items-center gap-1.5" role="tablist">
        {tabs.map((tab) => (
          <button
            key={tab.id}
            type="button"
            role="tab"
            aria-selected={activeTab === tab.id}
            onClick={() => setActiveTab(tab.id)}
            className="matte inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-medium text-zinc-300 cursor-pointer"
          >
            <span>{tab.label}</span>
            {tab.badge && (
              <span className="rounded border border-[#5b9cf3]/30 bg-[#5b9cf3]/15 px-1.5 py-0.5 font-mono text-[10px] text-[#5b9cf3]">
                {tab.badge}
              </span>
            )}
          </button>
        ))}
      </div>

      {/* Code panels */}
      {activeTab === "llama" && (
        <div className="overflow-hidden rounded-xl border border-white/10 bg-black/50">
          <div className="flex items-center justify-between border-b border-white/[0.08] px-4 py-2.5">
            <span className="font-mono text-[11px] text-zinc-400">
              llama-server / llama.cpp
              {snippets.artifacts.engramFile ? " (with Engram --ple)" : ""}
            </span>
            <CopyButton text={snippets.llamaServer} />
          </div>
          <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed text-zinc-200">
            <code>{snippets.llamaServer}</code>
          </pre>
        </div>
      )}

      {activeTab === "hf" && (
        <div className="space-y-3">
          <div className="overflow-hidden rounded-xl border border-white/10 bg-black/50">
            <div className="flex items-center justify-between border-b border-white/[0.08] px-4 py-2.5">
              <span className="font-mono text-[11px] text-zinc-400">
                HF_ENDPOINT + huggingface-cli
              </span>
              <CopyButton text={snippets.hfCli} />
            </div>
            <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed text-zinc-200">
              <code>{snippets.hfCli}</code>
            </pre>
          </div>

          <div className="overflow-hidden rounded-xl border border-white/10 bg-black/50">
            <div className="flex items-center justify-between border-b border-white/[0.08] px-4 py-2.5">
              <span className="font-mono text-[11px] text-zinc-400">
                Python huggingface_hub
              </span>
              <CopyButton text={snippets.pythonHub} />
            </div>
            <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed text-zinc-200">
              <code>{snippets.pythonHub}</code>
            </pre>
          </div>
        </div>
      )}

      {activeTab === "vllm" && (
        <div className="overflow-hidden rounded-xl border border-white/10 bg-black/50">
          <div className="flex items-center justify-between border-b border-white/[0.08] px-4 py-2.5">
            <span className="font-mono text-[11px] text-zinc-400">vLLM OpenAI Server</span>
            <CopyButton text={snippets.vllm} />
          </div>
          <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed text-zinc-200">
            <code>{snippets.vllm}</code>
          </pre>
        </div>
      )}

      {activeTab === "unsloth" && (
        <div className="overflow-hidden rounded-xl border border-white/10 bg-black/50">
          <div className="flex items-center justify-between border-b border-white/[0.08] px-4 py-2.5">
            <span className="font-mono text-[11px] text-zinc-400">
              {kind === "dataset" ? "Hugging Face datasets (load_dataset)" : "Unsloth Studio / FastLanguageModel"}
            </span>
            <CopyButton text={snippets.unslothOrDatasets} />
          </div>
          <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed text-zinc-200">
            <code>{snippets.unslothOrDatasets}</code>
          </pre>
        </div>
      )}
    </div>
  );
}

export interface UseModelModalProps extends UseModelPanelProps {
  open: boolean;
  onClose: () => void;
}

export function UseModelModal({ open, onClose, ...panelProps }: UseModelModalProps) {
  const reducedMotion = useReducedMotion();

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, onClose]);

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 backdrop-blur-sm"
          initial={reducedMotion ? false : { opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={reducedMotion ? undefined : { opacity: 0 }}
          onClick={onClose}
        >
          <motion.div
            role="dialog"
            aria-modal="true"
            aria-label={`Use ${panelProps.repoId}`}
            className="glass w-full max-w-2xl rounded-2xl bg-[#0e0e11]/95 p-6"
            initial={reducedMotion ? false : { opacity: 0, scale: 0.96, y: 8 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={reducedMotion ? undefined : { opacity: 0, scale: 0.97, y: 6 }}
            transition={{ duration: 0.18, ease: "easeOut" }}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-5 flex items-start justify-between gap-4">
              <div className="flex items-center gap-3">
                <div className="flex size-9 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                  <Terminal className="size-4 text-zinc-200" strokeWidth={1.75} />
                </div>
                <div>
                  <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                    Use {panelProps.kind === "dataset" ? "Dataset" : "Model"}
                  </p>
                  <h2 className="font-mono text-sm font-medium text-white">
                    {panelProps.repoId}
                  </h2>
                </div>
              </div>
              <button
                type="button"
                onClick={onClose}
                aria-label="Close modal"
                className="matte flex size-8 items-center justify-center rounded-lg text-zinc-400 hover:text-white cursor-pointer"
              >
                <X className="size-4" strokeWidth={1.75} />
              </button>
            </div>

            <UseModelPanel {...panelProps} />
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
}
