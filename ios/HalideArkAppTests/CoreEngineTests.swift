import Foundation
import XCTest
#if canImport(HalideArkCore)
@testable import HalideArkCore
#else
@testable import HalideArkApp
#endif

private final class Locked<Value>: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Value

    init(_ value: Value) { self.value = value }

    func access<Result>(_ body: (inout Value) -> Result) -> Result {
        lock.withLock { body(&value) }
    }
}

private final class StubProtocol: URLProtocol, @unchecked Sendable {
    typealias Handler = @Sendable (StubProtocol) -> Void
    static let handlers = Locked<[String: Handler]>([:])
    private let stopped = Locked(false)

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let handler = Self.handlers.access({ $0[request.url?.host ?? ""] }) else {
            client?.urlProtocol(self, didFailWithError: URLError(.unsupportedURL))
            return
        }
        handler(self)
    }

    override func stopLoading() { stopped.access { $0 = true } }

    var path: String { request.url?.path ?? "" }
    var authorization: String? { request.value(forHTTPHeaderField: "Authorization") }

    func body() throws -> Data {
        if let data = request.httpBody { return data }
        guard let stream = request.httpBodyStream else { return Data() }
        stream.open()
        defer { stream.close() }
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 4096)
        while true {
            let count = stream.read(&buffer, maxLength: buffer.count)
            if count == 0 { return data }
            if count < 0 { throw stream.streamError ?? URLError(.cannotDecodeRawData) }
            data.append(buffer, count: count)
        }
    }

    func respond(_ status: Int, _ text: String = "") {
        guard !stopped.access({ $0 }), let url = request.url,
              let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)
        else { return }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(text.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }
}

private struct MockServer {
    let url: URL
    let store: InMemoryKeychainStore
    let session: URLSession
    let api: HalideArkAPIClient

    init(_ handler: @escaping StubProtocol.Handler) {
        let host = UUID().uuidString.lowercased() + ".invalid"
        url = URL(string: "https://" + host)!
        StubProtocol.handlers.access { $0[host] = handler }
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StubProtocol.self]
        config.httpMaximumConnectionsPerHost = 16
        config.timeoutIntervalForRequest = 10
        session = URLSession(configuration: config)
        store = InMemoryKeychainStore(initial: StoredCredentials(
            serverURL: url.absoluteString, username: "admin", accessToken: "expired", refreshToken: "old-refresh"
        ))
        api = HalideArkAPIClient(keychain: store, session: session)
    }

    func close() {
        session.invalidateAndCancel()
        StubProtocol.handlers.access { $0[url.host!] = nil }
    }
}

private let rotated = """
{"access_token":"new","refresh_token":"rotated","token_type":"Bearer","expires_in":900,
 "user":{"id":"1","username":"admin","last_login_at":"2026-12-27T03:00:00.123456Z"}}
"""
private let assetJSON = """
{"id":"a1","media_type":"VIDEO","original_filename":"test.MOV","original_rel_path":"test.MOV",
 "primary_blake3":"digest","mime_type":"video/quicktime","file_size":10,"width":64,"height":64,
 "thumbhash":"","thumb_ready":true,"preview_ready":true,"upload_source":"iPhone 16 Pro",
 "title":"","description":"","is_public":false,"created_at":"2026-12-27T03:00:00.12Z","updated_at":"2026-12-27T03:00:00Z"}
"""

private extension ThumbnailDiskCache {
    // NSImage stays isolated to the cache actor.
    func hasDecodableImage(_ key: String) async -> Bool {
        await loadImage(key: key) != nil
    }
}

@MainActor
final class CoreEngineTests: XCTestCase {
    private func directory() throws -> URL {
        let url = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: url) }
        return url
    }

    // https://github.com/BLAKE3-team/BLAKE3/blob/master/test_vectors/test_vectors.json
    func testOfficialBLAKE3Vectors() throws {
        let vectors = [
            (0, "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262"),
            (1, "2d3adedff11b61f14c886e35afa036736dcd87a74d27b5c1510225d0f592e213"),
            (1024, "42214739f095a406f3fc83deb889744ac00df831c10daa55189b5d121c855af7"),
            (1025, "d00278ae47eb27b34faecf67b4fe263f82d5412916c1ffd97c8cb7fb814b8444"),
            (2048, "e776b6028c7cd22a4d0ba182a8bf62205d2ef576467e838ed6f2529b85fba24a")
        ]
        let input = Data((0..<(100 * 1024)).map { UInt8($0 % 251) })
        var hasher = BLAKE3Hasher()
        var start = 0
        for (count, expected) in vectors {
            hasher.update(input[start..<count])
            XCTAssertEqual(hasher.finalizeHex(), expected, "Incremental length \(count)")
            XCTAssertEqual(BLAKE3.hash(data: input.prefix(count)), expected)
            start = count
        }

        let url = try directory().appending(path: "vector.bin")
        try input.write(to: url)
        let result = try BLAKE3.hashFile(at: url, chunkSize: 4097)
        XCTAssertEqual(result.size, 102400)
        XCTAssertEqual(result.hex, "bc3e3d41a1146b069abffad3c0d44860cf664390afce4d9661f7902e7943e085")
    }

    func testThumbHash() throws {
        let decoder = ThumbHashDecoder()
        let hash = "1QcSHQRnh493V4dIh4eXh1h4kJUI"
        let rgba = try XCTUnwrap(decoder.decodeRGBA(base64: hash))
        XCTAssertEqual(max(rgba.width, rgba.height), 32)
        XCTAssertEqual(rgba.rgba.count, rgba.width * rgba.height * 4)
        XCTAssertTrue(rgba.rgba.contains { $0 > 0 })
        XCTAssertNotNil(decoder.decodeImage(base64: hash))
        for invalid in ["", "?!", "AA==", "AAAAAAA=", String(hash.prefix(12))] {
            XCTAssertNil(decoder.decodeRGBA(base64: invalid))
            XCTAssertNil(decoder.decodeImage(base64: invalid))
        }
    }

    func testDiskCacheReloadAndLRU() async throws {
        let dir = try directory()
        let image = try Fixtures.photo()
        let budget = Int64(image.count * 2)
        let original = ThumbnailDiskCache(directory: dir, maxBytes: budget)
        await original.store(data: image, key: "first")
        let cache = ThumbnailDiskCache(directory: dir, maxBytes: budget)
        await cache.store(data: image, key: "second")
        let loaded = await cache.hasDecodableImage("first")
        XCTAssertTrue(loaded)
        await cache.store(data: image, key: "third")
        let first = await cache.containsOnDisk(key: "first")
        let second = await cache.hasDecodableImage("second")
        let third = await cache.containsOnDisk(key: "third")
        let bytes = await cache.currentDiskBytes()
        XCTAssertTrue(first)
        XCTAssertFalse(second)
        XCTAssertTrue(third)
        XCTAssertEqual(bytes, budget)
    }

    func testConcurrent401RotatesOnceAndReplaysEveryRequest() async throws {
        struct State {
            var waiting: [StubProtocol] = []
            var rejected = 0
            var refreshes = 0
            var successful = 0
        }
        let state = Locked(State())
        let server = MockServer { stub in
            switch (stub.path, stub.authorization) {
            case ("/api/v1/auth/me", "Bearer expired"):
                // Hold the first wave until every request has actually used the expired token.
                let waiting: [StubProtocol] = state.access {
                    $0.rejected += 1
                    $0.waiting.append(stub)
                    guard $0.waiting.count == 8 else { return [] }
                    let pending = $0.waiting
                    $0.waiting.removeAll()
                    return pending
                }
                for pending in waiting { pending.respond(401) }
            case ("/api/v1/auth/refresh", nil):
                state.access { $0.refreshes += 1 }
                XCTAssertEqual(stub.request.httpMethod, "POST")
                let body = try? HalideJSON.makeDecoder().decode([String: String].self, from: stub.body())
                XCTAssertEqual(body, ["refresh_token": "old-refresh"])
                stub.respond(200, rotated)
            case ("/api/v1/auth/me", "Bearer new"):
                state.access { $0.successful += 1 }
                stub.respond(200, #"{"id":"1","username":"admin"}"#)
            default:
                XCTFail("Unexpected auth request.")
                stub.respond(400)
            }
        }
        defer { server.close() }
        let api = server.api
        let users = await withTaskGroup(of: AdminUser?.self, returning: [AdminUser].self) { group in
            for _ in 0..<8 { group.addTask { await api.restoreSession() } }
            var result: [AdminUser] = []
            for await user in group { if let user { result.append(user) } }
            return result
        }
        XCTAssertEqual(users.map(\.username), Array(repeating: "admin", count: 8))
        XCTAssertEqual(state.access { $0.rejected }, 8)
        XCTAssertEqual(state.access { $0.successful }, 8)
        XCTAssertEqual(server.store.load(), StoredCredentials(
            serverURL: server.url.absoluteString, username: "admin", accessToken: "new", refreshToken: "rotated"
        ))
        let late = try await TokenRefreshActor(keychain: server.store, session: server.session)
            .refreshAccessToken(serverURL: server.url, failedAccessToken: "expired")
        XCTAssertEqual(late, "new")
        XCTAssertEqual(state.access { $0.refreshes }, 1)
    }

    func testRejectedRefreshClearsKeychain() async throws {
        let paths = Locked<[String]>([])
        let server = MockServer { stub in
            paths.access { $0.append(stub.path) }
            stub.respond(401, #"{"error":"expired","message":"Login required."}"#)
        }
        defer { server.close() }
        do {
            _ = try await server.api.fetchTags()
            XCTFail("Expected unauthorized.")
        } catch {
            XCTAssertEqual(error as? HalideAPIError, .unauthorized)
        }
        XCTAssertEqual(paths.access { $0 }, ["/api/v1/tags", "/api/v1/auth/refresh"])
        XCTAssertNil(server.store.load())
    }

    func testServerIsolationAndStatusMapping() async throws {
        let server = MockServer { stub in
            XCTAssertEqual(stub.path, "/api/v1/albums")
            stub.respond(403, #"{"error":"denied","message":"Access denied."}"#)
        }
        defer { server.close() }
        do {
            _ = try await server.api.fetchAlbums()
            XCTFail("Expected forbidden.")
        } catch { XCTAssertEqual(error as? HalideAPIError, .forbidden("Access denied.")) }
        await server.api.configure(serverURL: URL(string: "https://other.invalid")!)
        do {
            _ = try await server.api.fetchAlbums()
            XCTFail("Expected an unconfigured session.")
        } catch { XCTAssertEqual(error as? HalideAPIError, .unauthorized) }
        XCTAssertEqual(server.store.load()?.refreshToken, "old-refresh")
    }

    func testEverySearchFilterAndPublicMediaIsolation() async throws {
        let server = MockServer { stub in
            let query = URLComponents(url: stub.request.url!, resolvingAgainstBaseURL: false)?.queryItems ?? []
            switch stub.path {
            case "/api/v1/assets":
                XCTAssertEqual(stub.authorization, "Bearer expired")
                XCTAssertEqual(Dictionary(uniqueKeysWithValues: query.map { ($0.name, $0.value ?? "") }), [
                    "folder_id": "f1", "include_subfolders": "false", "media_type": "LIVE_PHOTO",
                    "upload_source": "iPhone 16 Pro", "tags": "Film,夜景", "camera_model": "A+B",
                    "lens_model": "24 mm", "focal_min": "18.0", "focal_max": "70.5",
                    "q": "café & light", "is_public": "false", "page": "3", "page_size": "24"
                ])
                XCTAssertTrue(stub.request.url?.absoluteString.contains("A%2BB") == true)
                stub.respond(200, #"{"items":[],"page":3,"page_size":24,"total":0}"#)
            case "/api/v1/public/assets/a1/media", "/api/v1/public/assets/a1/thumb":
                XCTAssertNil(stub.authorization)
                XCTAssertTrue(query.isEmpty)
                XCTAssertFalse(stub.request.httpShouldHandleCookies)
                stub.respond(200, "public")
            case "/api/v1/assets/a1/media":
                XCTAssertEqual(stub.authorization, "Bearer expired")
                XCTAssertEqual(query, [URLQueryItem(name: "variant", value: "original")])
                stub.respond(200, "private")
            default:
                XCTFail("Unexpected media path.")
                stub.respond(404)
            }
        }
        defer { server.close() }
        var filter = AssetSearchFilter()
        filter.folderID = "f1"
        filter.includeSubfolders = false
        filter.mediaType = .livePhoto
        filter.uploadSource = "iPhone 16 Pro"
        filter.tags = ["Film", "夜景"]
        filter.cameraModel = "A+B"
        filter.lensModel = "24 mm"
        filter.focalMin = 18
        filter.focalMax = 70.5
        filter.query = "café & light"
        filter.isPublic = false
        filter.page = 3
        filter.pageSize = 24
        let page = try await server.api.fetchAssets(filter: filter)
        XCTAssertEqual(page.page, 3)
        let thumb = try await server.api.fetchThumbnailData(assetID: "a1", isPublic: true)
        let preview = try await server.api.fetchImageData(assetID: "a1", variant: .preview, isPublic: true)
        let original = try await server.api.fetchImageData(assetID: "a1", variant: .original, isPublic: false)
        XCTAssertEqual(thumb, Data("public".utf8))
        XCTAssertEqual(preview, thumb)
        XCTAssertEqual(original, Data("private".utf8))
    }

    func testLoginRestorationAndLogoutUnderBasePath() async throws {
        let calls = Locked<[String]>([])
        let server = MockServer { stub in
            calls.access { $0.append(stub.path) }
            switch stub.path {
            case "/gallery/api/v1/health":
                XCTAssertNil(stub.authorization)
                stub.respond(200, #"{"status":"ok","database":"ok","version":"1.0.0"}"#)
            case "/gallery/api/v1/auth/login":
                XCTAssertNil(stub.authorization)
                let credentials = try? HalideJSON.makeDecoder().decode([String: String].self, from: stub.body())
                XCTAssertEqual(credentials, ["username": "admin", "password": "example"])
                stub.respond(200, rotated)
            case "/gallery/api/v1/auth/me":
                XCTAssertEqual(stub.authorization, "Bearer new")
                stub.respond(200, #"{"id":"1","username":"admin"}"#)
            case "/gallery/api/v1/auth/logout":
                XCTAssertEqual(stub.authorization, "Bearer new")
                XCTAssertEqual(stub.request.httpMethod, "POST")
                stub.respond(204)
            default:
                XCTFail("Unexpected auth path.")
                stub.respond(404)
            }
        }
        defer { server.close() }
        server.store.clear()
        let base = server.url.appending(path: "gallery", directoryHint: .isDirectory)
        let (health, ms) = try await server.api.checkHealth(serverURL: base)
        XCTAssertEqual(health.database, "ok")
        XCTAssertGreaterThanOrEqual(ms, 0)
        _ = try await server.api.login(serverURL: base, username: "admin", password: "example")
        let restored = HalideArkAPIClient(keychain: server.store, session: server.session)
        let user = await restored.restoreSession()
        XCTAssertEqual(user?.username, "admin")
        let media = await restored.resolveAbsoluteURL(pathOrURL: "/api/v1/media/stream/a1?sig=abc")
        XCTAssertEqual(media?.absoluteString, base.absoluteString + "api/v1/media/stream/a1?sig=abc")
        await restored.logout()
        XCTAssertNil(server.store.load())
        XCTAssertEqual(calls.access { $0.count }, 4)
    }

    func testPrecheckBatchesAndPreservesOrder() async throws {
        let sizes = Locked<[Int]>([])
        let server = MockServer { stub in
            XCTAssertEqual(stub.path, "/api/v1/assets/precheck")
            XCTAssertEqual(stub.request.httpMethod, "POST")
            do {
                let body = try HalideJSON.makeDecoder().decode([String: [PrecheckItemInput]].self, from: stub.body())
                let inputs = try XCTUnwrap(body["items"])
                sizes.access { $0.append(inputs.count) }
                let results = inputs.map { #"{"blake3":"\#($0.blake3)","exists":false}"# }
                stub.respond(200, #"{"results":[\#(results.joined(separator: ","))]}"#)
            } catch {
                XCTFail(error.localizedDescription)
                stub.respond(400)
            }
        }
        defer { server.close() }
        let items = (0..<201).map { PrecheckItemInput(blake3: String(format: "%064x", $0)) }
        let response = try await server.api.precheck(items: items)
        XCTAssertEqual(response.results.map(\.blake3), items.map(\.blake3))
        XCTAssertEqual(sizes.access { $0 }, [100, 100, 1])
    }

    func testResumeSkipsAcknowledgedChunks() async throws {
        let calls = Locked<[String]>([])
        let server = MockServer { stub in
            let path = stub.path.replacingOccurrences(of: "/api/v1/assets/upload-sessions", with: "")
            calls.access { $0.append((stub.request.httpMethod ?? "") + path) }
            switch path {
            case "":
                stub.respond(200, """
                {"session_id":"s","status":"OPEN","chunk_size":4,"total_chunks":3,"uploaded_chunks":[0,1],
                 "expires_at":"2026-12-29T03:00:00.123456789Z"}
                """)
            case "/s/parts/2":
                XCTAssertEqual(stub.request.value(forHTTPHeaderField: "Content-Type"), "application/octet-stream")
                XCTAssertEqual(try? stub.body(), Data([8, 9]))
                stub.respond(200, #"{"session_id":"s","part_number":2,"received_bytes":2,"uploaded_chunks":[0,1,2]}"#)
            case "/s/complete":
                stub.respond(201, assetJSON)
            default:
                XCTFail("Unexpected part or session request.")
                stub.respond(400)
            }
        }
        defer { server.close() }
        let url = try directory().appending(path: "test.MOV")
        let data = Data(0..<10)
        try data.write(to: url)
        let request = UploadSessionInitRequest(
            filename: "test.MOV", relPath: "test.MOV", mimeType: "video/quicktime",
            blake3: BLAKE3.hash(data: data), totalSize: 10, chunkSize: 4
        )
        let progress = Locked<[Int64]>([])
        let result = try await server.api.uploadResumable(fileURL: url, request: request) { sent in
            progress.access { $0.append(sent) }
        }
        XCTAssertEqual(result.id, "a1")
        XCTAssertEqual(calls.access { $0 }, ["POST", "PUT/s/parts/2", "POST/s/complete"])
        XCTAssertEqual(progress.access { $0 }, [8, 10])
    }

    func testMultipartReplayIncludesBothOriginals() async throws {
        let bodies = Locked<[Data]>([])
        let server = MockServer { stub in
            if stub.path == "/api/v1/auth/refresh" {
                stub.respond(200, rotated)
                return
            }
            XCTAssertEqual(stub.path, "/api/v1/assets/upload")
            XCTAssertTrue(stub.request.value(forHTTPHeaderField: "Content-Type")?.hasPrefix("multipart/form-data; boundary=") == true)
            if let body = try? stub.body() { bodies.access { $0.append(body) } }
            if stub.authorization == "Bearer expired" { stub.respond(401) }
            else { stub.respond(201, assetJSON) }
        }
        defer { server.close() }
        let dir = try directory()
        let photo = dir.appending(path: "IMG.HEIC")
        let movie = dir.appending(path: "IMG.MOV")
        let primary = Data(repeating: 0xe3, count: 262_145)
        let motion = Data([0, 255, 1, 245])
        try primary.write(to: photo)
        try motion.write(to: movie)
        let options = UploadBatchOptions(
            flattenCameraDirs: false, uploadSource: "iPhone 16 Pro", policyID: "policy",
            manualEndpointIDs: ["ep1", "ep2"], tags: ["one", "two"], isPublic: true
        )
        _ = try await server.api.uploadMultipart(
            fileURL: photo, filename: "IMG.HEIC", mimeType: "image/heic", motionFileURL: movie,
            motionFilename: "IMG.MOV", relPath: "Trip/IMG.HEIC", options: options, liveContentID: "pair", onProgress: nil
        )
        let attempts = bodies.access { $0 }
        XCTAssertEqual(attempts.count, 2)
        let data = try XCTUnwrap(attempts.first)
        XCTAssertEqual(data, attempts.last)
        XCTAssertNotNil(data.range(of: primary))
        XCTAssertNotNil(data.range(of: motion))
        for (name, value) in [
            "rel_path": "Trip/IMG.HEIC", "upload_source": "iPhone 16 Pro", "flatten_camera_dirs": "false",
            "policy_id": "policy", "endpoint_ids": "ep1,ep2", "live_content_id": "pair", "tags": "one,two", "is_public": "true"
        ] {
            XCTAssertNotNil(data.range(of: Data("name=\"\(name)\"\r\n\r\n\(value)\r\n".utf8)), name)
        }
        XCTAssertNotNil(data.range(of: Data("name=\"motion_file\"; filename=\"IMG.MOV\"".utf8)))
    }

    func testFractionalRFC3339AndSignedURL() async throws {
        let token = try HalideJSON.makeDecoder().decode(AuthTokenResponse.self, from: Data(rotated.utf8))
        let instant = try XCTUnwrap(token.user.lastLoginAt)
        XCTAssertEqual(instant.timeIntervalSince1970.truncatingRemainder(dividingBy: 1), 0.123, accuracy: 0.001)
        let server = MockServer { stub in
            XCTAssertEqual(stub.path, "/api/v1/assets/a1/signed-url")
            XCTAssertEqual(stub.request.url?.query, "component=LIVE_VIDEO&variant=original&download=false")
            stub.respond(200, #"{"url":"/api/v1/media/stream/a1?sig=a%2Bb","expires_at":"2026-12-27T03:25:00Z"}"#)
        }
        defer { server.close() }
        let url = try await server.api.fetchSignedStreamURL(
            assetID: "a1", component: .liveVideo, variant: .original, download: false
        )
        XCTAssertEqual(url.absoluteString, server.url.absoluteString + "/api/v1/media/stream/a1?sig=a%2Bb")
    }

    func testLiveServerDockingIfConfigured() async throws {
        let env = ProcessInfo.processInfo.environment
        guard let value = env["HALIDEARK_LIVE_SERVER_URL"], !value.isEmpty else {
            throw XCTSkip("HALIDEARK_LIVE_SERVER_URL is unset.")
        }
        let base = try XCTUnwrap(URL(string: value))
        let user = try XCTUnwrap(env["HALIDEARK_LIVE_ADMIN_USER"])
        let password = try XCTUnwrap(env["HALIDEARK_LIVE_ADMIN_PASS"])
        let store = InMemoryKeychainStore()
        let session = URLSession(configuration: .ephemeral)
        defer { session.invalidateAndCancel() }
        let api = HalideArkAPIClient(keychain: store, session: session)
        let (health, latency) = try await api.checkHealth(serverURL: base)
        XCTAssertEqual(health.status, "ok")
        XCTAssertGreaterThanOrEqual(latency, 0)
        let auth = try await api.login(serverURL: base, username: user, password: password)
        let restored = await api.restoreSession()
        XCTAssertEqual(restored?.id, auth.user.id)

        let dir = try directory()
        let file = dir.appending(path: "Docking.png")
        let png = try Fixtures.photo()
        try png.write(to: file)
        let digest = try BLAKE3.hashFile(at: file)
        let check = try await api.precheck(items: [
            PrecheckItemInput(blake3: digest.hex, filename: file.lastPathComponent, relPath: "Docking.png", size: digest.size)
        ])
        XCTAssertEqual(check.results.first?.blake3, digest.hex)
        let options = UploadBatchOptions(uploadSource: "iPhone 16 Pro", tags: ["Swift", "Docking"])
        let photo = try await api.uploadMultipart(
            fileURL: file, filename: file.lastPathComponent, mimeType: "image/png", motionFileURL: nil,
            motionFilename: nil, relPath: file.lastPathComponent, options: options, liveContentID: nil, onProgress: nil
        )
        XCTAssertEqual(photo.primaryBlake3, digest.hex)
        XCTAssertEqual(photo.uploadSource, options.uploadSource)
        let detail = try await api.fetchAssetDetail(id: photo.id)
        XCTAssertTrue(Set(options.tags).isSubset(of: Set(detail.tags?.map(\.name) ?? [])))

        let chunk = 1024 * 1024
        let movie = dir.appending(path: "Docking.MOV")
        try Fixtures.writeMovie(to: movie, chunk: chunk)
        let videoHash = try BLAKE3.hashFile(at: movie)
        let request = UploadSessionInitRequest(
            filename: movie.lastPathComponent, relPath: movie.lastPathComponent, mimeType: "video/quicktime",
            blake3: videoHash.hex, totalSize: videoHash.size, chunkSize: chunk,
            uploadSource: options.uploadSource, tags: options.tags
        )
        let initial = try await api.initUploadSession(request)
        XCTAssertEqual(initial.totalChunks, 3)
        let handle = try FileHandle(forReadingFrom: movie)
        defer { try? handle.close() }
        let first = try XCTUnwrap(handle.read(upToCount: initial.chunkSize))
        _ = try await api.uploadSessionPart(sessionID: initial.sessionID, partNumber: 0, data: first)
        session.invalidateAndCancel()

        let resumedSession = URLSession(configuration: .ephemeral)
        defer { resumedSession.invalidateAndCancel() }
        let resumed = HalideArkAPIClient(keychain: store, session: resumedSession)
        let status = try await resumed.getUploadSession(id: initial.sessionID)
        XCTAssertEqual(status.uploadedChunks, [0])
        let video = try await resumed.uploadResumable(fileURL: movie, request: request)
        XCTAssertEqual(video.primaryBlake3, videoHash.hex)
        let signed = try await resumed.fetchSignedStreamURL(
            assetID: video.id, component: .primary, variant: .original, download: false
        )
        var probe = URLRequest(url: signed)
        probe.setValue("bytes=0-1", forHTTPHeaderField: "Range")
        probe.httpShouldHandleCookies = false
        let (bytes, raw) = try await URLSession.shared.data(for: probe)
        let http = try XCTUnwrap(raw as? HTTPURLResponse)
        XCTAssertEqual(http.statusCode, 206)
        XCTAssertEqual(http.value(forHTTPHeaderField: "Accept-Ranges"), "bytes")
        XCTAssertEqual(http.mimeType, "video/quicktime")
        XCTAssertEqual(bytes, first.prefix(2))
        let preview = try await resumed.fetchImageData(assetID: photo.id, variant: .preview, isPublic: false)
        let original = try await resumed.fetchImageData(assetID: photo.id, variant: .original, isPublic: false)
        XCTAssertFalse(preview.isEmpty)
        XCTAssertEqual(original, png)
        await resumed.logout()
    }
}

private enum Fixtures {
    static func photo() throws -> Data {
        try XCTUnwrap(Data(base64Encoded: """
        iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAIAAAAlC+aJAAAACXBIWXMAAAABAAAAAQBPJcTWAAAAYElEQVR4nO3PwQkAIBDAMAUHv9EdwkcQmgnaPTPrZ0cHvGpAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAu4KgAn6L9jYOAAAAAElFTkSuQmCC
        """))
    }

    static func writeMovie(to url: URL, chunk: Int) throws {
        // One 64x64 PNG frame in a QuickTime container, followed by a valid free atom.
        let frame = try XCTUnwrap(Data(base64Encoded: """
        AAAAFGZ0eXBxdCAgAAACAHF0ICAAAAAId2lkZQAAALZtZGF0iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAIAAAAlC+aJAAAA
        CXBIWXMAAAABAAAAAQBPJcTWAAAAYElEQVR4nO3PwQkAIBDAMAUHv9EdwkcQmgnaPTPrZ0cHvGpAa0BrQGtAa0BrQGtAa0Br
        QGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAa0BrQGtAu4KgAn6L9jYOAAAAAElFTkSuQmCCAAACwm1v
        b3YAAABsbXZoZAAAAAAAAAAAAAAAAAAAA+gAAAPoAAEAAAEAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAA
        AAAAAAAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAIAAAItdHJhawAAAFx0a2hkAAAAAwAAAAAAAAAAAAAAAQAA
        AAAAAAPoAAAAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAQAAAAABAAAAAQAAAAAAAJGVk
        dHMAAAAcZWxzdAAAAAAAAAABAAAD6AAAAAAAAQAAAAABpW1kaWEAAAAgbWRoZAAAAAAAAAAAAAAAAAAAQAAAAEAAf/8AAAAA
        AC1oZGxyAAAAAG1obHJ2aWRlAAAAAAAAAAAAAAAADFZpZGVvSGFuZGxlcgAAAVBtaW5mAAAAFHZtaGQAAAABAAAAAAAAAAAA
        AAAsaGRscgAAAABkaGxydXJsIAAAAAAAAAAAAAAAAAtEYXRhSGFuZGxlcgAAACRkaW5mAAAAHGRyZWYAAAAAAAAAAQAAAAx1
        cmwgAAAAAQAAAORzdGJsAAAAgHN0c2QAAAAAAAAAAQAAAHBwbmcgAAAAAAAAAAEAAAAARkZNUAAAAgAAAAIAAEAAQABIAAAA
        SAAAAAAAAAABEUxhdmM2My4yNC4xMDAgcG5nAAAAAAAAAAAAAAAAAAAAGP//AAAACmZpZWwBAAAAABBwYXNwAAAAAQAAAAEA
        AAAYc3R0cwAAAAAAAAABAAAAAQAAQAAAAAAcc3RzYwAAAAAAAAABAAAAAQAAAAEAAAABAAAAFHN0c3oAAAAAAAAArgAAAAEA
        AAAUc3RjbwAAAAAAAAABAAAAJAAAACF1ZHRhAAAAGalzd3IADVXETGF2ZjYzLjE2LjEwMA==
        """, options: .ignoreUnknownCharacters))
        try frame.write(to: url)
        let handle = try FileHandle(forWritingTo: url)
        defer { try? handle.close() }
        try handle.seekToEnd()
        var length = UInt32(2 * chunk).bigEndian
        try withUnsafeBytes(of: &length) { try handle.write(contentsOf: $0) }
        try handle.write(contentsOf: Data("free".utf8))
        try handle.write(contentsOf: Data(UUID().uuidString.utf8))
        try handle.truncate(atOffset: UInt64(frame.count + 2 * chunk))
    }
}
