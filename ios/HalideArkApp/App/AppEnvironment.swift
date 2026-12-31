import Foundation
import Observation
import SwiftUI

public struct AppDependencies: Sendable {
    public let api: any APIClientProtocol
    public let uploadEngine: any UploadEngineProtocol
    public let thumbCache: any ThumbnailCacheProtocol
    public let thumbHash: any ThumbHashDecoding

    public init(
        api: any APIClientProtocol,
        uploadEngine: any UploadEngineProtocol,
        thumbCache: any ThumbnailCacheProtocol,
        thumbHash: any ThumbHashDecoding
    ) {
        self.api = api
        self.uploadEngine = uploadEngine
        self.thumbCache = thumbCache
        self.thumbHash = thumbHash
    }

    public static var previewStub: AppDependencies {
        PreviewStubDependencies.make()
    }
}

@MainActor
@Observable
public final class AppSessionViewModel {
    public enum SessionState: Equatable {
        case restoring
        case disconnected
        case authenticated(AdminUser)
    }

    private static let appearanceDefaultsKey = "halideark.appearance"

    public let dependencies: AppDependencies
    public var state: SessionState = .restoring
    public var serverURLString: String = ""
    public var bannerMessage: String?

    public var appearance: AppAppearance {
        didSet {
            UserDefaults.standard.set(appearance.rawValue, forKey: Self.appearanceDefaultsKey)
        }
    }

    private var bannerDismissTask: Task<Void, Never>?

    public init(dependencies: AppDependencies) {
        self.dependencies = dependencies
        if let raw = UserDefaults.standard.string(forKey: Self.appearanceDefaultsKey),
           let stored = AppAppearance(rawValue: raw) {
            self.appearance = stored
        } else {
            self.appearance = .dark
        }
    }

    public func restoreSession() async {
        state = .restoring
        if let storedURL = await dependencies.api.currentServerURL() {
            serverURLString = storedURL.absoluteString
        }
        switch await dependencies.api.restoreSessionDetailed() {
        case .authenticated(let user):
            if let currentURL = await dependencies.api.currentServerURL() {
                serverURLString = currentURL.absoluteString
            }
            state = .authenticated(user)
        case .offlineCached(let username, let cachedURL, _):
            serverURLString = cachedURL.absoluteString
            state = .authenticated(AdminUser(id: "cached", username: username, lastLoginAt: nil))
            showBanner("当前网络不可达，已载入本地会话缓存")
        case .unauthenticated:
            state = .disconnected
        }
    }

    public func didLogin(user: AdminUser, serverURL: URL) {
        serverURLString = serverURL.absoluteString
        state = .authenticated(user)
        showBanner("已连接至 \(serverURL.host() ?? serverURL.absoluteString)")
    }

    public func logout() async {
        await dependencies.api.logout()
        state = .disconnected
        showBanner("已退出登录")
    }

    public func showBanner(_ message: String) {
        bannerDismissTask?.cancel()
        bannerMessage = message
        bannerDismissTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(3))
            guard !Task.isCancelled else { return }
            self?.bannerMessage = nil
        }
    }

    public func dismissBanner() {
        bannerDismissTask?.cancel()
        bannerMessage = nil
    }
}

// MARK: - Standalone Preview / Compilation Stub Dependencies

public enum PreviewStubDependencies {
    public static func make() -> AppDependencies {
        AppDependencies(
            api: StubAPIClient(),
            uploadEngine: StubUploadEngine(),
            thumbCache: StubThumbnailCache(),
            thumbHash: StubThumbHashDecoder()
        )
    }
}

public actor StubAPIClient: APIClientProtocol {
    private var serverURL: URL?

    public init(serverURL: URL? = nil) {
        self.serverURL = serverURL
    }

    public func currentServerURL() async -> URL? {
        serverURL
    }

    public func configure(serverURL: URL) async {
        self.serverURL = serverURL
    }

    public func restoreSession() async -> AdminUser? {
        nil
    }

    public func checkHealth(serverURL: URL) async throws -> (HealthResponse, Int) {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式，尚未装配网络客户端。")
    }

    public func login(serverURL: URL, username: String, password: String) async throws -> AuthTokenResponse {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式，尚未装配网络客户端。")
    }

    public func logout() async {}

    public func fetchPublicGallery(mediaType: MediaType?, page: Int, pageSize: Int) async throws -> PublicGalleryResponse {
        PublicGalleryResponse(albums: [], assets: [], total: 0)
    }

    public func fetchPublicAlbum(slug: String) async throws -> PublicAlbumDetailResponse {
        throw HalideAPIError.notFound
    }

    public func fetchAlbums() async throws -> [AlbumItem] { [] }

    public func fetchFolderTree() async throws -> [FolderNode] { [] }

    public func createFolder(path: String) async throws -> FolderNode {
        FolderNode(
            id: UUID().uuidString,
            parentID: nil,
            name: path.split(separator: "/").last.map(String.init) ?? path,
            displayPath: path,
            treePath: "root",
            assetCount: 0,
            children: []
        )
    }

    public func fetchTags() async throws -> [TagItem] { [] }

    public func fetchUploadSources() async throws -> [String] { [] }

    public func fetchAssets(filter: AssetSearchFilter) async throws -> PaginatedAssets {
        PaginatedAssets(items: [], total: 0, page: filter.page, pageSize: filter.pageSize)
    }

    public func fetchAssetDetail(id: String) async throws -> AssetItem {
        throw HalideAPIError.notFound
    }

    public func batchUpdateTags(assetIDs: [String], add: [String], remove: [String]) async throws {}

    public func fetchThumbnailData(assetID: String, isPublic: Bool) async throws -> Data {
        throw HalideAPIError.notFound
    }

    public func fetchImageData(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> Data {
        throw HalideAPIError.notFound
    }

    public func downloadImageToTempFile(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> URL {
        throw HalideAPIError.notFound
    }

    public func fetchSignedStreamURL(
        assetID: String,
        component: ComponentType,
        variant: MediaVariant,
        download: Bool
    ) async throws -> URL {
        throw HalideAPIError.notFound
    }

    public func resolveAbsoluteURL(pathOrURL: String) async -> URL? {
        if let direct = URL(string: pathOrURL), direct.scheme != nil {
            return direct
        }
        guard let base = serverURL else { return nil }
        return URL(string: pathOrURL, relativeTo: base)?.absoluteURL
    }

    public func precheck(items: [PrecheckItemInput]) async throws -> PrecheckResponse {
        PrecheckResponse(results: [])
    }

    public func uploadMultipart(
        fileURL: URL,
        filename: String,
        mimeType: String,
        motionFileURL: URL?,
        motionFilename: String?,
        relPath: String,
        options: UploadBatchOptions,
        liveContentID: String?,
        onProgress: (@Sendable (Int64, Int64) -> Void)?
    ) async throws -> AssetItem {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式。")
    }

    public func initUploadSession(_ req: UploadSessionInitRequest) async throws -> UploadSessionResponse {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式。")
    }

    public func getUploadSession(id: String) async throws -> UploadSessionResponse {
        throw HalideAPIError.notFound
    }

    public func uploadSessionPart(sessionID: String, partNumber: Int, data: Data) async throws -> UploadPartResponse {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式。")
    }

    public func completeUploadSession(id: String) async throws -> AssetItem {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式。")
    }

    public func fetchShares() async throws -> [ShareLinkItem] { [] }

    public func createShare(_ input: ShareCreateInput) async throws -> ShareLinkItem {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式。")
    }

    public func fetchStorageEndpoints() async throws -> [StorageEndpoint] { [] }

    public func testStorageEndpoint(id: String) async throws -> StorageTestResult {
        StorageTestResult(ok: false, latencyMS: 0, message: "尚未装配网络客户端。")
    }

    public func fetchStoragePolicies() async throws -> [StoragePolicy] { [] }

    public func fetchAnomalies() async throws -> [AssetReplica] { [] }

    public func fetchScrubJobs() async throws -> [ScrubJob] { [] }

    public func triggerScrub(jobType: ScrubJobType, endpointID: String?, sampleRate: Double) async throws -> ScrubJob {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式。")
    }

    public func triggerHeal(replicaIDs: [String]?, endpointID: String?) async throws -> ScrubJob {
        throw HalideAPIError.transport("当前处于 UI 预览桩模式。")
    }

    public func extractWatermark(imageData: Data, filename: String) async throws -> WatermarkTraceResponse {
        WatermarkTraceResponse(
            found: false,
            shareCode: nil,
            confidence: 0,
            method: "DWT-DCT",
            correctedSymbols: 0,
            offsetX: nil,
            offsetY: nil,
            scale: nil,
            shareLink: nil,
            accessLogs: nil
        )
    }
}

public actor StubUploadEngine: UploadEngineProtocol {
    private var tasks: [UploadTaskSnapshot] = []
    private var continuations: [UUID: AsyncStream<[UploadTaskSnapshot]>.Continuation] = [:]

    public init() {}

    public func loadQueue() async -> [UploadTaskSnapshot] {
        tasks
    }

    public func enqueuePhotoIdentifiers(_ localIdentifiers: [String], options: UploadBatchOptions) async {
        for identifier in localIdentifiers {
            let item = UploadTaskSnapshot(
                id: UUID(),
                phAssetIdentifier: identifier,
                filename: "ASSET_\(identifier.prefix(8)).HEIC",
                relPath: options.targetFolderPath,
                isLivePhoto: false,
                isVideo: false,
                totalBytes: 0,
                uploadedBytes: 0,
                state: .queued,
                errorMessage: nil,
                createdAt: Date()
            )
            tasks.insert(item, at: 0)
        }
        broadcast()
    }

    public func enqueueLocalFile(url: URL, filename: String, options: UploadBatchOptions) async {
        let size = (try? FileManager.default.attributesOfItem(atPath: url.path)[.size] as? Int64) ?? 0
        let item = UploadTaskSnapshot(
            id: UUID(),
            phAssetIdentifier: nil,
            filename: filename,
            relPath: options.targetFolderPath,
            isLivePhoto: false,
            isVideo: filename.lowercased().hasSuffix(".mov") || filename.lowercased().hasSuffix(".mp4"),
            totalBytes: size,
            uploadedBytes: 0,
            state: .queued,
            errorMessage: nil,
            createdAt: Date()
        )
        tasks.insert(item, at: 0)
        broadcast()
    }

    public func scanAlbumIncremental(albumIdentifier: String, options: UploadBatchOptions) async -> Int {
        0
    }

    public func retryFailed() async {
        tasks = tasks.map { task in
            guard task.state == .failed else { return task }
            return UploadTaskSnapshot(
                id: task.id,
                phAssetIdentifier: task.phAssetIdentifier,
                filename: task.filename,
                relPath: task.relPath,
                isLivePhoto: task.isLivePhoto,
                isVideo: task.isVideo,
                totalBytes: task.totalBytes,
                uploadedBytes: 0,
                state: .queued,
                errorMessage: nil,
                createdAt: task.createdAt
            )
        }
        broadcast()
    }

    public func clearCompleted() async {
        tasks.removeAll { $0.state == .completed || $0.state == .skippedDuplicate }
        broadcast()
    }

    public func setWiFiOnlyUpload(_ enabled: Bool) async {}

    public func isPausedForWiFiOnly() async -> Bool { false }

    nonisolated public func registerBackgroundTask() {}

    nonisolated public func scheduleBackgroundBackup() {}

    public func updatesStream() async -> AsyncStream<[UploadTaskSnapshot]> {
        let streamID = UUID()
        let current = tasks
        return AsyncStream { continuation in
            self.continuations[streamID] = continuation
            continuation.yield(current)
            continuation.onTermination = { [weak self] _ in
                Task { await self?.removeContinuation(id: streamID) }
            }
        }
    }

    private func removeContinuation(id: UUID) {
        continuations.removeValue(forKey: id)
    }

    private func broadcast() {
        let snapshot = tasks
        for continuation in continuations.values {
            continuation.yield(snapshot)
        }
    }
}

public actor StubThumbnailCache: ThumbnailCacheProtocol {
    private var memory: [String: Data] = [:]

    public init() {}

    public func loadImage(key: String) async -> PlatformImage? {
        guard let data = memory[key] else { return nil }
        return PlatformImage(data: data)
    }

    public func store(data: Data, key: String) async {
        if memory.count > 180 {
            memory.removeAll(keepingCapacity: true)
        }
        memory[key] = data
    }
}

public struct StubThumbHashDecoder: ThumbHashDecoding {
    public init() {}

    public func decodeImage(base64: String) -> PlatformImage? {
        nil
    }
}
