import Foundation
import Security

/// A session the app keeps for one person on one hub: the token and what the hub said about it. The whole record is
/// the Keychain item's secret; it is never logged (`description` leaves the token out).
public struct StoredSession: Sendable, Hashable, Codable, CustomStringConvertible {
    /// The hub's origin.
    public var origin: HubOrigin
    /// The person the session belongs to.
    public var personID: String
    /// The public session id (`ses_…`), to recognise "this device" in the sessions list.
    public var sessionID: String
    /// The 43-character token. Never log it.
    public var token: String
    /// The session's absolute end.
    public var expiresAt: Date

    enum CodingKeys: String, CodingKey {
        case origin, token
        case personID = "person_id"
        case sessionID = "session_id"
        case expiresAt = "expires_at"
    }

    public init(origin: HubOrigin, personID: String, sessionID: String, token: String, expiresAt: Date) {
        self.origin = origin
        self.personID = personID
        self.sessionID = sessionID
        self.token = token
        self.expiresAt = expiresAt
    }

    /// Never prints the token.
    public var description: String {
        "StoredSession(\(origin), \(personID), \(sessionID), expires \(HubJSON.formatTime(expiresAt)))"
    }
}

/// Where the app's session tokens live. One per (hub origin, person id).
public protocol SessionStore: Sendable {
    /// The session for this person on this hub, if any.
    func session(origin: HubOrigin, personID: String) throws -> StoredSession?
    /// Saves (or replaces) a session.
    func save(_ session: StoredSession) throws
    /// Deletes the session for this person on this hub; no error when there is none.
    func delete(origin: HubOrigin, personID: String) throws
}

/// A Keychain failure.
public struct KeychainError: Error, Sendable, Hashable, CustomStringConvertible {
    /// The `OSStatus`.
    public let status: Int32
    public init(status: Int32) { self.status = status }
    public var description: String { "KeychainError(\(status))" }
}

/// The few Keychain calls `KeychainSessionStore` makes, so that tests can look at the exact queries.
public protocol KeychainBackend: Sendable {
    func add(_ attributes: [String: Any]) -> OSStatus
    func update(_ query: [String: Any], _ attributes: [String: Any]) -> OSStatus
    func copyData(_ query: [String: Any]) -> (OSStatus, Data?)
    func delete(_ query: [String: Any]) -> OSStatus
}

/// The system Keychain (`SecItem*`).
public struct SystemKeychain: KeychainBackend {
    public init() {}

    public func add(_ attributes: [String: Any]) -> OSStatus {
        SecItemAdd(attributes as CFDictionary, nil)
    }

    public func update(_ query: [String: Any], _ attributes: [String: Any]) -> OSStatus {
        SecItemUpdate(query as CFDictionary, attributes as CFDictionary)
    }

    public func copyData(_ query: [String: Any]) -> (OSStatus, Data?) {
        var out: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &out)
        return (status, out as? Data)
    }

    public func delete(_ query: [String: Any]) -> OSStatus {
        SecItemDelete(query as CFDictionary)
    }
}

/// The session tokens in the Keychain: a generic password per (hub origin, person id), service
/// `<service>`, account `<origin> <person id>`, **this device only** and readable only while the phone is unlocked
/// (`kSecAttrAccessibleWhenUnlockedThisDeviceOnly`, never synchronizable, so neither iCloud nor a backup carries it to
/// another device), in the data protection keychain (`kSecUseDataProtectionKeychain`). The secret is the
/// `StoredSession` as JSON.
public struct KeychainSessionStore: SessionStore {
    /// The default service name.
    public static let defaultService = "com.devxpro.familyhub.session"

    public let service: String
    let keychain: any KeychainBackend
    /// False only in the tests on a Mac, whose test runner has no Keychain entitlement: the login keychain then.
    let usesDataProtectionKeychain: Bool

    /// - Parameters:
    ///   - service: the Keychain service; tests use their own and delete their items.
    ///   - keychain: the Keychain calls; the system's by default.
    public init(service: String = KeychainSessionStore.defaultService, keychain: any KeychainBackend = SystemKeychain()) {
        self.init(service: service, keychain: keychain, usesDataProtectionKeychain: true)
    }

    init(service: String, keychain: any KeychainBackend, usesDataProtectionKeychain: Bool) {
        self.service = service
        self.keychain = keychain
        self.usesDataProtectionKeychain = usesDataProtectionKeychain
    }

    /// The item's account attribute.
    static func account(origin: HubOrigin, personID: String) -> String { "\(origin.string) \(personID)" }

    func baseQuery(origin: HubOrigin, personID: String) -> [String: Any] {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: Self.account(origin: origin, personID: personID),
            kSecAttrSynchronizable as String: kCFBooleanFalse as Any,
        ]
        if usesDataProtectionKeychain {
            query[kSecUseDataProtectionKeychain as String] = true
        }
        return query
    }

    public func session(origin: HubOrigin, personID: String) throws -> StoredSession? {
        var q = baseQuery(origin: origin, personID: personID)
        q[kSecReturnData as String] = kCFBooleanTrue
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        let (status, data) = keychain.copyData(q)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data else { throw KeychainError(status: status) }
        guard let s = try? HubJSON.decoder().decode(StoredSession.self, from: data),
              s.origin == origin, s.personID == personID, SessionToken.isWellFormed(s.token)
        else {
            // An item this version cannot read is useless: remove it, so the person signs in again.
            _ = keychain.delete(baseQuery(origin: origin, personID: personID))
            return nil
        }
        return s
    }

    public func save(_ session: StoredSession) throws {
        let data = try HubJSON.encoder().encode(session)
        let q = baseQuery(origin: session.origin, personID: session.personID)
        let attrs: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        ]
        var status = keychain.update(q, attrs)
        if status == errSecItemNotFound {
            status = keychain.add(q.merging(attrs) { _, new in new })
        }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
    }

    public func delete(origin: HubOrigin, personID: String) throws {
        let status = keychain.delete(baseQuery(origin: origin, personID: personID))
        guard status == errSecSuccess || status == errSecItemNotFound else { throw KeychainError(status: status) }
    }
}

/// Sessions in memory: for previews, tests and `FakeHub`.
public final class InMemorySessionStore: SessionStore, @unchecked Sendable {
    private let lock = NSLock()
    private var items: [String: StoredSession] = [:]

    public init(_ sessions: [StoredSession] = []) {
        for s in sessions { items[KeychainSessionStore.account(origin: s.origin, personID: s.personID)] = s }
    }

    public func session(origin: HubOrigin, personID: String) throws -> StoredSession? {
        lock.withLock { items[KeychainSessionStore.account(origin: origin, personID: personID)] }
    }

    public func save(_ session: StoredSession) throws {
        lock.withLock { items[KeychainSessionStore.account(origin: session.origin, personID: session.personID)] = session }
    }

    public func delete(origin: HubOrigin, personID: String) throws {
        _ = lock.withLock { items.removeValue(forKey: KeychainSessionStore.account(origin: origin, personID: personID)) }
    }

    /// Every session held, for tests.
    public var all: [StoredSession] { lock.withLock { Array(items.values) } }
}
