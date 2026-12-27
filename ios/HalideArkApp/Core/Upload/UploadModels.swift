#if os(iOS)
import Foundation
import SwiftData

@Model public final class PersistedUploadTask {
    @Attribute(.unique) public var id: UUID
    public var phAssetIdentifier: String?
    public var filename: String
    public var isLivePhoto = false
    public var isVideo = false
    public var totalBytes: Int64 = 0
    public var uploadedBytes: Int64 = 0
    public var errorMessage: String?
    public var createdAt: Date
    private var stateName: String
    private var folder: String
    private var flattenCameraDirs: Bool
    private var uploadSource: String
    private var policyID: String?
    private var endpointIDs: [String]
    private var tags: [String]
    private var isPublic: Bool

    public init(id: UUID = UUID(), phAssetIdentifier: String?, filename: String, options: UploadBatchOptions) {
        self.id = id
        self.phAssetIdentifier = phAssetIdentifier
        self.filename = filename
        self.createdAt = Date()
        self.stateName = UploadTaskState.queued.rawValue
        self.folder = options.targetFolderPath.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        self.flattenCameraDirs = options.flattenCameraDirs
        self.uploadSource = options.uploadSource
        self.policyID = options.policyID
        self.endpointIDs = options.manualEndpointIDs
        self.tags = options.tags
        self.isPublic = options.isPublic
    }

    public var state: UploadTaskState {
        get { UploadTaskState(rawValue: stateName) ?? .failed }
        set { stateName = newValue.rawValue }
    }

    var options: UploadBatchOptions {
        UploadBatchOptions(
            targetFolderPath: folder, flattenCameraDirs: flattenCameraDirs, uploadSource: uploadSource,
            policyID: policyID, manualEndpointIDs: endpointIDs, tags: tags, isPublic: isPublic
        )
    }

    var relPath: String { folder.isEmpty ? filename : folder + "/" + filename }

    public var snapshot: UploadTaskSnapshot {
        UploadTaskSnapshot(
            id: id, phAssetIdentifier: phAssetIdentifier, filename: filename, relPath: relPath,
            isLivePhoto: isLivePhoto, isVideo: isVideo, totalBytes: totalBytes, uploadedBytes: uploadedBytes,
            state: state, errorMessage: errorMessage, createdAt: createdAt
        )
    }
}

@Model public final class SyncedAssetRecord {
    @Attribute(.unique) public var localIdentifier: String
    public var blake3: String
    public var remoteAssetID: String?
    public var syncedAt: Date

    public init(localIdentifier: String, blake3: String, remoteAssetID: String?, syncedAt: Date = .now) {
        self.localIdentifier = localIdentifier
        self.blake3 = blake3
        self.remoteAssetID = remoteAssetID
        self.syncedAt = syncedAt
    }
}
#endif
