import { useMemo, useState } from "react";
import { Check, Copy } from "lucide-react";
import type { FileEntry, Repository } from "@/lib/api";
import { buildUsageSnippets } from "@/lib/snippets";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

interface UseModelPanelProps {
  repo: Repository;
  files: FileEntry[];
  publicUrl: string;
}

export function UseModelPanel({ repo, files, publicUrl }: UseModelPanelProps) {
  const usage = useMemo(
    () =>
      buildUsageSnippets({
        publicUrl,
        kind: repo.kind,
        repoId: repo.repo_id,
        revision: repo.default_revision,
        files,
      }),
    [publicUrl, repo.kind, repo.repo_id, repo.default_revision, files],
  );

  const tabs = useMemo(
    () => [
      {
        id: "hf",
        label: "HF CLI",
        description: "Download using HF_ENDPOINT via huggingface-cli",
        code: usage.hfCli,
        badge: null as string | null,
      },
      {
        id: "python",
        label: repo.kind === "dataset" ? "datasets" : "huggingface_hub",
        description:
          repo.kind === "dataset"
            ? "Load dataset directly from Deepwell"
            : "Pull snapshot via Python huggingface_hub",
        code: usage.pythonHub,
        badge: null as string | null,
      },
      ...(repo.kind === "model"
        ? [
            {
              id: "llama",
              label: "llama-server",
              description: usage.artifacts.engramFile
                ? "Includes --ple flag for mirrored engram table"
                : "Run mirrored GGUF with llama.cpp",
              code: usage.llamaServer,
              badge: usage.artifacts.engramFile ? "--ple" : null,
            },
            {
              id: "vllm",
              label: "vLLM",
              description: "Serve directly from Deepwell via HF_ENDPOINT",
              code: usage.vllm,
              badge: null as string | null,
            },
            {
              id: "unsloth",
              label: "Unsloth Studio",
              description: "Use mirrored GGUF in Unsloth Studio / cache",
              code: usage.unslothOrDatasets,
              badge: null as string | null,
            },
          ]
        : []),
    ],
    [usage, repo.kind],
  );

  const [activeTab, setActiveTab] = useState<string>("hf");
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const handleCopy = async (id: string, code: string) => {
    try {
      await navigator.clipboard.writeText(code);
      setCopiedId(id);
      window.setTimeout(() => setCopiedId((prev) => (prev === id ? null : prev)), 1800);
    } catch {
      // Clipboard API unavailable
    }
  };

  return (
    <Tabs value={activeTab} onValueChange={setActiveTab} className="w-full">
      <TabsList className="flex h-auto flex-wrap justify-start gap-1">
        {tabs.map((tab) => (
          <TabsTrigger key={tab.id} value={tab.id} className="font-mono text-xs">
            <span>{tab.label}</span>
            {tab.badge && (
              <Badge variant="success" className="ml-1 px-1.5 py-0 text-[10px]">
                {tab.badge}
              </Badge>
            )}
          </TabsTrigger>
        ))}
      </TabsList>

      {tabs.map((tab) => (
        <TabsContent key={tab.id} value={tab.id}>
          <div className="overflow-hidden rounded-lg border border-white/10 bg-[#070709]">
            <div className="flex items-center justify-between gap-2 border-b border-white/[0.07] px-3.5 py-2">
              <span className="truncate font-mono text-[11px] text-zinc-400">
                {tab.description}
              </span>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => void handleCopy(tab.id, tab.code)}
                className="h-7 px-2.5 font-mono text-[11px]"
              >
                {copiedId === tab.id ? (
                  <>
                    <Check className="size-3 text-[#3ec46d]" strokeWidth={2} />
                    Copied
                  </>
                ) : (
                  <>
                    <Copy className="size-3" strokeWidth={1.75} />
                    Copy
                  </>
                )}
              </Button>
            </div>
            <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed text-zinc-200">
              <code>{tab.code}</code>
            </pre>
          </div>
        </TabsContent>
      ))}
    </Tabs>
  );
}

interface UseModelModalProps {
  open: boolean;
  onClose: () => void;
  repo: Repository;
  files: FileEntry[];
  publicUrl: string;
}

export function UseModelModal({
  open,
  onClose,
  repo,
  files,
  publicUrl,
}: UseModelModalProps) {
  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>Use this {repo.kind}</DialogTitle>
          <DialogDescription className="font-mono">{repo.repo_id}</DialogDescription>
        </DialogHeader>
        <UseModelPanel repo={repo} files={files} publicUrl={publicUrl} />
      </DialogContent>
    </Dialog>
  );
}
