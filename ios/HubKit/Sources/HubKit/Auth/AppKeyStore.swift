import Foundation
import Security
import Synchronization

/// A key of the app authenticator without its secret: what the app keeps next to the private key.
public struct AppKey: Hashable, Sendable, Identifiable {
    /// `SHA-256(0x04 || X || Y)` of the public key, 32 bytes: the credential id the hub knows.
    public let credentialID: Data
    /// The RP ID the key signs for (discovery's `gatekeeper.rp_id`).
    public let rpID: String
    /// The origin the key signs for (discovery's `gatekeeper.public_url`).
    public let origin: HubOrigin
    /// The person's user handle: `user.id` of the registration options (the bytes of the person id).
    public let userHandle: Data
    /// `user.name` of the registration options, to name the person when several can sign in.
    public let userName: String
    /// `user.displayName` of the registration options.
    public let userDisplayName: String
    /// When the key was made.
    public let createdAt: Date
    /// True from the registration until `AppAuthenticator.commit`: the hub may not know the key yet.
    public var isPending: Bool

    public var id: Data { credentialID }

    public init(credentialID: Data, rpID: String, origin: HubOrigin, userHandle: Data, userName: String,
                userDisplayName: String, createdAt: Date, isPending: Bool) {
        self.credentialID = credentialID
        self.rpID = rpID
        self.origin = origin
        self.userHandle = userHandle
        self.userName = userName
        self.userDisplayName = userDisplayName
        self.createdAt = createdAt
        self.isPending = isPending
    }
}

/// Where the app authenticator keeps its keys. `KeychainAppKeyStore` is the real one (the iCloud Keychain);
/// `InMemoryAppKeyStore` serves tests and previews. A key is addressed by its credential id.
public protocol AppKeyStore: Sendable {
    /// The keys kept for an RP ID, pending ones included, in any order.
    func keys(rpID: String) throws(PasskeyError) -> [AppKey]
    /// Every key kept, for every hub, pending ones included, in any order.
    func allKeys() throws(PasskeyError) -> [AppKey]
    /// Keeps a new key with its private key (the raw P-256 scalar, 32 bytes).
    func add(_ key: AppKey, privateKey: Data) throws(PasskeyError)
    /// Replaces the record of a kept key (the one with the same credential id); `unknownKey` when there is none.
    func update(_ key: AppKey) throws(PasskeyError)
    /// The private key of a kept key; `unknownKey` when there is none.
    func privateKey(for key: AppKey) throws(PasskeyError) -> Data
    /// Deletes a key; deleting one that is gone is not an error.
    func delete(_ key: AppKey) throws(PasskeyError)
}

extension AppKeyStore {
    /// Deletes every key made for an origin (pending ones too) and none of any other origin, even under the same RP
    /// ID: "forget this hub's keys". Keys that are already gone are not an error. Stops at the first failure.
    public func deleteKeys(origin: HubOrigin) throws(PasskeyError) {
        for key in try allKeys() where key.origin == origin {
            try delete(key)
        }
    }
}

/// Keys in memory, for tests and previews. Never for real keys: they vanish with the process.
public final class InMemoryAppKeyStore: AppKeyStore {
    private let entries = Mutex<[Data: (key: AppKey, privateKey: Data)]>([:])

    public init() {}

    public func keys(rpID: String) -> [AppKey] {
        entries.withLock { $0.values.map(\.key).filter { $0.rpID == rpID } }
    }

    public func allKeys() -> [AppKey] {
        entries.withLock { $0.values.map(\.key) }
    }

    public func add(_ key: AppKey, privateKey: Data) throws(PasskeyError) {
        let added = entries.withLock { entries in
            guard entries[key.credentialID] == nil else { return false }
            entries[key.credentialID] = (key, privateKey)
            return true
        }
        guard added else { throw .keychain(errSecDuplicateItem) }
    }

    public func update(_ key: AppKey) throws(PasskeyError) {
        let updated = entries.withLock { entries in
            guard let entry = entries[key.credentialID] else { return false }
            entries[key.credentialID] = (key, entry.privateKey)
            return true
        }
        guard updated else { throw .unknownKey }
    }

    public func privateKey(for key: AppKey) throws(PasskeyError) -> Data {
        guard let privateKey = entries.withLock({ $0[key.credentialID]?.privateKey }) else { throw .unknownKey }
        return privateKey
    }

    public func delete(_ key: AppKey) {
        _ = entries.withLock { $0.removeValue(forKey: key.credentialID) }
    }
}
