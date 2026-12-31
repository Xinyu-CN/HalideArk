"use client";

import * as React from "react";
import Link from "next/link";
import { ExternalLink, Pencil, Plus, Trash2 } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { api, ApiError, isAbortError, urls } from "@/lib/api/client";
import type { Album, Asset } from "@/lib/api/types";

interface AlbumsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  albums: Album[];
  selectedAssetIds: string[];
  onChanged: () => void;
}

interface AlbumFormState {
  id: string | null;
  slug: string;
  title: string;
  description: string;
  is_public: boolean;
  allow_original: boolean;
  enable_visible_watermark: boolean;
  watermark_text: string;
  sort_order: number;
}

const EMPTY_FORM: AlbumFormState = {
  id: null,
  slug: "",
  title: "",
  description: "",
  is_public: false,
  allow_original: false,
  enable_visible_watermark: false,
  watermark_text: "",
  sort_order: 0,
};

export function AlbumsDialog({
  open,
  onOpenChange,
  albums,
  selectedAssetIds,
  onChanged,
}: AlbumsDialogProps) {
  const [form, setForm] = React.useState<AlbumFormState>(EMPTY_FORM);
  const [activeAlbumId, setActiveAlbumId] = React.useState<string | null>(null);
  const [albumAssets, setAlbumAssets] = React.useState<Asset[]>([]);
  const [loadingDetail, setLoadingDetail] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<Album | null>(null);
  const [error, setError] = React.useState<string | null>(null);
  const [notice, setNotice] = React.useState<string | null>(null);
  const detailAbortRef = React.useRef<AbortController | null>(null);

  const loadDetail = React.useCallback(async (albumId: string) => {
    detailAbortRef.current?.abort();
    const controller = new AbortController();
    detailAbortRef.current = controller;
    setLoadingDetail(true);
    try {
      const detail = await api.getAlbum(albumId, controller.signal);
      if (!controller.signal.aborted) setAlbumAssets(detail.assets);
    } catch (err) {
      if (isAbortError(err)) return;
      setError(err instanceof ApiError ? err.message : "加载相册详情失败。");
    } finally {
      if (detailAbortRef.current === controller) setLoadingDetail(false);
    }
  }, []);

  React.useEffect(() => {
    if (!open) {
      detailAbortRef.current?.abort();
      return;
    }
    setError(null);
    setNotice(null);
  }, [open]);

  const startEdit = (album: Album) => {
    setForm({
      id: album.id,
      slug: album.slug,
      title: album.title,
      description: album.description,
      is_public: album.is_public,
      allow_original: album.allow_original,
      enable_visible_watermark: album.enable_visible_watermark,
      watermark_text: album.watermark_text,
      sort_order: album.sort_order,
    });
    setActiveAlbumId(album.id);
    setError(null);
    setNotice(null);
    void loadDetail(album.id);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form.slug.trim() || !form.title.trim()) {
      setError("请填写相册 Slug 和标题。");
      return;
    }
    setSaving(true);
    setError(null);
    setNotice(null);
    const payload = {
      slug: form.slug.trim(),
      title: form.title.trim(),
      description: form.description.trim(),
      is_public: form.is_public,
      allow_original: form.allow_original,
      enable_visible_watermark: form.enable_visible_watermark,
      watermark_text: form.watermark_text.trim(),
      sort_order: Number(form.sort_order) || 0,
    };
    try {
      if (form.id) {
        await api.updateAlbum(form.id, payload);
        setNotice("相册已更新。");
      } else {
        const created = await api.createAlbum(payload);
        if (selectedAssetIds.length > 0) {
          await api.addAlbumItems(created.id, selectedAssetIds);
          setNotice(`相册已创建并加入 ${selectedAssetIds.length} 项选中资源。`);
        } else {
          setNotice("相册已创建。");
        }
        setForm({ ...EMPTY_FORM });
      }
      onChanged();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "保存相册失败。");
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (albumId: string) => {
    setError(null);
    try {
      await api.deleteAlbum(albumId);
      if (form.id === albumId) setForm(EMPTY_FORM);
      if (activeAlbumId === albumId) {
        setActiveAlbumId(null);
        setAlbumAssets([]);
      }
      setDeleteTarget(null);
      onChanged();
      setNotice("相册已删除。");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "删除相册失败。");
    }
  };

  const handleAddSelected = async (albumId: string) => {
    if (selectedAssetIds.length === 0) return;
    setError(null);
    try {
      const res = await api.addAlbumItems(albumId, selectedAssetIds);
      setNotice(`已加入 ${res.added} 项资源。`);
      if (activeAlbumId === albumId) void loadDetail(albumId);
      onChanged();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "加入相册失败。");
    }
  };

  const handleRemoveItem = async (albumId: string, assetId: string) => {
    setError(null);
    try {
      await api.removeAlbumItems(albumId, [assetId]);
      setAlbumAssets((prev) => prev.filter((a) => a.id !== assetId));
      onChanged();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "移除资源失败。");
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>相册管理</DialogTitle>
          <DialogDescription>
            管理公开画廊与私有相册。当前工作台已选中 <span className="tabular-nums">{selectedAssetIds.length}</span> 项资源。
          </DialogDescription>
        </DialogHeader>

        {error && <Alert>{error}</Alert>}
        {notice && <div className="text-xs text-muted-foreground">{notice}</div>}

        <div className="grid grid-cols-1 gap-6 md:grid-cols-[1.1fr_1fr]">
          <div className="flex flex-col gap-3">
            <div className="flex items-center justify-between">
              <span className="text-xs font-medium tabular-nums text-muted-foreground">相册列表 ({albums.length})</span>
              <Button size="sm" variant="outline" onClick={() => { setForm(EMPTY_FORM); setActiveAlbumId(null); setAlbumAssets([]); }}>
                <Plus className="size-3.5" />
                新建
              </Button>
            </div>
            <ScrollArea className="h-72 rounded-md border">
              <div className="flex flex-col divide-y">
                {albums.length === 0 ? (
                  <div className="py-10 text-center text-xs text-muted-foreground">暂无相册。</div>
                ) : (
                  albums.map((album) => (
                    <div key={album.id} className="flex flex-col gap-2 p-3">
                      <div className="flex items-center justify-between gap-2">
                        <div className="min-w-0">
                          <div className="truncate text-sm font-medium">{album.title}</div>
                          <div className="text-xs text-muted-foreground">
                            /{album.slug}  <span className="tabular-nums">{album.asset_count} 项</span>
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1">
                          {album.is_public && (
                            <Button asChild size="icon-sm" variant="ghost" title="查看公开页">
                              <Link href={`/albums/${encodeURIComponent(album.slug)}`} target="_blank">
                                <ExternalLink className="size-3.5" />
                              </Link>
                            </Button>
                          )}
                          <Button size="icon-sm" variant="ghost" aria-label="编辑相册" onClick={() => startEdit(album)}>
                            <Pencil className="size-3.5" />
                          </Button>
                          <Button size="icon-sm" variant="ghost" aria-label="删除相册" onClick={() => setDeleteTarget(album)}>
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant="outline">{album.is_public ? "公开" : "私有"}</Badge>
                        <Badge variant="outline">{album.allow_original ? "允许原片" : "压缩预览"}</Badge>
                        {album.enable_visible_watermark && <Badge variant="outline">明水印</Badge>}
                        {selectedAssetIds.length > 0 && (
                          <Button
                            size="sm"
                            variant="outline"
                            className="ml-auto h-6 px-2 text-[11px] tabular-nums"
                            onClick={() => handleAddSelected(album.id)}
                          >
                            加入选中 ({selectedAssetIds.length})
                          </Button>
                        )}
                      </div>
                    </div>
                  ))
                )}
              </div>
            </ScrollArea>

            {activeAlbumId && (
              <div className="flex flex-col gap-2">
                <span className="text-xs font-medium tabular-nums text-muted-foreground">
                  相册内资源 ({albumAssets.length})
                </span>
                <ScrollArea className="h-36 rounded-md border p-2">
                  {loadingDetail ? (
                    <div className="py-6 text-center text-xs text-muted-foreground">加载中</div>
                  ) : albumAssets.length === 0 ? (
                    <div className="py-6 text-center text-xs text-muted-foreground">相册内暂无资源。</div>
                  ) : (
                    <div className="grid grid-cols-4 gap-2">
                      {albumAssets.map((a) => (
                        <div key={a.id} className="group relative overflow-hidden rounded-sm border bg-card">
                          {/* eslint-disable-next-line @next/next/no-img-element */}
                          <img src={urls.assetThumb(a.id)} alt={a.original_filename} className="aspect-square w-full object-cover" />
                          <button
                            type="button"
                            aria-label="从相册移除"
                            onClick={() => handleRemoveItem(activeAlbumId, a.id)}
                            className="absolute right-1 top-1 rounded-sm bg-black/70 px-1 text-[10px] text-white opacity-0 group-hover:opacity-100"
                          >
                            移除
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </ScrollArea>
              </div>
            )}
          </div>

          <form onSubmit={handleSave} className="flex flex-col gap-3 rounded-lg border bg-card p-4">
            <div className="text-sm font-medium">{form.id ? "编辑相册" : "新建相册"}</div>
            <Separator />
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="album-title" className="text-xs">标题</Label>
              <Input
                id="album-title"
                value={form.title}
                onChange={(e) => setForm((prev) => ({ ...prev, title: e.target.value }))}
                placeholder="京都秋色"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="album-slug" className="text-xs">Slug (URL 路径)</Label>
              <Input
                id="album-slug"
                value={form.slug}
                onChange={(e) => setForm((prev) => ({ ...prev, slug: e.target.value }))}
                placeholder="kyoto-autumn"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="album-desc" className="text-xs">说明</Label>
              <Textarea
                id="album-desc"
                value={form.description}
                onChange={(e) => setForm((prev) => ({ ...prev, description: e.target.value }))}
                placeholder="相册描述"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="album-sort" className="text-xs">排序权重</Label>
              <Input
                id="album-sort"
                type="number"
                className="tabular-nums"
                value={form.sort_order}
                onChange={(e) => setForm((prev) => ({ ...prev, sort_order: Number(e.target.value) }))}
              />
            </div>
            <div className="flex items-center justify-between">
              <Label htmlFor="album-public" className="text-xs font-normal">公开画廊可见</Label>
              <Switch
                id="album-public"
                checked={form.is_public}
                onCheckedChange={(checked) => setForm((prev) => ({ ...prev, is_public: checked }))}
              />
            </div>
            <div className="flex items-center justify-between">
              <Label htmlFor="album-orig" className="text-xs font-normal">允许访问原片</Label>
              <Switch
                id="album-orig"
                checked={form.allow_original}
                onCheckedChange={(checked) => setForm((prev) => ({ ...prev, allow_original: checked }))}
              />
            </div>
            <div className="flex items-center justify-between">
              <Label htmlFor="album-wm" className="text-xs font-normal">启用明水印</Label>
              <Switch
                id="album-wm"
                checked={form.enable_visible_watermark}
                onCheckedChange={(checked) => setForm((prev) => ({ ...prev, enable_visible_watermark: checked }))}
              />
            </div>
            {form.enable_visible_watermark && (
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="album-wm-text" className="text-xs">水印文案</Label>
                <Input
                  id="album-wm-text"
                  value={form.watermark_text}
                  onChange={(e) => setForm((prev) => ({ ...prev, watermark_text: e.target.value }))}
                  placeholder="HalideArk"
                />
              </div>
            )}
            <Button type="submit" disabled={saving} className="mt-1">
              {saving ? "保存中" : form.id ? "更新相册" : "创建相册"}
            </Button>
          </form>
        </div>
        <ConfirmDialog
          open={!!deleteTarget}
          onOpenChange={(next) => !next && setDeleteTarget(null)}
          title="删除相册"
          description={`确认删除相册「${deleteTarget?.title ?? ""}」？相册内的原始资产不会被删除。`}
          onConfirm={() => (deleteTarget ? handleDelete(deleteTarget.id) : undefined)}
        />
      </DialogContent>
    </Dialog>
  );
}
