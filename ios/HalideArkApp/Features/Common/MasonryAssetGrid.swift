import SwiftUI

public struct MasonryGridItem: Identifiable, Hashable, Sendable {
    public let id: String
    public let mediaType: MediaType
    public let originalFilename: String
    public let width: Int
    public let height: Int
    public let aspectRatio: Double
    public let durationMS: Int?
    public let thumbHash: String
    public let thumbURL: String?
    public let isPublic: Bool
    public let worstReplicaStatus: ReplicaStatus?

    public init(asset: AssetItem) {
        self.id = asset.id
        self.mediaType = asset.mediaType
        self.originalFilename = asset.originalFilename
        self.width = asset.width
        self.height = asset.height
        self.aspectRatio = asset.aspectRatio
        self.durationMS = asset.durationMS
        self.thumbHash = asset.thumbHash
        self.thumbURL = nil
        self.isPublic = false
        self.worstReplicaStatus = asset.worstReplicaStatus
    }

    public init(publicAsset: PublicAssetItem) {
        self.id = publicAsset.id
        self.mediaType = publicAsset.mediaType
        self.originalFilename = publicAsset.originalFilename
        self.width = publicAsset.width
        self.height = publicAsset.height
        self.aspectRatio = publicAsset.aspectRatio
        self.durationMS = publicAsset.durationMS
        self.thumbHash = publicAsset.thumbHash
        self.thumbURL = publicAsset.thumbURL
        self.isPublic = true
        self.worstReplicaStatus = nil
    }
}

public struct MasonryAssetGrid: View {
    @Environment(\.colorScheme) private var scheme

    public let items: [MasonryGridItem]
    public let dependencies: AppDependencies
    public var spacing: CGFloat = 10
    public var showHealthDots: Bool = false
    public var selectionMode: Bool = false
    public var selectedIDs: Set<String> = []
    public var onTap: (MasonryGridItem) -> Void
    public var onToggleSelect: ((String) -> Void)?
    public var onItemAppear: ((MasonryGridItem) -> Void)?

    public init(
        items: [MasonryGridItem],
        dependencies: AppDependencies,
        spacing: CGFloat = 10,
        showHealthDots: Bool = false,
        selectionMode: Bool = false,
        selectedIDs: Set<String> = [],
        onTap: @escaping (MasonryGridItem) -> Void,
        onToggleSelect: ((String) -> Void)? = nil,
        onItemAppear: ((MasonryGridItem) -> Void)? = nil
    ) {
        self.items = items
        self.dependencies = dependencies
        self.spacing = spacing
        self.showHealthDots = showHealthDots
        self.selectionMode = selectionMode
        self.selectedIDs = selectedIDs
        self.onTap = onTap
        self.onToggleSelect = onToggleSelect
        self.onItemAppear = onItemAppear
    }

    private var columns: ([MasonryGridItem], [MasonryGridItem]) {
        var left: [MasonryGridItem] = []
        var right: [MasonryGridItem] = []
        var leftWeight: Double = 0
        var rightWeight: Double = 0

        for item in items {
            let relativeHeight = 1.0 / item.aspectRatio
            if leftWeight <= rightWeight {
                left.append(item)
                leftWeight += relativeHeight
            } else {
                right.append(item)
                rightWeight += relativeHeight
            }
        }
        return (left, right)
    }

    public var body: some View {
        let (leftItems, rightItems) = columns

        HStack(alignment: .top, spacing: spacing) {
            LazyVStack(spacing: spacing) {
                ForEach(leftItems) { item in
                    tile(for: item)
                }
            }
            .frame(maxWidth: .infinity)

            LazyVStack(spacing: spacing) {
                ForEach(rightItems) { item in
                    tile(for: item)
                }
            }
            .frame(maxWidth: .infinity)
        }
    }

    private func tile(for item: MasonryGridItem) -> some View {
        let isSelected = selectedIDs.contains(item.id)

        return Button {
            if selectionMode {
                onToggleSelect?(item.id)
            } else {
                onTap(item)
            }
        } label: {
            ZStack {
                ThumbHashAsyncImage(
                    assetID: item.id,
                    thumbHashBase64: item.thumbHash,
                    isPublic: item.isPublic,
                    aspectRatio: item.aspectRatio,
                    dependencies: dependencies,
                    directThumbURL: item.thumbURL
                )

                // Top-left LIVE badge
                if item.mediaType == .livePhoto {
                    VStack {
                        HStack {
                            HStack(spacing: 4) {
                                Image(systemName: "livephoto")
                                    .font(.caption2.weight(.semibold))
                                Text("LIVE")
                                    .font(.system(size: 10, weight: .semibold))
                                    .tracking(0.6)
                            }
                            .foregroundStyle(NoirPalette.darkText)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 4)
                            .background(NoirPalette.darkPage.opacity(0.72))
                            .clipShape(.rect(cornerRadius: 12, style: .continuous))
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(NoirPalette.darkText.opacity(0.18), lineWidth: 0.75)
                            )
                            Spacer()
                        }
                        Spacer()
                    }
                    .padding(8)
                }

                // Bottom overlays: replica health dot (left) + video duration (right)
                VStack {
                    Spacer()
                    HStack(alignment: .bottom) {
                        if showHealthDots, let status = item.worstReplicaStatus {
                            Circle()
                                .fill(NoirPalette.healthColor(for: status))
                                .frame(width: 7, height: 7)
                                .padding(3)
                                .background(NoirPalette.darkPage.opacity(0.75))
                                .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        }

                        Spacer()

                        if item.mediaType == .video {
                            Text(HalideFormat.duration(ms: item.durationMS))
                                .font(.caption2.weight(.semibold))
                                .monospacedDigit()
                                .foregroundStyle(NoirPalette.darkText)
                                .padding(.horizontal, 7)
                                .padding(.vertical, 3)
                                .background(NoirPalette.darkPage.opacity(0.75))
                                .clipShape(.rect(cornerRadius: 12, style: .continuous))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .stroke(NoirPalette.darkText.opacity(0.16), lineWidth: 0.75)
                                )
                        }
                    }
                }
                .padding(8)

                // Multi-select overlay ring
                if selectionMode {
                    VStack {
                        HStack {
                            Spacer()
                            Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                                .font(.title3.weight(.semibold))
                                .foregroundStyle(isSelected ? NoirPalette.darkText : NoirPalette.darkText.opacity(0.8))
                                .padding(4)
                                .background(NoirPalette.darkPage.opacity(isSelected ? 0.85 : 0.45))
                                .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        }
                        Spacer()
                    }
                    .padding(8)
                }
            }
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(
                        selectionMode && isSelected ? NoirPalette.text(scheme) : NoirPalette.border(scheme),
                        lineWidth: selectionMode && isSelected ? 2 : 1
                    )
            )
            .contentShape(.rect(cornerRadius: 12, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(item.originalFilename)，\(item.mediaType.displayName)")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
        .onAppear {
            onItemAppear?(item)
        }
    }
}
