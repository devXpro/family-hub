import CryptoKit
import Foundation
@testable import HubKit
import Synchronization
import Testing

/// The fixed inputs of the app-authenticator test vector (`docs/NATIVE.md` of the gatekeeper, "The test vector"):
/// the same as the gatekeeper's `auth/testdata/app-authenticator.json`. A test-only key, published on purpose: never
/// use it for anything else.
enum AuthTestVector {
    static let rpID = "hub.example.org"
    static let origin = "https://hub.example.org"
    static let aaguid = "ea9ba5e2-db21-4c93-aa9f-5bff64a5b17f"
    /// The ASCII bytes are the user handle; JSON carries their base64url.
    static let userHandle = "per_alice22222222222"
    static let privateKeyHex = "601c6a4cb529660475414edb32f2f04e670e2616f2130cf089716e05aa5ba278"
    static let xHex = "2816d0c36cd14defc1332f6663b42d7f66cf933ce9a513cefbad28951722f26c"
    static let yHex = "ea9fcbfee1289d1dbe824ab4bf63454935c00677bc84337f32d354dc3a935241"
    static let registrationChallenge = "4k7-hZC46Gwx9KcpAiGMbqaalGnH2Djeo-2vhZag7rE"
    static let assertionChallenge = "KOpOJaKgPdq5xFZgAOp-AbNwAzqodTp2N-nVXto-0OE"

    static var privateKey: P256.Signing.PrivateKey {
        // The inputs are a valid scalar (the vector tests check its public key).
        guard let key = try? P256.Signing.PrivateKey(rawRepresentation: hex(privateKeyHex)) else {
            preconditionFailure("the vector's private key")
        }
        return key
    }

    static var userHandleBytes: Data { Data(userHandle.utf8) }

    /// The uncompressed public key of the inputs: `0x04 || X || Y`.
    static var uncompressedPublicKey: Data { Data([0x04]) + hex(xHex) + hex(yHex) }

    static func relyingParty() throws -> AppAuthenticator.RelyingParty {
        try AppAuthenticator.RelyingParty(id: rpID, origin: try #require(HubOrigin(origin)))
    }

    /// An authenticator for the vector's hub, whose next key is the vector's key.
    static func authenticator(store: any AppKeyStore = InMemoryAppKeyStore(),
                              verifier: any UserVerifier = AuthTestVerifier(),
                              key: @escaping @Sendable () -> P256.Signing.PrivateKey = { privateKey },
                              now: @escaping @Sendable () -> Date = { Date(timeIntervalSince1970: 1_800_000_000) })
        throws -> AppAuthenticator {
        try AppAuthenticator(relyingParty: relyingParty(), store: store, verifier: verifier,
                             aaguid: AppAuthenticator.familyHubAAGUID, newPrivateKey: key, now: now)
    }

    /// `register/begin`'s options as the gatekeeper sends them (go-webauthn's creation options), changed by `change`.
    static func creationOptions(_ change: (inout [String: Any]) -> Void = { _ in }) -> WebAuthnOptions {
        var options: [String: Any] = [
            "rp": ["name": "Family Hub", "id": rpID],
            "user": ["name": "Alice", "displayName": "Alice", "id": WebAuthnWire.base64URL(userHandleBytes)],
            "challenge": registrationChallenge,
            "pubKeyCredParams": [["type": "public-key", "alg": -7], ["type": "public-key", "alg": -257]],
            "timeout": 300_000,
            "authenticatorSelection": ["requireResidentKey": true, "residentKey": "required",
                                       "userVerification": "required"],
            "attestation": "none",
        ]
        change(&options)
        return WebAuthnOptions(json: json(options))
    }

    /// `login/begin`'s options (go-webauthn's request options), changed by `change`.
    static func requestOptions(_ change: (inout [String: Any]) -> Void = { _ in }) -> WebAuthnOptions {
        var options: [String: Any] = [
            "challenge": assertionChallenge, "timeout": 300_000, "rpId": rpID, "userVerification": "required",
        ]
        change(&options)
        return WebAuthnOptions(json: json(options))
    }

    /// `allowCredentials` / `excludeCredentials` entries for credential ids.
    static func descriptors(_ ids: [Data]) -> [[String: Any]] {
        ids.map { ["type": "public-key", "id": WebAuthnWire.base64URL($0), "transports": ["internal", "hybrid"]] }
    }

    static func json(_ object: Any) -> Data {
        guard let data = try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys]) else {
            preconditionFailure("test JSON")
        }
        return data
    }

    static func object(_ data: Data) throws -> [String: Any] {
        let value = try JSONSerialization.jsonObject(with: data)
        return try #require(value as? [String: Any])
    }

    /// The bytes of a JSON value that must be a base64url string.
    static func bytes(_ value: Any?) throws -> Data {
        let text = try #require(value as? String)
        return try #require(WebAuthnWire.decodeBase64URL(text))
    }

    static func hex(_ text: String) -> Data {
        var data = Data()
        var index = text.startIndex
        while index < text.endIndex {
            let next = text.index(index, offsetBy: 2)
            guard let byte = UInt8(text[index..<next], radix: 16) else { preconditionFailure("hex") }
            data.append(byte)
            index = next
        }
        return data
    }

    static func hexString(_ data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }
}

/// What the fakes saw, in order: `verify` (the gate), and the store's `add`, `update`, `privateKey`, `delete`.
final class AuthTestLog: Sendable {
    private let events = Mutex<[String]>([])

    func append(_ event: String) {
        events.withLock { $0.append(event) }
    }

    var all: [String] { events.withLock { $0 } }
}

/// A fake Face ID gate: succeeds, or throws the error it was given; records the reasons it was shown.
final class AuthTestVerifier: UserVerifier {
    private let reasonsSeen = Mutex<[String]>([])
    private let failure: PasskeyError?
    private let log: AuthTestLog?

    init(failing failure: PasskeyError? = nil, log: AuthTestLog? = nil) {
        self.failure = failure
        self.log = log
    }

    var reasons: [String] { reasonsSeen.withLock { $0 } }

    func verifyUser(reason: String) async throws(PasskeyError) {
        log?.append("verify")
        reasonsSeen.withLock { $0.append(reason) }
        if let failure { throw failure }
    }
}

/// An in-memory store that logs what is done with it.
final class AuthTestKeyStore: AppKeyStore {
    let inner = InMemoryAppKeyStore()
    let log: AuthTestLog

    init(log: AuthTestLog = AuthTestLog()) {
        self.log = log
    }

    func keys(rpID: String) -> [AppKey] {
        inner.keys(rpID: rpID)
    }

    func allKeys() -> [AppKey] {
        inner.allKeys()
    }

    func add(_ key: AppKey, privateKey: Data) throws(PasskeyError) {
        log.append("add")
        try inner.add(key, privateKey: privateKey)
    }

    func update(_ key: AppKey) throws(PasskeyError) {
        log.append("update")
        try inner.update(key)
    }

    func privateKey(for key: AppKey) throws(PasskeyError) -> Data {
        log.append("privateKey")
        return try inner.privateKey(for: key)
    }

    func delete(_ key: AppKey) {
        log.append("delete")
        inner.delete(key)
    }
}

/// Whether a DER ECDSA signature is canonical: `SEQUENCE { INTEGER r, INTEGER s }` with short-form lengths and
/// minimal, positive integers. go-webauthn re-encodes a signature and compares.
func isCanonicalDERSignature(_ der: Data) -> Bool {
    let bytes = [UInt8](der)
    guard bytes.count >= 8, bytes[0] == 0x30, bytes[1] < 0x80, Int(bytes[1]) == bytes.count - 2 else { return false }
    var index = 2
    for _ in 0..<2 {
        guard index + 2 <= bytes.count, bytes[index] == 0x02 else { return false }
        let length = Int(bytes[index + 1])
        let start = index + 2
        guard (1...33).contains(length), start + length <= bytes.count else { return false }
        let integer = bytes[start..<(start + length)]
        if integer.first! & 0x80 != 0 { return false } // negative
        if length > 1, integer.first! == 0x00, integer[start + 1] & 0x80 == 0 { return false } // not minimal
        index = start + length
    }
    return index == bytes.count
}
