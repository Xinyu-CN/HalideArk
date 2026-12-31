import { thumbHashToDataURL } from "thumbhash";
import type { MediaType } from "./api/types";

export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || !Number.isFinite(bytes)) return "-";
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KB", "MB", "GB", "TB", "PB"];
  let value = bytes / 1024;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[unit]}`;
}

export function formatDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return "00:00";
  const total = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
}

export interface ExposureInput {
  focal_length_mm?: number | null;
  aperture?: number | null;
  shutter_speed?: string | null;
  iso?: number | null;
}

export function formatExposure(input: ExposureInput): string {
  const parts: string[] = [];
  if (input.focal_length_mm) parts.push(`${Math.round(input.focal_length_mm * 10) / 10} mm`);
  if (input.aperture) parts.push(`f/${Math.round(input.aperture * 10) / 10}`);
  if (input.shutter_speed) {
    const s = input.shutter_speed.trim();
    parts.push(s.endsWith("s") ? s : `${s} s`);
  }
  if (input.iso) parts.push(`ISO ${input.iso}`);
  return parts.join("  ");
}

export interface CameraInput {
  camera_make?: string | null;
  camera_model?: string | null;
  lens_model?: string | null;
}

export function formatCameraSpecs(input: CameraInput): string {
  const make = input.camera_make?.trim() ?? "";
  const model = input.camera_model?.trim() ?? "";
  const body = model.toLowerCase().startsWith(make.toLowerCase()) ? model : `${make} ${model}`.trim();
  return [body, input.lens_model?.trim()].filter(Boolean).join("  ");
}

export function formatDateTime(value: string | null | undefined): string {
  if (!value) return "-";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "-";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(
    date.getHours(),
  )}:${pad(date.getMinutes())}`;
}

export function formatDate(value: string | null | undefined): string {
  const text = formatDateTime(value);
  return text === "-" ? text : text.slice(0, 10);
}

export function formatPercent(ratio: number): string {
  return `${(ratio * 100).toFixed(1)}%`;
}

export function mediaTypeLabel(type: MediaType): string {
  switch (type) {
    case "PHOTO":
      return "照片";
    case "LIVE_PHOTO":
      return "实况";
    case "VIDEO":
      return "视频";
  }
}

const MAX_THUMBHASH_CACHE = 1000;
const hashCache = new Map<string, string>();

export function decodeThumbHashToDataURL(thumbhash: string | null | undefined): string | undefined {
  if (!thumbhash) return undefined;
  const cached = hashCache.get(thumbhash);
  if (cached) {
    hashCache.delete(thumbhash);
    hashCache.set(thumbhash, cached);
    return cached;
  }
  try {
    const normalized = thumbhash.replace(/-/g, "+").replace(/_/g, "/");
    const binary = atob(normalized);
    const bytes = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
    const url = thumbHashToDataURL(bytes);
    if (hashCache.size >= MAX_THUMBHASH_CACHE) {
      const oldest = hashCache.keys().next().value;
      if (oldest !== undefined) hashCache.delete(oldest);
    }
    hashCache.set(thumbhash, url);
    return url;
  } catch {
    return undefined;
  }
}
