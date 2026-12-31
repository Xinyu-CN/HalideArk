"use client";

import * as React from "react";
import { Plus, Trash2, Volume2, VolumeX, X } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { ConcentricIcon, healthDotClass } from "@/components/media/photo-wall";
import { api, ApiError, urls } from "@/lib/api/client";
import type { Asset } from "@/lib/api/types";
import {
  formatBytes,
  formatDateTime,
  formatDuration,
  mediaTypeLabel,
} from "@/lib/format";
import { replicaBadgeVariant } from "./studio-shell";

interface AssetInspectorProps {
  asset: Asset | null;
  useOriginal: boolean;
  onUpdated: (updated: Asset) => void;
  onDeleted: (assetId: string) => void;
  onOpenLightbox: () => void;
  embedded?: boolean;
}

function MetaRow({ label, value, mono = false }: { label: string; value?: string | null; mono?: boolean }) {
  if (!value) return null;
  return (
    <div className="flex items-start justify-between gap-3 py-1 text-xs">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <span className={`min-w-0 break-all text-right tabular-nums text-foreground ${mono ? "font-mono text-[11px]" : ""}`}>
        {value}
      </span>
    </div>
  );
}

export function AssetInspector({
  asset,
  useOriginal,
  onUpdated,
  onDeleted,
  onOpenLightbox,
  embedded = false,
}: AssetInspectorProps) {
  const [title, setTitle] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [uploadSource, setUploadSource] = React.useState("");
  const [isPublic, setIsPublic] = React.useState(false);
  const [tagInput, setTagInput] = React.useState("");
  const [saving, setSaving] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = React.useState(false);
  const [feedback, setFeedback] = React.useState<string | null>(null);
  const [error, setError] = React.useState<string | null>(null);
  const [livePlaying, setLivePlaying] = React.useState(false);
  const [liveMuted, setLiveMuted] = React.useState(true);

  React.useEffect(() => {
    setTitle(asset?.title ?? "");
    setDescription(asset?.description ?? "");
    setUploadSource(asset?.upload_source ?? "");
    setIsPublic(asset?.is_public ?? false);
    setTagInput("");
    setFeedback(null);
    setError(null);
    setLivePlaying(false);
    setConfirmDeleteOpen(false);
  }, [asset?.id, asset?.title, asset?.description, asset?.upload_source, asset?.is_public]);

  const containerClass = embedded
    ? "flex h-full w-full flex-col bg-sidebar"
    : "hidden h-full w-80 shrink-0 flex-col border-l bg-sidebar xl:flex";

  if (!asset) {
    return (
      <aside className={containerClass}>
        {!embedded && (
          <div className="border-b px-4 py-3 text-xs font-medium text-muted-foreground">检查器</div>
        )}
        <div className="flex flex-1 items-center justify-center px-6 text-center text-xs text-muted-foreground">
          在画布中选择一项资源以查看元数据、标签与物理副本状态。
        </div>
      </aside>
    );
  }

  const handleSave = async () => {
    setSaving(true);
    setError(null);
    setFeedback(null);
    try {
      const updated = await api.updateAsset(asset.id, {
        title: title.trim(),
        description: description.trim(),
        upload_source: uploadSource.trim(),
        is_public: isPublic,
      });
      onUpdated(updated);
      setFeedback("已保存。");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "保存失败。");
    } finally {
      setSaving(false);
    }
  };

  const handleAddTag = async (e: React.FormEvent) => {
    e.preventDefault();
    const tag = tagInput.trim();
    if (!tag) return;
    setError(null);
    try {
      await api.batchTagAssets({ asset_ids: [asset.id], add_tags: [tag] });
      const fresh = await api.getAsset(asset.id);
      onUpdated(fresh);
      setTagInput("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "添加标签失败。");
    }
  };

  const handleRemoveTag = async (tag: string) => {
    setError(null);
    try {
      await api.batchTagAssets({ asset_ids: [asset.id], remove_tags: [tag] });
      const fresh = await api.getAsset(asset.id);
      onUpdated(fresh);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "移除标签失败。");
    }
  };

  const handleDelete = async () => {
    setDeleting(true);
    setError(null);
    try {
      await api.deleteAsset(asset.id);
      setConfirmDeleteOpen(false);
      onDeleted(asset.id);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "删除失败。");
    } finally {
      setDeleting(false);
    }
  };

  const isVideo = asset.media_type === "VIDEO";
  const isLive = asset.media_type === "LIVE_PHOTO";
  const liveVideoUrl = isLive
    ? urls.assetMedia(asset.id, { variant: "original", component: "LIVE_VIDEO" })
    : null;

  return (
    <aside className={containerClass}>
      {!embedded && (
        <div className="flex items-center justify-between border-b px-4 py-3">
          <span className="text-xs font-medium text-muted-foreground">检查器</span>
          <Badge variant="outline">{mediaTypeLabel(asset.media_type)}</Badge>
        </div>
      )}

      <ScrollArea className="min-h-0 flex-1">
        <div className="flex flex-col gap-4 p-4">
          <div className="relative overflow-hidden rounded-md border bg-card">
            {isVideo ? (
              <video
                key={asset.id}
                src={urls.assetMedia(asset.id, { variant: "original" })}
                poster={urls.assetMedia(asset.id, { variant: "poster" })}
                controls
                playsInline
                preload="metadata"
                className="aspect-[4/3] w-full bg-background object-contain"
              />
            ) : (
              <div className="relative">
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img
                  src={urls.assetMedia(asset.id, { variant: useOriginal ? "original" : "preview" })}
                  alt={asset.title || asset.original_filename}
                  onClick={onOpenLightbox}
                  className="aspect-[4/3] w-full cursor-pointer object-contain bg-background"
                />
                {isLive && livePlaying && liveVideoUrl && (
                  <video
                    src={liveVideoUrl}
                    autoPlay
                    loop
                    muted={liveMuted}
                    playsInline
                    className="pointer-events-none absolute inset-0 size-full bg-background object-contain"
                  />
                )}
                {isLive && (
                  <div className="absolute left-2 top-2 flex items-center gap-1">
                    <button
                      type="button"
                      onClick={() => setLivePlaying((p) => !p)}
                      className="inline-flex items-center gap-1 rounded-full bg-black/65 px-2 py-0.5 text-[10px] font-medium text-white"
                    >
                      <ConcentricIcon className="size-3" />
                      {livePlaying ? "停止" : "LIVE"}
                    </button>
                    {livePlaying && (
                      <button
                        type="button"
                        aria-label={liveMuted ? "取消静音" : "静音"}
                        onClick={() => setLiveMuted((m) => !m)}
                        className="inline-flex size-5 items-center justify-center rounded-full bg-black/65 text-white"
                      >
                        {liveMuted ? <VolumeX className="size-3" /> : <Volume2 className="size-3" />}
                      </button>
                    )}
                  </div>
                )}
              </div>
            )}
          </div>

          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="inspector-title" className="text-xs">标题</Label>
              <Input
                id="inspector-title"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder={asset.original_filename}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="inspector-desc" className="text-xs">说明</Label>
              <Textarea
                id="inspector-desc"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="补充拍摄备注"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="inspector-source" className="text-xs">上传来源</Label>
              <Input
                id="inspector-source"
                value={uploadSource}
                onChange={(e) => setUploadSource(e.target.value)}
              />
            </div>
            <div className="flex items-center justify-between gap-2 pt-0.5">
              <Label htmlFor="inspector-public" className="text-xs font-normal">公开画廊可见</Label>
              <Switch id="inspector-public" checked={isPublic} onCheckedChange={setIsPublic} />
            </div>
            {error && <Alert>{error}</Alert>}
            {feedback && <div className="text-xs text-muted-foreground">{feedback}</div>}
            <div className="flex items-center gap-2">
              <Button size="sm" className="flex-1" onClick={handleSave} disabled={saving}>
                {saving ? "保存中" : "保存属性"}
              </Button>
              <Button
                size="icon-sm"
                variant="outline"
                title="删除资产记录"
                aria-label="删除资产记录"
                onClick={() => setConfirmDeleteOpen(true)}
                disabled={deleting}
              >
                <Trash2 className="size-3.5" />
              </Button>
            </div>
          </div>

          <Separator />

          <div className="flex flex-col gap-2">
            <div className="text-xs font-medium text-muted-foreground">标签</div>
            <div className="flex flex-wrap gap-1.5">
              {(asset.tags ?? []).length === 0 ? (
                <span className="text-xs text-muted-foreground">暂无标签</span>
              ) : (
                (asset.tags ?? []).map((tag) => (
                  <Badge key={tag.id} variant="secondary" className="gap-1 pr-1">
                    {tag.name}
                    <button
                      type="button"
                      aria-label={`移除标签 ${tag.name}`}
                      onClick={() => handleRemoveTag(tag.name)}
                      className="rounded-sm hover:bg-background/50"
                    >
                      <X className="size-3" />
                    </button>
                  </Badge>
                ))
              )}
            </div>
            <form onSubmit={handleAddTag} className="flex gap-1.5">
              <Input
                value={tagInput}
                onChange={(e) => setTagInput(e.target.value)}
                placeholder="新增标签"
                className="h-8 text-xs"
              />
              <Button type="submit" size="icon-sm" variant="outline" aria-label="添加标签">
                <Plus className="size-3.5" />
              </Button>
            </form>
          </div>

          <Separator />

          <div className="flex flex-col">
            <div className="mb-1.5 text-xs font-medium text-muted-foreground">EXIF 与技术参数</div>
            <MetaRow label="文件名" value={asset.original_filename} />
            <MetaRow label="目录" value={asset.folder_path ?? "/"} />
            <MetaRow label="尺寸" value={`${asset.width} x ${asset.height}`} />
            <MetaRow label="大小" value={formatBytes(asset.file_size)} />
            <MetaRow label="MIME" value={asset.mime_type} />
            {asset.live_video_filename && (
              <MetaRow label="实况视频" value={`${asset.live_video_filename} (${formatBytes(asset.live_video_size)})`} />
            )}
            {asset.live_content_id && (
              <MetaRow label="LIVE_CONTENT_ID" value={asset.live_content_id} mono />
            )}
            {asset.duration_ms ? <MetaRow label="时长" value={formatDuration(asset.duration_ms)} /> : null}
            {asset.video_codec && <MetaRow label="视频编码" value={asset.video_codec.toUpperCase()} />}
            {asset.fps ? <MetaRow label="帧率" value={`${Math.round(asset.fps * 100) / 100} fps`} /> : null}
            <MetaRow label="拍摄时间" value={asset.captured_at ? formatDateTime(asset.captured_at) : null} />
            <MetaRow label="相机" value={[asset.camera_make, asset.camera_model].filter(Boolean).join(" ")} />
            <MetaRow label="镜头" value={asset.lens_model} />
            <MetaRow label="焦距" value={asset.focal_length_mm ? `${asset.focal_length_mm} mm` : null} />
            <MetaRow label="光圈" value={asset.aperture ? `f/${asset.aperture}` : null} />
            <MetaRow label="快门" value={asset.shutter_speed} />
            <MetaRow label="ISO" value={asset.iso ? String(asset.iso) : null} />
            {asset.gps_lat !== null && asset.gps_lat !== undefined && asset.gps_lon !== null && asset.gps_lon !== undefined && (
              <MetaRow
                label="GPS"
                value={`${asset.gps_lat.toFixed(5)}, ${asset.gps_lon.toFixed(5)}`}
                mono
              />
            )}
            <MetaRow label="原始路径" value={asset.original_rel_path} mono />
            <MetaRow label="BLAKE3" value={asset.primary_blake3} mono />
          </div>

          <Separator />

          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between text-xs font-medium text-muted-foreground">
              <span>物理副本健康</span>
              <span className="tabular-nums">{asset.replicas?.length ?? 0} 个副本</span>
            </div>
            {(asset.replicas ?? []).length === 0 ? (
              <div className="text-xs text-muted-foreground">暂无副本记录。</div>
            ) : (
              (asset.replicas ?? []).map((replica) => (
                <div key={replica.id} className="flex flex-col gap-1.5 rounded-md border bg-card p-2.5 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className={`size-2 shrink-0 rounded-full ${healthDotClass(replica.status)}`} />
                      <span className="truncate font-medium">{replica.endpoint_name}</span>
                    </div>
                    <Badge variant={replicaBadgeVariant(replica.status)}>{replica.status}</Badge>
                  </div>
                  <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
                    <span>{replica.component_type}</span>
                    <span className="uppercase">{replica.driver_type}</span>
                  </div>
                  <div className="break-all font-mono text-[11px] text-muted-foreground">
                    {replica.storage_rel_path}
                  </div>
                  <div className="flex items-center justify-between gap-2 text-[11px] tabular-nums text-muted-foreground">
                    <span>预期 {formatBytes(replica.expected_size)}</span>
                    <span>
                      {replica.actual_size !== null && replica.actual_size !== undefined
                        ? `实际 ${formatBytes(replica.actual_size)}`
                        : formatDateTime(replica.last_verified_at)}
                    </span>
                  </div>
                  {replica.error_message && (
                    <div className="text-[11px] text-rose-500">{replica.error_message}</div>
                  )}
                </div>
              ))
            )}
          </div>
        </div>
      </ScrollArea>
      <ConfirmDialog
        open={confirmDeleteOpen}
        onOpenChange={setConfirmDeleteOpen}
        title="删除资产记录"
        description={`确认删除 ${asset.original_filename} 的媒体库记录？`}
        loading={deleting}
        onConfirm={handleDelete}
      />
    </aside>
  );
}
