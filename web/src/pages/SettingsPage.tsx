import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  Check,
  Copy,
  HardDrive,
  KeyRound,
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
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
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

const GB = 1024 * 1024 * 1024;

export function SettingsPage() {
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
      setError(err instanceof Error ? err.message : "GC failed");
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
    return <Card className="p-8 text-center text-sm text-zinc-400">Loading settings...</Card>;
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-white">Settings</h1>
        <p className="text-xs text-zinc-400">
          Upstream hub credentials, pull-through proxy policy, storage GC, and client API tokens.
        </p>
      </div>

      {savedNotice && (
        <div className="rounded-lg border border-[#3ec46d]/30 bg-[#3ec46d]/10 px-4 py-2.5 text-xs text-[#3ec46d]">
          {savedNotice}
        </div>
      )}
      {error && (
        <div className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-4 py-2.5 text-xs text-[#ef4d4d]">
          {error}
        </div>
      )}

      <form onSubmit={handleSaveSettings} className="space-y-5">
        {/* Upstream & Credentials */}
        <Card>
          <CardHeader className="pb-3">
            <CardTitle>Upstream Hub</CardTitle>
            <CardDescription>
              Hugging Face endpoint and encrypted access token for gated repositories. Changing the
              origin clears any saved token automatically.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="set-upstream-url">Upstream URL</Label>
                <Input
                  id="set-upstream-url"
                  value={upstreamUrl}
                  onChange={(e) => setUpstreamUrl(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>

              <div className="space-y-1.5">
                <div className="flex items-center justify-between">
                  <Label htmlFor="set-hf-token">Upstream HF Token</Label>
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
                      settings?.has_hf_token
                        ? "Leave empty to keep existing token"
                        : "hf_..."
                    }
                    className="font-mono text-xs"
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
                  className={`font-mono text-xs ${
                    testResult.ok ? "text-[#3ec46d]" : "text-[#ef4d4d]"
                  }`}
                >
                  {testResult.ok
                    ? `Connected${testResult.user ? ` as ${testResult.user}` : ""}`
                    : testResult.error || "Connection failed"}
                </span>
              )}
            </div>
          </CardContent>
        </Card>

        {/* Pull-Through Proxy */}
        <Card>
          <CardHeader className="flex-row items-center justify-between space-y-0 pb-3">
            <div>
              <CardTitle>Pull-Through Proxy</CardTitle>
              <CardDescription>
                Stream uncached files to HF_ENDPOINT clients while caching SHA-256-verified blobs
                in parallel.
              </CardDescription>
            </div>
            <Switch checked={pullThroughEnabled} onCheckedChange={setPullThroughEnabled} />
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="set-pt-allow">Allowlist globs (comma-separated)</Label>
              <Input
                id="set-pt-allow"
                value={allowlistText}
                onChange={(e) => setAllowlistText(e.target.value)}
                placeholder="e.g. unsloth/*, bartowski/*, *"
                className="font-mono text-xs"
              />
            </div>

            <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
              <div className="space-y-1.5">
                <Label htmlFor="set-pt-ttl">Metadata TTL (seconds)</Label>
                <Input
                  id="set-pt-ttl"
                  type="number"
                  min={0}
                  value={metadataTTL}
                  onChange={(e) => setMetadataTTL(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="set-pt-maxfile">Max cached file (GB, 0 = unlimited)</Label>
                <Input
                  id="set-pt-maxfile"
                  type="number"
                  step="0.5"
                  min={0}
                  value={maxFileGB}
                  onChange={(e) => setMaxFileGB(e.target.value)}
                  placeholder="Unlimited"
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="set-pt-maxtotal">Max pull-through total (GB)</Label>
                <Input
                  id="set-pt-maxtotal"
                  type="number"
                  step="1"
                  min={0}
                  value={maxTotalGB}
                  onChange={(e) => setMaxTotalGB(e.target.value)}
                  placeholder="Unlimited"
                  className="font-mono text-xs"
                />
              </div>
            </div>

            <div className="space-y-3 pt-1">
              <div className="flex items-center justify-between gap-4">
                <div>
                  <p className="text-xs font-medium text-zinc-200">
                    Continue caching on client disconnect
                  </p>
                  <p className="text-[11px] text-zinc-500">
                    Finish spooling and committing the blob if a streaming client aborts mid-file.
                  </p>
                </div>
                <Switch
                  checked={continueOnDisconnect}
                  onCheckedChange={setContinueOnDisconnect}
                />
              </div>

              <div className="flex items-center justify-between gap-4">
                <div>
                  <p className="text-xs font-medium text-zinc-200">Allow anonymous pull-through</p>
                  <p className="text-[11px] text-zinc-500">
                    Permit unauthenticated clients to trigger new pull-through downloads (gated
                    repos are never pulled anonymously).
                  </p>
                </div>
                <Switch
                  checked={allowAnonPullThrough}
                  onCheckedChange={setAllowAnonPullThrough}
                />
              </div>
            </div>
          </CardContent>
        </Card>

        {/* Sync & Access Defaults */}
        <Card>
          <CardHeader className="pb-3">
            <CardTitle>Sync &amp; Access</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="set-cron">Default sync cron</Label>
                <Input
                  id="set-cron"
                  value={defaultSchedule}
                  onChange={(e) => setDefaultSchedule(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="set-conc">Max concurrent file downloads</Label>
                <Input
                  id="set-conc"
                  type="number"
                  min={1}
                  max={16}
                  value={maxConcurrent}
                  onChange={(e) => setMaxConcurrent(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>
            </div>

            <div className="flex items-center justify-between gap-4 pt-1">
              <div>
                <p className="text-xs font-medium text-zinc-200">
                  Allow anonymous HF API reads (air-gapped LAN)
                </p>
                <p className="text-[11px] text-zinc-500">
                  Let clients read already-mirrored repositories without setting HF_TOKEN.
                </p>
              </div>
              <Switch checked={allowAnonHFRead} onCheckedChange={setAllowAnonHFRead} />
            </div>

            <div className="pt-2">
              <Button type="submit" disabled={saving}>
                <Save className="size-3.5" strokeWidth={1.75} />
                {saving ? "Saving..." : "Save settings"}
              </Button>
            </div>
          </CardContent>
        </Card>
      </form>

      {/* Storage & Blob GC */}
      <Card>
        <CardHeader className="flex-row items-center justify-between space-y-0 pb-3">
          <div>
            <CardTitle className="flex items-center gap-2">
              <HardDrive className="size-4 text-zinc-400" strokeWidth={1.75} />
              Storage
            </CardTitle>
            <CardDescription>
              Backend: <span className="font-mono text-zinc-200">{settings?.storage_type}</span> ·
              Status:{" "}
              <span className={settings?.storage_healthy ? "text-[#3ec46d]" : "text-[#ef4d4d]"}>
                {settings?.storage_healthy ? "healthy" : "unhealthy"}
              </span>
            </CardDescription>
          </div>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            disabled={runningGC}
            onClick={() => void handleRunGC()}
          >
            {runningGC ? "Running GC..." : "Run unreferenced Blob GC"}
          </Button>
        </CardHeader>
        {gcResult && (
          <CardContent className="font-mono text-xs text-zinc-300">
            Removed {gcResult.deleted_blobs} unreferenced blob(s), freed{" "}
            {formatBytes(gcResult.freed_bytes)}.
          </CardContent>
        )}
      </Card>

      {/* Client API Tokens */}
      <Card className="overflow-hidden">
        <CardHeader className="pb-3">
          <CardTitle className="flex items-center gap-2">
            <KeyRound className="size-4 text-zinc-400" strokeWidth={1.75} />
            API Tokens
          </CardTitle>
          <CardDescription>
            Scoped <span className="font-mono text-zinc-200">dw_</span> bearer tokens for{" "}
            <span className="font-mono text-zinc-200">HF_TOKEN</span> and automation.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <form onSubmit={handleCreateToken} className="flex flex-col gap-2 sm:flex-row">
            <Input
              value={newTokenName}
              onChange={(e) => setNewTokenName(e.target.value)}
              placeholder="Token name (e.g. vllm-cluster)"
              className="flex-1"
            />
            <Select
              value={newTokenScope}
              onValueChange={(v) => setNewTokenScope(v as "read" | "admin")}
            >
              <SelectTrigger className="w-full sm:w-32">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="read">read</SelectItem>
                <SelectItem value="admin">admin</SelectItem>
              </SelectContent>
            </Select>
            <Select value={newTokenDays} onValueChange={setNewTokenDays}>
              <SelectTrigger className="w-full sm:w-36">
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
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[#3ec46d]/35 bg-[#3ec46d]/10 px-3.5 py-2.5">
              <div className="min-w-0">
                <p className="text-xs font-medium text-[#3ec46d]">
                  Copy token now — it will not be shown again
                </p>
                <p className="mt-0.5 break-all font-mono text-xs text-white">{createdRawToken}</p>
              </div>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={async () => {
                  await navigator.clipboard.writeText(createdRawToken);
                  setCopiedToken(true);
                  window.setTimeout(() => setCopiedToken(false), 1800);
                }}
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
              </Button>
            </div>
          )}

          {tokens.length > 0 && (
            <div className="overflow-hidden rounded-lg border border-white/[0.08]">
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
                      <TableCell className="text-xs font-medium text-white">{tok.name}</TableCell>
                      <TableCell className="font-mono text-xs text-zinc-400">
                        {tok.prefix}••••
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline">{tok.scope}</Badge>
                      </TableCell>
                      <TableCell className="font-mono text-xs tabular-nums text-zinc-400">
                        {formatRelativeTime(tok.created_at)}
                      </TableCell>
                      <TableCell className="text-right">
                        <Button
                          type="button"
                          variant="destructive"
                          size="sm"
                          disabled={revokingId === tok.id}
                          onClick={() => void handleRevokeToken(tok.id)}
                          className="h-7 px-2.5 text-xs"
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
        </CardContent>
      </Card>
    </div>
  );
}
