import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

@MainActor
private final class ThumbHashMemoryMemo {
    static let shared = ThumbHashMemoryMemo()
    private let cache: NSCache<NSString, PlatformImage> = {
        let c = NSCache<NSString, PlatformImage>()
        c.countLimit = 800
        return c
    }()

    func cachedImage(for base64: String) -> PlatformImage? {
        guard !base64.isEmpty else { return nil }
        return cache.object(forKey: base64 as NSString)
    }

    func decodeAndCache(base64: String, decoder: any ThumbHashDecoding) async -> PlatformImage? {
        guard !base64.isEmpty else { return nil }
        if let cached = cache.object(forKey: base64 as NSString) {
            return cached
        }
        #if canImport(UIKit)
        let decoded = await Task.detached(priority: .utility) {
            decoder.decodeImage(base64: base64)
        }.value
        #else
        let decoded = decoder.decodeImage(base64: base64)
        #endif
        if let decoded {
            cache.setObject(decoded, forKey: base64 as NSString)
        }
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

    @State private var placeholderImage: PlatformImage?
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
        let placeholder = placeholderImage ?? ThumbHashMemoryMemo.shared.cachedImage(for: thumbHashBase64)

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
        if placeholderImage == nil && !thumbHashBase64.isEmpty {
            placeholderImage = ThumbHashMemoryMemo.shared.cachedImage(for: thumbHashBase64)
            if placeholderImage == nil {
                placeholderImage = await ThumbHashMemoryMemo.shared.decodeAndCache(
                    base64: thumbHashBase64,
                    decoder: dependencies.thumbHash
                )
            }
        }
        guard !Task.isCancelled else { return }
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
