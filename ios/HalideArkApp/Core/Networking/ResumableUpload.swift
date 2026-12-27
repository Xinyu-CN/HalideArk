import Foundation

extension APIClientProtocol {
    // The server reopens the session by hash and size, including after an app restart.
    func uploadResumable(
        fileURL: URL,
        request: UploadSessionInitRequest,
        onProgress: @Sendable (Int64) async -> Void = { _ in }
    ) async throws -> AssetItem {
        let file = try FileHandle(forReadingFrom: fileURL)
        defer { try? file.close() }
        let size = try file.seekToEnd()
        guard request.totalSize > 0, size == request.totalSize else {
            throw HalideAPIError.transport("The source file size changed.")
        }
        let session = try await initUploadSession(request)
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
        for index in 0..<session.totalChunks where !uploaded.contains(index) {
            try Task.checkCancellation()
            try file.seek(toOffset: UInt64(index) * UInt64(chunk))
            let count = Int(length(index))
            guard let part = try file.read(upToCount: count), part.count == count else {
                throw HalideAPIError.transport("Incomplete file read.")
            }
            let receipt = try await uploadSessionPart(sessionID: session.sessionID, partNumber: index, data: part)
            guard receipt.sessionID == session.sessionID, receipt.partNumber == index,
                  receipt.receivedBytes == count else {
                throw HalideAPIError.decoding("Invalid upload part receipt.")
            }
            sent += receipt.receivedBytes
            await onProgress(sent)
        }
        try Task.checkCancellation()
        return try await completeUploadSession(id: session.sessionID)
    }
}
