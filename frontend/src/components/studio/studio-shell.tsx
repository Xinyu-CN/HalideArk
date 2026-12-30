"use client";

import * as React from "react";
import { usePathname, useRouter } from "next/navigation";
import { LogOut } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { LogoMark, TopNav, type NavLinkItem } from "@/components/media/top-nav";
import { api, AUTH_UNAUTHORIZED_EVENT, ensureFreshSession } from "@/lib/api/client";
import type { AdminUser, EndpointStatus, ReplicaStatus, ScrubJobStatus } from "@/lib/api/types";

export function replicaBadgeVariant(status: ReplicaStatus): "healthy" | "syncing" | "anomaly" {
  if (status === "HEALTHY") return "healthy";
  if (status === "SYNCING") return "syncing";
  return "anomaly";
}

export function endpointStatusBadgeVariant(
  status: EndpointStatus,
): "healthy" | "syncing" | "anomaly" | "outline" {
  if (status === "HEALTHY") return "healthy";
  if (status === "DEGRADED") return "syncing";
  if (status === "OFFLINE") return "anomaly";
  return "outline";
}

export function scrubStatusBadgeVariant(
  status: ScrubJobStatus,
): "healthy" | "syncing" | "anomaly" | "outline" {
  if (status === "COMPLETED") return "healthy";
  if (status === "RUNNING" || status === "PENDING") return "syncing";
  if (status === "FAILED") return "anomaly";
  return "outline";
}

export function StudioShell({
  actions,
  children,
  fullHeight = false,
}: {
  actions?: React.ReactNode;
  children: React.ReactNode;
  fullHeight?: boolean;
}) {
  const pathname = usePathname();
  const router = useRouter();
  const [user, setUser] = React.useState<AdminUser | null>(null);
  const [checking, setChecking] = React.useState(true);

  React.useEffect(() => {
    let active = true;
    api
      .getCurrentUser()
      .then((me) => {
        if (!active) return;
        setUser(me);
        setChecking(false);
      })
      .catch(() => {
        if (!active) return;
        const next = encodeURIComponent(pathname || "/studio");
        router.replace(`/login?next=${next}`);
      });
    return () => {
      active = false;
    };
  }, [pathname, router]);

  // Redirect to login whenever background refresh fails across any tab or component,
  // and proactively refresh cookies before 15m access-token expiry so <img>/<video> tags never hit 401.
  React.useEffect(() => {
    const onUnauthorized = () => {
      const next = encodeURIComponent(pathname || "/studio");
      router.replace(`/login?next=${next}`);
    };
    window.addEventListener(AUTH_UNAUTHORIZED_EVENT, onUnauthorized);

    const KEEP_ALIVE_MS = 10 * 60 * 1000;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void ensureFreshSession();
      }
    }, KEEP_ALIVE_MS);

    const onVisibility = () => {
      if (document.visibilityState === "visible") {
        void ensureFreshSession(KEEP_ALIVE_MS);
      }
    };
    document.addEventListener("visibilitychange", onVisibility);

    return () => {
      window.removeEventListener(AUTH_UNAUTHORIZED_EVENT, onUnauthorized);
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [pathname, router]);

  const handleLogout = async () => {
    try {
      await api.logout();
    } catch {
      // proceed to login regardless
    }
    router.replace("/login");
  };

  const links: NavLinkItem[] = [
    { href: "/studio", label: "图库", active: pathname === "/studio" },
    { href: "/studio/storage", label: "存储与巡检", active: pathname.startsWith("/studio/storage") },
    {
      href: "/studio/watermark-trace",
      label: "盲水印溯源",
      active: pathname.startsWith("/studio/watermark-trace"),
    },
    { href: "/", label: "公开画廊", active: false },
  ];

  return (
    <div className={fullHeight ? "flex h-screen flex-col overflow-hidden bg-background" : "flex min-h-screen flex-col bg-background"}>
      <TopNav
        brand={<LogoMark href="/studio" label="HalideArk Studio" />}
        links={links}
        className="gap-4 overflow-x-auto px-4"
        actions={
          <div className="flex items-center gap-1">
            {actions}
            {user && (
              <Button
                variant="ghost"
                size="icon-sm"
                title={`退出登录 (${user.username})`}
                aria-label="退出登录"
                onClick={handleLogout}
              >
                <LogOut className="size-4" />
              </Button>
            )}
          </div>
        }
      />
      {checking ? (
        <div className="mx-auto flex w-full max-w-[1400px] flex-1 flex-col gap-4 p-6">
          <Skeleton className="h-8 w-48" />
          <Skeleton className="h-64 w-full" />
        </div>
      ) : (
        children
      )}
    </div>
  );
}
