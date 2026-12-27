package domain

import (
	"errors"
	"time"
)

// Sentinel errors shared across domain, repository, service, and API layers.
var (
	ErrNotFound       = errors.New("resource not found")
	ErrUnauthorized   = errors.New("unauthorized")
	ErrForbidden      = errors.New("forbidden")
	ErrConflict       = errors.New("resource conflict")
	ErrBadRequest     = errors.New("invalid request")
	ErrRateLimited    = errors.New("rate limit exceeded")
	ErrPayloadInvalid = errors.New("invalid payload")
	ErrShareExpired   = errors.New("share link expired or revoked")
	ErrPasswordNeeded = errors.New("share password required")
)

type MediaType string

const (
	MediaTypePhoto     MediaType = "PHOTO"
	MediaTypeLivePhoto MediaType = "LIVE_PHOTO"
	MediaTypeVideo     MediaType = "VIDEO"
)

type ComponentType string

const (
	ComponentPrimary   ComponentType = "PRIMARY"
	ComponentLiveVideo ComponentType = "LIVE_VIDEO"
)

type EndpointType string

const (
	EndpointLocal EndpointType = "local"
	EndpointS3    EndpointType = "s3"
	EndpointAList EndpointType = "alist"
)

type EndpointStatus string

const (
	EndpointStatusUnknown  EndpointStatus = "UNKNOWN"
	EndpointStatusHealthy  EndpointStatus = "HEALTHY"
	EndpointStatusDegraded EndpointStatus = "DEGRADED"
	EndpointStatusOffline  EndpointStatus = "OFFLINE"
)

type ReplicaStatus string

const (
	ReplicaStatusSyncing       ReplicaStatus = "SYNCING"
	ReplicaStatusHealthy       ReplicaStatus = "HEALTHY"
	ReplicaStatusMissing       ReplicaStatus = "MISSING"
	ReplicaStatusSizeMismatch  ReplicaStatus = "SIZE_MISMATCH"
	ReplicaStatusHashCorrupted ReplicaStatus = "HASH_CORRUPTED"
	ReplicaStatusFailed        ReplicaStatus = "FAILED"
)

type ShareSourceType string

const (
	ShareSourceAssets ShareSourceType = "ASSETS"
	ShareSourceFolder ShareSourceType = "FOLDER"
	ShareSourceAlbum  ShareSourceType = "ALBUM"
)

type ShareFolderMode string

const (
	ShareFolderDynamic  ShareFolderMode = "DYNAMIC"
	ShareFolderSnapshot ShareFolderMode = "SNAPSHOT"
)

type ScrubJobType string

const (
	ScrubJobLightMetadata ScrubJobType = "LIGHT_METADATA"
	ScrubJobDeepBlake3    ScrubJobType = "DEEP_BLAKE3"
	ScrubJobHeal          ScrubJobType = "HEAL"
)

type ScrubJobStatus string

const (
	ScrubStatusPending   ScrubJobStatus = "PENDING"
	ScrubStatusRunning   ScrubJobStatus = "RUNNING"
	ScrubStatusCompleted ScrubJobStatus = "COMPLETED"
	ScrubStatusFailed    ScrubJobStatus = "FAILED"
)

type MediaVariant string

const (
	MediaVariantPreview  MediaVariant = "preview"
	MediaVariantOriginal MediaVariant = "original"
	MediaVariantPoster   MediaVariant = "poster"
)

type AdminUser struct {
	ID                  string     `json:"id"`
	Username            string     `json:"username"`
	PasswordHash        string     `json:"-"`
	RefreshTokenVersion int        `json:"-"`
	LastLoginAt         *time.Time `json:"last_login_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type StorageEndpoint struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	DriverType     EndpointType   `json:"driver_type"`
	Config         map[string]any `json:"config"`
	IsPublicEdge   bool           `json:"is_public_edge"`
	IsDefaultWrite bool           `json:"is_default_write"`
	IsEnabled      bool           `json:"is_enabled"`
	ReadPriority   int            `json:"read_priority"`
	Status         EndpointStatus `json:"status"`
	LastError      *string        `json:"last_error,omitempty"`
	LastTestedAt   *time.Time     `json:"last_tested_at,omitempty"`
	ReplicaCount   int            `json:"replica_count"`
	AnomalyCount   int            `json:"anomaly_count"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

type StoragePolicy struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	SyncEndpointIDs  []string  `json:"sync_endpoint_ids"`
	AsyncEndpointIDs []string  `json:"async_endpoint_ids"`
	IsDefault        bool      `json:"is_default"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type Folder struct {
	ID          string    `json:"id"`
	ParentID    *string   `json:"parent_id,omitempty"`
	Name        string    `json:"name"`
	DisplayPath string    `json:"display_path"`
	TreePath    string    `json:"tree_path"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type FolderNode struct {
	ID          string        `json:"id"`
	ParentID    *string       `json:"parent_id,omitempty"`
	Name        string        `json:"name"`
	DisplayPath string        `json:"display_path"`
	TreePath    string        `json:"tree_path"`
	AssetCount  int           `json:"asset_count"`
	Children    []*FolderNode `json:"children"`
}

type Tag struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AssetCount int    `json:"asset_count"`
}

type AssetReplica struct {
	ID                 string        `json:"id"`
	AssetID            string        `json:"asset_id"`
	EndpointID         string        `json:"endpoint_id"`
	EndpointName       string        `json:"endpoint_name"`
	DriverType         EndpointType  `json:"driver_type"`
	ComponentType      ComponentType `json:"component_type"`
	StorageRelPath     string        `json:"storage_rel_path"`
	ExpectedBlake3     string        `json:"expected_blake3"`
	ExpectedSize       int64         `json:"expected_size"`
	ActualSize         *int64        `json:"actual_size,omitempty"`
	Status             ReplicaStatus `json:"status"`
	ErrorMessage       *string       `json:"error_message,omitempty"`
	LastVerifiedAt     *time.Time    `json:"last_verified_at,omitempty"`
	LastDeepVerifiedAt *time.Time    `json:"last_deep_verified_at,omitempty"`
	AssetFilename      *string       `json:"asset_filename,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

type Asset struct {
	ID                 string         `json:"id"`
	FolderID           *string        `json:"folder_id,omitempty"`
	FolderPath         *string        `json:"folder_path,omitempty"`
	UploadBatchID      *string        `json:"upload_batch_id,omitempty"`
	MediaType          MediaType      `json:"media_type"`
	OriginalFilename   string         `json:"original_filename"`
	OriginalRelPath    string         `json:"original_rel_path"`
	PrimaryBlake3      string         `json:"primary_blake3"`
	LiveVideoBlake3    *string        `json:"live_video_blake3,omitempty"`
	LiveContentID      *string        `json:"live_content_id,omitempty"`
	LiveVideoFilename  *string        `json:"live_video_filename,omitempty"`
	LiveVideoRelPath   *string        `json:"live_video_rel_path,omitempty"`
	MimeType           string         `json:"mime_type"`
	LiveVideoMimeType  *string        `json:"live_video_mime_type,omitempty"`
	FileSize           int64          `json:"file_size"`
	LiveVideoSize      *int64         `json:"live_video_size,omitempty"`
	Width              int            `json:"width"`
	Height             int            `json:"height"`
	DurationMS         *int           `json:"duration_ms,omitempty"`
	VideoCodec         *string        `json:"video_codec,omitempty"`
	FPS                *float64       `json:"fps,omitempty"`
	ThumbHash          string         `json:"thumbhash"`
	ThumbReady         bool           `json:"thumb_ready"`
	PreviewReady       bool           `json:"preview_ready"`
	PublicEdgeURL      *string        `json:"public_edge_url,omitempty"`
	PublicEdgeThumbURL *string        `json:"public_edge_thumb_url,omitempty"`
	UploadSource       string         `json:"upload_source"`
	Title              string         `json:"title"`
	Description        string         `json:"description"`
	CapturedAt         *time.Time     `json:"captured_at,omitempty"`
	CameraMake         *string        `json:"camera_make,omitempty"`
	CameraModel        *string        `json:"camera_model,omitempty"`
	LensModel          *string        `json:"lens_model,omitempty"`
	FocalLengthMM      *float64       `json:"focal_length_mm,omitempty"`
	Aperture           *float64       `json:"aperture,omitempty"`
	ShutterSpeed       *string        `json:"shutter_speed,omitempty"`
	ShutterSeconds     *float64       `json:"shutter_seconds,omitempty"`
	ISO                *int           `json:"iso,omitempty"`
	GPSLat             *float64       `json:"gps_lat,omitempty"`
	GPSLon             *float64       `json:"gps_lon,omitempty"`
	ExifRaw            map[string]any `json:"exif_raw"`
	IsPublic           bool           `json:"is_public"`
	Tags               []Tag          `json:"tags"`
	Replicas           []AssetReplica `json:"replicas"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

type PublicAsset struct {
	ID               string     `json:"id"`
	FolderPath       *string    `json:"folder_path,omitempty"`
	MediaType        MediaType  `json:"media_type"`
	OriginalFilename string     `json:"original_filename"`
	Width            int        `json:"width"`
	Height           int        `json:"height"`
	DurationMS       *int       `json:"duration_ms,omitempty"`
	VideoCodec       *string    `json:"video_codec,omitempty"`
	FPS              *float64   `json:"fps,omitempty"`
	ThumbHash        string     `json:"thumbhash"`
	Title            string     `json:"title"`
	CapturedAt       *time.Time `json:"captured_at,omitempty"`
	CameraMake       *string    `json:"camera_make,omitempty"`
	CameraModel      *string    `json:"camera_model,omitempty"`
	LensModel        *string    `json:"lens_model,omitempty"`
	FocalLengthMM    *float64   `json:"focal_length_mm,omitempty"`
	Aperture         *float64   `json:"aperture,omitempty"`
	ShutterSpeed     *string    `json:"shutter_speed,omitempty"`
	ISO              *int       `json:"iso,omitempty"`
	FileSize         int64      `json:"file_size"`
	ThumbURL         string     `json:"thumb_url"`
	MediaURL         string     `json:"media_url"`
	LiveVideoURL     *string    `json:"live_video_url,omitempty"`
	DownloadURL      *string    `json:"download_url,omitempty"`
	AllowOriginal    bool       `json:"allow_original"`
	AllowDownload    bool       `json:"allow_download"`
}

type UploadBatch struct {
	ID                string     `json:"batch_id"`
	UploadSource      string     `json:"upload_source"`
	FlattenCameraDirs bool       `json:"flatten_camera_dirs"`
	PolicyID          *string    `json:"policy_id,omitempty"`
	EndpointIDs       []string   `json:"endpoint_ids"`
	Status            string     `json:"status"`
	TotalFiles        int        `json:"total_files"`
	PairedLivePhotos  int        `json:"paired_live_photos"`
	CreatedAt         time.Time  `json:"created_at"`
	FinalizedAt       *time.Time `json:"finalized_at,omitempty"`
}

type Album struct {
	ID                     string    `json:"id"`
	Slug                   string    `json:"slug"`
	Title                  string    `json:"title"`
	Description            string    `json:"description"`
	CoverAssetID           *string   `json:"cover_asset_id,omitempty"`
	CoverThumbURL          *string   `json:"cover_thumb_url,omitempty"`
	IsPublic               bool      `json:"is_public"`
	AllowOriginal          bool      `json:"allow_original"`
	EnableVisibleWatermark bool      `json:"enable_visible_watermark"`
	WatermarkText          string    `json:"watermark_text"`
	SortOrder              int       `json:"sort_order"`
	AssetCount             int       `json:"asset_count"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type ShareLink struct {
	ID                     string           `json:"id"`
	Token                  string           `json:"token"`
	ShareCode              string           `json:"share_code"`
	Title                  string           `json:"title"`
	Remark                 string           `json:"remark"`
	SourceType             ShareSourceType  `json:"source_type"`
	FolderID               *string          `json:"folder_id,omitempty"`
	FolderPath             *string          `json:"folder_path,omitempty"`
	FolderMode             *ShareFolderMode `json:"folder_mode,omitempty"`
	AlbumID                *string          `json:"album_id,omitempty"`
	AlbumTitle             *string          `json:"album_title,omitempty"`
	PasswordHash           *string          `json:"-"`
	HasPassword            bool             `json:"has_password"`
	ExpiresAt              *time.Time       `json:"expires_at,omitempty"`
	MaxViews               *int             `json:"max_views,omitempty"`
	ViewCount              int              `json:"view_count"`
	EnableVisibleWatermark bool             `json:"enable_visible_watermark"`
	WatermarkText          string           `json:"watermark_text"`
	EnableBlindWatermark   bool             `json:"enable_blind_watermark"`
	AllowOriginal          bool             `json:"allow_original"`
	AllowDownload          bool             `json:"allow_download"`
	IsRevoked              bool             `json:"is_revoked"`
	AssetCount             int              `json:"asset_count"`
	CreatedAt              time.Time        `json:"created_at"`
	UpdatedAt              time.Time        `json:"updated_at"`
}

type ShareAccessLog struct {
	ID        string    `json:"id"`
	ShareID   string    `json:"share_id"`
	Action    string    `json:"action"`
	AssetID   *string   `json:"asset_id,omitempty"`
	IPAddress string    `json:"ip_address"`
	UserAgent string    `json:"user_agent"`
	CreatedAt time.Time `json:"created_at"`
}

type SubfolderSummary struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type ScrubJob struct {
	ID              string         `json:"id"`
	JobType         ScrubJobType   `json:"job_type"`
	EndpointID      *string        `json:"endpoint_id,omitempty"`
	SampleRate      float64        `json:"sample_rate"`
	Status          ScrubJobStatus `json:"status"`
	TotalReplicas   int            `json:"total_replicas"`
	CheckedReplicas int            `json:"checked_replicas"`
	HealthyCount    int            `json:"healthy_count"`
	AnomalyCount    int            `json:"anomaly_count"`
	HealedCount     int            `json:"healed_count"`
	FailedCount     int            `json:"failed_count"`
	Summary         string         `json:"summary"`
	ErrorMessage    *string        `json:"error_message,omitempty"`
	StartedAt       *time.Time     `json:"started_at,omitempty"`
	CompletedAt     *time.Time     `json:"completed_at,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
}

type AssetFilter struct {
	FolderID          *string
	IncludeSubfolders bool
	MediaType         *MediaType
	UploadSource      *string
	Tags              []string
	CameraModel       *string
	LensModel         *string
	FocalMin          *float64
	FocalMax          *float64
	ISOMin            *int
	ISOMax            *int
	CapturedFrom      *time.Time
	CapturedTo        *time.Time
	Query             *string
	IsPublic          *bool
	Page              int
	PageSize          int
}

type AgentNode struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Hostname        string         `json:"hostname"`
	Version         string         `json:"version"`
	Capabilities    map[string]any `json:"capabilities"`
	Status          string         `json:"status"`
	ProcessedCount  int            `json:"processed_count"`
	ErrorCount      int            `json:"error_count"`
	CurrentTask     string         `json:"current_task"`
	LastIP          string         `json:"last_ip"`
	LastHeartbeatAt time.Time      `json:"last_heartbeat_at"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

type AgentToken struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	TokenHash   string     `json:"-"`
	IsRevoked   bool       `json:"is_revoked"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type StorageScanJob struct {
	ID                 string     `json:"id"`
	EndpointID         string     `json:"endpoint_id"`
	EndpointName       string     `json:"endpoint_name,omitempty"`
	Prefix             string     `json:"prefix"`
	UploadSource       string     `json:"upload_source"`
	FlattenCameraDirs  bool       `json:"flatten_camera_dirs"`
	TriggerReplication bool       `json:"trigger_replication"`
	OffloadCompute     bool       `json:"offload_compute"`
	Status             string     `json:"status"`
	ScannedObjects     int        `json:"scanned_objects"`
	SkippedExisting    int        `json:"skipped_existing"`
	AdoptedAssets      int        `json:"adopted_assets"`
	LinkedReplicas     int        `json:"linked_replicas"`
	PairedLivePhotos   int        `json:"paired_live_photos"`
	QueuedDerivatives  int        `json:"queued_derivatives"`
	FailedCount        int        `json:"failed_count"`
	Summary            string     `json:"summary"`
	ErrorMessage       *string    `json:"error_message,omitempty"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

type DerivativeTask struct {
	ID           string     `json:"id"`
	AssetID      string     `json:"asset_id"`
	Status       string     `json:"status"`
	ClaimedBy    string     `json:"claimed_by"`
	ClaimedAt    *time.Time `json:"claimed_at,omitempty"`
	Attempts     int        `json:"attempts"`
	ErrorMessage *string    `json:"error_message,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// ReplicaHealthSummary aggregates replica counts and healthy endpoint IDs for one asset.
type ReplicaHealthSummary struct {
	HealthyReplicas int
	TotalReplicas   int
	EndpointIDs     []string
}

// UploadSession tracks a resumable chunked upload for large mobile videos and RAW assets.
type UploadSession struct {
	ID                string    `json:"session_id"`
	Filename          string    `json:"filename"`
	RelPath           string    `json:"rel_path"`
	MimeType          string    `json:"mime_type"`
	ExpectedBlake3    string    `json:"expected_blake3"`
	TotalSize         int64     `json:"total_size"`
	ChunkSize         int       `json:"chunk_size"`
	TotalChunks       int       `json:"total_chunks"`
	UploadedChunks    []int     `json:"uploaded_chunks"`
	UploadSource      string    `json:"upload_source"`
	FlattenCameraDirs bool      `json:"flatten_camera_dirs"`
	PolicyID          *string   `json:"policy_id,omitempty"`
	EndpointIDs       []string  `json:"endpoint_ids"`
	Tags              []string  `json:"tags"`
	BatchID           *string   `json:"batch_id,omitempty"`
	LivePhotoPairKey  string    `json:"live_photo_pair_key,omitempty"`
	PairAssetID       *string   `json:"pair_asset_id,omitempty"`
	IsPublic          bool      `json:"is_public"`
	Status            string    `json:"status"`
	AssetID           *string   `json:"asset_id,omitempty"`
	ExpiresAt         time.Time `json:"expires_at"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}
