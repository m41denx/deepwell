import { useState, type FormEvent } from "react";
import { api } from "@/lib/api";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { DeepwellMark } from "@/components/Layout";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

interface SetupPageProps {
  onComplete: () => Promise<void> | void;
}

export function SetupPage({ onComplete }: SetupPageProps) {
  useDocumentTitle("Setup");
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!username.trim()) {
      setError("Username is required.");
      return;
    }
    if (password.length < 8) {
      setError("Password must be at least 8 characters.");
      return;
    }
    if (password !== confirm) {
      setError("Passwords do not match.");
      return;
    }

    setSubmitting(true);
    try {
      await api.setupAdmin(username.trim(), password);
      await onComplete();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Setup failed");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="relative flex min-h-dvh items-center justify-center overflow-hidden bg-[#09090b] p-4">
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 z-0 h-[560px] overflow-hidden"
      >
        <div className="light-pool absolute inset-0" />
        <div className="grid-lines grid-backdrop-mask h-full w-full" />
      </div>

      <div className="glass relative z-10 w-full max-w-[380px] rounded-2xl p-6 sm:p-7">
        <div className="space-y-4">
          <DeepwellMark size="md" />
          <div className="space-y-1">
            <h1 className="text-xl font-semibold tracking-tight text-zinc-50">
              Create administrator account
            </h1>
            <p className="text-xs leading-relaxed text-zinc-400">
              First-run setup for this registry. Registration closes automatically once created.
            </p>
          </div>
        </div>

        <form onSubmit={handleSubmit} className="mt-6 space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="setup-username" className="text-xs text-zinc-300">
              Username
            </Label>
            <Input
              id="setup-username"
              autoComplete="username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              required
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="setup-password" className="text-xs text-zinc-300">
              Password
            </Label>
            <Input
              id="setup-password"
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder="At least 8 characters"
              required
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="setup-confirm" className="text-xs text-zinc-300">
              Confirm password
            </Label>
            <Input
              id="setup-confirm"
              type="password"
              autoComplete="new-password"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
              required
            />
          </div>

          {error && (
            <p className="rounded-lg border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-3 py-2 text-xs text-[#ef4d4d]">
              {error}
            </p>
          )}

          <Button type="submit" disabled={submitting} className="mt-2 h-10 w-full">
            {submitting ? "Creating account..." : "Create administrator"}
          </Button>
        </form>
      </div>
    </div>
  );
}
