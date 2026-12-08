import CryptoKit
import Foundation
@testable import HubKit
import Security
import Testing

/// The Keychain store. On a Mac, `swift test`'s runner has no Keychain entitlement: the iCloud (data protection)
/// keychain answers `errSecMissingEntitlement` (-34018) to any synchronizable item, and a package's tests on the iOS
/// simulator get the same without a host app. So the real store's attributes are checked as data, and its queries run
/// for real against the Mac's login keychain (not synchronizable, a service of the test's own, deleted afterwards).
@Suite("App authenticator: the Keychain store")
struct KeychainAppKeyStoreTests {
    static func key(rpID: String = AuthTestVector.rpID, origin: String = AuthTestVector.origin,
                    user: String = AuthTestVector.userHandle, pending: Bool = true,
                    created: TimeInterval = 1_800_000_000.25) throws -> (AppKey, P256.Signing.PrivateKey) {
        let privateKey = P256.Signing.PrivateKey()
        let key = AppKey(credentialID: WebAuthnWire.credentialID(of: privateKey.publicKey), rpID: rpID,
                         origin: try #require(HubOrigin(origin)), userHandle: Data(user.utf8), userName: "Alice",
                         userDisplayName: "Alice A.", createdAt: Date(timeIntervalSince1970: created),
                         isPending: pending)
        return (key, privateKey)
    }

    // MARK: The real store's attributes

    @Test func aKeyIsASynchronizableGenericPassword() throws {
        let store = KeychainAppKeyStore()
        #expect(store.service == "com.devxpro.familyhub.app-authenticator")
        let (key, privateKey) = try Self.key()
        let add = store.addQuery(key, privateKey: privateKey.rawRepresentation)

        #expect(add[kSecClass as String] as? String == kSecClassGenericPassword as String)
        #expect(add[kSecAttrService as String] as? String == "com.devxpro.familyhub.app-authenticator")
        #expect(add[kSecAttrAccount as String] as? String == WebAuthnWire.base64URL(key.credentialID))
        #expect(add[kSecAttrSynchronizable as String] as? Bool == true)
        #expect(add[kSecAttrAccessible as String] as? String == kSecAttrAccessibleWhenUnlocked as String)
        #expect(add[kSecUseDataProtectionKeychain as String] as? Bool == true)
        #expect(add[kSecAttrLabel as String] as? String == "Hub sign-in key (hub.example.org)")
        #expect(add[kSecValueData as String] as? Data == privateKey.rawRepresentation)
        #expect(add[kSecAttrAccessGroup as String] == nil)
        #expect(Set(add.keys) == Set([kSecClass, kSecAttrService, kSecAttrAccount, kSecAttrSynchronizable,
                                      kSecAttrAccessible, kSecUseDataProtectionKeychain, kSecAttrLabel,
                                      kSecAttrGeneric, kSecValueData].map { $0 as String }))

        let record = try AuthTestVector.object(try #require(add[kSecAttrGeneric as String] as? Data))
        #expect(record as NSDictionary == [
            "v": 1,
            "credential_id": WebAuthnWire.base64URL(key.credentialID),
            "rp_id": "hub.example.org",
            "origin": "https://hub.example.org",
            "user_handle": "cGVyX2FsaWNlMjIyMjIyMjIyMjI",
            "user_name": "Alice",
            "user_display_name": "Alice A.",
            "created_at": 1_800_000_000.25,
            "pending": true,
        ] as NSDictionary)
    }

    @Test func everyQueryFindsBothSynchronizableStates() throws {
        let store = KeychainAppKeyStore(accessGroup: "ABCDE12345.com.example.shared")
        let (key, _) = try Self.key()
        for query in [store.baseQuery(), store.itemQuery(key.credentialID)] {
            #expect(query[kSecAttrSynchronizable as String] as? String == kSecAttrSynchronizableAny as String)
            #expect(query[kSecUseDataProtectionKeychain as String] as? Bool == true)
            #expect(query[kSecAttrAccessGroup as String] as? String == "ABCDE12345.com.example.shared")
            #expect(query[kSecAttrService as String] as? String == store.service)
        }
        #expect(store.baseQuery()[kSecAttrAccount as String] == nil)
        #expect(store.itemQuery(key.credentialID)[kSecAttrAccount as String] as? String
            == WebAuthnWire.base64URL(key.credentialID))
    }

    @Test func aRecordReadsBackAsTheSameKey() throws {
        let (key, _) = try Self.key(pending: false)
        let attributes: [String: Any] = [kSecAttrAccount as String: WebAuthnWire.base64URL(key.credentialID),
                                         kSecAttrGeneric as String: KeychainAppKeyStore.record(of: key)]
        #expect(KeychainAppKeyStore.key(from: attributes) == key)
    }

    @Test func anItemThatIsNotAKeyIsSkipped() throws {
        let (key, _) = try Self.key()
        let account = WebAuthnWire.base64URL(key.credentialID)
        let record = try AuthTestVector.object(KeychainAppKeyStore.record(of: key))
        func attributes(account: String, _ change: (inout [String: Any]) -> Void = { _ in }) -> [String: Any] {
            var changed = record
            change(&changed)
            return [kSecAttrAccount as String: account, kSecAttrGeneric as String: AuthTestVector.json(changed)]
        }
        #expect(KeychainAppKeyStore.key(from: attributes(account: account)) == key)
        #expect(KeychainAppKeyStore.key(from: attributes(account: "another")) == nil)
        #expect(KeychainAppKeyStore.key(from: attributes(account: account) { $0["v"] = 2 }) == nil)
        #expect(KeychainAppKeyStore.key(from: attributes(account: account) {
            $0["origin"] = "http://hub.example.org"
        }) == nil)
        #expect(KeychainAppKeyStore.key(from: attributes(account: account) { $0["user_handle"] = "" }) == nil)
        #expect(KeychainAppKeyStore.key(from: attributes(account: account) { $0["pending"] = nil }) == nil)
        #expect(KeychainAppKeyStore.key(from: attributes(account: "AAAA") { $0["credential_id"] = "AAAA" }) == nil,
                "not 32 bytes")
        #expect(KeychainAppKeyStore.key(from: [kSecAttrAccount as String: account,
                                                kSecAttrGeneric as String: Data("not json".utf8)]) == nil)
        #expect(KeychainAppKeyStore.key(from: [kSecAttrAccount as String: account]) == nil)
    }

    // MARK: The queries against a real keychain

    /// Whether this Mac's login keychain takes an item from the test runner (it may be locked, or absent in CI).
    static let loginKeychainWorks: Bool = {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: "HubKitTests.probe.\(UUID().uuidString)",
            kSecAttrAccount as String: "probe",
            kSecValueData as String: Data([1]),
        ]
        guard SecItemAdd(query as CFDictionary, nil) == errSecSuccess else { return false }
        SecItemDelete(query.filter { $0.key != kSecValueData as String } as CFDictionary)
        return true
    }()

    /// A store of the test's own in the login keychain.
    static func loginKeychainStore() -> KeychainAppKeyStore {
        KeychainAppKeyStore(service: "HubKitTests.\(UUID().uuidString)", accessGroup: nil, isSynchronizable: false)
    }

    /// Deletes every item of the store's service.
    static func deleteAll(_ store: KeychainAppKeyStore) {
        for _ in 0..<100 where SecItemDelete(store.baseQuery() as CFDictionary) == errSecSuccess {}
    }

    @Test(.enabled(if: loginKeychainWorks, "the login keychain does not take items from the test runner"))
    func keysRoundTripThroughTheKeychain() throws {
        let store = Self.loginKeychainStore()
        defer { Self.deleteAll(store) }
        #expect(try store.keys(rpID: AuthTestVector.rpID).isEmpty)

        let (alice, alicePrivate) = try Self.key()
        let (bella, bellaPrivate) = try Self.key(user: "per_bella33333333333", pending: false)
        let (other, otherPrivate) = try Self.key(rpID: "other.example", origin: "https://other.example")
        try store.add(alice, privateKey: alicePrivate.rawRepresentation)
        try store.add(bella, privateKey: bellaPrivate.rawRepresentation)
        try store.add(other, privateKey: otherPrivate.rawRepresentation)
        #expect(throws: PasskeyError.keychain(errSecDuplicateItem)) {
            try store.add(alice, privateKey: alicePrivate.rawRepresentation)
        }

        #expect(Set(try store.keys(rpID: AuthTestVector.rpID)) == [alice, bella])
        #expect(try store.keys(rpID: "other.example") == [other])
        #expect(try store.privateKey(for: alice) == alicePrivate.rawRepresentation)
        #expect(try store.privateKey(for: bella) == bellaPrivate.rawRepresentation)

        var committed = alice
        committed.isPending = false
        try store.update(committed)
        #expect(Set(try store.keys(rpID: AuthTestVector.rpID)) == [committed, bella])
        #expect(try store.privateKey(for: committed) == alicePrivate.rawRepresentation, "the secret stays")

        try store.delete(bella)
        try store.delete(bella) // gone already: not an error
        #expect(try store.keys(rpID: AuthTestVector.rpID) == [committed])
        #expect(throws: PasskeyError.unknownKey) { try store.privateKey(for: bella) }
        #expect(throws: PasskeyError.unknownKey) { try store.update(bella) }
    }

    @Test(.enabled(if: loginKeychainWorks, "the login keychain does not take items from the test runner"))
    func aDamagedItemIsSkipped() throws {
        let store = Self.loginKeychainStore()
        defer { Self.deleteAll(store) }
        let (key, privateKey) = try Self.key()
        try store.add(key, privateKey: privateKey.rawRepresentation)
        var damaged = store.itemQuery(Data(repeating: 5, count: 32))
        damaged[kSecAttrSynchronizable as String] = false
        damaged[kSecAttrGeneric as String] = Data("{\"v\":1}".utf8)
        damaged[kSecValueData as String] = Data(count: 32)
        #expect(SecItemAdd(damaged as CFDictionary, nil) == errSecSuccess)

        #expect(try store.keys(rpID: AuthTestVector.rpID) == [key])
    }

    @Test(.enabled(if: loginKeychainWorks, "the login keychain does not take items from the test runner"))
    func theAuthenticatorWorksOnTheKeychain() async throws {
        let store = Self.loginKeychainStore()
        defer { Self.deleteAll(store) }
        let authenticator = try AuthTestVector.authenticator(store: store, key: { P256.Signing.PrivateKey() })

        let registration = try await authenticator.register(options: AuthTestVector.creationOptions(),
                                                            reason: "Connect")
        try authenticator.commit(registration.key)
        let assertion = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        #expect(assertion.key.credentialID == registration.key.credentialID)
        #expect(!assertion.key.isPending)

        let publicKey = try P256.Signing.PrivateKey(rawRepresentation: try store.privateKey(for: assertion.key))
            .publicKey
        let response = try #require(try AuthTestVector.object(assertion.credential)["response"] as? [String: Any])
        let signed = try AuthTestVector.bytes(response["authenticatorData"])
            + Data(SHA256.hash(data: try AuthTestVector.bytes(response["clientDataJSON"])))
        let signature = try P256.Signing.ECDSASignature(derRepresentation: try AuthTestVector.bytes(response["signature"]))
        #expect(publicKey.isValidSignature(signature, for: signed))

        // A replacement, then its discard: the first key is all that is left.
        let replacement = try await authenticator.register(options: AuthTestVector.creationOptions(),
                                                           reason: "Connect")
        #expect(try store.keys(rpID: AuthTestVector.rpID).count == 2)
        try authenticator.discard(replacement.key)
        #expect(try store.keys(rpID: AuthTestVector.rpID).map(\.credentialID) == [registration.key.credentialID])
    }

    @Test(.enabled(if: loginKeychainWorks, "the login keychain does not take items from the test runner"))
    func everyKeyIsListedAndOneOriginIsForgotten() throws {
        let store = Self.loginKeychainStore()
        defer { Self.deleteAll(store) }
        #expect(try store.allKeys().isEmpty)

        let (alice, alicePrivate) = try Self.key()
        let (bella, bellaPrivate) = try Self.key(user: "per_bella33333333333", pending: false)
        // The same RP ID served from another origin, and another hub altogether.
        let (sibling, siblingPrivate) = try Self.key(origin: "https://app.hub.example.org")
        let (other, otherPrivate) = try Self.key(rpID: "other.example", origin: "https://other.example")
        for (key, secret) in [(alice, alicePrivate), (bella, bellaPrivate), (sibling, siblingPrivate),
                              (other, otherPrivate)] {
            try store.add(key, privateKey: secret.rawRepresentation)
        }
        #expect(Set(try store.allKeys()) == [alice, bella, sibling, other])

        try store.deleteKeys(origin: try #require(HubOrigin(AuthTestVector.origin)))
        #expect(Set(try store.allKeys()) == [sibling, other])
        try store.deleteKeys(origin: try #require(HubOrigin(AuthTestVector.origin))) // nothing left: not an error
        #expect(Set(try store.allKeys()) == [sibling, other])
    }
}
