export type RepoKind = "model" | "dataset";

export interface ParsedHFInput {
  kind?: RepoKind;
  repoId: string;
  revision?: string;
}

const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB", "PB"];

/**
 * Formats a byte count using base-1024 binary-scaled units with concise precision
 * suitable for model weights, shards, and storage totals.
 */
export function formatBytes(bytes: number | null | undefined, decimals = 1): string {
  if (bytes == null || !Number.isFinite(bytes) || bytes <= 0) {
    return "0 B";
  }
  const k = 1024;
  const i = Math.min(
    Math.floor(Math.log(bytes) / Math.log(k)),
    BYTE_UNITS.length - 1,
  );
  if (i === 0) {
    return `${Math.round(bytes)} B`;
  }
  const value = bytes / Math.pow(k, i);
  const precision = value >= 100 ? 0 : decimals;
  return `${value.toFixed(precision)} ${BYTE_UNITS[i]}`;
}

/**
 * Formats a transfer rate in bytes per second (e.g., "84.2 MB/s").
 */
export function formatSpeed(bytesPerSecond: number | null | undefined): string {
  if (bytesPerSecond == null || !Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) {
    return "0 B/s";
  }
  return `${formatBytes(bytesPerSecond)}/s`;
}

/**
 * Formats remaining transfer duration in seconds (e.g., "2m 14s", "1h 05m").
 */
export function formatETA(seconds: number | null | undefined): string {
  if (seconds == null || !Number.isFinite(seconds) || seconds <= 0) {
    return "—";
  }
  const total = Math.round(seconds);
  if (total < 60) {
    return `${total}s`;
  }
  const mins = Math.floor(total / 60);
  const secs = total % 60;
  if (mins < 60) {
    return `${mins}m ${String(secs).padStart(2, "0")}s`;
  }
  const hours = Math.floor(mins / 60);
  const remMins = mins % 60;
  return `${hours}h ${String(remMins).padStart(2, "0")}m`;
}

/**
 * Formats an ISO timestamp relative to now (e.g., "just now", "4m ago", "2d ago").
 */
export function formatRelativeTime(
  input: string | Date | null | undefined,
  now: Date = new Date(),
): string {
  if (!input) return "Never";
  const date = input instanceof Date ? input : new Date(input);
  if (Number.isNaN(date.getTime())) return "—";

  const diffSec = Math.floor((now.getTime() - date.getTime()) / 1000);
  if (diffSec < 0) {
    const abs = Math.abs(diffSec);
    if (abs < 60) return "in a moment";
    if (abs < 3600) return `in ${Math.floor(abs / 60)}m`;
    if (abs < 86400) return `in ${Math.floor(abs / 3600)}h`;
    return `in ${Math.floor(abs / 86400)}d`;
  }
  if (diffSec < 15) return "just now";
  if (diffSec < 60) return `${diffSec}s ago`;
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 30) return `${diffDay}d ago`;
  const diffMo = Math.floor(diffDay / 30);
  if (diffMo < 12) return `${diffMo}mo ago`;
  return `${Math.floor(diffMo / 12)}y ago`;
}

/**
 * Formats large integer counts compactly (e.g., 12450 -> "12.5k", 1200000 -> "1.2M").
 */
export function formatCompactNumber(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return "0";
  if (value < 1000) return String(Math.round(value));
  if (value < 1_000_000) {
    const k = value / 1000;
    return `${k >= 100 ? Math.round(k) : k.toFixed(1).replace(/\.0$/, "")}k`;
  }
  const m = value / 1_000_000;
  return `${m >= 100 ? Math.round(m) : m.toFixed(1).replace(/\.0$/, "")}M`;
}

/**
 * Formats a model parameter count (e.g., 35_000_000_000 -> "35B", 4_326_000_000 -> "4.3B").
 */
export function formatParameters(count: number | null | undefined): string {
  if (count == null || !Number.isFinite(count) || count <= 0) return "";
  if (count >= 1_000_000_000_000) {
    const t = count / 1_000_000_000_000;
    return `${t >= 10 ? Math.round(t) : t.toFixed(1).replace(/\.0$/, "")}T`;
  }
  if (count >= 1_000_000_000) {
    const b = count / 1_000_000_000;
    return `${b >= 10 ? Math.round(b) : b.toFixed(1).replace(/\.0$/, "")}B`;
  }
  if (count >= 1_000_000) {
    const m = count / 1_000_000;
    return `${m >= 10 ? Math.round(m) : m.toFixed(1).replace(/\.0$/, "")}M`;
  }
  return formatCompactNumber(count);
}

/**
 * Shortens a 40-char git commit SHA to 8 characters for compact display.
 */
export function shortSHA(sha: string | null | undefined): string {
  if (!sha) return "—";
  return sha.length > 8 ? sha.slice(0, 8) : sha;
}

/**
 * Parses a user-entered Hugging Face URL or repository identifier into a
 * normalized { kind?, repoId, revision? } object, or returns null if the input
 * is a free-text search query rather than a direct repo reference.
 *
 * Supported inputs:
 * - "unsloth/Qwen3-235B-A22B-GGUF"
 * - "datasets/HuggingFaceFW/fineweb"
 * - "https://huggingface.co/unsloth/Qwen3-235B-A22B-GGUF"
 * - "https://huggingface.co/unsloth/Qwen3-235B-A22B-GGUF/tree/main"
 * - "https://huggingface.co/datasets/HuggingFaceFW/fineweb"
 * - "https://hf.co/bartowski/Llama-3.3-70B-Instruct-GGUF"
 */
export function parseHFInput(raw: string): ParsedHFInput | null {
  const trimmed = raw.trim();
  if (!trimmed || /\s/.test(trimmed)) {
    return null;
  }

  // Case 1: Full HTTP(S) URL or huggingface.co / hf.co shorthand without protocol
  const looksLikeURL =
    /^https?:\/\//i.test(trimmed) ||
    /^(?:www\.)?(?:huggingface\.co|hf\.co)\//i.test(trimmed);

  if (looksLikeURL) {
    const withProto = /^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`;
    try {
      const u = new URL(withProto);
      const segments = u.pathname
        .split("/")
        .map((s) => decodeURIComponent(s).trim())
        .filter(Boolean);

      if (segments.length === 0) return null;

      let kind: RepoKind = "model";
      let offset = 0;

      if (segments[0] === "datasets") {
        kind = "dataset";
        offset = 1;
      } else if (segments[0] === "models") {
        kind = "model";
        offset = 1;
      } else if (segments[0] === "spaces") {
        return null;
      }

      const remaining = segments.slice(offset);
      if (remaining.length === 0) return null;

      // Handle org/repo or single-segment repo, plus optional /tree/{rev} or /blob/{rev}
      let repoId: string;
      let restIndex: number;

      if (
        remaining.length >= 2 &&
        remaining[1] !== "tree" &&
        remaining[1] !== "blob" &&
        remaining[1] !== "resolve" &&
        remaining[1] !== "raw"
      ) {
        repoId = `${remaining[0]}/${remaining[1]}`;
        restIndex = 2;
      } else {
        repoId = remaining[0];
        restIndex = 1;
      }

      let revision: string | undefined;
      if (
        remaining.length > restIndex + 1 &&
        (remaining[restIndex] === "tree" ||
          remaining[restIndex] === "blob" ||
          remaining[restIndex] === "resolve")
      ) {
        revision = remaining[restIndex + 1];
      }

      return { kind, repoId, revision };
    } catch {
      return null;
    }
  }

  // Case 2: Explicit "datasets/org/repo" or "models/org/repo"
  const clean = trimmed.replace(/^\/+|\/+$/g, "");
  const parts = clean.split("/");
  const validSeg = /^[A-Za-z0-9._-]+$/;

  if (parts.length === 3 && (parts[0] === "datasets" || parts[0] === "models")) {
    if (validSeg.test(parts[1]) && validSeg.test(parts[2])) {
      return {
        kind: parts[0] === "datasets" ? "dataset" : "model",
        repoId: `${parts[1]}/${parts[2]}`,
      };
    }
    return null;
  }

  // Case 3: Direct "org/repo"
  if (parts.length === 2 && validSeg.test(parts[0]) && validSeg.test(parts[1])) {
    return {
      repoId: `${parts[0]}/${parts[1]}`,
    };
  }

  return null;
}

export const SCHEDULE_PRESETS = [
  { label: "Off (Manual only)", value: "" },
  { label: "Every 6 hours", value: "0 */6 * * *" },
  { label: "Daily (03:00 UTC)", value: "0 3 * * *" },
  { label: "Weekly (Sun 03:00 UTC)", value: "0 3 * * 0" },
] as const;

export function scheduleLabel(cron: string | null | undefined, syncEnabled = true): string {
  if (!syncEnabled) return "Off";
  if (!cron) return "Default schedule";
  const preset = SCHEDULE_PRESETS.find((p) => p.value === cron);
  return preset ? preset.label : cron;
}

/**
 * Builds the Inspect route URL for a given kind and repoId.
 */
export function inspectRouteFor(kind: RepoKind, repoId: string): string {
  const parts = repoId.split("/").filter(Boolean);
  if (parts.length >= 2) {
    return `/explore/${kind}/${encodeURIComponent(parts[0])}/${encodeURIComponent(parts.slice(1).join("/"))}`;
  }
  return `/explore/${kind}/${encodeURIComponent(repoId)}`;
}
