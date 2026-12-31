"use client";

import * as React from "react";
import { RowsPhotoAlbum } from "react-photo-album";
import type { RenderImageContext, RenderWrapperContext } from "react-photo-album";
import "react-photo-album/rows.css";
import { Play, Volume2, VolumeX } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { cn } from "@/lib/utils";
import { decodeThumbHashToDataURL, formatDuration } from "@/lib/format";
import type { MediaType, ReplicaStatus } from "@/lib/api/types";

export type ReplicaHealth = ReplicaStatus | "OFFLINE";

export interface WallItem {
  id: string;
  mediaType: MediaType;
  width: number;
  height: number;
  thumbUrl: string;
  thumbhash: string;
  liveVideoUrl?: string | null;
  durationMs?: number | null;
  title: string;
  health?: ReplicaHealth | null;
}

interface WallPhoto {
  src: string;
  width: number;
  height: number;
  key: string;
  alt: string;
  item: WallItem;
}

export interface PhotoWallProps {
  items: WallItem[];
  onOpen: (index: number) => void;
  targetRowHeight?: number;
  selectable?: boolean;
  selectedIds?: ReadonlySet<string>;
  onToggleSelect?: (id: string, additive: boolean) => void;
  showHealth?: boolean;
  emptyText?: string;
}

export function ConcentricIcon({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" className={className} aria-hidden="true">
      <circle cx="12" cy="12" r="9.5" strokeDasharray="2 2.4" />
      <circle cx="12" cy="12" r="5.5" />
      <circle cx="12" cy="12" r="1.8" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function healthDotClass(health: ReplicaHealth | null | undefined): string {
  switch (health) {
    case "HEALTHY":
      return "bg-emerald-500";
    case "SYNCING":
      return "bg-amber-500";
    case null:
    case undefined:
      return "bg-muted-foreground";
    default:
      return "bg-rose-500";
  }
}

interface TileProps {
  wrapperProps: React.ComponentPropsWithoutRef<"div">;
  item: WallItem;
  index: number;
  onOpen: (index: number) => void;
  selectable?: boolean;
  selected?: boolean;
  onToggleSelect?: (id: string, additive: boolean) => void;
  showHealth?: boolean;
}

const Tile = React.memo(function Tile({
  wrapperProps,
  item,
  index,
  onOpen,
  selectable,
  selected,
  onToggleSelect,
  showHealth,
}: TileProps) {
  const [playing, setPlaying] = React.useState(false);
  const [muted, setMuted] = React.useState(true);
  const pressTimer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const isLive = item.mediaType === "LIVE_PHOTO" && !!item.liveVideoUrl;
  const { children, ...rest } = wrapperProps;

  const clearPress = () => {
    if (pressTimer.current) {
      clearTimeout(pressTimer.current);
      pressTimer.current = null;
    }
  };

  return (
    <div
      {...rest}
      className={cn(
        rest.className,
        "group relative overflow-hidden rounded-md bg-card",
      )}
      onMouseEnter={isLive ? () => setPlaying(true) : undefined}
      onMouseLeave={isLive ? () => setPlaying(false) : undefined}
      onTouchStart={
        isLive
          ? () => {
              clearPress();
              pressTimer.current = setTimeout(() => setPlaying(true), 380);
            }
          : undefined
      }
      onTouchEnd={
        isLive
          ? () => {
              clearPress();
              setPlaying(false);
            }
          : undefined
      }
      onTouchCancel={isLive ? clearPress : undefined}
    >
      <button
        type="button"
        aria-label={item.title}
        onClick={() => onOpen(index)}
        className="block size-full cursor-pointer rounded-md outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
      >
        {children}
      </button>
      {isLive && playing && (
        <video
          src={item.liveVideoUrl ?? undefined}
          autoPlay
          loop
          muted={muted}
          playsInline
          preload="auto"
          className="pointer-events-none absolute inset-0 size-full rounded-[inherit] object-contain"
        />
      )}
      {item.mediaType === "LIVE_PHOTO" && (
        <button
          type="button"
          aria-label={playing ? "停止实况播放" : "播放实况"}
          onClick={(e) => {
            e.stopPropagation();
            setPlaying((p) => !p);
          }}
          className="absolute left-2 top-2 inline-flex items-center gap-1 rounded-full bg-black/60 px-2 py-0.5 text-[10px] font-medium tracking-wide text-white outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <ConcentricIcon className="size-3" />
          LIVE
        </button>
      )}
      {isLive && playing && (
        <button
          type="button"
          aria-label={muted ? "取消静音" : "静音"}
          onClick={(e) => {
            e.stopPropagation();
            setMuted((m) => !m);
          }}
          className="absolute right-2 top-2 inline-flex size-6 items-center justify-center rounded-full bg-black/60 text-white outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {muted ? <VolumeX className="size-3.5" /> : <Volume2 className="size-3.5" />}
        </button>
      )}
      {item.mediaType === "VIDEO" && (
        <>
          <span className="pointer-events-none absolute inset-0 flex items-center justify-center">
            <span className="flex size-9 items-center justify-center rounded-full bg-black/60 text-white">
              <Play className="ml-0.5 size-4" />
            </span>
          </span>
          <span className="pointer-events-none absolute bottom-2 right-2 rounded-md bg-black/60 px-1.5 py-0.5 text-[11px] tabular-nums text-white">
            {formatDuration(item.durationMs)}
          </span>
        </>
      )}
      {selectable && (
        <span
          className={cn(
            "absolute left-2 top-2 z-10 flex items-center justify-center rounded-sm bg-black/60 p-1",
            item.mediaType === "LIVE_PHOTO" && "top-9",
            !selected && "opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100",
          )}
          onClick={(e) => {
            e.stopPropagation();
            onToggleSelect?.(item.id, e.shiftKey);
          }}
        >
          <Checkbox
            checked={!!selected}
            aria-label="选择资源"
            tabIndex={0}
            className="border-white/70"
            onKeyDown={(e) => {
              if (e.key === " " || e.key === "Enter") {
                e.preventDefault();
                e.stopPropagation();
                onToggleSelect?.(item.id, e.shiftKey);
              }
            }}
          />
        </span>
      )}
      {selected && <span className="pointer-events-none absolute inset-0 rounded-[inherit] ring-2 ring-inset ring-primary" />}
      {showHealth && (
        <span
          title={item.health ?? "UNKNOWN"}
          className={cn("pointer-events-none absolute bottom-2 left-2 size-2 rounded-full", healthDotClass(item.health))}
        />
      )}
    </div>
  );
});

export function PhotoWall({
  items,
  onOpen,
  targetRowHeight = 240,
  selectable,
  selectedIds,
  onToggleSelect,
  showHealth,
  emptyText = "没有可显示的内容",
}: PhotoWallProps) {
  const photos = React.useMemo<WallPhoto[]>(
    () =>
      items.map((item) => ({
        src: item.thumbUrl,
        width: Math.max(item.width, 1),
        height: Math.max(item.height, 1),
        key: item.id,
        alt: item.title,
        item,
      })),
    [items],
  );

  if (items.length === 0) {
    return <div className="py-16 text-center text-sm text-muted-foreground">{emptyText}</div>;
  }

  return (
    <RowsPhotoAlbum
      photos={photos}
      spacing={6}
      padding={0}
      targetRowHeight={targetRowHeight}
      render={{
        image: (props, context: RenderImageContext<WallPhoto>) => {
          const bg = decodeThumbHashToDataURL(context.photo.item.thumbhash);
          // eslint-disable-next-line @next/next/no-img-element
          return (
            <img
              {...props}
              alt={props.alt ?? ""}
              loading="lazy"
              draggable={false}
              onLoad={(e) => {
                props.onLoad?.(e);
                e.currentTarget.style.backgroundImage = "";
              }}
              className={cn(props.className, "rounded-md")}
              style={{
                ...props.style,
                backgroundImage: bg ? `url(${bg})` : undefined,
                backgroundSize: "100% 100%",
              }}
            />
          );
        },
        wrapper: (props, context: RenderWrapperContext<WallPhoto>) => (
          <Tile
            wrapperProps={props}
            item={context.photo.item}
            index={context.index}
            onOpen={onOpen}
            selectable={selectable}
            selected={selectedIds?.has(context.photo.item.id)}
            onToggleSelect={onToggleSelect}
            showHealth={showHealth}
          />
        ),
      }}
    />
  );
}
