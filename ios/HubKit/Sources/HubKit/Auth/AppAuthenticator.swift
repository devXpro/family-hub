import CryptoKit
import Foundation

/// The app as its own WebAuthn authenticator and client, the app's one way to sign in to any hub (`docs/NATIVE.md`,
/// "The app authenticator"). One per hub: it signs only for that hub's RP ID and origin.
///
/// - One P-256 key per (origin, RP ID, user handle), kept by an `AppKeyStore` (the iCloud Keychain in the app) with its
///   credential id (`SHA-256(0x04 || X || Y)`), RP ID, origin and user handle.
/// - Registration answers `register/begin` and `me/passkeys/begin`; assertion answers `login/begin` (discoverable) and
///   `stepup/begin` (`allowCredentials`). The options come in as the server sent them and the credential goes out as
///   the JSON to send as `credential` to the matching finish.
/// - Before every ceremony the device owner authenticates (`UserVerifier`): the UV flag is set only after that. The one
///   exception is `register(options:grant:)`, for a device link made by app connect (below). It takes an
///   `AppConnectToken`, which only the app connect exchange can give, so no other call can skip the prompt.
///   Attestation `none`, AAGUID `aaguid`, BE = BS = 0 for the life of a key, sign count always 0.
///
/// A new key stays **pending** until the caller reports the finish's outcome:
///
/// 1. `register` keeps the new key (pending) before it hands out the credential, so a lost answer never loses a key
///    the hub may have taken.
/// 2. The finish succeeded: `commit(registration.key)`. The key stops being pending and every other key of the same
///    (origin, RP ID, user handle) is deleted: this is when a replaced key goes. Keys for another origin are never
///    touched, even under the same RP ID.
/// 3. The finish was refused (an answer from the hub, such as `400`, `404` or `409`): `discard(registration.key)`.
/// 4. No answer (offline, a timeout): neither. The key stays pending next to the old one, and sign-in prefers the
///    newest key of a person. A sign-in with a pending key (`assertion.key.isPending`) that the hub accepts ends with
///    `commit(assertion.key)`; one the hub refuses with `invalid` ends with `discard(assertion.key)` and a new sign-in,
///    which then uses the older key.
public struct AppAuthenticator: Sendable {
    /// The example app's AAGUID (`docs/NATIVE.md`, "The AAGUID and `auth.Options.Apps`"): fixed for the life of the
    /// app; the hub names the app's passkeys by it.
    public static let familyHubAAGUID = UUID(uuid: (0xEA, 0x9B, 0xA5, 0xE2, 0xDB, 0x21, 0x4C, 0x93,
                                                    0xAA, 0x9F, 0x5B, 0xFF, 0x64, 0xA5, 0xB1, 0x7F))

    /// The hub a key is made for and signs for.
    public struct RelyingParty: Hashable, Sendable {
        /// The RP ID (discovery's `gatekeeper.rp_id`).
        public let id: String
        /// The origin written into `clientDataJSON` (discovery's `gatekeeper.public_url`).
        public let origin: HubOrigin

        /// - Parameters:
        ///   - id: the RP ID: a lowercase DNS name.
        ///   - origin: the hub's origin, whose host is a DNS name (no IP address), equal to the RP ID or a subdomain
        ///     of it.
        public init(id: String, origin: HubOrigin) throws(PasskeyError) {
            guard origin.allows(rpID: id) else { throw .invalidRelyingParty }
            self.id = id
            self.origin = origin
        }

        /// The hub of a discovery document: `gatekeeper.rp_id`, and `gatekeeper.public_url`, which must already be
        /// the canonical origin that goes into `clientDataJSON` verbatim (lowercase, no default port, no trailing
        /// slash).
        public init(discovery: DiscoveryDocument) throws(PasskeyError) {
            guard let origin = discovery.origin, origin.string == discovery.gatekeeper.publicURL else {
                throw .invalidRelyingParty
            }
            try self.init(id: discovery.gatekeeper.rpID, origin: origin)
        }
    }

    /// A registration: the credential for the finish, and the new key, pending until `commit` or `discard`.
    public struct Registration: Sendable {
        /// The JSON to send as `credential` to `register/finish` or `me/passkeys/finish`.
        public let credential: Data
        /// The new key, pending.
        public let key: AppKey
    }

    /// An assertion: the credential for the finish, and the key that signed it.
    public struct Assertion: Sendable {
        /// The JSON to send as `credential` to `login/finish` or `stepup/finish`.
        public let credential: Data
        /// The key that signed. When it is pending, report the finish's outcome (`commit` or `discard`).
        public let key: AppKey
    }

    /// The hub this authenticator signs for.
    public let relyingParty: RelyingParty

    private let store: any AppKeyStore
    private let verifier: any UserVerifier
    private let aaguid: UUID
    private let newPrivateKey: @Sendable () -> P256.Signing.PrivateKey
    private let now: @Sendable () -> Date

    /// - Parameters:
    ///   - relyingParty: the hub, from its discovery document.
    ///   - store: where keys are kept: `KeychainAppKeyStore()` in the app.
    ///   - verifier: the gate before every ceremony: `DeviceOwnerVerifier()` in the app.
    ///   - aaguid: the app's AAGUID.
    public init(relyingParty: RelyingParty, store: any AppKeyStore, verifier: any UserVerifier = DeviceOwnerVerifier(),
                aaguid: UUID = familyHubAAGUID) {
        self.init(relyingParty: relyingParty, store: store, verifier: verifier, aaguid: aaguid,
                  newPrivateKey: { P256.Signing.PrivateKey() }, now: { Date() })
    }

    /// With a fixed key source and clock, for the test vector.
    init(relyingParty: RelyingParty, store: any AppKeyStore, verifier: any UserVerifier, aaguid: UUID,
         newPrivateKey: @escaping @Sendable () -> P256.Signing.PrivateKey, now: @escaping @Sendable () -> Date) {
        self.relyingParty = relyingParty
        self.store = store
        self.verifier = verifier
        self.aaguid = aaguid
        self.newPrivateKey = newPrivateKey
        self.now = now
    }

    // MARK: Registration

    /// Makes a key for the person the options name, after the device owner authenticated (Face ID, Touch ID or the
    /// passcode): the way every registration goes but the one app connect makes (`register(options:grant:)`).
    ///
    /// Refuses, before asking anything: an `rp.id` other than the hub's (`wrongRelyingParty`), no ES256
    /// (`unsupportedAlgorithm`), an `excludeCredentials` entry this device holds for the hub (`alreadyRegistered`: the
    /// device is already connected), malformed options (`invalidOptions`).
    ///
    /// - Parameters:
    ///   - options: the `options` of `register/begin` or `me/passkeys/begin`, as the server sent them.
    ///   - reason: the localized reason shown with Face ID.
    public func register(options: WebAuthnOptions, reason: String) async throws(PasskeyError) -> Registration {
        let request = try checkedRegistration(options)
        try await verifier.verifyUser(reason: reason) // UV below is true only because this returned
        return try makeKey(for: request)
    }

    /// Makes a key for the device link that app connect made, **without a prompt of its own**, and for nothing else:
    /// the `grant` is what the exchange answered, and nothing outside HubKit can make one. The UV flag stands on the
    /// person's passkey use on the hub's own page, within the step-up window before the approval and in the sheet
    /// this app opened; every later use of the key asks for the device owner. The refusals are `register(options:
    /// reason:)`'s.
    ///
    /// - Parameters:
    ///   - options: the `options` of `register/begin`, which was called with `grant.token`.
    ///   - grant: `HubAPI.exchangeAppConnect`'s answer.
    public func register(options: WebAuthnOptions, grant: AppConnectToken) throws(PasskeyError) -> Registration {
        _ = grant // a capability: holding it is the permission, so it is not read
        return try makeKey(for: try checkedRegistration(options))
    }

    private func checkedRegistration(_ options: WebAuthnOptions) throws(PasskeyError) -> WebAuthnWire.CreationRequest {
        let request = try WebAuthnWire.creationRequest(options, rpID: relyingParty.id)
        let held = try ownKeys()
        guard !held.contains(where: { request.excludedCredentialIDs.contains($0.credentialID) }) else {
            throw .alreadyRegistered
        }
        return request
    }

    private func makeKey(for request: WebAuthnWire.CreationRequest) throws(PasskeyError) -> Registration {
        let privateKey = newPrivateKey()
        let publicKey = privateKey.publicKey
        let credentialID = WebAuthnWire.credentialID(of: publicKey)
        let clientData = WebAuthnWire.clientDataJSON(.create, challenge: request.challenge,
                                                     relyingParty: relyingParty)
        let authenticatorData = WebAuthnWire.registrationAuthenticatorData(rpID: relyingParty.id, aaguid: aaguid,
                                                                           publicKey: publicKey)
        let key = AppKey(credentialID: credentialID, rpID: relyingParty.id, origin: relyingParty.origin,
                         userHandle: request.userID, userName: request.userName,
                         userDisplayName: request.userDisplayName, createdAt: now(), isPending: true)
        try store.add(key, privateKey: privateKey.rawRepresentation) // kept before the hub sees the credential
        let credential = WebAuthnWire.registrationCredential(
            credentialID: credentialID, clientDataJSON: clientData,
            attestationObject: WebAuthnWire.attestationObject(authenticatorData: authenticatorData))
        return Registration(credential: credential, key: key)
    }

    /// The finish took the key: it stops being pending, and every other key of its (origin, RP ID, user handle) is
    /// deleted. A key of the same person for another origin under the same RP ID is never touched.
    public func commit(_ key: AppKey) throws(PasskeyError) {
        let held = try heldKeys(matching: key)
        guard var current = held.first(where: { $0.credentialID == key.credentialID }) else { throw .unknownKey }
        if current.isPending {
            current.isPending = false
            try store.update(current)
        }
        for other in held where other.origin == current.origin && other.userHandle == current.userHandle
            && other.credentialID != current.credentialID {
            try store.delete(other)
        }
    }

    /// The hub refused the key: it is deleted. Only a pending key can be discarded.
    public func discard(_ key: AppKey) throws(PasskeyError) {
        guard let current = try heldKeys(matching: key).first(where: { $0.credentialID == key.credentialID }) else {
            throw .unknownKey
        }
        guard current.isPending else { throw .keyNotPending }
        try store.delete(current)
    }

    /// Every key the store holds, for every hub (pending ones included), one per credential: the welcome screen's
    /// "your hubs" are the distinct `origin`s of these. Reads the store only: no Face ID.
    public static func allKeys(in store: any AppKeyStore) throws(PasskeyError) -> [AppKey] {
        try store.allKeys().sorted { lhs, rhs in
            lhs.createdAt != rhs.createdAt
                ? lhs.createdAt > rhs.createdAt
                : lhs.credentialID.lexicographicallyPrecedes(rhs.credentialID)
        }
    }

    /// Forgets every key of this hub's origin, pending ones included, in the iCloud Keychain too (so on the person's
    /// other devices). Keys of other hubs, even under the same RP ID, stay. The hub is not told: its passkey list
    /// still names the app until the person removes it there.
    public func forgetKeys() throws(PasskeyError) {
        try store.deleteKeys(origin: relyingParty.origin)
    }

    /// This hub's keys: the store's keys of its RP ID that were made for its origin.
    private func heldKeys(matching key: AppKey) throws(PasskeyError) -> [AppKey] {
        guard key.rpID == relyingParty.id, key.origin == relyingParty.origin else { throw .unknownKey }
        return try ownKeys()
    }

    private func ownKeys() throws(PasskeyError) -> [AppKey] {
        try store.keys(rpID: relyingParty.id).filter { $0.origin == relyingParty.origin }
    }

    // MARK: Assertion

    /// The people who can sign in with these options: one key per user handle (the newest), sorted by name. More than
    /// one means the caller asks which and passes that key to `assert`.
    ///
    /// Throws as `assert` does for the options and the keys: `wrongRelyingParty`, `invalidOptions`,
    /// `noKeyForThisServer`, `originMismatch`.
    public func signInCandidates(options: WebAuthnOptions) throws(PasskeyError) -> [AppKey] {
        let request = try WebAuthnWire.assertionRequest(options, rpID: relyingParty.id)
        return Self.newestPerPerson(try selection(for: request).usable)
    }

    /// Signs the options' challenge with a key of this hub, after the device owner authenticated.
    ///
    /// Without `allowCredentials` (a discoverable sign-in) any key of the hub may sign; with it (a step-up) only a
    /// listed one. Nothing is signed, and nobody is asked, when no key fits (`noKeyForThisServer`), when the keys
    /// were made for another origin (`originMismatch`), when the options name another RP ID (`wrongRelyingParty`), or
    /// when several people fit and `key` is nil (`accountChoiceRequired`).
    ///
    /// - Parameters:
    ///   - options: the `options` of `login/begin` or `stepup/begin`, as the server sent them.
    ///   - key: the person's key, chosen from `signInCandidates`; nil when one person fits.
    ///   - reason: the localized reason shown with Face ID.
    public func assert(options: WebAuthnOptions, key: AppKey? = nil,
                       reason: String) async throws(PasskeyError) -> Assertion {
        let request = try WebAuthnWire.assertionRequest(options, rpID: relyingParty.id)
        let selection = try selection(for: request)
        let chosen: AppKey
        if let key {
            guard let match = selection.usable.first(where: { $0.credentialID == key.credentialID }) else {
                let listed = selection.listed.contains { $0.credentialID == key.credentialID }
                throw listed ? .originMismatch : .noKeyForThisServer
            }
            chosen = match
        } else {
            let people = Self.newestPerPerson(selection.usable)
            guard people.count == 1, let only = people.first else { throw .accountChoiceRequired }
            chosen = only
        }
        // Never a signature for another RP ID or origin than the key's own.
        guard chosen.rpID == relyingParty.id, chosen.origin == relyingParty.origin else {
            throw .originMismatch
        }

        try await verifier.verifyUser(reason: reason) // UV below is true only because this returned

        let privateKey: P256.Signing.PrivateKey
        do {
            privateKey = try P256.Signing.PrivateKey(rawRepresentation: try store.privateKey(for: chosen))
        } catch let error as PasskeyError {
            throw error
        } catch {
            throw .corruptKey
        }
        guard WebAuthnWire.credentialID(of: privateKey.publicKey) == chosen.credentialID else { throw .corruptKey }
        let clientData = WebAuthnWire.clientDataJSON(.get, challenge: request.challenge, relyingParty: relyingParty)
        let authenticatorData = WebAuthnWire.assertionAuthenticatorData(rpID: relyingParty.id)
        let signature: Data
        do {
            signature = try privateKey.signature(for: WebAuthnWire.signedData(authenticatorData: authenticatorData,
                                                                              clientDataJSON: clientData))
                .derRepresentation
        } catch {
            throw .corruptKey
        }
        let credential = WebAuthnWire.assertionCredential(credentialID: chosen.credentialID, clientDataJSON: clientData,
                                                          authenticatorData: authenticatorData, signature: signature,
                                                          userHandle: chosen.userHandle)
        return Assertion(credential: credential, key: chosen)
    }

    /// The hub's keys the options list (all of them when `allowCredentials` is empty), and those of them made for the
    /// hub's origin.
    private func selection(for request: WebAuthnWire.AssertionRequest) throws(PasskeyError)
        -> (listed: [AppKey], usable: [AppKey]) {
        let listed = try store.keys(rpID: relyingParty.id).filter { key in
            key.rpID == relyingParty.id
                && (request.allowedCredentialIDs.isEmpty || request.allowedCredentialIDs.contains(key.credentialID))
        }
        guard !listed.isEmpty else { throw .noKeyForThisServer }
        let usable = listed.filter { $0.origin == relyingParty.origin }
        guard !usable.isEmpty else { throw .originMismatch }
        return (listed, usable)
    }

    /// One key per user handle: the newest (a pending key is newer than the key it may replace; on a tie the pending
    /// one, then the lower credential id). Sorted by the person's name, then user handle.
    static func newestPerPerson(_ keys: [AppKey]) -> [AppKey] {
        Dictionary(grouping: keys, by: \.userHandle).values
            .compactMap { $0.max { isNewer($1, than: $0) } }
            .sorted { lhs, rhs in
                lhs.userName != rhs.userName
                    ? lhs.userName < rhs.userName
                    : lhs.userHandle.lexicographicallyPrecedes(rhs.userHandle)
            }
    }

    private static func isNewer(_ lhs: AppKey, than rhs: AppKey) -> Bool {
        if lhs.createdAt != rhs.createdAt { return lhs.createdAt > rhs.createdAt }
        if lhs.isPending != rhs.isPending { return lhs.isPending }
        return lhs.credentialID.lexicographicallyPrecedes(rhs.credentialID)
    }
}
