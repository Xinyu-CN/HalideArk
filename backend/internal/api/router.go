// Package api exposes the HalideArk headless REST API under /api/v1 matching contracts/openapi.yaml.
package api

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/service"
)

// DefaultAPIVersion is reported by GET /api/v1/health.
const DefaultAPIVersion = "1.0.0"

// Dependencies holds everything needed to construct the HTTP router.
// Phase 3 populates service.Dependencies with concrete mediapipe, watermark, storage, and scrubber drivers.
type Dependencies struct {
	Service    service.Dependencies
	Services   *service.Services
	Version    string
	HealthPing func(ctx context.Context) error
}

type server struct {
	cfg        *config.Config
	svc        *service.Services
	tokens     *auth.Manager
	authMW     *auth.Middleware
	version    string
	healthPing func(ctx context.Context) error
}

// NewRouter builds the complete chi router mounted at /api/v1.
func NewRouter(deps Dependencies) http.Handler {
	svc := deps.Services
	if svc == nil {
		svc = service.NewServices(deps.Service)
	}
	cfg := deps.Service.Config
	if cfg == nil {
		cfg = &config.Config{}
	}
	version := deps.Version
	if version == "" {
		version = DefaultAPIVersion
	}
	pingFn := deps.HealthPing
	if pingFn == nil && deps.Service.Store != nil {
		pingFn = deps.Service.Store.Ping
	}
	s := &server{
		cfg:        cfg,
		svc:        svc,
		tokens:     deps.Service.Tokens,
		authMW:     &auth.Middleware{Tokens: deps.Service.Tokens, AllowedOrigins: cfg.PublicCORSOrigins},
		version:    version,
		healthPing: pingFn,
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)

	if len(cfg.PublicCORSOrigins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   cfg.PublicCORSOrigins,
			AllowedMethods:   []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", auth.ShareTokenHeader, "Range"},
			ExposedHeaders:   []string{"Content-Range", "Accept-Ranges", "Content-Length", "Content-Disposition", "X-Lumina-Cache"},
			AllowCredentials: true,
			MaxAge:           300,
		}))
	}

	r.Route("/api/v1", func(r chi.Router) {
		// Public health and auth entrypoints.
		r.Get("/health", s.handleHealth)
		r.Post("/auth/login", s.handleLogin)
		r.Post("/auth/refresh", s.handleRefresh)

		// Public gallery endpoints.
		r.Get("/public/gallery", s.handleGetPublicGallery)
		r.Get("/public/albums/{slug}", s.handleGetPublicAlbum)
		r.Get("/public/assets/{assetId}/thumb", s.handleGetPublicAssetThumb)
		r.Get("/public/assets/{assetId}/media", s.handleGetPublicAssetMedia)

		// Public share endpoints.
		r.Get("/public/shares/{token}", s.handleGetPublicShareInfo)
		r.Post("/public/shares/{token}/unlock", s.handleUnlockPublicShare)
		r.Get("/public/shares/{token}/assets", s.handleListPublicShareAssets)
		r.Get("/public/shares/{token}/assets/{assetId}/thumb", s.handleGetPublicShareAssetThumb)
		r.Get("/public/shares/{token}/assets/{assetId}/media", s.handleGetPublicShareAssetMedia)

		// Short-lived HMAC-signed media streams for iOS AVPlayer byte-range playback.
		r.Get("/media/stream/{assetId}", s.handleGetSignedMediaStream)
		r.Head("/media/stream/{assetId}", s.handleGetSignedMediaStream)

		// Authenticated administrator routes.
		r.Group(func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)

			r.Post("/auth/logout", s.handleLogout)
			r.Get("/auth/me", s.handleMe)

			// Storage management.
			r.Get("/storage/endpoints", s.handleListEndpoints)
			r.Post("/storage/endpoints", s.handleCreateEndpoint)
			r.Patch("/storage/endpoints/{endpointId}", s.handleUpdateEndpoint)
			r.Delete("/storage/endpoints/{endpointId}", s.handleDeleteEndpoint)
			r.Post("/storage/endpoints/{endpointId}/test", s.handleTestEndpoint)
			r.Get("/storage/policies", s.handleListPolicies)
			r.Post("/storage/policies", s.handleCreatePolicy)
			r.Patch("/storage/policies/{policyId}", s.handleUpdatePolicy)
			r.Delete("/storage/policies/{policyId}", s.handleDeletePolicy)
			r.Get("/storage/anomalies", s.handleListAnomalies)
			r.Get("/storage/scrub-jobs", s.handleListScrubJobs)
			r.Post("/storage/scrub-jobs", s.handleTriggerScrubJob)
			r.Post("/storage/heal", s.handleTriggerHealJob)
			r.Post("/storage/endpoints/{endpointId}/scan", s.handleTriggerStorageScan)
			r.Get("/storage/scan-jobs", s.handleListStorageScanJobs)
			r.Get("/agents", s.handleListAgents)
			r.Get("/agents/tokens", s.handleListAgentTokens)
			r.Post("/agents/tokens", s.handleCreateAgentToken)
			r.Delete("/agents/tokens/{tokenId}", s.handleRevokeAgentToken)

			// Folders and tags.
			r.Get("/folders/tree", s.handleGetFolderTree)
			r.Post("/folders", s.handleCreateFolder)
			r.Patch("/folders/{folderId}", s.handleRenameFolder)
			r.Delete("/folders/{folderId}", s.handleDeleteFolder)
			r.Post("/folders/{folderId}/tags", s.handleBatchTagFolder)
			r.Post("/folders/{folderId}/sync-physical", s.handleSyncFolderPhysical)
			r.Get("/upload-sources", s.handleListUploadSources)
			r.Get("/tags", s.handleListTags)
			r.Post("/tags", s.handleCreateTag)
			r.Delete("/tags/{tagId}", s.handleDeleteTag)

			// Assets and uploads.
			r.Post("/assets/precheck", s.handlePrecheckAssets)
			r.Post("/assets/upload-batches", s.handleCreateUploadBatch)
			r.Post("/assets/upload-batches/{batchId}/finalize", s.handleFinalizeUploadBatch)
			r.Post("/assets/upload-sessions", s.handleInitUploadSession)
			r.Get("/assets/upload-sessions/{sessionId}", s.handleGetUploadSession)
			r.Put("/assets/upload-sessions/{sessionId}/parts/{partNumber}", s.handlePutUploadSessionPart)
			r.Post("/assets/upload-sessions/{sessionId}/complete", s.handleCompleteUploadSession)
			r.Post("/assets/upload", s.handleUploadAsset)
			r.Get("/assets", s.handleListAssets)
			r.Post("/assets/batch-tags", s.handleBatchTagAssets)
			r.Post("/assets/batch-update", s.handleBatchUpdateAssets)
			r.Get("/assets/{assetId}", s.handleGetAsset)
			r.Patch("/assets/{assetId}", s.handleUpdateAsset)
			r.Delete("/assets/{assetId}", s.handleDeleteAsset)
			r.Get("/assets/{assetId}/thumb", s.handleGetAssetThumb)
			r.Get("/assets/{assetId}/media", s.handleGetAssetMedia)
			r.Get("/assets/{assetId}/signed-url", s.handleMintSignedMediaURL)

			// Albums.
			r.Get("/albums", s.handleListAlbums)
			r.Post("/albums", s.handleCreateAlbum)
			r.Get("/albums/{albumId}", s.handleGetAlbum)
			r.Patch("/albums/{albumId}", s.handleUpdateAlbum)
			r.Delete("/albums/{albumId}", s.handleDeleteAlbum)
			r.Post("/albums/{albumId}/items", s.handleAddAlbumItems)
			r.Delete("/albums/{albumId}/items", s.handleRemoveAlbumItems)

			// Shares.
			r.Get("/shares", s.handleListShares)
			r.Post("/shares", s.handleCreateShare)
			r.Get("/shares/{shareId}", s.handleGetShareDetail)
			r.Patch("/shares/{shareId}", s.handleUpdateShare)
			r.Delete("/shares/{shareId}", s.handleDeleteShare)

			// Blind watermark traceability.
			r.Post("/watermark/extract", s.handleExtractWatermark)
		})

		// Authenticated direct-storage agent control-plane routes.
		r.Group(func(r chi.Router) {
			r.Use(s.requireAgentAuth)

			r.Get("/agent/bootstrap", s.handleAgentBootstrap)
			r.Post("/agent/heartbeat", s.handleAgentHeartbeat)
			r.Post("/agent/precheck", s.handleAgentPrecheck)
			r.Post("/agent/ingest-commit", s.handleAgentIngestCommit)
			r.Post("/agent/tasks/claim", s.handleAgentClaimTask)
			r.Post("/agent/tasks/{taskId}/complete", s.handleAgentCompleteTask)
		})
	})
	return r
}
