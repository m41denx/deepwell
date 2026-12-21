import { useState, type FormEvent } from "react";
import { motion, useReducedMotion } from "motion/react";
import { api, APIError, type User } from "../lib/api";
import { DeepwellMark } from "../components/Layout";

interface LoginPageProps {
  onLogin: (user: User) => void;
}

export function LoginPage({ onLogin }: LoginPageProps) {
  const reducedMotion = useReducedMotion();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      const res = await api.login(username.trim(), password);
      onLogin(res.user);
    } catch (err) {
      if (err instanceof APIError) {
        setError(err.message);
      } else {
        setError("Sign in failed. Check your credentials.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="relative flex min-h-dvh flex-col items-center justify-center bg-[#09090b] px-4 py-12 text-zinc-100">
      <div
        aria-hidden="true"
        className="pointer-events-none fixed inset-x-0 top-0 -z-10 h-[520px] overflow-hidden"
      >
        <div className="grid-lines grid-backdrop-mask h-full w-full" />
        <div className="absolute inset-0 bg-[radial-gradient(50%_45%_at_50%_0%,rgba(255,255,255,0.05),transparent_72%)]" />
      </div>

      <motion.div
        initial={reducedMotion ? false : { opacity: 0, y: 12 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.25, ease: "easeOut" }}
        className="w-full max-w-sm"
      >
        <div className="mb-8 flex flex-col items-center text-center">
          <DeepwellMark size="md" />
          <p className="mt-5 font-mono text-[11px] uppercase tracking-[0.2em] text-zinc-400">
            Operator Console
          </p>
          <h1 className="mt-2 text-2xl font-semibold tracking-tight text-white">
            Sign in to Deepwell.
          </h1>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="glass space-y-4 rounded-2xl p-6">
          {error && (
            <div className="rounded-xl border border-[#ef4d4d]/30 bg-[#ef4d4d]/10 px-3.5 py-2.5 text-xs text-[#ef4d4d]">
              {error}
            </div>
          )}

          <div>
            <label
              htmlFor="login-username"
              className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400"
            >
              Username
            </label>
            <input
              id="login-username"
              type="text"
              autoComplete="username"
              required
              autoFocus
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              className="matte-input w-full rounded-xl px-3.5 py-2.5 text-sm text-white placeholder:text-zinc-600"
              placeholder="admin"
            />
          </div>

          <div>
            <label
              htmlFor="login-password"
              className="mb-1.5 block font-mono text-[11px] uppercase tracking-[0.15em] text-zinc-400"
            >
              Password
            </label>
            <input
              id="login-password"
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              className="matte-input w-full rounded-xl px-3.5 py-2.5 text-sm text-white placeholder:text-zinc-600"
              placeholder="••••••••"
            />
          </div>

          <button
            type="submit"
            disabled={submitting}
            className="mt-2 inline-flex h-11 w-full items-center justify-center rounded-xl bg-white px-5 text-sm font-medium text-zinc-950 transition-opacity hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {submitting ? "Signing in..." : "Sign in"}
          </button>
        </form>
      </motion.div>
    </div>
  );
}
