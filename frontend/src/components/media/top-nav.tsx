import * as React from "react";
import Link from "next/link";
import { Aperture } from "lucide-react";
import { cn } from "@/lib/utils";
import { ThemeToggle } from "./theme-toggle";

export interface NavLinkItem {
  href: string;
  label: string;
  active?: boolean;
}

export function LogoMark({ href = "/", label = "LuminaVault" }: { href?: string; label?: string }) {
  return (
    <Link href={href} className="flex shrink-0 items-center gap-2 whitespace-nowrap text-sm font-semibold tracking-tight">
      <Aperture className="size-5 shrink-0" />
      <span>{label}</span>
    </Link>
  );
}

export function TopNav({
  links = [],
  brand,
  actions,
  className,
}: {
  links?: NavLinkItem[];
  brand?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <header className={cn("sticky top-0 z-30 flex h-14 shrink-0 items-center gap-4 border-b bg-sidebar px-4 sm:gap-6 sm:px-6", className)}>
      {brand ?? <LogoMark />}
      <nav className="flex min-w-0 items-center gap-1 overflow-x-auto">
        {links.map((link) => (
          <Link
            key={link.href}
            href={link.href}
            className={cn(
              "shrink-0 whitespace-nowrap rounded-md px-3 py-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground",
              link.active && "bg-accent text-foreground",
            )}
          >
            {link.label}
          </Link>
        ))}
      </nav>
      <div className="ml-auto flex shrink-0 items-center gap-1">
        {actions}
        <ThemeToggle />
      </div>
    </header>
  );
}
