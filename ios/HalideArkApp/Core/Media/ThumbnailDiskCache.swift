import Foundation
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
@preconcurrency import AppKit
#endif

public actor ThumbnailDiskCache: ThumbnailCacheProtocol {
    private let memoryCache = NSCache<NSString, PlatformImage>()
    private let directoryURL: URL
    private let maxBytes: Int64
    private var accessOrder: [String: UInt64] = [:]
    private var fileSizes: [String: Int64] = [:]
    private var cachedTotalBytes: Int64 = 0
    private var sizesInitialized = false
    private var accessCounter: UInt64 = 0

    public init(
        directory: URL? = nil,
        maxBytes: Int64 = 256 * 1024 * 1024,
        memoryCountLimit: Int = 500
    ) {
        if let directory {
            self.directoryURL = directory
        } else {
            let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
                ?? FileManager.default.temporaryDirectory
            self.directoryURL = caches.appendingPathComponent("HalideArkThumbnailCache", isDirectory: true)
        }
        self.maxBytes = max(0, maxBytes)
        self.memoryCache.countLimit = memoryCountLimit
        try? FileManager.default.createDirectory(at: self.directoryURL, withIntermediateDirectories: true)
    }

    public func loadImage(key: String) async -> PlatformImage? {
        let hashed = sanitizedKey(for: key)
        if let cached = memoryCache.object(forKey: hashed as NSString) {
            recordAccess(for: hashed, touchDisk: false)
            return cached
        }

        let url = fileURL(for: hashed)
        guard let data = try? Data(contentsOf: url),
              let image = decodePlatformImage(from: data) else {
            return nil
        }

        recordAccess(for: hashed, touchDisk: false)
        memoryCache.setObject(image, forKey: hashed as NSString, cost: data.count)
        return image
    }

    public func store(data: Data, key: String) async {
        let hashed = sanitizedKey(for: key)
        if let image = decodePlatformImage(from: data) {
            memoryCache.setObject(image, forKey: hashed as NSString, cost: data.count)
        }

        let fm = FileManager.default
        if !fm.fileExists(atPath: directoryURL.path) {
            try? fm.createDirectory(at: directoryURL, withIntermediateDirectories: true)
        }

        ensureIndexInitialized()
        let url = fileURL(for: hashed)
        do {
            try data.write(to: url, options: [.atomic])
            let newSize = Int64(data.count)
            let oldSize = fileSizes[hashed] ?? 0
            fileSizes[hashed] = newSize
            cachedTotalBytes += (newSize - oldSize)
            recordAccess(for: hashed, touchDisk: true)
            if cachedTotalBytes > maxBytes {
                evictIfNeeded()
            }
        } catch {
            return
        }
    }

    private func ensureIndexInitialized() {
        guard !sizesInitialized else { return }
        sizesInitialized = true
        let fm = FileManager.default
        guard let urls = try? fm.contentsOfDirectory(
            at: directoryURL,
            includingPropertiesForKeys: [.fileSizeKey, .isRegularFileKey],
            options: [.skipsHiddenFiles]
        ) else {
            return
        }
        var total: Int64 = 0
        for url in urls {
            guard let values = try? url.resourceValues(forKeys: [.fileSizeKey, .isRegularFileKey]),
                  values.isRegularFile == true else { continue }
            let sz = Int64(values.fileSize ?? 0)
            fileSizes[url.lastPathComponent] = sz
            total += sz
        }
        cachedTotalBytes = total
    }

    public func containsOnDisk(key: String) -> Bool {
        let hashed = sanitizedKey(for: key)
        return FileManager.default.fileExists(atPath: fileURL(for: hashed).path)
    }

    public func currentDiskBytes() -> Int64 {
        let fm = FileManager.default
        guard let urls = try? fm.contentsOfDirectory(
            at: directoryURL,
            includingPropertiesForKeys: [.fileSizeKey, .isRegularFileKey],
            options: [.skipsHiddenFiles]
        ) else {
            return 0
        }
        var total: Int64 = 0
        for url in urls {
            guard let values = try? url.resourceValues(forKeys: [.fileSizeKey, .isRegularFileKey]),
                  values.isRegularFile == true,
                  let size = values.fileSize else {
                continue
            }
            total += Int64(size)
        }
        return total
    }

    public func clearAll() {
        memoryCache.removeAllObjects()
        accessOrder.removeAll()
        fileSizes.removeAll()
        cachedTotalBytes = 0
        sizesInitialized = true
        let fm = FileManager.default
        if let urls = try? fm.contentsOfDirectory(at: directoryURL, includingPropertiesForKeys: nil) {
            for url in urls {
                try? fm.removeItem(at: url)
            }
        }
    }

    private func sanitizedKey(for key: String) -> String {
        BLAKE3.hash(data: Data(key.utf8))
    }

    private func fileURL(for hashedKey: String) -> URL {
        directoryURL.appendingPathComponent(hashedKey, isDirectory: false)
    }

    private func recordAccess(for hashedKey: String, touchDisk: Bool) {
        accessCounter += 1
        accessOrder[hashedKey] = accessCounter
        if touchDisk {
            let path = fileURL(for: hashedKey).path
            if FileManager.default.fileExists(atPath: path) {
                try? FileManager.default.setAttributes([.modificationDate: Date()], ofItemAtPath: path)
            }
        }
    }

    private func evictIfNeeded() {
        let fm = FileManager.default
        guard let urls = try? fm.contentsOfDirectory(
            at: directoryURL,
            includingPropertiesForKeys: [.fileSizeKey, .contentModificationDateKey, .isRegularFileKey],
            options: [.skipsHiddenFiles]
        ) else {
            return
        }

        struct Entry {
            let url: URL
            let key: String
            let size: Int64
            let modifiedAt: Date
            let order: UInt64?
        }

        var entries: [Entry] = []
        var totalBytes: Int64 = 0

        for url in urls {
            guard let values = try? url.resourceValues(
                forKeys: [.fileSizeKey, .contentModificationDateKey, .isRegularFileKey]
            ),
                  values.isRegularFile == true else {
                continue
            }
            let size = Int64(values.fileSize ?? 0)
            let modifiedAt = values.contentModificationDate ?? .distantPast
            let key = url.lastPathComponent
            entries.append(Entry(
                url: url,
                key: key,
                size: size,
                modifiedAt: modifiedAt,
                order: accessOrder[key]
            ))
            totalBytes += size
        }

        guard totalBytes > maxBytes else { return }

        entries.sort { lhs, rhs in
            if let lOrder = lhs.order, let rOrder = rhs.order {
                return lOrder < rOrder
            }
            if lhs.modifiedAt != rhs.modifiedAt {
                return lhs.modifiedAt < rhs.modifiedAt
            }
            return lhs.key < rhs.key
        }

        for entry in entries {
            if totalBytes <= maxBytes {
                break
            }
            try? fm.removeItem(at: entry.url)
            memoryCache.removeObject(forKey: entry.key as NSString)
            accessOrder.removeValue(forKey: entry.key)
            fileSizes.removeValue(forKey: entry.key)
            totalBytes -= entry.size
        }
        cachedTotalBytes = max(0, totalBytes)
        sizesInitialized = true
    }

    private func decodePlatformImage(from data: Data) -> PlatformImage? {
        DownsampledImageDecoder.decodeSync(data: data, maxPixelSize: 640)
    }
}
