import { useState, type ReactNode } from "react";
import { Link, useLocation } from "wouter";
import { motion, useReducedMotion } from "motion/react";
import {
  Activity,
  Compass,
  FolderArchive,
  LayoutDashboard,
  LogOut,
  Menu,
  Settings,
  X,
} from "lucide-react";
import type { User } from "../lib/api";
import { useSSE } from "../lib/sse";

interface LayoutProps {
  user?: User;
  onLogout: () => Promise<void> | void;
  children: ReactNode;
}

const NAV_ITEMS = [
  { href: "/", label: "Dashboard", icon: LayoutDashboard },
  { href: "/explore", label: "Explore HF", icon: Compass },
  { href: "/library", label: "Library", icon: FolderArchive },
  { href: "/jobs", label: "Jobs", icon: Activity },
  { href: "/settings", label: "Settings", icon: Settings },
] as const;

export function DeepwellMark({ size = "md" }: { size?: "sm" | "md" }) {
  const tile = size === "sm" ? "size-7 rounded-md" : "size-8 rounded-lg";
  return (
    <span className="inline-flex items-center gap-2.5 select-none">
      <span
        className={`flex ${tile} items-center justify-center bg-white text-zinc-950 shadow-[0_1px_0_0_rgba(255,255,255,0.4)]`}
      >
        <svg viewBox="0 0 24 24" className="size-4" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="7.5" stroke="currentColor" strokeWidth="2.1" />
          <circle cx="12" cy="12" r="2.75" fill="currentColor" />
        </svg>
      </span>
      <span className="text-[15px] font-semibold tracking-tight text-zinc-50">
        deepwell
      </span>
    </span>
  );
}

export function Layout({ user, onLogout, children }: LayoutProps) {
  const [location] = useLocation();
  const { connected, activeTransferCount } = useSSE();
  const reducedMotion = useReducedMotion();
  const [mobileOpen, setMobileOpen] = useState(false);

  const isNavActive = (href: string) => {
    if (href === "/") return location === "/";
    return location === href || location.startsWith(`${href}/`);
  };

  return (
    <div className="relative flex min-h-dvh flex-col bg-[#09090b] text-zinc-100">
      {/* Subtle 56px grid backdrop under top-centered radial fade mask (NO shader wave) */}
      <div
        aria-hidden="true"
        className="pointer-events-none fixed inset-x-0 top-0 -z-10 h-[560px] overflow-hidden"
      >
        <div className="grid-lines grid-backdrop-mask h-full w-full" />
        <div className="absolute inset-0 bg-[radial-gradient(50%_45%_at_50%_0%,rgba(255,255,255,0.045),transparent_72%)]" />
      </div>

      {/* Floating sticky pill navbar */}
      <header className="sticky top-0 z-50 px-3 pt-3 sm:px-6 sm:pt-4">
        <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-2 rounded-full border border-white/10 bg-[#09090b]/75 py-2 pr-2 pl-3.5 shadow-[inset_0_1px_0_0_rgba(255,255,255,0.06),0_14px_40px_-14px_rgba(0,0,0,0.85)] backdrop-blur-xl">
          <Link href="/" className="shrink-0 focus:outline-none">
            <DeepwellMark size="sm" />
          </Link>

          {/* Desktop nav links */}
          <nav className="hidden items-center gap-1 md:flex" aria-label="Main navigation">
            {NAV_ITEMS.map(({ href, label }) => {
              const active = isNavActive(href);
              return (
                <Link
                  key={href}
                  href={href}
                  className={`rounded-full px-3.5 py-1.5 text-sm transition-colors ${
                    active
                      ? "bg-white/10 font-medium text-white shadow-[inset_0_1px_0_0_rgba(255,255,255,0.08)]"
                      : "text-zinc-400 hover:bg-white/[0.04] hover:text-zinc-100"
                  }`}
                >
                  {label}
                </Link>
              );
            })}
          </nav>

          {/* Right controls: active transfer pill + sign out */}
          <div className="flex items-center gap-1.5">
            <Link
              href="/jobs"
              title={
                activeTransferCount > 0
                  ? `${activeTransferCount} active transfer(s)`
                  : connected
                    ? "Live event stream connected"
                    : "Reconnecting event stream"
              }
              className={`matte inline-flex h-9 items-center gap-2 rounded-full px-3 font-mono text-xs ${
                activeTransferCount > 0
                  ? "border-[#5b9cf3]/35 bg-[#5b9cf3]/10 text-[#5b9cf3]"
                  : "text-zinc-300"
              }`}
            >
              <span className="relative flex size-2 items-center justify-center">
                {activeTransferCount > 0 && !reducedMotion && (
                  <motion.span
                    className="absolute inset-0 rounded-full bg-[#5b9cf3]"
                    initial={{ scale: 1, opacity: 0.75 }}
                    animate={{ scale: [1, 2.2, 2.2], opacity: [0.75, 0, 0] }}
                    transition={{
                      duration: 1.6,
                      times: [0, 0.7, 1],
                      repeat: Infinity,
                      ease: "easeInOut",
                    }}
                  />
                )}
                <span
                  className={`relative size-2 rounded-full ${
                    activeTransferCount > 0
                      ? "bg-[#5b9cf3]"
                      : connected
                        ? "bg-[#3ec46d]"
                        : "bg-zinc-500"
                  }`}
                />
              </span>
              <span>
                {activeTransferCount > 0 ? `${activeTransferCount} active` : "idle"}
              </span>
            </Link>

            <button
              type="button"
              onClick={() => void onLogout()}
              title={user ? `Sign out (${user.username})` : "Sign out"}
              className="matte inline-flex h-9 items-center gap-1.5 rounded-full px-3 text-xs text-zinc-400 hover:text-zinc-100 cursor-pointer"
            >
              <LogOut className="size-3.5" strokeWidth={1.75} />
              <span className="hidden sm:inline">Sign out</span>
            </button>

            <button
              type="button"
              onClick={() => setMobileOpen((v) => !v)}
              aria-label="Toggle navigation menu"
              className="matte inline-flex size-9 items-center justify-center rounded-full text-zinc-300 md:hidden cursor-pointer"
            >
              {mobileOpen ? (
                <X className="size-4" strokeWidth={1.75} />
              ) : (
                <Menu className="size-4" strokeWidth={1.75} />
              )}
            </button>
          </div>
        </div>

        {/* Mobile navigation panel */}
        {mobileOpen && (
          <div className="glass mx-auto mt-2 max-w-5xl rounded-2xl p-2 md:hidden">
            <nav className="flex flex-col gap-1">
              {NAV_ITEMS.map(({ href, label, icon: Icon }) => {
                const active = isNavActive(href);
                return (
                  <Link
                    key={href}
                    href={href}
                    onClick={() => setMobileOpen(false)}
                    className={`flex items-center gap-2.5 rounded-xl px-3.5 py-2.5 text-sm transition-colors ${
                      active
                        ? "bg-white/10 font-medium text-white"
                        : "text-zinc-400 hover:bg-white/[0.04] hover:text-zinc-100"
                    }`}
                  >
                    <Icon className="size-4" strokeWidth={1.75} />
                    {label}
                  </Link>
                );
              })}
            </nav>
          </div>
        )}
      </header>

      {/* Main page content */}
      <main className="mx-auto w-full max-w-5xl flex-1 px-4 pt-8 pb-20 sm:px-6 sm:pt-10">
        {children}
      </main>

      {/* Minimal pill-aligned footer */}
      <footer className="mx-auto w-full max-w-5xl px-4 pb-8 sm:px-6">
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-white/[0.07] bg-white/[0.015] px-5 py-3 text-xs text-zinc-500">
          <div className="flex items-center gap-2 font-mono">
            <span className="text-zinc-300">deepwell</span>
            <span className="text-zinc-600">//</span>
            <span>self-hosted hf mirror &amp; registry</span>
          </div>
          <div className="flex items-center gap-3 font-mono">
            {user && <span>admin: {user.username}</span>}
            <span className="text-zinc-600">·</span>
            <span className={connected ? "text-[#3ec46d]" : "text-zinc-500"}>
              {connected ? "sse live" : "sse offline"}
            </span>
          </div>
        </div>
      </footer>
    </div>
  );
}
