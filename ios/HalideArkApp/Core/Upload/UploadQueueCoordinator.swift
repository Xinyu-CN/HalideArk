#if os(iOS)
import BackgroundTasks
import Foundation
import Network
import os
import Photos
import SwiftData

public actor UploadQueueCoordinator: UploadEngineProtocol, ModelActor {
    private static let multipartLimit: Int64 = 16 * 1024 * 1024
    private static let backgroundID = "com.halideark.app.backup"
    public static let wifiOnlyDefaultsKey = "halideark.wifi_only_upload"
    public static let wifiBackupDefaultsKey = "halideark.wifi_background_backup"
    public static let backupAlbumIDDefaultsKey = "halideark.backup_album_id"
    public static let backupFolderDefaultsKey = "halideark.backup_folder_path"
    public static let backupSourceDefaultsKey = "halideark.backup_upload_source"
    private static let bgRegisteredLock = OSAllocatedUnfairLock(initialState: false)

    private let api: any APIClientProtocol
    public nonisolated let modelContainer: ModelContainer
    public nonisolated let modelExecutor: any ModelExecutor
    private let staging: URL
    private let monitor = NWPathMonitor()
    private let logger = Logger(subsystem: "com.halideark.app", category: "Upload")
    private var isConnected: Bool?
    private var isUnmetered: Bool = false
    private var wifiOnlyUpload: Bool = UserDefaults.standard.bool(forKey: "halideark.wifi_only_upload")
    private var worker: Task<Void, Never>?
    private var listeners: [UUID: AsyncStream<[UploadTaskSnapshot]>.Continuation] = [:]

    private var tasks: [PersistedUploadTask] = []
    private var loaded = false

    public init(api: any APIClientProtocol, modelContainer: ModelContainer? = nil) throws {
        self.api = api
        let container = try modelContainer ?? ModelContainer(for: PersistedUploadTask.self, SyncedAssetRecord.self)
        self.modelContainer = container
        self.modelExecutor = DefaultSerialModelExecutor(modelContext: ModelContext(container))
        var directory = URL.applicationSupportDirectory.appending(path: "HalideArkUploads", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        var resourceValues = URLResourceValues()
        resourceValues.isExcludedFromBackup = true
        try? directory.setResourceValues(resourceValues)
        self.staging = directory
    }

    deinit {
        monitor.cancel()
        worker?.cancel()
        for listener in listeners.values { listener.finish() }
    }

    private func openQueue() -> Bool {
        if loaded { return true }
        do {
            tasks = try modelContext.fetch(FetchDescriptor<PersistedUploadTask>(sortBy: [SortDescriptor(\.createdAt)]))
            for task in tasks where task.state.isActive { task.state = .queued }
            try modelContext.save()
            loaded = true
            sweepOrphanedTemporaryFiles()
            monitor.pathUpdateHandler = { [weak self] path in
                let connected = path.status == .satisfied
                let unmetered = connected && !path.isExpensive && !path.isConstrained
                Task { await self?.updateNetwork(connected: connected, unmetered: unmetered) }
            }
            monitor.start(queue: DispatchQueue(label: "com.halideark.app.network"))
            return true
        } catch {
            logger.error("Cannot load the upload queue. \(error.localizedDescription)")
            return false
        }
    }

    public func loadQueue() -> [UploadTaskSnapshot] {
        guard openQueue() else { return [] }
        startIfReady()
        return tasks.map(\.snapshot)
    }

    public func updatesStream() -> AsyncStream<[UploadTaskSnapshot]> {
        let id = UUID()
        let (stream, continuation) = AsyncStream<[UploadTaskSnapshot]>.makeStream(bufferingPolicy: .bufferingNewest(1))
        continuation.onTermination = { [weak self] _ in Task { await self?.removeListener(id) } }
        listeners[id] = continuation
        continuation.yield(loadQueue())
        return stream
    }

    private func removeListener(_ id: UUID) { listeners[id] = nil }

    @discardableResult
    private func publish(save: Bool = true) -> Bool {
        var saved = true
        if save {
            do { try modelContext.save() } catch {
                saved = false
                logger.error("Cannot save the upload queue. \(error.localizedDescription)")
            }
        }
        if !listeners.isEmpty {
            let snapshots = tasks.map(\.snapshot)
            for listener in listeners.values { listener.yield(snapshots) }
        }
        return saved
    }

    public func enqueuePhotoIdentifiers(_ localIdentifiers: [String], options: UploadBatchOptions) {
        guard openQueue() else { return }
        insertPhotos(localIdentifiers, options: options)
    }

    @discardableResult
    private func insertPhotos(_ identifiers: [String], options: UploadBatchOptions) -> Int {
        var pending = Set(tasks.filter { !$0.state.isFinished }.compactMap(\.phAssetIdentifier))
        var count = 0
        for identifier in identifiers where !identifier.isEmpty && pending.insert(identifier).inserted {
            let task = PersistedUploadTask(phAssetIdentifier: identifier, filename: "", options: options)
            modelContext.insert(task)
            tasks.append(task)
            count += 1
        }
        if count > 0 {
            publish()
            startIfReady()
        }
        return count
    }

    public func enqueueLocalFile(url: URL, filename: String, options: UploadBatchOptions) async {
        guard openQueue() else { return }
        let name = filename.isEmpty ? url.lastPathComponent : filename
        let id = UUID()
        let destination = staging.appending(path: id.uuidString)
        let task = PersistedUploadTask(id: id, phAssetIdentifier: nil, filename: name, options: options)
        task.isVideo = HalideArkAPIClient.inferMimeType(forFilename: name).hasPrefix("video/")
        do {
            try await Self.stage(url, to: destination)
        } catch {
            try? FileManager.default.removeItem(at: destination)
            task.state = .failed
            task.errorMessage = error.localizedDescription
        }
        modelContext.insert(task)
        tasks.append(task)
        publish()
        startIfReady()
    }

    private static func stage(_ url: URL, to destination: URL) async throws {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        try FileManager.default.copyItem(at: url, to: destination)
    }

    public func scanAlbumIncremental(albumIdentifier: String, options: UploadBatchOptions) -> Int {
        guard openQueue(),
              let collection = PHAssetCollection.fetchAssetCollections(
                withLocalIdentifiers: [albumIdentifier], options: nil
              ).firstObject else { return 0 }
        do {
            let records = try modelContext.fetch(FetchDescriptor<SyncedAssetRecord>())
            let dates = Dictionary(uniqueKeysWithValues: records.map { ($0.localIdentifier, $0.syncedAt) })
            let assets = PHAsset.fetchAssets(in: collection, options: nil)
            var identifiers: [String] = []
            for index in 0..<assets.count {
                let asset = assets.object(at: index)
                guard asset.mediaType == .image || asset.mediaType == .video else { continue }
                if let date = dates[asset.localIdentifier], (asset.modificationDate ?? .distantPast) <= date { continue }
                identifiers.append(asset.localIdentifier)
            }
            return insertPhotos(identifiers, options: options)
        } catch {
            logger.error("Cannot load synced assets. \(error.localizedDescription)")
            return 0
        }
    }

    public func retryFailed() {
        guard openQueue() else { return }
        for task in tasks where task.state == .failed {
            task.state = .queued
            task.errorMessage = nil
            task.uploadedBytes = 0
        }
        publish()
        startIfReady()
    }

    public func clearCompleted() {
        guard openQueue() else { return }
        let finished = tasks.filter { $0.state.isFinished }
        tasks.removeAll { $0.state.isFinished }
        for task in finished {
            if task.phAssetIdentifier == nil {
                try? FileManager.default.removeItem(at: staging.appending(path: task.id.uuidString))
            }
            modelContext.delete(task)
        }
        publish()
        sweepOrphanedTemporaryFiles()
    }

    private func sweepOrphanedTemporaryFiles() {
        let fm = FileManager.default
        let tempRoot = fm.temporaryDirectory

        // Sweep leftover PhotoKit extraction and multipart body staging folders from previous launches.
        for sub in [PhotoKitExtractor.tempSubdirectoryName, "HalideArkMultipart"] {
            let dir = tempRoot.appending(path: sub, directoryHint: .isDirectory)
            try? fm.removeItem(at: dir)
        }

        // Sweep legacy top-level temporary files prefixed by HalideArk.
        if let tempEntries = try? fm.contentsOfDirectory(at: tempRoot, includingPropertiesForKeys: nil) {
            for entry in tempEntries {
                let name = entry.lastPathComponent
                if name.hasPrefix("HALIDE_")
                    || name.hasPrefix("halideark-multipart-")
                    || name.hasPrefix("halideark-wm-")
                    || name.hasPrefix("halideark-img-")
                    || name.hasPrefix("halideark-dl-") {
                    try? fm.removeItem(at: entry)
                }
            }
        }

        // Sweep staged local files that no longer belong to any unfinished task.
        let activeLocalIDs = Set(
            tasks.filter { !$0.state.isFinished && $0.phAssetIdentifier == nil }
                .map { $0.id.uuidString }
        )
        if let stagedEntries = try? fm.contentsOfDirectory(at: staging, includingPropertiesForKeys: nil) {
            for entry in stagedEntries where !activeLocalIDs.contains(entry.lastPathComponent) {
                try? fm.removeItem(at: entry)
            }
        }
    }

    private var canTransmitNow: Bool {
        guard isConnected == true else { return false }
        return wifiOnlyUpload ? isUnmetered : true
    }

    public func setWiFiOnlyUpload(_ enabled: Bool) {
        UserDefaults.standard.set(enabled, forKey: Self.wifiOnlyDefaultsKey)
        wifiOnlyUpload = enabled
        if !canTransmitNow {
            worker?.cancel()
        } else {
            startIfReady()
        }
    }

    public func isPausedForWiFiOnly() -> Bool {
        _ = openQueue()
        return wifiOnlyUpload && isConnected == true && !isUnmetered && tasks.contains(where: { $0.state == .queued })
    }

    private func updateNetwork(connected: Bool, unmetered: Bool) {
        isConnected = connected
        isUnmetered = unmetered
        if !canTransmitNow {
            worker?.cancel()
        } else if let worker, worker.isCancelled {
            Task {
                await worker.value
                startIfReady()
            }
        } else {
            startIfReady()
        }
    }

    private func startIfReady() {
        guard canTransmitNow, worker == nil, tasks.contains(where: { $0.state == .queued }) else { return }
        worker = Task { await drain() }
    }

    private func drain() async {
        while !Task.isCancelled && canTransmitNow {
            let batch = Array(tasks.lazy.filter { $0.state == .queued }.prefix(8).map(\.id))
            if batch.isEmpty { break }
            await process(batch)
        }
        worker = nil
    }

    private struct Prepared: Sendable {
        let id: UUID
        let url: URL
        let photo: PhotoKitExtractor.ResourceFiles?
        let item: PrecheckItemInput
        let size: Int64
    }

    private func prepare(_ task: PersistedUploadTask) async throws -> Prepared {
        task.state = .hashing
        task.uploadedBytes = 0
        publish()
        var photo: PhotoKitExtractor.ResourceFiles?
        do {
            if let identifier = task.phAssetIdentifier {
                let result = try await PhotoKitExtractor().extract(localIdentifier: identifier)
                photo = result
                task.filename = result.filename
                task.isLivePhoto = result.motionFileURL != nil
                task.isVideo = result.isVideo
            }
            let url = photo?.fileURL ?? staging.appending(path: task.id.uuidString)
            let hash = try await Self.hash(url)
            var total = hash.size
            if let motion = photo?.motionFileURL {
                total += Int64(try motion.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0)
            }
            task.totalBytes = total
            task.state = .prechecking
            let item = PrecheckItemInput(blake3: hash.hex, filename: task.filename, relPath: task.relPath, size: hash.size)
            publish()
            return Prepared(id: task.id, url: url, photo: photo, item: item, size: hash.size)
        } catch {
            photo?.removeTemporaryFiles()
            throw error
        }
    }

    private static func hash(_ file: URL) async throws -> (hex: String, size: Int64) {
        try BLAKE3.hashFile(at: file)
    }

    private func process(_ batch: [UUID]) async {
        var files: [Prepared] = []
        defer { for file in files { file.photo?.removeTemporaryFiles() } }
        // Bound the number of iCloud originals staged at once. Stop staging after a large file.
        for id in batch {
            if Task.isCancelled { break }
            guard let task = tasks.first(where: { $0.id == id }) else { continue }
            do {
                let file = try await prepare(task)
                files.append(file)
                if file.size >= Self.multipartLimit { break }
            } catch { fail(task, error) }
        }
        guard !files.isEmpty else { return }
        do {
            try Task.checkCancellation()
            let response = try await APIClientStubRetry.run {
                try await self.api.precheck(items: files.map(\.item))
            }
            for file in files {
                try Task.checkCancellation()
                guard let task = tasks.first(where: { $0.id == file.id }) else { continue }
                do {
                    guard let match = response.results.first(where: { $0.blake3 == file.item.blake3 }) else {
                        throw HalideAPIError.decoding("Missing precheck result.")
                    }
                    if match.exists && (match.replicaComplete ?? true) {
                        finish(task, file: file, state: .skippedDuplicate, remoteID: match.assetID)
                    } else {
                        task.state = .uploading
                        publish()
                        let asset = try await upload(file, snapshot: task.snapshot, options: task.options)
                        finish(task, file: file, state: .completed, remoteID: asset.id)
                    }
                } catch { fail(task, error) }
            }
        } catch {
            for task in tasks where task.state.isActive && batch.contains(task.id) { fail(task, error) }
        }
    }

    private func fail(_ task: PersistedUploadTask, _ error: Error) {
        task.state = Task.isCancelled ? .queued : .failed
        task.errorMessage = Task.isCancelled ? nil : error.localizedDescription
        publish()
    }

    private func finish(_ task: PersistedUploadTask, file: Prepared, state: UploadTaskState, remoteID: String?) {
        task.state = state
        task.uploadedBytes = task.totalBytes
        if let identifier = task.phAssetIdentifier {
            // The unique local identifier makes this an upsert after an edit in Photos.
            modelContext.insert(SyncedAssetRecord(localIdentifier: identifier, blake3: file.item.blake3, remoteAssetID: remoteID))
        }
        if publish(), file.photo == nil { try? FileManager.default.removeItem(at: file.url) }
    }

    private func upload(_ file: Prepared, snapshot: UploadTaskSnapshot, options: UploadBatchOptions) async throws -> AssetItem {
        let mime = HalideArkAPIClient.inferMimeType(forFilename: snapshot.filename)
        let totalSize = max(snapshot.totalBytes, file.size)

        if snapshot.isLivePhoto,
           let motionURL = file.photo?.motionFileURL,
           (file.size >= Self.multipartLimit || totalSize >= Self.multipartLimit) {
            let primaryAsset: AssetItem
            if file.size >= Self.multipartLimit {
                let primaryReq = UploadSessionInitRequest(
                    filename: snapshot.filename,
                    relPath: snapshot.relPath,
                    mimeType: mime,
                    blake3: file.item.blake3,
                    totalSize: file.size,
                    uploadSource: options.uploadSource,
                    flattenCameraDirs: options.flattenCameraDirs,
                    policyID: options.policyID,
                    endpointIDs: options.manualEndpointIDs,
                    tags: options.tags,
                    isPublic: options.isPublic
                )
                primaryAsset = try await api.uploadResumable(fileURL: file.url, request: primaryReq) { bytes in
                    await self.progress(file.id, bytes)
                }
            } else {
                primaryAsset = try await APIClientStubRetry.run {
                    try await self.api.uploadMultipart(
                        fileURL: file.url,
                        filename: snapshot.filename,
                        mimeType: mime,
                        motionFileURL: nil,
                        motionFilename: nil,
                        relPath: snapshot.relPath,
                        options: options,
                        liveContentID: file.photo?.liveContentID
                    ) { [weak self] sent, expected in
                        guard expected > 0 else { return }
                        let bytes = Int64(Double(file.size) * min(1, Double(sent) / Double(expected)))
                        Task { await self?.progress(file.id, bytes) }
                    }
                }
            }

            if primaryAsset.mediaType == .livePhoto {
                return primaryAsset
            }

            let motionHash = try await Self.hash(motionURL)
            let motionName = file.photo?.motionFilename.flatMap { $0.isEmpty ? nil : $0 } ?? motionURL.lastPathComponent
            let dirPrefix = (snapshot.relPath as NSString).deletingLastPathComponent
            let motionRelPath = dirPrefix.isEmpty ? motionName : "\(dirPrefix)/\(motionName)"
            let motionReq = UploadSessionInitRequest(
                filename: motionName,
                relPath: motionRelPath,
                mimeType: HalideArkAPIClient.inferMimeType(forFilename: motionName),
                blake3: motionHash.hex,
                totalSize: motionHash.size,
                uploadSource: options.uploadSource,
                flattenCameraDirs: options.flattenCameraDirs,
                policyID: options.policyID,
                endpointIDs: options.manualEndpointIDs,
                tags: options.tags,
                pairAssetID: primaryAsset.id,
                isPublic: options.isPublic
            )
            let primarySize = file.size
            return try await api.uploadResumable(fileURL: motionURL, request: motionReq) { motionSent in
                await self.progress(file.id, primarySize + motionSent)
            }
        }

        if !snapshot.isLivePhoto && file.size >= Self.multipartLimit {
            let request = UploadSessionInitRequest(
                filename: snapshot.filename, relPath: snapshot.relPath, mimeType: mime,
                blake3: file.item.blake3, totalSize: file.size, uploadSource: options.uploadSource,
                flattenCameraDirs: options.flattenCameraDirs, policyID: options.policyID,
                endpointIDs: options.manualEndpointIDs, tags: options.tags, isPublic: options.isPublic
            )
            return try await api.uploadResumable(fileURL: file.url, request: request) { bytes in
                await self.progress(file.id, bytes)
            }
        }
        return try await APIClientStubRetry.run {
            try await self.api.uploadMultipart(
                fileURL: file.url, filename: snapshot.filename, mimeType: mime,
                motionFileURL: file.photo?.motionFileURL, motionFilename: file.photo?.motionFilename,
                relPath: snapshot.relPath, options: options, liveContentID: file.photo?.liveContentID
            ) { [weak self] sent, expected in
                guard expected > 0 else { return }
                let bytes = Int64(Double(snapshot.totalBytes) * min(1, Double(sent) / Double(expected)))
                Task { await self?.progress(file.id, bytes) }
            }
        }
    }

    private func progress(_ id: UUID, _ bytes: Int64) {
        guard let task = tasks.first(where: { $0.id == id }), task.state == .uploading,
              bytes > task.uploadedBytes else { return }
        task.uploadedBytes = bytes
        publish(save: false)
    }

    // MARK: - Background processing

    public nonisolated func registerBackgroundTask() {
        let shouldRegister = Self.bgRegisteredLock.withLock { registered -> Bool in
            if registered { return false }
            registered = true
            return true
        }
        guard shouldRegister else { return }

        BGTaskScheduler.shared.register(forTaskWithIdentifier: Self.backgroundID, using: .main) { [weak self] task in
            guard let self, let processing = task as? BGProcessingTask else {
                task.setTaskCompleted(success: false)
                return
            }
            if UserDefaults.standard.bool(forKey: Self.wifiBackupDefaultsKey) {
                self.scheduleBackgroundBackup()
            }
            // BGProcessingTask is non-Sendable. Serialize expiration setup and completion.
            let handle = OSAllocatedUnfairLock(uncheckedState: processing)
            handle.withLock { background in
                let operation = Task {
                    let success = await self.runBackgroundBackup()
                    handle.withLock { $0.setTaskCompleted(success: success) }
                }
                background.expirationHandler = { operation.cancel() }
            }
        }
    }

    public nonisolated func scheduleBackgroundBackup() {
        guard UserDefaults.standard.bool(forKey: Self.wifiBackupDefaultsKey) else { return }
        let request = BGProcessingTaskRequest(identifier: Self.backgroundID)
        request.requiresNetworkConnectivity = true
        request.requiresExternalPower = true
        request.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
        do { try BGTaskScheduler.shared.submit(request) } catch {
            logger.error("Cannot schedule the backup. \(error.localizedDescription)")
        }
    }

    private func runBackgroundBackup() async -> Bool {
        guard UserDefaults.standard.bool(forKey: Self.wifiBackupDefaultsKey) else { return true }
        guard openQueue() else { return false }
        while isConnected == nil && !Task.isCancelled { try? await Task.sleep(for: .milliseconds(100)) }
        guard isConnected == true, isUnmetered, !Task.isCancelled else { return false }

        let albumID = UserDefaults.standard.string(forKey: Self.backupAlbumIDDefaultsKey) ?? ""
        if !albumID.isEmpty {
            let folder = UserDefaults.standard.string(forKey: Self.backupFolderDefaultsKey) ?? ""
            let source = UserDefaults.standard.string(forKey: Self.backupSourceDefaultsKey) ?? "iPhone"
            _ = scanAlbumIncremental(
                albumIdentifier: albumID,
                options: UploadBatchOptions(targetFolderPath: folder, flattenCameraDirs: true, uploadSource: source)
            )
        }

        startIfReady()
        if let worker {
            await withTaskCancellationHandler {
                await worker.value
            } onCancel: {
                worker.cancel()
            }
        }
        return !Task.isCancelled && tasks.allSatisfy { $0.state.isFinished }
    }
}

private extension UploadTaskState {
    var isActive: Bool { self == .hashing || self == .prechecking || self == .uploading }
    var isFinished: Bool { self == .completed || self == .skippedDuplicate }
}

private enum APIClientStubRetry {
    static func run<T>(
        maxAttempts: Int = 3,
        isolation: isolated (any Actor)? = #isolation,
        operation: () async throws -> T
    ) async throws -> T {
        var attempt = 0
        while true {
            try Task.checkCancellation()
            do {
                return try await operation()
            } catch {
                try Task.checkCancellation()
                attempt += 1
                let retryable: Bool
                if let apiErr = error as? HalideAPIError {
                    switch apiErr {
                    case .transport:
                        retryable = true
                    case .serverError(let code, _):
                        retryable = code == 408 || code == 429 || code >= 500
                    default:
                        retryable = false
                    }
                } else {
                    retryable = false
                }
                guard attempt < maxAttempts, retryable else {
                    throw error
                }
                try await Task.sleep(for: .milliseconds(400 * attempt * attempt))
            }
        }
    }
}
#endif
