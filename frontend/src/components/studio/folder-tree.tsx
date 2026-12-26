"use client";

import * as React from "react";
import {
  ChevronDown,
  ChevronRight,
  Folder,
  FolderOpen,
  FolderPlus,
  MoreHorizontal,
  Pencil,
  RefreshCw,
  Share2,
  Tag,
  Trash2,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import type { FolderNode } from "@/lib/api/types";

export interface FolderActionHandlers {
  onCreateChild: (node: FolderNode) => void;
  onBatchTag: (node: FolderNode) => void;
  onShareFolder: (node: FolderNode) => void;
  onRename: (node: FolderNode) => void;
  onDelete: (node: FolderNode) => void;
  onSyncPhysical: (node: FolderNode) => void;
}

interface FolderTreeProps {
  nodes: FolderNode[];
  selectedFolderId: string | null;
  onSelect: (folderId: string | null) => void;
  actions: FolderActionHandlers;
}

export function flattenFolders(nodes: FolderNode[]): FolderNode[] {
  const result: FolderNode[] = [];
  const visit = (list: FolderNode[]) => {
    for (const node of list) {
      result.push(node);
      if (node.children?.length) visit(node.children);
    }
  };
  visit(nodes);
  return result;
}

function FolderRow({
  node,
  depth,
  selectedFolderId,
  expanded,
  toggleExpand,
  onSelect,
  actions,
}: {
  node: FolderNode;
  depth: number;
  selectedFolderId: string | null;
  expanded: ReadonlySet<string>;
  toggleExpand: (id: string) => void;
  onSelect: (id: string) => void;
  actions: FolderActionHandlers;
}) {
  const hasChildren = (node.children?.length ?? 0) > 0;
  const isExpanded = expanded.has(node.id);
  const isSelected = selectedFolderId === node.id;

  return (
    <div>
      <div
        className={cn(
          "group flex h-8 items-center gap-1 rounded-md pr-1 text-sm transition-colors hover:bg-accent/60",
          isSelected && "bg-accent text-foreground",
        )}
        style={{ paddingLeft: `${depth * 14 + 4}px` }}
      >
        <button
          type="button"
          aria-label={isExpanded ? "折叠目录" : "展开目录"}
          onClick={(e) => {
            e.stopPropagation();
            if (hasChildren) toggleExpand(node.id);
          }}
          className={cn(
            "flex size-5 shrink-0 items-center justify-center rounded-sm text-muted-foreground hover:text-foreground",
            !hasChildren && "invisible",
          )}
        >
          {isExpanded ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
        </button>

        <button
          type="button"
          onClick={() => onSelect(node.id)}
          className="flex min-w-0 flex-1 items-center gap-1.5 text-left outline-none"
        >
          {isExpanded && hasChildren ? (
            <FolderOpen className="size-3.5 shrink-0 text-muted-foreground" />
          ) : (
            <Folder className="size-3.5 shrink-0 text-muted-foreground" />
          )}
          <span className="truncate">{node.name}</span>
          <span className="ml-auto shrink-0 text-xs tabular-nums text-muted-foreground">
            {node.asset_count}
          </span>
        </button>

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-6 opacity-0 group-hover:opacity-100 data-[state=open]:opacity-100"
              aria-label={`${node.name} 操作`}
              onClick={(e) => e.stopPropagation()}
            >
              <MoreHorizontal className="size-3.5" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem onSelect={() => actions.onCreateChild(node)}>
              <FolderPlus />
              新建子目录
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => actions.onBatchTag(node)}>
              <Tag />
              批量打标签
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => actions.onShareFolder(node)}>
              <Share2 />
              整夹分享
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => actions.onRename(node)}>
              <Pencil />
              重命名
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => actions.onSyncPhysical(node)}>
              <RefreshCw />
              同步物理路径
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => actions.onDelete(node)}>
              <Trash2 />
              删除目录
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {hasChildren && isExpanded && (
        <div>
          {node.children.map((child) => (
            <FolderRow
              key={child.id}
              node={child}
              depth={depth + 1}
              selectedFolderId={selectedFolderId}
              expanded={expanded}
              toggleExpand={toggleExpand}
              onSelect={onSelect}
              actions={actions}
            />
          ))}
        </div>
      )}
    </div>
  );
}

export function FolderTree({ nodes, selectedFolderId, onSelect, actions }: FolderTreeProps) {
  const [expanded, setExpanded] = React.useState<Set<string>>(() => {
    const initial = new Set<string>();
    for (const node of nodes) initial.add(node.id);
    return initial;
  });

  React.useEffect(() => {
    if (nodes.length === 0) return;
    setExpanded((prev) => {
      if (prev.size > 0) return prev;
      const next = new Set<string>();
      for (const node of nodes) next.add(node.id);
      return next;
    });
  }, [nodes]);

  const toggleExpand = (id: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  return (
    <div className="flex flex-col gap-0.5">
      <button
        type="button"
        onClick={() => onSelect(null)}
        className={cn(
          "flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-sm transition-colors hover:bg-accent/60",
          selectedFolderId === null && "bg-accent text-foreground",
        )}
      >
        <Folder className="size-3.5 text-muted-foreground" />
        <span>全部目录</span>
      </button>
      {nodes.length === 0 ? (
        <div className="px-2 py-2 text-xs text-muted-foreground">暂无目录</div>
      ) : (
        nodes.map((node) => (
          <FolderRow
            key={node.id}
            node={node}
            depth={0}
            selectedFolderId={selectedFolderId}
            expanded={expanded}
            toggleExpand={toggleExpand}
            onSelect={onSelect}
            actions={actions}
          />
        ))
      )}
    </div>
  );
}
