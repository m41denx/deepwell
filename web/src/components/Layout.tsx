import { useState, type ReactNode } from "react";
import { Link, useLocation } from "wouter";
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
import type { User } from "@/lib/api";
import { useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

interface LayoutProps {
  user?: User;
  onLogout: () => Promise<void> | void;
  children: ReactNode;
}

const NAV_ITEMS = [
  { href: "/", label: "Dashboard", icon: LayoutDashboard },
  { href: "/explore", label: "Explore", icon: Compass },
  { href: "/library", label: "Library", icon: FolderArchive },
  { href: "/jobs", label: "Jobs", icon: Activity },
  { href: "/settings", label: "Settings", icon: Settings },
] as const;

export function DeepwellMark({ size = "md" }: { size?: "sm" | "md" }) {
  const tile = size === "sm" ? "size-6 rounded-md" : "size-7 rounded-md";
  return (
    <span className="inline-flex items-center gap-2.5 select-none">
      <span className={cn("flex items-center justify-center bg-white text-zinc-950", tile)}>
        <svg viewBox="0 0 24 24" className="size-3.5" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="7.5" stroke="currentColor" strokeWidth="2.2" />
          <circle cx="12" cy="12" r="2.75" fill="currentColor" />
        </svg>
      </span>
      <span className="text-sm font-semibold tracking-tight text-zinc-100">deepwell</span>
    </span>
  );
}

export function Layout({ user, onLogout, children }: LayoutProps) {
  const [location] = useLocation();
  const { connected, activeTransferCount } = useSSE();
  const [mobileOpen, setMobileOpen] = useState(false);

  const isNavActive = (href: string) => {
    if (href === "/") return location === "/";
    return location === href || location.startsWith(`${href}/`);
  };

  const renderNav = (onSelect?: () => void) => (
    <nav className="flex flex-col gap-0.5" aria-label="Main navigation">
      {NAV_ITEMS.map(({ href, label, icon: Icon }) => {
        const active = isNavActive(href);
        return (
          <Link
            key={href}
            href={href}
            onClick={onSelect}
            className={cn(
              "flex items-center justify-between rounded-lg px-3 py-2 text-sm transition-colors",
              active
                ? "bg-white/[0.09] font-medium text-white shadow-[inset_0_1px_0_0_rgba(255,255,255,0.06)]"
                : "text-zinc-400 hover:bg-white/[0.04] hover:text-zinc-100",
            )}
          >
            <span className="flex items-center gap-2.5">
              <Icon className="size-4 shrink-0" strokeWidth={1.75} />
              <span>{label}</span>
            </span>
            {href === "/jobs" && activeTransferCount > 0 && (
              <Badge variant="info" className="h-5 px-1.5 text-[10px] tabular-nums">
                {activeTransferCount}
              </Badge>
            )}
          </Link>
        );
      })}
    </nav>
  );

  return (
    <div className="relative flex min-h-dvh bg-[#09090b] text-zinc-100">
      {/* Subtle 56px grid backdrop (no shader wave) */}
      <div
        aria-hidden="true"
        className="pointer-events-none fixed inset-0 -z-10 overflow-hidden"
      >
        <div className="grid-lines grid-backdrop-mask h-[520px] w-full" />
      </div>

      {/* Desktop Sidebar */}
      <aside className="hidden w-56 shrink-0 flex-col border-r border-white/[0.08] bg-[#0b0b0e]/85 backdrop-blur-xl md:flex">
        <div className="flex h-14 items-center border-b border-white/[0.07] px-4">
          <Link href="/" className="focus:outline-none">
            <DeepwellMark size="sm" />
          </Link>
        </div>

        <div className="flex-1 overflow-y-auto px-3 py-4">{renderNav()}</div>

        <div className="border-t border-white/[0.07] p-3 space-y-2.5">
          <div className="flex items-center justify-between px-2 font-mono text-[11px] text-zinc-500">
            <span className="truncate">{user?.username ?? "admin"}</span>
            <span className={connected ? "text-[#3ec46d]" : "text-zinc-500"}>
              {connected ? "connected" : "offline"}
            </span>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => void onLogout()}
            className="w-full justify-start text-zinc-400 hover:text-zinc-100"
          >
            <LogOut className="size-3.5" strokeWidth={1.75} />
            Sign out
          </Button>
        </div>
      </aside>

      {/* Main Column */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Mobile Header */}
        <header className="sticky top-0 z-40 flex h-14 items-center justify-between border-b border-white/[0.08] bg-[#09090b]/90 px-4 backdrop-blur-xl md:hidden">
          <Link href="/" className="focus:outline-none">
            <DeepwellMark size="sm" />
          </Link>
          <div className="flex items-center gap-2">
            {activeTransferCount > 0 && (
              <Link href="/jobs">
                <Badge variant="info" className="tabular-nums">
                  {activeTransferCount} active
                </Badge>
              </Link>
            )}
            <Button
              type="button"
              variant="secondary"
              size="icon-sm"
              aria-label="Toggle menu"
              onClick={() => setMobileOpen((v) => !v)}
            >
              {mobileOpen ? (
                <X className="size-4" strokeWidth={1.75} />
              ) : (
                <Menu className="size-4" strokeWidth={1.75} />
              )}
            </Button>
          </div>
        </header>

        {/* Mobile Drawer */}
        {mobileOpen && (
          <div className="border-b border-white/[0.08] bg-[#0c0c0f] p-3 md:hidden">
            {renderNav(() => setMobileOpen(false))}
            <div className="mt-3 border-t border-white/[0.07] pt-3">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => void onLogout()}
                className="w-full justify-start text-zinc-400"
              >
                <LogOut className="size-3.5" strokeWidth={1.75} />
                Sign out ({user?.username ?? "admin"})
              </Button>
            </div>
          </div>
        )}

        <main className="mx-auto w-full max-w-6xl flex-1 px-4 py-6 sm:px-6 lg:px-8">
          {children}
        </main>
      </div>
    </div>
  );
}
