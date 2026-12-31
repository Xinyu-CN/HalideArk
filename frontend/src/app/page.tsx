"use client";

import * as React from "react";
import Link from "next/link";
import { ChevronLeft, ChevronRight, Lock } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { TopNav } from "@/components/media/top-nav";
import { PhotoWall } from "@/components/media/photo-wall";
import { DarkroomLightbox } from "@/components/media/darkroom-lightbox";
import { api, ApiError, isAbortError } from "@/lib/api/client";
import type { Album, MediaType, PublicAsset } from "@/lib/api/types";
import { publicAssetToLightboxItem, publicAssetToWallItem } from "@/lib/media-items";

const PAGE_SIZE = 60;

const MEDIA_FILTERS: { value: MediaType | "ALL"; label: string }[] = [
  { value: "ALL", label: "全部" },
  { value: "PHOTO", label: "照片" },
  { value: "LIVE_PHOTO", label: "实况" },
  { value: "VIDEO", label: "视频" },
];

export default function PublicGalleryPage() {
  const [albums, setAlbums] = React.useState<Album[]>([]);
  const [assets, setAssets] = React.useState<PublicAsset[]>([]);
  const [total, setTotal] = React.useState(0);
  const [mediaType, setMediaType] = React.useState<MediaType | "ALL">("ALL");
  const [page, setPage] = React.useState(1);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  const [openIndex, setOpenIndex] = React.useState<number | null>(null);

  const load = React.useCallback(
    async (type: MediaType | "ALL", targetPage: number, signal?: AbortSignal) => {
      setLoading(true);
      setError(null);
      try {
        const data = await api.getPublicGallery(
          {
            media_type: type === "ALL" ? undefined : type,
            page: targetPage,
            page_size: PAGE_SIZE,
          },
          signal,
        );
        setAlbums(data.albums.filter((album) => album.is_public));
        setAssets(data.assets);
        setTotal(data.total);
      } catch (err) {
        if (isAbortError(err)) return;
        setError(err instanceof ApiError ? err.message : "公开画廊加载失败。");
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [],
  );

  React.useEffect(() => {
    const controller = new AbortController();
    void load(mediaType, page, controller.signal);
    return () => controller.abort();
  }, [load, mediaType, page]);

  const wallItems = React.useMemo(() => assets.map(publicAssetToWallItem), [assets]);
  const lightboxItems = React.useMemo(() => assets.map(publicAssetToLightboxItem), [assets]);
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  return (
    <div className="flex min-h-screen flex-col bg-background">
      <TopNav
        actions={
          <Button asChild variant="ghost" size="sm" className="text-muted-foreground hover:text-foreground">
            <Link href="/studio">
              <Lock className="size-3.5" />
              工作台
            </Link>
          </Button>
        }
      />

      <main className="mx-auto flex w-full max-w-[1600px] flex-1 flex-col gap-8 px-4 py-6 sm:px-6 sm:py-8">
        {albums.length > 0 && (
          <section className="flex flex-col gap-3">
            <div className="flex items-baseline justify-between gap-4">
              <h1 className="text-sm font-medium tracking-tight text-foreground">精选相册</h1>
              <span className="text-xs tabular-nums text-muted-foreground">{albums.length} 个相册</span>
            </div>
            <ScrollArea className="w-full pb-2">
              <div className="flex gap-3">
                {albums.map((album) => (
                  <Link
                    key={album.id}
                    href={`/albums/${encodeURIComponent(album.slug)}`}
                    className="group flex w-56 shrink-0 flex-col overflow-hidden rounded-lg border bg-card transition-colors hover:border-ring"
                  >
                    <div className="relative aspect-[3/2] w-full overflow-hidden bg-background">
                      {album.cover_thumb_url ? (
                        // eslint-disable-next-line @next/next/no-img-element
                        <img
                          src={album.cover_thumb_url}
                          alt={album.title}
                          loading="lazy"
                          className="size-full object-cover transition-transform duration-300 group-hover:scale-[1.02]"
                        />
                      ) : (
                        <div className="flex size-full items-center justify-center text-xs text-muted-foreground">
                          暂无封面
                        </div>
                      )}
                    </div>
                    <div className="flex flex-col gap-1 p-3">
                      <div className="truncate text-sm font-medium text-foreground">{album.title}</div>
                      <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                        <span className="tabular-nums">{album.asset_count} 项</span>
                        <span>{album.allow_original ? "允许原片" : "压缩预览"}</span>
                      </div>
                    </div>
                  </Link>
                ))}
              </div>
            </ScrollArea>
          </section>
        )}

        <section className="flex flex-col gap-4">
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
            <Badge variant="outline" className="tabular-nums text-muted-foreground">
              共 {total} 项公开作品
            </Badge>
          </div>

          {error && <Alert>{error}</Alert>}

          {loading ? (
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
              emptyText="当前分类暂无公开作品。"
            />
          )}

          {totalPages > 1 && (
            <div className="flex items-center justify-center gap-3 pt-4">
              <Button
                variant="outline"
                size="sm"
                disabled={page <= 1 || loading}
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
                disabled={page >= totalPages || loading}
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
        </section>
      </main>

      <DarkroomLightbox
        items={lightboxItems}
        openIndex={openIndex}
        onClose={() => setOpenIndex(null)}
      />
    </div>
  );
}
