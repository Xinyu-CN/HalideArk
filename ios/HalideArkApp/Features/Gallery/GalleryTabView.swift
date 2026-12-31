import Observation
import SwiftUI

@MainActor
@Observable
final class GalleryViewModel {
    private let dependencies: AppDependencies

    var albums: [AlbumItem] = []
    var assets: [PublicAssetItem] = []
    var total: Int = 0
    var selectedMediaType: MediaType? = nil
    var isLoading = false
    var isLoadingMore = false
    var errorMessage: String?

    private var requestID = UUID()
    private var page = 1
    private let pageSize = 40

    init(dependencies: AppDependencies) {
        self.dependencies = dependencies
    }

    func load(reset: Bool = true) async {
        guard reset || (!isLoading && !isLoadingMore && assets.count < total) else { return }
        let id = UUID()
        requestID = id
        let requestedPage = reset ? 1 : page
        isLoading = reset
        isLoadingMore = !reset
        errorMessage = nil

        defer {
            if requestID == id {
                isLoading = false
                isLoadingMore = false
            }
        }

        do {
            let response = try await dependencies.api.fetchPublicGallery(
                mediaType: selectedMediaType,
                page: requestedPage,
                pageSize: pageSize
            )
            guard id == requestID, !Task.isCancelled else { return }
            albums = response.albums
            total = response.total
            if reset {
                assets = response.assets
            } else {
                let existingIDs = Set(assets.map(\.id))
                let fresh = response.assets.filter { !existingIDs.contains($0.id) }
                assets.append(contentsOf: fresh)
            }
            page = requestedPage + 1
        } catch {
            guard id == requestID, !Task.isCancelled else { return }
            errorMessage = error.localizedDescription
        }
    }

    func selectMediaType(_ type: MediaType?) async {
        guard selectedMediaType != type else { return }
        selectedMediaType = type
        assets.removeAll()
        total = 0
        await load(reset: true)
    }

    public func loadMoreIfNeeded(for item: MasonryGridItem) async {
        guard assets.count < total else { return }
        let thresholdIndex = max(0, assets.count - 6)
        guard let idx = assets.firstIndex(where: { $0.id == item.id }), idx >= thresholdIndex else { return }
        await load(reset: false)
    }
}

public struct GalleryTabView: View {
    @Bindable var session: AppSessionViewModel
    @Environment(\.colorScheme) private var scheme

    @State private var viewModel: GalleryViewModel
    @State private var viewerPresentation: DarkroomPresentation?

    public init(session: AppSessionViewModel) {
        self.session = session
        _viewModel = State(initialValue: GalleryViewModel(dependencies: session.dependencies))
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        if !viewModel.albums.isEmpty {
                            albumsStrip
                        }

                        mediaTypeFilterRow

                        if let errorMessage = viewModel.errorMessage {
                            NoirInlineErrorBanner(message: errorMessage)
                        }

                        if viewModel.isLoading && viewModel.assets.isEmpty {
                            ProgressView()
                                .tint(NoirPalette.text(scheme))
                                .frame(maxWidth: .infinity)
                                .padding(.vertical, 48)
                        } else if viewModel.assets.isEmpty {
                            NoirEmptyStateView(
                                systemImage: "photo.on.rectangle.angled",
                                title: "画廊暂无公开作品",
                                subtitle: "在图库或相册中将作品设为公开后，将在此按原始比例呈现。"
                            )
                        } else {
                            MasonryAssetGrid(
                                items: viewModel.assets.map(MasonryGridItem.init(publicAsset:)),
                                dependencies: session.dependencies,
                                onTap: { tapped in
                                    openViewer(startingAt: tapped.id)
                                },
                                onItemAppear: { item in
                                    Task { await viewModel.loadMoreIfNeeded(for: item) }
                                }
                            )

                            if viewModel.isLoadingMore {
                                ProgressView()
                                    .tint(NoirPalette.text(scheme))
                                    .frame(maxWidth: .infinity)
                                    .padding(.vertical, 12)
                            }
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                }
                .refreshable {
                    await viewModel.load(reset: true)
                }
            }
            .navigationTitle("画廊")
            .navigationBarTitleDisplayMode(.large)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Text("\(viewModel.total) 项")
                        .font(.caption.weight(.medium))
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .navigationDestination(for: AlbumItem.self) { album in
                PublicAlbumDetailView(
                    album: album,
                    dependencies: session.dependencies,
                    serverURLString: session.serverURLString
                )
            }
            .fullScreenCover(item: $viewerPresentation) { presentation in
                DarkroomViewerView(
                    items: presentation.items,
                    initialIndex: presentation.initialIndex,
                    dependencies: session.dependencies,
                    serverURLString: session.serverURLString
                )
            }
        }
        .task {
            if viewModel.assets.isEmpty && viewModel.albums.isEmpty {
                await viewModel.load(reset: true)
            }
        }
    }

    private var albumsStrip: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("公开相册")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
                Spacer()
                Text("\(viewModel.albums.count) 个")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))
            }

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 12) {
                    ForEach(viewModel.albums) { album in
                        NavigationLink(value: album) {
                            AlbumCardView(album: album, dependencies: session.dependencies)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
    }

    private var mediaTypeFilterRow: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                NoirFilterPill(
                    title: "全部",
                    isSelected: viewModel.selectedMediaType == nil
                ) {
                    Task { await viewModel.selectMediaType(nil) }
                }

                ForEach(MediaType.allCases, id: \.self) { type in
                    NoirFilterPill(
                        title: type.displayName,
                        isSelected: viewModel.selectedMediaType == type
                    ) {
                        Task { await viewModel.selectMediaType(type) }
                    }
                }
            }
        }
    }

    private func openViewer(startingAt assetID: String) {
        let darkroomItems = viewModel.assets.map(DarkroomItem.init(publicAsset:))
        let index = darkroomItems.firstIndex(where: { $0.id == assetID }) ?? 0
        viewerPresentation = DarkroomPresentation(items: darkroomItems, initialIndex: index)
    }
}

private struct AlbumCardView: View {
    @Environment(\.colorScheme) private var scheme
    let album: AlbumItem
    let dependencies: AppDependencies

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ZStack(alignment: .bottomTrailing) {
                if (album.coverAssetID?.isEmpty == false) || (album.coverThumbURL?.isEmpty == false) {
                    ThumbHashAsyncImage(
                        assetID: album.coverAssetID ?? "album_\(album.id)",
                        thumbHashBase64: "",
                        isPublic: true,
                        aspectRatio: 1.5,
                        dependencies: dependencies,
                        directThumbURL: album.coverThumbURL
                    )
                    .frame(width: 196, height: 130)
                    .clipped()
                } else {
                    ZStack {
                        NoirPalette.surface(scheme)
                        Image(systemName: "photo.stack")
                            .font(.title3.weight(.light))
                            .foregroundStyle(NoirPalette.muted(scheme))
                    }
                    .frame(width: 196, height: 130)
                }

                Text("\(album.assetCount) 项")
                    .font(.caption2.weight(.semibold))
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.darkText)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(NoirPalette.darkPage.opacity(0.78))
                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    .padding(8)
            }
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(NoirPalette.border(scheme), lineWidth: 1)
            )

            VStack(alignment: .leading, spacing: 2) {
                Text(album.title)
                    .monospacedDigit()
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(NoirPalette.text(scheme))
                    .lineLimit(1)

                if !album.description.isEmpty {
                    Text(album.description)
                        .monospacedDigit()
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                        .lineLimit(1)
                }
            }
            .frame(width: 196, alignment: .leading)
        }
    }
}

public struct PublicAlbumDetailView: View {
    @Environment(\.colorScheme) private var scheme

    public let album: AlbumItem
    public let dependencies: AppDependencies
    public let serverURLString: String

    @State private var detailAlbum: AlbumItem?
    @State private var assets: [PublicAssetItem] = []
    @State private var isLoading = false
    @State private var errorMessage: String?
    @State private var viewerPresentation: DarkroomPresentation?

    public init(album: AlbumItem, dependencies: AppDependencies, serverURLString: String) {
        self.album = album
        self.dependencies = dependencies
        self.serverURLString = serverURLString
    }

    private var activeAlbum: AlbumItem {
        detailAlbum ?? album
    }

    public var body: some View {
        ZStack {
            NoirPalette.page(scheme)
                .ignoresSafeArea()

            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(activeAlbum.title)
                            .monospacedDigit()
                            .font(.headline)
                            .foregroundStyle(NoirPalette.text(scheme))

                        if !activeAlbum.description.isEmpty {
                            Text(activeAlbum.description)
                                .monospacedDigit()
                                .font(.caption)
                                .foregroundStyle(NoirPalette.muted(scheme))
                        }

                        NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                            NoirMonoBadge("\(assets.isEmpty ? activeAlbum.assetCount : assets.count) 项作品")
                            NoirMonoBadge(activeAlbum.allowOriginal ? "允许原片" : "仅预览图")
                            if activeAlbum.enableVisibleWatermark {
                                NoirMonoBadge("明水印")
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .noirCard()

                    if let errorMessage {
                        NoirInlineErrorBanner(message: errorMessage)
                    }

                    if isLoading && assets.isEmpty {
                        ProgressView()
                            .tint(NoirPalette.text(scheme))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 48)
                    } else if assets.isEmpty {
                        NoirEmptyStateView(
                            systemImage: "photo.stack",
                            title: "相册暂无素材",
                            subtitle: "该公开相册尚未收录作品。"
                        )
                    } else {
                        MasonryAssetGrid(
                            items: assets.map(MasonryGridItem.init(publicAsset:)),
                            dependencies: dependencies,
                            onTap: { tapped in
                                let items = assets.map(DarkroomItem.init(publicAsset:))
                                let idx = items.firstIndex(where: { $0.id == tapped.id }) ?? 0
                                viewerPresentation = DarkroomPresentation(items: items, initialIndex: idx)
                            }
                        )
                    }
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 12)
            }
            .refreshable {
                await loadAlbumDetail()
            }
        }
        .navigationTitle(activeAlbum.title)
        .navigationBarTitleDisplayMode(.inline)
        .fullScreenCover(item: $viewerPresentation) { presentation in
            DarkroomViewerView(
                items: presentation.items,
                initialIndex: presentation.initialIndex,
                dependencies: dependencies,
                serverURLString: serverURLString
            )
        }
        .task(id: album.slug) {
            await loadAlbumDetail()
        }
    }

    private func loadAlbumDetail() async {
        isLoading = true
        errorMessage = nil
        defer { isLoading = false }

        do {
            let response = try await dependencies.api.fetchPublicAlbum(slug: album.slug)
            detailAlbum = response.album
            assets = response.assets
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
