"use client";

import * as React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Search } from "lucide-react";
import { cn } from "@/lib/utils";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "./dialog";

export interface CommandEntry {
  id: string;
  label: string;
  hint?: string;
  group?: string;
  icon?: React.ReactNode;
  onSelect: () => void;
}

interface CommandPaletteProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  entries: CommandEntry[];
  placeholder?: string;
  value: string;
  onValueChange: (value: string) => void;
  loading?: boolean;
  emptyText?: string;
  filter?: boolean;
}

/**
 * Accessible command search palette composed from Radix Dialog and a plain
 * input. Arrow keys move the active row, Enter runs it, Escape closes.
 */
function CommandPalette({
  open,
  onOpenChange,
  entries,
  placeholder = "搜索",
  value,
  onValueChange,
  loading,
  emptyText = "无匹配结果",
  filter = true,
}: CommandPaletteProps) {
  const [active, setActive] = React.useState(0);
  const itemRefs = React.useRef<(HTMLButtonElement | null)[]>([]);
  const visible = React.useMemo(() => {
    if (!filter || !value.trim()) return entries;
    const needle = value.trim().toLowerCase();
    return entries.filter((e) => `${e.label} ${e.hint ?? ""}`.toLowerCase().includes(needle));
  }, [entries, filter, value]);

  React.useEffect(() => {
    setActive(0);
  }, [value, entries.length]);

  React.useEffect(() => {
    itemRefs.current[active]?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const run = (entry: CommandEntry | undefined) => {
    if (!entry) return;
    entry.onSelect();
    onOpenChange(false);
  };

  const onKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActive((i) => Math.min(i + 1, Math.max(visible.length - 1, 0)));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setActive((i) => Math.max(i - 1, 0));
    } else if (event.key === "Enter") {
      event.preventDefault();
      run(visible[active]);
    }
  };

  let lastGroup: string | undefined;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent hideClose className="top-[20%] translate-y-0 gap-0 p-0 sm:max-w-xl">
        <DialogTitle className="sr-only">命令搜索</DialogTitle>
        <DialogDescription className="sr-only">输入关键字搜索资源或执行操作</DialogDescription>
        <div className="flex items-center gap-2 border-b px-3">
          <Search className="size-4 text-muted-foreground" />
          <input
            autoFocus
            value={value}
            onChange={(e) => onValueChange(e.target.value)}
            onKeyDown={onKeyDown}
            placeholder={placeholder}
            className="h-11 w-full bg-transparent text-sm outline-none placeholder:text-muted-foreground"
          />
        </div>
        <div role="listbox" className="max-h-80 overflow-y-auto p-1">
          {loading && <div className="px-3 py-6 text-center text-sm text-muted-foreground">搜索中</div>}
          {!loading && visible.length === 0 && (
            <div className="px-3 py-6 text-center text-sm text-muted-foreground">{emptyText}</div>
          )}
          {visible.map((entry, index) => {
            const showGroup = entry.group && entry.group !== lastGroup;
            lastGroup = entry.group;
            return (
              <React.Fragment key={entry.id}>
                {showGroup && <div className="px-2 py-1.5 text-xs text-muted-foreground">{entry.group}</div>}
                <button
                  ref={(el) => {
                    itemRefs.current[index] = el;
                  }}
                  type="button"
                  role="option"
                  aria-selected={index === active}
                  onMouseEnter={() => setActive(index)}
                  onClick={() => run(entry)}
                  className={cn(
                    "flex w-full items-center gap-2 rounded-sm px-2 py-2 text-left text-sm",
                    index === active && "bg-accent text-accent-foreground",
                  )}
                >
                  {entry.icon}
                  <span className="min-w-0 flex-1 truncate">{entry.label}</span>
                  {entry.hint && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{entry.hint}</span>}
                </button>
              </React.Fragment>
            );
          })}
        </div>
      </DialogContent>
    </Dialog>
  );
}

export { CommandPalette, DialogPrimitive as CommandDialogPrimitive };
