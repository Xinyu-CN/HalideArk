# HalideArk

[English](./README.md) | [简体中文](./README.zh-CN.md)

HalideArk 是一款面向个人摄影师的自托管暗房画廊与多存储影像资产管理系统，统一管理**静态照片、iPhone Live Photo 实况照片与独立视频**。

系统遵循严格的无头（Headless）架构边界：100% 业务能力由 Golang 后端通过 OpenAPI 3.1 REST 接口（`contracts/openapi.yaml`）暴露，同时驱动内置的 Next.js Web 客户端与原生 Swift 6 / SwiftUI iPhone 客户端（`ios/HalideArkApp`）。

## 核心特性

- **全格式影像管线**：支持 `JPG`、`PNG`、`WebP`、`AVIF`、`HEIC`、`HEIF`、`DNG` 及常见 RAW 嵌入预览、iPhone Live Photo（`HEIC/JPG + MOV`）以及独立视频（`MP4`/`MOV`）。
- **Live Photo 双轨自动配对**：优先读取 Apple `ContentIdentifier` / `MediaGroupUUID` 元数据精确配对，也支持显式 `live_photo_pair_key` 及同目录同主名短视频（`<= 5s`）兜底归并，绝不误合并独立长视频。
- **视频零转码直看**：入库仅调用 `ffprobe` 提取元数据与 `ffmpeg` 秒级抽取高清封面帧；原始视频与实况动态短片通过 `s3`/`alist` 短时效 302 预签名直链或本地 `http.ServeContent`（`HTTP 206 Partial Content` Range 拖拽）直接输出。
- **多存储统一驱动**：
  - `local`：本地磁盘或 NAS NFS/SMB 挂载目录。
  - `s3`：S3 兼容对象存储（Cloudflare R2、阿里云 OSS、腾讯云 COS、AWS S3、MinIO）。
  - `alist`：原生对接 OpenList / AList REST API（`/api/auth/login`、`/api/fs/put`、`/api/fs/get`、`/api/fs/list`、`/api/fs/remove`），并内置标准 WebDAV 自动回退。
- **可读物理路径与防覆盖策略**：严格保留 `<endpoint_root>/<原始相对目录>/<原文件名>`；仅在目标路径已存在且 `BLAKE3` 内容哈希不同时追加 4 位短哈希（如 `DSC04821_a8f3.JPG`），并确保 Live Photo 配对组件后缀对齐。
- **双层存活巡检与跨副本一键自愈**：
  - 第一层（轻量元数据巡检）：定时并发校验所有副本存在性与字节体积。
  - 第二层（流式深度 `BLAKE3` 巡检）：使用固定缓冲区流式计算哈希（数 GB 大视频恒定低内存占用），精准识别网盘同体积静默替换（`HASH_CORRUPTED`）。
  - 一键修复按 `read_priority` 从存活健康副本流式读取并通过哈希校验后补传至异常节点。
- **严格流量隔离与明暗双水印**：
  - 无水印原片与原始视频默认严格私有；公开画廊支持绑定独立 Public Edge `s3` 加速池。
  - 所有压缩派生图保留 Display P3 / AdobeRGB ICC 色域配置，并物理剥离 GPS 坐标与相机/镜头序列号。
  - 显式明水印按图像长边比例自适应缩放，并根据目标角落亮度自动切换深浅透明度。
  - 纯 Go 实现的 **DWT-DCT + Reed-Solomon 频域盲水印**（`PSNR >= 38 dB`）可抗 `JPEG Q=70`、`WebP Q=75`、缩放与边缘裁剪，支持在后台 `/studio/watermark-trace` 无原图盲提取 `share_code` 并关联访问日志。
- **多级目录树与多维联合检索**：基于 PostgreSQL 17 `ltree`（ASCII 确定性节点路径 + 精确 Unicode 显示名）与 `JSONB` GIN 索引，支持目录子树、媒体类型、上传源（`upload_source`）、器材/焦段/ISO/时间范围与多标签交集筛选，并支持上传时自动折叠 `DCIM`、`100MEDIA`、`100APPLE`、`PRIVATE/M4ROOT/CLIP` 等相机空壳目录。
- **Noir 黑白灰暗房界面**：纯中性 `Zinc` 三层色阶（全局 `--radius: 0.75rem`，默认暗房深色，支持一键切换展厅浅色）、`react-photo-album` 100% 无裁切原始画幅排版、`ThumbHash` 模糊占位、`photoswipe` v5 暗房灯箱与全站 `tabular-nums` 等宽数字。
- **存储池原位增量扫描纳管**：通过 SMB/NFS、`rclone` 或网盘客户端直接向 `local`、`s3`、`alist`/WebDAV 存储池拷贝文件后，在后台一键触发增量扫描，按路径与体积 `O(1)` 跳过历史文件、原位纳管新文件（不搬移/重写原文件）、自动配对 Live Photo，并支持横向备份到其他策略池或将缩略图计算卸载给远程 Agent。
- **直连多存储采集与算力节点（`halideark-agent`）**：将独立守护进程部署在 NAS 或采集服务器上，通过控制面接口 `/api/v1/agent/bootstrap` 获取存储端点配置后**直连全部目标存储上传原片**（不绕行主站带宽），并在节点本地完成 `600px` 缩略图、`2048px` 预览图、`ThumbHash` 与 `ffmpeg` 视频封面提取以减轻主站 CPU 负担，内置持久化断点续传账本（`--state-file`）与后台分布式缩略图任务队列消费能力。
- **原生 SwiftUI iPhone 客户端（`ios/HalideArkApp`）**：100% Apple 原生 Swift 6 架构（开启 `SWIFT_STRICT_CONCURRENCY: complete`，iOS 17.0+，零第三方 UI 库），与 Web 端统一 `12pt` 连续曲率圆角 Noir 暗房视觉体系：
  - **Keychain 鉴权与单飞并发续期**：凭据仅存系统 `Keychain`（严禁明文存 `UserDefaults`），内置 `TokenRefreshActor` 并发锁，多路请求同时遇到 `401` 时仅触发一次 `/api/v1/auth/refresh` 轮换令牌并无感重放原请求。
  - **`PhotoKit` 无损原片与断点续传队列**：通过 `PHAssetResourceManager` 直接流式读取 `HEIC`/`JPG`/`Apple ProRAW (.DNG)`、Live Photo 原生双流（`.photo` + `.pairedVideo` `.MOV` 及 `ContentIdentifier`）和 4K 视频原始字节（严禁经 `UIImage` 重编码）；纯 Swift 流式 `BLAKE3` 哈希批量秒传预检（`/api/v1/assets/precheck`），`>= 16 MB` 大文件自动走分片断点续传（`/api/v1/assets/upload-sessions`），基于 `SwiftData` 持久化队列与已同步相簿索引，支持 Wi-Fi 增量相簿备份与 `BGProcessingTask` 后台传输。
  - **暗房看图器与移动端治理**：支持顶栏一键切换 **`2K 快速预览 ⇄ 无损原片`** 与 `4.0x` 双指放大验焦、Live Photo 长按触觉反馈实况播放、`AVPlayer` 零转码 HMAC 签名流（`/api/v1/assets/{assetId}/signed-url` -> `/api/v1/media/stream/{assetId}` 严格 `HTTP 206 Partial Content`）、上滑 EXIF 与多存储副本面板、快捷创建加密/盲水印分享并唤起系统 `ShareLink`、一键轻量/深度 `BLAKE3` 巡检自愈与随身盲水印溯源提取。

## 直连存储 Agent 使用示例

先在后台 `/studio/storage` 签发机器令牌，再运行 `halideark-agent`（或使用 `backend/Dockerfile.agent` 构建容器）：

```bash
# 一次性断点续传递归目录直传（直写全部目标存储 + 本地压缩派生图）
halideark-agent push \
  --server http://halideark.local:8080 \
  --token ha_agt_xxx \
  --source "Sony A7M4 Card 1" \
  --state-file ./ingest-state.json \
  --flatten-camera-dirs \
  /mnt/sdcard/2026-trip

# 常驻监听收件箱目录 + 消费主站卸载的缩略图计算任务
halideark-agent daemon \
  --server http://halideark.local:8080 \
  --token ha_agt_xxx \
  --watch-dir /mnt/incoming \
  --settle-seconds 15 \
  --compute-worker
```

如果本地/NAS 存储在 Agent 宿主机上的挂载路径与主站不同，可通过可重复参数 `--local-mount <端点名或ID>=/agent/mount/path` 进行映射。

## 系统架构

```mermaid
flowchart LR
    Web["Next.js Web 前端 (App Router)"] -->|/api/v1 代理| API["Go 后端 (chi/v5 + pgx/v5)"]
    IOS["原生 SwiftUI iOS 客户端 (HalideArkApp)"] -->|/api/v1 Bearer JWT + HMAC 签名流| API
    API --> PG["PostgreSQL 17 (ltree + JSONB GIN)"]
    API --> Mem["Go 进程内 TTL 缓存与限流"]
    API --> LRU["磁盘 LRU 动态水印缓存"]
    API --> Media["libvips + ffmpeg/ffprobe + DWT-DCT"]
    API --> Local["Local / NAS 存储"]
    API --> S3["S3 / R2 / OSS / MinIO"]
    API --> AList["OpenList / AList / WebDAV"]
```

系统不依赖 Redis；鉴权同时支持 `Authorization: Bearer <access_token>`（含 `/api/v1/auth/refresh`）与 Web `HttpOnly` Cookie（`lv_access_token`、`lv_refresh_token`）。

## 目录结构

```text
.
├── AGENTS.md                 # 工程契约与架构边界规范
├── contracts/
│   ├── schema.sql            # 幂等 PostgreSQL 17 DDL
│   └── openapi.yaml          # OpenAPI 3.1 接口规范
├── backend/
│   ├── cmd/
│   │   ├── server/           # Go 服务端入口
│   │   └── agent/            # 直连多存储采集与分布式算力节点 CLI
│   ├── internal/
│   │   ├── domain/           # 共享领域模型与核心接口
│   │   ├── watermark/        # DWT-DCT + Reed-Solomon 盲水印引擎
│   │   ├── mediapipe/        # libvips 压缩管线、ThumbHash、ffprobe/ffmpeg、Live Photo 配对
│   │   ├── storage/          # local、s3、alist/WebDAV 驱动、路径解析、异步多副本复制
│   │   ├── scrubber/         # 双层完整性巡检与流式自愈器
│   │   ├── auth/             # 单管理员 bcrypt、双模式 JWT/Cookie 与 jti 单次轮换
│   │   ├── cache/            # 内存 TTL 缓存、滑动窗口限流、有界磁盘 LRU
│   │   ├── repo/             # PostgreSQL 17 仓储层、upload_sessions 与自动迁移
│   │   ├── service/          # 分片续传、HMAC 签名 AVPlayer 流、分享、存储治理、扫描与 Agent
│   │   └── api/              # chi/v5 REST 路由处理器
│   ├── tests/
│   │   └── ios_docking_test.go # 移动端全链路对接集成测试（PG17 + libvips + ffmpeg + 盲水印）
│   ├── Dockerfile
│   └── Dockerfile.agent
├── ios/
│   ├── project.yml           # XcodeGen 工程配置（iOS 17.0+，Swift 6）
│   ├── Package.swift         # SwiftPM HalideArkCore 模块，支持 macOS/CI 运行 XCTest
│   ├── HalideArkApp.xcodeproj/ # 由 XcodeGen 生成，可直接在 Xcode 打开运行
│   ├── Contracts/            # BACKEND_DOCKING_SPEC.md 与 openapi.snapshot.yaml
│   ├── HalideArkApp/
│   │   ├── App/              # HalideArkApp 入口与 AppSessionViewModel
│   │   ├── Shared/           # Codable Sendable DTO、协议与 NoirTheme
│   │   ├── Core/             # Keychain、流式 BLAKE3、ThumbHash、磁盘缓存、TokenRefreshActor、PhotoKit/SwiftData 上传队列
│   │   └── Features/         # 4 栏 Noir 原生界面、暗房看图器、分享/巡检/盲水印溯源界面
│   └── HalideArkAppTests/    # CoreEngineTests（BLAKE3 向量、401 并发续期、分片续传、真机/真后端联调）
├── frontend/
│   ├── src/app/              # 公开画廊、相册页、分享页、登录页、后台三栏工作台
│   ├── src/components/       # shadcn/ui 原语、PhotoWall、DarkroomLightbox 与工作台组件
│   ├── src/lib/              # 强类型 OpenAPI 客户端、浏览器端 BLAKE3 哈希与格式化工具
│   └── Dockerfile
└── deploy/
    └── docker-compose.yml    # PostgreSQL 17 + backend + frontend 一键编排
```

## Docker Compose 快速启动

1. 复制 `.env.example` 为 `.env` 并设置强密码与 `JWT_SECRET`（至少 16 字符，生产环境建议 32 字符以上随机串）：

```bash
cp .env.example .env
```

2. 构建并启动服务：

```bash
docker compose -f deploy/docker-compose.yml up -d --build
```

3. 访问入口：
   - 公开画廊：`http://localhost:3000/`
   - 后台工作台：`http://localhost:3000/studio`
   - 健康检查：`http://localhost:8080/api/v1/health`

## 本地开发

### 环境依赖

- Go 1.23+（当前模块在 Go 1.27 下验证）
- `pkg-config`、`libvips`（含 `libheif` / `libraw`）、`ffmpeg`、`ffprobe`
- Node.js 22+ 与 npm
- PostgreSQL 17（需启用 `ltree` 扩展）

### macOS Homebrew 构建环境变量

`pkg-config --cflags vips` 依赖 keg-only 的 `libarchive` 并可能输出 `-Xpreprocessor`：

```bash
export PKG_CONFIG_PATH="/opt/homebrew/opt/libarchive/lib/pkgconfig:/opt/homebrew/lib/pkgconfig:/opt/homebrew/share/pkgconfig"
export CGO_CFLAGS_ALLOW='-Xpreprocessor'
```

### 运行后端测试与服务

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

### 运行前端类型检查、构建与开发服务

```bash
cd frontend
npm ci
npx tsc --noEmit
npm run build
BACKEND_INTERNAL_URL="http://127.0.0.1:8080" npm run dev
```

### 构建与测试原生 iOS 客户端（`ios/HalideArkApp`）

可直接使用 Xcode 16+ 打开 `ios/HalideArkApp.xcodeproj` 运行（或通过 `xcodegen generate` 重新生成）。服务端默认监听 `HTTP_ADDR=0.0.0.0:8080`，同时兼容本机 Simulator（`http://127.0.0.1:8080`）与局域网 iPhone 真机直连：

```bash
cd ios
# 如修改了 project.yml，重新生成 Xcode 工程
xcodegen generate

# 运行 Swift 6 核心单元测试（BLAKE3 官方向量、ThumbHash、并发 401 单飞刷新、分片续传）
swift test

# 可选：连接本地运行中的 Go + PostgreSQL 17 后端执行真实跨工程联调测试
HALIDEARK_LIVE_SERVER_URL="http://127.0.0.1:8080" \
HALIDEARK_LIVE_ADMIN_USER="admin" \
HALIDEARK_LIVE_ADMIN_PASS="change-me" \
swift test

# 命令行编译 iOS Simulator 目标
xcodebuild -project HalideArkApp.xcodeproj -target HalideArkApp -sdk iphonesimulator build
```

## 安全设计说明

- 仅面向个人单管理员模式，不含多用户注册、邮箱验证或 SaaS 多租户逻辑。
- 原片与原始视频默认严格私有，仅在管理员已登录或相册/分享显式开启 `allow_original` 时按权限放行。
- 公开预览图与分享派生图默认物理剥离 GPS 与机身/镜头序列号，同时保留 ICC 色域配置。
- 登录与分享密码解锁均内置滑动窗口内存限流防护。

## 许可

Copyright (C) 2026 Xinyu-CN

HalideArk 基于 **GNU Affero General Public License v3.0（AGPL-3.0）** 开源协议发布，完整条款请参阅根目录 [LICENSE](./LICENSE)。
