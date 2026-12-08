import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// The app-authenticator test vector (`docs/NATIVE.md` of the gatekeeper, "The app authenticator" and "The test
/// vector"): a registration and an assertion that the real `AppAuthenticator` makes from the fixed inputs.
///
/// - Every byte is checked against the layouts, assembled here independently from the inputs.
/// - `Tests/Fixtures/app-authenticator.json` is the gatekeeper's own vector, copied verbatim from its
///   `auth/testdata/app-authenticator.json`: every field but the randomized `signature` must be byte-identical to
///   ours, and the gatekeeper's signature must verify with the inputs' public key.
/// - With `HUBKIT_APP_AUTH_VECTOR_OUT=<path>`, `writesTheVectorForTheGatekeeper` writes our vector, in the same shape
///   and with our own signature, to that path; the gatekeeper's test verifies such a file through its real
///   `register/finish` and `login/finish` (`GK_APP_AUTH_VECTOR=<path> go test ./auth -run TestAppAuthenticatorVector`).
@Suite("App authenticator: the test vector")
struct AppAuthenticatorVectorTests {
    static let outputVariable = "HUBKIT_APP_AUTH_VECTOR_OUT"

    /// The gatekeeper's vector in the fixtures.
    static var gatekeeperVectorURL: URL {
        URL(fileURLWithPath: #filePath) // Tests/HubKitTests/Auth/<this file>
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Fixtures/app-authenticator.json")
    }

    /// The vector as the real `AppAuthenticator` builds it from the inputs (a fresh signature), in the file's shape.
    static func ownVector() async throws -> [String: Any] {
        let authenticator = try AuthTestVector.authenticator()
        let registration = try await authenticator.register(options: AuthTestVector.creationOptions(),
                                                            reason: "Connect this iPhone")
        try authenticator.commit(registration.key)
        let assertion = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")

        let registrationCredential = try AuthTestVector.object(registration.credential)
        let assertionCredential = try AuthTestVector.object(assertion.credential)
        let registrationResponse = try #require(registrationCredential["response"] as? [String: Any])
        let assertionResponse = try #require(assertionCredential["response"] as? [String: Any])
        let attestationObject = try #require(registrationResponse["attestationObject"] as? String)
        return [
            "version": 1,
            "rp_id": AuthTestVector.rpID,
            "origin": AuthTestVector.origin,
            "aaguid": AuthTestVector.aaguid,
            "user_handle": AuthTestVector.userHandle,
            "private_key": AuthTestVector.privateKeyHex,
            "public_key": ["x": AuthTestVector.xHex, "y": AuthTestVector.yHex],
            "credential_id": try #require(registrationCredential["id"] as? String),
            "registration": [
                "challenge": AuthTestVector.registrationChallenge,
                "client_data_json": try #require(registrationResponse["clientDataJSON"] as? String),
                "authenticator_data": WebAuthnWire.base64URL(try authenticatorData(ofAttestation: attestationObject)),
                "attestation_object": attestationObject,
                "credential": registrationCredential,
            ] as [String: Any],
            "assertion": [
                "challenge": AuthTestVector.assertionChallenge,
                "client_data_json": try #require(assertionResponse["clientDataJSON"] as? String),
                "authenticator_data": try #require(assertionResponse["authenticatorData"] as? String),
                "signature": try #require(assertionResponse["signature"] as? String),
                "credential": assertionCredential,
            ] as [String: Any],
        ]
    }

    /// The `authenticatorData` inside an attestation object of the pinned form (`fmt`, `attStmt`, `authData`).
    static func authenticatorData(ofAttestation base64url: String) throws -> Data {
        let object = [UInt8](try #require(WebAuthnWire.decodeBase64URL(base64url)))
        let head: [UInt8] = [0xA3, 0x63] + Array("fmt".utf8) + [0x64] + Array("none".utf8) + [0x67]
            + Array("attStmt".utf8) + [0xA0, 0x68] + Array("authData".utf8) + [0x58, 0xA4]
        try #require(object.count == head.count + 164 && Array(object.prefix(head.count)) == head)
        return Data(object.dropFirst(head.count))
    }

    // MARK: The inputs

    @Test func theInputsAreOneKeyAndTheAppsAAGUID() {
        let key = AuthTestVector.privateKey
        #expect(key.publicKey.x963Representation == AuthTestVector.uncompressedPublicKey)
        #expect(AppAuthenticator.familyHubAAGUID == UUID(uuidString: AuthTestVector.aaguid))
    }

    // MARK: Every byte, against the layouts

    @Test func theCredentialIDIsTheHashOfTheUncompressedKey() async throws {
        let vector = try await Self.ownVector()
        let expected = Data(SHA256.hash(data: AuthTestVector.uncompressedPublicKey))
        #expect(vector["credential_id"] as? String == WebAuthnWire.base64URL(expected))
        #expect(expected.count == 32)
    }

    @Test func theRegistrationFollowsTheLayout() async throws {
        let vector = try await Self.ownVector()
        let registration = try #require(vector["registration"] as? [String: Any])
        let credential = try #require(registration["credential"] as? [String: Any])
        let response = try #require(credential["response"] as? [String: Any])
        let credentialID = Data(SHA256.hash(data: AuthTestVector.uncompressedPublicKey))
        let x = AuthTestVector.hex(AuthTestVector.xHex)
        let y = AuthTestVector.hex(AuthTestVector.yHex)

        // clientDataJSON: these members, this order, no white space.
        let clientData = try AuthTestVector.bytes(response["clientDataJSON"])
        #expect(String(decoding: clientData, as: UTF8.self)
            == #"{"type":"webauthn.create","challenge":"4k7-hZC46Gwx9KcpAiGMbqaalGnH2Djeo-2vhZag7rE","#
            + #""origin":"https://hub.example.org","crossOrigin":false}"#)

        // The COSE_Key: 77 bytes, EC2 P-256 ES256, CTAP2 canonical order.
        let cose = Data([0xA5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21, 0x58, 0x20]) + x + Data([0x22, 0x58, 0x20]) + y
        #expect(cose.count == 77)

        // authenticatorData: 164 bytes.
        let attestationText = try #require(response["attestationObject"] as? String)
        let data = [UInt8](try Self.authenticatorData(ofAttestation: attestationText))
        #expect(data.count == 164)
        #expect(Data(data[0..<32]) == Data(SHA256.hash(data: Data("hub.example.org".utf8))))
        #expect(data[32] == 0x45)
        #expect(data[32] & 0x01 != 0, "UP")
        #expect(data[32] & 0x04 != 0, "UV")
        #expect(data[32] & 0x40 != 0, "AT")
        #expect(data[32] & 0x08 == 0, "BE")
        #expect(data[32] & 0x10 == 0, "BS")
        #expect(data[32] & 0x80 == 0, "ED")
        #expect(data[33..<37].allSatisfy { $0 == 0 }, "sign count 0")
        #expect(Data(data[37..<53]) == AuthTestVector.hex("ea9ba5e2db214c93aa9f5bff64a5b17f"), "AAGUID")
        #expect(Array(data[53..<55]) == [0x00, 0x20], "credential id length")
        #expect(Data(data[55..<87]) == credentialID)
        #expect(Data(data[87..<164]) == cose)

        // attestationObject: 194 bytes.
        let attestation = [UInt8](try #require(WebAuthnWire.decodeBase64URL(attestationText)))
        #expect(attestation.count == 194)
        let head: [UInt8] = [0xA3, 0x63, 0x66, 0x6D, 0x74, 0x64, 0x6E, 0x6F, 0x6E, 0x65,
                             0x67, 0x61, 0x74, 0x74, 0x53, 0x74, 0x6D, 0x74, 0xA0,
                             0x68, 0x61, 0x75, 0x74, 0x68, 0x44, 0x61, 0x74, 0x61, 0x58, 0xA4]
        #expect(Array(attestation.prefix(30)) == head)

        // The credential.
        #expect(credential["id"] as? String == WebAuthnWire.base64URL(credentialID))
        #expect(credential["rawId"] as? String == WebAuthnWire.base64URL(credentialID))
        #expect(credential["type"] as? String == "public-key")
        #expect(credential["authenticatorAttachment"] as? String == "platform")
        #expect((credential["clientExtensionResults"] as? [String: Any])?.isEmpty == true)
        #expect(response["transports"] as? [String] == ["internal"])
        #expect(Set(credential.keys) == ["id", "rawId", "type", "authenticatorAttachment", "clientExtensionResults",
                                         "response"])
        #expect(Set(response.keys) == ["clientDataJSON", "attestationObject", "transports"])
    }

    @Test func theAssertionFollowsTheLayoutAndItsSignatureVerifies() async throws {
        let vector = try await Self.ownVector()
        let assertion = try #require(vector["assertion"] as? [String: Any])
        let credential = try #require(assertion["credential"] as? [String: Any])
        let response = try #require(credential["response"] as? [String: Any])

        let clientData = try AuthTestVector.bytes(response["clientDataJSON"])
        #expect(String(decoding: clientData, as: UTF8.self)
            == #"{"type":"webauthn.get","challenge":"KOpOJaKgPdq5xFZgAOp-AbNwAzqodTp2N-nVXto-0OE","#
            + #""origin":"https://hub.example.org","crossOrigin":false}"#)

        let authenticatorData = try AuthTestVector.bytes(response["authenticatorData"])
        #expect(authenticatorData == Data(SHA256.hash(data: Data("hub.example.org".utf8))) + Data([0x05, 0, 0, 0, 0]))
        #expect(authenticatorData.count == 37)

        #expect(response["userHandle"] as? String == "cGVyX2FsaWNlMjIyMjIyMjIyMjI")
        #expect(credential["id"] as? String == vector["credential_id"] as? String)
        #expect(credential["rawId"] as? String == vector["credential_id"] as? String)
        #expect(credential["type"] as? String == "public-key")
        #expect(credential["authenticatorAttachment"] as? String == "platform")
        #expect((credential["clientExtensionResults"] as? [String: Any])?.isEmpty == true)
        #expect(Set(response.keys) == ["clientDataJSON", "authenticatorData", "signature", "userHandle"])

        let signature = try AuthTestVector.bytes(response["signature"])
        #expect(isCanonicalDERSignature(signature))
        let ecdsa = try P256.Signing.ECDSASignature(derRepresentation: signature)
        let signed = authenticatorData + Data(SHA256.hash(data: clientData))
        #expect(AuthTestVector.privateKey.publicKey.isValidSignature(ecdsa, for: signed))
        #expect(!AuthTestVector.privateKey.publicKey.isValidSignature(ecdsa, for: signed + Data([0])))
    }

    @Test func cryptoKitSignaturesAreCanonicalDER() throws {
        for round in 0..<1000 {
            let key = P256.Signing.PrivateKey()
            let message = Data("round \(round)".utf8)
            let signature = try key.signature(for: message).derRepresentation
            #expect(isCanonicalDERSignature(signature), "round \(round)")
        }
    }

    // MARK: The gatekeeper's vector

    @Test func everyFieldButTheSignatureMatchesTheGatekeepersVector() async throws {
        let file = try AuthTestVector.object(try Data(contentsOf: Self.gatekeeperVectorURL))
        let own = try await Self.ownVector()
        try Self.expectSameDeterministicFields(file, own)
    }

    @Test func theGatekeepersSignatureVerifies() throws {
        let file = try AuthTestVector.object(try Data(contentsOf: Self.gatekeeperVectorURL))
        try Self.expectValidSignature(file)
    }

    /// The comparison is not blind: one changed byte, one extra member or a missing one is a difference.
    @Test func theComparisonSeesADifference() async throws {
        let registration = try #require(try await Self.ownVector()["registration"] as? [String: Any])
        let credential = try #require(registration["credential"] as? [String: Any])
        #expect(Self.sameJSON(credential, credential))

        var response = try #require(credential["response"] as? [String: Any])
        let clientData = try AuthTestVector.bytes(response["clientDataJSON"])
        response["clientDataJSON"] = WebAuthnWire.base64URL(clientData.dropLast() + Data([clientData.last! ^ 1]))
        var changed = credential
        changed["response"] = response
        #expect(!Self.sameJSON(credential, changed))

        changed = credential
        changed["publicKeyAlgorithm"] = -7
        #expect(!Self.sameJSON(credential, changed))
        changed = credential
        changed["clientExtensionResults"] = nil
        #expect(!Self.sameJSON(credential, changed))
        #expect(!Self.sameJSON(nil, credential))
    }

    /// Our own file passes the checks the gatekeeper's file passes, so its shape is the one the gatekeeper reads.
    @Test func ourVectorPassesTheSameChecks() async throws {
        let written = try JSONSerialization.data(withJSONObject: try await Self.ownVector(),
                                                 options: [.sortedKeys, .withoutEscapingSlashes])
        let own = try AuthTestVector.object(written)
        let file = try AuthTestVector.object(try Data(contentsOf: Self.gatekeeperVectorURL))
        try Self.expectSameDeterministicFields(file, own)
        try Self.expectValidSignature(own)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment[outputVariable] != nil,
                   "set HUBKIT_APP_AUTH_VECTOR_OUT=<path> to write the vector for the gatekeeper"))
    func writesTheVectorForTheGatekeeper() async throws {
        let path = try #require(ProcessInfo.processInfo.environment[Self.outputVariable])
        let data = try JSONSerialization.data(withJSONObject: try await Self.ownVector(),
                                              options: [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes])
        try (data + Data("\n".utf8)).write(to: URL(fileURLWithPath: path), options: .atomic)
        try Self.expectValidSignature(try AuthTestVector.object(try Data(contentsOf: URL(fileURLWithPath: path))))
    }

    /// Every field but the signature: the top level, the registration whole, the assertion without `signature`.
    static func expectSameDeterministicFields(_ theirs: [String: Any], _ ours: [String: Any]) throws {
        for field in ["version", "rp_id", "origin", "aaguid", "user_handle", "private_key", "public_key",
                      "credential_id"] {
            #expect(sameJSON(theirs[field], ours[field]), "\(field)")
        }
        let theirRegistration = try #require(theirs["registration"] as? [String: Any])
        let ourRegistration = try #require(ours["registration"] as? [String: Any])
        #expect(Set(theirRegistration.keys) == Set(ourRegistration.keys))
        for field in ["challenge", "client_data_json", "authenticator_data", "attestation_object", "credential"] {
            #expect(sameJSON(theirRegistration[field], ourRegistration[field]), "registration.\(field)")
        }
        let theirAssertion = try #require(theirs["assertion"] as? [String: Any])
        let ourAssertion = try #require(ours["assertion"] as? [String: Any])
        #expect(Set(theirAssertion.keys) == Set(ourAssertion.keys))
        for field in ["challenge", "client_data_json", "authenticator_data"] {
            #expect(sameJSON(theirAssertion[field], ourAssertion[field]), "assertion.\(field)")
        }
        #expect(sameJSON(try withoutSignature(theirAssertion["credential"]), try withoutSignature(ourAssertion["credential"])),
                "assertion.credential, signature aside")
        #expect(Set(theirs.keys) == Set(ours.keys))
    }

    /// The vector's signature: the same in the credential, canonical DER, and valid for the inputs' public key over
    /// the vector's own `authenticatorData || SHA-256(clientDataJSON)`.
    static func expectValidSignature(_ vector: [String: Any]) throws {
        let assertion = try #require(vector["assertion"] as? [String: Any])
        let text = try #require(assertion["signature"] as? String)
        let response = try #require((assertion["credential"] as? [String: Any])?["response"] as? [String: Any])
        #expect(response["signature"] as? String == text)
        let signature = try #require(WebAuthnWire.decodeBase64URL(text))
        #expect(isCanonicalDERSignature(signature))
        let clientData = try AuthTestVector.bytes(assertion["client_data_json"])
        let authenticatorData = try AuthTestVector.bytes(assertion["authenticator_data"])
        let publicKey = try P256.Signing.PublicKey(x963Representation: AuthTestVector.uncompressedPublicKey)
        let ecdsa = try P256.Signing.ECDSASignature(derRepresentation: signature)
        #expect(publicKey.isValidSignature(ecdsa, for: authenticatorData + Data(SHA256.hash(data: clientData))))
    }

    static func withoutSignature(_ credential: Any?) throws -> [String: Any] {
        var credential = try #require(credential as? [String: Any])
        var response = try #require(credential["response"] as? [String: Any])
        #expect(response.removeValue(forKey: "signature") != nil)
        credential["response"] = response
        return credential
    }

    /// JSON values equal as values: member order aside, everything else exact.
    static func sameJSON(_ lhs: Any?, _ rhs: Any?) -> Bool {
        guard let lhs, let rhs else { return false }
        return (lhs as AnyObject).isEqual(rhs)
    }
}
