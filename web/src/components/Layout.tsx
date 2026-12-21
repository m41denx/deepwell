import type { ReactNode } from "react";
import { Link, useLocation } from "wouter";
import {
  Compass,
  FolderArchive,
  LayoutDashboard,
  LogOut,
  ScrollText,
  Settings,
} from "lucide-react";
import type { User } from "@/lib/api";
import { useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { JobsPopover } from "@/components/JobsPopover";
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
  { href: "/activity", label: "Activity log", icon: ScrollText },
  { href: "/settings", label: "Settings", icon: Settings },
] as const;

export function DeepWellGlyph({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="none" aria-hidden="true">
      <ellipse cx="12" cy="6.5" rx="7.5" ry="2.75" stroke="currentColor" strokeWidth="1.9" />
      <path
        d="M4.5 6.5V12c0 1.52 3.36 2.75 7.5 2.75s7.5-1.23 7.5-2.75V6.5"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeOpacity="0.82"
      />
      <path
        d="M6.25 13.4V17.5c0 1.24 2.57 2.25 5.75 2.25s5.75-1.01 5.75-2.25v-4.1"
        stroke="currentColor"
        strokeWidth="1.6"
        strokeOpacity="0.52"
      />
    </svg>
  );
}

export function DeepwellMark({
  size = "md",
  showLabel = true,
}: {
  size?: "sm" | "md";
  showLabel?: boolean;
}) {
  const tile = size === "sm" ? "size-6 rounded-md" : "size-7 rounded-lg";
  const glyph = size === "sm" ? "size-3.5" : "size-4";
  return (
    <span className="inline-flex items-center gap-2.5 select-none">
      <span
        className={cn(
          "flex shrink-0 items-center justify-center border border-white/20 bg-zinc-900 text-zinc-50 shadow-[inset_0_1px_0_0_rgba(255,255,255,0.16)]",
          tile,
        )}
      >
        <DeepWellGlyph className={glyph} />
      </span>
      {showLabel && (
        <span className="truncate text-sm font-semibold tracking-tight text-zinc-100">
          DeepWell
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
  if (location === "/activity" || location === "/jobs") return [{ label: "Activity log" }];
  if (location === "/settings") return [{ label: "Settings" }];
  return [{ label: "DeepWell" }];
}

export function Layout({ user, onLogout, children }: LayoutProps) {
  const [location] = useLocation();
  const { connected } = useSSE();

  const isNavActive = (href: string) => {
    if (href === "/") return location === "/";
    return location === href || location.startsWith(`${href}/`);
  };

  const crumbs = buildBreadcrumbs(location);

  return (
    <TooltipProvider delayDuration={150}>
      <SidebarProvider defaultOpen>
        <Sidebar collapsible="icon">
          <SidebarHeader className="h-13 justify-center border-b border-sidebar-border px-2">
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  asChild
                  size="default"
                  tooltip="DeepWell"
                  className="hover:bg-transparent group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:p-0!"
                >
                  <Link href="/">
                    <span className="flex size-6 shrink-0 items-center justify-center rounded-md border border-white/20 bg-zinc-900 text-zinc-50 shadow-[inset_0_1px_0_0_rgba(255,255,255,0.16)]">
                      <DeepWellGlyph className="size-3.5" />
                    </span>
                    <span className="text-[14px] font-semibold tracking-tight text-zinc-100 group-data-[collapsible=icon]:hidden">
                      DeepWell
                    </span>
                  </Link>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarHeader>

          <SidebarContent className="py-2">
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

        <SidebarInset className="relative min-w-0 overflow-x-hidden bg-[#09090b] text-zinc-100">
          {/* Subtle hyprr grid + quiet radial light pool (no shader wave) */}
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
              <JobsPopover />
            </div>
          </header>

          <main className="relative z-10 mx-auto w-full min-w-0 max-w-[1200px] flex-1 px-4 py-7 sm:px-6 lg:px-8">
            {children}
          </main>
        </SidebarInset>
      </SidebarProvider>
    </TooltipProvider>
  );
}
