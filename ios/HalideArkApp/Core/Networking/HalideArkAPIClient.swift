import Foundation

final class RedirectAuthStripDelegate: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        var redirected = request
        let origURL = task.originalRequest?.url
        let nextURL = request.url
        let sameOrigin = origURL?.scheme?.lowercased() == nextURL?.scheme?.lowercased()
            && origURL?.host?.lowercased() == nextURL?.host?.lowercased()
            && origURL?.port == nextURL?.port
        let staysInAPI = nextURL?.path.contains("/api/v1/") == true
        if !sameOrigin || !staysInAPI {
            redirected.setValue(nil, forHTTPHeaderField: "Authorization")
        }
        completionHandler(redirected)
    }
}

final class UploadProgressDelegate: NSObject, URLSessionTaskDelegate, Sendable {
    private let redirectDelegate = RedirectAuthStripDelegate()
    private let onProgress: @Sendable (Int64, Int64) -> Void

    init(onProgress: @escaping @Sendable (Int64, Int64) -> Void) {
        self.onProgress = onProgress
    }

    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        didSendBodyData bytesSent: Int64,
        totalBytesSent: Int64,
        totalBytesExpectedToSend: Int64
    ) {
        onProgress(totalBytesSent, totalBytesExpectedToSend)
    }

    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        redirectDelegate.urlSession(
            session,
            task: task,
            willPerformHTTPRedirection: response,
            newRequest: request,
            completionHandler: completionHandler
        )
    }
}

public actor HalideArkAPIClient: APIClientProtocol {
    private static let defaultManagedSession: URLSession = {
        let config = URLSessionConfiguration.default
        config.timeoutIntervalForRequest = 30
        config.timeoutIntervalForResource = 900
        config.httpShouldSetCookies = false
        config.httpCookieAcceptPolicy = .never
        return URLSession(configuration: config, delegate: RedirectAuthStripDelegate(), delegateQueue: nil)
    }()

    private let session: URLSession
    private let keychain: KeychainStoreProtocol
    private let tokenRefreshActor: TokenRefreshActor
    private var serverURL: URL?

    public init(
        keychain: KeychainStoreProtocol = KeychainStore(),
        session: URLSession? = nil,
        serverURL: URL? = nil
    ) {
        let resolvedSession = session ?? Self.defaultManagedSession
        self.keychain = keychain
        self.session = resolvedSession
        self.tokenRefreshActor = TokenRefreshActor(keychain: keychain, session: resolvedSession)
        self.serverURL = (serverURL ?? keychain.load().flatMap { URL(string: $0.serverURL) })
            .flatMap(HalideHTTP.normalize)
    }

    public func currentServerURL() -> URL? { serverURL }

    public func configure(serverURL: URL) {
        self.serverURL = HalideHTTP.normalize(serverURL)
    }

    public func restoreSession() async -> AdminUser? {
        guard let serverURL, keychain.load()?.matches(serverURL) == true else { return nil }
        return try? await json("auth/me")
    }

    public func restoreSessionDetailed() async -> SessionRestoreResult {
        guard let serverURL, let creds = keychain.load(), creds.matches(serverURL) else {
            return .unauthenticated
        }
        do {
            let user: AdminUser = try await json("auth/me", timeout: 10)
            return .authenticated(user)
        } catch HalideAPIError.unauthorized {
            return .unauthenticated
        } catch {
            guard keychain.load()?.matches(serverURL) == true else {
                return .unauthenticated
            }
            return .offlineCached(
                username: creds.username.isEmpty ? "admin" : creds.username,
                serverURL: serverURL,
                message: error.localizedDescription
            )
        }
    }

    public func checkHealth(serverURL: URL) async throws -> (HealthResponse, Int) {
        var request = URLRequest(url: try HalideHTTP.url(serverURL, "health"))
        request.timeoutInterval = 8
        let start = ContinuousClock.now
        let (data, http) = try await HalideHTTP.send(request, using: session)
        let elapsed = start.duration(to: .now).components
        let ms = elapsed.seconds * 1000 + elapsed.attoseconds / 1_000_000_000_000_000
        try HalideHTTP.validate(http, data: data)
        return (try HalideHTTP.decode(HealthResponse.self, from: data), Int(ms))
    }

    public func login(serverURL: URL, username: String, password: String) async throws -> AuthTokenResponse {
        guard let base = HalideHTTP.normalize(serverURL) else { throw HalideAPIError.invalidBaseURL }
        var request = URLRequest(url: try HalideHTTP.url(base, "auth/login"))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try HalideJSON.makeEncoder().encode(["username": username, "password": password])
        let (data, http) = try await HalideHTTP.send(request, using: session)
        try HalideHTTP.validate(http, data: data)
        let auth = try HalideHTTP.decode(AuthTokenResponse.self, from: data)
        try await tokenRefreshActor.signIn(StoredCredentials(
            serverURL: base.absoluteString,
            username: auth.user.username.isEmpty ? username : auth.user.username,
            accessToken: auth.accessToken,
            refreshToken: auth.refreshToken
        ))
        self.serverURL = base
        return auth
    }

    public func logout() async {
        guard let previous = await tokenRefreshActor.signOut(),
              let base = URL(string: previous.serverURL),
              let url = try? HalideHTTP.url(base, "auth/logout") else { return }
        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.setValue("Bearer \(previous.accessToken)", forHTTPHeaderField: "Authorization")
        _ = try? await HalideHTTP.send(request, using: session)
    }

    // MARK: - Gallery and library

    public func fetchPublicGallery(mediaType: MediaType?, page: Int, pageSize: Int) async throws -> PublicGalleryResponse {
        var query = [
            URLQueryItem(name: "page", value: String(page)),
            URLQueryItem(name: "page_size", value: String(pageSize))
        ]
        if let mediaType { query.append(URLQueryItem(name: "media_type", value: mediaType.rawValue)) }
        return try await json("public/gallery", query: query, authenticated: false)
    }

    public func fetchPublicAlbum(slug: String) async throws -> PublicAlbumDetailResponse {
        try await json("public/albums/\(segment(slug))", authenticated: false)
    }

    public func fetchAlbums() async throws -> [AlbumItem] { try await list("albums") }
    public func fetchFolderTree() async throws -> [FolderNode] { try await list("folders/tree") }
    public func fetchTags() async throws -> [TagItem] { try await list("tags") }
    public func fetchUploadSources() async throws -> [String] { try await list("upload-sources") }

    public func createFolder(path: String) async throws -> FolderNode {
        try await post("folders", ["path": path])
    }

    public func fetchAssets(filter: AssetSearchFilter) async throws -> PaginatedAssets {
        var queryItems: [URLQueryItem] = [
            URLQueryItem(name: "include_subfolders", value: filter.includeSubfolders ? "true" : "false"),
            URLQueryItem(name: "page", value: String(filter.page)),
            URLQueryItem(name: "page_size", value: String(filter.pageSize))
        ]

        if let folderID = filter.folderID?.trimmingCharacters(in: .whitespacesAndNewlines), !folderID.isEmpty {
            queryItems.append(URLQueryItem(name: "folder_id", value: folderID))
        }
        if let mediaType = filter.mediaType {
            queryItems.append(URLQueryItem(name: "media_type", value: mediaType.rawValue))
        }
        if let uploadSource = filter.uploadSource?.trimmingCharacters(in: .whitespacesAndNewlines), !uploadSource.isEmpty {
            queryItems.append(URLQueryItem(name: "upload_source", value: uploadSource))
        }
        if !filter.tags.isEmpty {
            queryItems.append(URLQueryItem(name: "tags", value: filter.tags.joined(separator: ",")))
        }
        if let cameraModel = filter.cameraModel?.trimmingCharacters(in: .whitespacesAndNewlines), !cameraModel.isEmpty {
            queryItems.append(URLQueryItem(name: "camera_model", value: cameraModel))
        }
        if let lensModel = filter.lensModel?.trimmingCharacters(in: .whitespacesAndNewlines), !lensModel.isEmpty {
            queryItems.append(URLQueryItem(name: "lens_model", value: lensModel))
        }
        if let focalMin = filter.focalMin {
            queryItems.append(URLQueryItem(name: "focal_min", value: String(focalMin)))
        }
        if let focalMax = filter.focalMax {
            queryItems.append(URLQueryItem(name: "focal_max", value: String(focalMax)))
        }
        if let query = filter.query?.trimmingCharacters(in: .whitespacesAndNewlines), !query.isEmpty {
            queryItems.append(URLQueryItem(name: "q", value: query))
        }
        if let isPublic = filter.isPublic {
            queryItems.append(URLQueryItem(name: "is_public", value: isPublic ? "true" : "false"))
        }

        return try await json("assets", query: queryItems)
    }

    public func fetchAssetDetail(id: String) async throws -> AssetItem {
        try await json("assets/\(segment(id))")
    }

    public func batchUpdateTags(assetIDs: [String], add: [String], remove: [String]) async throws {
        let body = ["asset_ids": assetIDs, "add_tags": add, "remove_tags": remove]
        _ = try await execute(makeRequest("assets/batch-tags", method: "POST", body: body))
    }

    public func fetchThumbnailData(assetID: String, isPublic: Bool) async throws -> Data {
        let path = (isPublic ? "public/" : "") + "assets/\(segment(assetID))/thumb"
        return try await execute(makeRequest(path, timeout: 30), authenticated: !isPublic)
    }

    public func fetchRemoteData(pathOrURL: String) async throws -> Data {
        guard let url = resolve(pathOrURL, against: serverURL) else {
            throw HalideAPIError.invalidBaseURL
        }
        var request = URLRequest(url: url)
        request.timeoutInterval = 30
        let (data, http) = try await HalideHTTP.send(request, using: session)
        try HalideHTTP.validate(http, data: data)
        return data
    }

    public func fetchImageData(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> Data {
        let path = (isPublic ? "public/" : "") + "assets/\(segment(assetID))/media"
        let query = isPublic ? [] : [URLQueryItem(name: "variant", value: variant.rawValue)]
        return try await execute(makeRequest(path, query: query, timeout: 120), authenticated: !isPublic)
    }

    public func downloadImageToTempFile(assetID: String, variant: MediaVariant, isPublic: Bool) async throws -> URL {
        try await downloadImageToTempFile(assetID: assetID, variant: variant, isPublic: isPublic, overridePathOrURL: nil)
    }

    public func downloadImageToTempFile(
        assetID: String,
        variant: MediaVariant,
        isPublic: Bool,
        overridePathOrURL: String?
    ) async throws -> URL {
        if isPublic, let overridePathOrURL, !overridePathOrURL.isEmpty,
           let resolved = resolve(overridePathOrURL, against: serverURL) {
            var request = URLRequest(url: resolved)
            request.timeoutInterval = 300
            return try await downloadToTempFile(request, authenticated: false)
        }
        let path = (isPublic ? "public/" : "") + "assets/\(segment(assetID))/media"
        let query = isPublic ? [] : [URLQueryItem(name: "variant", value: variant.rawValue)]
        let request = try makeRequest(path, query: query, timeout: 300)
        return try await downloadToTempFile(request, authenticated: !isPublic)
    }

    public func downloadSignedFileToTemp(
        assetID: String,
        component: ComponentType,
        variant: MediaVariant
    ) async throws -> URL {
        let signed = try await fetchSignedStreamURL(
            assetID: assetID,
            component: component,
            variant: variant,
            download: true
        )
        var request = URLRequest(url: signed)
        request.timeoutInterval = 600
        return try await downloadToTempFile(request, authenticated: false)
    }

    public func fetchSignedStreamURL(
        assetID: String, component: ComponentType, variant: MediaVariant, download: Bool
    ) async throws -> URL {
        let base = try requireServerURL()
        let response: SignedMediaURLResponse = try await json("assets/\(segment(assetID))/signed-url", query: [
            URLQueryItem(name: "component", value: component.rawValue),
            URLQueryItem(name: "variant", value: variant.rawValue),
            URLQueryItem(name: "download", value: String(download))
        ])
        guard let url = resolve(response.url, against: base) else { throw HalideAPIError.invalidBaseURL }
        return url
    }

    public func resolveAbsoluteURL(pathOrURL: String) -> URL? {
        resolve(pathOrURL, against: serverURL)
    }

    private func resolve(_ value: String, against base: URL?) -> URL? {
        var path = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !path.isEmpty else { return nil }
        if let base, path.hasPrefix("/api/"), !base.path.isEmpty {
            path = base.path(percentEncoded: true) + path
        }
        guard let url = URL(string: path, relativeTo: base?.appendingPathComponent(""))?.absoluteURL,
              let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme),
              url.host != nil else { return nil }
        return url
    }

    // MARK: - Uploads

    public func precheck(items: [PrecheckItemInput]) async throws -> PrecheckResponse {
        var results: [PrecheckItemResult] = []
        for start in stride(from: 0, to: items.count, by: 100) {
            let batch = Array(items[start...].prefix(100))
            let response: PrecheckResponse = try await post("assets/precheck", ["items": batch])
            results.append(contentsOf: response.results)
        }
        return PrecheckResponse(results: results)
    }

    public func uploadMultipart(
        fileURL: URL,
        filename: String,
        mimeType: String,
        motionFileURL: URL?,
        motionFilename: String?,
        relPath: String,
        options: UploadBatchOptions,
        liveContentID: String?,
        onProgress: (@Sendable (Int64, Int64) -> Void)?
    ) async throws -> AssetItem {
        let baseURL = try requireServerURL()
        let url = try HalideHTTP.url(baseURL, "assets/upload")

        let boundary = "HalideArkBoundary-\(UUID().uuidString)"
        let (tempFileURL, contentLength) = try await Self.writeMultipartBodyToTempFile(
            boundary: boundary,
            fileURL: fileURL,
            filename: filename,
            mimeType: mimeType,
            motionFileURL: motionFileURL,
            motionFilename: motionFilename,
            relPath: relPath,
            options: options,
            liveContentID: liveContentID
        )
        defer { try? FileManager.default.removeItem(at: tempFileURL) }

        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.timeoutInterval = 600
        request.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(String(contentLength), forHTTPHeaderField: "Content-Length")

        let delegate: UploadProgressDelegate? = onProgress.map { UploadProgressDelegate(onProgress: $0) }

        guard serverURL == baseURL else { throw HalideAPIError.unauthorized }
        let data = try await execute(request, file: tempFileURL, delegate: delegate)
        return try HalideHTTP.decode(AssetItem.self, from: data)
    }

    public func initUploadSession(_ req: UploadSessionInitRequest) async throws -> UploadSessionResponse {
        try await post("assets/upload-sessions", req)
    }

    public func getUploadSession(id: String) async throws -> UploadSessionResponse {
        try await json("assets/upload-sessions/\(segment(id))")
    }

    public func uploadSessionPart(sessionID: String, partNumber: Int, data: Data) async throws -> UploadPartResponse {
        var request = try makeRequest(
            "assets/upload-sessions/\(segment(sessionID))/parts/\(partNumber)",
            method: "PUT",
            timeout: 600
        )
        request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        request.httpBody = data
        return try HalideHTTP.decode(UploadPartResponse.self, from: await execute(request))
    }

    public func uploadSessionPartFile(
        sessionID: String,
        partNumber: Int,
        fileURL: URL,
        byteCount: Int64,
        onProgress: (@Sendable (Int64, Int64) -> Void)?
    ) async throws -> UploadPartResponse {
        var request = try makeRequest(
            "assets/upload-sessions/\(segment(sessionID))/parts/\(partNumber)",
            method: "PUT",
            timeout: 600
        )
        request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        request.setValue(String(byteCount), forHTTPHeaderField: "Content-Length")
        let delegate: UploadProgressDelegate? = onProgress.map { UploadProgressDelegate(onProgress: $0) }
        let data = try await execute(request, file: fileURL, delegate: delegate)
        return try HalideHTTP.decode(UploadPartResponse.self, from: data)
    }

    public func completeUploadSession(id: String) async throws -> AssetItem {
        try await json("assets/upload-sessions/\(segment(id))/complete", method: "POST", timeout: 600)
    }

    // MARK: - Sharing, storage and maintenance

    public func fetchShares() async throws -> [ShareLinkItem] { try await list("shares") }

    public func createShare(_ input: ShareCreateInput) async throws -> ShareLinkItem {
        try await post("shares", input)
    }

    public func fetchStorageEndpoints() async throws -> [StorageEndpoint] { try await list("storage/endpoints") }

    public func testStorageEndpoint(id: String) async throws -> StorageTestResult {
        try await json("storage/endpoints/\(segment(id))/test", method: "POST", timeout: 120)
    }

    public func fetchStoragePolicies() async throws -> [StoragePolicy] { try await list("storage/policies") }
    public func fetchAnomalies() async throws -> [AssetReplica] { try await list("storage/anomalies") }
    public func fetchScrubJobs() async throws -> [ScrubJob] { try await list("storage/scrub-jobs") }

    public func triggerScrub(jobType: ScrubJobType, endpointID: String?, sampleRate: Double) async throws -> ScrubJob {
        struct Body: Encodable {
            let job_type: ScrubJobType
            let endpoint_id: String?
            let sample_rate: Double
        }
        return try await post("storage/scrub-jobs", Body(job_type: jobType, endpoint_id: endpointID, sample_rate: sampleRate))
    }

    public func triggerHeal(replicaIDs: [String]?, endpointID: String?) async throws -> ScrubJob {
        struct Body: Encodable {
            let replica_ids: [String]?
            let endpoint_id: String?
        }
        return try await post("storage/heal", Body(replica_ids: replicaIDs, endpoint_id: endpointID))
    }

    public func extractWatermark(imageData: Data, filename: String) async throws -> WatermarkTraceResponse {
        let baseURL = try requireServerURL()
        let url = try HalideHTTP.url(baseURL, "watermark/extract")

        let boundary = "HalideArkWatermark-\(UUID().uuidString)"
        let safeFilename = Self.sanitizeMultipartHeaderValue(filename.isEmpty ? "trace.jpg" : filename)
        let mimeType = Self.inferMimeType(forFilename: safeFilename)

        let tempURL = FileManager.default.temporaryDirectory
            .appendingPathComponent("halideark-wm-\(UUID().uuidString).tmp")
        FileManager.default.createFile(atPath: tempURL.path, contents: nil)
        defer { try? FileManager.default.removeItem(at: tempURL) }

        let contentLength: Int64
        do {
            let writer = try FileHandle(forWritingTo: tempURL)
            defer { try? writer.close() }
            try writer.write(contentsOf: Data("--\(boundary)\r\n".utf8))
            try writer.write(contentsOf: Data("Content-Disposition: form-data; name=\"file\"; filename=\"\(safeFilename)\"\r\n".utf8))
            try writer.write(contentsOf: Data("Content-Type: \(mimeType)\r\n\r\n".utf8))
            try writer.write(contentsOf: imageData)
            try writer.write(contentsOf: Data("\r\n--\(boundary)--\r\n".utf8))
            contentLength = Int64(try writer.offset())
        } catch {
            throw HalideAPIError.transport("Failed to prepare watermark upload: \(error.localizedDescription)")
        }

        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.timeoutInterval = 120
        request.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(String(contentLength), forHTTPHeaderField: "Content-Length")

        return try HalideHTTP.decode(WatermarkTraceResponse.self, from: await execute(request, file: tempURL))
    }

    // MARK: - Transport

    private func requireServerURL() throws -> URL {
        guard let serverURL else { throw HalideAPIError.invalidBaseURL }
        return serverURL
    }

    private func segment(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-._~"))) ?? ""
    }

    private func makeRequest(
        _ path: String,
        method: String = "GET",
        query: [URLQueryItem] = [],
        body: (any Encodable)? = nil,
        timeout: TimeInterval = 30
    ) throws -> URLRequest {
        var request = URLRequest(url: try HalideHTTP.url(requireServerURL(), path, query: query))
        request.httpMethod = method
        request.timeoutInterval = timeout
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try HalideJSON.makeEncoder().encode(body)
        }
        return request
    }

    private func list<Element: Decodable>(_ path: String) async throws -> [Element] {
        let result: [Element]? = try await json(path)
        return result ?? []
    }

    private func post<Response: Decodable>(
        _ path: String,
        _ body: some Encodable,
        timeout: TimeInterval = 30
    ) async throws -> Response {
        let request = try makeRequest(path, method: "POST", body: body, timeout: timeout)
        return try HalideHTTP.decode(Response.self, from: await execute(request))
    }

    private func json<Response: Decodable>(
        _ path: String,
        method: String = "GET",
        query: [URLQueryItem] = [],
        authenticated: Bool = true,
        timeout: TimeInterval = 30
    ) async throws -> Response {
        var request = try makeRequest(path, method: method, query: query, timeout: timeout)
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        let data = try await execute(request, authenticated: authenticated)
        return try HalideHTTP.decode(Response.self, from: data)
    }

    private func execute(
        _ request: URLRequest, authenticated: Bool = true, file: URL? = nil, delegate: UploadProgressDelegate? = nil
    ) async throws -> Data {
        let base = try requireServerURL()
        var request = request
        var token: String?
        if authenticated {
            guard let credentials = keychain.load(), credentials.matches(base) else { throw HalideAPIError.unauthorized }
            token = credentials.accessToken
            request.setValue("Bearer \(credentials.accessToken)", forHTTPHeaderField: "Authorization")
        }
        var (data, http) = try await HalideHTTP.send(request, using: session, file: file, delegate: delegate)
        if http.statusCode == 401, let token {
            let rotated = try await tokenRefreshActor.refreshAccessToken(serverURL: base, failedAccessToken: token)
            request.setValue("Bearer \(rotated)", forHTTPHeaderField: "Authorization")
            (data, http) = try await HalideHTTP.send(request, using: session, file: file, delegate: delegate)
        }
        try HalideHTTP.validate(http, data: data)
        return data
    }

    private func downloadToTempFile(_ request: URLRequest, authenticated: Bool = true) async throws -> URL {
        let base = try requireServerURL()
        var request = request
        var token: String?
        if authenticated {
            guard let credentials = keychain.load(), credentials.matches(base) else { throw HalideAPIError.unauthorized }
            token = credentials.accessToken
            request.setValue("Bearer \(credentials.accessToken)", forHTTPHeaderField: "Authorization")
        }
        var (fileURL, http) = try await HalideHTTP.download(request, using: session)
        if http.statusCode == 401, let token {
            try? FileManager.default.removeItem(at: fileURL)
            let rotated = try await tokenRefreshActor.refreshAccessToken(serverURL: base, failedAccessToken: token)
            request.setValue("Bearer \(rotated)", forHTTPHeaderField: "Authorization")
            (fileURL, http) = try await HalideHTTP.download(request, using: session)
        }
        if !(200..<300).contains(http.statusCode) {
            let errData = (try? Data(contentsOf: fileURL)) ?? Data()
            try? FileManager.default.removeItem(at: fileURL)
            try HalideHTTP.validate(http, data: errData)
        }
        return fileURL
    }

    private nonisolated static func sanitizeMultipartHeaderValue(_ value: String) -> String {
        value
            .replacingOccurrences(of: "\r", with: "")
            .replacingOccurrences(of: "\n", with: "")
            .replacingOccurrences(of: "\"", with: "_")
    }

    nonisolated static func inferMimeType(forFilename filename: String) -> String {
        let ext = (filename as NSString).pathExtension.lowercased()
        switch ext {
        case "jpg", "jpeg": return "image/jpeg"
        case "png": return "image/png"
        case "webp": return "image/webp"
        case "avif": return "image/avif"
        case "heic": return "image/heic"
        case "heif": return "image/heif"
        case "dng": return "image/x-adobe-dng"
        case "mov": return "video/quicktime"
        case "mp4": return "video/mp4"
        default: return "application/octet-stream"
        }
    }

    private nonisolated static func writeMultipartBodyToTempFile(
        boundary: String,
        fileURL: URL,
        filename: String,
        mimeType: String,
        motionFileURL: URL?,
        motionFilename: String?,
        relPath: String,
        options: UploadBatchOptions,
        liveContentID: String?
    ) async throws -> (url: URL, size: Int64) {
        let multipartDir = FileManager.default.temporaryDirectory
            .appending(path: "HalideArkMultipart", directoryHint: .isDirectory)
        try? FileManager.default.createDirectory(at: multipartDir, withIntermediateDirectories: true)
        let tempURL = multipartDir
            .appendingPathComponent("halideark-multipart-\(UUID().uuidString).tmp")
        FileManager.default.createFile(atPath: tempURL.path, contents: nil)

        do {
            let writer = try FileHandle(forWritingTo: tempURL)
            defer { try? writer.close() }

            func writeString(_ str: String) throws {
                try writer.write(contentsOf: Data(str.utf8))
            }

            func writeField(name: String, value: String) throws {
                try writeString("--\(boundary)\r\n")
                try writeString("Content-Disposition: form-data; name=\"\(name)\"\r\n\r\n")
                try writeString("\(value)\r\n")
            }

            func writeFilePart(fieldName: String, sourceURL: URL, partFilename: String, partMimeType: String) throws {
                let safeFilename = sanitizeMultipartHeaderValue(partFilename)
                try writeString("--\(boundary)\r\n")
                try writeString("Content-Disposition: form-data; name=\"\(fieldName)\"; filename=\"\(safeFilename)\"\r\n")
                try writeString("Content-Type: \(sanitizeMultipartHeaderValue(partMimeType))\r\n\r\n")

                let reader = try FileHandle(forReadingFrom: sourceURL)
                defer { try? reader.close() }
                let chunkSize = 262_144
                while true {
                    try Task.checkCancellation()
                    let bytesCopied: Int = try autoreleasepool {
                        guard let chunk = try reader.read(upToCount: chunkSize), !chunk.isEmpty else {
                            return 0
                        }
                        try writer.write(contentsOf: chunk)
                        return chunk.count
                    }
                    if bytesCopied == 0 {
                        break
                    }
                }
                try writeString("\r\n")
            }

            if !relPath.isEmpty {
                try writeField(name: "rel_path", value: relPath)
            }
            if !options.uploadSource.isEmpty {
                try writeField(name: "upload_source", value: options.uploadSource)
            }
            try writeField(name: "flatten_camera_dirs", value: options.flattenCameraDirs ? "true" : "false")
            if let policyID = options.policyID, !policyID.isEmpty {
                try writeField(name: "policy_id", value: policyID)
            }
            if !options.manualEndpointIDs.isEmpty {
                try writeField(name: "endpoint_ids", value: options.manualEndpointIDs.joined(separator: ","))
            }
            if let liveContentID, !liveContentID.isEmpty {
                try writeField(name: "live_content_id", value: liveContentID)
            }
            if !options.tags.isEmpty {
                try writeField(name: "tags", value: options.tags.joined(separator: ","))
            }
            try writeField(name: "is_public", value: options.isPublic ? "true" : "false")

            let name = filename.isEmpty ? fileURL.lastPathComponent : filename
            try writeFilePart(
                fieldName: "file",
                sourceURL: fileURL,
                partFilename: name,
                partMimeType: mimeType.isEmpty ? inferMimeType(forFilename: name) : mimeType
            )

            if let motionFileURL {
                let resolvedMotionName = motionFilename.flatMap { $0.isEmpty ? nil : $0 }
                    ?? motionFileURL.lastPathComponent
                try writeFilePart(
                    fieldName: "motion_file",
                    sourceURL: motionFileURL,
                    partFilename: resolvedMotionName,
                    partMimeType: "video/quicktime"
                )
            }

            try writeString("--\(boundary)--\r\n")
            return (tempURL, Int64(try writer.offset()))
        } catch {
            try? FileManager.default.removeItem(at: tempURL)
            try Task.checkCancellation()
            throw HalideAPIError.transport("Failed to prepare multipart upload: \(error.localizedDescription)")
        }
    }
}

enum HalideHTTP {
    static func normalize(_ url: URL) -> URL? {
        guard var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let scheme = parts.scheme?.lowercased(), ["http", "https"].contains(scheme),
              let host = parts.host, !host.isEmpty, parts.user == nil, parts.password == nil else { return nil }
        parts.scheme = scheme
        parts.query = nil
        parts.fragment = nil
        while parts.percentEncodedPath.hasSuffix("/") { parts.percentEncodedPath.removeLast() }
        return parts.url
    }

    static func url(_ base: URL, _ path: String, query: [URLQueryItem] = []) throws -> URL {
        guard let normalized = normalize(base),
              var parts = URLComponents(url: normalized, resolvingAgainstBaseURL: false) else {
            throw HalideAPIError.invalidBaseURL
        }
        parts.percentEncodedPath += "/api/v1/" + path
        if !query.isEmpty {
            parts.queryItems = query
            // Go decodes literal plus signs in query values as spaces.
            parts.percentEncodedQuery = parts.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        }
        guard let url = parts.url else { throw HalideAPIError.invalidBaseURL }
        return url
    }

    static func send(
        _ request: URLRequest, using session: URLSession, file: URL? = nil, delegate: UploadProgressDelegate? = nil
    ) async throws -> (Data, HTTPURLResponse) {
        var request = request
        request.httpShouldHandleCookies = false
        request.cachePolicy = .reloadIgnoringLocalCacheData
        let result: (Data, URLResponse)
        do {
            if let file {
                result = try await session.upload(for: request, fromFile: file, delegate: delegate)
            } else {
                result = try await session.data(for: request)
            }
        } catch {
            try Task.checkCancellation()
            throw HalideAPIError.transport(error.localizedDescription)
        }
        guard let http = result.1 as? HTTPURLResponse else {
            throw HalideAPIError.transport("Invalid HTTP response.")
        }
        return (result.0, http)
    }

    static func download(_ request: URLRequest, using session: URLSession) async throws -> (URL, HTTPURLResponse) {
        var request = request
        request.httpShouldHandleCookies = false
        request.cachePolicy = .reloadIgnoringLocalCacheData
        let downloadedURL: URL
        let response: URLResponse
        do {
            (downloadedURL, response) = try await session.download(for: request)
        } catch {
            try Task.checkCancellation()
            throw HalideAPIError.transport(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else {
            try? FileManager.default.removeItem(at: downloadedURL)
            throw HalideAPIError.transport("Invalid HTTP response.")
        }
        let targetURL = FileManager.default.temporaryDirectory
            .appendingPathComponent("halideark-img-\(UUID().uuidString).img")
        do {
            if FileManager.default.fileExists(atPath: targetURL.path) {
                try FileManager.default.removeItem(at: targetURL)
            }
            try FileManager.default.moveItem(at: downloadedURL, to: targetURL)
        } catch {
            try? FileManager.default.removeItem(at: downloadedURL)
            throw HalideAPIError.transport(error.localizedDescription)
        }
        return (targetURL, http)
    }

    static func validate(_ http: HTTPURLResponse, data: Data) throws {
        guard (200..<300).contains(http.statusCode) else {
            if http.statusCode == 401 {
                throw HalideAPIError.unauthorized
            }
            let apiErr = try? HalideJSON.makeDecoder().decode(APIErrorBody.self, from: data)
            let message = apiErr?.message
                ?? String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines)
                ?? ""
            if http.statusCode == 403 {
                throw HalideAPIError.forbidden(message)
            }
            if http.statusCode == 404 {
                throw HalideAPIError.notFound
            }
            throw HalideAPIError.serverError(http.statusCode, message)
        }
    }

    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        do {
            return try HalideJSON.makeDecoder().decode(T.self, from: data)
        } catch {
            throw HalideAPIError.decoding(error.localizedDescription)
        }
    }
}
