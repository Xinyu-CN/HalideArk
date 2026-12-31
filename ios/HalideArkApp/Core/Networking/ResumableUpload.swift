import Foundation

extension APIClientProtocol {
    static func isTransientRetryable(_ error: Error) -> Bool {
        if error is CancellationError { return false }
        if let apiError = error as? HalideAPIError {
            switch apiError {
            case .transport:
                return true
            case .serverError(let code, _):
                return code == 408 || code == 429 || code >= 500
            default:
                return false
            }
        }
        return false
    }

    static func withTransientRetry<T>(
        maxAttempts: Int = 3,
        operation: () async throws -> T
    ) async throws -> T {
        var attempt = 0
        while true {
            try Task.checkCancellation()
            do {
                return try await operation()
            } catch {
                try Task.checkCancellation()
                attempt += 1
                guard attempt < maxAttempts, isTransientRetryable(error) else {
                    throw error
                }
                let backoffMS = 400 * attempt * attempt
                try await Task.sleep(for: .milliseconds(backoffMS))
            }
        }
    }

    // The server reopens the session by hash and size, including after an app restart.
    func uploadResumable(
        fileURL: URL,
        request: UploadSessionInitRequest,
        onProgress: @escaping @Sendable (Int64) async -> Void = { _ in }
    ) async throws -> AssetItem {
        let file = try FileHandle(forReadingFrom: fileURL)
        defer { try? file.close() }
        let size = try file.seekToEnd()
        guard request.totalSize > 0, size == request.totalSize else {
            throw HalideAPIError.transport("The source file size changed.")
        }
        let session = try await Self.withTransientRetry {
            try await initUploadSession(request)
        }
        let chunk = Int64(session.chunkSize)
        let uploaded = Set(session.uploadedChunks)
        guard session.status == "OPEN", chunk > 0, chunk <= 64 * 1024 * 1024,
              session.totalChunks == (request.totalSize - 1) / chunk + 1,
              uploaded.allSatisfy({ (0..<session.totalChunks).contains($0) }) else {
            throw HalideAPIError.decoding("Invalid upload session.")
        }

        func length(_ index: Int) -> Int64 {
            min(chunk, request.totalSize - Int64(index) * chunk)
        }
        var sent = uploaded.reduce(Int64(0)) { $0 + length($1) }
        await onProgress(sent)

        let chunkDir = FileManager.default.temporaryDirectory
            .appending(path: "HalideArkMultipart", directoryHint: .isDirectory)
        try? FileManager.default.createDirectory(at: chunkDir, withIntermediateDirectories: true)
        let partFileURL = chunkDir.appendingPathComponent("chunk-\(UUID().uuidString).part")
        defer { try? FileManager.default.removeItem(at: partFileURL) }

        for index in 0..<session.totalChunks where !uploaded.contains(index) {
            try Task.checkCancellation()
            let partBytes = length(index)
            try Self.extractChunkToTempFile(
                source: file,
                offset: UInt64(index) * UInt64(chunk),
                byteCount: Int(partBytes),
                destination: partFileURL
            )
            let baseSent = sent
            let receipt = try await Self.withTransientRetry {
                try await uploadSessionPartFile(
                    sessionID: session.sessionID,
                    partNumber: index,
                    fileURL: partFileURL,
                    byteCount: partBytes
                ) { inChunkSent, _ in
                    let clamped = min(partBytes, max(0, inChunkSent))
                    if clamped > 0 && clamped < partBytes {
                        Task { await onProgress(baseSent + clamped) }
                    }
                }
            }
            guard receipt.sessionID == session.sessionID,
                  receipt.partNumber == index,
                  receipt.receivedBytes == partBytes else {
                throw HalideAPIError.decoding("Invalid upload part receipt.")
            }
            sent += receipt.receivedBytes
            await onProgress(sent)
        }
        try Task.checkCancellation()
        return try await Self.withTransientRetry {
            try await completeUploadSession(id: session.sessionID)
        }
    }

    private static func extractChunkToTempFile(
        source: FileHandle,
        offset: UInt64,
        byteCount: Int,
        destination: URL
    ) throws {
        if FileManager.default.fileExists(atPath: destination.path) {
            try FileManager.default.removeItem(at: destination)
        }
        FileManager.default.createFile(atPath: destination.path, contents: nil)
        let writer = try FileHandle(forWritingTo: destination)
        defer { try? writer.close() }

        try source.seek(toOffset: offset)
        var remaining = byteCount
        let bufferSize = 262_144
        while remaining > 0 {
            let step = min(remaining, bufferSize)
            let copied: Int = try autoreleasepool {
                guard let slice = try source.read(upToCount: step), !slice.isEmpty else {
                    return 0
                }
                try writer.write(contentsOf: slice)
                return slice.count
            }
            if copied == 0 {
                throw HalideAPIError.transport("Incomplete file read.")
            }
            remaining -= copied
        }
    }
}
