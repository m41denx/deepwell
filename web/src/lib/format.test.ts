import { describe, expect, it } from "vitest";
import {
  formatBytes,
  formatCompactNumber,
  formatETA,
  formatParameters,
  formatRelativeTime,
  formatSpeed,
  parseHFInput,
} from "./format";

describe("formatBytes & formatSpeed & formatETA", () => {
  it("formats byte sizes cleanly", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1024)).toBe("1.0 KB");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(24.8 * 1024 ** 3)).toBe("24.8 GB");
    expect(formatBytes(118.4 * 1024 ** 3)).toBe("118 GB");
  });

  it("formats speed and ETA", () => {
    expect(formatSpeed(0)).toBe("0 B/s");
    expect(formatSpeed(50 * 1024 * 1024)).toBe("50.0 MB/s");
    expect(formatETA(45)).toBe("45s");
    expect(formatETA(134)).toBe("2m 14s");
    expect(formatETA(3900)).toBe("1h 05m");
  });

  it("formats relative timestamps", () => {
    const now = new Date("2026-12-21T12:00:00Z");
    expect(formatRelativeTime("2026-12-21T11:59:52Z", now)).toBe("just now");
    expect(formatRelativeTime("2026-12-21T11:56:00Z", now)).toBe("4m ago");
    expect(formatRelativeTime("2026-12-21T09:00:00Z", now)).toBe("3h ago");
    expect(formatRelativeTime("2026-12-19T12:00:00Z", now)).toBe("2d ago");
  });

  it("formats compact numbers and parameter counts", () => {
    expect(formatCompactNumber(420)).toBe("420");
    expect(formatCompactNumber(12450)).toBe("12.4k");
    expect(formatCompactNumber(1_250_000)).toBe("1.3M");
    expect(formatParameters(0)).toBe("");
    expect(formatParameters(671_000_000)).toBe("671M");
    expect(formatParameters(4_326_000_000)).toBe("4.3B");
    expect(formatParameters(35_100_000_000)).toBe("35B");
    expect(formatParameters(1_200_000_000_000)).toBe("1.2T");
  });
});

describe("parseHFInput", () => {
  it("parses direct org/repo identifiers", () => {
    expect(parseHFInput("unsloth/Qwen3-235B-A22B-GGUF")).toEqual({
      repoId: "unsloth/Qwen3-235B-A22B-GGUF",
    });
    expect(parseHFInput("datasets/HuggingFaceFW/fineweb")).toEqual({
      kind: "dataset",
      repoId: "HuggingFaceFW/fineweb",
    });
  });

  it("parses full Hugging Face URLs for models and datasets", () => {
    expect(
      parseHFInput("https://huggingface.co/unsloth/Qwen3-235B-A22B-GGUF"),
    ).toEqual({
      kind: "model",
      repoId: "unsloth/Qwen3-235B-A22B-GGUF",
      revision: undefined,
    });

    expect(
      parseHFInput("https://huggingface.co/datasets/HuggingFaceFW/fineweb/tree/main"),
    ).toEqual({
      kind: "dataset",
      repoId: "HuggingFaceFW/fineweb",
      revision: "main",
    });

    expect(parseHFInput("hf.co/bartowski/Llama-3.3-70B-Instruct-GGUF")).toEqual({
      kind: "model",
      repoId: "bartowski/Llama-3.3-70B-Instruct-GGUF",
      revision: undefined,
    });
  });

  it("returns null for free-text search queries", () => {
    expect(parseHFInput("qwen3 gguf")).toBeNull();
    expect(parseHFInput("engram")).toBeNull();
    expect(parseHFInput("")).toBeNull();
  });
});
