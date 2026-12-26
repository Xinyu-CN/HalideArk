FROM golang:1.27-bookworm AS builder

RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential \
    pkg-config \
    libvips-dev \
    libheif-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ ./
RUN CGO_ENABLED=1 CGO_CFLAGS_ALLOW='-Xpreprocessor' \
    go build -trimpath -o /out/luminavault-server ./cmd/server

FROM debian:bookworm-slim AS runtime

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    libvips42 \
    libheif1 \
    ffmpeg \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=builder /out/luminavault-server /app/luminavault-server
COPY contracts/schema.sql /app/contracts/schema.sql

RUN mkdir -p /data/storage/local-primary /data/cache/derivatives /data/cache/share-lru /data/tmp

ENV HTTP_ADDR=:8080 \
    SCHEMA_SQL_PATH=/app/contracts/schema.sql \
    LOCAL_STORAGE_ROOT=/data/storage/local-primary \
    DERIVATIVE_CACHE_DIR=/data/cache/derivatives \
    SHARE_LRU_DIR=/data/cache/share-lru \
    UPLOAD_TMP_DIR=/data/tmp

EXPOSE 8080
CMD ["/app/luminavault-server"]
