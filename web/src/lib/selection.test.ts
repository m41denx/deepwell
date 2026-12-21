import { describe, expect, it } from "vitest";
import type { ClassifiedTree } from "./api";
import { buildDefaultSelection, matchGlob, resolveSelection } from "./selection";

const sampleTree: ClassifiedTree = {
  kind: "model",
  files: [
    { path: "README.md", size: 2048, lfs: false, category: "metadata" },
    { path: "config.json", size: 1024, lfs: false, category: "metadata" },
    {
      path: "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf",
      size: 10_000_000,
      lfs: true,
      category: "gguf_weight",
      group_key: "UD-Q4_K_XL",
      quant: "UD-Q4_K_XL",
      shard_index: 1,
      shard_total: 2,
    },
    {
      path: "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00002-of-00002.gguf",
      size: 10_000_000,
      lfs: true,
      category: "gguf_weight",
      group_key: "UD-Q4_K_XL",
      quant: "UD-Q4_K_XL",
      shard_index: 2,
      shard_total: 2,
    },
    {
      path: "engram/Qwen3-engram-Q8_0.gguf_file",
      size: 5_000_000,
      lfs: true,
      category: "gguf_engram",
      group_key: "engram:Q8_0",
      quant: "Q8_0",
    },
    {
      path: "mmproj-BF16.gguf",
      size: 500_000,
      lfs: true,
      category: "mmproj",
      group_key: "mmproj:mmproj-BF16.gguf",
    },
    {
      path: "imatrix.dat",
      size: 100_000,
      lfs: true,
      category: "other",
    },
  ],
  quants: [
    {
      name: "UD-Q4_K_XL",
      files: [
        "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf",
        "UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00002-of-00002.gguf",
      ],
      total_size: 20_000_000,
      shard_count: 2,
      recommended: true,
    },
  ],
  engrams: [
    {
      name: "Q8_0",
      files: ["engram/Qwen3-engram-Q8_0.gguf_file"],
      total_size: 5_000_000,
    },
  ],
  mmprojs: [{ path: "mmproj-BF16.gguf", name: "mmproj-BF16.gguf", size: 500_000 }],
  components: [],
  datasets: [],
  metadata_files: ["README.md", "config.json"],
  metadata_size: 3072,
  total_size: 25_603_072,
};

describe("matchGlob", () => {
  it("matches single-level and multi-level wildcards", () => {
    expect(matchGlob("*.json", "config.json")).toBe(true);
    expect(matchGlob("*.json", "nested/config.json")).toBe(false);
    expect(matchGlob("**/*.gguf", "UD-Q4_K_XL/model.gguf")).toBe(true);
    expect(matchGlob("**/*.gguf", "mmproj-BF16.gguf")).toBe(true);
    expect(matchGlob("*imatrix*", "imatrix.dat")).toBe(true);
  });
});

describe("resolveSelection", () => {
  it("applies semantic groups, globs, and explicit overrides in precedence order", () => {
    const spec = buildDefaultSelection(sampleTree);
    const res = resolveSelection(sampleTree, {
      ...spec,
      include_globs: ["*imatrix*"],
      exclude_globs: ["**/*00002-of-*"],
      explicit_remove: ["config.json"],
    });

    expect(res.selectedSet.has("UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00001-of-00002.gguf")).toBe(true);
    expect(res.selectedSet.has("UD-Q4_K_XL/Qwen3-UD-Q4_K_XL-00002-of-00002.gguf")).toBe(false);
    expect(res.selectedSet.has("engram/Qwen3-engram-Q8_0.gguf_file")).toBe(true);
    expect(res.selectedSet.has("mmproj-BF16.gguf")).toBe(true);
    expect(res.selectedSet.has("imatrix.dat")).toBe(true);
    expect(res.selectedSet.has("config.json")).toBe(false);
    expect(res.selectedSet.has("README.md")).toBe(true);
    expect(res.fileCount).toBe(5);
    expect(res.totalSize).toBe(10_000_000 + 5_000_000 + 500_000 + 100_000 + 2048);
  });
});
