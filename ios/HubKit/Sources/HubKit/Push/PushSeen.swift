import CryptoKit
import Foundation
import Security

/// The notifications a device already handled, so that a duplicate (a replayed relay request, a hub that re-sends after
/// a crash, Apple delivering twice) is never shown, acted on or rung a second time.
///
/// A list holds keys, each until a time; it is small and bounded (`PushSeen.capacity`): an expired key is dropped, and
/// past the capacity the key that expires first goes. Each use keeps a list of its own: the alerts the extension
/// showed, the taps the app acted on, the calls that rang.
public protocol PushSeenStore: Sendable {
    /// Marks `key` as seen until `until`. True when it was not seen yet (or its mark had expired at `now`); false for a
    /// duplicate. A store that cannot read or write its list answers true: a duplicate is better than a lost
    /// notification.
    func markFirst(_ key: String, until: Date, now: Date) -> Bool
}

/// The keys and the list's rules.
public enum PushSeen {
    /// The most keys a list keeps.
    public static let capacity = 256
    /// How long an alert's id is remembered: by the extension (not shown twice) and by the tap (not acted on twice).
    public static let alertWindow: TimeInterval = 24 * 60 * 60
    /// How long after its `exp` a call's id is remembered: a call that rang (or ended) is never rung again.
    public static let callGrace: TimeInterval = 15 * 60

    /// The key of a notification: its hub and its id, hashed, so the list names neither; a hub cannot mark another
    /// hub's ids.
    public static func key(origin: HubOrigin, id: String) -> String {
        SHA256.hash(data: Data("\(origin.string)|\(id)".utf8)).prefix(16).map { String(format: "%02x", $0) }.joined()
    }

    /// Marks `key` in `list` (keys and their expiry, Unix seconds): see `PushSeenStore.markFirst`.
    static func mark(_ list: inout [String: Int64], key: String, until: Date, now: Date,
                     capacity: Int = capacity) -> Bool {
        let nowSeconds = Int64(now.timeIntervalSince1970.rounded(.down))
        list = list.filter { $0.value > nowSeconds }
        let first = list[key] == nil
        list[key] = max(list[key] ?? 0, Int64(until.timeIntervalSince1970.rounded(.up)))
        while list.count > capacity, let oldest = list.min(by: { ($0.value, $0.key) < ($1.value, $1.key) }) {
            list[oldest.key] = nil
        }
        return first
    }
}

extension OpenedPush {
    /// This push's key in a `PushSeenStore`.
    public var seenKey: String { PushSeen.key(origin: origin, id: payload.id) }
}

/// A list in the Keychain, readable in the background after the first unlock (the extension's and the PushKit
/// handler's), in the group the app shares with its extension: one generic-password item per list, service
/// `com.devxpro.familyhub.push.seen`, account the list's name, the data the keys as JSON. Never synchronized.
public final class KeychainPushSeenStore: PushSeenStore, @unchecked Sendable {
    public static let service = "com.devxpro.familyhub.push.seen"

    public let list: String
    public let accessGroup: String?
    let service: String
    let usesDataProtectionKeychain: Bool
    private let lock = NSLock()

    /// - Parameters:
    ///   - list: the list's name (`alerts`, `taps`, `calls`).
    ///   - accessGroup: the Keychain group shared with the extension, or nil for the app's default one.
    public convenience init(list: String, accessGroup: String?) {
        self.init(list: list, accessGroup: accessGroup, service: Self.service, usesDataProtectionKeychain: true)
    }

    init(list: String, accessGroup: String?, service: String, usesDataProtectionKeychain: Bool) {
        self.list = list
        self.accessGroup = accessGroup
        self.service = service
        self.usesDataProtectionKeychain = usesDataProtectionKeychain
    }

    public func markFirst(_ key: String, until: Date, now: Date) -> Bool {
        lock.withLock {
            guard var keys = read() else { return true }
            let first = PushSeen.mark(&keys, key: key, until: until, now: now)
            write(keys)
            return first
        }
    }

    func query() -> [String: Any] {
        var q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: list,
            kSecAttrSynchronizable as String: kCFBooleanFalse as Any,
        ]
        if usesDataProtectionKeychain { q[kSecUseDataProtectionKeychain as String] = true }
        if let accessGroup { q[kSecAttrAccessGroup as String] = accessGroup }
        return q
    }

    /// The list; empty when there is none or it does not read; nil when the Keychain fails (locked since boot).
    private func read() -> [String: Int64]? {
        var q = query()
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        q[kSecReturnData as String] = true
        var out: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &out)
        if status == errSecItemNotFound { return [:] }
        guard status == errSecSuccess else { return nil }
        return (out as? Data).flatMap { try? JSONDecoder().decode([String: Int64].self, from: $0) } ?? [:]
    }

    private func write(_ keys: [String: Int64]) {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        guard let data = try? encoder.encode(keys) else { return }
        let attrs: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
        let q = query()
        if SecItemUpdate(q as CFDictionary, attrs as CFDictionary) == errSecItemNotFound {
            _ = SecItemAdd(q.merging(attrs) { _, new in new } as CFDictionary, nil)
        }
    }

    /// Deletes the list (tests).
    func delete() {
        _ = SecItemDelete(query() as CFDictionary)
    }
}

/// A list in memory: for tests, previews and fake hubs.
public final class InMemoryPushSeenStore: PushSeenStore, @unchecked Sendable {
    private let lock = NSLock()
    private var keys: [String: Int64] = [:]

    public init() {}

    public func markFirst(_ key: String, until: Date, now: Date) -> Bool {
        lock.withLock { PushSeen.mark(&keys, key: key, until: until, now: now) }
    }
}
