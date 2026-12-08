import Foundation
import Security

/// The app authenticator's keys in the iCloud Keychain, so a key follows the person's Apple ID to their other devices.
///
/// One generic-password item per key:
///
/// | Attribute | Value |
/// |---|---|
/// | `kSecAttrService` | `service` (`com.devxpro.familyhub.app-authenticator` unless the app picks another) |
/// | `kSecAttrAccount` | the credential id in base64url |
/// | `kSecAttrLabel` | `Hub sign-in key (<rp id>)` |
/// | `kSecAttrGeneric` | the key's record, JSON, not secret: `v` (1), `credential_id`, `rp_id`, `origin`, `user_handle` (base64url), `user_name`, `user_display_name`, `created_at` (seconds since 1970), `pending` |
/// | `kSecValueData` | the P-256 private key's raw scalar, 32 bytes: the only secret |
/// | `kSecAttrSynchronizable` | `true`: iCloud Keychain |
/// | `kSecAttrAccessible` | `kSecAttrAccessibleWhenUnlocked`: unreadable while the phone is locked (a `…ThisDeviceOnly` class would not sync) |
/// | `kSecUseDataProtectionKeychain` | `true`, on macOS too |
///
/// The private key is a software key (a Secure Enclave key cannot sync); the Face ID gate before each signature is
/// `AppAuthenticator`'s. Every query matches either synchronizable state, so a key is found wherever it came from.
/// Reads ask for attributes only, except the one item whose secret is wanted.
public struct KeychainAppKeyStore: AppKeyStore {
    /// The service of the items unless the app picks another. Fixed for the life of the app: keys kept under another
    /// service are not found.
    public static let defaultService = "com.devxpro.familyhub.app-authenticator"

    /// The items' `kSecAttrService`.
    public let service: String
    /// The items' `kSecAttrAccessGroup`, or nil for the app's default group.
    public let accessGroup: String?
    /// False only in the tests on a Mac, whose test runner has no Keychain entitlement: the login keychain then.
    let isSynchronizable: Bool

    /// - Parameters:
    ///   - service: the items' service; tests use a name of their own and delete their items.
    ///   - accessGroup: a Keychain access group of the app, or nil for its default one.
    public init(service: String = defaultService, accessGroup: String? = nil) {
        self.init(service: service, accessGroup: accessGroup, isSynchronizable: true)
    }

    init(service: String, accessGroup: String?, isSynchronizable: Bool) {
        self.service = service
        self.accessGroup = accessGroup
        self.isSynchronizable = isSynchronizable
    }

    public func keys(rpID: String) throws(PasskeyError) -> [AppKey] {
        try allKeys().filter { $0.rpID == rpID }
    }

    public func allKeys() throws(PasskeyError) -> [AppKey] {
        var query = baseQuery()
        query[kSecMatchLimit as String] = kSecMatchLimitAll
        query[kSecReturnAttributes as String] = true
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return [] }
        guard status == errSecSuccess else { throw .keychain(status) }
        // An item that does not read as a key (another version, a damaged record) is skipped, not fatal: one bad item
        // must not lock the person out of every hub.
        return (result as? [[String: Any]] ?? []).compactMap(Self.key(from:))
    }

    public func add(_ key: AppKey, privateKey: Data) throws(PasskeyError) {
        let status = SecItemAdd(addQuery(key, privateKey: privateKey) as CFDictionary, nil)
        guard status == errSecSuccess else { throw .keychain(status) }
    }

    public func update(_ key: AppKey) throws(PasskeyError) {
        let changes: [String: Any] = [
            kSecAttrGeneric as String: Self.record(of: key),
            kSecAttrLabel as String: Self.label(of: key),
        ]
        let status = SecItemUpdate(itemQuery(key.credentialID) as CFDictionary, changes as CFDictionary)
        if status == errSecItemNotFound { throw .unknownKey }
        guard status == errSecSuccess else { throw .keychain(status) }
    }

    public func privateKey(for key: AppKey) throws(PasskeyError) -> Data {
        var query = itemQuery(key.credentialID)
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        query[kSecReturnData as String] = true
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { throw .unknownKey }
        guard status == errSecSuccess else { throw .keychain(status) }
        guard let data = result as? Data else { throw .corruptKey }
        return data
    }

    public func delete(_ key: AppKey) throws(PasskeyError) {
        let status = SecItemDelete(itemQuery(key.credentialID) as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw .keychain(status) }
    }

    // MARK: Queries

    /// Every item of the service, in either synchronizable state.
    func baseQuery() -> [String: Any] {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrSynchronizable as String: kSecAttrSynchronizableAny,
        ]
        if isSynchronizable {
            query[kSecUseDataProtectionKeychain as String] = true
        }
        if let accessGroup {
            query[kSecAttrAccessGroup as String] = accessGroup
        }
        return query
    }

    /// The item of one credential id.
    func itemQuery(_ credentialID: Data) -> [String: Any] {
        var query = baseQuery()
        query[kSecAttrAccount as String] = WebAuthnWire.base64URL(credentialID)
        return query
    }

    /// A new key's item: the attributes in the table above.
    func addQuery(_ key: AppKey, privateKey: Data) -> [String: Any] {
        var query = itemQuery(key.credentialID)
        query[kSecAttrSynchronizable as String] = isSynchronizable
        query[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlocked
        query[kSecAttrLabel as String] = Self.label(of: key)
        query[kSecAttrGeneric as String] = Self.record(of: key)
        query[kSecValueData as String] = privateKey
        return query
    }

    // MARK: The record

    private struct Record: Codable {
        var version: Int
        var credentialID: String
        var rpID: String
        var origin: String
        var userHandle: String
        var userName: String
        var userDisplayName: String
        var createdAt: Double
        var pending: Bool

        enum CodingKeys: String, CodingKey {
            case version = "v"
            case credentialID = "credential_id"
            case rpID = "rp_id"
            case origin
            case userHandle = "user_handle"
            case userName = "user_name"
            case userDisplayName = "user_display_name"
            case createdAt = "created_at"
            case pending
        }
    }

    private static func label(of key: AppKey) -> String {
        "Hub sign-in key (\(key.rpID))"
    }

    static func record(of key: AppKey) -> Data {
        let record = Record(version: 1, credentialID: WebAuthnWire.base64URL(key.credentialID), rpID: key.rpID,
                            origin: key.origin.string, userHandle: WebAuthnWire.base64URL(key.userHandle),
                            userName: key.userName, userDisplayName: key.userDisplayName,
                            createdAt: key.createdAt.timeIntervalSince1970, pending: key.isPending)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        do {
            return try encoder.encode(record)
        } catch {
            preconditionFailure("a key's record always encodes: \(error)")
        }
    }

    /// The key of an item's attributes, or nil when they do not hold one: the account must be the record's credential
    /// id.
    static func key(from attributes: [String: Any]) -> AppKey? {
        guard let account = attributes[kSecAttrAccount as String] as? String,
              let data = attributes[kSecAttrGeneric as String] as? Data,
              let record = try? JSONDecoder().decode(Record.self, from: data),
              record.version == 1, record.credentialID == account,
              let credentialID = WebAuthnWire.decodeBase64URL(record.credentialID), credentialID.count == 32,
              let userHandle = WebAuthnWire.decodeBase64URL(record.userHandle), !userHandle.isEmpty,
              let origin = HubOrigin(record.origin)
        else { return nil }
        return AppKey(credentialID: credentialID, rpID: record.rpID, origin: origin, userHandle: userHandle,
                      userName: record.userName, userDisplayName: record.userDisplayName,
                      createdAt: Date(timeIntervalSince1970: record.createdAt), isPending: record.pending)
    }
}
