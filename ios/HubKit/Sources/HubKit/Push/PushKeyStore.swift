import Foundation
import Security

/// The device entry the app made for one person on one hub (docs/PUSH.md, "Devices"): the random device id, the seal
/// key its pushes are sealed with, and, once the hub registered it, the device's own secret.
///
/// A watch makes its entry the same way and hands it to the phone, which registers it with its session and hands the
/// secret back: the entry is `Codable` for that transfer (snake_case keys, `seal_key` as standard base64). Decoding
/// refuses a malformed device id or a seal key that is not 32 bytes. `description` never prints the key or the secret.
public struct PushDeviceEntry: Sendable, Hashable, Codable, CustomStringConvertible {
    /// `^[A-Za-z0-9_-]{16,64}$`, random per hub: the `r` of its pushes.
    public let deviceID: String
    /// The hub.
    public let origin: HubOrigin
    /// The person on that hub.
    public let personID: String
    public let platform: PushPlatform
    /// 32 random bytes: the ChaCha20-Poly1305 key of the device's sealed payloads.
    public let sealKey: Data
    /// The device's secret from its registration (`DeviceRegistered.secret`); nil until then.
    public var secret: String?

    enum CodingKeys: String, CodingKey {
        case origin, platform, secret
        case deviceID = "device_id"
        case personID = "person_id"
        case sealKey = "seal_key"
    }

    /// An entry of known values; refuses a malformed device id or a seal key that is not 32 bytes.
    public init?(deviceID: String, origin: HubOrigin, personID: String, platform: PushPlatform, sealKey: Data,
                 secret: String? = nil) {
        guard Self.isDeviceID(deviceID), sealKey.count == 32, !personID.isEmpty else { return nil }
        self.deviceID = deviceID
        self.origin = origin
        self.personID = personID
        self.platform = platform
        self.sealKey = sealKey
        self.secret = secret
    }

    /// A new entry: a random device id (24 base64url characters) and a random seal key.
    public static func make(origin: HubOrigin, personID: String, platform: PushPlatform) -> PushDeviceEntry {
        let id = WebAuthnWire.base64URL(randomBytes(18))
        // The id and the key are well-formed by construction; only an empty person id fails.
        precondition(!personID.isEmpty, "a device entry needs a person")
        return PushDeviceEntry(deviceID: id, origin: origin, personID: personID, platform: platform,
                               sealKey: randomBytes(32))!
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let id = try c.decode(String.self, forKey: .deviceID)
        let key = try c.decode(Data.self, forKey: .sealKey)
        guard let entry = PushDeviceEntry(deviceID: id, origin: try c.decode(HubOrigin.self, forKey: .origin),
                                          personID: try c.decode(String.self, forKey: .personID),
                                          platform: try c.decode(PushPlatform.self, forKey: .platform), sealKey: key,
                                          secret: try c.decodeIfPresent(String.self, forKey: .secret))
        else {
            throw DecodingError.dataCorrupted(.init(codingPath: c.codingPath,
                                                    debugDescription: "a malformed device id or seal key"))
        }
        self = entry
    }

    /// True for a device id the hub takes: `^[A-Za-z0-9_-]{16,64}$`.
    public static func isDeviceID(_ s: String) -> Bool {
        (16...64).contains(s.utf8.count) && s.utf8.allSatisfy(LinkASCII.isBase64URL)
    }

    /// The hub registered the device: the entry holds its secret.
    public var isRegistered: Bool { secret != nil }

    /// Never prints the key or the secret.
    public var description: String {
        "PushDeviceEntry(\(deviceID), \(origin), \(personID), \(platform.rawValue), secret: \(secret == nil ? "none" : "<redacted>"))"
    }

    static func randomBytes(_ n: Int) -> Data {
        var bytes = [UInt8](repeating: 0, count: n)
        let status = SecRandomCopyBytes(kSecRandomDefault, n, &bytes)
        precondition(status == errSecSuccess, "SecRandomCopyBytes failed: \(status)")
        return Data(bytes)
    }
}

/// Where the app keeps its device entries: one per (hub origin, person, platform), found again by its device id when a
/// push arrives (the PushKit handler and the Notification Service Extension). Failures are `KeychainError`.
public protocol PushKeyStore: Sendable {
    /// The entry of a device id (a push's `r`), if any.
    func entry(deviceID: String) throws -> PushDeviceEntry?
    /// Every entry of one person on one hub: the phone's, and a watch's the phone keeps.
    func entries(origin: HubOrigin, personID: String) throws -> [PushDeviceEntry]
    /// Every entry of every hub.
    func allEntries() throws -> [PushDeviceEntry]
    /// Saves an entry, replacing the one of the same device id.
    func save(_ entry: PushDeviceEntry) throws
    /// Deletes an entry; no error when there is none.
    func delete(deviceID: String) throws
}

extension PushKeyStore {
    /// The entry of one platform for one person on one hub.
    public func entry(origin: HubOrigin, personID: String, platform: PushPlatform) throws -> PushDeviceEntry? {
        try entries(origin: origin, personID: personID).first { $0.platform == platform }
    }

    /// The entry of one platform for one person on one hub: the kept one, else a new one, saved.
    public func makeEntry(origin: HubOrigin, personID: String, platform: PushPlatform) throws -> PushDeviceEntry {
        if let kept = try entry(origin: origin, personID: personID, platform: platform) { return kept }
        let entry = PushDeviceEntry.make(origin: origin, personID: personID, platform: platform)
        try save(entry)
        return entry
    }

    /// Deletes every entry of one hub (signing out of it), whoever it was for.
    public func deleteEntries(origin: HubOrigin) throws {
        for e in try allEntries() where e.origin == origin { try delete(deviceID: e.deviceID) }
    }
}

/// The device entries in the Keychain, readable in the background after the first unlock, so a push opens while the
/// phone is locked.
///
/// One generic-password item per entry:
///
/// | Attribute | Value |
/// |---|---|
/// | `kSecAttrService` | `service` (`com.devxpro.familyhub.push` unless the app picks another) |
/// | `kSecAttrAccount` | the device id |
/// | `kSecAttrGeneric` | the entry's record, JSON, not secret: `v` (1), `device_id`, `origin`, `person_id`, `platform` |
/// | `kSecValueData` | the whole entry as JSON (`PushDeviceEntry`'s coding): the seal key and the secret |
/// | `kSecAttrAccessible` | `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly` |
/// | `kSecAttrSynchronizable` | `false`: never iCloud, never a backup to another device |
/// | `kSecAttrAccessGroup` | `accessGroup` when set: the app passes the group it shares with its extension |
/// | `kSecUseDataProtectionKeychain` | `true`, on macOS too |
///
/// Reads by device id fetch the one item; the lists read attributes only, then the secrets of the items that match.
public struct KeychainPushKeyStore: PushKeyStore {
    /// The service of the items unless the app picks another.
    public static let defaultService = "com.devxpro.familyhub.push"

    public let service: String
    /// The items' `kSecAttrAccessGroup`, or nil for the app's default group.
    public let accessGroup: String?
    /// False only in the tests on a Mac, whose test runner has no Keychain entitlement: the login keychain then.
    let usesDataProtectionKeychain: Bool

    /// - Parameters:
    ///   - service: the items' service; tests use a name of their own and delete their items.
    ///   - accessGroup: a Keychain access group shared with the app's extensions (`<team>.com.devxpro.familyhub.shared`),
    ///     or nil for the app's default one.
    public init(service: String = defaultService, accessGroup: String? = nil) {
        self.init(service: service, accessGroup: accessGroup, usesDataProtectionKeychain: true)
    }

    init(service: String, accessGroup: String?, usesDataProtectionKeychain: Bool) {
        self.service = service
        self.accessGroup = accessGroup
        self.usesDataProtectionKeychain = usesDataProtectionKeychain
    }

    // MARK: PushKeyStore

    public func entry(deviceID: String) throws -> PushDeviceEntry? {
        guard PushDeviceEntry.isDeviceID(deviceID) else { return nil }
        var q = itemQuery(deviceID)
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        q[kSecReturnData as String] = true
        var out: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &out)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
        // An item this version cannot read, or one filed under another id, is no entry.
        guard let data = out as? Data, let e = try? JSONDecoder().decode(PushDeviceEntry.self, from: data),
              e.deviceID == deviceID
        else { return nil }
        return e
    }

    public func entries(origin: HubOrigin, personID: String) throws -> [PushDeviceEntry] {
        try records().filter { $0.origin == origin.string && $0.personID == personID }
            .compactMap { try entry(deviceID: $0.deviceID) }
    }

    public func allEntries() throws -> [PushDeviceEntry] {
        try records().compactMap { try entry(deviceID: $0.deviceID) }
    }

    public func save(_ entry: PushDeviceEntry) throws {
        let q = itemQuery(entry.deviceID)
        let attrs = try attributes(of: entry)
        var status = SecItemUpdate(q as CFDictionary, attrs as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(q.merging(attrs) { _, new in new } as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
    }

    public func delete(deviceID: String) throws {
        let status = SecItemDelete(itemQuery(deviceID) as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw KeychainError(status: status) }
    }

    // MARK: Queries

    /// Every item of the service.
    func baseQuery() -> [String: Any] {
        var q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrSynchronizable as String: kCFBooleanFalse as Any,
        ]
        if usesDataProtectionKeychain { q[kSecUseDataProtectionKeychain as String] = true }
        if let accessGroup { q[kSecAttrAccessGroup as String] = accessGroup }
        return q
    }

    /// The item of one device id.
    func itemQuery(_ deviceID: String) -> [String: Any] {
        var q = baseQuery()
        q[kSecAttrAccount as String] = deviceID
        return q
    }

    /// What an entry's item holds besides its query: the table above.
    func attributes(of entry: PushDeviceEntry) throws -> [String: Any] {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        return [
            kSecAttrGeneric as String: try encoder.encode(Record(entry)),
            kSecValueData as String: try encoder.encode(entry),
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
    }

    /// The records of every item (attributes only); items that do not read as one are skipped.
    func records() throws -> [Record] {
        var q = baseQuery()
        q[kSecMatchLimit as String] = kSecMatchLimitAll
        q[kSecReturnAttributes as String] = true
        var out: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &out)
        if status == errSecItemNotFound { return [] }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
        return (out as? [[String: Any]] ?? []).compactMap(Self.record(from:))
    }

    /// The record of an item's attributes, when its account is the record's device id.
    static func record(from attributes: [String: Any]) -> Record? {
        guard let account = attributes[kSecAttrAccount as String] as? String,
              let data = attributes[kSecAttrGeneric as String] as? Data,
              let r = try? JSONDecoder().decode(Record.self, from: data), r.version == 1, r.deviceID == account
        else { return nil }
        return r
    }

    /// The non-secret part of an entry, in `kSecAttrGeneric`.
    struct Record: Codable, Equatable {
        var version: Int
        var deviceID: String
        var origin: String
        var personID: String
        var platform: String

        enum CodingKeys: String, CodingKey {
            case version = "v"
            case deviceID = "device_id"
            case origin
            case personID = "person_id"
            case platform
        }

        init(_ e: PushDeviceEntry) {
            version = 1
            deviceID = e.deviceID
            origin = e.origin.string
            personID = e.personID
            platform = e.platform.rawValue
        }
    }
}

/// Device entries in memory: for previews, tests and the fake hub.
public final class InMemoryPushKeyStore: PushKeyStore, @unchecked Sendable {
    private let lock = NSLock()
    private var items: [String: PushDeviceEntry] = [:]

    public init(_ entries: [PushDeviceEntry] = []) {
        for e in entries { items[e.deviceID] = e }
    }

    public func entry(deviceID: String) throws -> PushDeviceEntry? { lock.withLock { items[deviceID] } }

    public func entries(origin: HubOrigin, personID: String) throws -> [PushDeviceEntry] {
        lock.withLock { items.values.filter { $0.origin == origin && $0.personID == personID } }
            .sorted { $0.deviceID < $1.deviceID }
    }

    public func allEntries() throws -> [PushDeviceEntry] {
        lock.withLock { Array(items.values) }.sorted { $0.deviceID < $1.deviceID }
    }

    public func save(_ entry: PushDeviceEntry) throws { lock.withLock { items[entry.deviceID] = entry } }

    public func delete(deviceID: String) throws { _ = lock.withLock { items.removeValue(forKey: deviceID) } }
}
