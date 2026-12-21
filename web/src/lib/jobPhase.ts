import type { JobPhase, JobStatus, ProgressEvent, SyncJob } from "./api";
import { formatETA, formatSpeed } from "./format";

export function describeJobSubtitle(job: SyncJob, prog?: ProgressEvent): string {
  const file = prog?.file || job.current_file;
  const phase: JobPhase = prog?.phase || job.phase || "";

  if (job.status === "paused") {
    return file || "Paused";
  }
  if (job.status === "queued" || phase === "queued") {
    return file || "Waiting in queue…";
  }
  if (phase === "resolving") {
    return "Fetching upstream file tree…";
  }
  if (file) {
    return file;
  }
  return "Starting transfer…";
}

export function describeJobStage(
  job: SyncJob,
  prog: ProgressEvent | undefined,
  pct: number,
): string {
  const phase: JobPhase = prog?.phase || job.phase || "";

  if (job.status === "paused" || phase === "paused") {
    return "Paused";
  }
  if (job.status === "queued" || phase === "queued") {
    return "Queued";
  }
  if (phase === "resolving") {
    return "Resolving metadata…";
  }
  if (phase === "verifying") {
    return "Verifying SHA-256…";
  }
  if (phase === "storing") {
    return "Saving to storage…";
  }
  if (phase === "finalizing") {
    return "Finalizing snapshot…";
  }
  if (prog && prog.speed_bps > 0 && pct < 100) {
    return `${formatSpeed(prog.speed_bps)} · ETA ${formatETA(prog.eta_seconds)}`;
  }
  if (pct >= 100 && job.status === "running") {
    return "Verifying & saving…";
  }
  return statusLabel(job.status);
}

function statusLabel(status: JobStatus): string {
  switch (status) {
    case "running":
      return "Downloading…";
    case "paused":
      return "Paused";
    case "queued":
      return "Queued";
    case "completed":
      return "Completed";
    case "failed":
      return "Failed";
    case "canceled":
      return "Canceled";
    default:
      return status;
  }
}
