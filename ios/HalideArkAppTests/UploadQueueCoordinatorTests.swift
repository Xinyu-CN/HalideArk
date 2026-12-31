#if os(iOS)
import Foundation
import SwiftData
import XCTest
@testable import HalideArkApp

private actor MockUploadAPIClient: APIClientProtocol {
    var precheckCalls: [[PrecheckItemInput]] = []
    var uploadCalls: [String] = []
    var shouldFailNextUpload = false
    var shouldReportDuplicate = false

    func setFailNextUpload(_ fail: Bool) {
        shouldFailNextUpload = fail
    }

    func setReportDuplicate(_ duplicate: Bool) {
        shouldReportDuplicate = duplicate
    }

    func getCounts() -> (prechecks: Int, uploads: Int) {
        (precheckCalls.count, uploadCalls.count)
    }

    func currentServerURL() async -> URL? { URL(string: "https://gallery.example") }
    func configure(serverURL: URL) async {}
    func restoreSession() async -> AdminUser? { nil }
    func checkHealth(serverURL: URL) async throws -> (HealthResponse, Int) { throw HalideAPIError.notFound }
    func login(serverURL: URL, username: String, password: String) async throws -> AuthTokenResponse { throw HalideAPIError.unauthorized }
    func logout() async {}
    func fetchPublicGallery(mediaType: MediaType?, page: Int, pageSize: Int) async throws -> PublicGalleryResponse { PublicGalleryResponse(albums: [], assets: [], total: 0) }
    func fetchPublicAlbum(slug: String) async throws -> PublicAlbumDetailResponse { throw HalideAPIError.notFound }
    func fetchAlbums() async throws -> [AlbumItem] { [] }
    func fetchFolderTree() async throws -> [FolderNode] { [] }
    func createFolder(path: String) async throws -> FolderNode { throw HalideAPIError.notFound }
    func fetchTags() async throws -> [TagItem] { [] }
    func fetchUploadSources() async throws -> [String] { [] }
    func fetchAssets(filter: AssetSearchFilter) async throws -> PaginatedAssets { PaginatedAssets(items: [], total: 0, page: 1, pageSize: 20) }
    func fetchAssetDetail(id: String) async throws -> AssetItem { throw HalideAPIError.notFound }
    func batchUpdateTags(assetIDs: [String], add: [String], remove: [String]) async throws {}
    func fetchThumbnailData(assetID: String, isPublic: Bool) async throws -> Data { throw HalideAPIError.notFound }
    func fetchImageData(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> Data { throw HalideAPIError.notFound }
    func downloadImageToTempFile(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> URL { throw HalideAPIError.notFound }
    func fetchSignedStreamURL(assetID: String, component: ComponentType, variant: MediaVariant, download: Bool) async throws -> URL { throw HalideAPIError.notFound }
    func resolveAbsoluteURL(pathOrURL: String) async -> URL? { URL(string: pathOrURL) }

    func precheck(items: [PrecheckItemInput]) async throws -> PrecheckResponse {
        precheckCalls.append(items)
        let results = items.map { item in
            PrecheckItemResult(
                blake3: item.blake3,
                exists: shouldReportDuplicate,
                assetID: shouldReportDuplicate ? "asset-dup-1" : nil,
                healthyReplicas: shouldReportDuplicate ? 1 : 0,
                totalReplicas: shouldReportDuplicate ? 1 : 0,
                endpointIDs: shouldReportDuplicate ? ["ep-1"] : [],
                replicaComplete: shouldReportDuplicate ? true : nil
            )
        }
        return PrecheckResponse(results: results)
    }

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
    ) async throws -> AssetItem {
        uploadCalls.append(filename)
        if shouldFailNextUpload {
            shouldFailNextUpload = false
            throw HalideAPIError.serverError(500, "temporary failure")
        }
        onProgress?(100, 100)
        return try Self.makeAsset(filename: filename)
    }

    func initUploadSession(_ req: UploadSessionInitRequest) async throws -> UploadSessionResponse { throw HalideAPIError.notFound }
    func getUploadSession(id: String) async throws -> UploadSessionResponse { throw HalideAPIError.notFound }
    func uploadSessionPart(sessionID: String, partNumber: Int, data: Data) async throws -> UploadPartResponse { throw HalideAPIError.notFound }
    func completeUploadSession(id: String) async throws -> AssetItem { throw HalideAPIError.notFound }
    func fetchShares() async throws -> [ShareLinkItem] { [] }
    func createShare(_ input: ShareCreateInput) async throws -> ShareLinkItem { throw HalideAPIError.notFound }
    func fetchStorageEndpoints() async throws -> [StorageEndpoint] { [] }
    func testStorageEndpoint(id: String) async throws -> StorageTestResult { StorageTestResult(ok: true, latencyMS: 1, message: "ok") }
    func fetchStoragePolicies() async throws -> [StoragePolicy] { [] }
    func fetchAnomalies() async throws -> [AssetReplica] { [] }
    func fetchScrubJobs() async throws -> [ScrubJob] { [] }
    func triggerScrub(jobType: ScrubJobType, endpointID: String?, sampleRate: Double) async throws -> ScrubJob { throw HalideAPIError.notFound }
    func triggerHeal(replicaIDs: [String]?, endpointID: String?) async throws -> ScrubJob { throw HalideAPIError.notFound }
    func extractWatermark(imageData: Data, filename: String) async throws -> WatermarkTraceResponse { throw HalideAPIError.notFound }

    private static func makeAsset(filename: String) throws -> AssetItem {
        let json = """
        {
          "id": "asset-1",
          "media_type": "PHOTO",
          "original_filename": "\(filename)",
          "original_rel_path": "\(filename)",
          "primary_blake3": "\(String(repeating: "a", count: 64))",
          "mime_type": "image/jpeg",
          "file_size": 128,
          "width": 100,
          "height": 100,
          "thumbhash": "",
          "thumb_ready": true,
          "preview_ready": true,
          "upload_source": "iPhone",
          "title": "",
          "description": "",
          "is_public": false,
          "created_at": "2026-01-01T00:00:00Z",
          "updated_at": "2026-01-01T00:00:00Z"
        }
        """
        return try HalideJSON.makeDecoder().decode(AssetItem.self, from: Data(json.utf8))
    }
}

final class UploadQueueCoordinatorTests: XCTestCase {
    private var tempFileURL: URL!

    override func setUpWithError() throws {
        UserDefaults.standard.removeObject(forKey: UploadQueueCoordinator.wifiOnlyDefaultsKey)
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("halideark-unit-\(UUID().uuidString).jpg")
        try Data("test-jpeg-payload".utf8).write(to: url)
        tempFileURL = url
    }

    override func tearDownWithError() throws {
        UserDefaults.standard.removeObject(forKey: UploadQueueCoordinator.wifiOnlyDefaultsKey)
        if let tempFileURL {
            try? FileManager.default.removeItem(at: tempFileURL)
        }
    }

    private func makeCoordinator(api: MockUploadAPIClient) throws -> UploadQueueCoordinator {
        let config = ModelConfiguration(isStoredInMemoryOnly: true)
        let container = try ModelContainer(
            for: PersistedUploadTask.self,
            SyncedAssetRecord.self,
            configurations: config
        )
        return try UploadQueueCoordinator(api: api, modelContainer: container)
    }

    private func waitUntil(
        timeoutSeconds: Double = 3.0,
        condition: @escaping () async -> Bool
    ) async -> Bool {
        let deadline = Date().addingTimeInterval(timeoutSeconds)
        while Date() < deadline {
            if await condition() {
                return true
            }
            try? await Task.sleep(for: .milliseconds(40))
        }
        return false
    }

    func testCellularUploadAllowedByDefaultAndBlockedWhenWiFiOnlyEnabled() async throws {
        let api = MockUploadAPIClient()
        let coordinator = try makeCoordinator(api: api)

        // Enable Wi-Fi-only gating first, simulate metered cellular connection.
        await coordinator.setWiFiOnlyUpload(true)
        await coordinator.updateNetwork(connected: true, unmetered: false)
        await coordinator.enqueueLocalFile(
            url: tempFileURL,
            filename: "cellular_test.jpg",
            options: UploadBatchOptions(targetFolderPath: "", flattenCameraDirs: true, uploadSource: "iPhone")
        )

        let paused = await coordinator.isPausedForWiFiOnly()
        XCTAssertTrue(paused, "Expected queue to pause on metered network when Wi-Fi-only is enabled")
        let initialQueue = await coordinator.loadQueue()
        XCTAssertEqual(initialQueue.first?.state, .queued)

        // Disabling Wi-Fi-only unlocks immediate upload over cellular.
        await coordinator.setWiFiOnlyUpload(false)
        let completed = await waitUntil {
            let items = await coordinator.loadQueue()
            return items.first?.state == .completed
        }
        XCTAssertTrue(completed, "Expected upload to proceed over cellular once Wi-Fi-only is disabled")
        let counts = await api.getCounts()
        XCTAssertEqual(counts.prechecks, 1)
        XCTAssertEqual(counts.uploads, 1)

        await coordinator.clearCompleted()
        let cleared = await coordinator.loadQueue()
        XCTAssertTrue(cleared.isEmpty)
    }

    func testRetryAfterTransientFailureAndDuplicateSkip() async throws {
        let api = MockUploadAPIClient()
        await api.setFailNextUpload(true)
        let coordinator = try makeCoordinator(api: api)
        await coordinator.updateNetwork(connected: true, unmetered: true)

        await coordinator.enqueueLocalFile(
            url: tempFileURL,
            filename: "retry_test.jpg",
            options: UploadBatchOptions(targetFolderPath: "Trip", flattenCameraDirs: true, uploadSource: "iPhone")
        )

        // APIClientStubRetry retries HTTP 500 automatically and succeeds on attempt 2.
        let retriedOK = await waitUntil {
            let items = await coordinator.loadQueue()
            return items.first?.state == .completed
        }
        XCTAssertTrue(retriedOK)
        let countsAfterRetry = await api.getCounts()
        XCTAssertEqual(countsAfterRetry.uploads, 2)

        // Duplicate precheck marks task skippedDuplicate without uploading.
        await api.setReportDuplicate(true)
        await coordinator.enqueueLocalFile(
            url: tempFileURL,
            filename: "dup_test.jpg",
            options: UploadBatchOptions(targetFolderPath: "Trip", flattenCameraDirs: true, uploadSource: "iPhone")
        )
        let skipped = await waitUntil {
            let items = await coordinator.loadQueue()
            return items.contains(where: { $0.filename == "dup_test.jpg" && $0.state == .skippedDuplicate })
        }
        XCTAssertTrue(skipped)
        let finalCounts = await api.getCounts()
        XCTAssertEqual(finalCounts.uploads, 2)
    }
}
#endif
