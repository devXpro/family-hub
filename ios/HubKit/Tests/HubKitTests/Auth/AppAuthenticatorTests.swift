import CryptoKit
import Foundation
@testable import HubKit
import Synchronization
import Testing

/// A clock the tests move by hand.
final class AuthTestClock: Sendable {
    private let current = Mutex(Date(timeIntervalSince1970: 1_800_000_000))

    func now() -> Date { current.withLock { $0 } }

    func advance(_ seconds: TimeInterval) {
        current.withLock { $0 += seconds }
    }
}

@Suite("App authenticator")
struct AppAuthenticatorTests {
    static let bella = Data("per_bella33333333333".utf8)

    /// An authenticator for the vector's hub that makes a fresh random key on every registration.
    static func authenticator(store: any AppKeyStore, verifier: any UserVerifier = AuthTestVerifier(),
                              clock: AuthTestClock = AuthTestClock()) throws -> AppAuthenticator {
        try AuthTestVector.authenticator(store: store, verifier: verifier, key: { P256.Signing.PrivateKey() },
                                         now: { clock.now() })
    }

    static func options(user: Data = AuthTestVector.userHandleBytes, name: String = "Alice",
                        exclude: [Data] = []) -> WebAuthnOptions {
        AuthTestVector.creationOptions { options in
            options["user"] = ["name": name, "displayName": name, "id": WebAuthnWire.base64URL(user)]
            if !exclude.isEmpty { options["excludeCredentials"] = AuthTestVector.descriptors(exclude) }
        }
    }

    static func publicKey(of key: AppKey, in store: any AppKeyStore) throws -> P256.Signing.PublicKey {
        try P256.Signing.PrivateKey(rawRepresentation: try store.privateKey(for: key)).publicKey
    }

    /// Checks an assertion credential's signature with the key's public key and returns its response.
    static func verifiedResponse(_ assertion: AppAuthenticator.Assertion,
                                 publicKey: P256.Signing.PublicKey) throws -> [String: Any] {
        let credential = try AuthTestVector.object(assertion.credential)
        let response = try #require(credential["response"] as? [String: Any])
        let clientData = try AuthTestVector.bytes(response["clientDataJSON"])
        let authenticatorData = try AuthTestVector.bytes(response["authenticatorData"])
        let signature = try P256.Signing.ECDSASignature(derRepresentation: try AuthTestVector.bytes(response["signature"]))
        #expect(publicKey.isValidSignature(signature, for: authenticatorData + Data(SHA256.hash(data: clientData))))
        #expect(credential["id"] as? String == WebAuthnWire.base64URL(assertion.key.credentialID))
        return response
    }

    // MARK: Registration

    @Test func registrationAsksFirstThenKeepsAPendingKey() async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        let verifier = AuthTestVerifier(log: log)
        let authenticator = try Self.authenticator(store: store, verifier: verifier)

        let registration = try await authenticator.register(options: Self.options(), reason: "Connect this iPhone")

        #expect(verifier.reasons == ["Connect this iPhone"])
        #expect(log.all == ["verify", "add"])
        let key = registration.key
        #expect(store.keys(rpID: AuthTestVector.rpID) == [key])
        #expect(key.isPending)
        #expect(key.rpID == AuthTestVector.rpID)
        #expect(key.origin.string == AuthTestVector.origin)
        #expect(key.userHandle == AuthTestVector.userHandleBytes)
        #expect(key.userName == "Alice")
        #expect(key.userDisplayName == "Alice")
        // The credential id is the hash of the kept key's public key, and the credential carries it.
        let publicKey = try Self.publicKey(of: key, in: store)
        #expect(key.credentialID == Data(SHA256.hash(data: publicKey.x963Representation)))
        let credential = try AuthTestVector.object(registration.credential)
        #expect(credential["id"] as? String == WebAuthnWire.base64URL(key.credentialID))
    }

    @Test(arguments: [
        ("another RP ID", { @Sendable (options: inout [String: Any]) in options["rp"] = ["name": "x", "id": "evil.example"] },
         PasskeyError.wrongRelyingParty),
        ("the parent domain as RP ID", { options in options["rp"] = ["name": "x", "id": "example.org"] },
         .wrongRelyingParty),
        ("no RP ID", { options in options["rp"] = ["name": "x"] }, .wrongRelyingParty),
        ("no ES256", { options in options["pubKeyCredParams"] = [["type": "public-key", "alg": -257]] },
         .unsupportedAlgorithm),
        ("no parameters", { options in options["pubKeyCredParams"] = nil }, .unsupportedAlgorithm),
        ("ES256 of another type", { options in options["pubKeyCredParams"] = [["type": "other", "alg": -7]] },
         .unsupportedAlgorithm),
        ("a short challenge", { options in options["challenge"] = WebAuthnWire.base64URL(Data(count: 15)) },
         .invalidOptions),
        ("a padded challenge", { options in options["challenge"] = AuthTestVector.registrationChallenge + "=" },
         .invalidOptions),
        ("a base64 challenge", { options in options["challenge"] = "4k7+hZC46Gwx9KcpAiGMbqaalGnH2Djeo/2vhZag7rE" },
         .invalidOptions),
        ("no challenge", { options in options["challenge"] = nil }, .invalidOptions),
        ("an empty user id", { options in options["user"] = ["name": "A", "displayName": "A", "id": ""] },
         .invalidOptions),
        ("a user id of 65 bytes", { options in
            options["user"] = ["name": "A", "displayName": "A", "id": WebAuthnWire.base64URL(Data(count: 65))]
        }, .invalidOptions),
        ("a user id that is not base64url", { options in options["user"] = ["name": "A", "id": "per_alice+2"] },
         .invalidOptions),
        ("an excluded id that is not base64url", { options in
            options["excludeCredentials"] = [["type": "public-key", "id": "a+b/c"]]
        }, .invalidOptions),
    ] as [(String, @Sendable (inout [String: Any]) -> Void, PasskeyError)])
    func registrationRefusesBeforeAsking(_ name: String, change: @Sendable (inout [String: Any]) -> Void,
                                         expected: PasskeyError) async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        await #expect(throws: expected, "\(name)") {
            try await authenticator.register(options: AuthTestVector.creationOptions(change), reason: "Connect")
        }
        #expect(log.all.isEmpty, "\(name): nobody asked, nothing kept")
    }

    @Test func registrationRefusesOptionsThatAreNotJSON() async throws {
        let authenticator = try Self.authenticator(store: InMemoryAppKeyStore())
        await #expect(throws: PasskeyError.invalidOptions) {
            try await authenticator.register(options: WebAuthnOptions(json: Data("<html>".utf8)), reason: "Connect")
        }
    }

    @Test func anExcludedKeyWeHoldMeansAlreadyConnected() async throws {
        let store = InMemoryAppKeyStore()
        let log = AuthTestLog()
        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        let first = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(first.key)

        let other = Data(repeating: 7, count: 32)
        await #expect(throws: PasskeyError.alreadyRegistered) {
            try await authenticator.register(options: Self.options(exclude: [other, first.key.credentialID]),
                                             reason: "Connect")
        }
        #expect(log.all == ["verify"], "asked only for the first registration")
        #expect(store.keys(rpID: AuthTestVector.rpID).count == 1)

        // Excluded ids that are not ours do not stop a registration.
        let second = try await authenticator.register(options: Self.options(user: Self.bella, name: "Bella",
                                                                             exclude: [other]), reason: "Connect")
        #expect(second.key.userHandle == Self.bella)
    }

    @Test func aFailedGateKeepsNothing() async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        for failure in [PasskeyError.cancelled, .userVerificationFailed, .userVerificationUnavailable] {
            let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(failing: failure,
                                                                                                 log: log))
            await #expect(throws: failure) {
                try await authenticator.register(options: Self.options(), reason: "Connect")
            }
        }
        #expect(log.all == ["verify", "verify", "verify"])
        #expect(store.keys(rpID: AuthTestVector.rpID).isEmpty)
    }

    // MARK: The key-replacement rule

    @Test func aNewKeyForThePersonReplacesTheOldOneOnlyOnCommit() async throws {
        let store = InMemoryAppKeyStore()
        let clock = AuthTestClock()
        let authenticator = try Self.authenticator(store: store, clock: clock)
        let old = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(old.key)
        clock.advance(60)

        // A recovery: the hub excludes nothing, so a new key is made next to the old one, pending.
        let new = try await authenticator.register(options: Self.options(), reason: "Restore access")
        var kept = store.keys(rpID: AuthTestVector.rpID)
        #expect(kept.count == 2)
        #expect(kept.first { $0.credentialID == old.key.credentialID }?.isPending == false)
        #expect(kept.first { $0.credentialID == new.key.credentialID }?.isPending == true)

        // Until then sign-in prefers the newer key.
        let candidates = try authenticator.signInCandidates(options: AuthTestVector.requestOptions())
        #expect(candidates.map(\.credentialID) == [new.key.credentialID])

        try authenticator.commit(new.key)
        kept = store.keys(rpID: AuthTestVector.rpID)
        #expect(kept.map(\.credentialID) == [new.key.credentialID])
        #expect(kept.first?.isPending == false)
    }

    @Test func discardDeletesTheNewKeyAndKeepsTheOld() async throws {
        let store = InMemoryAppKeyStore()
        let clock = AuthTestClock()
        let authenticator = try Self.authenticator(store: store, clock: clock)
        let old = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(old.key)
        clock.advance(60)
        let new = try await authenticator.register(options: Self.options(), reason: "Connect")

        try authenticator.discard(new.key)

        let kept = store.keys(rpID: AuthTestVector.rpID)
        #expect(kept.map(\.credentialID) == [old.key.credentialID])
        #expect(kept.first?.isPending == false)
        let assertion = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        #expect(assertion.key.credentialID == old.key.credentialID)
    }

    @Test func commitKeepsOtherPeoplesKeys() async throws {
        let store = InMemoryAppKeyStore()
        let authenticator = try Self.authenticator(store: store)
        let alice = try await authenticator.register(options: Self.options(), reason: "Connect")
        let bella = try await authenticator.register(options: Self.options(user: Self.bella, name: "Bella"),
                                                     reason: "Connect")
        try authenticator.commit(alice.key)
        try authenticator.commit(bella.key)
        #expect(Set(store.keys(rpID: AuthTestVector.rpID).map(\.credentialID))
            == [alice.key.credentialID, bella.key.credentialID])
        #expect(store.keys(rpID: AuthTestVector.rpID).allSatisfy { !$0.isPending })
    }

    /// The same person's key for another origin under the same RP ID is never deleted by a commit here (and a commit
    /// there never deletes this one): a key's identity is (origin, RP ID, user handle).
    @Test func commitDeletesOnlyKeysOfItsOwnOrigin() async throws {
        let store = InMemoryAppKeyStore()
        let real = try Self.authenticator(store: store)
        let first = try await real.register(options: Self.options(), reason: "Connect")
        try real.commit(first.key)

        // Another origin under the same RP ID, with the same user handle in its options.
        let sibling = try AppAuthenticator(
            relyingParty: AppAuthenticator.RelyingParty(id: AuthTestVector.rpID,
                                                        origin: try #require(HubOrigin("https://app.hub.example.org"))),
            store: store, verifier: AuthTestVerifier())
        let other = try await sibling.register(options: Self.options(), reason: "Connect")
        try sibling.commit(other.key)
        #expect(Set(store.keys(rpID: AuthTestVector.rpID).map(\.credentialID))
            == [first.key.credentialID, other.key.credentialID], "both origins keep their key")

        // The replacement rule still works inside one origin.
        let again = try await real.register(options: Self.options(), reason: "Connect")
        try real.commit(again.key)
        #expect(Set(store.keys(rpID: AuthTestVector.rpID).map(\.credentialID))
            == [again.key.credentialID, other.key.credentialID])

        // Neither authenticator can commit or discard the other origin's key.
        #expect(throws: PasskeyError.unknownKey) { try real.commit(other.key) }
        #expect(throws: PasskeyError.unknownKey) { try sibling.discard(again.key) }
    }

    @Test func anExcludedKeyOfAnotherOriginDoesNotMeanAlreadyConnected() async throws {
        let store = InMemoryAppKeyStore()
        let real = try Self.authenticator(store: store)
        let first = try await real.register(options: Self.options(), reason: "Connect")
        try real.commit(first.key)
        let sibling = try AppAuthenticator(
            relyingParty: AppAuthenticator.RelyingParty(id: AuthTestVector.rpID,
                                                        origin: try #require(HubOrigin("https://app.hub.example.org"))),
            store: store, verifier: AuthTestVerifier())
        let other = try await sibling.register(options: Self.options(exclude: [first.key.credentialID]),
                                               reason: "Connect")
        #expect(other.key.credentialID != first.key.credentialID)
    }

    @Test func commitAndDiscardRefuseKeysTheyDoNotHold() async throws {
        let store = InMemoryAppKeyStore()
        let authenticator = try Self.authenticator(store: store)
        let registration = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(registration.key)
        try authenticator.commit(registration.key) // again: nothing changes

        #expect(throws: PasskeyError.keyNotPending) { try authenticator.discard(registration.key) }
        let stranger = AppKey(credentialID: Data(repeating: 1, count: 32), rpID: AuthTestVector.rpID,
                              origin: registration.key.origin, userHandle: Self.bella, userName: "Bella",
                              userDisplayName: "Bella", createdAt: Date(), isPending: true)
        #expect(throws: PasskeyError.unknownKey) { try authenticator.commit(stranger) }
        #expect(throws: PasskeyError.unknownKey) { try authenticator.discard(stranger) }

        // A key of another hub is never touched through this one.
        let otherHub = try AppAuthenticator(
            relyingParty: AppAuthenticator.RelyingParty(id: "other.example", origin: try #require(
                HubOrigin("https://other.example"))),
            store: store, verifier: AuthTestVerifier())
        #expect(throws: PasskeyError.unknownKey) { try otherHub.commit(registration.key) }
        #expect(throws: PasskeyError.unknownKey) { try otherHub.discard(registration.key) }
        #expect(store.keys(rpID: AuthTestVector.rpID).count == 1)
    }

    // MARK: Assertion

    @Test func aDiscoverableSignInAsksThenSigns() async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        let verifier = AuthTestVerifier(log: log)
        let authenticator = try Self.authenticator(store: store, verifier: verifier)
        let registration = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(registration.key)
        let publicKey = try Self.publicKey(of: registration.key, in: store.inner) // the inner store logs nothing

        for options in [AuthTestVector.requestOptions(), AuthTestVector.requestOptions { $0["rpId"] = nil }] {
            let assertion = try await authenticator.assert(options: options, reason: "Sign in to the hub")
            let response = try Self.verifiedResponse(assertion, publicKey: publicKey)
            #expect(response["userHandle"] as? String == WebAuthnWire.base64URL(AuthTestVector.userHandleBytes))
            let flags = try AuthTestVector.bytes(response["authenticatorData"])[32]
            #expect(flags == 0x05)
        }
        #expect(verifier.reasons == ["Connect", "Sign in to the hub", "Sign in to the hub"])
        #expect(log.all == ["verify", "add", "update", "verify", "privateKey", "verify", "privateKey"])
    }

    @Test func aStepUpSignsOnlyWithAListedKey() async throws {
        let store = InMemoryAppKeyStore()
        let log = AuthTestLog()
        let verifier = AuthTestVerifier(log: log)
        let authenticator = try Self.authenticator(store: store, verifier: verifier)
        let alice = try await authenticator.register(options: Self.options(), reason: "Connect")
        let bella = try await authenticator.register(options: Self.options(user: Self.bella, name: "Bella"),
                                                     reason: "Connect")
        try authenticator.commit(alice.key)
        try authenticator.commit(bella.key)
        let other = Data(repeating: 9, count: 32)

        // Bella's passkeys are listed: her key signs, nobody is asked to choose.
        let listed = AuthTestVector.requestOptions {
            $0["allowCredentials"] = AuthTestVector.descriptors([other, bella.key.credentialID])
        }
        let assertion = try await authenticator.assert(options: listed, reason: "Confirm it is you")
        #expect(assertion.key.credentialID == bella.key.credentialID)
        let response = try Self.verifiedResponse(assertion, publicKey: try Self.publicKey(of: bella.key, in: store))
        #expect(response["userHandle"] as? String == WebAuthnWire.base64URL(Self.bella))

        // None of ours listed: no key of this server, and nobody is asked.
        let before = log.all.count
        let unlisted = AuthTestVector.requestOptions { $0["allowCredentials"] = AuthTestVector.descriptors([other]) }
        await #expect(throws: PasskeyError.noKeyForThisServer) {
            try await authenticator.assert(options: unlisted, reason: "Confirm it is you")
        }
        #expect(throws: PasskeyError.noKeyForThisServer) { try authenticator.signInCandidates(options: unlisted) }
        // A key passed by hand that the options do not list is refused the same way.
        await #expect(throws: PasskeyError.noKeyForThisServer) {
            try await authenticator.assert(options: listed, key: alice.key, reason: "Confirm it is you")
        }
        #expect(log.all.count == before)
    }

    @Test func severalPeopleMeansTheCallerChooses() async throws {
        let store = InMemoryAppKeyStore()
        let log = AuthTestLog()
        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        let bella = try await authenticator.register(options: Self.options(user: Self.bella, name: "Bella"),
                                                     reason: "Connect")
        let alice = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(alice.key)
        try authenticator.commit(bella.key)
        let asked = log.all.count

        let candidates = try authenticator.signInCandidates(options: AuthTestVector.requestOptions())
        #expect(candidates.map(\.userName) == ["Alice", "Bella"])
        await #expect(throws: PasskeyError.accountChoiceRequired) {
            try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        }
        #expect(log.all.count == asked, "nobody asked before the choice")

        let assertion = try await authenticator.assert(options: AuthTestVector.requestOptions(), key: candidates[1],
                                                       reason: "Sign in")
        #expect(assertion.key.userHandle == Self.bella)
        let response = try Self.verifiedResponse(assertion, publicKey: try Self.publicKey(of: bella.key, in: store))
        #expect(response["userHandle"] as? String == WebAuthnWire.base64URL(Self.bella))
    }

    @Test func noKeyOfThisServerAsksNobody() async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        await #expect(throws: PasskeyError.noKeyForThisServer) {
            try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        }

        // A key of another hub is not this hub's.
        let otherHub = try Self.otherHub(store: store, log: log)
        let registration = try await otherHub.register(options: AuthTestVector.creationOptions {
            $0["rp"] = ["name": "Other", "id": "other.example"]
        }, reason: "Connect")
        try otherHub.commit(registration.key)
        let asked = log.all.filter { $0 == "verify" }.count
        await #expect(throws: PasskeyError.noKeyForThisServer) {
            try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        }
        await #expect(throws: PasskeyError.noKeyForThisServer) {
            try await authenticator.assert(options: AuthTestVector.requestOptions(), key: registration.key,
                                           reason: "Sign in")
        }
        #expect(log.all.filter { $0 == "verify" }.count == asked)
        #expect(!log.all.contains("privateKey"))
    }

    static func otherHub(store: any AppKeyStore, log: AuthTestLog) throws -> AppAuthenticator {
        try AppAuthenticator(relyingParty: AppAuthenticator.RelyingParty(
                                 id: "other.example", origin: try #require(HubOrigin("https://other.example"))),
                             store: store, verifier: AuthTestVerifier(log: log))
    }

    @Test func aKeyMadeForAnotherOriginNeverSigns() async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        let registration = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(registration.key)

        // The same RP ID served from another origin (a subdomain): the key is not used there.
        let elsewhere = try AppAuthenticator(
            relyingParty: AppAuthenticator.RelyingParty(id: AuthTestVector.rpID,
                                                        origin: try #require(HubOrigin("https://app.hub.example.org"))),
            store: store, verifier: AuthTestVerifier(log: log))
        let asked = log.all
        await #expect(throws: PasskeyError.originMismatch) {
            try await elsewhere.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        }
        await #expect(throws: PasskeyError.originMismatch) {
            try await elsewhere.assert(options: AuthTestVector.requestOptions(), key: registration.key,
                                       reason: "Sign in")
        }
        let listed = AuthTestVector.requestOptions {
            $0["allowCredentials"] = AuthTestVector.descriptors([registration.key.credentialID])
        }
        await #expect(throws: PasskeyError.originMismatch) {
            try await elsewhere.assert(options: listed, reason: "Sign in")
        }
        #expect(throws: PasskeyError.originMismatch) { try elsewhere.signInCandidates(options: listed) }
        #expect(log.all == asked, "nobody asked, no private key read")

        // Its own origin still signs.
        let assertion = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        #expect(assertion.key.credentialID == registration.key.credentialID)
    }

    @Test func optionsForAnotherRPIDAreRefused() async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        let registration = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(registration.key)
        let asked = log.all

        for rpID in ["evil.example", "example.org", "app.hub.example.org", "HUB.EXAMPLE.ORG", ""] {
            let options = AuthTestVector.requestOptions { $0["rpId"] = rpID }
            await #expect(throws: PasskeyError.wrongRelyingParty, "\(rpID)") {
                try await authenticator.assert(options: options, reason: "Sign in")
            }
        }
        await #expect(throws: PasskeyError.invalidOptions) {
            try await authenticator.assert(options: AuthTestVector.requestOptions { $0["challenge"] = "short" },
                                           reason: "Sign in")
        }
        #expect(log.all == asked)
    }

    @Test func aFailedGateSignsNothing() async throws {
        let store = InMemoryAppKeyStore()
        let authenticator = try Self.authenticator(store: store)
        let registration = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(registration.key)

        let log = AuthTestLog()
        let logged = AuthTestKeyStore(log: log)
        try logged.inner.add(registration.key, privateKey: try store.privateKey(for: registration.key))
        let refusing = try Self.authenticator(store: logged, verifier: AuthTestVerifier(failing: .cancelled, log: log))
        await #expect(throws: PasskeyError.cancelled) {
            try await refusing.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        }
        #expect(log.all == ["verify"], "the private key is read only after the gate")
    }

    @Test func aKeyThatDoesNotMatchItsCredentialIDNeverSigns() async throws {
        let store = InMemoryAppKeyStore()
        let key = AppKey(credentialID: WebAuthnWire.credentialID(of: P256.Signing.PrivateKey().publicKey),
                         rpID: AuthTestVector.rpID, origin: try #require(HubOrigin(AuthTestVector.origin)),
                         userHandle: AuthTestVector.userHandleBytes, userName: "Alice", userDisplayName: "Alice",
                         createdAt: Date(), isPending: false)
        try store.add(key, privateKey: P256.Signing.PrivateKey().rawRepresentation)
        let authenticator = try Self.authenticator(store: store)
        await #expect(throws: PasskeyError.corruptKey) {
            try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        }

        let garbage = AppKey(credentialID: Data(repeating: 2, count: 32), rpID: AuthTestVector.rpID,
                             origin: key.origin, userHandle: Data("per_dana4444444444444".utf8), userName: "Dana",
                             userDisplayName: "Dana", createdAt: Date(), isPending: false)
        try store.add(garbage, privateKey: Data(repeating: 0, count: 32)) // not a P-256 scalar
        await #expect(throws: PasskeyError.corruptKey) {
            try await authenticator.assert(options: AuthTestVector.requestOptions(), key: garbage, reason: "Sign in")
        }
    }

    // MARK: A pending key at sign-in

    @Test func aSignInWithAPendingKeyCanCommitIt() async throws {
        let store = InMemoryAppKeyStore()
        let clock = AuthTestClock()
        let authenticator = try Self.authenticator(store: store, clock: clock)
        let old = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(old.key)
        clock.advance(60)
        let new = try await authenticator.register(options: Self.options(), reason: "Restore access")
        // The finish's answer was lost: neither commit nor discard. The next sign-in uses the newer key.

        let assertion = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        #expect(assertion.key.credentialID == new.key.credentialID)
        #expect(assertion.key.isPending)

        // The hub took it: commit, and the old key goes.
        try authenticator.commit(assertion.key)
        #expect(store.keys(rpID: AuthTestVector.rpID).map(\.credentialID) == [new.key.credentialID])
    }

    @Test func aRefusedPendingKeyIsDiscardedAndTheOldOneSignsAgain() async throws {
        let store = InMemoryAppKeyStore()
        let clock = AuthTestClock()
        let authenticator = try Self.authenticator(store: store, clock: clock)
        let old = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(old.key)
        clock.advance(60)
        _ = try await authenticator.register(options: Self.options(), reason: "Connect")

        let first = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        try authenticator.discard(first.key) // the hub answered `invalid`
        let second = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        #expect(second.key.credentialID == old.key.credentialID)
        #expect(!second.key.isPending)
    }

    // MARK: The relying party

    @Test(arguments: [
        ("hub.example.org", "https://hub.example.org"),
        ("example.org", "https://hub.example.org"),
        ("hub.example.org", "https://hub.example.org:8443"),
        ("xn--80ak6aa92e.com", "https://xn--80ak6aa92e.com"), // punycode stays punycode
    ])
    func aRelyingPartyIsAnRPIDAndAnOriginUnderIt(id: String, origin: String) throws {
        let relyingParty = try AppAuthenticator.RelyingParty(id: id, origin: try #require(HubOrigin(origin)))
        #expect(relyingParty.id == id)
        #expect(relyingParty.origin.string == origin)
    }

    @Test(arguments: [
        ("ample.org", "https://example.org"), // a suffix, but not on a label boundary
        ("hub.example.org", "https://example.org"), // the RP ID under the origin, not over it
        ("other.example", "https://hub.example.org"),
        ("HUB.EXAMPLE.ORG", "https://hub.example.org"),
        ("", "https://hub.example.org"),
        ("hub.example.org.", "https://hub.example.org"),
        ("192.168.1.10", "https://hub.example.org"),
        ("hub_1.example.org", "https://hub.example.org"),
        ("example", "https://hub.example"), // one label
        ("hub.exаmple.org", "https://hub.example.org"), // Cyrillic a
        ("hub.example.org", "https://xn--80ak6aa92e.com"),
    ])
    func aRelyingPartyIsRefusedWhenTheyDoNotFit(id: String, origin: String) throws {
        let parsed = try #require(HubOrigin(origin))
        #expect(throws: PasskeyError.invalidRelyingParty) {
            try AppAuthenticator.RelyingParty(id: id, origin: parsed)
        }
    }

    @Test func aRelyingPartyFromDiscoveryTakesThePublicURLVerbatim() throws {
        func document(_ publicURL: String, rpID: String = "hub.example.org") -> DiscoveryDocument {
            DiscoveryDocument(name: "Family Hub", version: "1.5.0", apiLevel: 1, gatekeeper: .init(
                nativeLevel: 1, publicURL: publicURL, rpID: rpID, csrfHeader: "X-Family-Hub", nativeSessions: true,
                deviceLinks: true, recovery: true))
        }
        let relyingParty = try AppAuthenticator.RelyingParty(discovery: document("https://hub.example.org"))
        #expect(relyingParty.id == "hub.example.org")
        #expect(relyingParty.origin.string == "https://hub.example.org")

        for publicURL in ["https://hub.example.org/", "https://Hub.Example.org", "https://hub.example.org:443",
                          "http://hub.example.org", "hub.example.org"] {
            #expect(throws: PasskeyError.invalidRelyingParty, "\(publicURL)") {
                try AppAuthenticator.RelyingParty(discovery: document(publicURL))
            }
        }
        #expect(throws: PasskeyError.invalidRelyingParty) {
            try AppAuthenticator.RelyingParty(discovery: document("https://hub.example.org", rpID: "evil.example"))
        }
    }

    // MARK: The gate

    @Test func localAuthenticationErrorsMapToPasskeyErrors() {
        #expect(DeviceOwnerVerifier.passkeyError(.userCancel) == .cancelled)
        #expect(DeviceOwnerVerifier.passkeyError(.appCancel) == .cancelled)
        #expect(DeviceOwnerVerifier.passkeyError(.systemCancel) == .cancelled)
        #expect(DeviceOwnerVerifier.passkeyError(.passcodeNotSet) == .userVerificationUnavailable)
        #expect(DeviceOwnerVerifier.passkeyError(.notInteractive) == .userVerificationUnavailable)
        #expect(DeviceOwnerVerifier.passkeyError(.authenticationFailed) == .userVerificationFailed)
        #expect(DeviceOwnerVerifier.passkeyError(.biometryLockout) == .userVerificationFailed)
    }

    @Test func anEmptyReasonIsRefusedBeforeAnyPrompt() async {
        await #expect(throws: PasskeyError.userVerificationFailed) {
            try await DeviceOwnerVerifier().verifyUser(reason: "")
        }
    }

    @Test func theKeysOfEveryHubAreListedNewestFirst() async throws {
        let log = AuthTestLog()
        let store = InMemoryAppKeyStore()
        #expect(try AppAuthenticator.allKeys(in: store).isEmpty)

        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        let first = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(first.key)
        let other = try Self.otherHub(store: store, log: log)
        let second = try await other.register(options: AuthTestVector.creationOptions {
            $0["rp"] = ["name": "Other", "id": "other.example"]
        }, reason: "Connect")

        let listed = try AppAuthenticator.allKeys(in: store)
        #expect(Set(listed.map(\.credentialID)) == [first.key.credentialID, second.key.credentialID])
        #expect(Set(listed.map(\.origin.string)) == [AuthTestVector.origin, "https://other.example"])
        #expect(listed.first { $0.credentialID == second.key.credentialID }?.isPending == true, "pending ones are listed")
        #expect(listed == listed.sorted { $0.createdAt > $1.createdAt })
    }

    @Test func forgettingAHubKeepsTheOthers() async throws {
        let log = AuthTestLog()
        let store = InMemoryAppKeyStore()
        let authenticator = try Self.authenticator(store: store, verifier: AuthTestVerifier(log: log))
        let first = try await authenticator.register(options: Self.options(), reason: "Connect")
        try authenticator.commit(first.key)
        _ = try await authenticator.register(options: Self.options(), reason: "Connect") // a pending replacement
        let other = try Self.otherHub(store: store, log: log)
        let kept = try await other.register(options: AuthTestVector.creationOptions {
            $0["rp"] = ["name": "Other", "id": "other.example"]
        }, reason: "Connect")
        #expect(store.allKeys().count == 3)

        try authenticator.forgetKeys()
        #expect(store.allKeys().map(\.credentialID) == [kept.key.credentialID])
        try authenticator.forgetKeys() // idempotent
        #expect(store.allKeys().count == 1)
    }
}
