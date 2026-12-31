import AVFoundation
import AVKit
import Photos
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

public struct DarkroomItem: Identifiable, Hashable, Sendable {
    public let id: String
    public let mediaType: MediaType
    public let originalFilename: String
    public let title: String
    public let width: Int
    public let height: Int
    public let aspectRatio: Double
    public let durationMS: Int?
    public let videoCodec: String?
    public let fps: Double?
    public let thumbHash: String
    public let fileSize: Int64
    public let capturedAt: Date?
    public let cameraMake: String?
    public let cameraModel: String?
    public let lensModel: String?
    public let focalLengthMM: Double?
    public let aperture: Double?
    public let shutterSpeed: String?
    public let iso: Int?
    public let folderPath: String?
    public let isPublic: Bool
    public let allowOriginal: Bool
    public let allowDownload: Bool
    public let mediaURL: String?
    public let liveVideoURL: String?
    public let downloadURL: String?
    public let adminAsset: AssetItem?

    public init(asset: AssetItem) {
        self.id = asset.id
        self.mediaType = asset.mediaType
        self.originalFilename = asset.originalFilename
        self.title = asset.title
        self.width = asset.width
        self.height = asset.height
        self.aspectRatio = asset.aspectRatio
        self.durationMS = asset.durationMS
        self.videoCodec = asset.videoCodec
        self.fps = asset.fps
        self.thumbHash = asset.thumbHash
        self.fileSize = asset.fileSize
        self.capturedAt = asset.capturedAt
        self.cameraMake = asset.cameraMake
        self.cameraModel = asset.cameraModel
        self.lensModel = asset.lensModel
        self.focalLengthMM = asset.focalLengthMM
        self.aperture = asset.aperture
        self.shutterSpeed = asset.shutterSpeed
        self.iso = asset.iso
        self.folderPath = asset.folderPath
        self.isPublic = false
        self.allowOriginal = true
        self.allowDownload = true
        self.mediaURL = nil
        self.liveVideoURL = nil
        self.downloadURL = nil
        self.adminAsset = asset
    }

    public init(publicAsset: PublicAssetItem) {
        self.id = publicAsset.id
        self.mediaType = publicAsset.mediaType
        self.originalFilename = publicAsset.originalFilename
        self.title = publicAsset.title
        self.width = publicAsset.width
        self.height = publicAsset.height
        self.aspectRatio = publicAsset.aspectRatio
        self.durationMS = publicAsset.durationMS
        self.videoCodec = publicAsset.videoCodec
        self.fps = publicAsset.fps
        self.thumbHash = publicAsset.thumbHash
        self.fileSize = publicAsset.fileSize
        self.capturedAt = publicAsset.capturedAt
        self.cameraMake = publicAsset.cameraMake
        self.cameraModel = publicAsset.cameraModel
        self.lensModel = publicAsset.lensModel
        self.focalLengthMM = publicAsset.focalLengthMM
        self.aperture = publicAsset.aperture
        self.shutterSpeed = publicAsset.shutterSpeed
        self.iso = publicAsset.iso
        self.folderPath = publicAsset.folderPath
        self.isPublic = true
        self.allowOriginal = publicAsset.allowOriginal
        self.allowDownload = publicAsset.allowDownload
        self.mediaURL = publicAsset.mediaURL
        self.liveVideoURL = publicAsset.liveVideoURL
        self.downloadURL = publicAsset.downloadURL
        self.adminAsset = nil
    }
}

public struct DarkroomPresentation: Identifiable, Sendable {
    public let id = UUID()
    public let items: [DarkroomItem]
    public let initialIndex: Int

    public init(items: [DarkroomItem], initialIndex: Int) {
        self.items = items
        self.initialIndex = max(0, min(initialIndex, max(items.count - 1, 0)))
    }
}

public struct DarkroomViewerView: View {
    @Environment(\.dismiss) private var dismiss

    public let items: [DarkroomItem]
    public let dependencies: AppDependencies
    public let serverURLString: String

    @State private var currentIndex: Int
    @State private var showChrome: Bool = true
    @State private var variantByID: [String: MediaVariant] = [:]
    @State private var activeZoomScale: CGFloat = 1.0
    @State private var showInspector: Bool = false
    @State private var showShareSheet: Bool = false
    @State private var isSavingToPhotos: Bool = false
    @State private var saveToastMessage: String?

    public init(
        items: [DarkroomItem],
        initialIndex: Int,
        dependencies: AppDependencies,
        serverURLString: String
    ) {
        self.items = items
        self.dependencies = dependencies
        self.serverURLString = serverURLString
        _currentIndex = State(initialValue: max(0, min(initialIndex, max(items.count - 1, 0))))
    }

    private var currentItem: DarkroomItem? {
        guard items.indices.contains(currentIndex) else { return nil }
        return items[currentIndex]
    }

    private func variant(for item: DarkroomItem) -> MediaVariant {
        variantByID[item.id] ?? .preview
    }

    public var body: some View {
        ZStack {
            NoirPalette.darkPage
                .ignoresSafeArea()

            if items.isEmpty {
                VStack(spacing: 12) {
                    Text("无可预览素材")
                        .font(.subheadline)
                        .foregroundStyle(NoirPalette.darkMuted)
                    Button("关闭") { dismiss() }
                        .buttonStyle(NoirSecondaryButtonStyle())
                }
            } else {
                TabView(selection: $currentIndex) {
                    ForEach(Array(items.enumerated()), id: \.element.id) { index, item in
                        slideView(for: item, index: index)
                            .tag(index)
                    }
                }
                .tabViewStyle(.page(indexDisplayMode: .never))
                .ignoresSafeArea()
                .onChange(of: currentIndex) { _, _ in
                    activeZoomScale = 1.0
                    if currentItem?.mediaType == .video {
                        showChrome = true
                    }
                }
            }

            if showChrome, let item = currentItem {
                VStack(spacing: 0) {
                    topControlBar(for: item)
                    Spacer()
                    bottomMetadataBar(for: item)
                }
                .transition(.opacity)
            }

            if let saveToastMessage {
                VStack {
                    Text(saveToastMessage)
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(NoirPalette.darkText)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 8)
                        .background(NoirPalette.darkCard.opacity(0.95))
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.darkBorder, lineWidth: 1)
                        )
                        .padding(.top, 58)
                    Spacer()
                }
                .transition(.opacity)
            }
        }
        .monospacedDigit()
        .tint(NoirPalette.darkText)
        .preferredColorScheme(.dark)
        .statusBarHidden(!showChrome)
        .sheet(isPresented: $showInspector) {
            if let item = currentItem {
                DarkroomInspectorSheet(item: item, dependencies: dependencies)
                    .presentationDetents([.medium, .large])
                    .presentationDragIndicator(.visible)
            }
        }
        .sheet(isPresented: $showShareSheet) {
            if let item = currentItem, !item.isPublic {
                ShareConfigSheetView(
                    target: .assets(ids: [item.id], suggestedTitle: item.originalFilename),
                    dependencies: dependencies,
                    serverURLString: serverURLString
                )
            }
        }
    }

    @ViewBuilder
    private func slideView(for item: DarkroomItem, index: Int) -> some View {
        let isActive = currentIndex == index
        if item.mediaType == .video {
            DarkroomVideoSlideView(
                item: item,
                isActive: isActive,
                dependencies: dependencies
            )
        } else {
            ZoomableDarkroomPhotoView(
                item: item,
                variant: variant(for: item),
                isActive: isActive,
                dependencies: dependencies,
                onZoomChanged: { scale in
                    if isActive {
                        activeZoomScale = scale
                    }
                },
                onSingleTap: {
                    withAnimation(.easeInOut(duration: 0.18)) {
                        showChrome.toggle()
                    }
                }
            )
        }
    }

    private func topControlBar(for item: DarkroomItem) -> some View {
        HStack(spacing: 10) {
            Button {
                dismiss()
            } label: {
                Image(systemName: "xmark")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(NoirPalette.darkText)
                    .frame(width: 36, height: 36)
                    .background(NoirPalette.darkCard.opacity(0.92))
                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .stroke(NoirPalette.darkBorder, lineWidth: 1)
                    )
            }
            .buttonStyle(.plain)
            .accessibilityLabel("关闭暗房")

            Spacer(minLength: 6)

            if item.mediaType != .video && item.allowOriginal {
                qualitySwitcher(for: item)
            } else {
                Text("\(currentIndex + 1) / \(items.count)")
                    .font(.caption.weight(.medium))
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.darkText)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .background(NoirPalette.darkCard.opacity(0.92))
                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .stroke(NoirPalette.darkBorder, lineWidth: 1)
                    )
            }

            Spacer(minLength: 6)

            HStack(spacing: 8) {
                if !item.isPublic || item.allowDownload {
                    Button {
                        Task { await saveToSystemPhotoLibrary(item) }
                    } label: {
                        Group {
                            if isSavingToPhotos {
                                ProgressView()
                                    .controlSize(.small)
                                    .tint(NoirPalette.darkText)
                            } else {
                                Image(systemName: "arrow.down.to.line")
                                    .font(.subheadline.weight(.medium))
                                    .foregroundStyle(NoirPalette.darkText)
                            }
                        }
                        .frame(width: 36, height: 36)
                        .background(NoirPalette.darkCard.opacity(0.92))
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.darkBorder, lineWidth: 1)
                        )
                    }
                    .buttonStyle(.plain)
                    .disabled(isSavingToPhotos)
                    .accessibilityLabel("保存至系统相册")
                }

                if !item.isPublic {
                    Button {
                        showShareSheet = true
                    } label: {
                        Image(systemName: "square.and.arrow.up")
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(NoirPalette.darkText)
                            .frame(width: 36, height: 36)
                            .background(NoirPalette.darkCard.opacity(0.92))
                            .clipShape(.rect(cornerRadius: 12, style: .continuous))
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(NoirPalette.darkBorder, lineWidth: 1)
                            )
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("分享素材")
                }

                Button {
                    showInspector = true
                } label: {
                    Image(systemName: "info.circle")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.darkText)
                        .frame(width: 36, height: 36)
                        .background(NoirPalette.darkCard.opacity(0.92))
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.darkBorder, lineWidth: 1)
                        )
                }
                .buttonStyle(.plain)
                .accessibilityLabel("素材详情")
            }
        }
        .padding(.horizontal, 14)
        .padding(.top, 10)
    }

    private func qualitySwitcher(for item: DarkroomItem) -> some View {
        let active = variant(for: item)
        return HStack(spacing: 2) {
            qualitySegment(title: "2K 预览", selected: active == .preview) {
                variantByID[item.id] = .preview
            }
            qualitySegment(title: "无损原片", selected: active == .original) {
                variantByID[item.id] = .original
            }
        }
        .padding(3)
        .background(NoirPalette.darkCard.opacity(0.92))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.darkBorder, lineWidth: 1)
        )
    }

    private func qualitySegment(title: String, selected: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.caption.weight(selected ? .semibold : .medium))
                .monospacedDigit()
                .foregroundStyle(selected ? NoirPalette.darkPage : NoirPalette.darkMuted)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .background(selected ? NoirPalette.darkText : Color.clear)
                .clipShape(.rect(cornerRadius: 12, style: .continuous))
        }
        .buttonStyle(.plain)
    }

    private func bottomMetadataBar(for item: DarkroomItem) -> some View {
        let exposure = HalideFormat.exposure(
            focal: item.focalLengthMM,
            aperture: item.aperture,
            shutter: item.shutterSpeed,
            iso: item.iso
        )

        return HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 3) {
                Text(item.originalFilename)
                    .monospacedDigit()
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.darkText)
                    .lineLimit(1)

                HStack(spacing: 8) {
                    Text("\(currentIndex + 1) / \(items.count)")
                        .font(.caption2)
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.darkMuted)

                    if !exposure.isEmpty {
                        Text(exposure)
                            .font(.caption2)
                            .monospacedDigit()
                            .foregroundStyle(NoirPalette.darkMuted)
                            .lineLimit(1)
                    } else if item.mediaType == .video {
                        Text(HalideFormat.duration(ms: item.durationMS))
                            .font(.caption2)
                            .monospacedDigit()
                            .foregroundStyle(NoirPalette.darkMuted)
                    }
                }
            }

            Spacer(minLength: 8)

            Button {
                showInspector = true
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "chevron.up")
                        .font(.caption2.weight(.semibold))
                    Text("参数与副本")
                        .font(.caption2.weight(.medium))
                }
                .foregroundStyle(NoirPalette.darkText)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .background(NoirPalette.darkSurface)
                .clipShape(.rect(cornerRadius: 12, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .stroke(NoirPalette.darkBorder, lineWidth: 1)
                )
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(NoirPalette.darkCard.opacity(0.92))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.darkBorder, lineWidth: 1)
        )
        .padding(.horizontal, 14)
        .padding(.bottom, 12)
        .gesture(
            DragGesture(minimumDistance: 20)
                .onEnded { value in
                    if value.translation.height < -35 && activeZoomScale <= 1.02 {
                        showInspector = true
                    }
                }
        )
    }

    private func presentToast(_ message: String) {
        withAnimation(.easeInOut(duration: 0.18)) {
            saveToastMessage = message
        }
        Task {
            try? await Task.sleep(for: .seconds(2.5))
            await MainActor.run {
                if saveToastMessage == message {
                    withAnimation(.easeInOut(duration: 0.18)) {
                        saveToastMessage = nil
                    }
                }
            }
        }
    }

    private func saveToSystemPhotoLibrary(_ item: DarkroomItem) async {
        guard !isSavingToPhotos else { return }
        isSavingToPhotos = true
        defer { isSavingToPhotos = false }

        #if os(iOS)
        let status = await PHPhotoLibrary.requestAuthorization(for: .addOnly)
        guard status == .authorized || status == .limited else {
            presentToast("未授予系统相册写入权限")
            return
        }

        do {
            let ext = (item.originalFilename as NSString).pathExtension
            let cleanExt = ext.isEmpty ? (item.mediaType == .video ? "mov" : "jpg") : ext
            let downloadedPrimary: URL
            if item.isPublic {
                let targetPath = item.allowOriginal ? (item.downloadURL ?? item.mediaURL) : item.mediaURL
                downloadedPrimary = try await dependencies.api.downloadImageToTempFile(
                    assetID: item.id,
                    variant: item.allowOriginal ? .original : .preview,
                    isPublic: true,
                    overridePathOrURL: targetPath
                )
            } else {
                downloadedPrimary = try await dependencies.api.downloadSignedFileToTemp(
                    assetID: item.id,
                    component: .primary,
                    variant: .original
                )
            }
            let primaryNamed = FileManager.default.temporaryDirectory
                .appendingPathComponent("halide-save-\(UUID().uuidString).\(cleanExt)")
            try FileManager.default.moveItem(at: downloadedPrimary, to: primaryNamed)
            defer { try? FileManager.default.removeItem(at: primaryNamed) }

            var pairedVideoNamed: URL?
            if item.mediaType == .livePhoto {
                if item.isPublic, let livePath = item.liveVideoURL {
                    if let dl = try? await dependencies.api.downloadImageToTempFile(
                        assetID: item.id,
                        variant: .original,
                        isPublic: true,
                        overridePathOrURL: livePath
                    ) {
                        let movTarget = FileManager.default.temporaryDirectory
                            .appendingPathComponent("halide-save-live-\(UUID().uuidString).MOV")
                        try? FileManager.default.moveItem(at: dl, to: movTarget)
                        pairedVideoNamed = movTarget
                    }
                } else if !item.isPublic {
                    if let dl = try? await dependencies.api.downloadSignedFileToTemp(
                        assetID: item.id,
                        component: .liveVideo,
                        variant: .original
                    ) {
                        let movTarget = FileManager.default.temporaryDirectory
                            .appendingPathComponent("halide-save-live-\(UUID().uuidString).MOV")
                        try? FileManager.default.moveItem(at: dl, to: movTarget)
                        pairedVideoNamed = movTarget
                    }
                }
            }
            defer {
                if let pairedVideoNamed {
                    try? FileManager.default.removeItem(at: pairedVideoNamed)
                }
            }

            let mediaType = item.mediaType
            let motionToSave = pairedVideoNamed
            try await PHPhotoLibrary.shared().performChanges {
                let req = PHAssetCreationRequest.forAsset()
                if mediaType == .video {
                    req.addResource(with: .video, fileURL: primaryNamed, options: nil)
                } else {
                    req.addResource(with: .photo, fileURL: primaryNamed, options: nil)
                    if let motionToSave {
                        req.addResource(with: .pairedVideo, fileURL: motionToSave, options: nil)
                    }
                }
            }
            presentToast("已保存至系统相册")
        } catch {
            presentToast("保存失败：\(error.localizedDescription)")
        }
        #endif
    }
}

// MARK: - Zoomable Photo & Live Photo Slide

private struct ZoomableDarkroomPhotoView: View {
    let item: DarkroomItem
    let variant: MediaVariant
    let isActive: Bool
    let dependencies: AppDependencies
    let onZoomChanged: (CGFloat) -> Void
    let onSingleTap: () -> Void

    @State private var displayedImage: PlatformImage?
    @State private var placeholderImage: PlatformImage?
    @State private var isLoadingVariant = false
    @State private var loadError: String?

    @State private var scale: CGFloat = 1.0
    @State private var zoomResetToken = UUID()

    // Live Photo state (@GestureState auto-resets if system interrupts the gesture)
    @GestureState private var isPressingLive = false
    @State private var isPlayingLive = false
    @State private var isLoadingLive = false
    @State private var livePlayer: AVPlayer?
    @State private var cachedLiveURL: URL?
    @State private var cachedLiveExpiresAt: Date?
    @State private var livePlaybackTask: Task<Void, Never>?

    private let maxZoom: CGFloat = 4.0

    var body: some View {
        ZStack {
            NoirPalette.darkPage

            #if canImport(UIKit)
            if let image = displayedImage ?? placeholderImage {
                UIKitZoomableImageContainer(
                    image: image,
                    maxZoomScale: maxZoom,
                    resetToken: zoomResetToken,
                    onZoomChanged: { newScale in
                        scale = newScale
                        onZoomChanged(newScale)
                    },
                    onSingleTap: onSingleTap
                )
                .ignoresSafeArea()
            } else {
                ProgressView()
                    .tint(NoirPalette.darkText)
            }
            #else
            if let image = displayedImage ?? placeholderImage {
                platformSwiftUIImage(image)
                    .resizable()
                    .scaledToFit()
            } else {
                ProgressView()
                    .tint(NoirPalette.darkText)
            }
            #endif

            if item.mediaType == .livePhoto, let livePlayer {
                LivePhotoPlayerSurface(player: livePlayer)
                    .opacity(isPlayingLive ? 1 : 0)
                    .animation(.easeInOut(duration: 0.2), value: isPlayingLive)
                    .allowsHitTesting(false)
            }

            // Top-left Live Photo indicator & dedicated press-hold trigger
            if item.mediaType == .livePhoto {
                VStack {
                    HStack {
                        liveBadge
                            .gesture(liveHoldGesture)
                        Spacer()
                    }
                    Spacer()
                }
                .padding(.top, 64)
                .padding(.leading, 14)
            }

            // Top-right Zoom factor badge while zoomed
            if scale > 1.02 {
                VStack {
                    HStack {
                        Spacer()
                        Text(String(format: "%.1fx", scale))
                            .font(.caption.weight(.semibold))
                            .monospacedDigit()
                            .foregroundStyle(NoirPalette.darkText)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(NoirPalette.darkCard.opacity(0.9))
                            .clipShape(.rect(cornerRadius: 12, style: .continuous))
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(NoirPalette.darkBorder, lineWidth: 1)
                            )
                    }
                    Spacer()
                }
                .padding(.top, 64)
                .padding(.trailing, 14)
                .allowsHitTesting(false)
            }

            // Loading indicator when fetching original lossless file
            if isLoadingVariant {
                VStack {
                    Spacer()
                    HStack(spacing: 8) {
                        ProgressView()
                            .controlSize(.small)
                            .tint(NoirPalette.darkText)
                        Text(variant == .original ? "正在加载无损原片" : "正在加载预览")
                            .font(.caption)
                            .foregroundStyle(NoirPalette.darkText)
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .background(NoirPalette.darkCard.opacity(0.92))
                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .stroke(NoirPalette.darkBorder, lineWidth: 1)
                    )
                    .padding(.bottom, 86)
                }
                .allowsHitTesting(false)
            } else if let loadError {
                VStack {
                    Spacer()
                    NoirInlineErrorBanner(message: loadError)
                        .padding(.horizontal, 20)
                        .padding(.bottom, 86)
                }
            }
        }
        .simultaneousGesture(scale <= 1.02 && item.mediaType == .livePhoto ? liveHoldGesture : nil)
        .onChange(of: isPressingLive) { _, pressing in
            if pressing {
                if scale <= 1.02 {
                    startLivePhoto()
                }
            } else {
                stopLivePhoto()
            }
        }
        .task(id: "\(item.id)_\(variant.rawValue)") {
            await loadPhotoData()
        }
        .onChange(of: isActive) { _, active in
            if !active {
                stopLivePhoto(releasePlayer: true)
                cachedLiveURL = nil
                cachedLiveExpiresAt = nil
                resetZoom()
            }
        }
        .onDisappear {
            stopLivePhoto(releasePlayer: true)
        }
    }

    private var liveBadge: some View {
        HStack(spacing: 5) {
            if isLoadingLive {
                ProgressView()
                    .controlSize(.mini)
                    .tint(NoirPalette.darkText)
            } else {
                Image(systemName: "livephoto")
                    .font(.caption.weight(.semibold))
            }
            Text(isPlayingLive ? "LIVE 播放中" : "长按播放 LIVE")
                .font(.caption2.weight(.semibold))
        }
        .foregroundStyle(isPlayingLive ? NoirPalette.darkPage : NoirPalette.darkText)
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
        .background(isPlayingLive ? NoirPalette.darkText : NoirPalette.darkCard.opacity(0.88))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.darkBorder, lineWidth: 1)
        )
    }

    private var liveHoldGesture: some Gesture {
        LongPressGesture(minimumDuration: 0.24)
            .sequenced(before: DragGesture(minimumDistance: 0))
            .updating($isPressingLive) { value, state, _ in
                if case .second(true, _) = value {
                    state = true
                }
            }
    }

    private func resetZoom() {
        scale = 1.0
        zoomResetToken = UUID()
        onZoomChanged(1.0)
    }

    private func loadPhotoData() async {
        loadError = nil

        if placeholderImage == nil {
            let thumbKey = "\(item.isPublic ? "pub" : "adm")_thumb_\(item.id)"
            if let cachedThumb = await dependencies.thumbCache.loadImage(key: thumbKey) {
                placeholderImage = cachedThumb
            } else if !item.thumbHash.isEmpty,
                      let decoded = dependencies.thumbHash.decodeImage(base64: item.thumbHash) {
                placeholderImage = decoded
            }
        }

        isLoadingVariant = true
        defer { isLoadingVariant = false }

        do {
            let maxEdge = variant == .original ? 4096 : 2048
            let publicOverride: String?
            if item.isPublic {
                publicOverride = (variant == .original && item.allowOriginal)
                    ? (item.downloadURL ?? item.mediaURL)
                    : item.mediaURL
            } else {
                publicOverride = nil
            }
            let fileURL = try await dependencies.api.downloadImageToTempFile(
                assetID: item.id,
                variant: variant,
                isPublic: item.isPublic,
                overridePathOrURL: publicOverride
            )
            defer { try? FileManager.default.removeItem(at: fileURL) }
            guard !Task.isCancelled else { return }
            if let image = await DownsampledImageDecoder.decode(fileURL: fileURL, maxPixelSize: maxEdge) {
                guard !Task.isCancelled else { return }
                displayedImage = image
            } else {
                loadError = "图像解码失败。"
            }
        } catch {
            if !Task.isCancelled {
                loadError = error.localizedDescription
            }
        }
    }

    private func startLivePhoto() {
        #if canImport(UIKit)
        let generator = UIImpactFeedbackGenerator(style: .light)
        generator.impactOccurred()
        try? AVAudioSession.sharedInstance().setCategory(.ambient, mode: .default)
        #endif

        livePlaybackTask?.cancel()
        livePlaybackTask = Task {
            isLoadingLive = true
            defer { isLoadingLive = false }

            do {
                let url: URL
                let now = Date()
                if let cachedLiveURL,
                   let exp = cachedLiveExpiresAt,
                   now < exp {
                    url = cachedLiveURL
                } else if item.isPublic {
                    guard let rawPath = item.liveVideoURL,
                          let resolved = await dependencies.api.resolveAbsoluteURL(pathOrURL: rawPath) else {
                        loadError = "实况视频地址不可用。"
                        return
                    }
                    cachedLiveURL = resolved
                    cachedLiveExpiresAt = now.addingTimeInterval(300)
                    url = resolved
                } else {
                    let signed = try await dependencies.api.fetchSignedStreamURL(
                        assetID: item.id,
                        component: .liveVideo,
                        variant: .original,
                        download: false
                    )
                    cachedLiveURL = signed
                    cachedLiveExpiresAt = now.addingTimeInterval(600)
                    url = signed
                }

                guard !Task.isCancelled else { return }

                let playerItem = AVPlayerItem(url: url)
                let player = AVPlayer(playerItem: playerItem)
                player.isMuted = false
                livePlayer?.pause()
                livePlayer?.replaceCurrentItem(with: nil)
                livePlayer = player
                isLoadingLive = false
                isPlayingLive = true
                player.play()

                await withTaskGroup(of: Bool.self) { group in
                    group.addTask {
                        for await _ in NotificationCenter.default.notifications(
                            named: .AVPlayerItemDidPlayToEndTime,
                            object: playerItem
                        ) {
                            return true
                        }
                        return true
                    }
                    group.addTask {
                        for await _ in NotificationCenter.default.notifications(
                            named: .AVPlayerItemFailedToPlayToEndTime,
                            object: playerItem
                        ) {
                            return false
                        }
                        return false
                    }
                    let succeeded = await group.next() ?? true
                    group.cancelAll()
                    if !Task.isCancelled {
                        await MainActor.run {
                            isPlayingLive = false
                            if !succeeded {
                                cachedLiveURL = nil
                                cachedLiveExpiresAt = nil
                                loadError = playerItem.error?.localizedDescription ?? "实况视频流播放失败。"
                            }
                        }
                    }
                }
            } catch {
                guard !Task.isCancelled else { return }
                isPlayingLive = false
                loadError = error.localizedDescription
            }
        }
    }

    private func stopLivePhoto(releasePlayer: Bool = false) {
        livePlaybackTask?.cancel()
        livePlaybackTask = nil
        isPlayingLive = false
        isLoadingLive = false
        livePlayer?.pause()
        if releasePlayer {
            livePlayer?.replaceCurrentItem(with: nil)
            livePlayer = nil
        } else {
            livePlayer?.seek(to: .zero)
        }
    }

    private func platformSwiftUIImage(_ image: PlatformImage) -> Image {
        #if canImport(UIKit)
        Image(uiImage: image)
        #elseif canImport(AppKit)
        Image(nsImage: image)
        #endif
    }
}

#if canImport(UIKit)
private struct UIKitZoomableImageContainer: UIViewRepresentable {
    let image: UIImage
    let maxZoomScale: CGFloat
    let resetToken: UUID
    let onZoomChanged: (CGFloat) -> Void
    let onSingleTap: () -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(onZoomChanged: onZoomChanged, onSingleTap: onSingleTap)
    }

    func makeUIView(context: Context) -> ZoomHostScrollView {
        let host = ZoomHostScrollView()
        host.delegate = context.coordinator
        host.maximumZoomScale = maxZoomScale
        host.configureImage(image)

        let doubleTap = UITapGestureRecognizer(
            target: context.coordinator,
            action: #selector(Coordinator.handleDoubleTap(_:))
        )
        doubleTap.numberOfTapsRequired = 2
        host.addGestureRecognizer(doubleTap)

        let singleTap = UITapGestureRecognizer(
            target: context.coordinator,
            action: #selector(Coordinator.handleSingleTap(_:))
        )
        singleTap.numberOfTapsRequired = 1
        singleTap.require(toFail: doubleTap)
        host.addGestureRecognizer(singleTap)

        context.coordinator.scrollView = host
        context.coordinator.lastResetToken = resetToken
        return host
    }

    func updateUIView(_ uiView: ZoomHostScrollView, context: Context) {
        context.coordinator.onZoomChanged = onZoomChanged
        context.coordinator.onSingleTap = onSingleTap
        uiView.maximumZoomScale = maxZoomScale
        if uiView.imageView.image !== image {
            uiView.configureImage(image)
        }
        if context.coordinator.lastResetToken != resetToken {
            context.coordinator.lastResetToken = resetToken
            if uiView.zoomScale != 1.0 {
                uiView.setZoomScale(1.0, animated: false)
            }
        }
    }

    final class ZoomHostScrollView: UIScrollView {
        let imageView = UIImageView()

        override init(frame: CGRect) {
            super.init(frame: frame)
            minimumZoomScale = 1.0
            maximumZoomScale = 4.0
            bouncesZoom = true
            showsHorizontalScrollIndicator = false
            showsVerticalScrollIndicator = false
            contentInsetAdjustmentBehavior = .never
            backgroundColor = .clear

            imageView.contentMode = .scaleAspectFit
            imageView.backgroundColor = .clear
            addSubview(imageView)
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) {
            fatalError("init(coder:) has not been implemented")
        }

        func configureImage(_ image: UIImage) {
            imageView.image = image
            if zoomScale != 1.0 {
                setZoomScale(1.0, animated: false)
            }
            setNeedsLayout()
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            if zoomScale <= 1.01, bounds.size != .zero, imageView.frame.size != bounds.size {
                imageView.frame = CGRect(origin: .zero, size: bounds.size)
                contentSize = bounds.size
            }
            centerContent()
        }

        func centerContent() {
            let offsetX = max((bounds.width - contentSize.width) * 0.5, 0)
            let offsetY = max((bounds.height - contentSize.height) * 0.5, 0)
            imageView.center = CGPoint(
                x: contentSize.width * 0.5 + offsetX,
                y: contentSize.height * 0.5 + offsetY
            )
        }
    }

    final class Coordinator: NSObject, UIScrollViewDelegate {
        var onZoomChanged: (CGFloat) -> Void
        var onSingleTap: () -> Void
        weak var scrollView: ZoomHostScrollView?
        var lastResetToken = UUID()

        init(onZoomChanged: @escaping (CGFloat) -> Void, onSingleTap: @escaping () -> Void) {
            self.onZoomChanged = onZoomChanged
            self.onSingleTap = onSingleTap
        }

        func viewForZooming(in scrollView: UIScrollView) -> UIView? {
            (scrollView as? ZoomHostScrollView)?.imageView
        }

        func scrollViewDidZoom(_ scrollView: UIScrollView) {
            (scrollView as? ZoomHostScrollView)?.centerContent()
            onZoomChanged(scrollView.zoomScale)
        }

        @objc func handleSingleTap(_ recognizer: UITapGestureRecognizer) {
            onSingleTap()
        }

        @objc func handleDoubleTap(_ recognizer: UITapGestureRecognizer) {
            guard let host = scrollView else { return }
            if host.zoomScale > 1.05 {
                host.setZoomScale(1.0, animated: true)
            } else {
                let targetScale: CGFloat = min(2.5, host.maximumZoomScale)
                let point = recognizer.location(in: host.imageView)
                let width = host.bounds.width / targetScale
                let height = host.bounds.height / targetScale
                let rect = CGRect(
                    x: point.x - width * 0.5,
                    y: point.y - height * 0.5,
                    width: width,
                    height: height
                )
                host.zoom(to: rect, animated: true)
            }
        }
    }
}

private struct LivePhotoPlayerSurface: UIViewRepresentable {
    let player: AVPlayer

    func makeUIView(context: Context) -> PlayerLayerHostView {
        let view = PlayerLayerHostView()
        view.playerLayer.player = player
        view.playerLayer.videoGravity = .resizeAspect
        view.backgroundColor = .clear
        return view
    }

    func updateUIView(_ uiView: PlayerLayerHostView, context: Context) {
        if uiView.playerLayer.player !== player {
            uiView.playerLayer.player = player
        }
    }

    final class PlayerLayerHostView: UIView {
        override static var layerClass: AnyClass { AVPlayerLayer.self }
        var playerLayer: AVPlayerLayer {
            // Safe cast guaranteed by layerClass override.
            layer as! AVPlayerLayer
        }
    }
}
#endif

// MARK: - Zero-Transcode Video Slide

private struct DarkroomVideoSlideView: View {
    let item: DarkroomItem
    let isActive: Bool
    let dependencies: AppDependencies

    @State private var player: AVPlayer?
    @State private var isLoading = false
    @State private var errorMessage: String?

    var body: some View {
        ZStack {
            NoirPalette.darkPage

            if let player {
                VideoPlayer(player: player)
                    .padding(.vertical, 64)
            } else if isLoading {
                VStack(spacing: 12) {
                    ProgressView()
                        .tint(NoirPalette.darkText)
                    Text("正在签发原画视频流")
                        .font(.caption)
                        .foregroundStyle(NoirPalette.darkMuted)
                }
            } else if let errorMessage {
                VStack(spacing: 12) {
                    NoirInlineErrorBanner(message: errorMessage)
                        .padding(.horizontal, 24)
                    Button("重试加载") {
                        Task { await loadVideoPlayer() }
                    }
                    .buttonStyle(NoirSecondaryButtonStyle())
                }
            }
        }
        .task(id: isActive) {
            guard isActive else {
                teardownPlayer()
                return
            }
            await loadVideoPlayer()
        }
        .onDisappear {
            teardownPlayer()
        }
    }

    private func teardownPlayer() {
        player?.pause()
        player?.replaceCurrentItem(with: nil)
        player = nil
    }

    private func loadVideoPlayer() async {
        errorMessage = nil
        isLoading = true
        defer { isLoading = false }

        #if canImport(UIKit)
        try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
        try? AVAudioSession.sharedInstance().setActive(true)
        #endif

        do {
            let streamURL: URL
            if item.isPublic {
                guard let raw = item.mediaURL,
                      let resolved = await dependencies.api.resolveAbsoluteURL(pathOrURL: raw) else {
                    errorMessage = "无法解析公开视频地址。"
                    return
                }
                streamURL = resolved
            } else {
                streamURL = try await dependencies.api.fetchSignedStreamURL(
                    assetID: item.id,
                    component: .primary,
                    variant: .original,
                    download: false
                )
            }

            guard !Task.isCancelled, isActive else { return }
            let playerItem = AVPlayerItem(url: streamURL)
            let avPlayer = AVPlayer(playerItem: playerItem)
            teardownPlayer()
            player = avPlayer
            avPlayer.play()

            for await _ in NotificationCenter.default.notifications(
                named: .AVPlayerItemFailedToPlayToEndTime,
                object: playerItem
            ) {
                guard !Task.isCancelled, isActive else { return }
                let msg = playerItem.error?.localizedDescription ?? "视频流播放中断，请点击重试重新签发播放地址。"
                teardownPlayer()
                errorMessage = msg
                break
            }
        } catch {
            if !Task.isCancelled {
                errorMessage = error.localizedDescription
            }
        }
    }
}

// MARK: - EXIF, Tags & Multi-Storage Replica Inspector Sheet

private struct DarkroomInspectorSheet: View {
    @Environment(\.dismiss) private var dismiss

    let item: DarkroomItem
    let dependencies: AppDependencies

    @State private var detail: AssetItem?
    @State private var isLoading = false
    @State private var errorMessage: String?
    @State private var newTagInput = ""
    @State private var isUpdatingTags = false

    private var activeTags: [TagItem] {
        detail?.tags ?? item.adminAsset?.tags ?? []
    }

    private var activeReplicas: [AssetReplica] {
        detail?.replicas ?? item.adminAsset?.replicas ?? []
    }

    var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.darkPage
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        headerCard
                        exifCard
                        if !item.isPublic {
                            tagsCard
                            replicasCard
                        }
                    }
                    .padding(16)
                }
            }
            .navigationTitle("素材详情与副本")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { dismiss() }
                        .foregroundStyle(NoirPalette.darkText)
                }
            }
        }
        .monospacedDigit()
        .tint(NoirPalette.darkText)
        .preferredColorScheme(.dark)
        .task(id: item.id) {
            await loadDetailIfAdmin()
        }
    }

    private var headerCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(detail?.originalFilename ?? item.originalFilename)
                        .monospacedDigit()
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(NoirPalette.darkText)
                        .textSelection(.enabled)

                    if let folderPath = detail?.folderPath ?? item.folderPath, !folderPath.isEmpty {
                        Text(folderPath)
                            .monospacedDigit()
                            .font(.caption)
                            .foregroundStyle(NoirPalette.darkMuted)
                    }
                }
                Spacer()
                NoirMonoBadge(item.mediaType.displayName)
            }

            HStack(spacing: 14) {
                Label {
                    Text(HalideFormat.dateTime(detail?.capturedAt ?? item.capturedAt))
                        .monospacedDigit()
                } icon: {
                    Image(systemName: "clock")
                }
                .font(.caption2)
                .foregroundStyle(NoirPalette.darkMuted)

                Label {
                    Text(HalideFormat.bytes(detail?.fileSize ?? item.fileSize))
                        .monospacedDigit()
                } icon: {
                    Image(systemName: "internaldrive")
                }
                .font(.caption2)
                .foregroundStyle(NoirPalette.darkMuted)
            }
        }
        .noirCard()
    }

    private var exifCard: some View {
        let focal = detail?.focalLengthMM ?? item.focalLengthMM
        let aperture = detail?.aperture ?? item.aperture
        let shutter = detail?.shutterSpeed ?? item.shutterSpeed
        let iso = detail?.iso ?? item.iso
        let exposure = HalideFormat.exposure(focal: focal, aperture: aperture, shutter: shutter, iso: iso)

        let camera = [detail?.cameraMake ?? item.cameraMake, detail?.cameraModel ?? item.cameraModel]
            .compactMap { $0 }
            .filter { !$0.isEmpty }
            .joined(separator: " ")

        let width = detail?.width ?? item.width
        let height = detail?.height ?? item.height

        return VStack(alignment: .leading, spacing: 12) {
            Text("拍摄与媒体参数")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.darkMuted)

            if !exposure.isEmpty {
                Text(exposure)
                    .font(.subheadline.weight(.semibold))
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.darkText)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(NoirPalette.darkSurface)
                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .stroke(NoirPalette.darkBorder, lineWidth: 1)
                    )
            }

            VStack(spacing: 8) {
                if !camera.isEmpty {
                    metaRow(label: "机身", value: camera)
                }
                if let lens = detail?.lensModel ?? item.lensModel, !lens.isEmpty {
                    metaRow(label: "镜头", value: lens)
                }
                metaRow(label: "分辨率", value: "\(width) x \(height)")
                metaRow(label: "文件大小", value: HalideFormat.bytes(detail?.fileSize ?? item.fileSize))
                if let liveSize = detail?.liveVideoSize, liveSize > 0 {
                    metaRow(label: "实况视频大小", value: HalideFormat.bytes(liveSize))
                }
                if let durationMS = detail?.durationMS ?? item.durationMS, durationMS > 0 {
                    metaRow(label: "时长", value: HalideFormat.duration(ms: durationMS))
                }
                if let codec = detail?.videoCodec ?? item.videoCodec, !codec.isEmpty {
                    metaRow(label: "视频编码", value: codec)
                }
                if let fps = detail?.fps ?? item.fps, fps > 0 {
                    metaRow(label: "帧率", value: String(format: "%.2f fps", fps))
                }
                if let source = detail?.uploadSource, !source.isEmpty {
                    metaRow(label: "上传源", value: source)
                }
            }
        }
        .noirCard()
    }

    private func metaRow(label: String, value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(label)
                .font(.caption)
                .foregroundStyle(NoirPalette.darkMuted)
            Spacer(minLength: 12)
            Text(value)
                .font(.caption.weight(.medium))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.darkText)
                .multilineTextAlignment(.trailing)
        }
    }

    private var tagsCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("标签管理")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.darkMuted)
                Spacer()
                if isUpdatingTags {
                    ProgressView()
                        .controlSize(.small)
                        .tint(NoirPalette.darkText)
                }
            }

            if activeTags.isEmpty {
                Text("暂无标签")
                    .font(.caption)
                    .foregroundStyle(NoirPalette.darkMuted)
            } else {
                NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                    ForEach(activeTags) { tag in
                        HStack(spacing: 5) {
                            Text(tag.name)
                                .monospacedDigit()
                                .font(.caption.weight(.medium))
                                .foregroundStyle(NoirPalette.darkText)
                            Button {
                                Task { await removeTag(tag.name) }
                            } label: {
                                Image(systemName: "xmark")
                                    .font(.system(size: 10, weight: .semibold))
                                    .foregroundStyle(NoirPalette.darkMuted)
                            }
                            .buttonStyle(.plain)
                            .disabled(isUpdatingTags)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(NoirPalette.darkSurface)
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.darkBorder, lineWidth: 1)
                        )
                    }
                }
            }

            HStack(spacing: 8) {
                TextField("添加新标签", text: $newTagInput)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .noirInputField()

                Button("添加") {
                    Task { await addNewTags() }
                }
                .buttonStyle(NoirSecondaryButtonStyle())
                .disabled(isUpdatingTags || newTagInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }

            if let errorMessage {
                NoirInlineErrorBanner(message: errorMessage)
            }
        }
        .noirCard()
    }

    private var replicasCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("多存储物理副本")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.darkMuted)
                Spacer()
                Text("\(activeReplicas.count) 份")
                    .font(.caption.weight(.medium))
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.darkText)
            }

            if isLoading && activeReplicas.isEmpty {
                ProgressView()
                    .tint(NoirPalette.darkText)
            } else if activeReplicas.isEmpty {
                Text("暂无物理副本记录")
                    .font(.caption)
                    .foregroundStyle(NoirPalette.darkMuted)
            } else {
                VStack(spacing: 10) {
                    ForEach(activeReplicas) { rep in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 6) {
                                Circle()
                                    .fill(NoirPalette.healthColor(for: rep.status))
                                    .frame(width: 7, height: 7)
                                Text(rep.endpointName)
                                    .monospacedDigit()
                                    .font(.caption.weight(.semibold))
                                    .foregroundStyle(NoirPalette.darkText)
                                NoirMonoBadge(rep.driverType.rawValue.uppercased())
                                NoirMonoBadge(rep.componentType.rawValue)
                                Spacer()
                                Text(rep.status.rawValue)
                                    .font(.caption2.weight(.semibold))
                                    .foregroundStyle(NoirPalette.darkText)
                            }

                            Text(rep.storageRelPath)
                                .monospacedDigit()
                                .font(.caption2.monospaced())
                                .foregroundStyle(NoirPalette.darkMuted)
                                .lineLimit(2)

                            HStack(spacing: 12) {
                                Text("BLAKE3: \(String(rep.expectedBlake3.prefix(16)))")
                                    .font(.caption2.monospaced())
                                    .monospacedDigit()
                                    .foregroundStyle(NoirPalette.darkMuted)

                                Spacer()

                                Text(HalideFormat.bytes(rep.expectedSize))
                                    .font(.caption2)
                                    .monospacedDigit()
                                    .foregroundStyle(NoirPalette.darkMuted)
                            }

                            Text("最近巡检: \(HalideFormat.dateTime(rep.lastVerifiedAt))")
                                .font(.caption2)
                                .monospacedDigit()
                                .foregroundStyle(NoirPalette.darkMuted)
                        }
                        .padding(10)
                        .background(NoirPalette.darkSurface)
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.darkBorder, lineWidth: 1)
                        )
                    }
                }
            }
        }
        .noirCard()
    }

    private func loadDetailIfAdmin() async {
        guard !item.isPublic else { return }
        isLoading = true
        defer { isLoading = false }
        do {
            detail = try await dependencies.api.fetchAssetDetail(id: item.id)
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func addNewTags() async {
        let parsed = newTagInput
            .split(whereSeparator: { $0 == "," || $0 == "，" })
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !parsed.isEmpty else { return }

        isUpdatingTags = true
        errorMessage = nil
        defer { isUpdatingTags = false }

        do {
            try await dependencies.api.batchUpdateTags(assetIDs: [item.id], add: parsed, remove: [])
            newTagInput = ""
            detail = try await dependencies.api.fetchAssetDetail(id: item.id)
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func removeTag(_ name: String) async {
        isUpdatingTags = true
        errorMessage = nil
        defer { isUpdatingTags = false }

        do {
            try await dependencies.api.batchUpdateTags(assetIDs: [item.id], add: [], remove: [name])
            detail = try await dependencies.api.fetchAssetDetail(id: item.id)
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
