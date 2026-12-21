import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { createElement } from "react";
import type { ActivityLog, ProgressEvent, SyncJob } from "./api";

export interface SSEState {
  connected: boolean;
  progressByJob: Record<number, ProgressEvent>;
  jobUpdates: Record<number, SyncJob>;
  recentEvents: ActivityLog[];
  activeTransferCount: number;
  pausedTransferCount: number;
  lastJobEventAt: number;
}

const defaultSSEState: SSEState = {
  connected: false,
  progressByJob: {},
  jobUpdates: {},
  recentEvents: [],
  activeTransferCount: 0,
  pausedTransferCount: 0,
  lastJobEventAt: 0,
};

const EXCLUDED_ACTIVITY_EVENTS = new Set([
  "settings.updated",
  "mirror.sync_started",
  "mirror.job_paused",
  "mirror.job_resumed",
]);

export function isOperationalActivityEvent(eventType: string | undefined): boolean {
  if (!eventType) return false;
  return !eventType.startsWith("auth.") && !EXCLUDED_ACTIVITY_EVENTS.has(eventType);
}

const SSEContext = createContext<SSEState>(defaultSSEState);

const INITIAL_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 30_000;

/**
 * Connects to Deepwell's `/api/v1/events` SSE stream with exponential backoff
 * reconnects and distributes progress, job, and activity updates across pages.
 */
export function useEventStream(enabled = true): SSEState {
  const [connected, setConnected] = useState(false);
  const [progressByJob, setProgressByJob] = useState<Record<number, ProgressEvent>>({});
  const [jobUpdates, setJobUpdates] = useState<Record<number, SyncJob>>({});
  const [recentEvents, setRecentEvents] = useState<ActivityLog[]>([]);
  const [lastJobEventAt, setLastJobEventAt] = useState(0);

  const backoffRef = useRef(INITIAL_BACKOFF_MS);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    if (!enabled) {
      setConnected(false);
      return;
    }

    let disposed = false;
    let source: EventSource | null = null;

    const handleProgress = (raw: string) => {
      try {
        const evt = JSON.parse(raw) as ProgressEvent;
        if (!evt || typeof evt.job_id !== "number") return;
        setProgressByJob((prev) => ({
          ...prev,
          [evt.job_id]: evt,
        }));
      } catch {
        // Ignore malformed payloads
      }
    };

    const handleJob = (raw: string) => {
      try {
        const job = JSON.parse(raw) as SyncJob;
        if (!job || typeof job.id !== "number") return;
        setJobUpdates((prev) => ({
          ...prev,
          [job.id]: job,
        }));
        setLastJobEventAt(Date.now());
        if (
          job.status === "completed" ||
          job.status === "failed" ||
          job.status === "canceled" ||
          job.status === "paused"
        ) {
          setProgressByJob((prev) => {
            if (!(job.id in prev)) return prev;
            const next = { ...prev };
            delete next[job.id];
            return next;
          });
        }
      } catch {
        // Ignore malformed payloads
      }
    };

    const handleActivity = (raw: string) => {
      try {
        const act = JSON.parse(raw) as ActivityLog;
        if (!act || typeof act.message !== "string") return;
        if (!isOperationalActivityEvent(act.event_type)) return;
        setRecentEvents((prev) => {
          const filtered = prev.filter((item) => item.id !== act.id || act.id === 0);
          return [act, ...filtered].slice(0, 50);
        });
      } catch {
        // Ignore malformed payloads
      }
    };

    const connect = () => {
      if (disposed) return;

      source = new EventSource("/api/v1/events", { withCredentials: true });

      source.onopen = () => {
        if (disposed) return;
        backoffRef.current = INITIAL_BACKOFF_MS;
        setConnected(true);
      };

      source.addEventListener("progress", (e) => {
        handleProgress((e as MessageEvent<string>).data);
      });

      source.addEventListener("job", (e) => {
        handleJob((e as MessageEvent<string>).data);
      });

      source.addEventListener("activity", (e) => {
        handleActivity((e as MessageEvent<string>).data);
      });

      // Fallback in case the server emits unnamed envelope messages { type, payload }
      source.onmessage = (e) => {
        try {
          const parsed = JSON.parse(e.data) as { type?: string; payload?: unknown };
          if (!parsed || typeof parsed.type !== "string" || !parsed.payload) return;
          const serialized = JSON.stringify(parsed.payload);
          if (parsed.type === "progress") handleProgress(serialized);
          else if (parsed.type === "job") handleJob(serialized);
          else if (parsed.type === "activity") handleActivity(serialized);
        } catch {
          // Ignore keepalive / comments
        }
      };

      source.onerror = () => {
        if (disposed) return;
        setConnected(false);
        source?.close();
        source = null;

        const delay = backoffRef.current;
        backoffRef.current = Math.min(delay * 2, MAX_BACKOFF_MS);
        timerRef.current = window.setTimeout(connect, delay);
      };
    };

    connect();

    return () => {
      disposed = true;
      setConnected(false);
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      source?.close();
    };
  }, [enabled]);

  // Count active and paused jobs from both progress telemetry and job status updates
  const activeJobIds = new Set<number>();
  const pausedJobIds = new Set<number>();
  for (const idStr of Object.keys(progressByJob)) {
    activeJobIds.add(Number(idStr));
  }
  for (const job of Object.values(jobUpdates)) {
    if (job.status === "queued" || job.status === "running") {
      activeJobIds.add(job.id);
      pausedJobIds.delete(job.id);
    } else if (job.status === "paused") {
      activeJobIds.delete(job.id);
      pausedJobIds.add(job.id);
    } else {
      activeJobIds.delete(job.id);
      pausedJobIds.delete(job.id);
    }
  }

  return {
    connected,
    progressByJob,
    jobUpdates,
    recentEvents,
    activeTransferCount: activeJobIds.size,
    pausedTransferCount: pausedJobIds.size,
    lastJobEventAt,
  };
}

export function SSEProvider({
  enabled,
  children,
}: {
  enabled: boolean;
  children: ReactNode;
}) {
  const value = useEventStream(enabled);
  return createElement(SSEContext.Provider, { value }, children);
}

export function useSSE(): SSEState {
  return useContext(SSEContext);
}
