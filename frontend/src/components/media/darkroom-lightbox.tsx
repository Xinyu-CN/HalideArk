"use client";

import * as React from "react";
import PhotoSwipe from "photoswipe";
import "photoswipe/style.css";
import { Download, Volume2, VolumeX } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Label } from "@/components/ui/label";
import { ConcentricIcon } from "./photo-wall";
import { formatBytes, formatCameraSpecs, formatDuration, formatExposure, mediaTypeLabel } from "@/lib/format";
import type { MediaType } from "@/lib/api/types";

export interface LightboxMeta {
  fileSize?: number | null;
  cameraMake?: string | null;
  cameraModel?: string | null;
  lensModel?: string | null;
  focalLengthMm?: number | null;
  aperture?: number | null;
  shutterSpeed?: string | null;
  iso?: number | null;
  durationMs?: number | null;
  videoCodec?: string | null;
  fps?: number | null;
}

export interface LightboxItem {
  id: string;
  mediaType: MediaType;
  width: number;
  height: number;
  title: string;
  thumbUrl: string;
  /** Still image URL for PHOTO and LIVE_PHOTO. */
  imageUrl: string;
  /** Video stream URL for VIDEO. */
  videoUrl?: string | null;
  /** Paired motion clip URL for LIVE_PHOTO. */
  liveVideoUrl?: string | null;
  /** Poster still for VIDEO. */
  posterUrl?: string | null;
  downloadUrl?: string | null;
  meta: LightboxMeta;
}

export interface VariantToggle {
  original: boolean;
  onChange: (original: boolean) => void;
}

export interface DarkroomLightboxProps {
  items: LightboxItem[];
  /** Index of the open slide, or null when closed. */
  openIndex: number | null;
  onClose: () => void;
  variantToggle?: VariantToggle;
}

function escapeAttr(value: string): string {
  return value.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

interface SlideData {
  src?: string;
  msrc?: string;
  w: number;
  h: number;
  type?: string;
  html?: string;
}

function toSlide(item: LightboxItem): SlideData {
  const w = Math.max(item.width, 1);
  const h = Math.max(item.height, 1);
  if (item.mediaType === "VIDEO") {
    const poster = item.posterUrl ? ` poster="${escapeAttr(item.posterUrl)}"` : "";
    return {
      w,
      h,
      type: "video",
      html: `<div class="lv-video-slide"><video controls playsinline preload="metadata"${poster} src="${escapeAttr(
        item.videoUrl ?? "",
      )}"></video></div>`,
    };
  }
  return { src: item.imageUrl, msrc: item.thumbUrl, w, h };
}

export function DarkroomLightbox({ items, openIndex, onClose, variantToggle }: DarkroomLightboxProps) {
  const [current, setCurrent] = React.useState(0);
  const [livePlaying, setLivePlaying] = React.useState(false);
  const [liveMuted, setLiveMuted] = React.useState(true);
  const pswpRef = React.useRef<PhotoSwipe | null>(null);
  const currentRef = React.useRef(0);
  const closeRef = React.useRef(onClose);
  closeRef.current = onClose;
  const itemsRef = React.useRef(items);
  itemsRef.current = items;
  const isOpen = openIndex !== null;
  const startRef = React.useRef(0);
  if (openIndex !== null) startRef.current = openIndex;

  // Effect 1: create/destroy PhotoSwipe only when open state or item count/order changes.
  const slideIDsKey = React.useMemo(() => items.map((i) => i.id).join(","), [items]);

  React.useEffect(() => {
    if (!isOpen || itemsRef.current.length === 0) {
      return;
    }
    const list = itemsRef.current;
    const startAt = Math.min(Math.max(startRef.current, 0), list.length - 1);
    currentRef.current = startAt;
    setCurrent(startAt);
    setLivePlaying(false);

    const pswp = new PhotoSwipe({
      dataSource: list.map(toSlide),
      index: startAt,
      bgOpacity: 1,
      counter: false,
      maxZoomLevel: 4,
      secondaryZoomLevel: 2,
      wheelToZoom: true,
      showHideAnimationType: "none",
      preloaderDelay: 0,
      closeTitle: "关闭",
      zoomTitle: "缩放",
      arrowPrevTitle: "上一张",
      arrowNextTitle: "下一张",
      errorMsg: "资源无法加载",
      paddingFn: () => ({ top: 48, bottom: 72, left: 0, right: 0 }),
    });
    pswpRef.current = pswp;
    let destroyedByEffect = false;

    const unloadVideos = () => {
      pswp.element?.querySelectorAll("video").forEach((v) => {
        v.pause();
        v.removeAttribute("src");
        v.load();
      });
    };

    pswp.on("change", () => {
      currentRef.current = pswp.currIndex;
      setCurrent(pswp.currIndex);
      setLivePlaying(false);
      pswp.element?.querySelectorAll("video").forEach((v) => v.pause());
    });
    pswp.on("destroy", () => {
      unloadVideos();
      pswpRef.current = null;
      if (!destroyedByEffect) closeRef.current();
    });
    pswp.init();

    return () => {
      destroyedByEffect = true;
      unloadVideos();
      if (pswpRef.current === pswp) pswp.destroy();
    };
  }, [isOpen, slideIDsKey]);

  // Effect 2: swap image src in place when toggling 2K preview <-> original without destroying zoom/pan.
  React.useEffect(() => {
    const pswp = pswpRef.current;
    if (!isOpen || !pswp) return;
    const slides = items.map(toSlide);
    pswp.options.dataSource = slides;
    const curr = pswp.currSlide;
    const nextItem = items[pswp.currIndex];
    if (curr && nextItem && nextItem.mediaType !== "VIDEO") {
      curr.data.src = nextItem.imageUrl;
      const imgEl = curr.content?.element as HTMLImageElement | undefined;
      if (imgEl && imgEl.src !== nextItem.imageUrl) {
        const loader = new Image();
        loader.onload = () => {
          if (pswpRef.current === pswp && pswp.currSlide === curr && imgEl.isConnected) {
            imgEl.src = nextItem.imageUrl;
          }
        };
        loader.src = nextItem.imageUrl;
      }
    }
  }, [isOpen, items]);

  const item = isOpen ? items[current] : undefined;

  const startLive = () => {
    const slide = pswpRef.current?.currSlide;
    if (slide) slide.zoomTo(slide.zoomLevels.initial, { x: slide.bounds.center.x, y: slide.bounds.center.y }, 0);
    setLivePlaying(true);
  };

  if (!isOpen || !item) return null;

  const meta = item.meta;
  const exposure = formatExposure({
    focal_length_mm: meta.focalLengthMm,
    aperture: meta.aperture,
    shutter_speed: meta.shutterSpeed,
    iso: meta.iso,
  });
  const camera = formatCameraSpecs({
    camera_make: meta.cameraMake,
    camera_model: meta.cameraModel,
    lens_model: meta.lensModel,
  });
  const isLive = item.mediaType === "LIVE_PHOTO" && !!item.liveVideoUrl;

  const metaParts: string[] = [`${item.width} x ${item.height}`];
  if (meta.fileSize) metaParts.push(formatBytes(meta.fileSize));
  if (item.mediaType === "VIDEO") {
    if (meta.videoCodec) metaParts.push(meta.videoCodec.toUpperCase());
    if (meta.fps) metaParts.push(`${Math.round(meta.fps * 100) / 100} fps`);
    if (meta.durationMs) metaParts.push(formatDuration(meta.durationMs));
  }

  return (
    <div className="pointer-events-none fixed inset-0 z-[100001] text-white">
      {isLive && livePlaying && (
        <video
          key={item.id}
          src={item.liveVideoUrl ?? undefined}
          autoPlay
          playsInline
          muted={liveMuted}
          preload="auto"
          onEnded={() => setLivePlaying(false)}
          className="pointer-events-none absolute left-0 top-12 h-[calc(100%-7.5rem)] w-full bg-[#09090b] object-contain"
        />
      )}

      <div className="pointer-events-auto absolute left-3 top-2 flex items-center gap-2">
        {isLive && (
          <>
            <button
              type="button"
              aria-pressed={livePlaying}
              aria-label="播放实况"
              onMouseDown={startLive}
              onMouseUp={() => setLivePlaying(false)}
              onMouseLeave={() => setLivePlaying(false)}
              onTouchStart={startLive}
              onTouchEnd={() => setLivePlaying(false)}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  if (livePlaying) setLivePlaying(false);
                  else startLive();
                }
              }}
              className="inline-flex h-8 items-center gap-1.5 rounded-full border border-white/20 bg-black/70 px-3 text-xs font-medium tracking-wide outline-none focus-visible:ring-2 focus-visible:ring-white/60"
            >
              <ConcentricIcon className="size-4" />
              LIVE
            </button>
            <button
              type="button"
              aria-label={liveMuted ? "取消静音" : "静音"}
              onClick={() => setLiveMuted((m) => !m)}
              className="inline-flex size-8 items-center justify-center rounded-full border border-white/20 bg-black/70 outline-none focus-visible:ring-2 focus-visible:ring-white/60"
            >
              {liveMuted ? <VolumeX className="size-4" /> : <Volume2 className="size-4" />}
            </button>
          </>
        )}
        {variantToggle && (
          <div className="flex h-8 items-center gap-2 rounded-full border border-white/20 bg-black/70 px-3">
            <Label htmlFor="lv-variant" className="text-xs font-normal text-white/80">
              2K 预览
            </Label>
            <Switch
              id="lv-variant"
              checked={variantToggle.original}
              onCheckedChange={variantToggle.onChange}
              aria-label="2K 预览与原片直看切换"
            />
            <Label htmlFor="lv-variant" className="text-xs font-normal text-white/80">
              原片直看
            </Label>
          </div>
        )}
      </div>

      <div className="pointer-events-auto absolute inset-x-0 bottom-0 flex min-h-[72px] flex-wrap items-center gap-x-6 gap-y-1 border-t border-[#27272a] bg-[#0c0c0e] px-4 py-3 text-xs">
        <div className="min-w-0 flex-1">
          <div className="truncate text-sm font-medium text-white">{item.title}</div>
          <div className="mt-0.5 flex flex-wrap gap-x-4 gap-y-0.5 text-[#a1a1aa]">
            <span>{mediaTypeLabel(item.mediaType)}</span>
            <span className="tabular-nums">{metaParts.join("  ")}</span>
            {camera && <span>{camera}</span>}
            {exposure && <span className="tabular-nums">{exposure}</span>}
          </div>
        </div>
        <div className="shrink-0 text-[#a1a1aa] tabular-nums">
          {current + 1} / {items.length}
        </div>
        {item.downloadUrl && (
          <Button asChild variant="outline" size="sm" className="border-[#27272a] bg-transparent text-white hover:bg-[#27272a] hover:text-white">
            <a href={item.downloadUrl} download>
              <Download />
              下载
            </a>
          </Button>
        )}
      </div>
    </div>
  );
}
