import { useState, type ReactNode } from "react";
import { Link, useLocation } from "wouter";
import {
  Activity,
  Check,
  Compass,
  Copy,
  FolderArchive,
  LayoutDashboard,
  LogOut,
  Settings,
} from "lucide-react";
import type { User } from "@/lib/api";
import { useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  SidebarTrigger,
} from "@/components/ui/sidebar";
import { TooltipProvider } from "@/components/ui/tooltip";

interface LayoutProps {
  user?: User;
  onLogout: () => Promise<void> | void;
  children: ReactNode;
}

const REGISTRY_NAV = [
  { href: "/", label: "Overview", icon: LayoutDashboard },
  { href: "/explore", label: "Explore", icon: Compass },
  { href: "/library", label: "Library", icon: FolderArchive },
] as const;

const SYSTEM_NAV = [
  { href: "/jobs", label: "Transfers", icon: Activity },
  { href: "/settings", label: "Settings", icon: Settings },
] as const;

export function DeepwellMark({
  size = "md",
  showLabel = true,
}: {
  size?: "sm" | "md";
  showLabel?: boolean;
}) {
  const tile = size === "sm" ? "size-6 rounded-md" : "size-7 rounded-lg";
  return (
    <span className="inline-flex items-center gap-2.5 select-none">
      <span
        className={cn(
          "flex shrink-0 items-center justify-center bg-zinc-50 text-zinc-950 shadow-xs",
          tile,
        )}
      >
        <svg viewBox="0 0 24 24" className="size-3.5" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="7.5" stroke="currentColor" strokeWidth="2.2" />
          <circle cx="12" cy="12" r="2.75" fill="currentColor" />
        </svg>
      </span>
      {showLabel && (
        <span className="truncate text-sm font-semibold tracking-tight text-zinc-100">
          deepwell
        </span>
      )}
    </span>
  );
}

interface Crumb {
  label: string;
  href?: string;
}

function buildBreadcrumbs(location: string): Crumb[] {
  if (location === "/") return [{ label: "Overview" }];
  if (location === "/explore") return [{ label: "Explore" }];
  if (location.startsWith("/explore/")) {
    const parts = location.split("/").filter(Boolean);
    const repo =
      parts.length >= 4
        ? `${decodeURIComponent(parts[2])}/${decodeURIComponent(parts[3])}`
        : "Inspect";
    return [{ label: "Explore", href: "/explore" }, { label: repo }];
  }
  if (location === "/library") return [{ label: "Library" }];
  if (location.startsWith("/library/")) {
    return [{ label: "Library", href: "/library" }, { label: "Repository" }];
  }
  if (location === "/jobs") return [{ label: "Transfers" }];
  if (location === "/settings") return [{ label: "Settings" }];
  return [{ label: "Deepwell" }];
}

export function Layout({ user, onLogout, children }: LayoutProps) {
  const [location] = useLocation();
  const { connected, activeTransferCount } = useSSE();
  const [copiedEndpoint, setCopiedEndpoint] = useState(false);

  const isNavActive = (href: string) => {
    if (href === "/") return location === "/";
    return location === href || location.startsWith(`${href}/`);
  };

  const crumbs = buildBreadcrumbs(location);
  const endpointOrigin = typeof window !== "undefined" ? window.location.origin : "";

  const handleCopyEndpoint = async () => {
    try {
      await navigator.clipboard.writeText(`export HF_ENDPOINT=${endpointOrigin}`);
      setCopiedEndpoint(true);
      window.setTimeout(() => setCopiedEndpoint(false), 1800);
    } catch {
      // ignore clipboard errors
    }
  };

  return (
    <TooltipProvider delayDuration={150}>
      <SidebarProvider defaultOpen>
        <Sidebar collapsible="icon">
          <SidebarHeader className="h-13 justify-center border-b border-sidebar-border px-3">
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  asChild
                  size="sm"
                  tooltip="deepwell"
                  className="hover:bg-transparent"
                >
                  <Link href="/">
                    <span className="flex size-5 shrink-0 items-center justify-center rounded-md bg-zinc-50 text-zinc-950">
                      <svg viewBox="0 0 24 24" className="size-3" fill="none" aria-hidden="true">
                        <circle cx="12" cy="12" r="7.5" stroke="currentColor" strokeWidth="2.4" />
                        <circle cx="12" cy="12" r="2.75" fill="currentColor" />
                      </svg>
                    </span>
                    <span className="text-[14px] font-semibold tracking-tight text-zinc-100">
                      deepwell
                    </span>
                  </Link>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarHeader>

          <SidebarContent className="px-1.5 py-2">
            <SidebarGroup>
              <SidebarGroupLabel className="px-2 text-[11px] font-medium text-zinc-500">
                Registry
              </SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  {REGISTRY_NAV.map(({ href, label, icon: Icon }) => (
                    <SidebarMenuItem key={href}>
                      <SidebarMenuButton asChild isActive={isNavActive(href)} tooltip={label}>
                        <Link href={href}>
                          <Icon className="size-4" strokeWidth={1.65} />
                          <span>{label}</span>
                        </Link>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  ))}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>

            <SidebarGroup>
              <SidebarGroupLabel className="px-2 text-[11px] font-medium text-zinc-500">
                System
              </SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  {SYSTEM_NAV.map(({ href, label, icon: Icon }) => (
                    <SidebarMenuItem key={href}>
                      <SidebarMenuButton asChild isActive={isNavActive(href)} tooltip={label}>
                        <Link href={href}>
                          <Icon className="size-4" strokeWidth={1.65} />
                          <span>{label}</span>
                        </Link>
                      </SidebarMenuButton>
                      {href === "/jobs" && activeTransferCount > 0 && (
                        <SidebarMenuBadge className="font-mono text-[11px] text-[#5b9cf3] tabular-nums">
                          {activeTransferCount}
                        </SidebarMenuBadge>
                      )}
                    </SidebarMenuItem>
                  ))}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          </SidebarContent>

          <SidebarFooter className="border-t border-sidebar-border p-2">
            <div className="flex items-center justify-between gap-2 px-2 py-1 text-xs text-zinc-400 group-data-[collapsible=icon]:hidden">
              <span className="truncate font-medium text-zinc-300">
                {user?.username ?? "admin"}
              </span>
              <span className="inline-flex shrink-0 items-center gap-1.5 text-[11px] text-zinc-500">
                <span
                  className={cn(
                    "size-1.5 rounded-full",
                    connected ? "bg-[#3ec46d]" : "bg-zinc-600",
                  )}
                />
                {connected ? "Live" : "Offline"}
              </span>
            </div>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  tooltip={`Sign out (${user?.username ?? "admin"})`}
                  onClick={() => void onLogout()}
                  className="cursor-pointer text-zinc-400 hover:text-zinc-100"
                >
                  <LogOut className="size-4" strokeWidth={1.65} />
                  <span>Sign out</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarFooter>
          <SidebarRail />
        </Sidebar>

        <SidebarInset className="relative overflow-x-clip bg-[#09090b] text-zinc-100">
          {/* Visible subtle hyprr grid + quiet radial light pool (no shader wave) */}
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-0 top-0 z-0 h-[520px] overflow-hidden"
          >
            <div className="light-pool absolute inset-0" />
            <div className="grid-lines grid-backdrop-mask h-full w-full" />
          </div>

          <header className="sticky top-0 z-30 flex h-13 shrink-0 items-center justify-between gap-3 border-b border-white/[0.07] bg-[#09090b]/80 px-4 backdrop-blur-xl sm:px-6">
            <div className="flex min-w-0 items-center gap-2.5">
              <SidebarTrigger className="-ml-1 cursor-pointer text-zinc-400 hover:text-white" />
              <Separator orientation="vertical" className="h-4 bg-white/10" />
              <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-2 text-sm">
                {crumbs.map((crumb, idx) => (
                  <span key={`${crumb.label}-${idx}`} className="flex min-w-0 items-center gap-2">
                    {idx > 0 && <span className="text-zinc-600">/</span>}
                    {crumb.href ? (
                      <Link
                        href={crumb.href}
                        className="shrink-0 text-zinc-400 transition-colors hover:text-zinc-100"
                      >
                        {crumb.label}
                      </Link>
                    ) : (
                      <span className="truncate font-medium text-zinc-200">{crumb.label}</span>
                    )}
                  </span>
                ))}
              </nav>
            </div>

            <div className="flex shrink-0 items-center gap-2">
              {activeTransferCount > 0 && (
                <Link href="/jobs">
                  <Badge variant="info" className="tabular-nums">
                    <span className="size-1.5 rounded-full bg-[#5b9cf3]" />
                    {activeTransferCount} active
                  </Badge>
                </Link>
              )}
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => void handleCopyEndpoint()}
                className="hidden gap-1.5 font-mono text-[11px] text-zinc-400 sm:inline-flex"
                title={`Copy export HF_ENDPOINT=${endpointOrigin}`}
              >
                {copiedEndpoint ? (
                  <>
                    <Check className="size-3 text-[#3ec46d]" strokeWidth={2} />
                    <span className="font-sans text-zinc-200">Endpoint copied</span>
                  </>
                ) : (
                  <>
                    <Copy className="size-3" strokeWidth={1.75} />
                    <span>HF_ENDPOINT</span>
                  </>
                )}
              </Button>
            </div>
          </header>

          <main className="relative z-10 mx-auto w-full max-w-[1200px] flex-1 px-4 py-7 sm:px-6 lg:px-8">
            {children}
          </main>
        </SidebarInset>
      </SidebarProvider>
    </TooltipProvider>
  );
}
