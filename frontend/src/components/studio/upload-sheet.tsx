"use client";

import * as React from "react";
import { FolderUp, Trash2, Upload, X } from "lucide-react";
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
  motionFile?: File;
  relPath: string;
  motionRelPath?: string;
  blake3?: string;
  motionBlake3?: string;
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
const CHUNKED_THRESHOLD_BYTES = 16 * 1024 * 1024;
const DEFAULT_CHUNK_BYTES = 8 * 1024 * 1024;
const PRECHECK_BATCH_SIZE = 200;

const STILL_PHOTO_EXTS = new Set([
  ".heic",
  ".heif",
  ".jpg",
  ".jpeg",
  ".dng",
  ".png",
  ".webp",
  ".avif",
]);
const LIVE_MOTION_MAX_BYTES = 128 * 1024 * 1024;

function splitDirAndStem(relPath: string): { dir: string; stem: string; ext: string } {
  const norm = relPath.replace(/\\/g, "/");
  const slashIdx = norm.lastIndexOf("/");
  const dir = slashIdx >= 0 ? norm.slice(0, slashIdx) : "";
  const base = slashIdx >= 0 ? norm.slice(slashIdx + 1) : norm;
  const dotIdx = base.lastIndexOf(".");
  const stem = dotIdx > 0 ? base.slice(0, dotIdx) : base;
  const ext = dotIdx > 0 ? base.slice(dotIdx).toLowerCase() : "";
  return { dir: dir.toLowerCase(), stem: stem.toLowerCase(), ext };
}

function pairIncomingLivePhotos(
  incoming: { file: File; relPath: string }[],
): { file: File; relPath: string; motionFile?: File; motionRelPath?: string }[] {
  const photosByKey = new Map<string, number>();
  const motionsByKey = new Map<string, { file: File; relPath: string }[]>();

  for (const entry of incoming) {
    const { dir, stem, ext } = splitDirAndStem(entry.relPath);
    if (ext === ".mov" && entry.file.size <= LIVE_MOTION_MAX_BYTES) {
      const key = `${dir}/${stem}`;
      const list = motionsByKey.get(key) ?? [];
      list.push(entry);
      motionsByKey.set(key, list);
    }
  }

  const consumedMotions = new Set<File>();
  const out: { file: File; relPath: string; motionFile?: File; motionRelPath?: string }[] = [];

  for (const entry of incoming) {
    const { dir, stem, ext } = splitDirAndStem(entry.relPath);
    if (STILL_PHOTO_EXTS.has(ext)) {
      const key = `${dir}/${stem}`;
      if (!photosByKey.has(key)) {
        const candidates = motionsByKey.get(key);
        const match = candidates?.find((m) => !consumedMotions.has(m.file));
        if (match) {
          consumedMotions.add(match.file);
          photosByKey.set(key, out.length);
          out.push({
            file: entry.file,
            relPath: entry.relPath,
            motionFile: match.file,
            motionRelPath: match.relPath,
          });
          continue;
        }
      }
    }
    out.push(entry);
  }

  return out.filter((entry) => !consumedMotions.has(entry.file));
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

async function uploadResumableWeb(opts: {
  file: File;
  relPath: string;
  blake3: string;
  batchId?: string;
  pairAssetId?: string;
  uploadSource?: string;
  flattenCameraDirs: boolean;
  policyId?: string;
  endpointIds?: string[];
  isPublic: boolean;
  signal: AbortSignal;
  onProgress: (pct: number) => void;
}) {
  const session = await api.initUploadSession(
    {
      filename: opts.file.name,
      rel_path: opts.relPath,
      mime_type: opts.file.type || "application/octet-stream",
      blake3: opts.blake3,
      total_size: opts.file.size,
      chunk_size: DEFAULT_CHUNK_BYTES,
      upload_source: opts.uploadSource,
      flatten_camera_dirs: opts.flattenCameraDirs,
      policy_id: opts.policyId ?? null,
      endpoint_ids: opts.endpointIds ?? [],
      batch_id: opts.batchId ?? null,
      pair_asset_id: opts.pairAssetId ?? null,
      is_public: opts.isPublic,
    },
    opts.signal,
  );
  const doneParts = new Set(session.uploaded_chunks ?? []);
  const chunkSize = session.chunk_size || DEFAULT_CHUNK_BYTES;
  let completedBytes = 0;
  for (const partIdx of doneParts) {
    const start = partIdx * chunkSize;
    const end = Math.min(opts.file.size, start + chunkSize);
    if (end > start) completedBytes += end - start;
  }
  if (opts.file.size > 0) {
    opts.onProgress(Math.min(99, Math.round((completedBytes / opts.file.size) * 100)));
  }

  for (let part = 0; part < session.total_chunks; part += 1) {
    if (opts.signal.aborted) throw new DOMException("Upload aborted", "AbortError");
    if (doneParts.has(part)) continue;
    const start = part * chunkSize;
    const end = Math.min(opts.file.size, start + chunkSize);
    const slice = opts.file.slice(start, end);
    const partLen = end - start;

    let attempt = 0;
    while (true) {
      try {
        await api.uploadSessionPart(
          session.session_id,
          part,
          slice,
          (loaded) => {
            const pct = Math.min(99, Math.round(((completedBytes + loaded) / opts.file.size) * 100));
            opts.onProgress(pct);
          },
          opts.signal,
        );
        break;
      } catch (err) {
        if (isAbortError(err)) throw err;
        attempt += 1;
        const retryable =
          !(err instanceof ApiError) ||
          err.status === 0 ||
          err.status === 429 ||
          err.status >= 500;
        if (!retryable || attempt >= 3) throw err;
        await new Promise((r) => window.setTimeout(r, 600 * attempt));
      }
    }
    completedBytes += partLen;
    opts.onProgress(Math.min(99, Math.round((completedBytes / opts.file.size) * 100)));
  }

  return api.completeUploadSession(session.session_id, opts.signal);
}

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
  const abortRef = React.useRef<AbortController | null>(null);

  React.useEffect(() => {
    if (!open || policyId !== POLICY_NONE || manualEndpointIds.length > 0) return;
    const def = policies.find((p) => p.is_default) ?? policies[0];
    if (def) setPolicyId(def.id);
  }, [open, policies, policyId, manualEndpointIds.length]);

  const appendAndPrecheck = async (incoming: { file: File; relPath: string }[]) => {
    if (incoming.length === 0) return;
    setError(null);
    setSummary(null);
    const paired = pairIncomingLivePhotos(incoming);
    const items: QueueItem[] = paired.map((entry, idx) => ({
      id: `${Date.now()}-${idx}-${entry.relPath}`,
      file: entry.file,
      motionFile: entry.motionFile,
      relPath: entry.relPath,
      motionRelPath: entry.motionRelPath,
      status: "queued",
      progress: 0,
    }));
    setQueue((prev) => [...prev, ...items]);

    setPrechecking(true);
    try {
      const hashed: { id: string; blake3: string; filename: string; rel_path: string; size: number }[] = [];
      for (const item of items) {
        setQueue((prev) =>
          prev.map((q) => (q.id === item.id ? { ...q, status: "hashing", progress: 0 } : q)),
        );
        const totalBytes = item.file.size + (item.motionFile?.size ?? 0);
        let lastPct = -1;
        const digest = await hashFileBlake3(item.file, (done) => {
          const pct = totalBytes > 0 ? Math.round((done / totalBytes) * 100) : 100;
          if (pct === lastPct) return;
          lastPct = pct;
          setQueue((prev) =>
            prev.map((q) => (q.id === item.id ? { ...q, progress: pct } : q)),
          );
        });
        let motionDigest: string | undefined;
        if (item.motionFile) {
          motionDigest = await hashFileBlake3(item.motionFile, (done) => {
            const pct =
              totalBytes > 0
                ? Math.round(((item.file.size + done) / totalBytes) * 100)
                : 100;
            if (pct === lastPct) return;
            lastPct = pct;
            setQueue((prev) =>
              prev.map((q) => (q.id === item.id ? { ...q, progress: pct } : q)),
            );
          });
        }
        hashed.push({
          id: item.id,
          blake3: digest,
          filename: item.file.name,
          rel_path: item.relPath,
          size: item.file.size,
        });
        setQueue((prev) =>
          prev.map((q) =>
            q.id === item.id
              ? { ...q, blake3: digest, motionBlake3: motionDigest, progress: 100 }
              : q,
          ),
        );
      }

      const dupSet = new Set<string>();
      for (let offset = 0; offset < hashed.length; offset += PRECHECK_BATCH_SIZE) {
        const chunk = hashed.slice(offset, offset + PRECHECK_BATCH_SIZE);
        const precheckRes = await api.precheckAssets({
          items: chunk.map((h) => ({
            blake3: h.blake3,
            filename: h.filename,
            rel_path: h.rel_path,
            size: h.size,
          })),
        });
        for (const r of precheckRes.results) {
          if (!r.exists) continue;
          const complete = r.replica_complete ?? true;
          const existingEps = new Set(r.endpoint_ids ?? []);
          const manualCovered =
            manualEndpointIds.length === 0 || manualEndpointIds.every((epId) => existingEps.has(epId));
          if (complete && manualCovered) {
            dupSet.add(r.blake3);
          }
        }
      }

      setQueue((prev) =>
        prev.map((q) => {
          if (!items.some((i) => i.id === q.id)) return q;
          // Do not skip a paired Live Photo in precheck if it carries a motion clip,
          // so the backend can promote an existing standalone photo to LIVE_PHOTO if needed.
          const isDup = !q.motionFile && q.blake3 ? dupSet.has(q.blake3) : false;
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

  const cancelUpload = () => {
    abortRef.current?.abort();
  };

  const startUpload = async () => {
    const pending = queue.filter((q) => q.status === "queued" || q.status === "error");
    if (pending.length === 0) return;
    const controller = new AbortController();
    abortRef.current = controller;
    setRunning(true);
    setError(null);
    setSummary(null);

    const overrideEndpoints = manualEndpointIds.length > 0;
    const effectivePolicyId = !overrideEndpoints && policyId !== POLICY_NONE ? policyId : undefined;
    const effectiveEndpointIds = overrideEndpoints ? manualEndpointIds : undefined;

    let succeeded = 0;
    let failed = 0;

    try {
      const batch = await api.createUploadBatch(
        {
          upload_source: uploadSource.trim() || undefined,
          flatten_camera_dirs: flattenCameraDirs,
          policy_id: effectivePolicyId ?? null,
          endpoint_ids: effectiveEndpointIds,
        },
        controller.signal,
      );

      for (const item of pending) {
        if (controller.signal.aborted) break;
        setQueue((prev) =>
          prev.map((q) =>
            q.id === item.id ? { ...q, status: "uploading", progress: 0, error: undefined } : q,
          ),
        );
        let lastPct = -1;
        const reportProgress = (pct: number) => {
          if (pct === lastPct) return;
          lastPct = pct;
          setQueue((prev) =>
            prev.map((q) => (q.id === item.id ? { ...q, progress: pct } : q)),
          );
        };

        try {
          const totalBytes = item.file.size + (item.motionFile?.size ?? 0);
          if (item.motionFile && totalBytes >= CHUNKED_THRESHOLD_BYTES) {
            const primaryWeight = totalBytes > 0 ? item.file.size / totalBytes : 0.5;
            const photoAsset =
              item.file.size >= CHUNKED_THRESHOLD_BYTES
                ? await uploadResumableWeb({
                    file: item.file,
                    relPath: item.relPath,
                    blake3: item.blake3 || (await hashFileBlake3(item.file)),
                    batchId: batch.batch_id,
                    uploadSource: uploadSource.trim() || undefined,
                    flattenCameraDirs,
                    policyId: effectivePolicyId,
                    endpointIds: effectiveEndpointIds,
                    isPublic,
                    signal: controller.signal,
                    onProgress: (pct) => reportProgress(Math.round(pct * primaryWeight)),
                  })
                : await api.uploadAsset(
                    {
                      file: item.file,
                      relPath: item.relPath,
                      batchId: batch.batch_id,
                      uploadSource: uploadSource.trim() || undefined,
                      flattenCameraDirs,
                      policyId: effectivePolicyId,
                      endpointIds: effectiveEndpointIds,
                      isPublic,
                      signal: controller.signal,
                    },
                    (loaded, total) => {
                      const ratio = total > 0 ? loaded / total : 0;
                      reportProgress(Math.round(ratio * primaryWeight * 100));
                    },
                  );
            if (photoAsset.media_type !== "LIVE_PHOTO") {
              const motionDigest = item.motionBlake3 || (await hashFileBlake3(item.motionFile));
              await uploadResumableWeb({
                file: item.motionFile,
                relPath: item.motionRelPath || item.motionFile.name,
                blake3: motionDigest,
                batchId: batch.batch_id,
                pairAssetId: photoAsset.id,
                uploadSource: uploadSource.trim() || undefined,
                flattenCameraDirs,
                policyId: effectivePolicyId,
                endpointIds: effectiveEndpointIds,
                isPublic,
                signal: controller.signal,
                onProgress: (pct) =>
                  reportProgress(
                    Math.min(99, Math.round((primaryWeight + (1 - primaryWeight) * (pct / 100)) * 100)),
                  ),
              });
            }
          } else if (item.file.size >= CHUNKED_THRESHOLD_BYTES) {
            const digest = item.blake3 || (await hashFileBlake3(item.file));
            await uploadResumableWeb({
              file: item.file,
              relPath: item.relPath,
              blake3: digest,
              batchId: batch.batch_id,
              uploadSource: uploadSource.trim() || undefined,
              flattenCameraDirs,
              policyId: effectivePolicyId,
              endpointIds: effectiveEndpointIds,
              isPublic,
              signal: controller.signal,
              onProgress: reportProgress,
            });
          } else {
            await api.uploadAsset(
              {
                file: item.file,
                motionFile: item.motionFile,
                relPath: item.relPath,
                batchId: batch.batch_id,
                uploadSource: uploadSource.trim() || undefined,
                flattenCameraDirs,
                policyId: effectivePolicyId,
                endpointIds: effectiveEndpointIds,
                isPublic,
                signal: controller.signal,
              },
              (loaded, total) => {
                const pct = total > 0 ? Math.round((loaded / total) * 100) : 0;
                reportProgress(pct);
              },
            );
          }
          succeeded += 1;
          setQueue((prev) =>
            prev.map((q) => (q.id === item.id ? { ...q, status: "done", progress: 100 } : q)),
          );
        } catch (err) {
          if (isAbortError(err)) {
            setQueue((prev) =>
              prev.map((q) =>
                q.id === item.id ? { ...q, status: "queued", progress: 0, error: "已取消上传" } : q,
              ),
            );
            break;
          }
          failed += 1;
          const msg = err instanceof ApiError ? err.message : "上传失败。";
          setQueue((prev) =>
            prev.map((q) => (q.id === item.id ? { ...q, status: "error", error: msg } : q)),
          );
        }
      }

      let pairedLive = 0;
      if (!controller.signal.aborted) {
        try {
          const finalized = await api.finalizeUploadBatch(batch.batch_id);
          pairedLive = finalized.paired_live_photos;
        } catch {
          // leave summary without paired count error if finalize fails
        }
      }

      setSummary(
        controller.signal.aborted
          ? `上传已中止：已完成 ${succeeded} 项，其余文件保留在队列中可随时续传。`
          : `已完成 ${succeeded} 项上传，失败 ${failed} 项，自动配对实况照片 ${pairedLive} 组。`,
      );
      if (succeeded > 0) onUploaded();
    } catch (err) {
      if (!isAbortError(err)) {
        setError(err instanceof ApiError ? err.message : "创建上传批次失败。");
      }
    } finally {
      abortRef.current = null;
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

        {error && <Alert className="tabular-nums">{error}</Alert>}
        {summary && <Alert className="tabular-nums">{summary}</Alert>}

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
                    <div className="flex min-w-0 flex-1 items-center gap-1.5">
                      <span className="truncate text-xs font-medium">{item.relPath}</span>
                      {item.motionFile && (
                        <Badge variant="outline" className="shrink-0 text-[10px]">
                          实况配对
                        </Badge>
                      )}
                    </div>
                    <span className="shrink-0 text-[11px] tabular-nums text-muted-foreground">
                      {formatBytes(item.file.size + (item.motionFile?.size ?? 0))}
                    </span>
                    <Badge
                      variant={
                        item.status === "done"
                          ? "default"
                          : item.status === "uploading" || item.status === "hashing"
                            ? "secondary"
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
                  {item.error && <div className="text-[11px] text-muted-foreground">{item.error}</div>}
                </div>
              ))
            )}
          </div>
        </ScrollArea>

        <div className="flex items-center justify-end gap-2 border-t pt-3">
          {running && (
            <Button variant="outline" onClick={cancelUpload}>
              <X className="size-4" />
              中止上传
            </Button>
          )}
          <Button
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={running}
          >
            关闭
          </Button>
          <Button
            className="tabular-nums"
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
