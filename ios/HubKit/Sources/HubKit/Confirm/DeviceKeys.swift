import CryptoKit
import Foundation
import LocalAuthentication
import Security

// The phone's device keys (docs/PUSH.md, "Device keys"): a P-256 signing key and a P-256 key agreement key per hub and
// device entry. On an iPhone they live in the Secure Enclave, made with `privateKeyUsage` + `biometryCurrentSet` and
// `WhenUnlockedThisDeviceOnly`: every use needs Face ID with the faces enrolled when they were made, and enrolling Face
// ID again makes them unusable for good. A simulator has no Secure Enclave: there, and only in a DEBUG build, a
// software provider stands in (`SoftwareDeviceKeyProvider`, compiled only `#if DEBUG`). The app picks the provider in
// one place (`DeviceKeyProviders.platform`), and a record says which kind made it, so a software record is never used
// by the Secure Enclave provider, nor the other way round.

/// Why the device keys could not be made or used.
public enum DeviceKeyError: Error, Sendable, Hashable {
    /// No Secure Enclave, or no Face ID enrolled (or no passcode): this iPhone cannot confirm.
    case unavailable
    /// The person cancelled Face ID.
    case cancelled
    /// Face ID did not match, or another failure of the system's.
    case failed
    /// The keys no longer work: Face ID was enrolled again, or they are not this device's. Make new ones.
    case invalidated
    /// The Keychain refused (an `OSStatus`).
    case keychain(Int32)
}

/// One device entry's keys, as the app keeps them: the private parts only as the Secure Enclave's wrapped blobs (or a
/// DEBUG software key's scalar), the public parts, the proof once Face ID made it.
public struct DeviceKeyRecord: Sendable, Hashable, Codable, CustomStringConvertible {
    /// What made the keys.
    public enum Kind: String, Sendable, Hashable, Codable {
        /// The Secure Enclave: the blobs are its `dataRepresentation`, usable only on this device.
        case secureEnclave = "se"
        /// A DEBUG build's software keys (the simulator, the tests): the blobs are raw scalars.
        case software
    }

    public let deviceID: String
    public let origin: HubOrigin
    public let kind: Kind
    let signBlob: Data
    let agreeBlob: Data
    /// The public keys, 65 bytes each (X9.63).
    public let signPublic: Data
    public let agreePublic: Data
    /// `sign`'s signature over `keysStatement`; nil until Face ID made it.
    public var proof: Data?
    public let createdAt: Date
    /// The system's hash of the enrolled faces when the keys were proven (`LAContext.domainState.biometry`); nil for
    /// software keys. Another hash at an unlock is the one sure sign that the keys are gone for good.
    public var biometry: Data?

    enum CodingKeys: String, CodingKey {
        case origin, kind, proof, biometry
        case deviceID = "device_id"
        case signBlob = "sign_blob"
        case agreeBlob = "agree_blob"
        case signPublic = "sign_pub"
        case agreePublic = "agree_pub"
        case createdAt = "created_at"
    }

    init(deviceID: String, origin: HubOrigin, kind: Kind, signBlob: Data, agreeBlob: Data, signPublic: Data,
         agreePublic: Data, proof: Data? = nil, createdAt: Date) {
        self.deviceID = deviceID
        self.origin = origin
        self.kind = kind
        self.signBlob = signBlob
        self.agreeBlob = agreeBlob
        self.signPublic = signPublic
        self.agreePublic = agreePublic
        self.proof = proof
        self.createdAt = createdAt
    }

    /// What the registration carries under `keys`; nil without a proof.
    public var wire: DeviceKeysWire? {
        guard let proof else { return nil }
        return DeviceKeysWire(sign: ConfirmFormat.encode(signPublic), agree: ConfirmFormat.encode(agreePublic),
                              proof: ConfirmFormat.encode(proof))
    }

    /// The signing key's id (a decision's `device_key`).
    public var signKID: String { ConfirmFormat.kid(signPublic) }
    /// The key agreement key's id (a bundle's `kid`).
    public var agreeKID: String { ConfirmFormat.kid(agreePublic) }
    /// What the person compares: the signing key's fingerprint ("This iPhone: B3DF 6SAX B3X2 OPHT").
    public var signFingerprint: String { ConfirmFormat.fingerprint(signPublic) }
    public var agreeFingerprint: String { ConfirmFormat.fingerprint(agreePublic) }

    /// Face ID was enrolled again since the keys were proven: `current` is a hash, and not the one saved then. Keys
    /// of `biometryCurrentSet` never work again after that. Unknown either way (no hash) is not a change.
    public func facesChanged(_ current: Data?) -> Bool {
        guard let biometry, let current else { return false }
        return biometry != current
    }

    /// Never prints a blob.
    public var description: String {
        "DeviceKeyRecord(\(deviceID), \(origin), \(kind.rawValue), sign \(signKID), agree \(agreeKID), proof: \(proof != nil))"
    }
}

/// The keys after one Face ID: sign and open until this value is dropped. Made only by a provider's `unlock`.
public final class UnlockedDeviceKeys: Sendable {
    public let signPublic: Data
    public let agreePublic: Data
    /// The enrolled faces' hash of this unlock's Face ID (`DeviceKeyRecord.biometry`); nil for software keys.
    public let biometry: Data?
    private let signer: @Sendable (Data) throws -> Data
    private let opener: @Sendable (Data, Data) throws -> Data

    init(signPublic: Data, agreePublic: Data, biometry: Data? = nil, sign: @escaping @Sendable (Data) throws -> Data,
         open: @escaping @Sendable (Data, Data) throws -> Data) {
        self.signPublic = signPublic
        self.agreePublic = agreePublic
        self.biometry = biometry
        self.signer = sign
        self.opener = open
    }

    /// ECDSA P-256 over SHA-256 of `message`, r ‖ s.
    public func sign(_ message: Data) throws -> Data { try signer(message) }

    /// HPKE-opens `ciphertext` (enc ‖ AEAD output) with the key agreement key and `info`.
    public func open(_ ciphertext: Data, info: Data) throws -> Data { try opener(ciphertext, info) }
}

/// What makes and unlocks device keys.
public protocol DeviceKeyProvider: Sendable {
    /// The kind of the records it makes; it uses no other.
    var kind: DeviceKeyRecord.Kind { get }
    /// Makes a new pair for a device entry (no Face ID: making a Secure Enclave key does not ask). No proof yet.
    func make(deviceID: String, origin: HubOrigin, now: Date) throws(DeviceKeyError) -> DeviceKeyRecord
    /// One Face ID with `reason`, then both keys are usable through the answer.
    func unlock(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError) -> UnlockedDeviceKeys
}

#if !os(watchOS)
/// The Secure Enclave's keys, Face ID with the current set of faces before each use. Not on the watch, which never
/// confirms.
public struct SecureEnclaveKeyProvider: DeviceKeyProvider {
    public init() {}

    public var kind: DeviceKeyRecord.Kind { .secureEnclave }

    /// This device has a Secure Enclave (never a simulator).
    public static var isAvailable: Bool { SecureEnclave.isAvailable }

    public func make(deviceID: String, origin: HubOrigin, now: Date) throws(DeviceKeyError) -> DeviceKeyRecord {
        guard SecureEnclave.isAvailable else { throw .unavailable }
        var error: Unmanaged<CFError>?
        guard let access = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
                                                           [.privateKeyUsage, .biometryCurrentSet], &error)
        else { throw .unavailable }
        do {
            let sign = try SecureEnclave.P256.Signing.PrivateKey(compactRepresentable: false, accessControl: access)
            let agree = try SecureEnclave.P256.KeyAgreement.PrivateKey(compactRepresentable: false,
                                                                       accessControl: access)
            return DeviceKeyRecord(deviceID: deviceID, origin: origin, kind: .secureEnclave,
                                   signBlob: sign.dataRepresentation, agreeBlob: agree.dataRepresentation,
                                   signPublic: sign.publicKey.x963Representation,
                                   agreePublic: agree.publicKey.x963Representation, createdAt: now)
        } catch {
            throw .unavailable
        }
    }

    public func unlock(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError) -> UnlockedDeviceKeys {
        guard record.kind == .secureEnclave, SecureEnclave.isAvailable else { throw .unavailable }
        guard !reason.isEmpty else { throw .failed }
        // One Face ID for both keys: the context is evaluated once and handed to each.
        let context = LAContext()
        do {
            guard try await context.evaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, localizedReason: reason)
            else { throw DeviceKeyError.failed }
        } catch let error as LAError {
            switch error.code {
            case .userCancel, .appCancel, .systemCancel, .userFallback: throw .cancelled
            case .biometryNotAvailable, .biometryNotEnrolled, .passcodeNotSet: throw .unavailable
            default: throw .failed
            }
        } catch {
            throw .failed
        }
        // Face ID enrolled again since the keys were made: they never work again.
        let faces = context.domainState.biometry.stateHash
        guard !record.facesChanged(faces) else { throw .invalidated }
        let sign: SecureEnclave.P256.Signing.PrivateKey
        let agree: SecureEnclave.P256.KeyAgreement.PrivateKey
        do {
            sign = try SecureEnclave.P256.Signing.PrivateKey(dataRepresentation: record.signBlob,
                                                              authenticationContext: context)
            agree = try SecureEnclave.P256.KeyAgreement.PrivateKey(dataRepresentation: record.agreeBlob,
                                                                    authenticationContext: context)
        } catch {
            throw .invalidated
        }
        guard sign.publicKey.x963Representation == record.signPublic,
              agree.publicKey.x963Representation == record.agreePublic
        else { throw .invalidated }
        return UnlockedDeviceKeys(
            signPublic: record.signPublic, agreePublic: record.agreePublic, biometry: faces,
            sign: { message in
                do {
                    return try sign.signature(for: message).rawRepresentation
                } catch {
                    // The keys loaded with this Face ID and the faces are the ones they were made with: a failure
                    // here is passing (the phone locked, say), not the keys gone. The person tries again.
                    throw DeviceKeyError.failed
                }
            },
            open: { ciphertext, info in try ConfirmFormat.open(ciphertext, with: agree, info: info) })
    }
}

#endif

#if DEBUG
/// Software keys for the simulator and the tests, which have no Secure Enclave. Compiled only into DEBUG builds, so
/// a release build cannot make or use one; the app chooses it only on a simulator (`DeviceKeyProviders.platform`).
public struct SoftwareDeviceKeyProvider: DeviceKeyProvider {
    /// The gate before each unlock (a fake that approves in tests and on fake hubs).
    public let verifier: any UserVerifier

    public init(verifier: any UserVerifier) {
        self.verifier = verifier
    }

    public var kind: DeviceKeyRecord.Kind { .software }

    public func make(deviceID: String, origin: HubOrigin, now: Date) throws(DeviceKeyError) -> DeviceKeyRecord {
        let sign = P256.Signing.PrivateKey()
        let agree = P256.KeyAgreement.PrivateKey()
        return DeviceKeyRecord(deviceID: deviceID, origin: origin, kind: .software,
                               signBlob: sign.rawRepresentation, agreeBlob: agree.rawRepresentation,
                               signPublic: sign.publicKey.x963Representation,
                               agreePublic: agree.publicKey.x963Representation, createdAt: now)
    }

    /// A record of known keys (the vectors' throwaway keys), for tests.
    public static func record(deviceID: String, origin: HubOrigin, sign: P256.Signing.PrivateKey,
                              agree: P256.KeyAgreement.PrivateKey, now: Date) -> DeviceKeyRecord {
        DeviceKeyRecord(deviceID: deviceID, origin: origin, kind: .software, signBlob: sign.rawRepresentation,
                        agreeBlob: agree.rawRepresentation, signPublic: sign.publicKey.x963Representation,
                        agreePublic: agree.publicKey.x963Representation, createdAt: now)
    }

    public func unlock(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError) -> UnlockedDeviceKeys {
        guard record.kind == .software else { throw .unavailable }
        do {
            try await verifier.verifyUser(reason: reason)
        } catch .cancelled {
            throw .cancelled
        } catch {
            throw .failed
        }
        guard let sign = try? P256.Signing.PrivateKey(rawRepresentation: record.signBlob),
              let agree = try? P256.KeyAgreement.PrivateKey(rawRepresentation: record.agreeBlob),
              sign.publicKey.x963Representation == record.signPublic,
              agree.publicKey.x963Representation == record.agreePublic
        else { throw .invalidated }
        return UnlockedDeviceKeys(
            signPublic: record.signPublic, agreePublic: record.agreePublic,
            sign: { try sign.signature(for: $0).rawRepresentation },
            open: { ciphertext, info in try ConfirmFormat.open(ciphertext, with: agree, info: info) })
    }
}

/// A verifier that always says yes: fake hubs and tests.
public struct ApprovingVerifier: UserVerifier {
    public init() {}
    public func verifyUser(reason: String) async throws(PasskeyError) {}
}
#endif

/// Where the app keeps its device key records, one per device entry.
public protocol DeviceKeyStore: Sendable {
    func record(deviceID: String) throws(DeviceKeyError) -> DeviceKeyRecord?
    /// Saves a record, replacing one of the same device id.
    func save(_ record: DeviceKeyRecord) throws(DeviceKeyError)
    /// No error when there is none.
    func delete(deviceID: String) throws(DeviceKeyError)
}

/// The records in the Keychain of this device only (not synchronized, not in backups that leave it): one generic
/// password per device entry, service `com.devxpro.familyhub.device-keys`, account the device id, the record's JSON
/// as its data, `WhenUnlockedThisDeviceOnly`. A Secure Enclave blob opens nothing anywhere else.
public struct KeychainDeviceKeyStore: DeviceKeyStore {
    public static let defaultService = "com.devxpro.familyhub.device-keys"
    public let service: String

    public init(service: String = defaultService) {
        self.service = service
    }

    private func query(_ deviceID: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
         kSecAttrAccount as String: deviceID, kSecUseDataProtectionKeychain as String: true]
    }

    public func record(deviceID: String) throws(DeviceKeyError) -> DeviceKeyRecord? {
        var q = query(deviceID)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess else { throw .keychain(status) }
        guard let data = result as? Data, let record = try? JSONDecoder().decode(DeviceKeyRecord.self, from: data),
              record.deviceID == deviceID
        else { return nil }
        return record
    }

    public func save(_ record: DeviceKeyRecord) throws(DeviceKeyError) {
        guard let data = try? JSONEncoder().encode(record) else { throw .failed }
        try delete(deviceID: record.deviceID)
        var q = query(record.deviceID)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        q[kSecAttrSynchronizable as String] = false
        q[kSecValueData as String] = data
        let status = SecItemAdd(q as CFDictionary, nil)
        guard status == errSecSuccess else { throw .keychain(status) }
    }

    public func delete(deviceID: String) throws(DeviceKeyError) {
        let status = SecItemDelete(query(deviceID) as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw .keychain(status) }
    }
}

/// Records in memory: tests and fake hubs.
public final class InMemoryDeviceKeyStore: DeviceKeyStore, @unchecked Sendable {
    private let lock = NSLock()
    private var records: [String: DeviceKeyRecord] = [:]

    public init() {}

    public func record(deviceID: String) throws(DeviceKeyError) -> DeviceKeyRecord? {
        lock.withLock { records[deviceID] }
    }

    public func save(_ record: DeviceKeyRecord) throws(DeviceKeyError) {
        lock.withLock { records[record.deviceID] = record }
    }

    public func delete(deviceID: String) throws(DeviceKeyError) {
        lock.withLock { records[deviceID] = nil }
    }
}

/// The device keys of every device entry: made, proven and kept, unlocked for one confirmation, sealing a form's
/// fields to this device.
public struct DeviceKeyring: Sendable {
    public let store: any DeviceKeyStore
    public let provider: any DeviceKeyProvider

    public init(store: any DeviceKeyStore, provider: any DeviceKeyProvider) {
        self.store = store
        self.provider = provider
    }

    /// The proven keys of a device entry, made by this keyring's provider; nil when there are none.
    public func record(for entry: PushDeviceEntry) -> DeviceKeyRecord? {
        guard let r = (try? store.record(deviceID: entry.deviceID)) ?? nil, r.kind == provider.kind,
              r.origin == entry.origin, r.proof != nil
        else { return nil }
        return r
    }

    /// Makes new keys for a device entry and proves them (one Face ID with `reason`), replacing any it had. The
    /// registration then carries them (`record(for:)?.wire`). `hub` is the hub's public URL.
    @discardableResult
    public func enable(_ entry: PushDeviceEntry, hub: String, reason: String,
                       now: Date = Date()) async throws(DeviceKeyError) -> DeviceKeyRecord {
        var record = try provider.make(deviceID: entry.deviceID, origin: entry.origin, now: now)
        let keys = try await provider.unlock(record, reason: reason)
        do {
            record.proof = try keys.sign(ConfirmCrypto.keysStatement(hub: hub, device: entry.deviceID,
                                                                    sign: record.signPublic,
                                                                    agree: record.agreePublic))
        } catch let error as DeviceKeyError {
            throw error
        } catch {
            throw .failed
        }
        record.biometry = keys.biometry
        try store.save(record)
        return record
    }

    /// One Face ID with `reason`, then the keys sign and open.
    public func unlock(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError) -> UnlockedDeviceKeys {
        try await provider.unlock(record, reason: reason)
    }

    /// Forgets a device entry's keys (they are unusable, or the person resets them).
    public func forget(deviceID: String) {
        try? store.delete(deviceID: deviceID)
    }

    /// Seals one form submission's device-sealed values with its text fields bound in (docs/CONTRACT.md, "Sealed to
    /// the device") to this device's own key agreement key, never to a key from the network: the request's `bundle`.
    /// Nil when no device-sealed field has a value (no bundle is sent then). Throws `DeviceKeyError.unavailable` when
    /// the device entry has no keys.
    public func sealBundle(values: [String: String], bound: [String: String], entry: PushDeviceEntry, hub: String,
                           module: String, account: String, person: String, form: String) throws -> String? {
        let filled = values.filter { !$0.value.isEmpty }
        guard !filled.isEmpty else { return nil }
        guard let record = record(for: entry) else { throw DeviceKeyError.unavailable }
        return try DeviceBundle(values: filled, bound: bound.filter { !$0.value.isEmpty })
            .seal(to: record.agreePublic, hub: hub, module: module, account: account, person: person, form: form)
    }
}

/// The one place that picks the provider: the Secure Enclave everywhere, except a DEBUG build on a simulator (which
/// has no Secure Enclave), where software keys stand in. A release build has no software provider at all.
#if !os(watchOS)
public enum DeviceKeyProviders {
    /// - Parameter verifier: the gate of the simulator's software keys (ignored on a device).
    public static func platform(verifier: any UserVerifier) -> any DeviceKeyProvider {
        #if DEBUG && targetEnvironment(simulator)
        SoftwareDeviceKeyProvider(verifier: verifier)
        #else
        SecureEnclaveKeyProvider()
        #endif
    }
}
#endif
