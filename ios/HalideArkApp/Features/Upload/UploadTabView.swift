import BackgroundTasks
import Observation
import Photos
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers
#if canImport(UIKit)
import UIKit
#endif

private struct PickedTemporaryMediaFile: Transferable, Sendable {
    let fileURL: URL
    let filename: String

    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .item) { received in
            let dir = FileManager.default.temporaryDirectory
                .appending(path: PhotoKitExtractor.tempSubdirectoryName, directoryHint: .isDirectory)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let originalName = received.file.lastPathComponent
            let ext = (originalName as NSString).pathExtension
            let dest = dir
                .appending(path: "picker-\(UUID().uuidString)")
                .appendingPathExtension(ext.isEmpty ? "bin" : ext)
            if FileManager.default.fileExists(atPath: dest.path) {
                try FileManager.default.removeItem(at: dest)
            }
            try FileManager.default.copyItem(at: received.file, to: dest)
            return PickedTemporaryMediaFile(
                fileURL: dest,
                filename: originalName.isEmpty ? dest.lastPathComponent : originalName
            )
        }
    }
}

public struct SystemAlbumSnapshot: Identifiable, Hashable, Sendable {
    public let id: String
    public let title: String
    public let assetCount: Int
    public let isSmartAlbum: Bool
}

@MainActor
@Observable
final class UploadTabViewModel {
    enum StorageTargetMode: String, CaseIterable, Identifiable {
        case policy
        case manual

        var id: String { rawValue }

        var label: String {
            switch self {
            case .policy: return "存储策略组"
            case .manual: return "手动勾选存储池"
            }
        }
    }

    private static let wifiBackupKey = "halideark.wifi_background_backup"
    private static let wifiOnlyUploadKey = "halideark.wifi_only_upload"
    private static let backupAlbumIDKey = "halideark.backup_album_id"
    private static let backupFolderKey = "halideark.backup_folder_path"
    private static let backupSourceKey = "halideark.backup_upload_source"

    let dependencies: AppDependencies

    // Server metadata
    var folderTree: [FolderNode] = []
    var policies: [StoragePolicy] = []
    var endpoints: [StorageEndpoint] = []
    var uploadSources: [String] = []
    var availableTags: [TagItem] = []

    // Upload options (aligned with Web Studio)
    var targetFolderPath: String = ""
    var flattenCameraDirs: Bool = true
    var storageMode: StorageTargetMode = .policy
    var selectedPolicyID: String?
    private var hasLoadedTargets = false
    var metadataError: String?

    var writableEndpoints: [StorageEndpoint] {
        endpoints.filter { $0.isEnabled && !$0.isPublicEdge }
    }

    var canEnqueue: Bool {
        hasLoadedTargets && (storageMode == .policy || !selectedManualEndpointIDs.isEmpty)
    }

    var selectedManualEndpointIDs: Set<String> = []
    var uploadSource: String
    private let defaultSource: String
    var selectedExistingTags: Set<String> = []
    var customTagsInput: String = ""

    // System albums & incremental backup
    var photoAuthStatus: PHAuthorizationStatus = PHPhotoLibrary.authorizationStatus(for: .readWrite)
    var systemAlbums: [SystemAlbumSnapshot] = []
    var selectedAlbumID: String = UserDefaults.standard.string(forKey: "halideark.backup_album_id") ?? "" {
        didSet {
            UserDefaults.standard.set(selectedAlbumID, forKey: Self.backupAlbumIDKey)
        }
    }
    var isScanningAlbum = false
    var isReadingAlbums = false
    var albumBackupMessage: String?

    var wifiOnlyUpload: Bool {
        didSet {
            UserDefaults.standard.set(wifiOnlyUpload, forKey: Self.wifiOnlyUploadKey)
            let engine = dependencies.uploadEngine
            let enabled = wifiOnlyUpload
            Task {
                await engine.setWiFiOnlyUpload(enabled)
                self.isPausedForWiFiOnly = await engine.isPausedForWiFiOnly()
            }
        }
    }

    var isPausedForWiFiOnly: Bool = false

    var wifiBackgroundBackup: Bool {
        didSet {
            UserDefaults.standard.set(wifiBackgroundBackup, forKey: Self.wifiBackupKey)
            UserDefaults.standard.set(targetFolderPath, forKey: Self.backupFolderKey)
            UserDefaults.standard.set(uploadSource, forKey: Self.backupSourceKey)
            if wifiBackgroundBackup {
                dependencies.uploadEngine.scheduleBackgroundBackup()
            } else {
                BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: "com.halideark.app.backup")
            }
        }
    }

    // Live transfer queue
    var tasks: [UploadTaskSnapshot] = []
    var isEnqueuingPicker = false
    var statusError: String?

    init(dependencies: AppDependencies) {
        self.dependencies = dependencies
        #if canImport(UIKit)
        self.defaultSource = UIDevice.current.name
        #else
        self.defaultSource = "iPhone"
        #endif
        self.uploadSource = defaultSource
        self.wifiOnlyUpload = UserDefaults.standard.bool(forKey: Self.wifiOnlyUploadKey)
        self.wifiBackgroundBackup = UserDefaults.standard.bool(forKey: Self.wifiBackupKey)
    }

    var activeCount: Int {
        tasks.filter { [.queued, .hashing, .prechecking, .uploading].contains($0.state) }.count
    }

    var completedCount: Int {
        tasks.filter { $0.state == .completed }.count
    }

    var skippedCount: Int {
        tasks.filter { $0.state == .skippedDuplicate }.count
    }

    var failedCount: Int {
        tasks.filter { $0.state == .failed }.count
    }

    func buildOptions() -> UploadBatchOptions {
        let customTags = customTagsInput
            .split(whereSeparator: { $0 == "," || $0 == "，" })
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let combinedTags = Array(selectedExistingTags.union(customTags)).sorted()
        let cleanSource = uploadSource.trimmingCharacters(in: .whitespacesAndNewlines)

        return UploadBatchOptions(
            targetFolderPath: targetFolderPath.trimmingCharacters(in: CharacterSet(charactersIn: "/ \n\t")),
            flattenCameraDirs: flattenCameraDirs,
            uploadSource: cleanSource.isEmpty ? defaultSource : cleanSource,
            policyID: storageMode == .policy ? selectedPolicyID : nil,
            manualEndpointIDs: storageMode == .manual ? Array(selectedManualEndpointIDs).sorted() : [],
            tags: combinedTags,
            isPublic: false
        )
    }

    func loadMetadata() async {
        let api = dependencies.api
        async let folders = api.fetchFolderTree()
        async let policiesRequest = api.fetchStoragePolicies()
        async let endpointsRequest = api.fetchStorageEndpoints()
        async let sources = api.fetchUploadSources()
        async let tags = api.fetchTags()

        do {
            let targets = try await (policiesRequest, endpointsRequest)
            guard !Task.isCancelled else { return }
            (policies, endpoints) = targets
            if !policies.contains(where: { $0.id == selectedPolicyID }) {
                selectedPolicyID = policies.first(where: \.isDefault)?.id ?? policies.first?.id
            }
            if hasLoadedTargets {
                selectedManualEndpointIDs.formIntersection(writableEndpoints.map(\.id))
            } else {
                selectedManualEndpointIDs = Set(writableEndpoints.filter(\.isDefaultWrite).map(\.id))
            }
            hasLoadedTargets = true

            let metadata = try await (folders, sources, tags)
            guard !Task.isCancelled else { return }
            (folderTree, uploadSources, availableTags) = metadata
            metadataError = nil
        } catch {
            if !Task.isCancelled { metadataError = error.localizedDescription }
        }
    }

    func observeQueue() async {
        let stream = await dependencies.uploadEngine.updatesStream()
        tasks = await dependencies.uploadEngine.loadQueue()
        isPausedForWiFiOnly = await dependencies.uploadEngine.isPausedForWiFiOnly()
        for await snapshot in stream {
            if Task.isCancelled { break }
            tasks = snapshot
            isPausedForWiFiOnly = await dependencies.uploadEngine.isPausedForWiFiOnly()
        }
    }

    func handlePickedItems(_ items: [PhotosPickerItem]) async {
        guard !items.isEmpty, !isEnqueuingPicker, canEnqueue else { return }
        isEnqueuingPicker = true
        statusError = nil
        defer { isEnqueuingPicker = false }

        let options = buildOptions()
        var identifiers: [String] = []
        var fallbackItems: [PhotosPickerItem] = []

        for item in items {
            if let identifier = item.itemIdentifier, !identifier.isEmpty {
                identifiers.append(identifier)
            } else {
                fallbackItems.append(item)
            }
        }

        if !identifiers.isEmpty {
            await dependencies.uploadEngine.enqueuePhotoIdentifiers(identifiers, options: options)
        }

        // Stream fallback picker items on disk and delete the temporary copy immediately after staging.
        for item in fallbackItems {
            guard !Task.isCancelled else { return }
            do {
                if let pickedFile = try await item.loadTransferable(type: PickedTemporaryMediaFile.self) {
                    defer { try? FileManager.default.removeItem(at: pickedFile.fileURL) }
                    await dependencies.uploadEngine.enqueueLocalFile(
                        url: pickedFile.fileURL,
                        filename: pickedFile.filename,
                        options: options
                    )
                    continue
                }
                guard let data = try await item.loadTransferable(type: Data.self), !data.isEmpty else {
                    statusError = "无法读取所选媒体的原始文件。"
                    continue
                }
                let ext = item.supportedContentTypes.compactMap(\.preferredFilenameExtension).first ?? "bin"
                let url = try await Self.writeTemporaryFile(data, extension: ext)
                defer { try? FileManager.default.removeItem(at: url) }
                await dependencies.uploadEngine.enqueueLocalFile(url: url, filename: url.lastPathComponent, options: options)
            } catch {
                statusError = "读取所选媒体失败。\(error.localizedDescription)"
            }
        }
    }

    private nonisolated static func writeTemporaryFile(_ data: Data, extension ext: String) async throws -> URL {
        try Task.checkCancellation()
        let dir = FileManager.default.temporaryDirectory
            .appending(path: PhotoKitExtractor.tempSubdirectoryName, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let url = dir
            .appending(component: "HALIDE_\(UUID().uuidString)")
            .appendingPathExtension(ext)
        try data.write(to: url, options: .atomic)
        return url
    }

    func requestPhotoPermissionAndLoadAlbums() async {
        photoAuthStatus = await PHPhotoLibrary.requestAuthorization(for: .readWrite)
        await refreshSystemAlbumsIfAuthorized()
    }

    func refreshSystemAlbumsIfAuthorized() async {
        photoAuthStatus = PHPhotoLibrary.authorizationStatus(for: .readWrite)
        guard photoAuthStatus == .authorized || photoAuthStatus == .limited else {
            systemAlbums = []
            selectedAlbumID = ""
            return
        }

        guard !isReadingAlbums else { return }
        isReadingAlbums = true
        defer { isReadingAlbums = false }
        let albums = await Self.readAlbums()
        guard !Task.isCancelled, photoAuthStatus == .authorized || photoAuthStatus == .limited else { return }
        systemAlbums = albums
        if !albums.contains(where: { $0.id == selectedAlbumID }) {
            selectedAlbumID = ""
        }
    }

    private nonisolated static func readAlbums() async -> [SystemAlbumSnapshot] {
        var collected: [SystemAlbumSnapshot] = []
        var seen = Set<String>()
        for type in [PHAssetCollectionType.smartAlbum, .album] {
            let collections = PHAssetCollection.fetchAssetCollections(with: type, subtype: .any, options: nil)
            for index in 0..<collections.count {
                guard !Task.isCancelled else { return [] }
                let collection = collections.object(at: index)
                guard seen.insert(collection.localIdentifier).inserted else { continue }
                let count = PHAsset.fetchAssets(in: collection, options: nil).count
                guard type == .album || count > 0 else { continue }
                collected.append(SystemAlbumSnapshot(
                    id: collection.localIdentifier,
                    title: collection.localizedTitle ?? (type == .smartAlbum ? "系统相簿" : "自定义相簿"),
                    assetCount: count,
                    isSmartAlbum: type == .smartAlbum
                ))
            }
        }
        return collected
    }

    func scanSelectedAlbum() async {
        guard !selectedAlbumID.isEmpty, !isScanningAlbum, canEnqueue else { return }
        isScanningAlbum = true
        albumBackupMessage = nil
        defer { isScanningAlbum = false }

        let count = await dependencies.uploadEngine.scanAlbumIncremental(
            albumIdentifier: selectedAlbumID,
            options: buildOptions()
        )
        albumBackupMessage = count > 0 ? "已加入 \(count) 项增量备份任务。" : "所选相簿内无新增待备份素材。"
    }

    func createFolder(path: String) async throws {
        let created = try await dependencies.api.createFolder(path: path)
        targetFolderPath = created.displayPath
        folderTree = (try? await dependencies.api.fetchFolderTree()) ?? folderTree
    }

    func retryFailed() async {
        await dependencies.uploadEngine.retryFailed()
    }

    func clearCompleted() async {
        await dependencies.uploadEngine.clearCompleted()
    }
}

public struct UploadTabView: View {
    @Bindable var session: AppSessionViewModel
    @Environment(\.colorScheme) private var scheme

    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @State private var viewModel: UploadTabViewModel
    @State private var pickedItems: [PhotosPickerItem] = []
    @State private var showFolderPicker = false

    public init(session: AppSessionViewModel) {
        self.session = session
        _viewModel = State(initialValue: UploadTabViewModel(dependencies: session.dependencies))
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        if let message = viewModel.metadataError {
                            NoirInlineErrorBanner(message: message)
                            Button("重新加载上传配置") {
                                Task { await viewModel.loadMetadata() }
                            }
                            .buttonStyle(NoirSecondaryButtonStyle())
                        }
                        quickPickerCard
                        systemAlbumBackupCard
                        uploadConfigurationCard
                        transferQueueCard
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                }
                .scrollDismissesKeyboard(.interactively)
                .refreshable {
                    await viewModel.loadMetadata()
                    await viewModel.refreshSystemAlbumsIfAuthorized()
                }
            }
            .navigationTitle("上传与备份")
            .navigationBarTitleDisplayMode(.large)
            .sheet(isPresented: $showFolderPicker) {
                UploadFolderTreeSheet(
                    folders: viewModel.folderTree,
                    selectedPath: $viewModel.targetFolderPath,
                    onCreateFolder: { path in
                        try await viewModel.createFolder(path: path)
                    }
                )
                .preferredColorScheme(session.appearance.colorScheme)
                .monospacedDigit()
            }
            .onChange(of: pickedItems) { _, newItems in
                guard !newItems.isEmpty else { return }
                pickedItems = []
                Task { await viewModel.handlePickedItems(newItems) }
            }
        }
        .task {
            await viewModel.loadMetadata()
        }
        .task {
            await viewModel.observeQueue()
        }
        .task(id: scenePhase) {
            if scenePhase == .active {
                await viewModel.refreshSystemAlbumsIfAuthorized()
            }
        }
    }

    // MARK: - 1. Native PhotosPicker Entry

    private var quickPickerCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                VStack(alignment: .leading, spacing: 3) {
                    Text("无损原件上传")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("直接流式读取 HEIC / RAW / Live Photo / 4K MOV 原件并计算 BLAKE3 秒传。")
                        .monospacedDigit()
                        .font(.caption)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
                Spacer()
            }

            let isEnqueuing = viewModel.isEnqueuingPicker
            let spinnerColor = NoirPalette.primaryButtonFg(scheme)
            PhotosPicker(
                selection: $pickedItems,
                maxSelectionCount: nil,
                matching: .any(of: [.images, .livePhotos, .videos]),
                preferredItemEncoding: .current,
                photoLibrary: .shared()
            ) {
                HStack(spacing: 8) {
                    if isEnqueuing {
                        ProgressView()
                            .controlSize(.small)
                            .tint(spinnerColor)
                    } else {
                        Image(systemName: "photo.badge.plus")
                    }
                    Text(isEnqueuing ? "正在加入队列" : "从系统相册选择照片 / 实况 / 视频")
                }
                .frame(maxWidth: .infinity)
            }
            .buttonStyle(NoirPrimaryButtonStyle())
            .disabled(viewModel.isEnqueuingPicker || !viewModel.canEnqueue)

            if viewModel.storageMode == .manual && viewModel.selectedManualEndpointIDs.isEmpty {
                Text("请在上传配置中选择至少一个私有存储池。")
                    .font(.caption)
                    .foregroundStyle(NoirPalette.muted(scheme))
            }

            if let err = viewModel.statusError {
                NoirInlineErrorBanner(message: err)
            }
        }
        .noirCard()
    }

    // MARK: - 2. System Album Incremental Backup

    private var systemAlbumBackupCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("系统相簿增量备份")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
                Spacer()
                if !viewModel.systemAlbums.isEmpty {
                    Text("\(viewModel.systemAlbums.count) 个相簿")
                        .font(.caption2)
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }

            if viewModel.photoAuthStatus == .authorized || viewModel.photoAuthStatus == .limited {
                if viewModel.isReadingAlbums && viewModel.systemAlbums.isEmpty {
                    ProgressView()
                        .tint(NoirPalette.text(scheme))
                } else if viewModel.systemAlbums.isEmpty {
                    Text("未读取到可用系统相簿。")
                        .font(.caption)
                        .foregroundStyle(NoirPalette.muted(scheme))
                } else {
                    Menu {
                        albumSection("系统相簿", smart: true)
                        albumSection("我的相簿", smart: false)
                    } label: {
                        HStack {
                            Image(systemName: "rectangle.stack")
                                .foregroundStyle(NoirPalette.muted(scheme))
                            if let selected = viewModel.systemAlbums.first(where: { $0.id == viewModel.selectedAlbumID }) {
                                Text(selected.title)
                                    .monospacedDigit()
                                    .font(.subheadline.weight(.medium))
                                    .foregroundStyle(NoirPalette.text(scheme))
                                Spacer()
                                Text("\(selected.assetCount) 项")
                                    .font(.caption)
                                    .monospacedDigit()
                                    .foregroundStyle(NoirPalette.muted(scheme))
                            } else {
                                Text("选择系统相簿")
                                    .font(.subheadline)
                                    .foregroundStyle(NoirPalette.muted(scheme))
                                Spacer()
                            }
                            Image(systemName: "chevron.up.chevron.down")
                                .font(.caption)
                                .foregroundStyle(NoirPalette.muted(scheme))
                        }
                        .noirInputField()
                    }
                    .buttonStyle(.plain)
                    .disabled(viewModel.isScanningAlbum)

                    Button {
                        Task { await viewModel.scanSelectedAlbum() }
                    } label: {
                        HStack(spacing: 8) {
                            if viewModel.isScanningAlbum {
                                ProgressView()
                                    .controlSize(.small)
                                    .tint(NoirPalette.text(scheme))
                            } else {
                                Image(systemName: "arrow.triangle.2.circlepath")
                            }
                            Text(viewModel.isScanningAlbum ? "正在比对增量" : "增量备份相簿")
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(NoirSecondaryButtonStyle())
                    .disabled(viewModel.isScanningAlbum || viewModel.selectedAlbumID.isEmpty || !viewModel.canEnqueue)

                    if let message = viewModel.albumBackupMessage {
                        Text(message)
                            .font(.caption)
                            .monospacedDigit()
                            .foregroundStyle(NoirPalette.muted(scheme))
                    }
                }
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    Text("授权读取系统照片库后，可对指定系统相簿执行按 BLAKE3 去重的增量备份。")
                        .monospacedDigit()
                        .font(.caption)
                        .foregroundStyle(NoirPalette.muted(scheme))
                    if viewModel.photoAuthStatus == .denied {
                        Button("前往系统设置") {
                            if let url = URL(string: UIApplication.openSettingsURLString) {
                                openURL(url)
                            }
                        }
                        .buttonStyle(NoirSecondaryButtonStyle())
                    } else if viewModel.photoAuthStatus == .restricted {
                        Text("系统已限制照片库访问。")
                            .font(.caption)
                    } else {
                        Button("授权访问系统相簿") {
                            Task { await viewModel.requestPhotoPermissionAndLoadAlbums() }
                        }
                        .buttonStyle(NoirSecondaryButtonStyle())
                    }
                }
            }

            Divider()
                .overlay(NoirPalette.border(scheme))

            Toggle(isOn: $viewModel.wifiOnlyUpload) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("仅在 Wi-Fi / 非计费网络下传输")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("关闭时允许在 5G/蜂窝网络、有线网卡与 VPN 下执行手动上传")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .tint(NoirPalette.text(scheme))

            if viewModel.isPausedForWiFiOnly {
                NoirInlineErrorBanner(message: "当前为蜂窝或受限网络，已按“仅在 Wi-Fi 下传输”设置暂停队列。")
            }

            Divider()
                .overlay(NoirPalette.border(scheme))

            Toggle(isOn: $viewModel.wifiBackgroundBackup) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Wi-Fi 后台自动增量备份")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("在充电与无线局域网环境下通过系统后台任务自动续传")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .tint(NoirPalette.text(scheme))
        }
        .noirCard()
    }

    @ViewBuilder
    private func albumSection(_ title: String, smart: Bool) -> some View {
        let albums = viewModel.systemAlbums.filter { $0.isSmartAlbum == smart }
        if !albums.isEmpty {
            Section(title) {
                ForEach(albums) { album in
                    Button {
                        viewModel.selectedAlbumID = album.id
                        viewModel.albumBackupMessage = nil
                    } label: {
                        Text("\(album.title) (\(album.assetCount))")
                            .monospacedDigit()
                    }
                }
            }
        }
    }

    // MARK: - 3. Upload Configuration Card (Aligned with Web Studio)

    private var uploadConfigurationCard: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("上传归档配置")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            // Target Server Folder
            VStack(alignment: .leading, spacing: 6) {
                Text("目标归档目录")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))

                Button {
                    showFolderPicker = true
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "folder")
                            .foregroundStyle(NoirPalette.muted(scheme))
                        Text(viewModel.targetFolderPath.isEmpty ? "根目录 (按原相对路径)" : viewModel.targetFolderPath)
                            .monospacedDigit()
                            .font(.subheadline)
                            .foregroundStyle(NoirPalette.text(scheme))
                            .lineLimit(1)
                        Spacer()
                        Text("选择 / 新建")
                            .font(.caption)
                            .foregroundStyle(NoirPalette.muted(scheme))
                        Image(systemName: "chevron.right")
                            .font(.caption2)
                            .foregroundStyle(NoirPalette.muted(scheme))
                    }
                    .noirInputField()
                }
                .buttonStyle(.plain)
            }

            Toggle(isOn: $viewModel.flattenCameraDirs) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("自动折叠相机空壳目录 (DCIM/100MEDIA)")
                        .monospacedDigit()
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("去除存储卡无意义层级，保留有效日期与事件目录")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .tint(NoirPalette.text(scheme))

            Divider()
                .overlay(NoirPalette.border(scheme))

            // Storage Target Mode
            VStack(alignment: .leading, spacing: 10) {
                Text("多存储写入目标")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))

                Picker("存储目标模式", selection: $viewModel.storageMode) {
                    ForEach(UploadTabViewModel.StorageTargetMode.allCases) { mode in
                        Text(mode.label).tag(mode)
                    }
                }
                .pickerStyle(.segmented)

                if viewModel.storageMode == .policy {
                    if viewModel.policies.isEmpty {
                        Text("服务端暂无存储策略组，将使用默认写入存储池。")
                            .font(.caption)
                            .foregroundStyle(NoirPalette.muted(scheme))
                    } else {
                        Picker("存储策略组", selection: $viewModel.selectedPolicyID) {
                            ForEach(viewModel.policies) { policy in
                                Text(policy.isDefault ? "\(policy.name) (默认)" : policy.name)
                                    .monospacedDigit()
                                    .tag(Optional(policy.id))
                            }
                        }
                        .pickerStyle(.menu)
                        .tint(NoirPalette.text(scheme))
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .noirInputField()

                        if let policy = viewModel.policies.first(where: { $0.id == viewModel.selectedPolicyID }) {
                            Text("同步 \(policy.syncEndpointIDs.count) 节点 / 异步 \(policy.asyncEndpointIDs.count) 节点")
                                .font(.caption2)
                                .monospacedDigit()
                                .foregroundStyle(NoirPalette.muted(scheme))
                        }
                    }
                } else {
                    let writableEndpoints = viewModel.writableEndpoints
                    if writableEndpoints.isEmpty {
                        Text("暂无可手动勾选的私有存储池。")
                            .font(.caption)
                            .foregroundStyle(NoirPalette.muted(scheme))
                    } else {
                        VStack(spacing: 8) {
                            ForEach(writableEndpoints) { ep in
                                let checked = viewModel.selectedManualEndpointIDs.contains(ep.id)
                                Button {
                                    if checked {
                                        viewModel.selectedManualEndpointIDs.remove(ep.id)
                                    } else {
                                        viewModel.selectedManualEndpointIDs.insert(ep.id)
                                    }
                                } label: {
                                    HStack(spacing: 10) {
                                        Image(systemName: checked ? "checkmark.square.fill" : "square")
                                            .foregroundStyle(checked ? NoirPalette.text(scheme) : NoirPalette.muted(scheme))
                                        Circle()
                                            .fill(NoirPalette.endpointHealthColor(for: ep.status, scheme: scheme))
                                            .frame(width: 7, height: 7)
                                        Text(ep.name)
                                            .monospacedDigit()
                                            .font(.subheadline.weight(.medium))
                                            .foregroundStyle(NoirPalette.text(scheme))
                                        Spacer()
                                        NoirMonoBadge(ep.driverType.rawValue.uppercased())
                                    }
                                    .padding(10)
                                    .background(NoirPalette.surface(scheme))
                                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                                            .stroke(checked ? NoirPalette.text(scheme) : NoirPalette.border(scheme), lineWidth: 1)
                                    )
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }
                }
            }

            Divider()
                .overlay(NoirPalette.border(scheme))

            // Upload source
            VStack(alignment: .leading, spacing: 8) {
                Text("上传源标记 (upload_source)")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))

                TextField("例如 iPhone 16 Pro", text: $viewModel.uploadSource)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .noirInputField()

                if !viewModel.uploadSources.isEmpty {
                    NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                        ForEach(viewModel.uploadSources, id: \.self) { src in
                            NoirFilterPill(title: src, isSelected: viewModel.uploadSource == src) {
                                viewModel.uploadSource = src
                            }
                        }
                    }
                }
            }

            Divider()
                .overlay(NoirPalette.border(scheme))

            // Batch Pre-Tags
            VStack(alignment: .leading, spacing: 8) {
                Text("批量预设标签")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))

                TextField("输入新标签，多个以逗号分隔", text: $viewModel.customTagsInput)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .noirInputField()

                if !viewModel.availableTags.isEmpty {
                    NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                        ForEach(viewModel.availableTags) { tag in
                            NoirFilterPill(
                                title: tag.name,
                                count: tag.assetCount,
                                isSelected: viewModel.selectedExistingTags.contains(tag.name)
                            ) {
                                if viewModel.selectedExistingTags.contains(tag.name) {
                                    viewModel.selectedExistingTags.remove(tag.name)
                                } else {
                                    viewModel.selectedExistingTags.insert(tag.name)
                                }
                            }
                        }
                    }
                }
            }
        }
        .noirCard()
    }

    // MARK: - 4. Live Transfer Queue

    private var transferQueueCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("实时传输队列")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
                Spacer()
                Text("共 \(viewModel.tasks.count) 项")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))
            }

            HStack(spacing: 8) {
                queueMetricBox(title: "进行中", value: viewModel.activeCount)
                queueMetricBox(title: "已完成", value: viewModel.completedCount)
                queueMetricBox(title: "秒传跳过", value: viewModel.skippedCount)
                queueMetricBox(title: "失败", value: viewModel.failedCount)
            }

            HStack(spacing: 10) {
                Button("重试失败") {
                    Task { await viewModel.retryFailed() }
                }
                .buttonStyle(NoirSecondaryButtonStyle())
                .disabled(viewModel.failedCount == 0)

                Button("清理已完成") {
                    Task { await viewModel.clearCompleted() }
                }
                .buttonStyle(NoirSecondaryButtonStyle())
                .disabled(viewModel.completedCount == 0 && viewModel.skippedCount == 0)

                Spacer()
            }

            if viewModel.tasks.isEmpty {
                Text("当前无活跃或历史传输任务。")
                    .font(.caption)
                    .foregroundStyle(NoirPalette.muted(scheme))
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.vertical, 16)
            } else {
                LazyVStack(spacing: 10) {
                    ForEach(viewModel.tasks) { task in
                        uploadTaskRow(task)
                    }
                }
            }
        }
        .noirCard()
    }

    private func queueMetricBox(title: String, value: Int) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title)
                .monospacedDigit()
                .font(.caption2)
                .foregroundStyle(NoirPalette.muted(scheme))
            Text("\(value)")
                .font(.subheadline.weight(.semibold))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.text(scheme))
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(10)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
    }

    private func uploadTaskRow(_ task: UploadTaskSnapshot) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Text(task.filename)
                    .monospacedDigit()
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.text(scheme))
                    .lineLimit(1)

                if task.isLivePhoto {
                    NoirMonoBadge("LIVE")
                } else if task.isVideo {
                    NoirMonoBadge("VIDEO")
                }

                Spacer(minLength: 6)

                Text(task.state.label)
                    .monospacedDigit()
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(NoirPalette.text(scheme))
            }

            if !task.relPath.isEmpty {
                Text(task.relPath)
                    .monospacedDigit()
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                    .lineLimit(1)
            }

            ProgressView(value: task.progress)
                .tint(NoirPalette.text(scheme))

            HStack {
                Text("\(HalideFormat.bytes(task.uploadedBytes)) / \(HalideFormat.bytes(task.totalBytes))")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))

                Spacer()

                Text("\(Int((task.progress * 100).rounded()))%")
                    .font(.caption2.weight(.medium))
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.text(scheme))
            }

            if task.state == .failed {
                Text(task.errorMessage.flatMap { $0.isEmpty ? nil : $0 } ?? "上传失败。")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.text(scheme))
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(10)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
    }
}

// MARK: - Server Folder Tree Selector Sheet

private struct UploadFolderTreeSheet: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    let folders: [FolderNode]
    @Binding var selectedPath: String
    let onCreateFolder: (String) async throws -> Void

    @State private var newFolderPath = ""
    @State private var isCreating = false
    @State private var errorMessage: String?

    private struct FlattenedFolder: Identifiable {
        let id: String
        let node: FolderNode
        let depth: Int
    }

    private var flattened: [FlattenedFolder] {
        var result: [FlattenedFolder] = []
        func walk(_ nodes: [FolderNode], depth: Int) {
            for node in nodes {
                result.append(FlattenedFolder(id: node.id, node: node, depth: depth))
                walk(node.children, depth: depth + 1)
            }
        }
        walk(folders, depth: 0)
        return result
    }

    var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 14) {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("快速新建目录")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(NoirPalette.muted(scheme))

                            HStack(spacing: 8) {
                                TextField("例如 2026Trip/Kyoto", text: $newFolderPath)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .noirInputField()

                                Button("新建目录", systemImage: "plus") {
                                    Task { await createNewFolder() }
                                }
                                .buttonStyle(NoirPrimaryButtonStyle())
                                .disabled(isCreating || newFolderPath.trimmingCharacters(in: CharacterSet(charactersIn: "/ \n\t")).isEmpty)
                            }

                            if let errorMessage {
                                NoirInlineErrorBanner(message: errorMessage)
                            }
                        }
                        .noirCard()

                        VStack(alignment: .leading, spacing: 8) {
                            Text("已有服务端目录")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(NoirPalette.muted(scheme))

                            folderRow(title: "根目录 (按原相对路径)", path: "", depth: 0, count: nil)

                            ForEach(flattened) { item in
                                folderRow(
                                    title: item.node.name,
                                    path: item.node.displayPath,
                                    depth: item.depth,
                                    count: item.node.assetCount
                                )
                            }
                        }
                        .noirCard()
                    }
                    .padding(16)
                }
            }
            .navigationTitle("选择目标目录")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                        .foregroundStyle(NoirPalette.text(scheme))
                }
            }
        }
    }

    private func folderRow(title: String, path: String, depth: Int, count: Int?) -> some View {
        let isSelected = selectedPath == path
        return Button {
            selectedPath = path
            dismiss()
        } label: {
            HStack(spacing: 8) {
                if depth > 0 {
                    Spacer()
                        .frame(width: CGFloat(depth) * 14)
                }
                Image(systemName: isSelected ? "checkmark.circle.fill" : "folder")
                    .font(.caption)
                    .foregroundStyle(isSelected ? NoirPalette.text(scheme) : NoirPalette.muted(scheme))
                Text(title)
                    .monospacedDigit()
                    .font(.subheadline.weight(isSelected ? .semibold : .regular))
                    .foregroundStyle(NoirPalette.text(scheme))
                    .lineLimit(1)
                Spacer()
                if let count {
                    Text("\(count)")
                        .font(.caption2)
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 9)
            .background(isSelected ? NoirPalette.surface(scheme) : Color.clear)
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(isSelected ? NoirPalette.text(scheme) : NoirPalette.border(scheme).opacity(0.6), lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
    }

    private func createNewFolder() async {
        let cleaned = newFolderPath.trimmingCharacters(in: CharacterSet(charactersIn: "/ \n\t"))
        guard !cleaned.isEmpty else { return }
        isCreating = true
        errorMessage = nil
        defer { isCreating = false }

        do {
            try await onCreateFolder(cleaned)
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
