import Foundation
import Security

// Trust on first use of a module's receivers (docs/CONTRACT.md "Receivers and the envelope", docs/PUSH.md
// "Confirmations" step 4): the first time a receiver id of a module shows up, the person trusts its identity key in a
// step of its own; the key is pinned per (hub, module, receiver id) and a later different key for that id is refused.

/// A receiver the person trusted: its identity key, the name it had, and since when.
public struct ReceiverPin: Sendable, Hashable, Codable, Identifiable {
    public let origin: HubOrigin
    public let module: String
    public let receiver: String
    /// The identity key, base64url of 65 bytes.
    public let identity: String
    public let name: String
    public let pinnedAt: Date

    enum CodingKeys: String, CodingKey {
        case origin, module, receiver, identity, name
        case pinnedAt = "pinned_at"
    }

    public init(origin: HubOrigin, module: String, receiver: String, identity: String, name: String, pinnedAt: Date) {
        self.origin = origin
        self.module = module
        self.receiver = receiver
        self.identity = identity
        self.name = name
        self.pinnedAt = pinnedAt
    }

    public var id: String { ReceiverPin.account(origin: origin, module: module, receiver: receiver) }

    /// What the person compares.
    public var fingerprint: String {
        (try? ConfirmFormat.decodeKey(identity)).map(ConfirmFormat.fingerprint) ?? ""
    }

    /// The Keychain account of a pin: the hub, the module and the receiver id, one per line (none of them can hold a
    /// line break).
    static func account(origin: HubOrigin, module: String, receiver: String) -> String {
        "\(origin.string)\n\(module)\n\(receiver)"
    }
}

/// Where the pins live.
public protocol ReceiverPinStore: Sendable {
    func pin(origin: HubOrigin, module: String, receiver: String) throws -> ReceiverPin?
    /// Every pin of one hub.
    func pins(origin: HubOrigin) throws -> [ReceiverPin]
    /// Adds a pin; throws when one for that receiver exists already (`KeychainError(errSecDuplicateItem)`), so a pin
    /// is never replaced by accident: "Forget" deletes it first.
    func save(_ pin: ReceiverPin) throws
    /// "Forget": the receiver is asked about again. No error when there is none.
    func delete(origin: HubOrigin, module: String, receiver: String) throws
}

extension ReceiverPinStore {
    /// Forgets every pin of one hub (signing out of it, removing it).
    public func deleteAll(origin: HubOrigin) {
        for p in (try? pins(origin: origin)) ?? [] {
            try? delete(origin: p.origin, module: p.module, receiver: p.receiver)
        }
    }
}

/// The pins in the Keychain of this device only: one generic password per pin, service
/// `com.devxpro.familyhub.receiver-pins`, account the hub, module and receiver id, the pin's JSON (public data: a
/// key, a name, a date) as `kSecAttrGeneric`, `WhenUnlockedThisDeviceOnly`.
public struct KeychainReceiverPinStore: ReceiverPinStore {
    public static let defaultService = "com.devxpro.familyhub.receiver-pins"
    public let service: String

    public init(service: String = defaultService) {
        self.service = service
    }

    private var base: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
         kSecUseDataProtectionKeychain as String: true]
    }

    public func pin(origin: HubOrigin, module: String, receiver: String) throws -> ReceiverPin? {
        let account = ReceiverPin.account(origin: origin, module: module, receiver: receiver)
        return try read(account: account).first { $0.id == account }
    }

    public func pins(origin: HubOrigin) throws -> [ReceiverPin] {
        try read(account: nil).filter { $0.origin == origin }
    }

    private func read(account: String?) throws -> [ReceiverPin] {
        var q = base
        if let account { q[kSecAttrAccount as String] = account }
        q[kSecReturnAttributes as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitAll
        var result: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &result)
        if status == errSecItemNotFound { return [] }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
        let decoder = JSONDecoder()
        return (result as? [[String: Any]] ?? []).compactMap { attributes in
            guard let data = attributes[kSecAttrGeneric as String] as? Data,
                  let pin = try? decoder.decode(ReceiverPin.self, from: data),
                  pin.id == attributes[kSecAttrAccount as String] as? String
            else { return nil }
            return pin
        }
    }

    public func save(_ pin: ReceiverPin) throws {
        var q = base
        q[kSecAttrAccount as String] = pin.id
        q[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        q[kSecAttrSynchronizable as String] = false
        q[kSecAttrGeneric as String] = try JSONEncoder().encode(pin)
        let status = SecItemAdd(q as CFDictionary, nil)
        guard status == errSecSuccess else { throw KeychainError(status: status) }
    }

    public func delete(origin: HubOrigin, module: String, receiver: String) throws {
        var q = base
        q[kSecAttrAccount as String] = ReceiverPin.account(origin: origin, module: module, receiver: receiver)
        let status = SecItemDelete(q as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw KeychainError(status: status) }
    }
}

/// Pins in memory: tests and fake hubs.
public final class InMemoryReceiverPinStore: ReceiverPinStore, @unchecked Sendable {
    private let lock = NSLock()
    private var all: [String: ReceiverPin] = [:]

    public init(_ pins: [ReceiverPin] = []) {
        for p in pins { all[p.id] = p }
    }

    public func pin(origin: HubOrigin, module: String, receiver: String) throws -> ReceiverPin? {
        lock.withLock { all[ReceiverPin.account(origin: origin, module: module, receiver: receiver)] }
    }

    public func pins(origin: HubOrigin) throws -> [ReceiverPin] {
        lock.withLock { all.values.filter { $0.origin == origin } }
    }

    public func save(_ pin: ReceiverPin) throws {
        let added = lock.withLock {
            guard all[pin.id] == nil else { return false }
            all[pin.id] = pin
            return true
        }
        guard added else { throw KeychainError(status: errSecDuplicateItem) }
    }

    public func delete(origin: HubOrigin, module: String, receiver: String) throws {
        _ = lock.withLock { all.removeValue(forKey: ReceiverPin.account(origin: origin, module: module, receiver: receiver)) }
    }
}
