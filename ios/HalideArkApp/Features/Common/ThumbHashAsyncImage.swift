import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

@MainActor
private final class ThumbHashMemoryMemo {
    static let shared = ThumbHashMemoryMemo()
    private var images: [String: PlatformImage] = [:]

    func image(for base64: String, decoder: any ThumbHashDecoding) -> PlatformImage? {
        guard !base64.isEmpty else { return nil }
        if let cached = images[base64] {
            return cached
        }
        guard let decoded = decoder.decodeImage(base64: base64) else {
            return nil
        }
        if images.count > 400 {
            images.removeAll(keepingCapacity: true)
        }
        images[base64] = decoded
        return decoded
    }
}

public struct ThumbHashAsyncImage: View {
    @Environment(\.colorScheme) private var scheme

    public let assetID: String
    public let thumbHashBase64: String
    public let isPublic: Bool
    public let directThumbURL: String?
    public let aspectRatio: Double
    public let dependencies: AppDependencies

    @State private var loadedImage: PlatformImage?

    public init(
        assetID: String,
        thumbHashBase64: String,
        isPublic: Bool,
        aspectRatio: Double,
        dependencies: AppDependencies,
        directThumbURL: String? = nil
    ) {
        self.assetID = assetID
        self.thumbHashBase64 = thumbHashBase64
        self.isPublic = isPublic
        self.directThumbURL = directThumbURL
        self.aspectRatio = aspectRatio
        self.dependencies = dependencies
    }

    private var safeAspectRatio: CGFloat {
        guard aspectRatio.isFinite, aspectRatio > 0 else { return 1.5 }
        return CGFloat(aspectRatio)
    }

    private var cacheKey: String {
        "\(isPublic ? "pub" : "adm")_thumb_\(assetID)"
    }

    public var body: some View {
        let placeholder = ThumbHashMemoryMemo.shared.image(
            for: thumbHashBase64,
            decoder: dependencies.thumbHash
        )

        Color.clear
            .aspectRatio(safeAspectRatio, contentMode: .fit)
            .overlay {
                ZStack {
                    NoirPalette.card(scheme)

                    if let placeholder {
                        platformSwiftUIImage(placeholder)
                            .resizable()
                            .scaledToFit()
                    }

                    if let loadedImage {
                        platformSwiftUIImage(loadedImage)
                            .resizable()
                            .scaledToFit()
                            .transition(.opacity)
                    }
                }
            }
            .clipped()
            .animation(.easeOut(duration: 0.18), value: loadedImage != nil)
            .task(id: cacheKey) {
                await loadThumbnail()
            }
    }

    private func loadThumbnail() async {
        loadedImage = nil
        if let cached = await dependencies.thumbCache.loadImage(key: cacheKey) {
            guard !Task.isCancelled else { return }
            loadedImage = cached
            return
        }

        do {
            let data: Data
            if isPublic, let directThumbURL, !directThumbURL.isEmpty {
                data = try await dependencies.api.fetchRemoteData(pathOrURL: directThumbURL)
            } else {
                data = try await dependencies.api.fetchThumbnailData(assetID: assetID, isPublic: isPublic)
            }
            guard !Task.isCancelled else { return }
            await dependencies.thumbCache.store(data: data, key: cacheKey)
            if !Task.isCancelled, let image = await DownsampledImageDecoder.decode(data: data, maxPixelSize: 640) {
                loadedImage = image
            }
        } catch {
            // Retain ThumbHash placeholder silently on transient cancellation or fetch errors.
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
