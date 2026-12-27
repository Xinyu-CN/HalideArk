# HalideArk

[English](./README.md) | [简体中文](./README.zh-CN.md)

HalideArk is a self-hosted personal photography darkroom gallery and multi-storage media asset archive supporting static photos, iPhone Live Photos, and standalone videos.

It exposes 100% of its capabilities through a headless RESTful OpenAPI 3.1 backend (`contracts/openapi.yaml`) powering both the bundled Next.js Web client and the native Swift 6 / SwiftUI iPhone client (`ios/HalideArkApp`).

## Key Capabilities

- **Unified Media Pipeline**: Handles `JPG`, `PNG`, `WebP`, `AVIF`, `HEIC`, `HEIF`, `DNG`/RAW embedded previews, iPhone Live Photos (`HEIC/JPG + MOV`), and standalone videos (`MP4`/`MOV`).
- **Dual-Track Live Photo Pairing**: Automatically merges pairs by Apple `ContentIdentifier` metadata UUID, explicit `live_photo_pair_key`, or same-directory same-stem matching for short clips (`<= 5s`) without touching standalone long videos.
- **Zero-Transcode Video Delivery**: Extracts metadata via `ffprobe` and poster frames via `ffmpeg`. Original videos and Live Photo motion clips stream via short-lived 302 presigned/direct URLs (`s3`/`alist`) or `http.ServeContent` (`local`, `HTTP 206 Partial Content`).
- **Multi-Storage Engine**:
  - `local`: Local disks or mounted NAS NFS/SMB directories.
  - `s3`: S3-compatible object storage (Cloudflare R2, Aliyun OSS, Tencent COS, AWS S3, MinIO).
  - `alist`: Native OpenList/AList REST API (`/api/auth/login`, `/api/fs/put`, `/api/fs/get`, `/api/fs/list`, `/api/fs/remove`) with automatic WebDAV fallback.
- **Human-Readable Physical Paths**: Preserves `<endpoint_root>/<original_relative_dir>/<filename>`, appending a 4-character `BLAKE3` hex suffix only when a conflicting file exists with different content (keeping Live Photo pairs aligned with the same suffix).
- **Dual-Layer Integrity Scrubber & One-Click Self-Heal**:
  - Layer 1 (lightweight metadata): periodic concurrent `Stat` / `HeadObject` / AList `fs/get` checking existence and exact byte size.
  - Layer 2 (deep `BLAKE3`): fixed-buffer streaming hash verification (`O(1)` memory even for multi-GB videos) to detect same-size silent corruption or cloud-drive replacement (`HASH_CORRUPTED`).
  - Cross-replica streaming heal automatically restores anomalous replicas from the highest-priority `HEALTHY` copy.
- **Traffic Isolation & Dual Watermarking**:
  - Originals remain private by default. Public galleries serve compressed previews via an optional Public Edge `s3` pool.
  - Compressed derivatives preserve Display P3 / AdobeRGB ICC profiles while physically stripping EXIF GPS coordinates and camera/lens serial numbers.
  - Adaptive corner visible watermark scales proportionally to image dimensions and adapts ink opacity to sampled corner luminance.
  - Pure Go **DWT-DCT + Reed-Solomon** frequency-domain blind watermark (`PSNR >= 38 dB`) survives `JPEG Q=70`, `WebP Q=75`, scaling, and cropping, enabling original-free leak tracing (`/studio/watermark-trace`).
- **Hierarchical Folders & Cross-Dimensional Search**: PostgreSQL 17 `ltree` directory tree with Unicode display names (safe ASCII `ltree` labels), `JSONB` GIN EXIF indexing, `upload_source` filtering, multi-tag intersection, and optional camera shell flattening (`DCIM`, `100MEDIA`, `100APPLE`, `PRIVATE/M4ROOT/CLIP`).
- **Noir Monochrome Interface**: Pure neutral `Zinc` three-tier design system (`--radius: 0.75rem`, Darkroom Dark default + Exhibition Gallery Light toggle), `react-photo-album` uncropped layout, `ThumbHash` instant placeholders, `photoswipe` v5 lightbox with Live Photo and video slides, and `tabular-nums` typography.
- **In-Place Storage Scan & Adopt**: Drop files directly into any `local`, `s3`, or `alist`/WebDAV pool (via SMB/NFS, `rclone`, or client tools), then trigger an incremental scan to adopt new media in-place without moving originals, pair Live Photos, generate derivatives (or queue them for remote agents), and optionally replicate to peer pools.
- **Direct-Storage Compute & Ingest Agent (`halideark-agent`)**: Run `backend/cmd/agent` on a NAS or ingest workstation to pull endpoint configs from `/api/v1/agent/bootstrap`, upload raw media directly to all target storage pools (bypassing main-server bandwidth), compress `600px` thumbs / `2048px` previews / `ThumbHash` / `ffmpeg` video posters locally to offload main-server CPU, maintain a persistent resumable checkpoint journal (`--state-file`), and claim deferred compute tasks as a background worker.
- **Native SwiftUI iPhone Client (`ios/HalideArkApp`)**: Pure Apple native Swift 6 (`SWIFT_STRICT_CONCURRENCY: complete`, iOS 17.0+, zero third-party UI libraries) matching the Noir `12pt` continuous-corner Darkroom aesthetic:
  - **Keychain Auth & Single-Flight Refresh**: Stores tokens in iOS Keychain (never `UserDefaults`) with `TokenRefreshActor` coalescing concurrent `401` responses into a single `/api/v1/auth/refresh` rotation and replaying queued requests transparently.
  - **Lossless `PhotoKit` Upload Engine**: Streams original `HEIC`/`JPG`/`ProRAW DNG`, dual-stream Live Photos (`.photo` + `.pairedVideo` `.MOV` with `ContentIdentifier`), and 4K videos directly from `PHAssetResourceManager` (never re-encoding via `UIImage`), computes constant-memory streaming `BLAKE3` hashes for `/api/v1/assets/precheck`, uses chunked resumable `/api/v1/assets/upload-sessions` for `>= 16 MB` files, and persists tasks & synced `PHAsset` indices in `SwiftData` with incremental album backup and `BGProcessingTask`.
  - **Darkroom Viewer & Mobile Governance**: Instant `2K Preview ⇄ Lossless Original` switch with `4.0x` pinch zoom, Touch & Hold Live Photo playback with haptics, zero-transcode `AVPlayer` playback over HMAC-signed `HTTP 206 Partial Content` streams (`/api/v1/assets/{assetId}/signed-url` -> `/api/v1/media/stream/{assetId}`), swipe-up EXIF & multi-storage replica status sheet, native `ShareLink` creation, one-tap scrub/heal, and portable blind watermark leak tracing.

## Direct-Storage Agent (`halideark-agent`)

Issue a machine token in `/studio/storage`, then build or run `backend/Dockerfile.agent`:

```bash
# One-shot resumable recursive folder ingest (direct to all target pools + local compute)
halideark-agent push \
  --server http://halideark.local:8080 \
  --token ha_agt_xxx \
  --source "Sony A7M4 Card 1" \
  --state-file ./ingest-state.json \
  --flatten-camera-dirs \
  /mnt/sdcard/2026-trip

# Long-running inbox watcher + distributed derivative compute worker
halideark-agent daemon \
  --server http://halideark.local:8080 \
  --token ha_agt_xxx \
  --watch-dir /mnt/incoming \
  --settle-seconds 15 \
  --compute-worker
```

Pass `--local-mount <endpoint-name-or-id>=/agent/mount/path` when a local/NAS storage endpoint is mounted at a different directory on the agent host.

## Architecture

```mermaid
flowchart LR
    Web["Next.js Web Client (App Router)"] -->|/api/v1 proxy| API["Go Backend (chi/v5 + pgx/v5)"]
    IOS["Native SwiftUI iOS Client (HalideArkApp)"] -->|/api/v1 Bearer JWT + HMAC Streams| API
    API --> PG["PostgreSQL 17 (ltree + JSONB GIN)"]
    API --> Mem["Go In-Memory TTL & Rate Limiter"]
    API --> LRU["On-Disk LRU Watermark Cache"]
    API --> Media["libvips + ffmpeg/ffprobe + DWT-DCT"]
    API --> Local["Local / NAS Storage"]
    API --> S3["S3 / R2 / OSS / MinIO"]
    API --> AList["OpenList / AList / WebDAV"]
```

No Redis dependency is required. Authentication runs in dual mode supporting both `Authorization: Bearer <access_token>` (with `/api/v1/auth/refresh`) and Web `HttpOnly` cookies (`lv_access_token`, `lv_refresh_token`).

## Project Layout

```text
.
├── AGENTS.md                 # Engineering contract and architecture boundaries
├── contracts/
│   ├── schema.sql            # Idempotent PostgreSQL 17 DDL
│   └── openapi.yaml          # OpenAPI 3.1 contract (swift-openapi-generator compatible)
├── backend/
│   ├── cmd/
│   │   ├── server/           # Go API server entrypoint
│   │   └── agent/            # Direct-storage ingest & compute worker CLI
│   ├── internal/
│   │   ├── domain/           # Shared models and core interfaces
│   │   ├── watermark/        # DWT-DCT + Reed-Solomon blind watermark engine
│   │   ├── mediapipe/        # libvips derivatives, ThumbHash, ffprobe/ffmpeg, Live Photo pairer
│   │   ├── storage/          # local, s3, alist/WebDAV drivers, path resolver, async replicator
│   │   ├── scrubber/         # Dual-layer integrity scrubber and streaming healer
│   │   ├── auth/             # Single-admin bcrypt + JWT/cookie middleware with jti rotation
│   │   ├── cache/            # Concurrent TTL cache, rate limiter, bounded disk LRU
│   │   ├── repo/             # PostgreSQL 17 repositories, upload_sessions, and migrations
│   │   ├── service/          # Upload sessions, signed AVPlayer streams, shares, storage, scan, agent
│   │   └── api/              # chi/v5 REST handlers
│   ├── tests/
│   │   └── ios_docking_test.go # Full mobile E2E docking suite (PG17 + libvips + ffmpeg + DWT-DCT)
│   ├── Dockerfile
│   └── Dockerfile.agent
├── ios/
│   ├── project.yml           # XcodeGen project specification (iOS 17.0+, Swift 6)
│   ├── Package.swift         # SwiftPM HalideArkCore target for macOS/CI XCTest execution
│   ├── HalideArkApp.xcodeproj/ # Generated Xcode project ready to open and run
│   ├── Contracts/            # BACKEND_DOCKING_SPEC.md and openapi.snapshot.yaml
│   ├── HalideArkApp/
│   │   ├── App/              # HalideArkApp entrypoint and AppSessionViewModel
│   │   ├── Shared/           # Codable Sendable DTOs, protocols, NoirTheme
│   │   ├── Core/             # Keychain, streaming BLAKE3, ThumbHash, DiskLRU, TokenRefreshActor, PhotoKit/SwiftData upload queue
│   │   └── Features/         # 4-tab SwiftUI Noir views, Darkroom viewer, Share/Scrub/Watermark sheets
│   └── HalideArkAppTests/    # CoreEngineTests (BLAKE3 vectors, 401 rotation, resume, live docking)
├── frontend/
│   ├── src/app/              # Public gallery, albums, share pages, login, studio workbench
│   ├── src/components/       # shadcn/ui primitives, PhotoWall, DarkroomLightbox, studio panels
│   ├── src/lib/              # Typed OpenAPI client, browser BLAKE3 hashing, formatters
│   └── Dockerfile
└── deploy/
    └── docker-compose.yml    # PostgreSQL 17 + backend + frontend stack
```

## Quick Start (Docker Compose)

1. Copy `.env.example` to `.env` and set strong values for `POSTGRES_PASSWORD`, `ADMIN_PASSWORD`, and `JWT_SECRET` (minimum 16 characters; use 32+ random characters in production):

```bash
cp .env.example .env
```

2. Build and start the stack:

```bash
docker compose -f deploy/docker-compose.yml up -d --build
```

3. Open:
   - Public Gallery: `http://localhost:3000/`
   - Studio Workbench: `http://localhost:3000/studio`
   - Health Check: `http://localhost:8080/api/v1/health`

## Local Development

### Prerequisites

- Go 1.23+ (module tested on Go 1.27)
- `pkg-config`, `libvips` (with `libheif` / `libraw` support), `ffmpeg`, `ffprobe`
- Node.js 22+ and npm
- PostgreSQL 17 with `ltree` extension

### macOS Homebrew Note

`pkg-config --cflags vips` requires keg-only `libarchive` in `PKG_CONFIG_PATH` and may emit `-Xpreprocessor`:

```bash
export PKG_CONFIG_PATH="/opt/homebrew/opt/libarchive/lib/pkgconfig:/opt/homebrew/lib/pkgconfig:/opt/homebrew/share/pkgconfig"
export CGO_CFLAGS_ALLOW='-Xpreprocessor'
```

### Run Backend Tests & Server

```bash
cd backend
go vet ./...
go test -race ./...
DATABASE_URL="postgres://postgres:postgres@localhost:5432/halideark?sslmode=disable" \
ADMIN_USERNAME="admin" \
ADMIN_PASSWORD="change-me" \
JWT_SECRET="replace-with-32-char-random-secret" \
SCHEMA_SQL_PATH="../contracts/schema.sql" \
go run ./cmd/server
```

### Run Frontend Typecheck, Build & Dev Server

```bash
cd frontend
npm ci
npx tsc --noEmit
npm run build
BACKEND_INTERNAL_URL="http://127.0.0.1:8080" npm run dev
```

### Build & Test Native iOS Client (`ios/HalideArkApp`)

Open `ios/HalideArkApp.xcodeproj` directly in Xcode 16+ (or regenerate it from `ios/project.yml` with `xcodegen generate`), set your Server Base URL on first launch (`HTTP_ADDR=0.0.0.0:8080` supports both local Simulator `http://127.0.0.1:8080` and LAN iPhone devices):

```bash
cd ios
# Regenerate Xcode project from project.yml if needed
xcodegen generate

# Run Swift 6 unit tests (BLAKE3, ThumbHash, single-flight 401 refresh, chunked resume)
swift test

# Optional live docking test against a running Go backend
HALIDEARK_LIVE_SERVER_URL="http://127.0.0.1:8080" \
HALIDEARK_LIVE_ADMIN_USER="admin" \
HALIDEARK_LIVE_ADMIN_PASS="change-me" \
swift test

# Build iOS Simulator / Device targets from CLI
xcodebuild -project HalideArkApp.xcodeproj -target HalideArkApp -sdk iphonesimulator build
```

## Security Model

- Single-administrator personal archive mode; no public user registration or multi-tenant logic.
- Original photos and videos are never publicly reverse-proxied without explicit authorization (`is_public` album `allow_original` or unlocked share `allow_original`).
- Public previews and share images physically strip GPS coordinates and camera/lens serial metadata while retaining ICC color profiles.
- Share password brute-force and admin login attempts are protected by sliding-window in-memory rate limits.

## License

Copyright (C) 2026 Xinyu-CN

HalideArk is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)**. See [LICENSE](./LICENSE) for the full license text.
