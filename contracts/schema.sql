-- HalideArk PostgreSQL 17 Schema (Phase 0 Contract)
-- Idempotent DDL supporting ltree hierarchies, JSONB GIN EXIF indexing,
-- multi-storage replica tracking, Live Photo dual components, and share traceability.

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS ltree;

-- 1. Single-admin user table (no registration, no multi-tenancy)
CREATE TABLE IF NOT EXISTS admin_users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    refresh_token_version INT NOT NULL DEFAULT 1,
    last_login_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. Storage endpoints (local, s3, alist)
CREATE TABLE IF NOT EXISTS storage_endpoints (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    driver_type TEXT NOT NULL CHECK (driver_type IN ('local', 's3', 'alist')),
    config JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_public_edge BOOLEAN NOT NULL DEFAULT FALSE,
    is_default_write BOOLEAN NOT NULL DEFAULT FALSE,
    is_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    read_priority INT NOT NULL DEFAULT 100,
    status TEXT NOT NULL DEFAULT 'UNKNOWN' CHECK (status IN ('UNKNOWN', 'HEALTHY', 'DEGRADED', 'OFFLINE')),
    last_error TEXT,
    last_tested_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_storage_endpoints_public_edge
    ON storage_endpoints (is_public_edge)
    WHERE is_public_edge = TRUE;

CREATE INDEX IF NOT EXISTS idx_storage_endpoints_priority
    ON storage_endpoints (is_enabled, read_priority ASC);

-- 3. Storage write routing policies
CREATE TABLE IF NOT EXISTS storage_policies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    sync_endpoint_ids UUID[] NOT NULL DEFAULT '{}',
    async_endpoint_ids UUID[] NOT NULL DEFAULT '{}',
    is_default BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_storage_policies_default
    ON storage_policies (is_default)
    WHERE is_default = TRUE;

-- 4. Hierarchical folders backed by ASCII ltree paths with Unicode display names
CREATE TABLE IF NOT EXISTS folders (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    parent_id UUID REFERENCES folders(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    display_path TEXT NOT NULL UNIQUE,
    tree_path ltree NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_folders_tree_path_gist
    ON folders USING GIST (tree_path);

CREATE INDEX IF NOT EXISTS idx_folders_parent_id
    ON folders (parent_id);

-- 5. Upload batches (tracks Live Photo pairing across multi-file uploads)
CREATE TABLE IF NOT EXISTS upload_batches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    upload_source TEXT NOT NULL DEFAULT '',
    flatten_camera_dirs BOOLEAN NOT NULL DEFAULT FALSE,
    policy_id UUID REFERENCES storage_policies(id) ON DELETE SET NULL,
    endpoint_ids UUID[] NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN', 'FINALIZING', 'COMPLETED', 'FAILED')),
    total_files INT NOT NULL DEFAULT 0,
    paired_live_photos INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finalized_at TIMESTAMPTZ
);

-- 6. Logical media assets (PHOTO, LIVE_PHOTO, VIDEO)
CREATE TABLE IF NOT EXISTS assets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    folder_id UUID REFERENCES folders(id) ON DELETE SET NULL,
    upload_batch_id UUID REFERENCES upload_batches(id) ON DELETE SET NULL,
    media_type TEXT NOT NULL CHECK (media_type IN ('PHOTO', 'LIVE_PHOTO', 'VIDEO')),
    original_filename TEXT NOT NULL,
    original_rel_path TEXT NOT NULL,
    primary_blake3 CHAR(64) NOT NULL UNIQUE,
    live_video_blake3 CHAR(64),
    live_content_id TEXT,
    live_video_filename TEXT,
    live_video_rel_path TEXT,
    mime_type TEXT NOT NULL,
    live_video_mime_type TEXT,
    file_size BIGINT NOT NULL CHECK (file_size >= 0),
    live_video_size BIGINT CHECK (live_video_size IS NULL OR live_video_size >= 0),
    width INT NOT NULL DEFAULT 0,
    height INT NOT NULL DEFAULT 0,
    duration_ms INT,
    video_codec TEXT,
    fps DOUBLE PRECISION,
    thumbhash TEXT NOT NULL DEFAULT '',
    thumb_ready BOOLEAN NOT NULL DEFAULT FALSE,
    preview_ready BOOLEAN NOT NULL DEFAULT FALSE,
    public_edge_url TEXT,
    public_edge_thumb_url TEXT,
    upload_source TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    captured_at TIMESTAMPTZ,
    camera_make TEXT,
    camera_model TEXT,
    lens_model TEXT,
    focal_length_mm DOUBLE PRECISION,
    aperture DOUBLE PRECISION,
    shutter_speed TEXT,
    shutter_seconds DOUBLE PRECISION,
    iso INT,
    gps_lat DOUBLE PRECISION,
    gps_lon DOUBLE PRECISION,
    exif_raw JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_public BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_assets_folder_id ON assets (folder_id);
CREATE INDEX IF NOT EXISTS idx_assets_media_type ON assets (media_type);
CREATE INDEX IF NOT EXISTS idx_assets_upload_source ON assets (upload_source);
CREATE INDEX IF NOT EXISTS idx_assets_captured_at ON assets (captured_at DESC NULLS LAST, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_assets_is_public ON assets (is_public) WHERE is_public = TRUE;
CREATE INDEX IF NOT EXISTS idx_assets_camera_model ON assets (camera_model);
CREATE INDEX IF NOT EXISTS idx_assets_lens_model ON assets (lens_model);
CREATE INDEX IF NOT EXISTS idx_assets_focal_length ON assets (focal_length_mm);
CREATE INDEX IF NOT EXISTS idx_assets_iso ON assets (iso);
CREATE INDEX IF NOT EXISTS idx_assets_live_content_id ON assets (live_content_id) WHERE live_content_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_assets_live_video_blake3 ON assets (live_video_blake3) WHERE live_video_blake3 IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_assets_batch_id ON assets (upload_batch_id) WHERE upload_batch_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_assets_exif_raw_gin ON assets USING GIN (exif_raw);

-- 7. Physical storage replicas (1 asset -> N replicas; Live Photo has PRIMARY + LIVE_VIDEO)
CREATE TABLE IF NOT EXISTS asset_replicas (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id UUID NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    endpoint_id UUID NOT NULL REFERENCES storage_endpoints(id) ON DELETE CASCADE,
    component_type TEXT NOT NULL DEFAULT 'PRIMARY' CHECK (component_type IN ('PRIMARY', 'LIVE_VIDEO')),
    storage_rel_path TEXT NOT NULL,
    expected_blake3 CHAR(64) NOT NULL,
    expected_size BIGINT NOT NULL CHECK (expected_size >= 0),
    actual_size BIGINT,
    status TEXT NOT NULL DEFAULT 'SYNCING' CHECK (status IN ('SYNCING', 'HEALTHY', 'MISSING', 'SIZE_MISMATCH', 'HASH_CORRUPTED', 'FAILED')),
    error_message TEXT,
    last_verified_at TIMESTAMPTZ,
    last_deep_verified_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (asset_id, endpoint_id, component_type)
);

CREATE INDEX IF NOT EXISTS idx_asset_replicas_asset_id ON asset_replicas (asset_id);
CREATE INDEX IF NOT EXISTS idx_asset_replicas_endpoint_status ON asset_replicas (endpoint_id, status);
CREATE INDEX IF NOT EXISTS idx_asset_replicas_endpoint_path ON asset_replicas (endpoint_id, storage_rel_path);
CREATE INDEX IF NOT EXISTS idx_asset_replicas_scrub_order ON asset_replicas (endpoint_id, last_verified_at ASC NULLS FIRST);
CREATE INDEX IF NOT EXISTS idx_asset_replicas_anomalies
    ON asset_replicas (status, updated_at DESC)
    WHERE status IN ('MISSING', 'SIZE_MISMATCH', 'HASH_CORRUPTED', 'FAILED');

-- 8. Free tags and asset-tag mapping
CREATE TABLE IF NOT EXISTS tags (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS asset_tags (
    asset_id UUID NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    tag_id UUID NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (asset_id, tag_id)
);

CREATE INDEX IF NOT EXISTS idx_asset_tags_tag_asset ON asset_tags (tag_id, asset_id);

-- 9. Virtual albums (public showcase or private curation)
CREATE TABLE IF NOT EXISTS albums (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    cover_asset_id UUID REFERENCES assets(id) ON DELETE SET NULL,
    is_public BOOLEAN NOT NULL DEFAULT FALSE,
    allow_original BOOLEAN NOT NULL DEFAULT FALSE,
    enable_visible_watermark BOOLEAN NOT NULL DEFAULT TRUE,
    watermark_text TEXT NOT NULL DEFAULT '',
    sort_order INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_albums_public_sort ON albums (is_public, sort_order ASC, created_at DESC);

CREATE TABLE IF NOT EXISTS album_items (
    album_id UUID NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
    asset_id UUID NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    sort_order INT NOT NULL DEFAULT 0,
    added_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (album_id, asset_id)
);

CREATE INDEX IF NOT EXISTS idx_album_items_asset_id ON album_items (asset_id);

-- 10. Share links (ASSETS, FOLDER [DYNAMIC/SNAPSHOT], ALBUM) + blind watermark codes
CREATE TABLE IF NOT EXISTS share_links (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    token TEXT NOT NULL UNIQUE,
    share_code TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    remark TEXT NOT NULL DEFAULT '',
    source_type TEXT NOT NULL CHECK (source_type IN ('ASSETS', 'FOLDER', 'ALBUM')),
    folder_id UUID REFERENCES folders(id) ON DELETE SET NULL,
    folder_mode TEXT CHECK (folder_mode IS NULL OR folder_mode IN ('DYNAMIC', 'SNAPSHOT')),
    album_id UUID REFERENCES albums(id) ON DELETE SET NULL,
    password_hash TEXT,
    expires_at TIMESTAMPTZ,
    max_views INT CHECK (max_views IS NULL OR max_views > 0),
    view_count INT NOT NULL DEFAULT 0,
    enable_visible_watermark BOOLEAN NOT NULL DEFAULT TRUE,
    watermark_text TEXT NOT NULL DEFAULT '',
    enable_blind_watermark BOOLEAN NOT NULL DEFAULT TRUE,
    allow_original BOOLEAN NOT NULL DEFAULT FALSE,
    allow_download BOOLEAN NOT NULL DEFAULT TRUE,
    is_revoked BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_share_links_folder_id ON share_links (folder_id) WHERE folder_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_share_links_album_id ON share_links (album_id) WHERE album_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_share_links_active ON share_links (is_revoked, expires_at);
CREATE INDEX IF NOT EXISTS idx_share_links_share_code_upper ON share_links (UPPER(share_code));

CREATE TABLE IF NOT EXISTS share_items (
    share_id UUID NOT NULL REFERENCES share_links(id) ON DELETE CASCADE,
    asset_id UUID NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    sort_order INT NOT NULL DEFAULT 0,
    PRIMARY KEY (share_id, asset_id)
);

CREATE INDEX IF NOT EXISTS idx_share_items_asset_id ON share_items (asset_id);

CREATE TABLE IF NOT EXISTS share_access_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    share_id UUID NOT NULL REFERENCES share_links(id) ON DELETE CASCADE,
    action TEXT NOT NULL CHECK (action IN ('VIEW', 'UNLOCK', 'VIEW_ASSET', 'DOWNLOAD', 'TRACE_HIT')),
    asset_id UUID REFERENCES assets(id) ON DELETE SET NULL,
    ip_address TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_share_access_logs_share_created
    ON share_access_logs (share_id, created_at DESC);

-- 11. Dual-layer scrub and heal job history
CREATE TABLE IF NOT EXISTS scrub_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_type TEXT NOT NULL CHECK (job_type IN ('LIGHT_METADATA', 'DEEP_BLAKE3', 'HEAL')),
    endpoint_id UUID REFERENCES storage_endpoints(id) ON DELETE SET NULL,
    sample_rate DOUBLE PRECISION NOT NULL DEFAULT 1.0,
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED')),
    total_replicas INT NOT NULL DEFAULT 0,
    checked_replicas INT NOT NULL DEFAULT 0,
    healthy_count INT NOT NULL DEFAULT 0,
    anomaly_count INT NOT NULL DEFAULT 0,
    healed_count INT NOT NULL DEFAULT 0,
    failed_count INT NOT NULL DEFAULT 0,
    summary TEXT NOT NULL DEFAULT '',
    error_message TEXT,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_scrub_jobs_created_at ON scrub_jobs (created_at DESC);

-- 12. Direct-storage compute and ingest agent nodes
CREATE TABLE IF NOT EXISTS agent_nodes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    hostname TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '',
    capabilities JSONB NOT NULL DEFAULT '{}'::jsonb,
    status TEXT NOT NULL DEFAULT 'ONLINE' CHECK (status IN ('ONLINE', 'OFFLINE')),
    processed_count INT NOT NULL DEFAULT 0,
    error_count INT NOT NULL DEFAULT 0,
    current_task TEXT NOT NULL DEFAULT '',
    last_ip TEXT NOT NULL DEFAULT '',
    last_heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_nodes_heartbeat ON agent_nodes (last_heartbeat_at DESC);

-- 13. Dedicated machine tokens for halideark-agent control-plane auth
CREATE TABLE IF NOT EXISTS agent_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    token_prefix TEXT NOT NULL,
    token_hash CHAR(64) NOT NULL UNIQUE,
    is_revoked BOOLEAN NOT NULL DEFAULT FALSE,
    last_used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 14. In-place storage scan and adoption job history
CREATE TABLE IF NOT EXISTS storage_scan_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    endpoint_id UUID NOT NULL REFERENCES storage_endpoints(id) ON DELETE CASCADE,
    prefix TEXT NOT NULL DEFAULT '',
    upload_source TEXT NOT NULL DEFAULT '',
    flatten_camera_dirs BOOLEAN NOT NULL DEFAULT FALSE,
    trigger_replication BOOLEAN NOT NULL DEFAULT TRUE,
    offload_compute BOOLEAN NOT NULL DEFAULT FALSE,
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED')),
    scanned_objects INT NOT NULL DEFAULT 0,
    skipped_existing INT NOT NULL DEFAULT 0,
    adopted_assets INT NOT NULL DEFAULT 0,
    linked_replicas INT NOT NULL DEFAULT 0,
    paired_live_photos INT NOT NULL DEFAULT 0,
    queued_derivatives INT NOT NULL DEFAULT 0,
    failed_count INT NOT NULL DEFAULT 0,
    summary TEXT NOT NULL DEFAULT '',
    error_message TEXT,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_storage_scan_jobs_created_at ON storage_scan_jobs (created_at DESC);

-- 15. Offloaded derivative compute tasks claimed by remote halideark-agent workers
CREATE TABLE IF NOT EXISTS derivative_tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id UUID NOT NULL UNIQUE REFERENCES assets(id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'CLAIMED', 'COMPLETED', 'FAILED')),
    claimed_by TEXT NOT NULL DEFAULT '',
    claimed_at TIMESTAMPTZ,
    attempts INT NOT NULL DEFAULT 0,
    error_message TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_derivative_tasks_status ON derivative_tasks (status, created_at ASC);

-- 16. Resumable chunked upload sessions for large 4K mobile videos and RAW assets
CREATE TABLE IF NOT EXISTS upload_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    filename TEXT NOT NULL,
    rel_path TEXT NOT NULL DEFAULT '',
    mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    expected_blake3 CHAR(64) NOT NULL,
    total_size BIGINT NOT NULL CHECK (total_size > 0),
    chunk_size INT NOT NULL CHECK (chunk_size > 0),
    total_chunks INT NOT NULL CHECK (total_chunks > 0),
    uploaded_chunks INT[] NOT NULL DEFAULT '{}',
    upload_source TEXT NOT NULL DEFAULT '',
    flatten_camera_dirs BOOLEAN NOT NULL DEFAULT TRUE,
    policy_id UUID REFERENCES storage_policies(id) ON DELETE SET NULL,
    endpoint_ids UUID[] NOT NULL DEFAULT '{}',
    tags TEXT[] NOT NULL DEFAULT '{}',
    batch_id UUID REFERENCES upload_batches(id) ON DELETE SET NULL,
    live_photo_pair_key TEXT NOT NULL DEFAULT '',
    pair_asset_id UUID REFERENCES assets(id) ON DELETE SET NULL,
    is_public BOOLEAN NOT NULL DEFAULT FALSE,
    status TEXT NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN', 'COMPLETING', 'COMPLETED', 'EXPIRED', 'ABORTED')),
    asset_id UUID REFERENCES assets(id) ON DELETE SET NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_upload_sessions_resume
    ON upload_sessions (expected_blake3, total_size, status, expires_at DESC);
