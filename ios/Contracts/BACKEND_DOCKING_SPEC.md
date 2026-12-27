# HalideArk iOS <-> Go Backend Docking Specification

This contract documents the exact REST API endpoints, headers, and JSON schemas shared between `ios/HalideArkApp` (Swift 6 / SwiftUI) and `backend/` (Go + PostgreSQL 17). All additions are strictly backward-compatible with the Next.js Web client.

## 1. Dual-Mode Bearer & Refresh Token Authentication

- `GET /api/v1/health` -> `200 OK` `{ "status": "ok", "database": "ok", "version": "1.0.0" }`
- `POST /api/v1/auth/login`
  - Request: `{ "username": "admin", "password": "..." }`
  - Response (`200 OK`): `{ "access_token": "...", "refresh_token": "...", "token_type": "Bearer", "expires_in": 900, "user": { "id": "...", "username": "admin", "last_login_at": "2026-12-27T03:00:00Z" } }`
- `POST /api/v1/auth/refresh`
  - Request: `{ "refresh_token": "..." }` (no Cookie required for iOS)
  - Response (`200 OK`): same `AuthTokenResponse` schema with fresh `access_token` and rotated `refresh_token`.
- `POST /api/v1/auth/logout` (Bearer auth) -> `204 No Content`
- `GET /api/v1/auth/me` (Bearer auth) -> `200 OK` `AdminUser`
- All authenticated mobile requests send `Authorization: Bearer <access_token>`.

## 2. Batch BLAKE3 Instant Precheck with Replica Completeness

- `POST /api/v1/assets/precheck` (Bearer auth)
- Request (supports 1..200 items per call):
  ```json
  {
    "items": [
      { "blake3": "<64-char lowercase hex>", "filename": "IMG_1024.HEIC", "rel_path": "iPhone/IMG_1024.HEIC", "size": 2450123 }
    ]
  }
  ```
- Response (`200 OK`, backward-compatible extension):
  ```json
  {
    "results": [
      {
        "blake3": "<64-char hex>",
        "exists": true,
        "asset_id": "uuid",
        "healthy_replicas": 2,
        "total_replicas": 2,
        "endpoint_ids": ["ep-uuid-1", "ep-uuid-2"],
        "replica_complete": true
      }
    ]
  }
  ```

## 3. Atomic Photo & iPhone Live Photo Dual-Resource Upload

- `POST /api/v1/assets/upload` (`multipart/form-data`, Bearer auth)
- Form fields:
  - `file` (required binary: `HEIC`, `JPG`, `PNG`, `WebP`, `AVIF`, `DNG`, `MOV`, `MP4`)
  - `motion_file` (optional binary: paired Live Photo `.MOV` uploaded atomically in the same request)
  - `rel_path` (optional string, e.g. `2026Trip/IMG_1024.HEIC`)
  - `batch_id` (optional UUID)
  - `upload_source` (optional string, e.g. `iPhone 16 Pro`)
  - `flatten_camera_dirs` (optional bool string `"true"` / `"false"`)
  - `policy_id` (optional UUID)
  - `endpoint_ids` (optional comma-separated UUIDs overriding policy)
  - `live_photo_pair_key` (optional pairing key)
  - `live_content_id` (optional Apple ContentIdentifier UUID)
  - `tags` (optional comma-separated free tag names applied atomically upon ingest)
  - `is_public` (optional bool string)
- Response: `201 Created` `Asset` (with `media_type: "LIVE_PHOTO"` and both `PRIMARY` + `LIVE_VIDEO` replicas when `motion_file` is supplied).

## 4. Resumable Chunked Upload for 4K Videos & Large Assets

Used for large files (typically `>= 16 MB`, e.g. 4K `.MOV`/`.MP4` or large ProRAW `.DNG`).

1. **Initialize or Resume Session**: `POST /api/v1/assets/upload-sessions` (Bearer auth)
   - Request:
     ```json
     {
       "filename": "IMG_8899.MOV",
       "rel_path": "2026Trip/IMG_8899.MOV",
       "mime_type": "video/quicktime",
       "blake3": "<64-char lowercase hex>",
       "total_size": 104857600,
       "chunk_size": 8388608,
       "upload_source": "iPhone 16 Pro",
       "flatten_camera_dirs": true,
       "policy_id": null,
       "endpoint_ids": [],
       "tags": ["4K", "Trip"],
       "batch_id": null,
       "live_photo_pair_key": "",
       "pair_asset_id": null,
       "is_public": false
     }
     ```
   - Behavior: If an active `OPEN` non-expired session with the same `(expected_blake3, total_size)` already exists, returns `200 OK` with that session's `session_id` and existing `uploaded_chunks` array for immediate resume. Otherwise creates a new session and returns `201 Created`.
   - Response:
     ```json
     {
       "session_id": "uuid",
       "status": "OPEN",
       "chunk_size": 8388608,
       "total_chunks": 13,
       "uploaded_chunks": [0, 1, 2],
       "expires_at": "2026-12-29T03:00:00Z"
     }
     ```
2. **Inspect Session**: `GET /api/v1/assets/upload-sessions/{sessionId}` (Bearer auth) -> returns same session status JSON.
3. **Upload Part**: `PUT /api/v1/assets/upload-sessions/{sessionId}/parts/{partNumber}` (Bearer auth, `0`-indexed `0 <= partNumber < total_chunks`, raw binary `application/octet-stream` body)
   - Response (`200 OK`):
     ```json
     {
       "session_id": "uuid",
       "part_number": 3,
       "received_bytes": 8388608,
       "uploaded_chunks": [0, 1, 2, 3]
     }
     ```
4. **Complete & Verify Session**: `POST /api/v1/assets/upload-sessions/{sessionId}/complete` (Bearer auth)
   - Verifies all parts `0 .. total_chunks-1` exist, streams assembled bytes through `BLAKE3` verifying exact `expected_blake3` and `total_size`, stores replicas across target storage pools, generates poster/derivatives, attaches `tags` (and promotes `pair_asset_id` to `LIVE_PHOTO` if supplied), cleans up staging parts, and returns `201 Created` `Asset`.

## 5. iOS AVPlayer Short-Lived HMAC Signed Media Stream URLs

iOS `AVPlayer` and `AVURLAsset` dispatch parallel `Range: bytes=0-1` probe and byte-range requests without reliably forwarding custom `Authorization` headers.

1. **Mint Signed Stream URL**: `GET /api/v1/assets/{assetId}/signed-url` (Bearer/Cookie auth)
   - Query params: `component=PRIMARY|LIVE_VIDEO` (default `PRIMARY`), `variant=preview|original|poster` (default `preview`), `download=true|false`, `ttl` (seconds, default `900`, clamped `60..3600`).
   - Response (`200 OK`):
     ```json
     {
       "url": "/api/v1/media/stream/<assetId>?component=LIVE_VIDEO&variant=original&exp=1798400000&sig=<hmac_hex>",
       "expires_at": "2026-12-27T03:25:00Z"
     }
     ```
2. **Signed Stream Endpoint**: `GET` & `HEAD /api/v1/media/stream/{assetId}`
   - Query params: `component`, `variant`, `download`, `exp` (Unix seconds), `sig` (HMAC-SHA256 hex over `assetId|component|variant|download|exp` keyed with server `JWT_SECRET`).
   - Missing, invalid, or expired `sig` MUST return **`403 Forbidden`** (never leaking private originals).
   - Valid `sig`:
     - On `s3` / `alist` endpoints supporting direct URLs: `302 Found` redirect to short-lived presigned URL.
     - On `local` endpoints: serves via `http.ServeContent` with strict `Accept-Ranges: bytes`, exact `206 Partial Content`, `Content-Range`, `Content-Length`, and explicit `Content-Type` (`video/quicktime` for `.mov`, `video/mp4` for `.mp4`, `image/heic` for `.heic`, `image/webp` for previews).

## 6. Standard Existing Endpoints Consumed by iOS

- Gallery & Albums: `GET /api/v1/public/gallery`, `GET /api/v1/public/albums/{slug}`, `GET /api/v1/albums`
- Library, Tree & Search: `GET /api/v1/folders/tree`, `POST /api/v1/folders`, `GET /api/v1/upload-sources`, `GET /api/v1/tags`, `GET /api/v1/assets`, `GET /api/v1/assets/{assetId}`, `POST /api/v1/assets/batch-tags`, `GET /api/v1/assets/{assetId}/thumb`, `GET /api/v1/assets/{assetId}/media`
- Shares: `GET /api/v1/shares`, `POST /api/v1/shares` (supports `ASSETS`, `FOLDER` [`DYNAMIC`/`SNAPSHOT`], `ALBUM`)
- Storage & Scrubber: `GET /api/v1/storage/endpoints`, `POST /api/v1/storage/endpoints/{endpointId}/test`, `GET /api/v1/storage/policies`, `GET /api/v1/storage/anomalies`, `GET /api/v1/storage/scrub-jobs`, `POST /api/v1/storage/scrub-jobs`, `POST /api/v1/storage/heal`
- Blind Watermark Trace: `POST /api/v1/watermark/extract` (`multipart/form-data` `file`)
