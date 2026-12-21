import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  Check,
  Copy,
  HardDrive,
  Plus,
  Save,
  Trash2,
  Wifi,
} from "lucide-react";
import {
  api,
  type APIToken,
  type GCResult,
  type SettingsResponse,
  type TestUpstreamResponse,
} from "@/lib/api";
import { formatBytes, formatRelativeTime } from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

const GB = 1024 * 1024 * 1024;

export function SettingsPage() {
  const [activeTab, setActiveTab] = useState("upstream");
  const [settings, setSettings] = useState<SettingsResponse | null>(null);
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [savedNotice, setSavedNotice] = useState<string | null>(null);

  const [upstreamUrl, setUpstreamUrl] = useState("https://huggingface.co");
  const [hfTokenInput, setHfTokenInput] = useState("");
  const [clearHFToken, setClearHFToken] = useState(false);

  const [pullThroughEnabled, setPullThroughEnabled] = useState(false);
  const [allowlistText, setAllowlistText] = useState("");
  const [continueOnDisconnect, setContinueOnDisconnect] = useState(true);
  const [metadataTTL, setMetadataTTL] = useState("3600");
  const [maxFileGB, setMaxFileGB] = useState("");
  const [maxTotalGB, setMaxTotalGB] = useState("");
  const [allowAnonPullThrough, setAllowAnonPullThrough] = useState(false);

  const [allowAnonHFRead, setAllowAnonHFRead] = useState(true);
  const [defaultSchedule, setDefaultSchedule] = useState("0 3 * * 0");
  const [maxConcurrent, setMaxConcurrent] = useState("3");

  const [saving, setSaving] = useState(false);
  const [testingUpstream, setTestingUpstream] = useState(false);
  const [testResult, setTestResult] = useState<TestUpstreamResponse | null>(null);

  const [runningGC, setRunningGC] = useState(false);
  const [gcResult, setGcResult] = useState<GCResult | null>(null);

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
    setAllowlistText((s.pull_through_allowlist ?? []).join(", "));
    setContinueOnDisconnect(s.pull_through_continue_on_disconnect);
    setMetadataTTL(String(s.pull_through_metadata_ttl_seconds));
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
    setMaxConcurrent(String(s.max_concurrent_downloads));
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

  const handleSaveSettings = async (e?: FormEvent) => {
    e?.preventDefault();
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
      }

      const updated = await api.updateSettings(patch);
      hydrateForm(updated);
      setSavedNotice("Settings saved.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save settings");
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
    try {
      const res = await api.runGC();
      setGcResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Storage GC failed");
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
      const res = await api.createToken({
        name: newTokenName.trim(),
        scope: newTokenScope,
        expires_in_days: Number(newTokenDays) || 0,
      });
      setCreatedRawToken(res.rawToken);
      setNewTokenName("");
      const updated = await api.listTokens();
      setTokens(updated);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create API token");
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
      setError(err instanceof Error ? err.message : "Failed to revoke token");
    } finally {
      setRevokingId(null);
    }
  };

  if (loading) {
    return (
      <div className="space-y-4 py-10">
        <div className="h-7 w-48 rounded bg-white/[0.06]" />
        <div className="h-4 w-80 rounded bg-white/[0.04]" />
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight text-zinc-50">Settings</h1>
        <p className="text-sm text-zinc-400">
          Configure upstream hub access, pull-through caching, storage cleanup, and client API
          tokens.
        </p>
      </div>

      {savedNotice && (
        <div className="max-w-3xl rounded-lg border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-4 py-2.5 text-xs text-[#3ec46d]">
          {savedNotice}
        </div>
      )}
      {error && (
        <div className="max-w-3xl rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-2.5 text-xs text-[#ef4d4d]">
          {error}
        </div>
      )}

      <Tabs value={activeTab} onValueChange={setActiveTab} className="max-w-3xl">
        <TabsList className="inline-flex h-auto flex-wrap justify-start gap-1">
          <TabsTrigger value="upstream">Upstream</TabsTrigger>
          <TabsTrigger value="pullthrough">Pull-Through</TabsTrigger>
          <TabsTrigger value="sync">Sync &amp; Access</TabsTrigger>
          <TabsTrigger value="storage">Storage</TabsTrigger>
          <TabsTrigger value="tokens">API Tokens ({tokens.length})</TabsTrigger>
        </TabsList>

        {/* 1. Upstream Tab */}
        <TabsContent value="upstream">
          <form onSubmit={handleSaveSettings} className="glass divide-y divide-white/[0.08] rounded-2xl">
            <div className="space-y-5 p-6">
              <div className="space-y-1">
                <h2 className="text-sm font-medium text-zinc-100">Upstream hub connection</h2>
                <p className="text-xs text-zinc-400">
                  Origin URL and encrypted access token for gated repositories. Changing the origin
                  clears any stored token automatically.
                </p>
              </div>

              <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <div className="flex h-4 items-center">
                    <Label htmlFor="set-upstream-url" className="text-xs text-zinc-300">
                      Upstream URL
                    </Label>
                  </div>
                  <Input
                    id="set-upstream-url"
                    value={upstreamUrl}
                    onChange={(e) => setUpstreamUrl(e.target.value)}
                    className="font-mono text-[13px]"
                  />
                </div>

                <div className="space-y-1.5">
                  <div className="flex h-4 items-center justify-between gap-2">
                    <Label htmlFor="set-hf-token" className="text-xs text-zinc-300">
                      Hugging Face token
                    </Label>
                    {settings?.has_hf_token && !clearHFToken && (
                      <Badge variant="success" className="px-1.5 py-0 text-[10px]">
                        Saved ({settings.hf_token_preview || "encrypted"})
                      </Badge>
                    )}
                  </div>
                  <div className="flex gap-2">
                    <Input
                      id="set-hf-token"
                      type="password"
                      value={hfTokenInput}
                      onChange={(e) => {
                        setHfTokenInput(e.target.value);
                        if (e.target.value) setClearHFToken(false);
                      }}
                      placeholder={
                        settings?.has_hf_token ? "Leave empty to keep saved token" : "hf_..."
                      }
                      className="font-mono text-[13px]"
                    />
                    {settings?.has_hf_token && (
                      <Button
                        type="button"
                        variant={clearHFToken ? "destructive" : "outline"}
                        size="sm"
                        onClick={() => {
                          setClearHFToken((v) => !v);
                          setHfTokenInput("");
                        }}
                      >
                        {clearHFToken ? "Will clear" : "Clear"}
                      </Button>
                    )}
                  </div>
                </div>
              </div>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-3 px-6 py-4">
              <div className="flex flex-wrap items-center gap-3">
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={testingUpstream}
                  onClick={() => void handleTestUpstream()}
                >
                  <Wifi className="size-3.5" strokeWidth={1.75} />
                  {testingUpstream ? "Testing..." : "Test connection"}
                </Button>
                {testResult && (
                  <span
                    className={`text-xs ${
                      testResult.ok ? "text-[#3ec46d]" : "text-[#ef4d4d]"
                    }`}
                  >
                    {testResult.ok
                      ? `Connected${testResult.user ? ` as ${testResult.user}` : ""}`
                      : testResult.error || "Connection failed"}
                  </span>
                )}
              </div>

              <Button type="submit" size="sm" disabled={saving}>
                <Save className="size-3.5" strokeWidth={1.75} />
                {saving ? "Saving..." : "Save changes"}
              </Button>
            </div>
          </form>
        </TabsContent>

        {/* 2. Pull-Through Tab */}
        <TabsContent value="pullthrough">
          <form onSubmit={handleSaveSettings} className="glass divide-y divide-white/[0.08] rounded-2xl">
            <div className="flex items-center justify-between gap-4 p-6">
              <div className="space-y-1">
                <h2 className="text-sm font-medium text-zinc-100">Pull-through proxy cache</h2>
                <p className="text-xs text-zinc-400">
                  Stream uncached files to HF_ENDPOINT clients while committing SHA-256-verified
                  blobs to local storage in parallel.
                </p>
              </div>
              <Switch checked={pullThroughEnabled} onCheckedChange={setPullThroughEnabled} />
            </div>

            <div className="space-y-5 p-6">
              <div className="space-y-1.5">
                <Label htmlFor="set-pt-allow" className="text-xs text-zinc-300">
                  Repository allowlist globs
                </Label>
                <Input
                  id="set-pt-allow"
                  value={allowlistText}
                  onChange={(e) => setAllowlistText(e.target.value)}
                  placeholder="unsloth/*, bartowski/*, *"
                  className="font-mono text-[13px]"
                />
                <p className="text-xs text-zinc-500">
                  Comma-separated patterns matching repositories allowed for on-demand caching.
                </p>
              </div>

              <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                <div className="space-y-1.5">
                  <Label htmlFor="set-pt-ttl" className="text-xs text-zinc-300">
                    Metadata TTL (sec)
                  </Label>
                  <Input
                    id="set-pt-ttl"
                    type="number"
                    min={0}
                    value={metadataTTL}
                    onChange={(e) => setMetadataTTL(e.target.value)}
                    className="tabular-nums"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="set-pt-maxfile" className="text-xs text-zinc-300">
                    Max single file (GB)
                  </Label>
                  <Input
                    id="set-pt-maxfile"
                    type="number"
                    step="0.5"
                    min={0}
                    value={maxFileGB}
                    onChange={(e) => setMaxFileGB(e.target.value)}
                    placeholder="Unlimited"
                    className="tabular-nums"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="set-pt-maxtotal" className="text-xs text-zinc-300">
                    Max total cache (GB)
                  </Label>
                  <Input
                    id="set-pt-maxtotal"
                    type="number"
                    step="1"
                    min={0}
                    value={maxTotalGB}
                    onChange={(e) => setMaxTotalGB(e.target.value)}
                    placeholder="Unlimited"
                    className="tabular-nums"
                  />
                </div>
              </div>
            </div>

            <div className="divide-y divide-white/[0.06] px-6">
              <div className="flex items-center justify-between gap-4 py-4">
                <div className="space-y-0.5">
                  <p className="text-sm font-medium text-zinc-200">
                    Continue caching on client disconnect
                  </p>
                  <p className="text-xs text-zinc-500">
                    Finish spooling and committing the blob if a streaming client aborts mid-file.
                  </p>
                </div>
                <Switch
                  checked={continueOnDisconnect}
                  onCheckedChange={setContinueOnDisconnect}
                />
              </div>

              <div className="flex items-center justify-between gap-4 py-4">
                <div className="space-y-0.5">
                  <p className="text-sm font-medium text-zinc-200">Allow anonymous pull-through</p>
                  <p className="text-xs text-zinc-500">
                    Let unauthenticated clients trigger new pull-through downloads. Gated repos are
                    never pulled anonymously.
                  </p>
                </div>
                <Switch
                  checked={allowAnonPullThrough}
                  onCheckedChange={setAllowAnonPullThrough}
                />
              </div>
            </div>

            <div className="flex justify-end px-6 py-4">
              <Button type="submit" size="sm" disabled={saving}>
                <Save className="size-3.5" strokeWidth={1.75} />
                {saving ? "Saving..." : "Save changes"}
              </Button>
            </div>
          </form>
        </TabsContent>

        {/* 3. Sync & Access Tab */}
        <TabsContent value="sync">
          <form onSubmit={handleSaveSettings} className="glass divide-y divide-white/[0.08] rounded-2xl">
            <div className="space-y-5 p-6">
              <div className="space-y-1">
                <h2 className="text-sm font-medium text-zinc-100">Sync defaults</h2>
                <p className="text-xs text-zinc-400">
                  Default refresh cadence and worker concurrency applied to mirrored repositories.
                </p>
              </div>

              <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="set-cron" className="text-xs text-zinc-300">
                    Default cron schedule
                  </Label>
                  <Input
                    id="set-cron"
                    value={defaultSchedule}
                    onChange={(e) => setDefaultSchedule(e.target.value)}
                    className="font-mono text-[13px]"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="set-conc" className="text-xs text-zinc-300">
                    Max concurrent downloads
                  </Label>
                  <Input
                    id="set-conc"
                    type="number"
                    min={1}
                    max={16}
                    value={maxConcurrent}
                    onChange={(e) => setMaxConcurrent(e.target.value)}
                    className="tabular-nums"
                  />
                </div>
              </div>
            </div>

            <div className="flex items-center justify-between gap-4 p-6">
              <div className="space-y-0.5">
                <p className="text-sm font-medium text-zinc-200">
                  Allow anonymous HF API reads
                </p>
                <p className="text-xs text-zinc-500">
                  Allow air-gapped LAN clients to pull already-mirrored repositories without
                  providing an HF_TOKEN.
                </p>
              </div>
              <Switch checked={allowAnonHFRead} onCheckedChange={setAllowAnonHFRead} />
            </div>

            <div className="flex justify-end px-6 py-4">
              <Button type="submit" size="sm" disabled={saving}>
                <Save className="size-3.5" strokeWidth={1.75} />
                {saving ? "Saving..." : "Save changes"}
              </Button>
            </div>
          </form>
        </TabsContent>

        {/* 4. Storage Tab */}
        <TabsContent value="storage">
          <div className="glass divide-y divide-white/[0.08] rounded-2xl">
            <div className="flex flex-wrap items-center justify-between gap-4 p-6">
              <div className="space-y-1">
                <h2 className="flex items-center gap-2 text-sm font-medium text-zinc-100">
                  <HardDrive className="size-4 text-zinc-400" strokeWidth={1.75} />
                  Content-addressed blob storage
                </h2>
                <p className="text-xs text-zinc-400">
                  Backend:{" "}
                  <span className="font-mono text-zinc-200">
                    {settings?.storage_type === "s3" ? "s3" : "local fs"}
                  </span>{" "}
                  — status{" "}
                  <span className={settings?.storage_healthy ? "text-[#3ec46d]" : "text-[#ef4d4d]"}>
                    {settings?.storage_healthy ? "healthy" : "unhealthy"}
                  </span>
                </p>
              </div>

              <Button
                type="button"
                variant="secondary"
                size="sm"
                disabled={runningGC}
                onClick={() => void handleRunGC()}
              >
                {runningGC ? "Running GC..." : "Run blob GC"}
              </Button>
            </div>

            <div className="p-6 text-xs leading-relaxed text-zinc-400">
              Garbage collection scans for SHA-256 blobs no longer referenced by any active or
              historical snapshot and deletes them from storage.
              {gcResult && (
                <p className="mt-3 rounded-lg border border-white/[0.08] bg-[#0c0c0f] px-3.5 py-2.5 font-mono text-zinc-200">
                  Removed {gcResult.deleted_blobs} unreferenced blob(s), reclaimed{" "}
                  {formatBytes(gcResult.freed_bytes)}.
                </p>
              )}
            </div>
          </div>
        </TabsContent>

        {/* 5. API Tokens Tab */}
        <TabsContent value="tokens" className="space-y-6">
          <div className="glass rounded-2xl p-6 space-y-4">
            <div className="space-y-1">
              <h2 className="text-sm font-medium text-zinc-100">Create client API token</h2>
              <p className="text-xs text-zinc-400">
                Scoped <code className="font-mono text-zinc-200">dw_</code> bearer tokens for{" "}
                <code className="font-mono text-zinc-200">HF_TOKEN</code> authentication and
                automation.
              </p>
            </div>

            <form onSubmit={handleCreateToken} className="flex flex-col gap-2 sm:flex-row">
              <Input
                value={newTokenName}
                onChange={(e) => setNewTokenName(e.target.value)}
                placeholder="Token label (e.g. vllm-cluster)"
                className="flex-1"
              />
              <Select
                value={newTokenScope}
                onValueChange={(v) => setNewTokenScope(v as "read" | "admin")}
              >
                <SelectTrigger className="w-full sm:w-28">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="read">read</SelectItem>
                  <SelectItem value="admin">admin</SelectItem>
                </SelectContent>
              </Select>
              <Select value={newTokenDays} onValueChange={setNewTokenDays}>
                <SelectTrigger className="w-full sm:w-32">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="30">30 days</SelectItem>
                  <SelectItem value="90">90 days</SelectItem>
                  <SelectItem value="365">1 year</SelectItem>
                  <SelectItem value="0">No expiry</SelectItem>
                </SelectContent>
              </Select>
              <Button type="submit" disabled={creatingToken || !newTokenName.trim()}>
                <Plus className="size-3.5" strokeWidth={2} />
                Create
              </Button>
            </form>

            {createdRawToken && (
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#3ec46d]/35 bg-[#3ec46d]/10 px-4 py-3">
                <div className="min-w-0 space-y-0.5">
                  <p className="text-xs font-medium text-[#3ec46d]">
                    Copy token now — it will not be shown again
                  </p>
                  <p className="break-all font-mono text-xs text-zinc-50">{createdRawToken}</p>
                </div>
                <Button
                  type="button"
                  variant="secondary"
                  size="xs"
                  onClick={async () => {
                    await navigator.clipboard.writeText(createdRawToken);
                    setCopiedToken(true);
                    window.setTimeout(() => setCopiedToken(false), 1800);
                  }}
                >
                  {copiedToken ? (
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
            )}
          </div>

          {tokens.length > 0 && (
            <div className="border-t border-white/[0.08]">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead>Name</TableHead>
                    <TableHead>Prefix</TableHead>
                    <TableHead>Scope</TableHead>
                    <TableHead>Created</TableHead>
                    <TableHead className="text-right">Action</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {tokens.map((tok) => (
                    <TableRow key={tok.id}>
                      <TableCell className="text-sm font-medium text-zinc-100">{tok.name}</TableCell>
                      <TableCell className="font-mono text-xs text-zinc-400">
                        {tok.prefix}••••
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline">{tok.scope}</Badge>
                      </TableCell>
                      <TableCell className="text-xs text-zinc-400 tabular-nums">
                        {formatRelativeTime(tok.created_at)}
                      </TableCell>
                      <TableCell className="text-right">
                        <Button
                          type="button"
                          variant="destructive"
                          size="xs"
                          disabled={revokingId === tok.id}
                          onClick={() => void handleRevokeToken(tok.id)}
                        >
                          <Trash2 className="size-3" strokeWidth={1.75} />
                          Revoke
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
