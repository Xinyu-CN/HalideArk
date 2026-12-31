import Foundation
import os
import Security

public enum KeychainError: LocalizedError, Sendable, Equatable {
    case encodingFailed
    case unhandledStatus(OSStatus)

    public var errorDescription: String? {
        switch self {
        case .encodingFailed:
            return "Failed to encode credentials for Keychain storage."
        case .unhandledStatus(let status):
            return "Keychain operation failed with status \(status)."
        }
    }
}

public final class KeychainStore: KeychainStoreProtocol, Sendable {
    private static let logger = Logger(subsystem: "com.halideark.app", category: "KeychainStore")
    public let service: String
    public let account: String

    public init(
        service: String = "com.halideark.app.credentials",
        account: String = "admin_session"
    ) {
        self.service = service
        self.account = account
    }

    public func save(_ creds: StoredCredentials) throws {
        let data: Data
        do {
            data = try HalideJSON.makeEncoder().encode(creds)
        } catch {
            throw KeychainError.encodingFailed
        }

        let addQuery: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: account,
            kSecValueData: data,
            kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        ]

        let addStatus = SecItemAdd(addQuery as CFDictionary, nil)
        if addStatus == errSecSuccess {
            return
        }

        if addStatus == errSecDuplicateItem {
            let matchQuery: [CFString: Any] = [
                kSecClass: kSecClassGenericPassword,
                kSecAttrService: service,
                kSecAttrAccount: account
            ]
            let updateAttributes: [CFString: Any] = [
                kSecValueData: data,
                kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            ]
            let updateStatus = SecItemUpdate(matchQuery as CFDictionary, updateAttributes as CFDictionary)
            guard updateStatus == errSecSuccess else {
                Self.logger.error("Keychain update failed with OSStatus \(updateStatus, privacy: .public)")
                throw KeychainError.unhandledStatus(updateStatus)
            }
            return
        }

        Self.logger.error("Keychain add failed with OSStatus \(addStatus, privacy: .public)")
        throw KeychainError.unhandledStatus(addStatus)
    }

    public func load() -> StoredCredentials? {
        let query: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: account,
            kSecReturnData: kCFBooleanTrue as Any,
            kSecMatchLimit: kSecMatchLimitOne
        ]

        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        guard status == errSecSuccess, let data = item as? Data else {
            if status != errSecItemNotFound {
                Self.logger.error("Keychain load failed with OSStatus \(status, privacy: .public)")
            }
            return nil
        }

        do {
            return try HalideJSON.makeDecoder().decode(StoredCredentials.self, from: data)
        } catch {
            Self.logger.error("Keychain credential decode failed: \(error.localizedDescription, privacy: .public)")
            return nil
        }
    }

    public func clear() {
        let query: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: account
        ]
        let status = SecItemDelete(query as CFDictionary)
        if status != errSecSuccess && status != errSecItemNotFound {
            Self.logger.error("Keychain clear failed with OSStatus \(status, privacy: .public)")
        }
    }
}

public final class InMemoryKeychainStore: KeychainStoreProtocol, @unchecked Sendable {
    private let lock = NSLock()
    private var credentials: StoredCredentials?

    public init(initial: StoredCredentials? = nil) {
        self.credentials = initial
    }

    public func save(_ creds: StoredCredentials) throws {
        lock.lock()
        defer { lock.unlock() }
        credentials = creds
    }

    public func load() -> StoredCredentials? {
        lock.lock()
        defer { lock.unlock() }
        return credentials
    }

    public func clear() {
        lock.lock()
        defer { lock.unlock() }
        credentials = nil
    }
}
