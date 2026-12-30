// Types mirror contracts/openapi.yaml 1:1.

export interface ErrorResponse {
  error: string;
  message: string;
}

export interface HealthResponse {
  status: string;
  database: string;
  version: string;
}

export interface AdminUser {
  id: string;
  username: string;
  last_login_at?: string | null;
}

export interface LoginRequest {
  username: string;
  password: string;
}

export interface RefreshRequest {
  refresh_token?: string;
}

export interface AuthTokenResponse {
  access_token: string;
  refresh_token: string;
  token_type: "Bearer";
  expires_in: number;
  user: AdminUser;
}

export type EndpointType = "local" | "s3" | "alist";
export type ReplicaStatus =
  | "SYNCING"
  | "HEALTHY"
  | "MISSING"
  | "SIZE_MISMATCH"
  | "HASH_CORRUPTED"
  | "FAILED";
export type MediaType = "PHOTO" | "LIVE_PHOTO" | "VIDEO";
export type ComponentType = "PRIMARY" | "LIVE_VIDEO";
export type ShareSourceType = "ASSETS" | "FOLDER" | "ALBUM";
export type ShareFolderMode = "DYNAMIC" | "SNAPSHOT";
export type ScrubJobType = "LIGHT_METADATA" | "DEEP_BLAKE3" | "HEAL";
export type ScrubJobStatus = "PENDING" | "RUNNING" | "COMPLETED" | "FAILED";
export type EndpointStatus = "UNKNOWN" | "HEALTHY" | "DEGRADED" | "OFFLINE";

export interface StorageEndpoint {
  id: string;
  name: string;
  driver_type: EndpointType;
  config: Record<string, unknown>;
  is_public_edge: boolean;
  is_default_write: boolean;
  is_enabled: boolean;
  read_priority: number;
  status: EndpointStatus;
  last_error?: string | null;
  last_tested_at?: string | null;
  replica_count?: number;
  anomaly_count?: number;
  created_at: string;
  updated_at: string;
}

export interface StorageEndpointInput {
  name: string;
  driver_type: EndpointType;
  config: Record<string, unknown>;
  is_public_edge?: boolean;
  is_default_write?: boolean;
  is_enabled?: boolean;
  read_priority?: number;
}

export interface StorageTestResult {
  ok: boolean;
  latency_ms: number;
  message: string;
}

export interface StoragePolicy {
  id: string;
  name: string;
  description: string;
  sync_endpoint_ids: string[];
  async_endpoint_ids: string[];
  is_default: boolean;
  created_at: string;
  updated_at: string;
}

export interface StoragePolicyInput {
  name: string;
  description?: string;
  sync_endpoint_ids: string[];
  async_endpoint_ids?: string[];
  is_default?: boolean;
}

export interface ScrubJob {
  id: string;
  job_type: ScrubJobType;
  endpoint_id?: string | null;
  sample_rate: number;
  status: ScrubJobStatus;
  total_replicas: number;
  checked_replicas: number;
  healthy_count: number;
  anomaly_count: number;
  healed_count: number;
  failed_count: number;
  summary: string;
  error_message?: string | null;
  started_at?: string | null;
  completed_at?: string | null;
  created_at: string;
}

export interface ScrubTriggerRequest {
  job_type: "LIGHT_METADATA" | "DEEP_BLAKE3";
  endpoint_id?: string | null;
  sample_rate?: number;
}

export interface HealRequest {
  replica_ids?: string[];
  endpoint_id?: string | null;
}

export interface Tag {
  id: string;
  name: string;
  asset_count: number;
}

export interface FolderNode {
  id: string;
  parent_id?: string | null;
  name: string;
  display_path: string;
  tree_path: string;
  asset_count: number;
  children: FolderNode[];
}

export interface AssetReplica {
  id: string;
  asset_id: string;
  endpoint_id: string;
  endpoint_name: string;
  driver_type: EndpointType;
  component_type: ComponentType;
  storage_rel_path: string;
  expected_blake3: string;
  expected_size: number;
  actual_size?: number | null;
  status: ReplicaStatus;
  error_message?: string | null;
  last_verified_at?: string | null;
  last_deep_verified_at?: string | null;
  asset_filename?: string | null;
  updated_at: string;
}

export interface Asset {
  id: string;
  folder_id?: string | null;
  folder_path?: string | null;
  media_type: MediaType;
  original_filename: string;
  original_rel_path: string;
  primary_blake3: string;
  live_video_blake3?: string | null;
  live_content_id?: string | null;
  live_video_filename?: string | null;
  mime_type: string;
  live_video_mime_type?: string | null;
  file_size: number;
  live_video_size?: number | null;
  width: number;
  height: number;
  duration_ms?: number | null;
  video_codec?: string | null;
  fps?: number | null;
  thumbhash: string;
  thumb_ready: boolean;
  preview_ready: boolean;
  public_edge_url?: string | null;
  public_edge_thumb_url?: string | null;
  upload_source: string;
  title: string;
  description: string;
  captured_at?: string | null;
  camera_make?: string | null;
  camera_model?: string | null;
  lens_model?: string | null;
  focal_length_mm?: number | null;
  aperture?: number | null;
  shutter_speed?: string | null;
  iso?: number | null;
  gps_lat?: number | null;
  gps_lon?: number | null;
  exif_raw?: Record<string, unknown>;
  is_public: boolean;
  tags?: Tag[];
  replicas?: AssetReplica[];
  created_at: string;
  updated_at: string;
}

export interface PublicAsset {
  id: string;
  folder_path?: string | null;
  media_type: MediaType;
  original_filename: string;
  width: number;
  height: number;
  duration_ms?: number | null;
  video_codec?: string | null;
  fps?: number | null;
  thumbhash: string;
  title?: string;
  captured_at?: string | null;
  camera_make?: string | null;
  camera_model?: string | null;
  lens_model?: string | null;
  focal_length_mm?: number | null;
  aperture?: number | null;
  shutter_speed?: string | null;
  iso?: number | null;
  file_size?: number;
  thumb_url: string;
  media_url: string;
  live_video_url?: string | null;
  download_url?: string | null;
  allow_original: boolean;
  allow_download: boolean;
}

export interface PrecheckItemInput {
  blake3: string;
  filename?: string;
  rel_path?: string;
  size?: number;
}

export interface PrecheckItemResult {
  blake3: string;
  exists: boolean;
  asset_id?: string | null;
  healthy_replicas?: number;
  total_replicas?: number;
  endpoint_ids?: string[];
  replica_complete?: boolean;
}

export interface PrecheckRequest {
  items: PrecheckItemInput[];
}

export interface PrecheckResponse {
  results: PrecheckItemResult[];
}

export interface UploadSessionInitRequest {
  filename: string;
  rel_path?: string;
  mime_type?: string;
  blake3: string;
  total_size: number;
  chunk_size?: number;
  upload_source?: string;
  flatten_camera_dirs?: boolean;
  policy_id?: string | null;
  endpoint_ids?: string[];
  tags?: string[];
  batch_id?: string | null;
  live_photo_pair_key?: string;
  pair_asset_id?: string | null;
  is_public?: boolean;
}

export interface UploadSessionResponse {
  session_id: string;
  status: string;
  chunk_size: number;
  total_chunks: number;
  uploaded_chunks: number[];
  expires_at: string;
}

export interface UploadPartResponse {
  session_id: string;
  part_number: number;
  received_bytes: number;
  uploaded_chunks: number[];
}

export interface SignedMediaURLResponse {
  url: string;
  expires_at: string;
}

export interface UploadBatchRequest {
  upload_source?: string;
  flatten_camera_dirs?: boolean;
  policy_id?: string | null;
  endpoint_ids?: string[];
}

export interface UploadBatchResponse {
  batch_id: string;
  status: string;
  total_files: number;
  paired_live_photos: number;
}

export interface BatchTagsRequest {
  asset_ids: string[];
  add_tags?: string[];
  remove_tags?: string[];
}

export interface BatchUpdateRequest {
  asset_ids: string[];
  is_public?: boolean | null;
  folder_id?: string | null;
  upload_source?: string | null;
}

export interface Album {
  id: string;
  slug: string;
  title: string;
  description: string;
  cover_asset_id?: string | null;
  cover_thumb_url?: string | null;
  is_public: boolean;
  allow_original: boolean;
  enable_visible_watermark: boolean;
  watermark_text: string;
  sort_order: number;
  asset_count: number;
  created_at: string;
  updated_at: string;
}

export interface AlbumInput {
  slug: string;
  title: string;
  description?: string;
  cover_asset_id?: string | null;
  is_public?: boolean;
  allow_original?: boolean;
  enable_visible_watermark?: boolean;
  watermark_text?: string;
  sort_order?: number;
}

export interface ShareLink {
  id: string;
  token: string;
  share_code: string;
  title: string;
  remark: string;
  source_type: ShareSourceType;
  folder_id?: string | null;
  folder_path?: string | null;
  folder_mode?: ShareFolderMode | null;
  album_id?: string | null;
  album_title?: string | null;
  has_password: boolean;
  expires_at?: string | null;
  max_views?: number | null;
  view_count: number;
  enable_visible_watermark: boolean;
  watermark_text: string;
  enable_blind_watermark: boolean;
  allow_original: boolean;
  allow_download: boolean;
  is_revoked: boolean;
  asset_count?: number;
  created_at: string;
  updated_at: string;
}

export interface ShareLinkInput {
  title: string;
  remark?: string;
  source_type: ShareSourceType;
  folder_id?: string | null;
  folder_mode?: ShareFolderMode | null;
  album_id?: string | null;
  asset_ids?: string[];
  password?: string | null;
  expires_at?: string | null;
  max_views?: number | null;
  enable_visible_watermark?: boolean;
  watermark_text?: string;
  enable_blind_watermark?: boolean;
  allow_original?: boolean;
  allow_download?: boolean;
}

export interface ShareLinkPatch {
  title?: string;
  remark?: string;
  is_revoked?: boolean;
  expires_at?: string | null;
  max_views?: number | null;
  allow_original?: boolean;
  allow_download?: boolean;
}

export interface ShareAccessLog {
  id: string;
  share_id: string;
  action: string;
  asset_id?: string | null;
  ip_address: string;
  user_agent: string;
  created_at: string;
}

export interface ShareSubfolder {
  path: string;
  name: string;
  count: number;
}

export interface PublicShareInfo {
  token: string;
  title: string;
  source_type: ShareSourceType;
  folder_path?: string | null;
  requires_password: boolean;
  unlocked: boolean;
  expires_at?: string | null;
  allow_original: boolean;
  allow_download: boolean;
  enable_visible_watermark: boolean;
  enable_blind_watermark: boolean;
  asset_count: number;
  subfolders?: ShareSubfolder[];
}

export interface WatermarkTraceResponse {
  found: boolean;
  share_code?: string | null;
  confidence: number;
  method: string;
  corrected_symbols: number;
  offset_x?: number;
  offset_y?: number;
  scale?: number;
  share_link?: ShareLink | null;
  access_logs?: ShareAccessLog[];
}

export interface StorageScanJob {
  id: string;
  endpoint_id: string;
  endpoint_name?: string;
  prefix: string;
  upload_source: string;
  flatten_camera_dirs: boolean;
  trigger_replication: boolean;
  offload_compute: boolean;
  status: string;
  scanned_objects: number;
  skipped_existing: number;
  adopted_assets: number;
  linked_replicas: number;
  paired_live_photos: number;
  queued_derivatives: number;
  failed_count: number;
  summary: string;
  error_message?: string | null;
  started_at?: string | null;
  completed_at?: string | null;
  created_at: string;
}

export interface StorageScanRequest {
  prefix?: string;
  upload_source?: string;
  flatten_camera_dirs?: boolean;
  trigger_replication?: boolean;
  offload_compute?: boolean;
  min_age_seconds?: number;
}

export interface AgentNode {
  id: string;
  name: string;
  hostname: string;
  version: string;
  capabilities: Record<string, unknown>;
  status: "ONLINE" | "OFFLINE";
  processed_count: number;
  error_count: number;
  current_task: string;
  last_ip: string;
  last_heartbeat_at: string;
}

export interface AgentToken {
  id: string;
  name: string;
  token_prefix: string;
  is_revoked: boolean;
  last_used_at?: string | null;
  created_at: string;
}

export interface AgentTokenIssued {
  token: AgentToken;
  plaintext: string;
}

export interface Paginated<T> {
  items: T[];
  total: number;
  page: number;
  page_size: number;
}

export interface AssetListParams {
  folder_id?: string;
  include_subfolders?: boolean;
  media_type?: MediaType;
  upload_source?: string;
  tags?: string;
  camera_model?: string;
  lens_model?: string;
  focal_min?: number;
  focal_max?: number;
  iso_min?: number;
  iso_max?: number;
  captured_from?: string;
  captured_to?: string;
  q?: string;
  is_public?: boolean;
  page?: number;
  page_size?: number;
}
