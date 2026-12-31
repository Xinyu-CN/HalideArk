"use client";

import * as React from "react";
import { Check, Copy, Eye, Trash2 } from "lucide-react";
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api, ApiError, isAbortError } from "@/lib/api/client";
import type {
  Album,
  FolderNode,
  ShareAccessLog,
  ShareFolderMode,
  ShareLink,
  ShareSourceType,
} from "@/lib/api/types";
import { formatDateTime } from "@/lib/format";

export interface SharePreset {
  sourceType: ShareSourceType;
  folderId?: string;
  albumId?: string;
  assetIds?: string[];
  title?: string;
}

interface SharesDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  shares: ShareLink[];
  folders: FolderNode[];
  albums: Album[];
  selectedAssetIds: string[];
  preset?: SharePreset | null;
  onChanged: () => void;
}

export function SharesDialog({
  open,
  onOpenChange,
  shares,
  folders,
  albums,
  selectedAssetIds,
  preset,
  onChanged,
}: SharesDialogProps) {
  const [tab, setTab] = React.useState<"list" | "create">("list");
  const [title, setTitle] = React.useState("");
  const [remark, setRemark] = React.useState("");
  const [sourceType, setSourceType] = React.useState<ShareSourceType>("ASSETS");
  const [folderId, setFolderId] = React.useState("");
  const [folderMode, setFolderMode] = React.useState<ShareFolderMode>("DYNAMIC");
  const [albumId, setAlbumId] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [expiresAt, setExpiresAt] = React.useState("");
  const [maxViews, setMaxViews] = React.useState("");
  const [visibleWm, setVisibleWm] = React.useState(false);
  const [watermarkText, setWatermarkText] = React.useState("");
  const [blindWm, setBlindWm] = React.useState(true);
  const [allowOriginal, setAllowOriginal] = React.useState(false);
  const [allowDownload, setAllowDownload] = React.useState(false);

  const [creating, setCreating] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [notice, setNotice] = React.useState<string | null>(null);
  const [copiedId, setCopiedId] = React.useState<string | null>(null);

  const [detailShare, setDetailShare] = React.useState<ShareLink | null>(null);
  const [accessLogs, setAccessLogs] = React.useState<ShareAccessLog[]>([]);
  const [loadingLogs, setLoadingLogs] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<ShareLink | null>(null);
  const logsAbortRef = React.useRef<AbortController | null>(null);

  React.useEffect(() => {
    if (!open) {
      logsAbortRef.current?.abort();
      return;
    }
    setError(null);
    setNotice(null);
    if (preset) {
      setTab("create");
      setSourceType(preset.sourceType);
      setTitle(preset.title ?? "");
      if (preset.folderId) setFolderId(preset.folderId);
      if (preset.albumId) setAlbumId(preset.albumId);
    } else {
      setTab("list");
    }
  }, [open, preset]);

  const effectiveAssetIds = preset?.assetIds ?? selectedAssetIds;

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim()) {
      setError("请输入分享标题。");
      return;
    }
    if (sourceType === "ASSETS" && effectiveAssetIds.length === 0) {
      setError("请先在工作台选择至少一项资源。");
      return;
    }
    if (sourceType === "FOLDER" && !folderId) {
      setError("请选择要分享的目录。");
      return;
    }
    if (sourceType === "ALBUM" && !albumId) {
      setError("请选择要分享的相册。");
      return;
    }

    setCreating(true);
    setError(null);
    setNotice(null);
    try {
      const created = await api.createShare({
        title: title.trim(),
        remark: remark.trim(),
        source_type: sourceType,
        folder_id: sourceType === "FOLDER" ? folderId : null,
        folder_mode: sourceType === "FOLDER" ? folderMode : null,
        album_id: sourceType === "ALBUM" ? albumId : null,
        asset_ids: sourceType === "ASSETS" ? effectiveAssetIds : undefined,
        password: password.trim() || null,
        expires_at: expiresAt ? new Date(expiresAt).toISOString() : null,
        max_views: maxViews ? Number(maxViews) : null,
        enable_visible_watermark: visibleWm,
        watermark_text: watermarkText.trim(),
        enable_blind_watermark: blindWm,
        allow_original: allowOriginal,
        allow_download: allowDownload,
      });
      setNotice(`已创建分享 ${created.share_code}。`);
      setTitle("");
      setRemark("");
      setPassword("");
      setExpiresAt("");
      setMaxViews("");
      setTab("list");
      onChanged();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "创建分享失败。");
    } finally {
      setCreating(false);
    }
  };

  const handleCopy = async (share: ShareLink) => {
    const url = `${window.location.origin}/s/${share.token}`;
    try {
      await navigator.clipboard.writeText(url);
      setCopiedId(share.id);
      setTimeout(() => setCopiedId((prev) => (prev === share.id ? null : prev)), 1500);
    } catch {
      setNotice(`分享链接：${url}`);
    }
  };

  const handleToggleRevoke = async (share: ShareLink) => {
    setError(null);
    try {
      await api.updateShare(share.id, { is_revoked: !share.is_revoked });
      onChanged();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "更新分享状态失败。");
    }
  };

  const handleDelete = async (shareId: string) => {
    setError(null);
    try {
      await api.deleteShare(shareId);
      if (detailShare?.id === shareId) {
        setDetailShare(null);
        setAccessLogs([]);
      }
      setDeleteTarget(null);
      onChanged();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "删除分享失败。");
    }
  };

  const inspectLogs = async (share: ShareLink) => {
    logsAbortRef.current?.abort();
    const controller = new AbortController();
    logsAbortRef.current = controller;
    setDetailShare(share);
    setLoadingLogs(true);
    try {
      const detail = await api.getShareDetail(share.id, controller.signal);
      if (!controller.signal.aborted) setAccessLogs(detail.access_logs ?? []);
    } catch (err) {
      if (isAbortError(err)) return;
      setError(err instanceof ApiError ? err.message : "读取访问日志失败。");
    } finally {
      if (logsAbortRef.current === controller) setLoadingLogs(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>分享与盲水印分发</DialogTitle>
          <DialogDescription>
            管理受密码保护、有效期限制与 DWT-DCT 盲水印溯源的分享链接。
          </DialogDescription>
        </DialogHeader>

        {error && <Alert>{error}</Alert>}
        {notice && <div className="text-xs text-muted-foreground">{notice}</div>}

        <Tabs value={tab} onValueChange={(v) => setTab(v as "list" | "create")}>
          <TabsList>
            <TabsTrigger value="list" className="tabular-nums">分享列表 ({shares.length})</TabsTrigger>
            <TabsTrigger value="create">新建分享</TabsTrigger>
          </TabsList>

          <TabsContent value="list" className="mt-4 flex flex-col gap-4">
            <ScrollArea className="h-72 rounded-md border">
              <div className="flex flex-col divide-y">
                {shares.length === 0 ? (
                  <div className="py-10 text-center text-xs text-muted-foreground">暂无分享链接。</div>
                ) : (
                  shares.map((share) => (
                    <div key={share.id} className="flex flex-col gap-2 p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-2">
                          <span className="truncate text-sm font-medium">{share.title}</span>
                          <Badge variant="outline" className="font-mono text-[11px]">
                            {share.share_code}
                          </Badge>
                          <Badge variant={share.is_revoked ? "outline" : "default"}>
                            {share.is_revoked ? "已撤销" : "有效"}
                          </Badge>
                        </div>
                        <div className="flex items-center gap-1">
                          <Button size="icon-sm" variant="ghost" title="复制链接" onClick={() => handleCopy(share)}>
                            {copiedId === share.id ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                          </Button>
                          <Button size="icon-sm" variant="ghost" title="查看访问日志" onClick={() => inspectLogs(share)}>
                            <Eye className="size-3.5" />
                          </Button>
                          <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => handleToggleRevoke(share)}>
                            {share.is_revoked ? "恢复" : "撤销"}
                          </Button>
                          <Button size="icon-sm" variant="ghost" title="删除分享" aria-label="删除分享" onClick={() => setDeleteTarget(share)}>
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground tabular-nums">
                        <span>{share.source_type}</span>
                        {share.folder_path && <span>目录: {share.folder_path} ({share.folder_mode})</span>}
                        {share.album_title && <span>相册: {share.album_title}</span>}
                        <span>浏览 {share.view_count}{share.max_views ? ` / ${share.max_views}` : ""}</span>
                        <span>{share.has_password ? "需密码" : "免密"}</span>
                        <span>{share.enable_blind_watermark ? "盲水印开" : "盲水印关"}</span>
                        <span>{share.allow_original ? "允许原片" : "压缩预览"}</span>
                        {share.expires_at && <span>截止 {formatDateTime(share.expires_at)}</span>}
                      </div>
                    </div>
                  ))
                )}
              </div>
            </ScrollArea>

            {detailShare && (
              <div className="flex flex-col gap-2">
                <Separator />
                <div className="flex items-center justify-between text-xs font-medium">
                  <span>访问日志：{detailShare.title} ({detailShare.share_code})</span>
                  <Button variant="ghost" size="sm" onClick={() => setDetailShare(null)}>收起</Button>
                </div>
                <ScrollArea className="h-44 rounded-md border">
                  {loadingLogs ? (
                    <div className="py-8 text-center text-xs text-muted-foreground">加载中</div>
                  ) : accessLogs.length === 0 ? (
                    <div className="py-8 text-center text-xs text-muted-foreground">暂无访问记录。</div>
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>动作</TableHead>
                          <TableHead>IP</TableHead>
                          <TableHead>User-Agent</TableHead>
                          <TableHead>时间</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {accessLogs.map((log) => (
                          <TableRow key={log.id} className="text-xs">
                            <TableCell>{log.action}</TableCell>
                            <TableCell className="font-mono tabular-nums">{log.ip_address}</TableCell>
                            <TableCell className="max-w-xs truncate text-muted-foreground">{log.user_agent}</TableCell>
                            <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">
                              {formatDateTime(log.created_at)}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                </ScrollArea>
              </div>
            )}
          </TabsContent>

          <TabsContent value="create" className="mt-4">
            <form onSubmit={handleCreate} className="grid grid-cols-1 gap-4 rounded-lg border bg-card p-4 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="share-title" className="text-xs">分享标题</Label>
                <Input
                  id="share-title"
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder="2026 京都交付选集"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="share-remark" className="text-xs">接收方备注</Label>
                <Input
                  id="share-remark"
                  value={remark}
                  onChange={(e) => setRemark(e.target.value)}
                  placeholder="内部溯源备注"
                />
              </div>

              <div className="flex flex-col gap-1.5">
                <Label className="text-xs">分享来源类型</Label>
                <Select value={sourceType} onValueChange={(v) => setSourceType(v as ShareSourceType)}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="ASSETS">选中资源 ({effectiveAssetIds.length})</SelectItem>
                    <SelectItem value="FOLDER">整个目录</SelectItem>
                    <SelectItem value="ALBUM">相册</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              {sourceType === "FOLDER" && (
                <>
                  <div className="flex flex-col gap-1.5">
                    <Label className="text-xs">目标目录</Label>
                    <Select value={folderId} onValueChange={setFolderId}>
                      <SelectTrigger>
                        <SelectValue placeholder="选择目录" />
                      </SelectTrigger>
                      <SelectContent>
                        {folders.map((f) => (
                          <SelectItem key={f.id} value={f.id}>
                            {f.display_path} ({f.asset_count})
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <Label className="text-xs">目录模式</Label>
                    <Select value={folderMode} onValueChange={(v) => setFolderMode(v as ShareFolderMode)}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="DYNAMIC">DYNAMIC（跟随新增）</SelectItem>
                        <SelectItem value="SNAPSHOT">SNAPSHOT（固定快照）</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                </>
              )}

              {sourceType === "ALBUM" && (
                <div className="flex flex-col gap-1.5">
                  <Label className="text-xs">目标相册</Label>
                  <Select value={albumId} onValueChange={setAlbumId}>
                    <SelectTrigger>
                      <SelectValue placeholder="选择相册" />
                    </SelectTrigger>
                    <SelectContent>
                      {albums.map((a) => (
                        <SelectItem key={a.id} value={a.id}>
                          {a.title} ({a.asset_count})
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="share-password" className="text-xs">访问密码（留空免密）</Label>
                <Input
                  id="share-password"
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="可选"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="share-expires" className="text-xs">过期时间（可选）</Label>
                <Input
                  id="share-expires"
                  type="datetime-local"
                  className="tabular-nums"
                  value={expiresAt}
                  onChange={(e) => setExpiresAt(e.target.value)}
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="share-max-views" className="text-xs">最大访问次数（可选）</Label>
                <Input
                  id="share-max-views"
                  type="number"
                  min={1}
                  className="tabular-nums"
                  value={maxViews}
                  onChange={(e) => setMaxViews(e.target.value)}
                />
              </div>

              <div className="flex flex-col justify-center gap-3 sm:col-span-2">
                <Separator />
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div className="flex items-center justify-between gap-2">
                    <Label htmlFor="share-blind" className="text-xs font-normal">启用 DWT-DCT 盲水印（默认开启）</Label>
                    <Switch id="share-blind" checked={blindWm} onCheckedChange={setBlindWm} />
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <Label htmlFor="share-visible" className="text-xs font-normal">启用可见明水印</Label>
                    <Switch id="share-visible" checked={visibleWm} onCheckedChange={setVisibleWm} />
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <Label htmlFor="share-original" className="text-xs font-normal">允许查看原片</Label>
                    <Switch id="share-original" checked={allowOriginal} onCheckedChange={setAllowOriginal} />
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <Label htmlFor="share-download" className="text-xs font-normal">允许下载文件</Label>
                    <Switch id="share-download" checked={allowDownload} onCheckedChange={setAllowDownload} />
                  </div>
                </div>
                {visibleWm && (
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="share-wm-text" className="text-xs">明水印文案</Label>
                    <Input
                      id="share-wm-text"
                      value={watermarkText}
                      onChange={(e) => setWatermarkText(e.target.value)}
                      placeholder="仅供审阅"
                    />
                  </div>
                )}
              </div>

              <div className="flex justify-end sm:col-span-2">
                <Button type="submit" disabled={creating}>
                  {creating ? "创建中" : "创建分享链接"}
                </Button>
              </div>
            </form>
          </TabsContent>
        </Tabs>
        <ConfirmDialog
          open={!!deleteTarget}
          onOpenChange={(next) => !next && setDeleteTarget(null)}
          title="删除分享链接"
          description={`确认永久删除分享「${deleteTarget?.title ?? ""}」(${deleteTarget?.share_code ?? ""})？删除后该盲水印追踪记录与访问链接将一并移除。`}
          onConfirm={() => (deleteTarget ? handleDelete(deleteTarget.id) : undefined)}
        />
      </DialogContent>
    </Dialog>
  );
}
