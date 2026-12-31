import Foundation

// MARK: - Core Enums

public enum MediaType: String, Codable, Sendable, CaseIterable, Hashable {
    case photo = "PHOTO"
    case livePhoto = "LIVE_PHOTO"
    case video = "VIDEO"

    public var displayName: String {
        switch self {
        case .photo: return "照片"
        case .livePhoto: return "实况"
        case .video: return "视频"
        }
    }
}

public enum ComponentType: String, Codable, Sendable, Hashable {
    case primary = "PRIMARY"
    case liveVideo = "LIVE_VIDEO"
}

public enum MediaVariant: String, Codable, Sendable, Hashable {
    case preview
    case original
    case poster
}

public enum EndpointType: String, Codable, Sendable, Hashable {
    case local
    case s3
    case alist
}

public enum EndpointStatus: String, Codable, Sendable, Hashable {
    case unknown = "UNKNOWN"
    case healthy = "HEALTHY"
    case degraded = "DEGRADED"
    case offline = "OFFLINE"
}

public enum ReplicaStatus: String, Codable, Sendable, Hashable {
    case syncing = "SYNCING"
    case healthy = "HEALTHY"
    case missing = "MISSING"
    case sizeMismatch = "SIZE_MISMATCH"
    case hashCorrupted = "HASH_CORRUPTED"
    case failed = "FAILED"

    public var isAnomaly: Bool {
        switch self {
        case .missing, .sizeMismatch, .hashCorrupted, .failed:
            return true
        case .syncing, .healthy:
            return false
        }
    }
}

public enum ShareSourceType: String, Codable, Sendable, Hashable {
    case assets = "ASSETS"
    case folder = "FOLDER"
    case album = "ALBUM"
}

public enum ShareFolderMode: String, Codable, Sendable, Hashable {
    case dynamic = "DYNAMIC"
    case snapshot = "SNAPSHOT"
}

public enum ScrubJobType: String, Codable, Sendable, Hashable {
    case lightMetadata = "LIGHT_METADATA"
    case deepBlake3 = "DEEP_BLAKE3"
    case heal = "HEAL"
}

public enum ScrubJobStatus: String, Codable, Sendable, Hashable {
    case pending = "PENDING"
    case running = "RUNNING"
    case completed = "COMPLETED"
    case failed = "FAILED"
}

// MARK: - Health & Auth

public struct HealthResponse: Codable, Sendable, Equatable {
    public let status: String
    public let database: String
    public let version: String
}

public struct AdminUser: Codable, Sendable, Equatable, Identifiable {
    public let id: String
    public let username: String
    public let lastLoginAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, username
        case lastLoginAt = "last_login_at"
    }
}

public struct AuthTokenResponse: Codable, Sendable, Equatable {
    public let accessToken: String
    public let refreshToken: String
    public let tokenType: String
    public let expiresIn: Int
    public let user: AdminUser

    enum CodingKeys: String, CodingKey {
        case accessToken = "access_token"
        case refreshToken = "refresh_token"
        case tokenType = "token_type"
        case expiresIn = "expires_in"
        case user
    }
}

public struct APIErrorBody: Codable, Sendable, Equatable {
    public let error: String
    public let message: String
}

// MARK: - Folders, Tags & Assets

public struct TagItem: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let name: String
    public let assetCount: Int

    enum CodingKeys: String, CodingKey {
        case id, name
        case assetCount = "asset_count"
    }
}

public struct FolderNode: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let parentID: String?
    public let name: String
    public let displayPath: String
    public let treePath: String
    public let assetCount: Int
    public let children: [FolderNode]

    enum CodingKeys: String, CodingKey {
        case id, name, children
        case parentID = "parent_id"
        case displayPath = "display_path"
        case treePath = "tree_path"
        case assetCount = "asset_count"
    }
}

public struct AssetReplica: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let assetID: String
    public let endpointID: String
    public let endpointName: String
    public let driverType: EndpointType
    public let componentType: ComponentType
    public let storageRelPath: String
    public let expectedBlake3: String
    public let expectedSize: Int64
    public let actualSize: Int64?
    public let status: ReplicaStatus
    public let errorMessage: String?
    public let lastVerifiedAt: Date?
    public let lastDeepVerifiedAt: Date?
    public let assetFilename: String?
    public let updatedAt: Date

    enum CodingKeys: String, CodingKey {
        case id, status
        case assetID = "asset_id"
        case endpointID = "endpoint_id"
        case endpointName = "endpoint_name"
        case driverType = "driver_type"
        case componentType = "component_type"
        case storageRelPath = "storage_rel_path"
        case expectedBlake3 = "expected_blake3"
        case expectedSize = "expected_size"
        case actualSize = "actual_size"
        case errorMessage = "error_message"
        case lastVerifiedAt = "last_verified_at"
        case lastDeepVerifiedAt = "last_deep_verified_at"
        case assetFilename = "asset_filename"
        case updatedAt = "updated_at"
    }
}

public struct AssetItem: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let folderID: String?
    public let folderPath: String?
    public let mediaType: MediaType
    public let originalFilename: String
    public let originalRelPath: String
    public let primaryBlake3: String
    public let liveVideoBlake3: String?
    public let liveContentID: String?
    public let liveVideoFilename: String?
    public let mimeType: String
    public let liveVideoMimeType: String?
    public let fileSize: Int64
    public let liveVideoSize: Int64?
    public let width: Int
    public let height: Int
    public let durationMS: Int?
    public let videoCodec: String?
    public let fps: Double?
    public let thumbHash: String
    public let thumbReady: Bool
    public let previewReady: Bool
    public let publicEdgeURL: String?
    public let publicEdgeThumbURL: String?
    public let uploadSource: String
    public let title: String
    public let description: String
    public let capturedAt: Date?
    public let cameraMake: String?
    public let cameraModel: String?
    public let lensModel: String?
    public let focalLengthMM: Double?
    public let aperture: Double?
    public let shutterSpeed: String?
    public let iso: Int?
    public let gpsLat: Double?
    public let gpsLon: Double?
    public let isPublic: Bool
    public let tags: [TagItem]?
    public let replicas: [AssetReplica]?
    public let createdAt: Date
    public let updatedAt: Date

    enum CodingKeys: String, CodingKey {
        case id, width, height, fps, title, description, aperture, iso, tags, replicas
        case folderID = "folder_id"
        case folderPath = "folder_path"
        case mediaType = "media_type"
        case originalFilename = "original_filename"
        case originalRelPath = "original_rel_path"
        case primaryBlake3 = "primary_blake3"
        case liveVideoBlake3 = "live_video_blake3"
        case liveContentID = "live_content_id"
        case liveVideoFilename = "live_video_filename"
        case mimeType = "mime_type"
        case liveVideoMimeType = "live_video_mime_type"
        case fileSize = "file_size"
        case liveVideoSize = "live_video_size"
        case durationMS = "duration_ms"
        case videoCodec = "video_codec"
        case thumbHash = "thumbhash"
        case thumbReady = "thumb_ready"
        case previewReady = "preview_ready"
        case publicEdgeURL = "public_edge_url"
        case publicEdgeThumbURL = "public_edge_thumb_url"
        case uploadSource = "upload_source"
        case capturedAt = "captured_at"
        case cameraMake = "camera_make"
        case cameraModel = "camera_model"
        case lensModel = "lens_model"
        case focalLengthMM = "focal_length_mm"
        case shutterSpeed = "shutter_speed"
        case gpsLat = "gps_lat"
        case gpsLon = "gps_lon"
        case isPublic = "is_public"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }

    public var aspectRatio: Double {
        guard width > 0, height > 0 else { return 1.5 }
        return Double(width) / Double(height)
    }

    public var worstReplicaStatus: ReplicaStatus? {
        guard let reps = replicas, !reps.isEmpty else { return nil }
        if let anomaly = reps.first(where: { $0.status.isAnomaly }) {
            return anomaly.status
        }
        if reps.contains(where: { $0.status == .syncing }) {
            return .syncing
        }
        return .healthy
    }
}

public struct PaginatedAssets: Codable, Sendable, Equatable {
    public let items: [AssetItem]
    public let total: Int
    public let page: Int
    public let pageSize: Int

    enum CodingKeys: String, CodingKey {
        case items, total, page
        case pageSize = "page_size"
    }
}

public struct AssetSearchFilter: Sendable, Equatable {
    public var folderID: String?
    public var includeSubfolders: Bool = true
    public var mediaType: MediaType?
    public var uploadSource: String?
    public var tags: [String] = []
    public var cameraModel: String?
    public var lensModel: String?
    public var focalMin: Double?
    public var focalMax: Double?
    public var query: String?
    public var isPublic: Bool?
    public var page: Int = 1
    public var pageSize: Int = 60

    public init() {}

    public var hasActiveFilters: Bool {
        mediaType != nil
            || (uploadSource != nil && !uploadSource!.isEmpty)
            || !tags.isEmpty
            || (cameraModel != nil && !cameraModel!.isEmpty)
            || (lensModel != nil && !lensModel!.isEmpty)
            || focalMin != nil
            || focalMax != nil
            || (query != nil && !query!.isEmpty)
    }
}

// MARK: - Public Gallery & Albums

public struct AlbumItem: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let slug: String
    public let title: String
    public let description: String
    public let coverAssetID: String?
    public let coverThumbURL: String?
    public let isPublic: Bool
    public let allowOriginal: Bool
    public let enableVisibleWatermark: Bool
    public let watermarkText: String
    public let sortOrder: Int
    public let assetCount: Int
    public let createdAt: Date
    public let updatedAt: Date

    enum CodingKeys: String, CodingKey {
        case id, slug, title, description
        case coverAssetID = "cover_asset_id"
        case coverThumbURL = "cover_thumb_url"
        case isPublic = "is_public"
        case allowOriginal = "allow_original"
        case enableVisibleWatermark = "enable_visible_watermark"
        case watermarkText = "watermark_text"
        case sortOrder = "sort_order"
        case assetCount = "asset_count"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }
}

public struct PublicAssetItem: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let folderPath: String?
    public let mediaType: MediaType
    public let originalFilename: String
    public let width: Int
    public let height: Int
    public let durationMS: Int?
    public let videoCodec: String?
    public let fps: Double?
    public let thumbHash: String
    public let title: String
    public let capturedAt: Date?
    public let cameraMake: String?
    public let cameraModel: String?
    public let lensModel: String?
    public let focalLengthMM: Double?
    public let aperture: Double?
    public let shutterSpeed: String?
    public let iso: Int?
    public let fileSize: Int64
    public let thumbURL: String
    public let mediaURL: String
    public let liveVideoURL: String?
    public let downloadURL: String?
    public let allowOriginal: Bool
    public let allowDownload: Bool

    enum CodingKeys: String, CodingKey {
        case id, width, height, fps, title, aperture, iso
        case folderPath = "folder_path"
        case mediaType = "media_type"
        case originalFilename = "original_filename"
        case durationMS = "duration_ms"
        case videoCodec = "video_codec"
        case thumbHash = "thumbhash"
        case capturedAt = "captured_at"
        case cameraMake = "camera_make"
        case cameraModel = "camera_model"
        case lensModel = "lens_model"
        case focalLengthMM = "focal_length_mm"
        case shutterSpeed = "shutter_speed"
        case fileSize = "file_size"
        case thumbURL = "thumb_url"
        case mediaURL = "media_url"
        case liveVideoURL = "live_video_url"
        case downloadURL = "download_url"
        case allowOriginal = "allow_original"
        case allowDownload = "allow_download"
    }

    public var aspectRatio: Double {
        guard width > 0, height > 0 else { return 1.5 }
        return Double(width) / Double(height)
    }
}

public struct PublicGalleryResponse: Codable, Sendable, Equatable {
    public let albums: [AlbumItem]
    public let assets: [PublicAssetItem]
    public let total: Int
}

public struct PublicAlbumDetailResponse: Codable, Sendable, Equatable {
    public let album: AlbumItem
    public let assets: [PublicAssetItem]
}

// MARK: - Precheck, Upload Sessions & Signed Streams

public struct PrecheckItemInput: Codable, Sendable, Equatable {
    public let blake3: String
    public let filename: String?
    public let relPath: String?
    public let size: Int64?

    public init(blake3: String, filename: String? = nil, relPath: String? = nil, size: Int64? = nil) {
        self.blake3 = blake3
        self.filename = filename
        self.relPath = relPath
        self.size = size
    }

    enum CodingKeys: String, CodingKey {
        case blake3, filename, size
        case relPath = "rel_path"
    }
}

public struct PrecheckItemResult: Codable, Sendable, Equatable {
    public let blake3: String
    public let exists: Bool
    public let assetID: String?
    public let healthyReplicas: Int?
    public let totalReplicas: Int?
    public let endpointIDs: [String]?
    public let replicaComplete: Bool?

    enum CodingKeys: String, CodingKey {
        case blake3, exists
        case assetID = "asset_id"
        case healthyReplicas = "healthy_replicas"
        case totalReplicas = "total_replicas"
        case endpointIDs = "endpoint_ids"
        case replicaComplete = "replica_complete"
    }
}

public struct PrecheckResponse: Codable, Sendable, Equatable {
    public let results: [PrecheckItemResult]
}

public struct UploadSessionInitRequest: Codable, Sendable, Equatable {
    public let filename: String
    public let relPath: String
    public let mimeType: String
    public let blake3: String
    public let totalSize: Int64
    public let chunkSize: Int
    public let uploadSource: String
    public let flattenCameraDirs: Bool
    public let policyID: String?
    public let endpointIDs: [String]
    public let tags: [String]
    public let batchID: String?
    public let livePhotoPairKey: String
    public let pairAssetID: String?
    public let isPublic: Bool

    public init(
        filename: String,
        relPath: String,
        mimeType: String,
        blake3: String,
        totalSize: Int64,
        chunkSize: Int = 8 * 1024 * 1024,
        uploadSource: String = "",
        flattenCameraDirs: Bool = true,
        policyID: String? = nil,
        endpointIDs: [String] = [],
        tags: [String] = [],
        batchID: String? = nil,
        livePhotoPairKey: String = "",
        pairAssetID: String? = nil,
        isPublic: Bool = false
    ) {
        self.filename = filename
        self.relPath = relPath
        self.mimeType = mimeType
        self.blake3 = blake3
        self.totalSize = totalSize
        self.chunkSize = chunkSize
        self.uploadSource = uploadSource
        self.flattenCameraDirs = flattenCameraDirs
        self.policyID = policyID
        self.endpointIDs = endpointIDs
        self.tags = tags
        self.batchID = batchID
        self.livePhotoPairKey = livePhotoPairKey
        self.pairAssetID = pairAssetID
        self.isPublic = isPublic
    }

    enum CodingKeys: String, CodingKey {
        case filename, blake3, tags
        case relPath = "rel_path"
        case mimeType = "mime_type"
        case totalSize = "total_size"
        case chunkSize = "chunk_size"
        case uploadSource = "upload_source"
        case flattenCameraDirs = "flatten_camera_dirs"
        case policyID = "policy_id"
        case endpointIDs = "endpoint_ids"
        case batchID = "batch_id"
        case livePhotoPairKey = "live_photo_pair_key"
        case pairAssetID = "pair_asset_id"
        case isPublic = "is_public"
    }
}

public struct UploadSessionResponse: Codable, Sendable, Equatable {
    public let sessionID: String
    public let status: String
    public let chunkSize: Int
    public let totalChunks: Int
    public let uploadedChunks: [Int]
    public let expiresAt: Date

    enum CodingKeys: String, CodingKey {
        case status
        case sessionID = "session_id"
        case chunkSize = "chunk_size"
        case totalChunks = "total_chunks"
        case uploadedChunks = "uploaded_chunks"
        case expiresAt = "expires_at"
    }
}

public struct UploadPartResponse: Codable, Sendable, Equatable {
    public let sessionID: String
    public let partNumber: Int
    public let receivedBytes: Int64
    public let uploadedChunks: [Int]

    enum CodingKeys: String, CodingKey {
        case sessionID = "session_id"
        case partNumber = "part_number"
        case receivedBytes = "received_bytes"
        case uploadedChunks = "uploaded_chunks"
    }
}

public struct SignedMediaURLResponse: Codable, Sendable, Equatable {
    public let url: String
    public let expiresAt: Date

    enum CodingKeys: String, CodingKey {
        case url
        case expiresAt = "expires_at"
    }
}

// MARK: - Storage, Scrubbing, Shares & Watermark Trace

public struct StorageEndpoint: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let name: String
    public let driverType: EndpointType
    public let isPublicEdge: Bool
    public let isDefaultWrite: Bool
    public let isEnabled: Bool
    public let readPriority: Int
    public let status: EndpointStatus
    public let lastError: String?
    public let lastTestedAt: Date?
    public let replicaCount: Int?
    public let anomalyCount: Int?

    enum CodingKeys: String, CodingKey {
        case id, name, status
        case driverType = "driver_type"
        case isPublicEdge = "is_public_edge"
        case isDefaultWrite = "is_default_write"
        case isEnabled = "is_enabled"
        case readPriority = "read_priority"
        case lastError = "last_error"
        case lastTestedAt = "last_tested_at"
        case replicaCount = "replica_count"
        case anomalyCount = "anomaly_count"
    }
}

public struct StoragePolicy: Codable, Sendable, Equatable, Identifiable, Hashable {
    public let id: String
    public let name: String
    public let description: String
    public let syncEndpointIDs: [String]
    public let asyncEndpointIDs: [String]
    public let isDefault: Bool

    enum CodingKeys: String, CodingKey {
        case id, name, description
        case syncEndpointIDs = "sync_endpoint_ids"
        case asyncEndpointIDs = "async_endpoint_ids"
        case isDefault = "is_default"
    }
}

public struct StorageTestResult: Codable, Sendable, Equatable {
    public let ok: Bool
    public let latencyMS: Int
    public let message: String

    enum CodingKeys: String, CodingKey {
        case ok, message
        case latencyMS = "latency_ms"
    }
}

public struct ScrubJob: Codable, Sendable, Equatable, Identifiable {
    public let id: String
    public let jobType: ScrubJobType
    public let endpointID: String?
    public let sampleRate: Double
    public let status: ScrubJobStatus
    public let totalReplicas: Int
    public let checkedReplicas: Int
    public let healthyCount: Int
    public let anomalyCount: Int
    public let healedCount: Int
    public let failedCount: Int
    public let summary: String
    public let errorMessage: String?
    public let createdAt: Date

    enum CodingKeys: String, CodingKey {
        case id, status, summary
        case jobType = "job_type"
        case endpointID = "endpoint_id"
        case sampleRate = "sample_rate"
        case totalReplicas = "total_replicas"
        case checkedReplicas = "checked_replicas"
        case healthyCount = "healthy_count"
        case anomalyCount = "anomaly_count"
        case healedCount = "healed_count"
        case failedCount = "failed_count"
        case errorMessage = "error_message"
        case createdAt = "created_at"
    }
}

public struct ShareLinkItem: Codable, Sendable, Equatable, Identifiable {
    public let id: String
    public let token: String
    public let shareCode: String
    public let title: String
    public let remark: String
    public let sourceType: ShareSourceType
    public let folderID: String?
    public let folderPath: String?
    public let folderMode: ShareFolderMode?
    public let albumID: String?
    public let hasPassword: Bool
    public let expiresAt: Date?
    public let maxViews: Int?
    public let viewCount: Int
    public let enableVisibleWatermark: Bool
    public let watermarkText: String
    public let enableBlindWatermark: Bool
    public let allowOriginal: Bool
    public let allowDownload: Bool
    public let isRevoked: Bool
    public let assetCount: Int?
    public let createdAt: Date

    enum CodingKeys: String, CodingKey {
        case id, token, title, remark
        case shareCode = "share_code"
        case sourceType = "source_type"
        case folderID = "folder_id"
        case folderPath = "folder_path"
        case folderMode = "folder_mode"
        case albumID = "album_id"
        case hasPassword = "has_password"
        case expiresAt = "expires_at"
        case maxViews = "max_views"
        case viewCount = "view_count"
        case enableVisibleWatermark = "enable_visible_watermark"
        case watermarkText = "watermark_text"
        case enableBlindWatermark = "enable_blind_watermark"
        case allowOriginal = "allow_original"
        case allowDownload = "allow_download"
        case isRevoked = "is_revoked"
        case assetCount = "asset_count"
        case createdAt = "created_at"
    }
}

public struct ShareCreateInput: Codable, Sendable, Equatable {
    public let title: String
    public let remark: String
    public let sourceType: ShareSourceType
    public let folderID: String?
    public let folderMode: ShareFolderMode?
    public let albumID: String?
    public let assetIDs: [String]?
    public let password: String?
    public let expiresAt: Date?
    public let maxViews: Int?
    public let enableVisibleWatermark: Bool
    public let watermarkText: String
    public let enableBlindWatermark: Bool
    public let allowOriginal: Bool
    public let allowDownload: Bool

    public init(
        title: String,
        remark: String = "",
        sourceType: ShareSourceType,
        folderID: String? = nil,
        folderMode: ShareFolderMode? = nil,
        albumID: String? = nil,
        assetIDs: [String]? = nil,
        password: String? = nil,
        expiresAt: Date? = nil,
        maxViews: Int? = nil,
        enableVisibleWatermark: Bool = true,
        watermarkText: String = "",
        enableBlindWatermark: Bool = true,
        allowOriginal: Bool = false,
        allowDownload: Bool = true
    ) {
        self.title = title
        self.remark = remark
        self.sourceType = sourceType
        self.folderID = folderID
        self.folderMode = folderMode
        self.albumID = albumID
        self.assetIDs = assetIDs
        self.password = password
        self.expiresAt = expiresAt
        self.maxViews = maxViews
        self.enableVisibleWatermark = enableVisibleWatermark
        self.watermarkText = watermarkText
        self.enableBlindWatermark = enableBlindWatermark
        self.allowOriginal = allowOriginal
        self.allowDownload = allowDownload
    }

    enum CodingKeys: String, CodingKey {
        case title, remark, password
        case sourceType = "source_type"
        case folderID = "folder_id"
        case folderMode = "folder_mode"
        case albumID = "album_id"
        case assetIDs = "asset_ids"
        case expiresAt = "expires_at"
        case maxViews = "max_views"
        case enableVisibleWatermark = "enable_visible_watermark"
        case watermarkText = "watermark_text"
        case enableBlindWatermark = "enable_blind_watermark"
        case allowOriginal = "allow_original"
        case allowDownload = "allow_download"
    }
}

public struct ShareAccessLog: Codable, Sendable, Equatable, Identifiable {
    public let id: String
    public let shareID: String
    public let action: String
    public let assetID: String?
    public let ipAddress: String
    public let userAgent: String
    public let createdAt: Date

    enum CodingKeys: String, CodingKey {
        case id, action
        case shareID = "share_id"
        case assetID = "asset_id"
        case ipAddress = "ip_address"
        case userAgent = "user_agent"
        case createdAt = "created_at"
    }
}

public struct WatermarkTraceResponse: Codable, Sendable, Equatable {
    public let found: Bool
    public let shareCode: String?
    public let confidence: Double
    public let method: String
    public let correctedSymbols: Int
    public let offsetX: Int?
    public let offsetY: Int?
    public let scale: Double?
    public let shareLink: ShareLinkItem?
    public let accessLogs: [ShareAccessLog]?

    enum CodingKeys: String, CodingKey {
        case found, confidence, method, scale
        case shareCode = "share_code"
        case correctedSymbols = "corrected_symbols"
        case offsetX = "offset_x"
        case offsetY = "offset_y"
        case shareLink = "share_link"
        case accessLogs = "access_logs"
    }
}

// MARK: - Upload Queue Value Snapshots (Sendable across Actors)

public enum UploadTaskState: String, Codable, Sendable, Equatable {
    case queued
    case hashing
    case prechecking
    case skippedDuplicate
    case uploading
    case completed
    case failed

    public var label: String {
        switch self {
        case .queued: return "等待中"
        case .hashing: return "计算 BLAKE3"
        case .prechecking: return "秒传预检"
        case .skippedDuplicate: return "秒传跳过"
        case .uploading: return "上传中"
        case .completed: return "已完成"
        case .failed: return "失败"
        }
    }
}

public struct UploadTaskSnapshot: Sendable, Equatable, Identifiable {
    public let id: UUID
    public let phAssetIdentifier: String?
    public let filename: String
    public let relPath: String
    public let isLivePhoto: Bool
    public let isVideo: Bool
    public let totalBytes: Int64
    public let uploadedBytes: Int64
    public let state: UploadTaskState
    public let errorMessage: String?
    public let createdAt: Date

    public init(
        id: UUID,
        phAssetIdentifier: String?,
        filename: String,
        relPath: String,
        isLivePhoto: Bool,
        isVideo: Bool,
        totalBytes: Int64,
        uploadedBytes: Int64,
        state: UploadTaskState,
        errorMessage: String?,
        createdAt: Date
    ) {
        self.id = id
        self.phAssetIdentifier = phAssetIdentifier
        self.filename = filename
        self.relPath = relPath
        self.isLivePhoto = isLivePhoto
        self.isVideo = isVideo
        self.totalBytes = totalBytes
        self.uploadedBytes = uploadedBytes
        self.state = state
        self.errorMessage = errorMessage
        self.createdAt = createdAt
    }

    public var progress: Double {
        guard totalBytes > 0 else { return state == .completed || state == .skippedDuplicate ? 1 : 0 }
        return min(max(Double(uploadedBytes) / Double(totalBytes), 0), 1)
    }
}

public struct UploadBatchOptions: Sendable, Equatable {
    public var targetFolderPath: String
    public var flattenCameraDirs: Bool
    public var uploadSource: String
    public var policyID: String?
    public var manualEndpointIDs: [String]
    public var tags: [String]
    public var isPublic: Bool

    public init(
        targetFolderPath: String = "",
        flattenCameraDirs: Bool = true,
        uploadSource: String = "iPhone",
        policyID: String? = nil,
        manualEndpointIDs: [String] = [],
        tags: [String] = [],
        isPublic: Bool = false
    ) {
        self.targetFolderPath = targetFolderPath
        self.flattenCameraDirs = flattenCameraDirs
        self.uploadSource = uploadSource
        self.policyID = policyID
        self.manualEndpointIDs = manualEndpointIDs
        self.tags = tags
        self.isPublic = isPublic
    }
}

// MARK: - JSON Coding Helpers

public enum HalideJSON {
    nonisolated(unsafe) private static let fractionalISO = { () -> ISO8601DateFormatter in
        let fmt = ISO8601DateFormatter()
        fmt.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return fmt
    }()

    nonisolated(unsafe) private static let basicISO = { () -> ISO8601DateFormatter in
        let fmt = ISO8601DateFormatter()
        fmt.formatOptions = [.withInternetDateTime]
        return fmt
    }()

    private static let isoLock = NSLock()

    static func parseISO8601(_ str: String) -> Date? {
        isoLock.withLock {
            fractionalISO.date(from: str) ?? basicISO.date(from: str)
        }
    }

    public static func makeDecoder() -> JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { dec in
            let container = try dec.singleValueContainer()
            let str = try container.decode(String.self)
            if let d = parseISO8601(str) { return d }
            throw DecodingError.dataCorruptedError(in: container, debugDescription: "Invalid ISO8601 date: \(str)")
        }
        return decoder
    }

    public static func makeEncoder() -> JSONEncoder {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        return encoder
    }
}
