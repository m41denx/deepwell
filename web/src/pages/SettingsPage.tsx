import { useCallback, useEffect, useState, type FormEvent } from "react";
import { motion, useReducedMotion } from "motion/react";
import {
  Check,
  Clock,
  Copy,
  Globe,
  HardDrive,
  KeyRound,
  Plus,
  Radio,
  Save,
  ShieldCheck,
  Trash2,
  Wifi,
} from "lucide-react";
import {
  api,
  APIError,
  type APIToken,
  type GCResult,
  type SettingsResponse,
  type TestUpstreamResponse,
} from "../lib/api";
import { formatBytes, formatRelativeTime } from "../lib/format";

const GB = 1024 * 1024 * 1024;

export function SettingsPage() {
  const reducedMotion = useReducedMotion();

  const [settings, setSettings] = useState<SettingsResponse | null>(null);
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [savedNotice, setSavedNotice] = useState<string | null>(null);

  // Editable form state
  const [upstreamUrl, setUpstreamUrl] = useState("https://huggingface.co");
  const [hfTokenInput, setHfTokenInput] = useState("");
  const [clearHFToken, setClearHFToken] = useState(false);

  const [pullThroughEnabled, setPullThroughEnabled] = useState(false);
  const [allowlistText, setAllowlistText] = useState("");
  const [continueOnDisconnect, setContinueOnDisconnect] = useState(true);
  const [metadataTTL, setMetadataTTL] = useState(3600);
  const [maxFileGB, setMaxFileGB] = useState("");
  const [maxTotalGB, setMaxTotalGB] = useState("");
  const [allowAnonPullThrough, setAllowAnonPullThrough] = useState(false);

  const [allowAnonHFRead, setAllowAnonHFRead] = useState(true);
  const [defaultSchedule, setDefaultSchedule] = useState("0 3 * * 0");
  const [maxConcurrent, setMaxConcurrent] = useState(3);

  const [saving, setSaving] = useState(false);
  const [testingUpstream, setTestingUpstream] = useState(false);
  const [testResult, setTestResult] = useState<TestUpstreamResponse | null>(null);

  // Storage GC
  const [runningGC, setRunningGC] = useState(false);
  const [gcResult, setGcResult] = useState<GCResult | null>(null);

  // Token creation
  const [newTokenName, setNewTokenName] = useState("");
  const [newTokenScope, setNewTokenScope] = useState<"read" | "admin">("read");
  const [newTokenDays, setNewTokenDays] = useState("90");
  const [creatingToken, setCreatingToken] = useState(false);
  const [createdRawToken, setCreatedRawToken] = useState<string | null>(null);
  const [copiedToken, setCopiedToken] = useState(false);
  const [revokingId, setRevokingId] = useState<number | null>(null);

  const hydrateForm = (s: SettingsResponse) => {
    setSettings(s);
    setUpstreamUrl(s.upstream_url);
    setHfTokenInput("");
    setClearHFToken(false);
    setPullThroughEnabled(s.pull_through_enabled);
    setAllowlistText((s.pull_through_allowlist ?? []).join("\n"));
    setContinueOnDisconnect(s.pull_through_continue_on_disconnect);
    setMetadataTTL(s.pull_through_metadata_ttl_seconds);
    setMaxFileGB(
      s.pull_through_max_file_bytes > 0
        ? String(Number((s.pull_through_max_file_bytes / GB).toFixed(2)))
        : "",
    );
    setMaxTotalGB(
      s.pull_through_max_total_bytes > 0
        ? String(Number((s.pull_through_max_total_bytes / GB).toFixed(2)))
        : "",
    );
    setAllowAnonPullThrough(s.allow_anonymous_pull_through);
    setAllowAnonHFRead(s.allow_anonymous_hf_read);
    setDefaultSchedule(s.default_sync_schedule);
    setMaxConcurrent(s.max_concurrent_downloads);
  };

  const loadAll = useCallback(async () => {
    try {
      const [s, t] = await Promise.all([api.getSettings(), api.listTokens()]);
      hydrateForm(s);
      setTokens(t);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load settings");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const handleSaveSettings = async (e: FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setError(null);
    setSavedNotice(null);

    try {
      const allowlist = allowlistText
        .split(/[\n,]/)
        .map((s) => s.trim())
        .filter(Boolean);

      const maxFileBytes =
        maxFileGB.trim() !== "" && Number(maxFileGB) > 0
          ? Math.round(Number(maxFileGB) * GB)
          : 0;
      const maxTotalBytes =
        maxTotalGB.trim() !== "" && Number(maxTotalGB) > 0
          ? Math.round(Number(maxTotalGB) * GB)
          : 0;

      const patch: Parameters<typeof api.updateSettings>[0] = {
        upstream_url: upstreamUrl.trim(),
        pull_through_enabled: pullThroughEnabled,
        pull_through_allowlist: allowlist,
        pull_through_continue_on_disconnect: continueOnDisconnect,
        pull_through_metadata_ttl_seconds: Math.max(0, Number(metadataTTL) || 0),
        pull_through_max_file_bytes: maxFileBytes,
        pull_through_max_total_bytes: maxTotalBytes,
        allow_anonymous_hf_read: allowAnonHFRead,
        allow_anonymous_pull_through: allowAnonPullThrough,
        default_sync_schedule: defaultSchedule.trim(),
        max_concurrent_downloads: Math.max(1, Number(maxConcurrent) || 1),
      };

      if (clearHFToken) {
        patch.hf_token = null;
      } else if (hfTokenInput.trim() !== "") {
        patch.hf_token = hfTokenInput.trim();
      } else {
        patch.hf_token = "";
      }

      const updated = await api.updateSettings(patch);
      hydrateForm(updated);
      setSavedNotice("Settings saved and applied live.");
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to save settings");
    } finally {
      setSaving(false);
    }
  };

  const handleTestUpstream = async () => {
    setTestingUpstream(true);
    setTestResult(null);
    try {
      const res = await api.testUpstream();
      setTestResult(res);
    } catch (err) {
      setTestResult({
        ok: false,
        error: err instanceof Error ? err.message : "Connection test failed",
      });
    } finally {
      setTestingUpstream(false);
    }
  };

  const handleRunGC = async () => {
    setRunningGC(true);
    setGcResult(null);
    setError(null);
    try {
      const res = await api.runGC();
      setGcResult(res);
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Blob GC failed");
    } finally {
      setRunningGC(false);
    }
  };

  const handleCreateToken = async (e: FormEvent) => {
    e.preventDefault();
    if (!newTokenName.trim()) return;
    setCreatingToken(true);
    setError(null);
    try {
      const days = Number(newTokenDays);
      const res = await api.createToken({
        name: newTokenName.trim(),
        scope: newTokenScope,
        expires_in_days: Number.isFinite(days) && days > 0 ? days : undefined,
      });
      setCreatedRawToken(res.rawToken);
      setNewTokenName("");
      const refreshed = await api.listTokens();
      setTokens(refreshed);
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to create API token");
    } finally {
      setCreatingToken(false);
    }
  };

  const handleRevokeToken = async (id: number) => {
    setRevokingId(id);
    setError(null);
    try {
      await api.revokeToken(id);
      setTokens((prev) => prev.filter((t) => t.id !== id));
    } catch (err) {
      setError(err instanceof APIError ? err.message : "Failed to revoke token");
    } finally {
      setRevokingId(null);
    }
  };

  const handleCopyCreatedToken = async () => {
    if (!createdRawToken) return;
    try {
      await navigator.clipboard.writeText(createdRawToken);
      setCopiedToken(true);
      window.setTimeout(() => setCopiedToken(false), 1800);
    } catch {
      // ignore
    }
  };

  if (loading) {
    return (
      <div className="space-y-4">
        <div className="glass h-44 animate-pulse rounded-2xl" />
        <div className="glass h-64 animate-pulse rounded-2xl" />
      </div>
    );
  }

  return (
    <motion.div
      initial={reducedMotion ? false : { opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.22, ease: "easeOut" }}
      className="space-y-6"
    >
      <div>
        <p className="font-mono text-xs uppercase tracking-[0.2em] text-zinc-400">
          Configuration
        </p>
        <h1 className="mt-1.5 text-3xl font-semibold tracking-tight text-white">
          Instance Settings.{" "}
          <span className="text-zinc-500">Upstream, proxy &amp; tokens.</span>
        </h1>
      </div>

      {savedNotice && (
        <div className="rounded-2xl border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-4 py-3 text-sm text-[#3ec46d]">
          {savedNotice}
        </div>
      )}
      {error && (
        <div className="rounded-2xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-3 text-sm text-[#ef4d4d]">
          {error}
        </div>
      )}

      <form onSubmit={(e) => void handleSaveSettings(e)} className="space-y-6">
        {/* 1. Upstream & HF Token */}
        <section className="glass space-y-4 rounded-2xl p-6">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3">
              <div className="flex size-9 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <Globe className="size-4 text-zinc-200" strokeWidth={1.75} />
              </div>
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  Upstream Hub
                </p>
                <h2 className="text-base font-medium text-white">
                  Endpoint &amp; Encrypted HF Token
                </h2>
              </div>
            </div>

            <button
              type="button"
              disabled={testingUpstream}
              onClick={() => void handleTestUpstream()}
              className="matte inline-flex h-9 items-center gap-2 rounded-xl px-3.5 font-mono text-xs text-zinc-200 disabled:opacity-50 cursor-pointer"
            >
              <Wifi className="size-3.5" strokeWidth={1.75} />
              {testingUpstream ? "Testing..." : "Test Connection"}
            </button>
          </div>

          {testResult && (
            <div
              className={`rounded-xl border px-3.5 py-2.5 font-mono text-xs ${
                testResult.ok
                  ? "border-[#3ec46d]/30 bg-[#3ec46d]/10 text-[#3ec46d]"
                  : "border-[#ef4d4d]/30 bg-[#ef4d4d]/10 text-[#ef4d4d]"
              }`}
            >
              {testResult.ok
                ? `Connected to upstream${testResult.user ? ` as ${testResult.user}` : " (anonymous)"}.`
                : `Connection failed: ${testResult.error ?? "unknown error"}`}
            </div>
          )}

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                Upstream URL
              </label>
              <input
                type="url"
                value={upstreamUrl}
                onChange={(e) => setUpstreamUrl(e.target.value)}
                placeholder="https://huggingface.co"
                className="matte-input w-full rounded-xl px-3.5 py-2.5 font-mono text-xs text-white"
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                Changing origin automatically clears any previously stored token for security.
              </p>
            </div>

            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <label className="font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                  HF Token (Write-Only)
                </label>
                {settings?.has_hf_token && !clearHFToken && (
                  <span className="font-mono text-[11px] text-[#3ec46d]">
                    stored: {settings.hf_token_preview || "••••"}
                  </span>
                )}
              </div>
              <input
                type="password"
                value={hfTokenInput}
                onChange={(e) => {
                  setHfTokenInput(e.target.value);
                  if (e.target.value) setClearHFToken(false);
                }}
                placeholder={
                  settings?.has_hf_token
                    ? "Leave blank to keep existing token"
                    : "hf_..."
                }
                className="matte-input w-full rounded-xl px-3.5 py-2.5 font-mono text-xs text-white placeholder:text-zinc-600"
              />
              {settings?.has_hf_token && (
                <label className="mt-1.5 inline-flex items-center gap-2 text-xs text-zinc-400 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={clearHFToken}
                    onChange={(e) => {
                      setClearHFToken(e.target.checked);
                      if (e.target.checked) setHfTokenInput("");
                    }}
                    className="size-3.5 rounded accent-white"
                  />
                  Clear stored token on save
                </label>
              )}
            </div>
          </div>
        </section>

        {/* 2. Pull-Through Proxy */}
        <section className="glass space-y-4 rounded-2xl p-6">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3">
              <div className="flex size-9 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
                <Radio className="size-4 text-zinc-200" strokeWidth={1.75} />
              </div>
              <div>
                <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                  Streaming Proxy Cache
                </p>
                <h2 className="text-base font-medium text-white">
                  Harbor-Style Pull-Through Proxy
                </h2>
              </div>
            </div>

            <label className="matte inline-flex items-center gap-2.5 rounded-full px-3.5 py-1.5 text-xs font-medium text-zinc-200 cursor-pointer">
              <input
                type="checkbox"
                checked={pullThroughEnabled}
                onChange={(e) => setPullThroughEnabled(e.target.checked)}
                className="size-4 rounded accent-white"
              />
              <span>{pullThroughEnabled ? "Enabled" : "Disabled"}</span>
            </label>
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div className="sm:col-span-2">
              <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                Allowlist Globs (one per line or comma-separated)
              </label>
              <textarea
                rows={3}
                value={allowlistText}
                onChange={(e) => setAllowlistText(e.target.value)}
                placeholder={"unsloth/*\nbartowski/*\n# or * for all public repos"}
                className="matte-input w-full rounded-xl px-3.5 py-2.5 font-mono text-xs text-white placeholder:text-zinc-600"
              />
            </div>

            <div>
              <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                Metadata Revalidation TTL (seconds)
              </label>
              <input
                type="number"
                min={0}
                value={metadataTTL}
                onChange={(e) => setMetadataTTL(Number(e.target.value))}
                className="matte-input w-full rounded-xl px-3.5 py-2.5 font-mono text-xs text-white"
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                0 = pin cached metadata permanently without upstream checks.
              </p>
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                  Max File (GB)
                </label>
                <input
                  type="number"
                  min={0}
                  step="0.5"
                  value={maxFileGB}
                  onChange={(e) => setMaxFileGB(e.target.value)}
                  placeholder="Unlimited"
                  className="matte-input w-full rounded-xl px-3 py-2.5 font-mono text-xs text-white placeholder:text-zinc-600"
                />
              </div>
              <div>
                <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                  Max Total (GB)
                </label>
                <input
                  type="number"
                  min={0}
                  step="1"
                  value={maxTotalGB}
                  onChange={(e) => setMaxTotalGB(e.target.value)}
                  placeholder="Unlimited"
                  className="matte-input w-full rounded-xl px-3 py-2.5 font-mono text-xs text-white placeholder:text-zinc-600"
                />
              </div>
            </div>
          </div>

          <div className="space-y-2.5 border-t border-white/[0.06] pt-4">
            <label className="flex items-start gap-3 text-sm text-zinc-200 cursor-pointer">
              <input
                type="checkbox"
                checked={continueOnDisconnect}
                onChange={(e) => setContinueOnDisconnect(e.target.checked)}
                className="mt-0.5 size-4 rounded accent-white"
              />
              <div>
                <span className="font-medium">Continue caching on client disconnect</span>
                <p className="text-xs text-zinc-500">
                  Background upstream spool completes and commits to BlobStore even if the requesting client aborts mid-stream.
                </p>
              </div>
            </label>

            <label className="flex items-start gap-3 text-sm text-zinc-200 cursor-pointer">
              <input
                type="checkbox"
                checked={allowAnonPullThrough}
                onChange={(e) => setAllowAnonPullThrough(e.target.checked)}
                className="mt-0.5 size-4 rounded accent-white"
              />
              <div>
                <span className="font-medium">Allow anonymous pull-through fetches</span>
                <p className="text-xs text-zinc-500">
                  Off by default. When disabled, triggering new uncached pull-through fetches requires a valid{" "}
                  <span className="font-mono text-zinc-300">dw_</span> token. Gated repos are never pulled anonymously.
                </p>
              </div>
            </label>
          </div>
        </section>

        {/* 3. Default Sync Schedule & Concurrency + Anonymous HF Read */}
        <section className="glass space-y-4 rounded-2xl p-6">
          <div className="flex items-center gap-3">
            <div className="flex size-9 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
              <Clock className="size-4 text-zinc-200" strokeWidth={1.75} />
            </div>
            <div>
              <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                Worker Pool &amp; LAN Access
              </p>
              <h2 className="text-base font-medium text-white">
                Sync Schedule, Concurrency &amp; Read Policy
              </h2>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                Default Sync Cron Schedule
              </label>
              <input
                type="text"
                value={defaultSchedule}
                onChange={(e) => setDefaultSchedule(e.target.value)}
                placeholder="0 3 * * 0"
                className="matte-input w-full rounded-xl px-3.5 py-2.5 font-mono text-xs text-white"
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                Standard 5-field cron (e.g. <span className="font-mono">0 3 * * 0</span> = Sundays 03:00 UTC).
              </p>
            </div>

            <div>
              <label className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400">
                Max Concurrent Downloads
              </label>
              <input
                type="number"
                min={1}
                max={16}
                value={maxConcurrent}
                onChange={(e) => setMaxConcurrent(Number(e.target.value))}
                className="matte-input w-full rounded-xl px-3.5 py-2.5 font-mono text-xs text-white"
              />
            </div>
          </div>

          <label className="flex items-start gap-3 border-t border-white/[0.06] pt-4 text-sm text-zinc-200 cursor-pointer">
            <input
              type="checkbox"
              checked={allowAnonHFRead}
              onChange={(e) => setAllowAnonHFRead(e.target.checked)}
              className="mt-0.5 size-4 rounded accent-white"
            />
            <div>
              <span className="font-medium">Allow anonymous Hugging Face API reads</span>
              <p className="text-xs text-zinc-500">
                Lets air-gapped LAN clients run{" "}
                <span className="font-mono text-zinc-300">HF_ENDPOINT={settings?.public_url || window.location.origin}</span>{" "}
                to pull already-cached models without an API token.
              </p>
            </div>
          </label>

          <div className="flex justify-end pt-2">
            <button
              type="submit"
              disabled={saving}
              className="inline-flex h-10 items-center gap-2 rounded-xl bg-white px-5 text-sm font-medium text-zinc-950 transition-opacity hover:opacity-90 disabled:opacity-50 cursor-pointer"
            >
              <Save className="size-4" strokeWidth={1.75} />
              {saving ? "Saving..." : "Save Settings"}
            </button>
          </div>
        </section>
      </form>

      {/* 4. Storage Backend & Blob GC */}
      <section className="glass space-y-4 rounded-2xl p-6">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <div className="flex size-9 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
              <HardDrive className="size-4 text-zinc-200" strokeWidth={1.75} />
            </div>
            <div>
              <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
                Content-Addressed Storage
              </p>
              <div className="mt-0.5 flex items-center gap-2">
                <h2 className="text-base font-medium text-white">
                  {settings?.storage_type === "s3" ? "S3 Object Storage" : "Local Filesystem"}
                </h2>
                <span
                  className={`rounded-full border px-2 py-0.5 font-mono text-[10px] ${
                    settings?.storage_healthy
                      ? "border-[#3ec46d]/30 bg-[#3ec46d]/10 text-[#3ec46d]"
                      : "border-[#ef4d4d]/30 bg-[#ef4d4d]/10 text-[#ef4d4d]"
                  }`}
                >
                  {settings?.storage_healthy ? "healthy" : "unhealthy"}
                </span>
              </div>
            </div>
          </div>

          <button
            type="button"
            disabled={runningGC}
            onClick={() => void handleRunGC()}
            className="matte inline-flex h-10 items-center gap-2 rounded-xl px-4 text-xs font-medium text-zinc-200 disabled:opacity-50 cursor-pointer"
          >
            <Trash2 className="size-3.5" strokeWidth={1.75} />
            {runningGC ? "Running GC..." : "Run Unreferenced Blob GC"}
          </button>
        </div>

        <p className="text-xs text-zinc-400">
          Storage backend location is configured via <span className="font-mono text-zinc-300">DEEPWELL_STORAGE_TYPE</span> /{" "}
          <span className="font-mono text-zinc-300">deepwell.yaml</span>. Blob GC safely removes only SHA-256 blobs not referenced by any snapshot.
        </p>

        {gcResult && (
          <div className="rounded-xl border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-4 py-2.5 font-mono text-xs text-[#3ec46d]">
            Garbage collection complete: deleted {gcResult.deleted_blobs} unreferenced blob(s), freed{" "}
            {formatBytes(gcResult.freed_bytes)}.
          </div>
        )}
      </section>

      {/* 5. Scoped dw_ API Tokens */}
      <section className="glass space-y-5 rounded-2xl p-6">
        <div className="flex items-center gap-3">
          <div className="flex size-9 items-center justify-center rounded-lg border border-white/10 bg-white/[0.05]">
            <KeyRound className="size-4 text-zinc-200" strokeWidth={1.75} />
          </div>
          <div>
            <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
              API Credentials
            </p>
            <h2 className="text-base font-medium text-white">
              Scoped <span className="font-mono">dw_</span> API Tokens
            </h2>
          </div>
        </div>

        {/* Copy-once newly created token banner */}
        {createdRawToken && (
          <div className="space-y-2 rounded-xl border border-[#3ec46d]/35 bg-[#3ec46d]/10 p-4">
            <div className="flex items-center gap-2 text-xs font-medium text-[#3ec46d]">
              <ShieldCheck className="size-4" strokeWidth={1.75} />
              Copy your new API token now — it will never be shown again.
            </div>
            <div className="flex items-center gap-2">
              <code className="flex-1 overflow-x-auto rounded-lg border border-white/10 bg-black/50 px-3 py-2 font-mono text-xs text-white">
                {createdRawToken}
              </code>
              <button
                type="button"
                onClick={() => void handleCopyCreatedToken()}
                className="matte inline-flex h-9 items-center gap-1.5 rounded-lg px-3 font-mono text-xs text-zinc-100 cursor-pointer"
              >
                {copiedToken ? (
                  <>
                    <Check className="size-3.5 text-[#3ec46d]" strokeWidth={2} />
                    Copied
                  </>
                ) : (
                  <>
                    <Copy className="size-3.5" strokeWidth={1.75} />
                    Copy
                  </>
                )}
              </button>
            </div>
          </div>
        )}

        {/* Create token form */}
        <form
          onSubmit={(e) => void handleCreateToken(e)}
          className="flex flex-wrap items-end gap-2.5"
        >
          <div className="flex-1 min-w-[180px]">
            <label className="mb-1 block font-mono text-[10px] uppercase tracking-[0.15em] text-zinc-400">
              Token Name
            </label>
            <input
              type="text"
              required
              value={newTokenName}
              onChange={(e) => setNewTokenName(e.target.value)}
              placeholder="e.g. inference-cluster-01"
              className="matte-input h-10 w-full rounded-xl px-3.5 text-xs text-white placeholder:text-zinc-600"
            />
          </div>

          <div>
            <label className="mb-1 block font-mono text-[10px] uppercase tracking-[0.15em] text-zinc-400">
              Scope
            </label>
            <select
              value={newTokenScope}
              onChange={(e) => setNewTokenScope(e.target.value as "read" | "admin")}
              className="matte-input h-10 rounded-xl px-3 font-mono text-xs text-zinc-200"
            >
              <option value="read">read (HF clients)</option>
              <option value="admin">admin (full API)</option>
            </select>
          </div>

          <div className="w-28">
            <label className="mb-1 block font-mono text-[10px] uppercase tracking-[0.15em] text-zinc-400">
              Expires (days)
            </label>
            <input
              type="number"
              min={0}
              value={newTokenDays}
              onChange={(e) => setNewTokenDays(e.target.value)}
              placeholder="Never"
              className="matte-input h-10 w-full rounded-xl px-3 font-mono text-xs text-white"
            />
          </div>

          <button
            type="submit"
            disabled={creatingToken || !newTokenName.trim()}
            className="inline-flex h-10 items-center gap-1.5 rounded-xl bg-white px-4 text-xs font-medium text-zinc-950 transition-opacity hover:opacity-90 disabled:opacity-45 cursor-pointer"
          >
            <Plus className="size-3.5" strokeWidth={2} />
            Create Token
          </button>
        </form>

        {/* Active tokens list */}
        <div className="divide-y divide-white/[0.06] rounded-xl border border-white/[0.08] bg-black/30">
          {tokens.length === 0 ? (
            <p className="px-4 py-6 text-center font-mono text-xs text-zinc-500">
              No API tokens minted yet.
            </p>
          ) : (
            tokens.map((tok) => (
              <div
                key={tok.id}
                className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
              >
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-medium text-white">{tok.name}</span>
                    <span className="rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 font-mono text-[10px] text-zinc-300">
                      {tok.prefix}••••
                    </span>
                    <span className="rounded border border-white/10 bg-white/[0.04] px-1.5 py-0.5 font-mono text-[10px] uppercase text-zinc-400">
                      {tok.scope}
                    </span>
                  </div>
                  <p className="mt-0.5 font-mono text-[11px] text-zinc-500">
                    created {formatRelativeTime(tok.created_at)}
                    {tok.last_used_at ? ` · last used ${formatRelativeTime(tok.last_used_at)}` : " · never used"}
                    {tok.expires_at ? ` · expires ${formatRelativeTime(tok.expires_at)}` : " · no expiry"}
                  </p>
                </div>

                <button
                  type="button"
                  disabled={revokingId === tok.id}
                  onClick={() => void handleRevokeToken(tok.id)}
                  className="matte inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 font-mono text-[11px] text-zinc-400 hover:border-[#ef4d4d]/40 hover:text-[#ef4d4d] disabled:opacity-45 cursor-pointer"
                >
                  <Trash2 className="size-3" strokeWidth={1.75} />
                  Revoke
                </button>
              </div>
            ))
          )}
        </div>
      </section>
    </motion.div>
  );
}
