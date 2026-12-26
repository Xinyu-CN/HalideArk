"use client";

import * as React from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { Lock } from "lucide-react";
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
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { TopNav } from "@/components/media/top-nav";
import { PhotoWall } from "@/components/media/photo-wall";
import { DarkroomLightbox } from "@/components/media/darkroom-lightbox";
import { api, ApiError } from "@/lib/api/client";
import type { Album, PublicAsset } from "@/lib/api/types";
import { publicAssetToLightboxItem, publicAssetToWallItem } from "@/lib/media-items";

export default function PublicAlbumPage() {
  const params = useParams<{ slug: string }>();
  const slug = typeof params.slug === "string" ? params.slug : "";
  const [album, setAlbum] = React.useState<Album | null>(null);
  const [assets, setAssets] = React.useState<PublicAsset[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  const [openIndex, setOpenIndex] = React.useState<number | null>(null);

  React.useEffect(() => {
    if (!slug) return;
    let cancelled = false;
    setLoading(true);
    setError(null);
    api
      .getPublicAlbum(slug)
      .then((data) => {
        if (cancelled) return;
        setAlbum(data.album);
        setAssets(data.assets);
      })
      .catch((err) => {
        if (cancelled) return;
        setError(
          err instanceof ApiError && err.status === 404
            ? "相册不存在或未公开。"
            : err instanceof ApiError
              ? err.message
              : "相册加载失败。",
        );
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [slug]);

  const wallItems = React.useMemo(() => assets.map(publicAssetToWallItem), [assets]);
  const lightboxItems = React.useMemo(() => assets.map(publicAssetToLightboxItem), [assets]);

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

      <main className="mx-auto flex w-full max-w-[1600px] flex-1 flex-col gap-6 px-4 py-6 sm:px-6 sm:py-8">
        <Breadcrumb>
          <BreadcrumbList>
            <BreadcrumbItem>
              <BreadcrumbLink asChild>
                <Link href="/">公开画廊</Link>
              </BreadcrumbLink>
            </BreadcrumbItem>
            <BreadcrumbSeparator />
            <BreadcrumbItem>
              <BreadcrumbPage>{album?.title ?? slug}</BreadcrumbPage>
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>

        {loading ? (
          <div className="flex flex-col gap-4">
            <Skeleton className="h-8 w-64" />
            <Skeleton className="h-4 w-96" />
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
              {Array.from({ length: 8 }).map((_, idx) => (
                <Skeleton key={idx} className="aspect-[4/3] w-full rounded-md" />
              ))}
            </div>
          </div>
        ) : error ? (
          <Alert>{error}</Alert>
        ) : album ? (
          <>
            <header className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center gap-3">
                <h1 className="text-2xl font-semibold tracking-tight">{album.title}</h1>
                <Badge variant="outline">
                  {album.allow_original ? "允许原片" : "压缩预览"}
                </Badge>
                {album.enable_visible_watermark && <Badge variant="outline">水印保护</Badge>}
                <Badge variant="secondary" className="tabular-nums">
                  {assets.length} 项
                </Badge>
              </div>
              {album.description && (
                <p className="max-w-2xl text-sm text-muted-foreground">{album.description}</p>
              )}
            </header>
            <Separator />
            <PhotoWall
              items={wallItems}
              onOpen={setOpenIndex}
              targetRowHeight={260}
              emptyText="此相册暂无内容。"
            />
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
