import Foundation

public actor TokenRefreshActor {
    private let keychain: any KeychainStoreProtocol
    private let session: URLSession
    private var inFlightRefresh: Task<AuthTokenResponse, Error>?

    public init(keychain: any KeychainStoreProtocol, session: URLSession = .shared) {
        self.keychain = keychain
        self.session = session
    }

    public func refreshAccessToken(serverURL: URL, failedAccessToken: String? = nil) async throws -> String {
        guard let stored = keychain.load(), stored.matches(serverURL) else {
            throw HalideAPIError.unauthorized
        }
        // A late 401 for the previous token can arrive after the shared task has finished.
        if let failedAccessToken, failedAccessToken != stored.accessToken, !stored.accessToken.isEmpty {
            return stored.accessToken
        }
        if let task = inFlightRefresh {
            return try await task.value.accessToken
        }
        guard !stored.refreshToken.isEmpty else {
            keychain.clear()
            throw HalideAPIError.unauthorized
        }

        let task = Task { try await rotate(stored, at: serverURL) }
        inFlightRefresh = task
        defer {
            if inFlightRefresh == task { inFlightRefresh = nil }
        }
        return try await task.value.accessToken
    }

    public func cancelInFlight() {
        inFlightRefresh?.cancel()
        inFlightRefresh = nil
    }

    // Serialize credential mutations with refresh completion, including logout during a request.
    func signIn(_ credentials: StoredCredentials) throws {
        cancelInFlight()
        try keychain.save(credentials)
    }

    func signOut() -> StoredCredentials? {
        cancelInFlight()
        let previous = keychain.load()
        keychain.clear()
        return previous
    }

    private func rotate(_ stored: StoredCredentials, at serverURL: URL) async throws -> AuthTokenResponse {
        let url = try HalideHTTP.url(serverURL, "auth/refresh")
        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try HalideJSON.makeEncoder().encode(["refresh_token": stored.refreshToken])
        let (data, http) = try await HalideHTTP.send(request, using: session)
        try Task.checkCancellation()
        guard keychain.load() == stored else { throw HalideAPIError.unauthorized }
        if http.statusCode == 401 { keychain.clear() }
        try HalideHTTP.validate(http, data: data)
        let response = try HalideHTTP.decode(AuthTokenResponse.self, from: data)
        try keychain.save(StoredCredentials(
            serverURL: stored.serverURL,
            username: response.user.username.isEmpty ? stored.username : response.user.username,
            accessToken: response.accessToken,
            refreshToken: response.refreshToken
        ))
        return response
    }
}

extension StoredCredentials {
    func matches(_ url: URL) -> Bool {
        guard let stored = URL(string: serverURL), let base = HalideHTTP.normalize(stored) else { return false }
        return base == HalideHTTP.normalize(url)
    }
}
