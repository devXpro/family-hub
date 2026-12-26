import CryptoKit
import Foundation
import LocalAuthentication
import Security

// The phone's device keys (docs/PUSH.md, "Device keys"): a P-256 signing key and a P-256 key agreement key per hub and
// device entry. On an iPhone they live in the Secure Enclave, made with `privateKeyUsage` + `biometryCurrentSet` and
// `WhenUnlockedThisDeviceOnly`: every use needs Face ID with the faces enrolled when they were made, and enrolling Face
// ID again makes them unusable for good. A third key, the bundle key (P-256 signing), is made with them in the Secure
// Enclave with `privateKeyUsage` only, no biometry: it signs every bundle this phone seals (no Face ID at save) and
// the phone verifies a bundle's signature with it before it opens one. It is never registered with the hub and never
// leaves the phone, so nobody else can make a bundle the phone accepts. A simulator has no Secure Enclave: there, and
// only in a DEBUG build, a software provider stands in (`SoftwareDeviceKeyProvider`, compiled only `#if DEBUG`). The
// app picks the provider in one place (`DeviceKeyProviders.platform`), and a record says which kind made it, so a
// software record is never used by the Secure Enclave provider, nor the other way round.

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
    /// The bundle key's private part: no biometry, never registered with the hub.
    let bundleBlob: Data
    /// The public keys, 65 bytes each (X9.63).
    public let signPublic: Data
    public let agreePublic: Data
    /// What this phone verifies its own bundles with; it never leaves the phone.
    public let bundlePublic: Data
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
        case bundleBlob = "bundle_blob"
        case signPublic = "sign_pub"
        case agreePublic = "agree_pub"
        case bundlePublic = "bundle_pub"
        case createdAt = "created_at"
    }

    init(deviceID: String, origin: HubOrigin, kind: Kind, signBlob: Data, agreeBlob: Data, bundleBlob: Data,
         signPublic: Data, agreePublic: Data, bundlePublic: Data, proof: Data? = nil, createdAt: Date) {
        self.deviceID = deviceID
        self.origin = origin
        self.kind = kind
        self.signBlob = signBlob
        self.agreeBlob = agreeBlob
        self.bundleBlob = bundleBlob
        self.signPublic = signPublic
        self.agreePublic = agreePublic
        self.bundlePublic = bundlePublic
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
    /// The record's bundle key: a bundle opens only when its signature verifies with it.
    public let bundlePublic: Data
    /// The enrolled faces' hash of this unlock's Face ID (`DeviceKeyRecord.biometry`); nil for software keys.
    public let biometry: Data?
    private let signer: @Sendable (Data) throws -> Data
    private let opener: @Sendable (Data, Data) throws -> Data

    init(signPublic: Data, agreePublic: Data, bundlePublic: Data, biometry: Data? = nil,
         sign: @escaping @Sendable (Data) throws -> Data, open: @escaping @Sendable (Data, Data) throws -> Data) {
        self.signPublic = signPublic
        self.agreePublic = agreePublic
        self.bundlePublic = bundlePublic
        self.biometry = biometry
        self.signer = sign
        self.opener = open
    }

    /// ECDSA P-256 over SHA-256 of `message`, r ‖ s.
    public func sign(_ message: Data) throws -> Data { try signer(message) }

    /// HPKE-opens `ciphertext` (enc ‖ AEAD output) with the key agreement key and `info`.
    public func open(_ ciphertext: Data, info: Data) throws -> Data { try opener(ciphertext, info) }
}

/// The key agreement key after one Face ID, to open one bundle (docs/CONTRACT.md "Sealed prefill"; SR1 P-M2): it has
/// no `sign`, so a Face ID given to open saved data can never sign a decision. Made only by a provider's
/// `unlockOpener`, used inside one `DeviceBundle.open` (`DeviceKeyring.openBundle`), then `invalidate()` ends it and
/// the Face ID's context with it; it is never kept in a model.
public final class DeviceBundleOpener: @unchecked Sendable {
    private let lock = NSLock()
    private var opener: (@Sendable (Data, Data) throws -> Data)?
    private let ended: @Sendable () -> Void

    init(open: @escaping @Sendable (Data, Data) throws -> Data, invalidate: @escaping @Sendable () -> Void = {}) {
        opener = open
        ended = invalidate
    }

    /// HPKE-opens `ciphertext` (enc ‖ AEAD output) with the key agreement key and `info`; after `invalidate()` it
    /// throws `DeviceKeyError.invalidated`.
    public func open(_ ciphertext: Data, info: Data) throws -> Data {
        guard let opener = lock.withLock({ opener }) else { throw DeviceKeyError.invalidated }
        return try opener(ciphertext, info)
    }

    /// Ends it: the key is dropped and the Face ID's context invalidated. Opening again needs a new Face ID.
    public func invalidate() {
        let was = lock.withLock { () -> Bool in
            defer { opener = nil }
            return opener != nil
        }
        if was { ended() }
    }

    /// It was ended.
    public var isInvalidated: Bool { lock.withLock { opener == nil } }
}

/// The key agreement key after one Face ID, to open the bundles of one export (docs/CONTRACT.md "Tabs", the action
/// kind `export`): it opens only the bundle strings it was made for (whole-string equality), each at most once, and
/// has no `sign`. It ends itself (the key dropped, the Face ID's context invalidated) after the last of them, after
/// `lifetime` seconds, on its first error, or on `invalidate()`. Made only by a provider's `unlockBatchOpener`, used
/// inside `DeviceKeyring.openBundles`, never kept in a model.
public final class DeviceBatchOpener: @unchecked Sendable {
    /// The most bundles one Face ID opens.
    public static let maxBundles = 50
    /// How long it lives after the Face ID, in seconds.
    public static let lifetime: TimeInterval = 60

    private let lock = NSLock()
    private var opener: (@Sendable (Data, Data) throws -> Data)?
    private var left: Set<String>
    private let deadline: Date
    private let now: @Sendable () -> Date
    private let ended: @Sendable () -> Void

    init(bundles: [String], open: @escaping @Sendable (Data, Data) throws -> Data,
         invalidate: @escaping @Sendable () -> Void = {}, lifetime: TimeInterval = DeviceBatchOpener.lifetime,
         now: @escaping @Sendable () -> Date = { Date() }) {
        opener = open
        left = Set(bundles)
        self.now = now
        deadline = now().addingTimeInterval(lifetime)
        ended = invalidate
        if left.isEmpty { invalidate() }
        // Ends itself at the deadline even when nobody opens anything more.
        DispatchQueue.global().asyncAfter(deadline: .now() + lifetime) { [weak self] in self?.invalidate() }
    }

    /// Opens `value`, one of the bundle strings it was made for and not opened yet, with the key agreement key and
    /// `info`: its ciphertext in, the padded plaintext out. Any other string, a second open of one, an open after the
    /// deadline or after the end throws `DeviceKeyError.invalidated`; any error ends it.
    public func open(_ value: String, info: Data) throws -> Data {
        let opener = lock.withLock { () -> (@Sendable (Data, Data) throws -> Data)? in
            guard let opener = self.opener, now() < deadline, left.remove(value) != nil else { return nil }
            return opener
        }
        guard let opener else {
            invalidate()
            throw DeviceKeyError.invalidated
        }
        do {
            let plain = try opener(try DeviceBundle.parse(value).ciphertext, info)
            if lock.withLock({ left.isEmpty }) { invalidate() }
            return plain
        } catch {
            invalidate()
            throw error
        }
    }

    /// Ends it: the key is dropped and the Face ID's context invalidated. Opening again needs a new Face ID.
    public func invalidate() {
        let was = lock.withLock { () -> Bool in
            defer {
                opener = nil
                left = []
            }
            return opener != nil
        }
        if was { ended() }
    }

    /// It was ended.
    public var isInvalidated: Bool { lock.withLock { opener == nil } }
}

/// What makes and unlocks device keys.
public protocol DeviceKeyProvider: Sendable {
    /// The kind of the records it makes; it uses no other.
    var kind: DeviceKeyRecord.Kind { get }
    /// Makes new keys for a device entry, the bundle key with them (no Face ID: making a Secure Enclave key does not
    /// ask). No proof yet.
    func make(deviceID: String, origin: HubOrigin, now: Date) throws(DeviceKeyError) -> DeviceKeyRecord
    /// One Face ID with `reason`, then both keys are usable through the answer.
    func unlock(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError) -> UnlockedDeviceKeys
    /// Signs `message` (a `DeviceBundle.statement`) with the record's bundle key, without Face ID: ECDSA P-256 over
    /// SHA-256, r ‖ s.
    func signBundle(_ record: DeviceKeyRecord, _ message: Data) throws(DeviceKeyError) -> Data
    /// One Face ID with `reason`, then only the key agreement key, to open one bundle: no signing key is loaded.
    func unlockOpener(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError) -> DeviceBundleOpener
    /// One Face ID with `reason`, then only the key agreement key, to open each of `bundles` (1 to
    /// `DeviceBatchOpener.maxBundles` strings) once: no signing key is loaded. Another count fails before Face ID.
    func unlockBatchOpener(_ record: DeviceKeyRecord, reason: String, bundles: [String]) async throws(DeviceKeyError)
        -> DeviceBatchOpener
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
                                                           [.privateKeyUsage, .biometryCurrentSet], &error),
              // The bundle key: this device only, while unlocked, no biometry (a save needs no Face ID).
              let local = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
                                                          [.privateKeyUsage], &error)
        else { throw .unavailable }
        do {
            let sign = try SecureEnclave.P256.Signing.PrivateKey(compactRepresentable: false, accessControl: access)
            let agree = try SecureEnclave.P256.KeyAgreement.PrivateKey(compactRepresentable: false,
                                                                       accessControl: access)
            let bundle = try SecureEnclave.P256.Signing.PrivateKey(compactRepresentable: false, accessControl: local)
            return DeviceKeyRecord(deviceID: deviceID, origin: origin, kind: .secureEnclave,
                                   signBlob: sign.dataRepresentation, agreeBlob: agree.dataRepresentation,
                                   bundleBlob: bundle.dataRepresentation,
                                   signPublic: sign.publicKey.x963Representation,
                                   agreePublic: agree.publicKey.x963Representation,
                                   bundlePublic: bundle.publicKey.x963Representation, createdAt: now)
        } catch {
            throw .unavailable
        }
    }

    public func signBundle(_ record: DeviceKeyRecord, _ message: Data) throws(DeviceKeyError) -> Data {
        guard record.kind == .secureEnclave, SecureEnclave.isAvailable else { throw .unavailable }
        let key: SecureEnclave.P256.Signing.PrivateKey
        do {
            key = try SecureEnclave.P256.Signing.PrivateKey(dataRepresentation: record.bundleBlob)
        } catch {
            throw .invalidated
        }
        guard key.publicKey.x963Representation == record.bundlePublic else { throw .invalidated }
        do {
            return try key.signature(for: message).rawRepresentation
        } catch {
            throw .failed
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
            signPublic: record.signPublic, agreePublic: record.agreePublic, bundlePublic: record.bundlePublic,
            biometry: faces,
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

    public func unlockOpener(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError)
        -> DeviceBundleOpener {
        guard record.kind == .secureEnclave, SecureEnclave.isAvailable else { throw .unavailable }
        guard !reason.isEmpty else { throw .failed }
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
        guard !record.facesChanged(context.domainState.biometry.stateHash) else {
            context.invalidate()
            throw .invalidated
        }
        // The key agreement key only: the signing key is not loaded with this Face ID.
        let agree: SecureEnclave.P256.KeyAgreement.PrivateKey
        do {
            agree = try SecureEnclave.P256.KeyAgreement.PrivateKey(dataRepresentation: record.agreeBlob,
                                                                    authenticationContext: context)
        } catch {
            context.invalidate()
            throw .invalidated
        }
        guard agree.publicKey.x963Representation == record.agreePublic else {
            context.invalidate()
            throw .invalidated
        }
        nonisolated(unsafe) let ended = context
        return DeviceBundleOpener(open: { ciphertext, info in try ConfirmFormat.open(ciphertext, with: agree, info: info) },
                                  invalidate: { ended.invalidate() })
    }

    public func unlockBatchOpener(_ record: DeviceKeyRecord, reason: String, bundles: [String])
        async throws(DeviceKeyError) -> DeviceBatchOpener {
        guard record.kind == .secureEnclave, SecureEnclave.isAvailable else { throw .unavailable }
        guard !reason.isEmpty, (1...DeviceBatchOpener.maxBundles).contains(bundles.count) else { throw .failed }
        // As `unlockOpener`: the biometrics-only policy, the faces check, the key agreement key only.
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
        guard !record.facesChanged(context.domainState.biometry.stateHash) else {
            context.invalidate()
            throw .invalidated
        }
        let agree: SecureEnclave.P256.KeyAgreement.PrivateKey
        do {
            agree = try SecureEnclave.P256.KeyAgreement.PrivateKey(dataRepresentation: record.agreeBlob,
                                                                    authenticationContext: context)
        } catch {
            context.invalidate()
            throw .invalidated
        }
        guard agree.publicKey.x963Representation == record.agreePublic else {
            context.invalidate()
            throw .invalidated
        }
        nonisolated(unsafe) let ended = context
        return DeviceBatchOpener(bundles: bundles,
                                 open: { ciphertext, info in try ConfirmFormat.open(ciphertext, with: agree, info: info) },
                                 invalidate: { ended.invalidate() })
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
        Self.record(deviceID: deviceID, origin: origin, sign: P256.Signing.PrivateKey(),
                    agree: P256.KeyAgreement.PrivateKey(), bundle: P256.Signing.PrivateKey(), now: now)
    }

    /// A record of known keys (the vectors' throwaway keys), for tests.
    public static func record(deviceID: String, origin: HubOrigin, sign: P256.Signing.PrivateKey,
                              agree: P256.KeyAgreement.PrivateKey, bundle: P256.Signing.PrivateKey,
                              now: Date) -> DeviceKeyRecord {
        DeviceKeyRecord(deviceID: deviceID, origin: origin, kind: .software, signBlob: sign.rawRepresentation,
                        agreeBlob: agree.rawRepresentation, bundleBlob: bundle.rawRepresentation,
                        signPublic: sign.publicKey.x963Representation,
                        agreePublic: agree.publicKey.x963Representation,
                        bundlePublic: bundle.publicKey.x963Representation, createdAt: now)
    }

    public func signBundle(_ record: DeviceKeyRecord, _ message: Data) throws(DeviceKeyError) -> Data {
        guard record.kind == .software else { throw .unavailable }
        guard let key = try? P256.Signing.PrivateKey(rawRepresentation: record.bundleBlob),
              key.publicKey.x963Representation == record.bundlePublic
        else { throw .invalidated }
        guard let sig = try? key.signature(for: message) else { throw .failed }
        return sig.rawRepresentation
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
            signPublic: record.signPublic, agreePublic: record.agreePublic, bundlePublic: record.bundlePublic,
            sign: { try sign.signature(for: $0).rawRepresentation },
            open: { ciphertext, info in try ConfirmFormat.open(ciphertext, with: agree, info: info) })
    }

    public func unlockOpener(_ record: DeviceKeyRecord, reason: String) async throws(DeviceKeyError)
        -> DeviceBundleOpener {
        guard record.kind == .software else { throw .unavailable }
        do {
            try await verifier.verifyUser(reason: reason)
        } catch .cancelled {
            throw .cancelled
        } catch {
            throw .failed
        }
        guard let agree = try? P256.KeyAgreement.PrivateKey(rawRepresentation: record.agreeBlob),
              agree.publicKey.x963Representation == record.agreePublic
        else { throw .invalidated }
        return DeviceBundleOpener(open: { ciphertext, info in try ConfirmFormat.open(ciphertext, with: agree, info: info) })
    }

    public func unlockBatchOpener(_ record: DeviceKeyRecord, reason: String, bundles: [String])
        async throws(DeviceKeyError) -> DeviceBatchOpener {
        guard record.kind == .software else { throw .unavailable }
        guard !reason.isEmpty, (1...DeviceBatchOpener.maxBundles).contains(bundles.count) else { throw .failed }
        do {
            try await verifier.verifyUser(reason: reason)
        } catch .cancelled {
            throw .cancelled
        } catch {
            throw .failed
        }
        guard let agree = try? P256.KeyAgreement.PrivateKey(rawRepresentation: record.agreeBlob),
              agree.publicKey.x963Representation == record.agreePublic
        else { throw .invalidated }
        return DeviceBatchOpener(bundles: bundles,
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

    /// The sealed prefill's one Face ID (docs/CONTRACT.md "Sealed prefill"): opens `value`, a bundle this device
    /// sealed and signed, with only its key agreement key (`unlockOpener`, no signing key), for `form` of `person` in
    /// `account` at `module` on `hub`, then ends the opener at once. Throws `DeviceKeyError` (no Face ID, cancelled,
    /// keys gone) or `ConfirmFormatError` (it does not open). Never forgets the keys.
    public func openBundle(_ value: String, record: DeviceKeyRecord, hub: String, module: String, account: String,
                           person: String, form: String, reason: String) async throws -> DeviceBundle {
        let opener = try await provider.unlockOpener(record, reason: reason)
        defer { opener.invalidate() }
        return try DeviceBundle.open(value, agree: record.agreePublic, bundleKey: record.bundlePublic, hub: hub,
                                     module: module, account: account, person: person, form: form,
                                     with: { try opener.open($0, info: $1) })
    }

    /// An export's one Face ID (docs/CONTRACT.md "Tabs", the action kind `export`): opens each of `items` (a bundle
    /// string and its form, as the preflight passed them), bundles this device sealed and signed, for `person` in
    /// `account` at `module` on `hub`, with a batch opener made for exactly those strings (the key agreement key only),
    /// then ends it. One result per item, in order. Throws `DeviceKeyError` before anything opens (no Face ID,
    /// cancelled, keys gone, no items or too many).
    public func openBundles(_ items: [(value: String, form: String)], record: DeviceKeyRecord, hub: String,
                            module: String, account: String, person: String,
                            reason: String) async throws -> [Result<DeviceBundle, any Error>] {
        let opener = try await provider.unlockBatchOpener(record, reason: reason, bundles: items.map(\.value))
        defer { opener.invalidate() }
        return items.map { item in
            Result {
                try DeviceBundle.open(item.value, agree: record.agreePublic, bundleKey: record.bundlePublic, hub: hub,
                                      module: module, account: account, person: person, form: item.form,
                                      with: { _, info in try opener.open(item.value, info: info) })
            }
        }
    }

    /// Forgets a device entry's keys (they are unusable, or the person resets them).
    public func forget(deviceID: String) {
        try? store.delete(deviceID: deviceID)
    }

    /// Seals one form submission's device-sealed values with its text fields bound in (docs/CONTRACT.md, "Sealed to
    /// the device") to this device's own key agreement key, never to a key from the network, and signs it with this
    /// device's bundle key (no Face ID): the request's `bundle`. Nil when no device-sealed field has a value (no
    /// bundle is sent then). Throws `DeviceKeyError.unavailable` when the device entry has no keys.
    public func sealBundle(values: [String: String], bound: [String: String], entry: PushDeviceEntry, hub: String,
                           module: String, account: String, person: String, form: String) throws -> String? {
        let filled = values.filter { !$0.value.isEmpty }
        guard !filled.isEmpty else { return nil }
        guard let record = record(for: entry) else { throw DeviceKeyError.unavailable }
        let provider = provider
        return try DeviceBundle(values: filled, bound: bound.filter { !$0.value.isEmpty })
            .seal(to: record.agreePublic, hub: hub, module: module, account: account, person: person, form: form,
                  sign: { try provider.signBundle(record, $0) })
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
