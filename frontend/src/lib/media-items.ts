import { urls } from "@/lib/api/client";
import type { Asset, PublicAsset, ReplicaStatus } from "@/lib/api/types";
import type { LightboxItem } from "@/components/media/darkroom-lightbox";
import type { ReplicaHealth, WallItem } from "@/components/media/photo-wall";


function titleOf(title: string | undefined, filename: string): string {
  return title && title.trim() ? title : filename;
}

export function publicAssetToWallItem(asset: PublicAsset): WallItem {
  return {
    id: asset.id,
    mediaType: asset.media_type,
    width: asset.width,
    height: asset.height,
    thumbUrl: asset.thumb_url,
    thumbhash: asset.thumbhash,
    liveVideoUrl: asset.live_video_url,
    durationMs: asset.duration_ms,
    title: titleOf(asset.title, asset.original_filename),
  };
}

export function publicAssetToLightboxItem(asset: PublicAsset): LightboxItem {
  return {
    id: asset.id,
    mediaType: asset.media_type,
    width: asset.width,
    height: asset.height,
    title: titleOf(asset.title, asset.original_filename),
    thumbUrl: asset.thumb_url,
    imageUrl: asset.media_url,
    videoUrl: asset.media_type === "VIDEO" ? asset.media_url : null,
    liveVideoUrl: asset.live_video_url,
    posterUrl: asset.media_type === "VIDEO" ? asset.thumb_url : null,
    downloadUrl: asset.allow_download ? asset.download_url : null,
    meta: {
      fileSize: asset.file_size,
      cameraMake: asset.camera_make,
      cameraModel: asset.camera_model,
      lensModel: asset.lens_model,
      focalLengthMm: asset.focal_length_mm,
      aperture: asset.aperture,
      shutterSpeed: asset.shutter_speed,
      iso: asset.iso,
      durationMs: asset.duration_ms,
      videoCodec: asset.video_codec,
      fps: asset.fps,
    },
  };
}

const SEVERITY: Record<ReplicaStatus, number> = {
  HEALTHY: 0,
  SYNCING: 1,
  MISSING: 2,
  SIZE_MISMATCH: 2,
  HASH_CORRUPTED: 3,
  FAILED: 3,
};

export function assetHealth(asset: Asset): ReplicaHealth | null {
  if (!asset.replicas || asset.replicas.length === 0) return null;
  let worst: ReplicaStatus = "HEALTHY";
  for (const replica of asset.replicas) {
    if (SEVERITY[replica.status] > SEVERITY[worst]) worst = replica.status;
  }
  return worst;
}

export function assetToWallItem(asset: Asset): WallItem {
  return {
    id: asset.id,
    mediaType: asset.media_type,
    width: asset.width,
    height: asset.height,
    thumbUrl: urls.assetThumb(asset.id),
    thumbhash: asset.thumbhash,
    liveVideoUrl:
      asset.media_type === "LIVE_PHOTO"
        ? urls.assetMedia(asset.id, { variant: "original", component: "LIVE_VIDEO" })
        : null,
    durationMs: asset.duration_ms,
    title: titleOf(asset.title, asset.original_filename),
    health: assetHealth(asset),
  };
}

export function assetToLightboxItem(asset: Asset, original: boolean): LightboxItem {
  const isVideo = asset.media_type === "VIDEO";
  return {
    id: asset.id,
    mediaType: asset.media_type,
    width: asset.width,
    height: asset.height,
    title: titleOf(asset.title, asset.original_filename),
    thumbUrl: urls.assetThumb(asset.id),
    imageUrl: urls.assetMedia(asset.id, { variant: original ? "original" : "preview" }),
    videoUrl: isVideo ? urls.assetMedia(asset.id, { variant: "original" }) : null,
    liveVideoUrl:
      asset.media_type === "LIVE_PHOTO"
        ? urls.assetMedia(asset.id, { variant: "original", component: "LIVE_VIDEO" })
        : null,
    posterUrl: isVideo ? urls.assetMedia(asset.id, { variant: "poster" }) : null,
    downloadUrl: urls.assetMedia(asset.id, { variant: "original", download: true }),
    meta: {
      fileSize: asset.file_size,
      cameraMake: asset.camera_make,
      cameraModel: asset.camera_model,
      lensModel: asset.lens_model,
      focalLengthMm: asset.focal_length_mm,
      aperture: asset.aperture,
      shutterSpeed: asset.shutter_speed,
      iso: asset.iso,
      durationMs: asset.duration_ms,
      videoCodec: asset.video_codec,
      fps: asset.fps,
    },
  };
}
