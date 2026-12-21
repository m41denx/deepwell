import { describe, expect, it } from "vitest";
import type { FileEntry } from "./api";
import { buildUsageSnippets } from "./snippets";

function makeEntry(overrides: Partial<FileEntry>): FileEntry {
  return {
    id: 1,
    snapshot_id: 1,
    path: "README.md",
    size: 1024,
    oid: "abc",
    lfs: false,
    blob_sha256: "sha",
    state: "present",
    category: "metadata",
    group_key: "metadata",
    shard_index: 0,
    shard_total: 0,
    selected: true,
    updated_at: "2026-12-21T00:00:00Z",
    ...overrides,
  };
}

describe("buildUsageSnippets", () => {
  it("selects shard 00001 and appends --ple and --mmproj for llama-server", () => {
    const files: FileEntry[] = [
      makeEntry({
        id: 1,
        path: "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00002-of-00004.gguf",
        category: "gguf_weight",
        shard_index: 2,
        shard_total: 4,
      }),
      makeEntry({
        id: 2,
        path: "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00004.gguf",
        category: "gguf_weight",
        shard_index: 1,
        shard_total: 4,
      }),
      makeEntry({
        id: 3,
        path: "engram/Qwen3-engram-Q8_0.gguf_file",
        category: "gguf_engram",
      }),
      makeEntry({
        id: 4,
        path: "mmproj-BF16.gguf",
        category: "mmproj",
      }),
    ];

    const snippets = buildUsageSnippets({
      publicUrl: "https://deepwell.internal:8080/",
      kind: "model",
      repoId: "unsloth/Qwen3-235B-A22B-GGUF",
      revision: "main",
      files,
    });

    expect(snippets.artifacts.primaryGGUF).toBe(
      "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00004.gguf",
    );
    expect(snippets.artifacts.primaryGGUFIsSplit).toBe(true);
    expect(snippets.artifacts.engramFile).toBe("engram/Qwen3-engram-Q8_0.gguf_file");
    expect(snippets.artifacts.mmprojFile).toBe("mmproj-BF16.gguf");

    expect(snippets.llamaServer).toContain(
      '-m "./models/unsloth--Qwen3-235B-A22B-GGUF/UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00004.gguf"',
    );
    expect(snippets.llamaServer).toContain(
      '--ple "./models/unsloth--Qwen3-235B-A22B-GGUF/engram/Qwen3-engram-Q8_0.gguf_file"',
    );
    expect(snippets.llamaServer).toContain(
      '--mmproj "./models/unsloth--Qwen3-235B-A22B-GGUF/mmproj-BF16.gguf"',
    );
    expect(snippets.hfCli).toContain('export HF_ENDPOINT="https://deepwell.internal:8080"');
  });

  it("generates datasets load_dataset snippet for datasets", () => {
    const snippets = buildUsageSnippets({
      publicUrl: "http://deepwell.lan:8080",
      kind: "dataset",
      repoId: "HuggingFaceFW/fineweb",
      files: [],
    });

    expect(snippets.hfCli).toContain("--repo-type dataset");
    expect(snippets.unslothOrDatasets).toContain('load_dataset("HuggingFaceFW/fineweb"');
  });
});
