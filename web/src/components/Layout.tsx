import type { ReactNode } from "react";
import { Link, useLocation } from "wouter";
import {
  Activity,
  Compass,
  FolderArchive,
  LayoutDashboard,
  LogOut,
  Settings,
} from "lucide-react";
import type { User } from "@/lib/api";
import { useSSE } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Separator } from "@/components/ui/separator";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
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

const NAV_ITEMS = [
  { href: "/", label: "Dashboard", icon: LayoutDashboard },
  { href: "/explore", label: "Explore", icon: Compass },
  { href: "/library", label: "Library", icon: FolderArchive },
  { href: "/jobs", label: "Jobs", icon: Activity },
  { href: "/settings", label: "Settings", icon: Settings },
] as const;

export function DeepwellMark({
  size = "md",
  showLabel = true,
}: {
  size?: "sm" | "md";
  showLabel?: boolean;
}) {
  const tile = size === "sm" ? "size-6 rounded-md" : "size-7 rounded-md";
  return (
    <span className="inline-flex items-center gap-2.5 select-none">
      <span
        className={cn(
          "flex shrink-0 items-center justify-center bg-white text-zinc-950",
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

export function Layout({ user, onLogout, children }: LayoutProps) {
  const [location] = useLocation();
  const { connected, activeTransferCount } = useSSE();

  const isNavActive = (href: string) => {
    if (href === "/") return location === "/";
    return location === href || location.startsWith(`${href}/`);
  };

  return (
    <TooltipProvider delayDuration={150}>
      <SidebarProvider defaultOpen>
        <Sidebar collapsible="icon">
          <SidebarHeader className="h-12 justify-center border-b border-sidebar-border px-3">
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton asChild size="sm" tooltip="deepwell" className="hover:bg-transparent">
                  <Link href="/">
                    <span className="flex size-5 shrink-0 items-center justify-center rounded bg-white text-zinc-950">
                      <svg viewBox="0 0 24 24" className="size-3" fill="none" aria-hidden="true">
                        <circle cx="12" cy="12" r="7.5" stroke="currentColor" strokeWidth="2.4" />
                        <circle cx="12" cy="12" r="2.75" fill="currentColor" />
                      </svg>
                    </span>
                    <span className="font-semibold tracking-tight text-zinc-100">deepwell</span>
                  </Link>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarHeader>

          <SidebarContent>
            <SidebarGroup>
              <SidebarGroupContent>
                <SidebarMenu>
                  {NAV_ITEMS.map(({ href, label, icon: Icon }) => {
                    const active = isNavActive(href);
                    return (
                      <SidebarMenuItem key={href}>
                        <SidebarMenuButton asChild isActive={active} tooltip={label}>
                          <Link href={href}>
                            <Icon className="size-4" strokeWidth={1.75} />
                            <span>{label}</span>
                          </Link>
                        </SidebarMenuButton>
                        {href === "/jobs" && activeTransferCount > 0 && (
                          <SidebarMenuBadge className="font-mono text-[10px] text-[#5b9cf3] tabular-nums">
                            {activeTransferCount}
                          </SidebarMenuBadge>
                        )}
                      </SidebarMenuItem>
                    );
                  })}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          </SidebarContent>

          <SidebarFooter className="border-t border-sidebar-border p-2">
            <div className="flex items-center justify-between px-2 py-1 font-mono text-[11px] text-zinc-500 group-data-[collapsible=icon]:hidden">
              <span className="truncate">{user?.username ?? "admin"}</span>
              <span className={connected ? "text-[#3ec46d]" : "text-zinc-500"}>
                {connected ? "connected" : "offline"}
              </span>
            </div>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  tooltip={`Sign out (${user?.username ?? "admin"})`}
                  onClick={() => void onLogout()}
                  className="text-zinc-400 hover:text-zinc-100 cursor-pointer"
                >
                  <LogOut className="size-4" strokeWidth={1.75} />
                  <span>Sign out</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarFooter>
          <SidebarRail />
        </Sidebar>

        <SidebarInset className="relative bg-[#09090b] text-zinc-100">
          {/* Subtle 56px grid backdrop (no shader wave) */}
          <div
            aria-hidden="true"
            className="pointer-events-none fixed inset-0 -z-10 overflow-hidden"
          >
            <div className="grid-lines grid-backdrop-mask h-[520px] w-full" />
          </div>

          <header className="sticky top-0 z-30 flex h-12 shrink-0 items-center justify-between gap-2 border-b border-white/[0.07] bg-[#09090b]/85 px-4 backdrop-blur-xl">
            <div className="flex items-center gap-2">
              <SidebarTrigger className="-ml-1 text-zinc-400 hover:text-white cursor-pointer" />
              <Separator orientation="vertical" className="h-4" />
              <span className="font-mono text-xs text-zinc-400">
                {NAV_ITEMS.find((i) => isNavActive(i.href))?.label ?? "Deepwell"}
              </span>
            </div>

            {activeTransferCount > 0 && (
              <Link href="/jobs">
                <Badge variant="info" className="tabular-nums">
                  {activeTransferCount} active
                </Badge>
              </Link>
            )}
          </header>

          <main className="mx-auto w-full max-w-6xl flex-1 px-4 py-6 sm:px-6 lg:px-8">
            {children}
          </main>
        </SidebarInset>
      </SidebarProvider>
    </TooltipProvider>
  );
}
