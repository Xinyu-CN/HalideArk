import Foundation
#if canImport(UIKit)
import UIKit
public typealias PlatformImage = UIImage
#elseif canImport(AppKit)
import AppKit
public typealias PlatformImage = NSImage
#endif

public enum HalideAPIError: LocalizedError, Sendable, Equatable {
    case invalidBaseURL
    case unauthorized
    case forbidden(String)
    case notFound
    case serverError(Int, String)
    case transport(String)
    case decoding(String)

    public var errorDescription: String? {
        switch self {
        case .invalidBaseURL:
            return "服务器地址格式无效。"
        case .unauthorized:
            return "登录凭据无效或已过期，请重新登录。"
        case .forbidden(let msg):
            return msg.isEmpty ? "无权限访问该资源。" : msg
        case .notFound:
            return "请求的资源不存在。"
        case .serverError(let code, let msg):
            return msg.isEmpty ? "服务器返回错误 (\(code))。" : msg
        case .transport(let msg):
            return "网络连接失败：\(msg)"
        case .decoding(let msg):
            return "响应数据解析失败：\(msg)"
        }
    }
}

public struct StoredCredentials: Codable, Sendable, Equatable {
    public let serverURL: String
    public let username: String
    public let accessToken: String
    public let refreshToken: String

    public init(serverURL: String, username: String, accessToken: String, refreshToken: String) {
        self.serverURL = serverURL
        self.username = username
        self.accessToken = accessToken
        self.refreshToken = refreshToken
    }
}

public protocol KeychainStoreProtocol: Sendable {
    func save(_ creds: StoredCredentials) throws
    func load() -> StoredCredentials?
    func clear()
}

public protocol ThumbHashDecoding: Sendable {
    func decodeImage(base64: String) -> PlatformImage?
}

public protocol ThumbnailCacheProtocol: Sendable {
    func loadImage(key: String) async -> PlatformImage?
    func store(data: Data, key: String) async
}

public enum SessionRestoreResult: Sendable, Equatable {
    case authenticated(AdminUser)
    case unauthenticated
    case offlineCached(username: String, serverURL: URL, message: String)
}

public protocol APIClientProtocol: Sendable {
    func currentServerURL() async -> URL?
    func configure(serverURL: URL) async
    func restoreSession() async -> AdminUser?
    func restoreSessionDetailed() async -> SessionRestoreResult
    func checkHealth(serverURL: URL) async throws -> (HealthResponse, Int)
    func login(serverURL: URL, username: String, password: String) async throws -> AuthTokenResponse
    func logout() async

    // Public Gallery
    func fetchPublicGallery(mediaType: MediaType?, page: Int, pageSize: Int) async throws -> PublicGalleryResponse
    func fetchPublicAlbum(slug: String) async throws -> PublicAlbumDetailResponse
    func fetchAlbums() async throws -> [AlbumItem]

    // Folders, Tags, Sources & Library
    func fetchFolderTree() async throws -> [FolderNode]
    func createFolder(path: String) async throws -> FolderNode
    func fetchTags() async throws -> [TagItem]
    func fetchUploadSources() async throws -> [String]
    func fetchAssets(filter: AssetSearchFilter) async throws -> PaginatedAssets
    func fetchAssetDetail(id: String) async throws -> AssetItem
    func batchUpdateTags(assetIDs: [String], add: [String], remove: [String]) async throws

    // Media & Signed AVPlayer Streams
    func fetchThumbnailData(assetID: String, isPublic: Bool) async throws -> Data
    func fetchRemoteData(pathOrURL: String) async throws -> Data
    func fetchImageData(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> Data
    func downloadImageToTempFile(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> URL
    func downloadImageToTempFile(
        assetID: String,
        variant: MediaVariant,
        isPublic: Bool,
        overridePathOrURL: String?
    ) async throws -> URL
    func downloadSignedFileToTemp(
        assetID: String,
        component: ComponentType,
        variant: MediaVariant
    ) async throws -> URL
    func fetchSignedStreamURL(assetID: String, component: ComponentType, variant: MediaVariant, download: Bool) async throws -> URL
    func resolveAbsoluteURL(pathOrURL: String) async -> URL?

    // Upload & Precheck
    func precheck(items: [PrecheckItemInput]) async throws -> PrecheckResponse
    func uploadMultipart(
        fileURL: URL,
        filename: String,
        mimeType: String,
        motionFileURL: URL?,
        motionFilename: String?,
        relPath: String,
        options: UploadBatchOptions,
        liveContentID: String?,
        onProgress: (@Sendable (Int64, Int64) -> Void)?
    ) async throws -> AssetItem
    func initUploadSession(_ req: UploadSessionInitRequest) async throws -> UploadSessionResponse
    func getUploadSession(id: String) async throws -> UploadSessionResponse
    func uploadSessionPart(sessionID: String, partNumber: Int, data: Data) async throws -> UploadPartResponse
    func uploadSessionPartFile(
        sessionID: String,
        partNumber: Int,
        fileURL: URL,
        byteCount: Int64,
        onProgress: (@Sendable (Int64, Int64) -> Void)?
    ) async throws -> UploadPartResponse
    func completeUploadSession(id: String) async throws -> AssetItem

    // Shares
    func fetchShares() async throws -> [ShareLinkItem]
    func createShare(_ input: ShareCreateInput) async throws -> ShareLinkItem

    // Storage, Scrubber & Watermark Trace
    func fetchStorageEndpoints() async throws -> [StorageEndpoint]
    func testStorageEndpoint(id: String) async throws -> StorageTestResult
    func fetchStoragePolicies() async throws -> [StoragePolicy]
    func fetchAnomalies() async throws -> [AssetReplica]
    func fetchScrubJobs() async throws -> [ScrubJob]
    func triggerScrub(jobType: ScrubJobType, endpointID: String?, sampleRate: Double) async throws -> ScrubJob
    func triggerHeal(replicaIDs: [String]?, endpointID: String?) async throws -> ScrubJob
    func extractWatermark(imageData: Data, filename: String) async throws -> WatermarkTraceResponse
}

public protocol UploadEngineProtocol: Sendable {
    func loadQueue() async -> [UploadTaskSnapshot]
    func enqueuePhotoIdentifiers(_ localIdentifiers: [String], options: UploadBatchOptions) async
    func enqueueLocalFile(url: URL, filename: String, options: UploadBatchOptions) async
    func scanAlbumIncremental(albumIdentifier: String, options: UploadBatchOptions) async -> Int
    func retryFailed() async
    func clearCompleted() async
    func setWiFiOnlyUpload(_ enabled: Bool) async
    func isPausedForWiFiOnly() async -> Bool
    func registerBackgroundTask()
    func scheduleBackgroundBackup()
    func updatesStream() async -> AsyncStream<[UploadTaskSnapshot]>
}

public extension APIClientProtocol {
    func restoreSessionDetailed() async -> SessionRestoreResult {
        if let user = await restoreSession() {
            return .authenticated(user)
        }
        return .unauthenticated
    }

    func fetchRemoteData(pathOrURL: String) async throws -> Data {
        guard let url = await resolveAbsoluteURL(pathOrURL: pathOrURL) else {
            throw HalideAPIError.invalidBaseURL
        }
        var req = URLRequest(url: url)
        req.timeoutInterval = 30
        req.httpShouldHandleCookies = false
        let (data, response) = try await URLSession.shared.data(for: req)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            throw HalideAPIError.notFound
        }
        return data
    }

    func downloadImageToTempFile(
        assetID: String,
        variant: MediaVariant,
        isPublic: Bool,
        overridePathOrURL: String?
    ) async throws -> URL {
        try await downloadImageToTempFile(assetID: assetID, variant: variant, isPublic: isPublic)
    }

    func downloadSignedFileToTemp(
        assetID: String,
        component: ComponentType,
        variant: MediaVariant
    ) async throws -> URL {
        let signed = try await fetchSignedStreamURL(
            assetID: assetID,
            component: component,
            variant: variant,
            download: true
        )
        var req = URLRequest(url: signed)
        req.timeoutInterval = 600
        req.httpShouldHandleCookies = false
        let (downloaded, response) = try await URLSession.shared.download(for: req)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            try? FileManager.default.removeItem(at: downloaded)
            throw HalideAPIError.notFound
        }
        let target = FileManager.default.temporaryDirectory
            .appendingPathComponent("halideark-dl-\(UUID().uuidString).bin")
        try FileManager.default.moveItem(at: downloaded, to: target)
        return target
    }

    func uploadSessionPartFile(
        sessionID: String,
        partNumber: Int,
        fileURL: URL,
        byteCount: Int64,
        onProgress: (@Sendable (Int64, Int64) -> Void)?
    ) async throws -> UploadPartResponse {
        let data = try Data(contentsOf: fileURL)
        onProgress?(Int64(data.count), byteCount)
        return try await uploadSessionPart(sessionID: sessionID, partNumber: partNumber, data: data)
    }
}
