# LuminaVault Engineering Contract (AGENTS.md)

This file is the frozen Phase 0 engineering contract for LuminaVault, a personal photography gallery and multi-storage media asset management system supporting static photos, iPhone Live Photos, and standalone videos.

Every worker, subagent, and worktree must follow every rule below without exception.

## 1. Architecture Lock and Headless API Boundary

- Backend: Golang 1.23+ (`chi/v5`, `pgx/v5`, `libvips` via CGo, `ffmpeg`/`ffprobe`, AWS SDK Go v2, `zeebo/blake3`, `klauspost/reedsolomon`).
- Database: PostgreSQL 17 with `ltree` and `JSONB` GIN indexes. Redis is prohibited; share tokens, rate limiting, and hot metadata use concurrent-safe Go in-memory caches, and dynamic share watermarked derivatives use a bounded Go on-disk LRU cache.
- Frontend: Next.js App Router, TypeScript `strict: true`.
- Headless boundary rules (for future native Swift/SwiftUI iOS client parity):
  1. Next.js must never connect to PostgreSQL directly.
  2. Next.js Server Actions and Route Handlers must never contain business logic, storage I/O, or media processing code. `next.config.ts` may only proxy `/api/v1/:path*` to the Go backend.
  3. 100% of business capability is exposed by the Go backend under `/api/v1/...` matching `contracts/openapi.yaml` (OpenAPI 3.1, compatible with `swift-openapi-generator`).
  4. Single-admin personal mode only. Initialize the sole administrator from `ADMIN_USERNAME` and `ADMIN_PASSWORD`. Never add user registration, email verification, or multi-tenant SaaS logic.
  5. Dual-mode authentication: Go auth middleware must accept both `Authorization: Bearer <access_token>` (with `/api/v1/auth/refresh`) and Web `HttpOnly` cookies (`lv_access_token`, `lv_refresh_token`).
  6. Supported formats: `JPG`, `PNG`, `WebP`, `AVIF`, `HEIC`, `HEIF`, `DNG`, common RAW embedded previews, iPhone Live Photo (`HEIC/JPG + MOV`), and standalone video (`MP4/MOV`). Provide `BLAKE3` instant precheck (`POST /api/v1/assets/precheck`) and streaming upload.

## 2. UI Visual Redlines (Noir Monochrome System)

- Allowed UI library whitelist ONLY:
  - `shadcn/ui` (Radix Primitives + Lucide Icons)
  - `react-photo-album` (uncropped justified/masonry layout preserving original aspect ratio)
  - `photoswipe` v5 (fullscreen gesture zoom darkroom lightbox with custom video and Live Photo slides)
  - Utility packages strictly needed for rendering/protocol (`next-themes`, `thumbhash`, `hash-wasm` or `blake3` browser hashing, `clsx`, `tailwind-merge`, `class-variance-authority`).
  - No other UI component library is allowed.
- Radius: Global `--radius: 0.75rem` (`12px`). Inner thumbnails, buttons, inputs, cards, and dialogs scale proportionally.
- Theme: Pure neutral `Zinc` three-tier monochrome system. Default Dark Mode (Darkroom) with a topbar toggle to Light Mode (Exhibition Gallery):
  - Dark Mode: page `#09090b`, sidebar/topbar `#0c0c0e`, card `#141417`, border `#27272a`, primary button `#fafafa` background / `#09090b` text.
  - Light Mode: page `#ffffff`, sidebar/topbar `#fafafa`, card `#f4f4f5`, border `#e4e4e7`, primary button `#09090b` background / `#fafafa` text.
- Color ban: Except for multi-storage replica health status dots/badges (`HEALTHY` emerald, `SYNCING` amber, anomaly/error rose), colored buttons, `bg-gradient-*` backgrounds, colored glow shadows, and decorative glassmorphism are strictly prohibited.
- No custom wild component CSS: all folder trees, breadcrumbs, dialogs, sheets, tables, switches, dropdowns, and command search must be composed from `src/components/ui/` `shadcn/ui` primitives.

## 3. Copy and Typography Rules (Zero Emoji)

- Zero emojis anywhere in the repository: UI copy, logs, code comments, commit messages, API messages, and documentation.
- Keep error messages brief, direct, and factual declarative sentences.
- Apply `tabular-nums` to every numeric value: file sizes, video durations, replica counts, shutter speed, aperture, focal length, ISO, counts, and timestamps.

## 4. Storage, Traffic Isolation, and Media Rules

- Logical-to-physical model: 1 `Asset` maps to N `AssetReplica` records. Live Photos store both `PRIMARY` and `LIVE_VIDEO` component replicas.
- Physical path preservation: upload files into `<endpoint_root>/<original_relative_dir>/<filename>`. Only append a 4-character BLAKE3 hex suffix (`name_a8f3.ext`) when the target path already exists with different content hash. Keep Live Photo pairs aligned with the same suffix.
- Original photos and raw videos are strictly private by default. Never publicly reverse-proxy originals without authorization. When authorized, `s3` and `alist` return short-lived 302 presigned/direct URLs (preserving `HTTP Range`), and `local` streams via `http.ServeContent` (`HTTP 206 Partial Content`).
- Public Edge `s3` endpoint holds only compressed watermarked previews and video/Live Photo cover thumbnails for public galleries.
- Only private-share dynamic blind-watermarked image derivatives are synthesized and reverse-proxied through Go with bounded on-disk LRU caching.
- Videos are never transcoded and never have frame watermarks burned in. Extract metadata via `ffprobe` and poster frame via `ffmpeg`.
- All compressed photo derivatives and watermarked previews must preserve ICC profile (Display P3 / AdobeRGB) while physically stripping GPS coordinates and camera/lens serial numbers from output headers.
- PostgreSQL `ltree` safety: `ltree` labels accept only ASCII `[A-Za-z0-9_]`. Store exact Unicode folder names in `folders.name` and `folders.display_path`, and store deterministic ASCII node labels in `folders.tree_path` (e.g., `root.f_a1b2c3d4.f_e5f60718`).

## 5. Worktree File Ownership (No Cross-Boundary Edits)

- Phase 0 frozen (`main`): `AGENTS.md`, `contracts/**`, `backend/go.mod`, `backend/go.sum`, `backend/tools/**`, `backend/internal/domain/**`.
- Worktree B1 (`feat/media-watermark`): `backend/internal/mediapipe/**`, `backend/internal/watermark/**` only.
- Worktree B2 (`feat/storage-engine`): `backend/internal/storage/**`, `backend/internal/scrubber/**` only.
- Subagent Lane A (`feat/backend-api`): `backend/cmd/**`, `backend/internal/{config,auth,repo,service,api,cache}/**` only.
- Subagent Lane C (`feat/frontend-web`): `frontend/**` only.
- Phase 3 integration (`main`): `deploy/**`, `backend/Dockerfile`, `frontend/Dockerfile`, `.env.example`, and final wiring in `backend/cmd/server/main.go`.

Do not modify `backend/go.mod` or `backend/go.sum` inside B1, B2, or Lane A unless strictly required and approved.

## 6. Build Environment Notes

- On macOS Homebrew, `pkg-config --cflags vips` requires keg-only `libarchive` in `PKG_CONFIG_PATH` and emits `-Xpreprocessor` flags in some setups. Always run Go commands with `PKG_CONFIG_PATH="/opt/homebrew/opt/libarchive/lib/pkgconfig:/opt/homebrew/lib/pkgconfig:/opt/homebrew/share/pkgconfig" CGO_CFLAGS_ALLOW='-Xpreprocessor'`.
- In isolated/sandboxed runs, set `GOMODCACHE="/Users/xinyu/Gallery/.gomodcache" GOCACHE="$PWD/.gocache" GOTMPDIR="$PWD/.gotmp"` (create `.gocache` and `.gotmp` first with `mkdir -p`).

## 7. Git Commit Discipline

- Commit once per completed cohesive feature (no WIP/typo micro-commits), keeping history concise and clean.
- Use Conventional Commit prefixes (`chore`, `feat`, `fix`) and zero emojis in commit messages.

