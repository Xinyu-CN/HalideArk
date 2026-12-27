package service

import (
	"context"
	"time"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
)

// Store is the full persistence contract consumed by the service layer and implemented by *repo.Store.
type Store interface {
	Ping(ctx context.Context) error

	// Admin auth
	GetAdminByUsername(ctx context.Context, username string) (*domain.AdminUser, error)
	GetAdminByID(ctx context.Context, id string) (*domain.AdminUser, error)
	UpdateAdminLastLogin(ctx context.Context, id string, at time.Time) error
	BumpRefreshTokenVersion(ctx context.Context, id string) error

	// Storage endpoints, policies, replicas, scrub jobs
	ListEndpoints(ctx context.Context) ([]domain.StorageEndpoint, error)
	GetEndpoint(ctx context.Context, id string) (*domain.StorageEndpoint, error)
	GetPublicEdgeEndpoint(ctx context.Context) (*domain.StorageEndpoint, error)
	CreateEndpoint(ctx context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error)
	UpdateEndpoint(ctx context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error)
	DeleteEndpoint(ctx context.Context, id string) error
	UpdateEndpointStatus(ctx context.Context, id string, status domain.EndpointStatus, lastErr *string, testedAt time.Time) error

	ListPolicies(ctx context.Context) ([]domain.StoragePolicy, error)
	GetPolicy(ctx context.Context, id string) (*domain.StoragePolicy, error)
	GetDefaultPolicy(ctx context.Context) (*domain.StoragePolicy, error)
	CreatePolicy(ctx context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error)
	UpdatePolicy(ctx context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error)
	DeletePolicy(ctx context.Context, id string) error

	UpsertReplica(ctx context.Context, r domain.AssetReplica) (*domain.AssetReplica, error)
	UpdateReplicaStatusByKey(ctx context.Context, assetID, endpointID string, component domain.ComponentType, status domain.ReplicaStatus, actualSize *int64, errMsg string) error
	UpdateReplicaScrubStatus(ctx context.Context, replicaID string, status domain.ReplicaStatus, actualSize *int64, deepCheck bool, errMsg string) error
	UpdateReplicaPath(ctx context.Context, replicaID, newRelPath string) error
	ListAnomalies(ctx context.Context, endpointID *string, status *domain.ReplicaStatus) ([]domain.AssetReplica, error)
	ListReplicasForScrub(ctx context.Context, endpointID *string) ([]domain.ScrubReplicaTarget, error)
	ListReplicasForHeal(ctx context.Context, replicaIDs []string, endpointID *string) ([]domain.AssetReplica, error)
	ListReplicasByAsset(ctx context.Context, assetID string) ([]domain.AssetReplica, error)
	LookupStoragePathHash(ctx context.Context, endpointID, relPath string) (string, bool, error)

	CreateScrubJob(ctx context.Context, j domain.ScrubJob) (*domain.ScrubJob, error)
	UpdateScrubJob(ctx context.Context, j domain.ScrubJob) error
	ListScrubJobs(ctx context.Context, limit int) ([]domain.ScrubJob, error)

	// Folders and tags
	ListFolders(ctx context.Context) ([]domain.Folder, error)
	GetFolder(ctx context.Context, id string) (*domain.Folder, error)
	GetFolderByDisplayPath(ctx context.Context, displayPath string) (*domain.Folder, error)
	GetFolderTree(ctx context.Context) ([]*domain.FolderNode, error)
	EnsureFolderPath(ctx context.Context, rawPath string) (*domain.Folder, error)
	CreateFolder(ctx context.Context, rawPath string) (*domain.FolderNode, error)
	RenameFolder(ctx context.Context, folderID, rawName string) (*domain.FolderNode, error)
	DeleteFolder(ctx context.Context, folderID string) error
	BatchTagSubtree(ctx context.Context, folderID string, addTags, removeTags []string) (int, error)
	ListSubtreeAssets(ctx context.Context, folderID string) ([]domain.Asset, error)

	ListTags(ctx context.Context) ([]domain.Tag, error)
	CreateTag(ctx context.Context, rawName string) (*domain.Tag, error)
	DeleteTag(ctx context.Context, tagID string) error

	// Upload batches and assets
	CreateUploadBatch(ctx context.Context, b domain.UploadBatch) (*domain.UploadBatch, error)
	GetUploadBatch(ctx context.Context, batchID string) (*domain.UploadBatch, error)
	IncrementUploadBatchFiles(ctx context.Context, batchID string, filesDelta, pairedDelta int) error
	FinalizeUploadBatch(ctx context.Context, batchID, status string, pairedCount int, finalizedAt *time.Time) (*domain.UploadBatch, error)
	ListBatchAssets(ctx context.Context, batchID string) ([]domain.Asset, error)

	PrecheckBlake3(ctx context.Context, hashes []string) (map[string]string, error)
	CreateAsset(ctx context.Context, a domain.Asset) (*domain.Asset, error)
	GetAsset(ctx context.Context, assetID string) (*domain.Asset, error)
	GetAssetByPrimaryBlake3(ctx context.Context, hash string) (*domain.Asset, error)
	UpdateAsset(ctx context.Context, assetID string, in repo.UpdateAssetFields) (*domain.Asset, error)
	UpdateAssetDerivatives(ctx context.Context, assetID, thumbHash string, thumbReady, previewReady bool, width, height int, edgeURL, edgeThumbURL *string) error
	UpdateAssetEdgeURLs(ctx context.Context, assetID string, edgeURL, edgeThumbURL *string) error
	UpdateAssetRelPath(ctx context.Context, assetID string, component domain.ComponentType, newRelPath string) error
	PromoteAssetToLivePhoto(ctx context.Context, photoAssetID, motionAssetID string, durationMS *int, videoCodec *string, fps *float64) (*domain.Asset, error)
	DeleteAsset(ctx context.Context, assetID string) error
	ListUploadSources(ctx context.Context) ([]string, error)
	ListAssets(ctx context.Context, filter domain.AssetFilter) ([]domain.Asset, int, error)
	BatchTagAssets(ctx context.Context, assetIDs, addTags, removeTags []string) (int, error)
	BatchUpdateAssets(ctx context.Context, assetIDs []string, isPublic *bool, folderID *string, setFolder bool, uploadSource *string) (int, error)
	ListPublicGalleryAssets(ctx context.Context, mediaType *domain.MediaType, page, pageSize int) ([]domain.Asset, int, error)
	FindPublicAlbumForAsset(ctx context.Context, assetID, albumSlug string) (*domain.Album, error)

	// Albums and shares
	ListAlbums(ctx context.Context, onlyPublic bool) ([]domain.Album, error)
	GetAlbum(ctx context.Context, id string) (*domain.Album, error)
	GetAlbumBySlug(ctx context.Context, slug string, onlyPublic bool) (*domain.Album, error)
	CreateAlbum(ctx context.Context, in domain.Album) (*domain.Album, error)
	UpdateAlbum(ctx context.Context, in domain.Album) (*domain.Album, error)
	DeleteAlbum(ctx context.Context, id string) error
	AddAlbumItems(ctx context.Context, albumID string, assetIDs []string) (int, error)
	RemoveAlbumItems(ctx context.Context, albumID string, assetIDs []string) error
	ListAlbumAssets(ctx context.Context, albumID string) ([]domain.Asset, error)

	CreateShare(ctx context.Context, in domain.ShareLink, assetIDs []string) (*domain.ShareLink, error)
	ListShares(ctx context.Context) ([]domain.ShareLink, error)
	GetShareByID(ctx context.Context, id string) (*domain.ShareLink, error)
	GetShareByToken(ctx context.Context, token string) (*domain.ShareLink, error)
	GetShareByCode(ctx context.Context, code string) (*domain.ShareLink, error)
	UpdateShare(ctx context.Context, shareID string, in repo.UpdateShareFields) (*domain.ShareLink, error)
	DeleteShare(ctx context.Context, shareID string) error
	IncrementShareViewCount(ctx context.Context, shareID string) error
	IsAssetInShare(ctx context.Context, sh *domain.ShareLink, assetID string) (bool, error)
	ListShareAssets(ctx context.Context, sh *domain.ShareLink, subfolder *string, mediaType *domain.MediaType, page, pageSize int) ([]domain.Asset, int, []domain.SubfolderSummary, error)
	AppendShareAccessLog(ctx context.Context, entry domain.ShareAccessLog) error
	ListShareAccessLogs(ctx context.Context, shareID string, limit int) ([]domain.ShareAccessLog, error)
}

// AgentScanStore is an optional extension implemented by *repo.Store for in-place scanning
// and distributed direct-storage agent coordination.
type AgentScanStore interface {
	ListAgentNodes(ctx context.Context) ([]domain.AgentNode, error)
	UpsertAgentHeartbeat(ctx context.Context, node domain.AgentNode) (*domain.AgentNode, error)
	CreateAgentToken(ctx context.Context, name, prefix, hash string) (*domain.AgentToken, error)
	ListAgentTokens(ctx context.Context) ([]domain.AgentToken, error)
	RevokeAgentToken(ctx context.Context, id string) error
	ValidateAgentTokenHash(ctx context.Context, hash string) (string, bool, error)

	CreateScanJob(ctx context.Context, j domain.StorageScanJob) (*domain.StorageScanJob, error)
	UpdateScanJob(ctx context.Context, j domain.StorageScanJob) error
	ListScanJobs(ctx context.Context, limit int) ([]domain.StorageScanJob, error)
	ListEndpointReplicaIndex(ctx context.Context, endpointID string) (map[string]int64, error)

	EnqueueDerivativeTask(ctx context.Context, assetID string) error
	ClaimNextDerivativeTask(ctx context.Context, agentName string) (*domain.DerivativeTask, error)
	CompleteDerivativeTask(ctx context.Context, taskID string, errMsg string) (*domain.DerivativeTask, error)
}

// PrecheckReplicaStore is an optional extension implemented by *repo.Store
// to batch-query replica health summaries during BLAKE3 precheck.
type PrecheckReplicaStore interface {
	ListReplicaHealthSummary(ctx context.Context, assetIDs []string) (map[string]domain.ReplicaHealthSummary, error)
}

// UploadSessionStore is an optional extension implemented by *repo.Store
// for resumable chunked upload session persistence.
type UploadSessionStore interface {
	FindActiveUploadSession(ctx context.Context, expectedBlake3 string, totalSize int64, now time.Time) (*domain.UploadSession, error)
	CreateUploadSession(ctx context.Context, in domain.UploadSession) (*domain.UploadSession, error)
	GetUploadSession(ctx context.Context, sessionID string) (*domain.UploadSession, error)
	AddUploadSessionChunk(ctx context.Context, sessionID string, partNumber int) (*domain.UploadSession, error)
	UpdateUploadSessionChunks(ctx context.Context, sessionID string, uploadedChunks []int) (*domain.UploadSession, error)
	UpdateUploadSessionStatus(ctx context.Context, sessionID, status string, assetID *string) (*domain.UploadSession, error)
}

var (
	_ PrecheckReplicaStore = (*repo.Store)(nil)
	_ UploadSessionStore   = (*repo.Store)(nil)
)

// Services bundles every domain service wired from Dependencies.
type Services struct {
	Auth       *AuthService
	Storage    *StorageService
	Upload     *UploadService
	Media      *MediaDeliveryService
	Library    *LibraryService
	ShareAlbum *ShareAlbumService
	Watermark  *WatermarkService
	Scan       *ScanService
	Agent      *AgentService
}

// NewServices constructs all service instances from a single Dependencies struct.
func NewServices(d Dependencies) *Services {
	authSvc := NewAuthService(d.Store, d.Tokens, d.LoginLimiter)
	storageSvc := NewStorageService(d.Store, d.DriverBuilder, d.Scrubber)
	uploadSvc := NewUploadService(d)
	shareAlbumSvc := NewShareAlbumService(d.Store, d.ShareCache, d.ShareLimiter, d.Config, uploadSvc)
	mediaSvc := NewMediaDeliveryService(d, shareAlbumSvc)
	librarySvc := NewLibraryService(d.Store, d.Derivatives, d.DriverBuilder, d.PathResolver, uploadSvc)
	watermarkSvc := NewWatermarkService(d.Store, d.Watermarker)
	var extStore AgentScanStore
	if s, ok := d.Store.(AgentScanStore); ok {
		extStore = s
	}
	scanSvc := NewScanService(d, extStore, uploadSvc)
	agentSvc := NewAgentService(d, extStore, uploadSvc)
	return &Services{
		Auth:       authSvc,
		Storage:    storageSvc,
		Upload:     uploadSvc,
		Media:      mediaSvc,
		Library:    librarySvc,
		ShareAlbum: shareAlbumSvc,
		Watermark:  watermarkSvc,
		Scan:       scanSvc,
		Agent:      agentSvc,
	}
}
