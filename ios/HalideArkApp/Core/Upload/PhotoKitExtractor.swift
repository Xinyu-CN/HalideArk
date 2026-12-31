#if os(iOS)
import AVFoundation
import Foundation
import ImageIO
import os
import Photos

public struct PhotoKitExtractor: Sendable {
    public static let tempSubdirectoryName = "HalideArkExtract"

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

        let parent = FileManager.default.temporaryDirectory
            .appending(path: Self.tempSubdirectoryName, directoryHint: .isDirectory)
        let directory = parent.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        do {
            let ext = (primary.originalFilename as NSString).pathExtension
            let file = directory.appending(path: "primary").appendingPathExtension(ext)
            try await writeCancellable(primary, to: file)
            var motionFile: URL?
            var identifier: String?
            if let motion {
                let movie = directory.appending(path: "motion.MOV")
                try await writeCancellable(motion, to: movie)
                motionFile = movie
                identifier = photoIdentifier(at: file)
                if identifier == nil { identifier = await movieIdentifier(at: movie) }
            }
            try Task.checkCancellation()
            return ResourceFiles(
                fileURL: file,
                filename: primary.originalFilename,
                motionFileURL: motionFile,
                motionFilename: motion?.originalFilename,
                liveContentID: identifier,
                isVideo: video,
                directory: directory
            )
        } catch {
            try? FileManager.default.removeItem(at: directory)
            throw error
        }
    }

    private func writeCancellable(_ resource: PHAssetResource, to destination: URL) async throws {
        try Task.checkCancellation()
        FileManager.default.createFile(atPath: destination.path, contents: nil)
        let writer = try FileHandle(forWritingTo: destination)

        struct RequestCancelState {
            var requestID: PHAssetResourceDataRequestID?
            var cancelled = false
            var writeError: Error?
            var finished = false
        }
        let state = OSAllocatedUnfairLock(initialState: RequestCancelState())

        do {
            try await withTaskCancellationHandler {
                try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
                    let options = PHAssetResourceRequestOptions()
                    options.isNetworkAccessAllowed = true

                    let reqID = PHAssetResourceManager.default().requestData(
                        for: resource,
                        options: options,
                        dataReceivedHandler: { chunk in
                            state.withLock { s in
                                guard !s.cancelled, s.writeError == nil else { return }
                                do {
                                    try writer.write(contentsOf: chunk)
                                } catch {
                                    s.writeError = error
                                }
                            }
                        },
                        completionHandler: { completionError in
                            try? writer.close()
                            let outcome: Result<Void, Error>? = state.withLock { s in
                                guard !s.finished else { return nil }
                                s.finished = true
                                if s.cancelled {
                                    return .failure(CancellationError())
                                }
                                if let writeErr = s.writeError {
                                    return .failure(writeErr)
                                }
                                if let completionError {
                                    return .failure(completionError)
                                }
                                return .success(())
                            }
                            if let outcome {
                                continuation.resume(with: outcome)
                            }
                        }
                    )

                    let cancelNow = state.withLock { s -> Bool in
                        s.requestID = reqID
                        return s.cancelled
                    }
                    if cancelNow {
                        PHAssetResourceManager.default().cancelDataRequest(reqID)
                    }
                }
            } onCancel: {
                let reqID = state.withLock { s -> PHAssetResourceDataRequestID? in
                    s.cancelled = true
                    return s.requestID
                }
                if let reqID {
                    PHAssetResourceManager.default().cancelDataRequest(reqID)
                }
            }
        } catch {
            try? writer.close()
            try? FileManager.default.removeItem(at: destination)
            throw error
        }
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
