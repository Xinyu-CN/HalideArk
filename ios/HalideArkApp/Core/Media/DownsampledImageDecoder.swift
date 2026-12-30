import CoreGraphics
import Foundation
import ImageIO
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

public enum DownsampledImageDecoder {
    public static func decode(data: Data, maxPixelSize: Int) async -> PlatformImage? {
        guard !data.isEmpty, maxPixelSize > 0 else { return nil }
        #if canImport(UIKit)
        return await Task.detached(priority: .userInitiated) {
            decodeSync(data: data, maxPixelSize: maxPixelSize)
        }.value
        #elseif canImport(AppKit)
        guard let cgImage = await Task.detached(priority: .userInitiated, operation: {
            decodeCGImage(data: data, maxPixelSize: maxPixelSize)
        }).value else {
            return nil
        }
        return NSImage(cgImage: cgImage, size: NSSize(width: cgImage.width, height: cgImage.height))
        #endif
    }

    public static func decode(fileURL: URL, maxPixelSize: Int) async -> PlatformImage? {
        guard maxPixelSize > 0 else { return nil }
        #if canImport(UIKit)
        return await Task.detached(priority: .userInitiated) {
            decodeSync(fileURL: fileURL, maxPixelSize: maxPixelSize)
        }.value
        #elseif canImport(AppKit)
        guard let cgImage = await Task.detached(priority: .userInitiated, operation: {
            decodeCGImage(fileURL: fileURL, maxPixelSize: maxPixelSize)
        }).value else {
            return nil
        }
        return NSImage(cgImage: cgImage, size: NSSize(width: cgImage.width, height: cgImage.height))
        #endif
    }

    public static func decodeSync(data: Data, maxPixelSize: Int) -> PlatformImage? {
        guard let cgImage = decodeCGImage(data: data, maxPixelSize: maxPixelSize) else {
            return nil
        }
        return wrapCGImage(cgImage)
    }

    public static func decodeSync(fileURL: URL, maxPixelSize: Int) -> PlatformImage? {
        guard let cgImage = decodeCGImage(fileURL: fileURL, maxPixelSize: maxPixelSize) else {
            return nil
        }
        return wrapCGImage(cgImage)
    }

    private static func decodeCGImage(data: Data, maxPixelSize: Int) -> CGImage? {
        let sourceOptions: [CFString: Any] = [kCGImageSourceShouldCache: false]
        guard let source = CGImageSourceCreateWithData(data as CFData, sourceOptions as CFDictionary) else {
            return nil
        }
        return makeThumbnailCGImage(from: source, maxPixelSize: maxPixelSize)
    }

    private static func decodeCGImage(fileURL: URL, maxPixelSize: Int) -> CGImage? {
        let sourceOptions: [CFString: Any] = [kCGImageSourceShouldCache: false]
        guard let source = CGImageSourceCreateWithURL(fileURL as CFURL, sourceOptions as CFDictionary) else {
            return nil
        }
        return makeThumbnailCGImage(from: source, maxPixelSize: maxPixelSize)
    }

    private static func makeThumbnailCGImage(from source: CGImageSource, maxPixelSize: Int) -> CGImage? {
        let thumbOptions: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixelSize
        ]
        return CGImageSourceCreateThumbnailAtIndex(source, 0, thumbOptions as CFDictionary)
    }

    private static func wrapCGImage(_ cgImage: CGImage) -> PlatformImage {
        #if canImport(UIKit)
        let image = UIImage(cgImage: cgImage)
        return image.preparingForDisplay() ?? image
        #elseif canImport(AppKit)
        return NSImage(cgImage: cgImage, size: NSSize(width: cgImage.width, height: cgImage.height))
        #endif
    }
}
