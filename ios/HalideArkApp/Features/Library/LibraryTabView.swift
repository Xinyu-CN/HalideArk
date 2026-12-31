import Observation
import SwiftUI

@MainActor
@Observable
final class LibraryViewModel {
    private let dependencies: AppDependencies

    var folderTree: [FolderNode] = []
    var currentFolderID: String? { filter.folderID }
    var filter: AssetSearchFilter = AssetSearchFilter()
    var searchText: String = ""

    var assets: [AssetItem] = []
    var totalAssets: Int = 0
    var availableTags: [TagItem] = []
    var uploadSources: [String] = []

    var selectionMode: Bool = false
    var selectedIDs: Set<String> = []

    var isLoading = false
    var isLoadingMore = false
    var errorMessage: String?
    var metadataError: String?
    private var loadedFilter: AssetSearchFilter?
    private var nextPage = 1
    private var requestID = UUID()

    var draftFilter: AssetSearchFilter {
        var draft = filter
        let keyword = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        draft.query = keyword.isEmpty ? nil : keyword
        return draft
    }

    var hasMore: Bool {
        !assets.isEmpty && assets.count < totalAssets
    }

    init(dependencies: AppDependencies) {
        self.dependencies = dependencies
    }

    var currentFolder: FolderNode? {
        guard let currentFolderID else { return nil }
        return findFolder(id: currentFolderID, in: folderTree)
    }

    var breadcrumbNodes: [FolderNode] {
        guard let currentFolderID else { return [] }
        return buildBreadcrumb(targetID: currentFolderID, in: folderTree) ?? []
    }

    var childFolders: [FolderNode] {
        if let folder = currentFolder {
            return folder.children
        }
        return folderTree
    }

    var activeFilterCount: Int {
        var count = 0
        if filter.mediaType != nil { count += 1 }
        if let src = filter.uploadSource, !src.isEmpty { count += 1 }
        if let cam = filter.cameraModel, !cam.isEmpty { count += 1 }
        if let lens = filter.lensModel, !lens.isEmpty { count += 1 }
        if filter.focalMin != nil || filter.focalMax != nil { count += 1 }
        if filter.query != nil { count += 1 }
        count += filter.tags.count
        return count
    }

    func loadAll() async {
        let api = dependencies.api
        async let folders = api.fetchFolderTree()
        async let tags = api.fetchTags()
        async let sources = api.fetchUploadSources()

        await loadAssets(reset: true)
        do {
            let metadata = try await (folders, tags, sources)
            guard !Task.isCancelled else { return }
            (folderTree, availableTags, uploadSources) = metadata
            metadataError = nil
            if currentFolderID != nil && currentFolder == nil {
                await selectFolder(nil)
            }
        } catch {
            if !Task.isCancelled { metadataError = error.localizedDescription }
        }
    }

    func loadAssets(reset: Bool) async {
        if reset {
            filter = draftFilter
            if loadedFilter != filter {
                assets.removeAll()
                selectedIDs.removeAll()
                totalAssets = 0
            }
        } else {
            guard !isLoading, !isLoadingMore, hasMore, loadedFilter == filter else { return }
        }

        // Only the latest folder or search request may replace the visible page.
        let id = UUID()
        requestID = id
        isLoading = reset
        isLoadingMore = !reset
        errorMessage = nil
        defer {
            if requestID == id {
                isLoading = false
                isLoadingMore = false
            }
        }

        var request = filter
        request.page = reset ? 1 : nextPage
        do {
            let result = try await dependencies.api.fetchAssets(filter: request)
            guard requestID == id, !Task.isCancelled else { return }
            loadedFilter = filter
            totalAssets = result.total
            nextPage = request.page + 1
            if reset {
                assets = result.items
                selectedIDs.formIntersection(assets.map(\.id))
            } else {
                var existing = Set(assets.map(\.id))
                assets.append(contentsOf: result.items.filter { existing.insert($0.id).inserted })
            }
        } catch {
            guard requestID == id, !Task.isCancelled else { return }
            errorMessage = error.localizedDescription
        }
    }

    func selectFolder(_ id: String?) async {
        filter.folderID = id
        await loadAssets(reset: true)
    }

    func createFolder(path: String) async throws -> FolderNode {
        let trimmed = path.trimmingCharacters(in: .whitespacesAndNewlines)
        let created = try await dependencies.api.createFolder(path: trimmed)
        folderTree = (try? await dependencies.api.fetchFolderTree()) ?? folderTree
        return created
    }

    func batchUpdateTags(add: [String], remove: [String]) async throws {
        let ids = Array(selectedIDs)
        guard !ids.isEmpty else { return }
        try await dependencies.api.batchUpdateTags(assetIDs: ids, add: add, remove: remove)
        availableTags = (try? await dependencies.api.fetchTags()) ?? availableTags
        await loadAssets(reset: true)
    }

    func toggleSelection(_ id: String) {
        if selectedIDs.contains(id) {
            selectedIDs.remove(id)
        } else {
            selectedIDs.insert(id)
        }
    }

    func exitSelectionMode() {
        selectionMode = false
        selectedIDs.removeAll()
    }

    func loadMoreIfNeeded(for item: MasonryGridItem) async {
        guard hasMore, !isLoading, !isLoadingMore else { return }
        let thresholdIndex = max(0, assets.count - 6)
        guard let index = assets.firstIndex(where: { $0.id == item.id }), index >= thresholdIndex else {
            return
        }
        await loadAssets(reset: false)
    }

    private func findFolder(id: String, in nodes: [FolderNode]) -> FolderNode? {
        for node in nodes {
            if node.id == id { return node }
            if let found = findFolder(id: id, in: node.children) {
                return found
            }
        }
        return nil
    }

    private func buildBreadcrumb(targetID: String, in nodes: [FolderNode]) -> [FolderNode]? {
        for node in nodes {
            if node.id == targetID {
                return [node]
            }
            if let sub = buildBreadcrumb(targetID: targetID, in: node.children) {
                return [node] + sub
            }
        }
        return nil
    }
}

public struct LibraryTabView: View {
    @Bindable var session: AppSessionViewModel
    @Environment(\.colorScheme) private var scheme

    @State private var viewModel: LibraryViewModel
    @State private var showFilterSheet = false
    @State private var showCreateFolderSheet = false
    @State private var showBatchTagSheet = false
    @State private var shareTarget: ShareTargetContext?
    @State private var viewerPresentation: DarkroomPresentation?

    public init(session: AppSessionViewModel) {
        self.session = session
        _viewModel = State(initialValue: LibraryViewModel(dependencies: session.dependencies))
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 14) {
                        searchAndFilterBar
                        breadcrumbRow
                        childFoldersRow
                        subfoldersControlRow

                        if let message = viewModel.metadataError {
                            NoirInlineErrorBanner(message: message)
                        }
                        if let message = viewModel.errorMessage, !viewModel.hasMore {
                            NoirInlineErrorBanner(message: message)
                        }

                        if viewModel.isLoading && viewModel.assets.isEmpty {
                            ProgressView()
                                .tint(NoirPalette.text(scheme))
                                .frame(maxWidth: .infinity)
                                .padding(.vertical, 48)
                        } else if viewModel.assets.isEmpty {
                            NoirEmptyStateView(
                                systemImage: "folder",
                                title: "当前条件无匹配素材",
                                subtitle: "尝试切换目录、开启含子目录，或调整多维筛选条件。"
                            )
                        } else {
                            MasonryAssetGrid(
                                items: viewModel.assets.map(MasonryGridItem.init(asset:)),
                                dependencies: session.dependencies,
                                showHealthDots: true,
                                selectionMode: viewModel.selectionMode,
                                selectedIDs: viewModel.selectedIDs,
                                onTap: { tapped in
                                    let darkroomItems = viewModel.assets.map(DarkroomItem.init(asset:))
                                    let index = darkroomItems.firstIndex(where: { $0.id == tapped.id }) ?? 0
                                    viewerPresentation = DarkroomPresentation(items: darkroomItems, initialIndex: index)
                                },
                                onToggleSelect: { id in
                                    viewModel.toggleSelection(id)
                                },
                                onItemAppear: { item in
                                    Task { await viewModel.loadMoreIfNeeded(for: item) }
                                }
                            )

                            if viewModel.hasMore, let message = viewModel.errorMessage {
                                NoirInlineErrorBanner(message: message)
                                Button("重新加载更多") {
                                    Task { await viewModel.loadAssets(reset: false) }
                                }
                                .buttonStyle(NoirSecondaryButtonStyle())
                            } else if viewModel.isLoadingMore {
                                ProgressView()
                                    .tint(NoirPalette.text(scheme))
                                    .frame(maxWidth: .infinity)
                                    .padding(.vertical, 12)
                            }
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.top, 10)
                    .padding(.bottom, 20)
                }
                .scrollDismissesKeyboard(.interactively)
                .refreshable {
                    await viewModel.loadAll()
                }
            }
            .navigationTitle("图库")
            .navigationBarTitleDisplayMode(.large)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button(viewModel.selectionMode ? "完成" : "选择") {
                        if viewModel.selectionMode {
                            viewModel.exitSelectionMode()
                        } else {
                            viewModel.selectionMode = true
                        }
                    }
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(NoirPalette.text(scheme))
                }

                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        Button {
                            showCreateFolderSheet = true
                        } label: {
                            Label("新建目录", systemImage: "folder.badge.plus")
                        }

                        if let folder = viewModel.currentFolder {
                            Button {
                                shareTarget = .folder(
                                    id: folder.id,
                                    name: folder.name,
                                    displayPath: folder.displayPath
                                )
                            } label: {
                                Label("分享当前目录", systemImage: "square.and.arrow.up")
                            }
                        }

                        Button {
                            Task { await viewModel.loadAll() }
                        } label: {
                            Label("刷新图库与目录", systemImage: "arrow.clockwise")
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .foregroundStyle(NoirPalette.text(scheme))
                    }
                }
            }
            .safeAreaInset(edge: .bottom) {
                if viewModel.selectionMode {
                    floatingSelectionBar
                }
            }
            .sheet(isPresented: $showFilterSheet) {
                FilterSheetView(
                    initialFilter: viewModel.draftFilter,
                    folderPath: viewModel.currentFolder?.displayPath,
                    availableTags: viewModel.availableTags,
                    uploadSources: viewModel.uploadSources
                ) { updated in
                    viewModel.searchText = updated.query ?? ""
                    viewModel.filter = updated
                    Task { await viewModel.loadAssets(reset: true) }
                }
                .preferredColorScheme(session.appearance.colorScheme)
                .monospacedDigit()
            }
            .sheet(isPresented: $showCreateFolderSheet) {
                CreateFolderSheetView(
                    parentPath: viewModel.currentFolder?.displayPath
                ) { path in
                    _ = try await viewModel.createFolder(path: path)
                    session.showBanner("已创建目录 \(path)")
                }
                .preferredColorScheme(session.appearance.colorScheme)
                .monospacedDigit()
            }
            .sheet(isPresented: $showBatchTagSheet) {
                BatchTagSheetView(
                    selectedCount: viewModel.selectedIDs.count,
                    availableTags: viewModel.availableTags
                ) { add, remove in
                    let count = viewModel.selectedIDs.count
                    try await viewModel.batchUpdateTags(add: add, remove: remove)
                    viewModel.exitSelectionMode()
                    session.showBanner("已更新 \(count) 项素材标签")
                }
                .preferredColorScheme(session.appearance.colorScheme)
                .monospacedDigit()
            }
            .sheet(item: $shareTarget) { target in
                ShareConfigSheetView(
                    target: target,
                    dependencies: session.dependencies,
                    serverURLString: session.serverURLString
                ) { _ in
                    if viewModel.selectionMode {
                        viewModel.exitSelectionMode()
                    }
                }
                .preferredColorScheme(session.appearance.colorScheme)
                .monospacedDigit()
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
            if viewModel.assets.isEmpty && viewModel.folderTree.isEmpty {
                await viewModel.loadAll()
            }
        }
    }

    private var searchAndFilterBar: some View {
        HStack(spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.subheadline)
                    .foregroundStyle(NoirPalette.muted(scheme))

                TextField("搜索文件名、标题、器材", text: $viewModel.searchText)
                    .monospacedDigit()
                    .font(.subheadline)
                    .foregroundStyle(NoirPalette.text(scheme))
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.search)
                    .onSubmit {
                        Task { await viewModel.loadAssets(reset: true) }
                    }

                if !viewModel.searchText.isEmpty {
                    Button {
                        viewModel.searchText = ""
                        Task { await viewModel.loadAssets(reset: true) }
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.subheadline)
                            .foregroundStyle(NoirPalette.muted(scheme))
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("清除搜索")
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .background(NoirPalette.card(scheme))
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(NoirPalette.border(scheme), lineWidth: 1)
            )

            Button {
                showFilterSheet = true
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "line.3.horizontal.decrease")
                        .font(.caption.weight(.semibold))
                    Text("筛选")
                        .font(.caption.weight(.semibold))
                    if viewModel.activeFilterCount > 0 {
                        Text("\(viewModel.activeFilterCount)")
                            .font(.caption2.weight(.bold))
                            .monospacedDigit()
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(NoirPalette.primaryButtonFg(scheme).opacity(0.2))
                            .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    }
                }
                .foregroundStyle(viewModel.activeFilterCount > 0 ? NoirPalette.primaryButtonFg(scheme) : NoirPalette.text(scheme))
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
                .background(viewModel.activeFilterCount > 0 ? NoirPalette.primaryButtonBg(scheme) : NoirPalette.card(scheme))
                .clipShape(.rect(cornerRadius: 12, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .stroke(viewModel.activeFilterCount > 0 ? NoirPalette.primaryButtonBg(scheme) : NoirPalette.border(scheme), lineWidth: 1)
                )
            }
            .buttonStyle(.plain)
        }
    }

    private var breadcrumbRow: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                Button {
                    Task { await viewModel.selectFolder(nil) }
                } label: {
                    Text("全部目录")
                        .font(.caption.weight(viewModel.currentFolderID == nil ? .semibold : .regular))
                        .foregroundStyle(viewModel.currentFolderID == nil ? NoirPalette.text(scheme) : NoirPalette.muted(scheme))
                }
                .buttonStyle(.plain)

                ForEach(viewModel.breadcrumbNodes) { node in
                    Image(systemName: "chevron.right")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundStyle(NoirPalette.muted(scheme))

                    Button {
                        Task { await viewModel.selectFolder(node.id) }
                    } label: {
                        Text(node.name)
                            .monospacedDigit()
                            .font(.caption.weight(viewModel.currentFolderID == node.id ? .semibold : .regular))
                            .foregroundStyle(viewModel.currentFolderID == node.id ? NoirPalette.text(scheme) : NoirPalette.muted(scheme))
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.vertical, 2)
        }
    }

    private var childFoldersRow: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(viewModel.childFolders) { folder in
                    Button {
                        Task { await viewModel.selectFolder(folder.id) }
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "folder")
                                .font(.caption)
                            Text(folder.name)
                                .monospacedDigit()
                                .font(.caption.weight(.medium))
                            Text("\(folder.assetCount)")
                                .font(.caption2)
                                .monospacedDigit()
                                .foregroundStyle(NoirPalette.muted(scheme))
                        }
                        .foregroundStyle(NoirPalette.text(scheme))
                        .padding(.horizontal, 11)
                        .padding(.vertical, 8)
                        .background(NoirPalette.card(scheme))
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.border(scheme), lineWidth: 1)
                        )
                    }
                    .buttonStyle(.plain)
                }

                Button {
                    showCreateFolderSheet = true
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "plus")
                            .font(.caption.weight(.semibold))
                        Text("新建目录")
                            .font(.caption.weight(.medium))
                    }
                    .foregroundStyle(NoirPalette.text(scheme))
                    .padding(.horizontal, 11)
                    .padding(.vertical, 8)
                    .background(NoirPalette.surface(scheme))
                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .stroke(NoirPalette.border(scheme), lineWidth: 1)
                    )
                }
                .buttonStyle(.plain)
            }
        }
    }

    private var subfoldersControlRow: some View {
        HStack(spacing: 12) {
            Text("共 \(viewModel.totalAssets) 项素材")
                .font(.caption)
                .monospacedDigit()
                .foregroundStyle(NoirPalette.muted(scheme))

            Spacer()

            Toggle(isOn: Binding(
                get: { viewModel.filter.includeSubfolders },
                set: { newValue in
                    viewModel.filter.includeSubfolders = newValue
                    Task { await viewModel.loadAssets(reset: true) }
                }
            )) {
                Text("含子目录")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(NoirPalette.text(scheme))
            }
            .toggleStyle(.switch)
            .tint(NoirPalette.text(scheme))
            .fixedSize()
        }
    }

    private var floatingSelectionBar: some View {
        HStack(spacing: 10) {
            Text("已选 \(viewModel.selectedIDs.count) 项")
                .font(.subheadline.weight(.semibold))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.text(scheme))

            Spacer()

            Button {
                showBatchTagSheet = true
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "tag")
                        .font(.caption)
                    Text("批量打标")
                }
            }
            .buttonStyle(NoirSecondaryButtonStyle())
            .disabled(viewModel.selectedIDs.isEmpty)

            Button {
                shareTarget = .assets(
                    ids: Array(viewModel.selectedIDs),
                    suggestedTitle: "精选分享 (\(viewModel.selectedIDs.count) 项)"
                )
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "square.and.arrow.up")
                        .font(.caption)
                    Text("快捷分享")
                }
            }
            .buttonStyle(NoirPrimaryButtonStyle())
            .disabled(viewModel.selectedIDs.isEmpty)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
        .padding(.horizontal, 14)
        .padding(.bottom, 8)
    }
}

// MARK: - Create Folder Sheet

public struct CreateFolderSheetView: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    public let parentPath: String?
    public let onCreate: (String) async throws -> Void

    @State private var folderInput: String
    @State private var isSubmitting = false
    @State private var errorMessage: String?

    public init(parentPath: String?, onCreate: @escaping (String) async throws -> Void) {
        self.parentPath = parentPath
        self.onCreate = onCreate
        let parent = parentPath?.trimmingCharacters(in: CharacterSet(charactersIn: "/")) ?? ""
        _folderInput = State(initialValue: parent.isEmpty ? "" : parent + "/")
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                VStack(alignment: .leading, spacing: 16) {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("目录路径")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(NoirPalette.muted(scheme))

                        TextField("例如 2026Trip/Tokyo", text: $folderInput)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .noirInputField()

                        Text("支持中文与多级路径，使用 / 分隔层级。")
                            .font(.caption2)
                            .foregroundStyle(NoirPalette.muted(scheme))
                    }
                    .noirCard()

                    if let errorMessage {
                        NoirInlineErrorBanner(message: errorMessage)
                    }

                    Button {
                        Task { await submit() }
                    } label: {
                        HStack(spacing: 8) {
                            if isSubmitting {
                                ProgressView()
                                    .controlSize(.small)
                                    .tint(NoirPalette.primaryButtonFg(scheme))
                            }
                            Text("创建目录")
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(NoirPrimaryButtonStyle())
                    .disabled(isSubmitting || folderInput.trimmingCharacters(in: CharacterSet(charactersIn: "/ \n\t")).isEmpty)

                    Spacer()
                }
                .padding(16)
            }
            .navigationTitle("新建目录")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .foregroundStyle(NoirPalette.text(scheme))
                }
            }
        }
        .presentationDetents([.medium])
    }

    private func submit() async {
        let cleaned = folderInput.trimmingCharacters(in: CharacterSet(charactersIn: "/ \n\t"))
        guard !cleaned.isEmpty, cleaned != parentPath?.trimmingCharacters(in: CharacterSet(charactersIn: "/")) else {
            errorMessage = "目录名称不能为空。"
            return
        }
        isSubmitting = true
        errorMessage = nil
        defer { isSubmitting = false }

        do {
            try await onCreate(cleaned)
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}

// MARK: - Batch Tag Sheet

private struct BatchTagSheetView: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    let selectedCount: Int
    let availableTags: [TagItem]
    let onSubmit: ([String], [String]) async throws -> Void

    @State private var tagsToAdd: Set<String> = []
    @State private var tagsToRemove: Set<String> = []
    @State private var customAddInput = ""
    @State private var isSubmitting = false
    @State private var errorMessage: String?

    var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        VStack(alignment: .leading, spacing: 10) {
                            Text("为选中的 \(selectedCount) 项素材添加标签")
                                .font(.caption.weight(.semibold))
                                .monospacedDigit()
                                .foregroundStyle(NoirPalette.muted(scheme))

                            TextField("输入新标签，多个用逗号分隔", text: $customAddInput)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .noirInputField()

                            if !availableTags.isEmpty {
                                Text("点击已有标签加入添加列表")
                                    .font(.caption2)
                                    .foregroundStyle(NoirPalette.muted(scheme))

                                NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                                    ForEach(availableTags) { tag in
                                        NoirFilterPill(
                                            title: tag.name,
                                            count: tag.assetCount,
                                            isSelected: tagsToAdd.contains(tag.name)
                                        ) {
                                            if tagsToAdd.contains(tag.name) {
                                                tagsToAdd.remove(tag.name)
                                            } else {
                                                tagsToAdd.insert(tag.name)
                                                tagsToRemove.remove(tag.name)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        .noirCard()

                        if !availableTags.isEmpty {
                            VStack(alignment: .leading, spacing: 10) {
                                Text("批量移除标签")
                                    .font(.caption.weight(.semibold))
                                    .foregroundStyle(NoirPalette.muted(scheme))

                                NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                                    ForEach(availableTags) { tag in
                                        NoirFilterPill(
                                            title: "移除 \(tag.name)",
                                            isSelected: tagsToRemove.contains(tag.name)
                                        ) {
                                            if tagsToRemove.contains(tag.name) {
                                                tagsToRemove.remove(tag.name)
                                            } else {
                                                tagsToRemove.insert(tag.name)
                                                tagsToAdd.remove(tag.name)
                                            }
                                        }
                                    }
                                }
                            }
                            .noirCard()
                        }

                        if let errorMessage {
                            NoirInlineErrorBanner(message: errorMessage)
                        }

                        Button {
                            Task { await applyTags() }
                        } label: {
                            HStack(spacing: 8) {
                                if isSubmitting {
                                    ProgressView()
                                        .controlSize(.small)
                                        .tint(NoirPalette.primaryButtonFg(scheme))
                                }
                                Text("应用批量标签")
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(NoirPrimaryButtonStyle())
                        .disabled(isSubmitting || (parsedAdditions.isEmpty && tagsToRemove.isEmpty))
                    }
                    .padding(16)
                }
            }
            .navigationTitle("批量打标")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .foregroundStyle(NoirPalette.text(scheme))
                }
            }
        }
    }

    private var parsedAdditions: [String] {
        let typed = customAddInput
            .split(whereSeparator: { $0 == "," || $0 == "，" })
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        return Array(tagsToAdd.union(typed)).sorted()
    }

    private func applyTags() async {
        isSubmitting = true
        errorMessage = nil
        defer { isSubmitting = false }

        do {
            guard tagsToRemove.isDisjoint(with: parsedAdditions) else {
                errorMessage = "同一标签不能同时添加和移除。"
                return
            }
            try await onSubmit(parsedAdditions, tagsToRemove.sorted())
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
