import type { FileEntry } from "./api";
import type { RepoKind } from "./format";

export interface DetectedModelArtifacts {
  primaryGGUF: string | null;
  primaryGGUFIsSplit: boolean;
  engramFile: string | null;
  mmprojFile: string | null;
}

export interface UsageSnippets {
  artifacts: DetectedModelArtifacts;
  hfCli: string;
  pythonHub: string;
  vllm: string;
  llamaServer: string;
  unslothOrDatasets: string;
}

const FIRST_SHARD_RE = /-0*1-of-\d+\.(?:gguf|gguf_file)$/i;

/**
 * Inspects mirrored (preferring `present`, falling back to `selected`) files to
 * detect the primary GGUF weight entry (picking `-00001-of-` when sharded),
 * any Engram / PLE table file, and any multimodal projector (`mmproj`) file.
 */
export function detectModelArtifacts(files: FileEntry[]): DetectedModelArtifacts {
  const present = files.filter((f) => f.state === "present");
  const pool = present.length > 0 ? present : files.filter((f) => f.selected);

  const ggufWeights = pool
    .filter((f) => f.category === "gguf_weight" || (f.path.toLowerCase().endsWith(".gguf") && !f.path.toLowerCase().includes("mmproj") && !f.path.toLowerCase().includes("engram")))
    .sort((a, b) => a.path.localeCompare(b.path));

  let primaryGGUF: string | null = null;
  let primaryGGUFIsSplit = false;

  if (ggufWeights.length > 0) {
    const firstShard =
      ggufWeights.find((f) => f.shard_total > 1 && f.shard_index === 1) ??
      ggufWeights.find((f) => FIRST_SHARD_RE.test(f.path));

    if (firstShard) {
      primaryGGUF = firstShard.path;
      primaryGGUFIsSplit = true;
    } else {
      primaryGGUF = ggufWeights[0].path;
      primaryGGUFIsSplit = ggufWeights[0].shard_total > 1;
    }
  }

  const engram = pool
    .filter((f) => f.category === "gguf_engram")
    .sort((a, b) => a.path.localeCompare(b.path))[0];

  const mmproj = pool
    .filter((f) => f.category === "mmproj")
    .sort((a, b) => a.path.localeCompare(b.path))[0];

  return {
    primaryGGUF,
    primaryGGUFIsSplit,
    engramFile: engram ? engram.path : null,
    mmprojFile: mmproj ? mmproj.path : null,
  };
}

/**
 * Generates copy-ready consumption snippets pre-populated with Deepwell's
 * public URL and automatically wiring `--ple` and `--mmproj` for llama-server.
 */
export function buildUsageSnippets(params: {
  publicUrl: string;
  kind: RepoKind;
  repoId: string;
  revision?: string;
  files: FileEntry[];
}): UsageSnippets {
  const baseUrl = (params.publicUrl || "http://localhost:8080").replace(/\/+$/, "");
  const rev = params.revision || "main";
  const repoId = params.repoId;
  const localDir = `./models/${repoId.replace(/\//g, "--")}`;
  const artifacts = detectModelArtifacts(params.files);

  const repoTypeFlag = params.kind === "dataset" ? " --repo-type dataset" : "";
  const revFlag = rev !== "main" ? ` --revision ${rev}` : "";

  const hfCli = [
    `export HF_ENDPOINT="${baseUrl}"`,
    `# Optional if anonymous reads are disabled:`,
    `# export HF_TOKEN="dw_your_token_here"`,
    ``,
    `huggingface-cli download ${repoId}${repoTypeFlag}${revFlag} \\`,
    `  --local-dir ${localDir}`,
  ].join("\n");

  const pythonHub =
    params.kind === "dataset"
      ? [
          `import os`,
          `os.environ["HF_ENDPOINT"] = "${baseUrl}"`,
          ``,
          `from huggingface_hub import snapshot_download`,
          ``,
          `local_path = snapshot_download(`,
          `    repo_id="${repoId}",`,
          `    repo_type="dataset",`,
          `    revision="${rev}",`,
          `)`,
          `print("Downloaded to:", local_path)`,
        ].join("\n")
      : [
          `import os`,
          `os.environ["HF_ENDPOINT"] = "${baseUrl}"`,
          ``,
          `from huggingface_hub import snapshot_download`,
          ``,
          `local_path = snapshot_download(`,
          `    repo_id="${repoId}",`,
          `    revision="${rev}",`,
          `)`,
          `print("Downloaded to:", local_path)`,
        ].join("\n");

  const vllm = [
    `HF_ENDPOINT="${baseUrl}" \\`,
    `vllm serve "${repoId}" \\`,
    `  --revision "${rev}" \\`,
    `  --host 0.0.0.0 \\`,
    `  --port 8000`,
  ].join("\n");

  // Build llama-server snippet:
  // If we have a mirrored GGUF file, point directly at the downloaded path
  // (using the first shard if split), and automatically append --ple and --mmproj.
  let llamaServer: string;
  if (artifacts.primaryGGUF) {
    const lines = [
      `# 1. Pull mirrored files from Deepwell`,
      `HF_ENDPOINT="${baseUrl}" huggingface-cli download ${repoId}${revFlag} --local-dir ${localDir}`,
      ``,
      `# 2. Launch llama-server`,
      `llama-server \\`,
      `  -m "${localDir}/${artifacts.primaryGGUF}" \\`,
    ];
    if (artifacts.engramFile) {
      lines.push(`  --ple "${localDir}/${artifacts.engramFile}" \\`);
    }
    if (artifacts.mmprojFile) {
      lines.push(`  --mmproj "${localDir}/${artifacts.mmprojFile}" \\`);
    }
    lines.push(`  --host 0.0.0.0 \\`);
    lines.push(`  --port 8081`);
    llamaServer = lines.join("\n");
  } else {
    const lines = [
      `HF_ENDPOINT="${baseUrl}" llama-server \\`,
      `  -hf "${repoId}" \\`,
    ];
    if (artifacts.engramFile) {
      lines.push(`  --ple "${localDir}/${artifacts.engramFile}" \\`);
    }
    if (artifacts.mmprojFile) {
      lines.push(`  --mmproj "${localDir}/${artifacts.mmprojFile}" \\`);
    }
    lines.push(`  --host 0.0.0.0 \\`);
    lines.push(`  --port 8081`);
    llamaServer = lines.join("\n");
  }

  const unslothOrDatasets =
    params.kind === "dataset"
      ? [
          `import os`,
          `os.environ["HF_ENDPOINT"] = "${baseUrl}"`,
          ``,
          `from datasets import load_dataset`,
          ``,
          `ds = load_dataset("${repoId}", revision="${rev}")`,
          `print(ds)`,
        ].join("\n")
      : [
          `import os`,
          `os.environ["HF_ENDPOINT"] = "${baseUrl}"`,
          ``,
          `from unsloth import FastLanguageModel`,
          ``,
          `model, tokenizer = FastLanguageModel.from_pretrained(`,
          `    model_name="${repoId}",`,
          `    max_seq_length=4096,`,
          `    load_in_4bit=True,`,
          `)`,
        ].join("\n");

  return {
    artifacts,
    hfCli,
    pythonHub,
    vllm,
    llamaServer,
    unslothOrDatasets,
  };
}
