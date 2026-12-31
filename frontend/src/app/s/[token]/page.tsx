"use client";

import * as React from "react";
import { useParams } from "next/navigation";
import { ChevronLeft, ChevronRight, Folder, Lock } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { LogoMark, TopNav } from "@/components/media/top-nav";
import { PhotoWall } from "@/components/media/photo-wall";
import { DarkroomLightbox } from "@/components/media/darkroom-lightbox";
import { api, ApiError, isAbortError } from "@/lib/api/client";
import type { MediaType, PublicAsset, PublicShareInfo, ShareSubfolder } from "@/lib/api/types";
import { formatDateTime } from "@/lib/format";
import { publicAssetToLightboxItem, publicAssetToWallItem } from "@/lib/media-items";

const PAGE_SIZE = 60;

const MEDIA_FILTERS: { value: MediaType | "ALL"; label: string }[] = [
  { value: "ALL", label: "全部" },
  { value: "PHOTO", label: "照片" },
  { value: "LIVE_PHOTO", label: "实况" },
  { value: "VIDEO", label: "视频" },
];

function buildCrumbs(subfolder: string): { label: string; path: string }[] {
  const trimmed = subfolder.replace(/^\/+|\/+$/g, "");
  if (!trimmed) return [];
  const parts = trimmed.split("/").filter(Boolean);
  return parts.map((segment, index) => ({
    label: segment,
    path: parts.slice(0, index + 1).join("/"),
  }));
}

export default function ShareAccessPage() {
  const params = useParams<{ token: string }>();
  const token = typeof params.token === "string" ? params.token : "";

  const [info, setInfo] = React.useState<PublicShareInfo | null>(null);
  const [assets, setAssets] = React.useState<PublicAsset[]>([]);
  const [subfolders, setSubfolders] = React.useState<ShareSubfolder[]>([]);
  const [total, setTotal] = React.useState(0);
  const [subfolder, setSubfolder] = React.useState("");
  const [mediaType, setMediaType] = React.useState<MediaType | "ALL">("ALL");
  const [page, setPage] = React.useState(1);

  const [loadingInfo, setLoadingInfo] = React.useState(true);
  const [loadingAssets, setLoadingAssets] = React.useState(false);
  const [fatalError, setFatalError] = React.useState<string | null>(null);
  const [assetError, setAssetError] = React.useState<string | null>(null);

  const [password, setPassword] = React.useState("");
  const [unlocking, setUnlocking] = React.useState(false);
  const [unlockError, setUnlockError] = React.useState<string | null>(null);

  const [openIndex, setOpenIndex] = React.useState<number | null>(null);

  const loadInfo = React.useCallback(async (signal?: AbortSignal) => {
    if (!token) return;
    setLoadingInfo(true);
    setFatalError(null);
    try {
      const data = await api.getPublicShareInfo(token, signal);
      setInfo(data);
      if (data.subfolders) setSubfolders(data.subfolders);
    } catch (err) {
      if (isAbortError(err)) return;
      if (err instanceof ApiError) {
        if (err.status === 404) setFatalError("分享链接不存在或已失效。");
        else if (err.status === 410 || err.status === 403) setFatalError(err.message || "分享链接已撤销或过期。");
        else setFatalError(err.message);
      } else {
        setFatalError("分享信息加载失败。");
      }
    } finally {
      if (!signal?.aborted) setLoadingInfo(false);
    }
  }, [token]);

  const loadAssets = React.useCallback(
    async (
      targetFolder: string,
      type: MediaType | "ALL",
      targetPage: number,
      signal?: AbortSignal,
    ) => {
      if (!token) return;
      setLoadingAssets(true);
      setAssetError(null);
      try {
        const res = await api.listPublicShareAssets(
          token,
          {
            subfolder: targetFolder || undefined,
            media_type: type === "ALL" ? undefined : type,
            page: targetPage,
            page_size: PAGE_SIZE,
          },
          signal,
        );
        setAssets(res.items);
        setTotal(res.total);
        setSubfolders(res.subfolders ?? []);
      } catch (err) {
        if (isAbortError(err)) return;
        if (err instanceof ApiError && err.status === 403 && err.code === "password_required") {
          setInfo((prev) => (prev ? { ...prev, requires_password: true, unlocked: false } : prev));
          return;
        }
        setAssetError(err instanceof ApiError ? err.message : "分享内容加载失败。");
      } finally {
        if (!signal?.aborted) setLoadingAssets(false);
      }
    },
    [token],
  );

  React.useEffect(() => {
    const controller = new AbortController();
    void loadInfo(controller.signal);
    return () => controller.abort();
  }, [loadInfo]);

  const unlocked = !!info && (!info.requires_password || info.unlocked);

  React.useEffect(() => {
    if (!unlocked) return;
    const controller = new AbortController();
    void loadAssets(subfolder, mediaType, page, controller.signal);
    return () => controller.abort();
  }, [unlocked, subfolder, mediaType, page, loadAssets]);

  const handleUnlock = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!password.trim()) {
      setUnlockError("请输入访问密码。");
      return;
    }
    setUnlocking(true);
    setUnlockError(null);
    try {
      const res = await api.unlockPublicShare(token, password);
      if (res.unlocked) {
        setPassword("");
        setInfo((prev) => (prev ? { ...prev, unlocked: true } : prev));
      } else {
        setUnlockError("密码校验未通过。");
      }
    } catch (err) {
      setUnlockError(err instanceof ApiError ? err.message : "密码校验失败。");
    } finally {
      setUnlocking(false);
    }
  };

  const wallItems = React.useMemo(() => assets.map(publicAssetToWallItem), [assets]);
  const lightboxItems = React.useMemo(() => assets.map(publicAssetToLightboxItem), [assets]);
  const crumbs = React.useMemo(() => buildCrumbs(subfolder), [subfolder]);
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  return (
    <div className="flex min-h-screen flex-col bg-background">
      <TopNav brand={<LogoMark href="/" label="HalideArk" />} />

      <main className="mx-auto flex w-full max-w-[1600px] flex-1 flex-col gap-6 px-4 py-6 sm:px-6 sm:py-8">
        {loadingInfo ? (
          <div className="flex flex-col gap-4">
            <Skeleton className="h-8 w-72" />
            <Skeleton className="h-4 w-52" />
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
              {Array.from({ length: 6 }).map((_, idx) => (
                <Skeleton key={idx} className="aspect-[4/3] w-full rounded-md" />
              ))}
            </div>
          </div>
        ) : fatalError ? (
          <div className="flex flex-1 items-center justify-center py-16">
            <Card className="w-full max-w-md">
              <CardHeader>
                <CardTitle>无法访问此分享</CardTitle>
                <CardDescription>{fatalError}</CardDescription>
              </CardHeader>
            </Card>
          </div>
        ) : info && info.requires_password && !info.unlocked ? (
          <div className="flex flex-1 items-center justify-center py-16">
            <Card className="w-full max-w-sm">
              <CardHeader>
                <div className="mb-1 flex items-center gap-2 text-muted-foreground">
                  <Lock className="size-4" />
                  <span className="text-xs">受密码保护</span>
                </div>
                <CardTitle>{info.title}</CardTitle>
                <CardDescription>输入访问密码以查看分享内容。</CardDescription>
              </CardHeader>
              <CardContent>
                <form onSubmit={handleUnlock} className="flex flex-col gap-4">
                  <div className="flex flex-col gap-2">
                    <Label htmlFor="share-password">访问密码</Label>
                    <Input
                      id="share-password"
                      type="password"
                      autoFocus
                      autoComplete="current-password"
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                      placeholder="输入密码"
                    />
                  </div>
                  {unlockError && <Alert>{unlockError}</Alert>}
                  <Button type="submit" disabled={unlocking}>
                    {unlocking ? "验证中" : "解锁访问"}
                  </Button>
                </form>
              </CardContent>
            </Card>
          </div>
        ) : info ? (
          <>
            <header className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center gap-2.5">
                <h1 className="mr-1 text-2xl font-semibold tracking-tight">{info.title}</h1>
                <Badge variant="outline">
                  {info.allow_original ? "允许原片" : "压缩预览"}
                </Badge>
                <Badge variant="outline">
                  {info.allow_download ? "允许下载" : "仅限浏览"}
                </Badge>
                {info.enable_visible_watermark && <Badge variant="outline">明水印</Badge>}
                {info.enable_blind_watermark && <Badge variant="outline">盲水印追踪</Badge>}
                <Badge variant="secondary" className="tabular-nums">
                  {total || info.asset_count} 项
                </Badge>
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
                {info.folder_path && <span>目录：{info.folder_path}</span>}
                {info.expires_at && (
                  <span className="tabular-nums">有效期至：{formatDateTime(info.expires_at)}</span>
                )}
              </div>
            </header>

            <Separator />

            {(info.source_type === "FOLDER" || subfolders.length > 0 || crumbs.length > 0) && (
              <div className="flex flex-col gap-3">
                <Breadcrumb>
                  <BreadcrumbList>
                    <BreadcrumbItem>
                      {crumbs.length === 0 ? (
                        <BreadcrumbPage>根目录</BreadcrumbPage>
                      ) : (
                        <BreadcrumbLink
                          href="#"
                          onClick={(e) => {
                            e.preventDefault();
                            setSubfolder("");
                            setPage(1);
                            setOpenIndex(null);
                          }}
                        >
                          根目录
                        </BreadcrumbLink>
                      )}
                    </BreadcrumbItem>
                    {crumbs.map((crumb, idx) => (
                      <React.Fragment key={crumb.path}>
                        <BreadcrumbSeparator />
                        <BreadcrumbItem>
                          {idx === crumbs.length - 1 ? (
                            <BreadcrumbPage>{crumb.label}</BreadcrumbPage>
                          ) : (
                            <BreadcrumbLink
                              href="#"
                              onClick={(e) => {
                                e.preventDefault();
                                setSubfolder(crumb.path);
                                setPage(1);
                                setOpenIndex(null);
                              }}
                            >
                              {crumb.label}
                            </BreadcrumbLink>
                          )}
                        </BreadcrumbItem>
                      </React.Fragment>
                    ))}
                  </BreadcrumbList>
                </Breadcrumb>

                {subfolders.length > 0 && (
                  <div className="flex flex-wrap gap-2">
                    {subfolders.map((sf) => (
                      <Button
                        key={sf.path}
                        variant="outline"
                        size="sm"
                        onClick={() => {
                          setSubfolder(sf.path);
                          setPage(1);
                          setOpenIndex(null);
                        }}
                      >
                        <Folder className="size-3.5 text-muted-foreground" />
                        <span>{sf.name}</span>
                        <span className="tabular-nums text-muted-foreground">{sf.count}</span>
                      </Button>
                    ))}
                  </div>
                )}
              </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-1 rounded-lg bg-card p-1">
                {MEDIA_FILTERS.map((filter) => (
                  <Button
                    key={filter.value}
                    variant={mediaType === filter.value ? "secondary" : "ghost"}
                    size="sm"
                    className={
                      mediaType === filter.value
                        ? "bg-accent text-foreground hover:bg-accent"
                        : "text-muted-foreground hover:text-foreground"
                    }
                    onClick={() => {
                      setMediaType(filter.value);
                      setPage(1);
                      setOpenIndex(null);
                    }}
                  >
                    {filter.label}
                  </Button>
                ))}
              </div>
              <span className="text-xs tabular-nums text-muted-foreground">当前共 {total} 项</span>
            </div>

            {assetError && <Alert>{assetError}</Alert>}

            {loadingAssets ? (
              <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
                {Array.from({ length: 8 }).map((_, idx) => (
                  <Skeleton key={idx} className="aspect-[4/3] w-full rounded-md" />
                ))}
              </div>
            ) : (
              <PhotoWall
                items={wallItems}
                onOpen={setOpenIndex}
                targetRowHeight={260}
                emptyText="当前目录暂无可浏览的内容。"
              />
            )}

            {totalPages > 1 && (
              <div className="flex items-center justify-center gap-3 pt-4">
                <Button
                  variant="outline"
                  size="sm"
                  disabled={page <= 1 || loadingAssets}
                  onClick={() => {
                    setPage((p) => Math.max(1, p - 1));
                    setOpenIndex(null);
                  }}
                >
                  <ChevronLeft />
                  上一页
                </Button>
                <span className="text-xs tabular-nums text-muted-foreground">
                  {page} / {totalPages}
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={page >= totalPages || loadingAssets}
                  onClick={() => {
                    setPage((p) => Math.min(totalPages, p + 1));
                    setOpenIndex(null);
                  }}
                >
                  下一页
                  <ChevronRight />
                </Button>
              </div>
            )}
          </>
        ) : null}
      </main>

      <DarkroomLightbox
        items={lightboxItems}
        openIndex={openIndex}
        onClose={() => setOpenIndex(null)}
      />
    </div>
  );
}
