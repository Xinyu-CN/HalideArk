"use client";

import * as React from "react";
import { FolderUp, Trash2, Upload } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { api, ApiError } from "@/lib/api/client";
import type { StorageEndpoint, StoragePolicy } from "@/lib/api/types";
import { hashFileBlake3 } from "@/lib/blake3";
import { formatBytes } from "@/lib/format";
import { cn } from "@/lib/utils";

type FileItemStatus = "queued" | "hashing" | "duplicate" | "uploading" | "done" | "error";

interface QueueItem {
  id: string;
  file: File;
  relPath: string;
  blake3?: string;
  status: FileItemStatus;
  progress: number;
  error?: string;
}

interface UploadSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  policies: StoragePolicy[];
  endpoints: StorageEndpoint[];
  uploadSources: string[];
  onUploaded: () => void;
}

const IGNORED_NAMES = new Set([".DS_Store", "Thumbs.db", "desktop.ini"]);

function shouldIgnore(name: string): boolean {
  return IGNORED_NAMES.has(name) || name.startsWith("._");
}

function readAllEntries(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  return new Promise((resolve, reject) => {
    const collected: FileSystemEntry[] = [];
    const readChunk = () => {
      reader.readEntries(
        (entries) => {
          if (entries.length === 0) {
            resolve(collected);
            return;
          }
          collected.push(...entries);
          readChunk();
        },
        (err) => reject(err),
      );
    };
    readChunk();
  });
}

function entryToFile(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((resolve, reject) => entry.file(resolve, reject));
}

async function traverseEntry(
  entry: FileSystemEntry,
  prefix: string,
  out: { file: File; relPath: string }[],
): Promise<void> {
  if (entry.isFile) {
    if (shouldIgnore(entry.name)) return;
    const file = await entryToFile(entry as FileSystemFileEntry);
    out.push({ file, relPath: prefix ? `${prefix}/${entry.name}` : entry.name });
  } else if (entry.isDirectory) {
    const dir = entry as FileSystemDirectoryEntry;
    const nextPrefix = prefix ? `${prefix}/${dir.name}` : dir.name;
    const children = await readAllEntries(dir.createReader());
    for (const child of children) {
      await traverseEntry(child, nextPrefix, out);
    }
  }
}

async function extractDroppedFiles(dataTransfer: DataTransfer): Promise<{ file: File; relPath: string }[]> {
  const out: { file: File; relPath: string }[] = [];
  const items = Array.from(dataTransfer.items ?? []);
  const entries = items
    .map((item) => (typeof item.webkitGetAsEntry === "function" ? item.webkitGetAsEntry() : null))
    .filter((entry): entry is FileSystemEntry => entry !== null);

  if (entries.length > 0) {
    for (const entry of entries) {
      await traverseEntry(entry, "", out);
    }
    return out;
  }

  for (const file of Array.from(dataTransfer.files ?? [])) {
    if (shouldIgnore(file.name)) continue;
    const rel = (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name;
    out.push({ file, relPath: rel });
  }
  return out;
}

const STATUS_LABEL: Record<FileItemStatus, string> = {
  queued: "待校验",
  hashing: "计算 BLAKE3",
  duplicate: "秒传跳过",
  uploading: "上传中",
  done: "已完成",
  error: "失败",
};

const POLICY_NONE = "__none__";

export function UploadSheet({
  open,
  onOpenChange,
  policies,
  endpoints,
  uploadSources,
  onUploaded,
}: UploadSheetProps) {
  const [queue, setQueue] = React.useState<QueueItem[]>([]);
  const [dragging, setDragging] = React.useState(false);
  const [running, setRunning] = React.useState(false);
  const [prechecking, setPrechecking] = React.useState(false);
  const [policyId, setPolicyId] = React.useState<string>(POLICY_NONE);
  const [manualEndpointIds, setManualEndpointIds] = React.useState<string[]>([]);
  const [uploadSource, setUploadSource] = React.useState("");
  const [flattenCameraDirs, setFlattenCameraDirs] = React.useState(true);
  const [isPublic, setIsPublic] = React.useState(false);
  const [summary, setSummary] = React.useState<string | null>(null);
  const [error, setError] = React.useState<string | null>(null);

  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const dirInputRef = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    if (!open || policyId !== POLICY_NONE || manualEndpointIds.length > 0) return;
    const def = policies.find((p) => p.is_default) ?? policies[0];
    if (def) setPolicyId(def.id);
  }, [open, policies, policyId, manualEndpointIds.length]);

  const appendAndPrecheck = async (incoming: { file: File; relPath: string }[]) => {
    if (incoming.length === 0) return;
    setError(null);
    setSummary(null);
    const items: QueueItem[] = incoming.map((entry, idx) => ({
      id: `${Date.now()}-${idx}-${entry.relPath}`,
      file: entry.file,
      relPath: entry.relPath,
      status: "queued",
      progress: 0,
    }));
    setQueue((prev) => [...prev, ...items]);

    setPrechecking(true);
    try {
      const hashed: { id: string; blake3: string; filename: string; rel_path: string }[] = [];
      for (const item of items) {
        setQueue((prev) =>
          prev.map((q) => (q.id === item.id ? { ...q, status: "hashing", progress: 0 } : q)),
        );
        const digest = await hashFileBlake3(item.file, (done, total) => {
          const pct = total > 0 ? Math.round((done / total) * 100) : 100;
          setQueue((prev) =>
            prev.map((q) => (q.id === item.id ? { ...q, progress: pct } : q)),
          );
        });
        hashed.push({
          id: item.id,
          blake3: digest,
          filename: item.file.name,
          rel_path: item.relPath,
        });
        setQueue((prev) =>
          prev.map((q) => (q.id === item.id ? { ...q, blake3: digest, progress: 100 } : q)),
        );
      }

      const precheckRes = await api.precheckAssets({
        items: hashed.map((h) => ({
          blake3: h.blake3,
          filename: h.filename,
          rel_path: h.rel_path,
        })),
      });
      const dupSet = new Set(
        precheckRes.results.filter((r) => r.exists).map((r) => r.blake3),
      );
      setQueue((prev) =>
        prev.map((q) => {
          if (!items.some((i) => i.id === q.id)) return q;
          const isDup = q.blake3 ? dupSet.has(q.blake3) : false;
          return {
            ...q,
            status: isDup ? "duplicate" : "queued",
            progress: isDup ? 100 : 0,
          };
        }),
      );
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "BLAKE3 预检失败。");
      setQueue((prev) =>
        prev.map((q) =>
          q.status === "hashing" ? { ...q, status: "queued", progress: 0 } : q,
        ),
      );
    } finally {
      setPrechecking(false);
    }
  };

  const handleFileInput = (files: FileList | null) => {
    if (!files || files.length === 0) return;
    const list = Array.from(files)
      .filter((f) => !shouldIgnore(f.name))
      .map((f) => ({
        file: f,
        relPath: (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name,
      }));
    void appendAndPrecheck(list);
  };

  const handleDrop = async (event: React.DragEvent) => {
    event.preventDefault();
    setDragging(false);
    if (running || prechecking) return;
    const list = await extractDroppedFiles(event.dataTransfer);
    void appendAndPrecheck(list);
  };

  const toggleManualEndpoint = (endpointId: string) => {
    setManualEndpointIds((prev) =>
      prev.includes(endpointId) ? prev.filter((id) => id !== endpointId) : [...prev, endpointId],
    );
  };

  const startUpload = async () => {
    const pending = queue.filter((q) => q.status === "queued" || q.status === "error");
    if (pending.length === 0) return;
    setRunning(true);
    setError(null);
    setSummary(null);

    const overrideEndpoints = manualEndpointIds.length > 0;
    const effectivePolicyId = !overrideEndpoints && policyId !== POLICY_NONE ? policyId : undefined;
    const effectiveEndpointIds = overrideEndpoints ? manualEndpointIds : undefined;

    let succeeded = 0;
    let failed = 0;

    try {
      const batch = await api.createUploadBatch({
        upload_source: uploadSource.trim() || undefined,
        flatten_camera_dirs: flattenCameraDirs,
        policy_id: effectivePolicyId ?? null,
        endpoint_ids: effectiveEndpointIds,
      });

      for (const item of pending) {
        setQueue((prev) =>
          prev.map((q) =>
            q.id === item.id ? { ...q, status: "uploading", progress: 0, error: undefined } : q,
          ),
        );
        try {
          await api.uploadAsset(
            {
              file: item.file,
              relPath: item.relPath,
              batchId: batch.batch_id,
              uploadSource: uploadSource.trim() || undefined,
              flattenCameraDirs,
              policyId: effectivePolicyId,
              endpointIds: effectiveEndpointIds,
              isPublic,
            },
            (loaded, total) => {
              const pct = total > 0 ? Math.round((loaded / total) * 100) : 0;
              setQueue((prev) =>
                prev.map((q) => (q.id === item.id ? { ...q, progress: pct } : q)),
              );
            },
          );
          succeeded += 1;
          setQueue((prev) =>
            prev.map((q) => (q.id === item.id ? { ...q, status: "done", progress: 100 } : q)),
          );
        } catch (err) {
          failed += 1;
          const msg = err instanceof ApiError ? err.message : "上传失败。";
          setQueue((prev) =>
            prev.map((q) => (q.id === item.id ? { ...q, status: "error", error: msg } : q)),
          );
        }
      }

      let pairedLive = 0;
      try {
        const finalized = await api.finalizeUploadBatch(batch.batch_id);
        pairedLive = finalized.paired_live_photos;
      } catch {
        // leave summary without paired count error if finalize fails
      }

      setSummary(
        `已完成 ${succeeded} 项上传，失败 ${failed} 项，自动配对实况照片 ${pairedLive} 组。`,
      );
      if (succeeded > 0) onUploaded();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "创建上传批次失败。");
    } finally {
      setRunning(false);
    }
  };

  const duplicateCount = queue.filter((q) => q.status === "duplicate").length;
  const readyCount = queue.filter((q) => q.status === "queued" || q.status === "error").length;
  const doneCount = queue.filter((q) => q.status === "done").length;

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="flex h-full flex-col gap-4 overflow-hidden sm:max-w-2xl">
        <SheetHeader>
          <SheetTitle>上传媒体与递归目录</SheetTitle>
          <SheetDescription>
            保留相对目录结构，客户端执行 BLAKE3 秒传预检，并自动配对实况照片。
          </SheetDescription>
        </SheetHeader>

        <div
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={handleDrop}
          className={cn(
            "flex flex-col items-center justify-center gap-3 rounded-lg border border-dashed bg-card px-4 py-7 text-center transition-colors",
            dragging && "border-primary bg-accent/50",
          )}
        >
          <FolderUp className="size-6 text-muted-foreground" />
          <div className="text-sm">将嵌套文件夹或照片、实况、视频拖放到此处</div>
          <div className="flex flex-wrap items-center justify-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={running || prechecking}
              onClick={() => fileInputRef.current?.click()}
            >
              选择文件
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={running || prechecking}
              onClick={() => dirInputRef.current?.click()}
            >
              选择目录
            </Button>
          </div>
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => {
              handleFileInput(e.target.files);
              e.target.value = "";
            }}
          />
          <input
            ref={dirInputRef}
            type="file"
            multiple
            className="hidden"
            {...({ webkitdirectory: "", directory: "" } as Record<string, string>)}
            onChange={(e) => {
              handleFileInput(e.target.files);
              e.target.value = "";
            }}
          />
        </div>

        <div className="grid grid-cols-1 gap-4 rounded-lg border bg-card p-4 sm:grid-cols-2">
          <div className="flex flex-col gap-2">
            <Label>存储策略</Label>
            <Select
              value={manualEndpointIds.length > 0 ? POLICY_NONE : policyId}
              onValueChange={(value) => {
                setPolicyId(value);
                if (value !== POLICY_NONE) setManualEndpointIds([]);
              }}
              disabled={running}
            >
              <SelectTrigger>
                <SelectValue placeholder="选择预设策略" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={POLICY_NONE}>手动选择端点或默认写入</SelectItem>
                {policies.map((p) => (
                  <SelectItem key={p.id} value={p.id}>
                    {p.name}
                    {p.is_default ? " (默认)" : ""}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="upload-source-input">上传来源标识</Label>
            <Input
              id="upload-source-input"
              value={uploadSource}
              onChange={(e) => setUploadSource(e.target.value)}
              placeholder="例如 iPhone-16-Pro 或 A7RV-SD"
              disabled={running}
            />
            {uploadSources.length > 0 && (
              <div className="flex flex-wrap gap-1">
                {uploadSources.slice(0, 6).map((src) => (
                  <button
                    key={src}
                    type="button"
                    onClick={() => setUploadSource(src)}
                    className="rounded-sm border px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
                  >
                    {src}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="flex flex-col gap-2 sm:col-span-2">
            <Label>手动指定存储端点（勾选后覆盖策略）</Label>
            <div className="flex flex-wrap gap-x-4 gap-y-2">
              {endpoints.length === 0 ? (
                <span className="text-xs text-muted-foreground">暂无可用存储端点</span>
              ) : (
                endpoints.map((ep) => (
                  <label key={ep.id} className="flex items-center gap-2 text-xs">
                    <Checkbox
                      checked={manualEndpointIds.includes(ep.id)}
                      onCheckedChange={() => toggleManualEndpoint(ep.id)}
                      disabled={running}
                    />
                    <span>{ep.name}</span>
                    <span className="text-muted-foreground uppercase">{ep.driver_type}</span>
                  </label>
                ))
              )}
            </div>
          </div>

          <div className="flex items-center justify-between gap-2">
            <Label htmlFor="flatten-camera-dirs" className="text-xs font-normal">
              自动折叠相机空壳目录 (DCIM/100MEDIA)
            </Label>
            <Switch
              id="flatten-camera-dirs"
              checked={flattenCameraDirs}
              onCheckedChange={setFlattenCameraDirs}
              disabled={running}
            />
          </div>

          <div className="flex items-center justify-between gap-2">
            <Label htmlFor="upload-is-public" className="text-xs font-normal">
              上传后设为公开画廊可见
            </Label>
            <Switch
              id="upload-is-public"
              checked={isPublic}
              onCheckedChange={setIsPublic}
              disabled={running}
            />
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
          <div className="flex flex-wrap items-center gap-3 tabular-nums">
            <span>队列 {queue.length}</span>
            <span>待传 {readyCount}</span>
            <span>秒传跳过 {duplicateCount}</span>
            <span>完成 {doneCount}</span>
          </div>
          {queue.length > 0 && (
            <Button
              variant="ghost"
              size="sm"
              disabled={running || prechecking}
              onClick={() => {
                setQueue([]);
                setSummary(null);
                setError(null);
              }}
            >
              <Trash2 className="size-3.5" />
              清空队列
            </Button>
          )}
        </div>

        {error && <Alert>{error}</Alert>}
        {summary && <Alert>{summary}</Alert>}

        <ScrollArea className="min-h-0 flex-1 rounded-md border">
          <div className="flex flex-col divide-y">
            {queue.length === 0 ? (
              <div className="py-10 text-center text-xs text-muted-foreground">
                尚未添加待上传文件。
              </div>
            ) : (
              queue.map((item) => (
                <div key={item.id} className="flex flex-col gap-1.5 px-3 py-2.5">
                  <div className="flex items-center justify-between gap-3">
                    <div className="min-w-0 flex-1 truncate text-xs font-medium">{item.relPath}</div>
                    <span className="shrink-0 text-[11px] tabular-nums text-muted-foreground">
                      {formatBytes(item.file.size)}
                    </span>
                    <Badge
                      variant={
                        item.status === "done"
                          ? "healthy"
                          : item.status === "error"
                            ? "anomaly"
                            : item.status === "uploading" || item.status === "hashing"
                              ? "syncing"
                              : "outline"
                      }
                    >
                      {STATUS_LABEL[item.status]}
                      {(item.status === "uploading" || item.status === "hashing") && (
                        <span className="tabular-nums"> {item.progress}%</span>
                      )}
                    </Badge>
                  </div>
                  {(item.status === "uploading" || item.status === "hashing") && (
                    <Progress value={item.progress} />
                  )}
                  {item.error && <div className="text-[11px] text-rose-500">{item.error}</div>}
                </div>
              ))
            )}
          </div>
        </ScrollArea>

        <div className="flex items-center justify-end gap-2 border-t pt-3">
          <Button
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={running}
          >
            关闭
          </Button>
          <Button
            onClick={startUpload}
            disabled={running || prechecking || readyCount === 0}
          >
            <Upload className="size-4" />
            {prechecking
              ? "BLAKE3 预检中"
              : running
                ? "上传中"
                : `开始上传 (${readyCount})`}
          </Button>
        </div>
      </SheetContent>
    </Sheet>
  );
}
