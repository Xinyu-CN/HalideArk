#if os(iOS)
import AVFoundation
import Foundation
import ImageIO
import Photos

public struct PhotoKitExtractor: Sendable {
    public struct ResourceFiles: Sendable {
        public let fileURL: URL
        public let filename: String
        public let motionFileURL: URL?
        public let motionFilename: String?
        public let liveContentID: String?
        public let isVideo: Bool
        fileprivate let directory: URL

        public func removeTemporaryFiles() {
            try? FileManager.default.removeItem(at: directory)
        }
    }

    public init() {}

    public func extract(localIdentifier: String) async throws -> ResourceFiles {
        let assets = PHAsset.fetchAssets(withLocalIdentifiers: [localIdentifier], options: nil)
        guard let asset = assets.firstObject else { throw HalideAPIError.notFound }
        let resources = PHAssetResource.assetResources(for: asset)
        let video = asset.mediaType == .video
        let live = asset.mediaSubtypes.contains(.photoLive)
        func resource(_ types: PHAssetResourceType...) -> PHAssetResource? {
            types.lazy.compactMap { type in resources.first { $0.type == type } }.first
        }

        // Prefer the original over an adjusted rendition, including the RAW side of a RAW+JPEG pair.
        let raw = resources.first {
            [.photo, .alternatePhoto, .fullSizePhoto].contains($0.type)
                && ($0.originalFilename as NSString).pathExtension.lowercased() == "dng"
        }
        let primary = video ? resource(.video, .fullSizeVideo) : raw ?? resource(.photo, .fullSizePhoto)
        let motion = live ? resource(.pairedVideo, .fullSizePairedVideo) : nil
        guard let primary, !live || motion != nil else { throw HalideAPIError.notFound }

        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        do {
            let ext = (primary.originalFilename as NSString).pathExtension
            let file = directory.appending(path: "primary").appendingPathExtension(ext)
            try await write(primary, to: file)
            var motionFile: URL?
            var identifier: String?
            if let motion {
                let movie = directory.appending(path: "motion.MOV")
                try await write(motion, to: movie)
                motionFile = movie
                identifier = photoIdentifier(at: file)
                if identifier == nil { identifier = await movieIdentifier(at: movie) }
            }
            try Task.checkCancellation()
            return ResourceFiles(
                fileURL: file, filename: primary.originalFilename, motionFileURL: motionFile,
                motionFilename: motion?.originalFilename, liveContentID: identifier, isVideo: video, directory: directory
            )
        } catch {
            try? FileManager.default.removeItem(at: directory)
            throw error
        }
    }

    private func write(_ resource: PHAssetResource, to destination: URL) async throws {
        try Task.checkCancellation()
        let options = PHAssetResourceRequestOptions()
        options.isNetworkAccessAllowed = true
        try await PHAssetResourceManager.default().writeData(for: resource, toFile: destination, options: options)
    }

    private func photoIdentifier(at url: URL) -> String? {
        guard let source = CGImageSourceCreateWithURL(url as CFURL, nil),
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let apple = properties[kCGImagePropertyMakerAppleDictionary] as? [String: Any] else { return nil }
        return (apple["17"] ?? apple["ContentIdentifier"]) as? String
    }

    private func movieIdentifier(at url: URL) async -> String? {
        let asset = AVURLAsset(url: url)
        guard let metadata = try? await asset.loadMetadata(for: .quickTimeMetadata),
              let item = AVMetadataItem.metadataItems(from: metadata, filteredByIdentifier: .quickTimeMetadataContentIdentifier).first
        else { return nil }
        return try? await item.load(.stringValue)
    }
}
#endif
