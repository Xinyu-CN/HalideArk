import type {
  AdminUser,
  Album,
  AlbumInput,
  Asset,
  AssetListParams,
  AssetReplica,
  AuthTokenResponse,
  BatchTagsRequest,
  BatchUpdateRequest,
  ComponentType,
  FolderNode,
  HealRequest,
  HealthResponse,
  LoginRequest,
  MediaType,
  Paginated,
  PrecheckRequest,
  PrecheckResponse,
  PublicAsset,
  PublicShareInfo,
  ReplicaStatus,
  ScrubJob,
  ScrubTriggerRequest,
  ShareAccessLog,
  ShareLink,
  ShareLinkInput,
  ShareLinkPatch,
  ShareSubfolder,
  StorageEndpoint,
  StorageEndpointInput,
  StoragePolicy,
  StoragePolicyInput,
  StorageScanJob,
  StorageScanRequest,
  StorageTestResult,
  AgentNode,
  AgentToken,
  AgentTokenIssued,
  Tag,
  UploadBatchRequest,
  UploadBatchResponse,
  UploadPartResponse,
  UploadSessionInitRequest,
  UploadSessionResponse,
  SignedMediaURLResponse,
  WatermarkTraceResponse,
} from "./types";

export const API_BASE = "/api/v1";
export const AUTH_UNAUTHORIZED_EVENT = "halideark:unauthorized";

export class ApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

type Query = Record<string, string | number | boolean | null | undefined>;

function buildQuery(query?: Query): string {
  if (!query) return "";
  const usp = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === "") continue;
    usp.set(key, String(value));
  }
  const text = usp.toString();
  return text ? `?${text}` : "";
}

let refreshInFlight: Promise<boolean> | null = null;
let lastRefreshSucceededAt = 0;
const AUTH_CHANNEL_NAME = "halideark_auth_sync";

function notifyAuthBroadcast(type: "refreshed" | "unauthorized", at = Date.now()): void {
  if (typeof window === "undefined") return;
  if (type === "unauthorized") {
    window.dispatchEvent(new CustomEvent(AUTH_UNAUTHORIZED_EVENT));
  }
  if (typeof BroadcastChannel !== "undefined") {
    try {
      const ch = new BroadcastChannel(AUTH_CHANNEL_NAME);
      ch.postMessage({ type, at });
      ch.close();
    } catch {
      // ignore BroadcastChannel failures in restricted contexts
    }
  }
}

if (typeof window !== "undefined" && typeof BroadcastChannel !== "undefined") {
  try {
    const listener = new BroadcastChannel(AUTH_CHANNEL_NAME);
    listener.onmessage = (ev: MessageEvent<{ type?: string; at?: number }>) => {
      if (ev.data?.type === "refreshed" && typeof ev.data.at === "number") {
        lastRefreshSucceededAt = Math.max(lastRefreshSucceededAt, ev.data.at);
      } else if (ev.data?.type === "unauthorized") {
        window.dispatchEvent(new CustomEvent(AUTH_UNAUTHORIZED_EVENT));
      }
    };
  } catch {
    // ignore
  }
}

async function runSingleRefresh(triggerStartedAt: number): Promise<boolean> {
  // If another tab or concurrent caller already refreshed after our request started, reuse new cookies.
  if (lastRefreshSucceededAt > triggerStartedAt || Date.now() - lastRefreshSucceededAt < 2500) {
    return true;
  }
  try {
    const res = await fetch(`${API_BASE}/auth/refresh`, {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: "{}",
    });
    if (res.ok) {
      lastRefreshSucceededAt = Date.now();
      notifyAuthBroadcast("refreshed", lastRefreshSucceededAt);
      return true;
    }
    if (res.status === 401 || res.status === 403) {
      // Double-check if a sibling tab rotated the cookie milliseconds before us.
      const check = await fetch(`${API_BASE}/auth/me`, { credentials: "include" }).catch(() => null);
      if (check && check.ok) {
        lastRefreshSucceededAt = Date.now();
        return true;
      }
      notifyAuthBroadcast("unauthorized");
    }
    return false;
  } catch {
    return false;
  }
}

async function attemptRefresh(triggerStartedAt = 0): Promise<boolean> {
  if (lastRefreshSucceededAt > triggerStartedAt && triggerStartedAt > 0) {
    return true;
  }
  if (!refreshInFlight) {
    const executeLocked = async (): Promise<boolean> => {
      if (typeof navigator !== "undefined" && navigator.locks?.request) {
        return navigator.locks.request("halideark_token_refresh", () =>
          runSingleRefresh(triggerStartedAt),
        );
      }
      return runSingleRefresh(triggerStartedAt);
    };
    refreshInFlight = executeLocked().finally(() => {
      refreshInFlight = null;
    });
  }
  return refreshInFlight;
}

export function isAbortError(err: unknown): boolean {
  return (
    (err instanceof DOMException && err.name === "AbortError") ||
    (err instanceof Error && err.name === "AbortError")
  );
}

export async function ensureFreshSession(minAgeMs = 0): Promise<boolean> {
  if (minAgeMs > 0 && Date.now() - lastRefreshSucceededAt < minAgeMs) {
    return true;
  }
  return attemptRefresh(Date.now());
}

async function toError(res: Response): Promise<ApiError> {
  let code = "http_error";
  let message = `HTTP ${res.status}`;
  try {
    const body = (await res.json()) as { error?: string; message?: string };
    if (body.error) code = body.error;
    if (body.message) message = body.message;
  } catch {
    // body is not JSON
  }
  return new ApiError(res.status, code, message);
}

interface RequestOptions {
  method?: string;
  query?: Query;
  json?: unknown;
  form?: FormData;
  skipRefresh?: boolean;
  signal?: AbortSignal;
}

async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = {};
  let body: BodyInit | undefined;
  if (opts.json !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(opts.json);
  } else if (opts.form) {
    body = opts.form;
  }
  const url = `${API_BASE}${path}${buildQuery(opts.query)}`;
  const startedAt = Date.now();
  const send = () =>
    fetch(url, {
      method: opts.method ?? "GET",
      credentials: "include",
      headers,
      body,
      signal: opts.signal,
    });
  let res = await send();
  if (res.status === 401 && !opts.skipRefresh && !path.startsWith("/auth/")) {
    if (await attemptRefresh(startedAt)) {
      res = await send();
    }
  }
  if (!res.ok) throw await toError(res);
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

export interface UploadFileInput {
  file: File;
  motionFile?: File;
  relPath?: string;
  batchId?: string;
  uploadSource?: string;
  flattenCameraDirs?: boolean;
  policyId?: string;
  endpointIds?: string[];
  livePhotoPairKey?: string;
  liveContentId?: string;
  tags?: string[];
  isPublic?: boolean;
  signal?: AbortSignal;
}

function parseXhrError(xhr: XMLHttpRequest): ApiError {
  let code = "http_error";
  let message = `HTTP ${xhr.status}`;
  try {
    const parsed = JSON.parse(xhr.responseText) as { error?: string; message?: string };
    if (parsed.error) code = parsed.error;
    if (parsed.message) message = parsed.message;
  } catch {
    // ignore
  }
  return new ApiError(xhr.status, code, message);
}

function xhrUpload(
  input: UploadFileInput,
  onProgress: (loaded: number, total: number) => void,
): Promise<Asset> {
  return new Promise<Asset>((resolve, reject) => {
    if (input.signal?.aborted) {
      reject(new DOMException("Upload aborted", "AbortError"));
      return;
    }
    const form = new FormData();
    form.append("file", input.file, input.file.name);
    if (input.motionFile) form.append("motion_file", input.motionFile, input.motionFile.name);
    if (input.relPath) form.append("rel_path", input.relPath);
    if (input.batchId) form.append("batch_id", input.batchId);
    if (input.uploadSource) form.append("upload_source", input.uploadSource);
    if (input.flattenCameraDirs !== undefined)
      form.append("flatten_camera_dirs", String(input.flattenCameraDirs));
    if (input.policyId) form.append("policy_id", input.policyId);
    if (input.endpointIds && input.endpointIds.length > 0)
      form.append("endpoint_ids", input.endpointIds.join(","));
    if (input.livePhotoPairKey) form.append("live_photo_pair_key", input.livePhotoPairKey);
    if (input.liveContentId) form.append("live_content_id", input.liveContentId);
    if (input.tags && input.tags.length > 0) form.append("tags", input.tags.join(","));
    if (input.isPublic !== undefined) form.append("is_public", String(input.isPublic));

    const xhr = new XMLHttpRequest();
    const onAbort = () => xhr.abort();
    input.signal?.addEventListener("abort", onAbort, { once: true });

    xhr.open("POST", `${API_BASE}/assets/upload`);
    xhr.withCredentials = true;
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(event.loaded, event.total);
    };
    xhr.onabort = () => {
      input.signal?.removeEventListener("abort", onAbort);
      reject(new DOMException("Upload aborted", "AbortError"));
    };
    xhr.onerror = () => {
      input.signal?.removeEventListener("abort", onAbort);
      reject(new ApiError(0, "network_error", "Network request failed."));
    };
    xhr.onload = () => {
      input.signal?.removeEventListener("abort", onAbort);
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as Asset);
        } catch {
          reject(new ApiError(xhr.status, "invalid_response", "Response is not valid JSON."));
        }
        return;
      }
      reject(parseXhrError(xhr));
    };
    xhr.send(form);
  });
}

async function uploadAsset(
  input: UploadFileInput,
  onProgress: (loaded: number, total: number) => void,
): Promise<Asset> {
  const startedAt = Date.now();
  try {
    return await xhrUpload(input, onProgress);
  } catch (err) {
    if (err instanceof ApiError && err.status === 401 && (await attemptRefresh(startedAt))) {
      return xhrUpload(input, onProgress);
    }
    throw err;
  }
}

function xhrPutChunk(
  sessionId: string,
  partNumber: number,
  chunk: Blob,
  onProgress?: (loaded: number, total: number) => void,
  signal?: AbortSignal,
): Promise<UploadPartResponse> {
  return new Promise<UploadPartResponse>((resolve, reject) => {
    if (signal?.aborted) {
      reject(new DOMException("Upload aborted", "AbortError"));
      return;
    }
    const xhr = new XMLHttpRequest();
    const onAbort = () => xhr.abort();
    signal?.addEventListener("abort", onAbort, { once: true });

    xhr.open("PUT", `${API_BASE}/assets/upload-sessions/${encodeURIComponent(sessionId)}/parts/${partNumber}`);
    xhr.withCredentials = true;
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable && onProgress) onProgress(event.loaded, event.total);
    };
    xhr.onabort = () => {
      signal?.removeEventListener("abort", onAbort);
      reject(new DOMException("Upload aborted", "AbortError"));
    };
    xhr.onerror = () => {
      signal?.removeEventListener("abort", onAbort);
      reject(new ApiError(0, "network_error", "Chunk upload failed."));
    };
    xhr.onload = () => {
      signal?.removeEventListener("abort", onAbort);
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as UploadPartResponse);
        } catch {
          reject(new ApiError(xhr.status, "invalid_response", "Invalid chunk upload JSON."));
        }
        return;
      }
      reject(parseXhrError(xhr));
    };
    xhr.send(chunk);
  });
}

async function uploadSessionPart(
  sessionId: string,
  partNumber: number,
  chunk: Blob,
  onProgress?: (loaded: number, total: number) => void,
  signal?: AbortSignal,
): Promise<UploadPartResponse> {
  const startedAt = Date.now();
  try {
    return await xhrPutChunk(sessionId, partNumber, chunk, onProgress, signal);
  } catch (err) {
    if (err instanceof ApiError && err.status === 401 && (await attemptRefresh(startedAt))) {
      return xhrPutChunk(sessionId, partNumber, chunk, onProgress, signal);
    }
    throw err;
  }
}

export type MediaVariant = "preview" | "original" | "poster";

export const api = {
  // Health
  getHealth: () => request<HealthResponse>("/health"),

  // Auth
  login: (body: LoginRequest) =>
    request<AuthTokenResponse>("/auth/login", { method: "POST", json: body, skipRefresh: true }),
  refreshToken: (refreshToken?: string) =>
    request<AuthTokenResponse>("/auth/refresh", {
      method: "POST",
      json: refreshToken ? { refresh_token: refreshToken } : {},
      skipRefresh: true,
    }),
  logout: () => request<void>("/auth/logout", { method: "POST", skipRefresh: true }),
  getCurrentUser: () => request<AdminUser>("/auth/me"),

  // Storage
  listStorageEndpoints: () => request<StorageEndpoint[]>("/storage/endpoints"),
  createStorageEndpoint: (body: StorageEndpointInput) =>
    request<StorageEndpoint>("/storage/endpoints", { method: "POST", json: body }),
  updateStorageEndpoint: (id: string, body: StorageEndpointInput) =>
    request<StorageEndpoint>(`/storage/endpoints/${id}`, { method: "PATCH", json: body }),
  deleteStorageEndpoint: (id: string) =>
    request<void>(`/storage/endpoints/${id}`, { method: "DELETE" }),
  testStorageEndpoint: (id: string) =>
    request<StorageTestResult>(`/storage/endpoints/${id}/test`, { method: "POST" }),
  listStoragePolicies: () => request<StoragePolicy[]>("/storage/policies"),
  createStoragePolicy: (body: StoragePolicyInput) =>
    request<StoragePolicy>("/storage/policies", { method: "POST", json: body }),
  updateStoragePolicy: (id: string, body: StoragePolicyInput) =>
    request<StoragePolicy>(`/storage/policies/${id}`, { method: "PATCH", json: body }),
  deleteStoragePolicy: (id: string) =>
    request<void>(`/storage/policies/${id}`, { method: "DELETE" }),
  listReplicaAnomalies: (query?: { endpoint_id?: string; status?: ReplicaStatus }) =>
    request<AssetReplica[]>("/storage/anomalies", { query }),
  listScrubJobs: () => request<ScrubJob[]>("/storage/scrub-jobs"),
  triggerScrubJob: (body: ScrubTriggerRequest) =>
    request<ScrubJob>("/storage/scrub-jobs", { method: "POST", json: body }),
  triggerHealJob: (body?: HealRequest) =>
    request<ScrubJob>("/storage/heal", { method: "POST", json: body ?? {} }),

  // Folders
  getFolderTree: () => request<FolderNode[]>("/folders/tree"),
  createFolder: (path: string) =>
    request<FolderNode>("/folders", { method: "POST", json: { path } }),
  renameFolder: (id: string, name: string) =>
    request<FolderNode>(`/folders/${id}`, { method: "PATCH", json: { name } }),
  deleteFolder: (id: string) => request<void>(`/folders/${id}`, { method: "DELETE" }),
  batchTagFolder: (id: string, body: { add_tags?: string[]; remove_tags?: string[] }) =>
    request<{ affected_assets: number }>(`/folders/${id}/tags`, { method: "POST", json: body }),
  syncFolderPhysicalPath: (id: string) =>
    request<{ synced_replicas: number; skipped_replicas: number }>(
      `/folders/${id}/sync-physical`,
      { method: "POST" },
    ),

  // Upload sources and tags
  listUploadSources: () => request<string[]>("/upload-sources"),
  listTags: () => request<Tag[]>("/tags"),
  createTag: (name: string) => request<Tag>("/tags", { method: "POST", json: { name } }),
  deleteTag: (id: string) => request<void>(`/tags/${id}`, { method: "DELETE" }),

  // Assets
  precheckAssets: (body: PrecheckRequest, signal?: AbortSignal) =>
    request<PrecheckResponse>("/assets/precheck", { method: "POST", json: body, signal }),
  createUploadBatch: (body?: UploadBatchRequest, signal?: AbortSignal) =>
    request<UploadBatchResponse>("/assets/upload-batches", { method: "POST", json: body ?? {}, signal }),
  finalizeUploadBatch: (batchId: string, signal?: AbortSignal) =>
    request<UploadBatchResponse>(`/assets/upload-batches/${batchId}/finalize`, {
      method: "POST",
      signal,
    }),
  uploadAsset,
  initUploadSession: (body: UploadSessionInitRequest, signal?: AbortSignal) =>
    request<UploadSessionResponse>("/assets/upload-sessions", { method: "POST", json: body, signal }),
  getUploadSession: (sessionId: string, signal?: AbortSignal) =>
    request<UploadSessionResponse>(`/assets/upload-sessions/${encodeURIComponent(sessionId)}`, { signal }),
  uploadSessionPart,
  completeUploadSession: (sessionId: string, signal?: AbortSignal) =>
    request<Asset>(`/assets/upload-sessions/${encodeURIComponent(sessionId)}/complete`, {
      method: "POST",
      signal,
    }),
  mintSignedMediaURL: (
    assetId: string,
    query?: { component?: ComponentType; variant?: MediaVariant; download?: boolean; ttl?: number },
    signal?: AbortSignal,
  ) => request<SignedMediaURLResponse>(`/assets/${encodeURIComponent(assetId)}/signed-url`, { query, signal }),
  listAssets: (params?: AssetListParams, signal?: AbortSignal) =>
    request<Paginated<Asset>>("/assets", { query: params as Query | undefined, signal }),
  batchTagAssets: (body: BatchTagsRequest) =>
    request<{ affected_assets: number }>("/assets/batch-tags", { method: "POST", json: body }),
  batchUpdateAssets: (body: BatchUpdateRequest) =>
    request<{ affected_assets: number }>("/assets/batch-update", { method: "POST", json: body }),
  getAsset: (id: string, signal?: AbortSignal) => request<Asset>(`/assets/${id}`, { signal }),
  updateAsset: (
    id: string,
    body: {
      title?: string;
      description?: string;
      upload_source?: string;
      folder_id?: string | null;
      is_public?: boolean;
    },
  ) => request<Asset>(`/assets/${id}`, { method: "PATCH", json: body }),
  deleteAsset: (id: string) => request<void>(`/assets/${id}`, { method: "DELETE" }),

  // Albums
  listAlbums: () => request<Album[]>("/albums"),
  createAlbum: (body: AlbumInput) => request<Album>("/albums", { method: "POST", json: body }),
  getAlbum: (id: string, signal?: AbortSignal) =>
    request<{ album: Album; assets: Asset[] }>(`/albums/${id}`, { signal }),
  updateAlbum: (id: string, body: AlbumInput) =>
    request<Album>(`/albums/${id}`, { method: "PATCH", json: body }),
  deleteAlbum: (id: string) => request<void>(`/albums/${id}`, { method: "DELETE" }),
  addAlbumItems: (id: string, assetIds: string[]) =>
    request<{ added: number }>(`/albums/${id}/items`, {
      method: "POST",
      json: { asset_ids: assetIds },
    }),
  removeAlbumItems: (id: string, assetIds: string[]) =>
    request<void>(`/albums/${id}/items`, { method: "DELETE", json: { asset_ids: assetIds } }),

  // Public gallery
  getPublicGallery: (
    query?: { media_type?: MediaType; page?: number; page_size?: number },
    signal?: AbortSignal,
  ) =>
    request<{ albums: Album[]; assets: PublicAsset[]; total: number }>("/public/gallery", {
      query,
      signal,
    }),
  getPublicAlbum: (slug: string, signal?: AbortSignal) =>
    request<{ album: Album; assets: PublicAsset[] }>(`/public/albums/${encodeURIComponent(slug)}`, {
      signal,
    }),

  // Shares
  listShares: () => request<ShareLink[]>("/shares"),
  createShare: (body: ShareLinkInput) =>
    request<ShareLink>("/shares", { method: "POST", json: body }),
  getShareDetail: (id: string, signal?: AbortSignal) =>
    request<{ share: ShareLink; access_logs: ShareAccessLog[] }>(`/shares/${id}`, { signal }),
  updateShare: (id: string, body: ShareLinkPatch) =>
    request<ShareLink>(`/shares/${id}`, { method: "PATCH", json: body }),
  deleteShare: (id: string) => request<void>(`/shares/${id}`, { method: "DELETE" }),

  // Public shares
  getPublicShareInfo: (token: string, signal?: AbortSignal) =>
    request<PublicShareInfo>(`/public/shares/${encodeURIComponent(token)}`, { signal }),
  unlockPublicShare: (token: string, password: string) =>
    request<{ unlocked: boolean; unlock_token: string }>(
      `/public/shares/${encodeURIComponent(token)}/unlock`,
      { method: "POST", json: { password } },
    ),
  listPublicShareAssets: (
    token: string,
    query?: { subfolder?: string; media_type?: MediaType; page?: number; page_size?: number },
    signal?: AbortSignal,
  ) =>
    request<{ items: PublicAsset[]; total: number; subfolders: ShareSubfolder[] }>(
      `/public/shares/${encodeURIComponent(token)}/assets`,
      { query, signal },
    ),

  // Watermark
  extractWatermark: (file: File, signal?: AbortSignal) => {
    const form = new FormData();
    form.append("file", file, file.name);
    return request<WatermarkTraceResponse>("/watermark/extract", { method: "POST", form, signal });
  },

  // In-place storage scan & distributed agents
  triggerStorageScan: (endpointId: string, body: StorageScanRequest) =>
    request<StorageScanJob>(`/storage/endpoints/${endpointId}/scan`, { method: "POST", json: body }),
  listStorageScanJobs: () => request<StorageScanJob[]>("/storage/scan-jobs"),
  listAgents: () => request<AgentNode[]>("/agents"),
  listAgentTokens: () => request<AgentToken[]>("/agents/tokens"),
  createAgentToken: (name: string) =>
    request<AgentTokenIssued>("/agents/tokens", { method: "POST", json: { name } }),
  revokeAgentToken: (id: string) => request<void>(`/agents/tokens/${id}`, { method: "DELETE" }),
};

// URL builders for binary endpoints (streamed or redirected by the Go backend).
export const urls = {
  assetThumb: (id: string) => `${API_BASE}/assets/${id}/thumb`,
  assetMedia: (
    id: string,
    opts?: { variant?: MediaVariant; component?: ComponentType; download?: boolean },
  ) =>
    `${API_BASE}/assets/${id}/media${buildQuery({
      variant: opts?.variant,
      component: opts?.component,
      download: opts?.download ? true : undefined,
    })}`,
  publicAssetThumb: (id: string) => `${API_BASE}/public/assets/${id}/thumb`,
  publicAssetMedia: (
    id: string,
    opts?: { component?: ComponentType; album?: string; download?: boolean },
  ) =>
    `${API_BASE}/public/assets/${id}/media${buildQuery({
      component: opts?.component,
      album: opts?.album,
      download: opts?.download ? true : undefined,
    })}`,
  shareAssetThumb: (token: string, id: string) =>
    `${API_BASE}/public/shares/${encodeURIComponent(token)}/assets/${id}/thumb`,
  shareAssetMedia: (
    token: string,
    id: string,
    opts?: { component?: ComponentType; download?: boolean },
  ) =>
    `${API_BASE}/public/shares/${encodeURIComponent(token)}/assets/${id}/media${buildQuery({
      component: opts?.component,
      download: opts?.download ? true : undefined,
    })}`,
};
