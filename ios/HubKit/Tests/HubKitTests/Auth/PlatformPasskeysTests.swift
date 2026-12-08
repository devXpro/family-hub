import AuthenticationServices
import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// The platform path without a real `ASAuthorization`: its options are read by the same code as the app
/// authenticator's, and its credential JSON is built from the platform's raw fields, given here as fakes.
@Suite("Platform passkeys")
struct PlatformPasskeysTests {
    @Test func aRegistrationOfRawFieldsIsTheCredentialJSON() throws {
        let fields = PlatformRegistration(credentialID: Data([0xFB, 0xFF, 0x01]),
                                          rawClientDataJSON: Data(#"{"type":"webauthn.create"}"#.utf8),
                                          rawAttestationObject: Data([0xA3, 0x63, 0x66, 0x6D, 0x74]))
        let credential = try AuthTestVector.object(try PlatformPasskeys.registrationCredential(fields))
        #expect(credential as NSDictionary == [
            "id": "-_8B",
            "rawId": "-_8B",
            "type": "public-key",
            "authenticatorAttachment": "platform",
            "clientExtensionResults": [String: Any](),
            "response": [
                "clientDataJSON": WebAuthnWire.base64URL(fields.rawClientDataJSON),
                "attestationObject": "o2NmbXQ",
                "transports": ["internal"],
            ] as [String: Any],
        ] as NSDictionary)
    }

    @Test func anAssertionOfRawFieldsIsTheCredentialJSON() throws {
        let fields = PlatformAssertion(credentialID: Data([0xFB, 0xFF, 0x01]),
                                       rawClientDataJSON: Data(#"{"type":"webauthn.get"}"#.utf8),
                                       rawAuthenticatorData: Data(repeating: 0xAB, count: 37),
                                       signature: Data([0x30, 0x06, 0x02, 0x01, 0x01, 0x02, 0x01, 0x01]),
                                       userID: Data("per_alice22222222222".utf8))
        let credential = try AuthTestVector.object(try PlatformPasskeys.assertionCredential(fields))
        #expect(credential as NSDictionary == [
            "id": "-_8B",
            "rawId": "-_8B",
            "type": "public-key",
            "authenticatorAttachment": "platform",
            "clientExtensionResults": [String: Any](),
            "response": [
                "clientDataJSON": WebAuthnWire.base64URL(fields.rawClientDataJSON),
                "authenticatorData": WebAuthnWire.base64URL(fields.rawAuthenticatorData),
                "signature": "MAYCAQECAQE",
                "userHandle": "cGVyX2FsaWNlMjIyMjIyMjIyMjI",
            ] as [String: Any],
        ] as NSDictionary)

        // Without a user id, userHandle is left out.
        let anonymous = PlatformAssertion(credentialID: fields.credentialID, rawClientDataJSON: fields.rawClientDataJSON,
                                          rawAuthenticatorData: fields.rawAuthenticatorData,
                                          signature: fields.signature, userID: Data())
        let response = try AuthTestVector.object(try PlatformPasskeys.assertionCredential(anonymous))["response"]
        #expect((response as? [String: Any])?["userHandle"] == nil)
    }

    /// The app authenticator's raw bytes, handed to the platform builders, give back the very same JSON: both paths
    /// send one credential format.
    @Test func bothPathsSendTheSameCredential() async throws {
        let authenticator = try AuthTestVector.authenticator()
        let registration = try await authenticator.register(options: AuthTestVector.creationOptions(),
                                                            reason: "Connect")
        try authenticator.commit(registration.key)
        let assertion = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")

        let registered = try #require(try AuthTestVector.object(registration.credential)["response"] as? [String: Any])
        let platformRegistration = try PlatformPasskeys.registrationCredential(PlatformRegistration(
            credentialID: registration.key.credentialID,
            rawClientDataJSON: try AuthTestVector.bytes(registered["clientDataJSON"]),
            rawAttestationObject: try AuthTestVector.bytes(registered["attestationObject"])))
        #expect(platformRegistration == registration.credential)

        let asserted = try #require(try AuthTestVector.object(assertion.credential)["response"] as? [String: Any])
        let platformAssertion = try PlatformPasskeys.assertionCredential(PlatformAssertion(
            credentialID: assertion.key.credentialID,
            rawClientDataJSON: try AuthTestVector.bytes(asserted["clientDataJSON"]),
            rawAuthenticatorData: try AuthTestVector.bytes(asserted["authenticatorData"]),
            signature: try AuthTestVector.bytes(asserted["signature"]),
            userID: assertion.key.userHandle))
        #expect(platformAssertion == assertion.credential)
    }

    @Test func aPlatformAnswerWithoutAFieldIsRefused() {
        let complete = PlatformRegistration(credentialID: Data([1]), rawClientDataJSON: Data([2]),
                                            rawAttestationObject: Data([3]))
        #expect(throws: Never.self) { try PlatformPasskeys.registrationCredential(complete) }
        for fields in [
            PlatformRegistration(credentialID: Data([1]), rawClientDataJSON: Data([2]), rawAttestationObject: nil),
            PlatformRegistration(credentialID: Data([1]), rawClientDataJSON: Data([2]), rawAttestationObject: Data()),
            PlatformRegistration(credentialID: Data(), rawClientDataJSON: Data([2]), rawAttestationObject: Data([3])),
            PlatformRegistration(credentialID: Data([1]), rawClientDataJSON: Data(), rawAttestationObject: Data([3])),
        ] {
            #expect(throws: PasskeyError.unexpectedResponse) { try PlatformPasskeys.registrationCredential(fields) }
        }
        for fields in [
            PlatformAssertion(credentialID: Data(), rawClientDataJSON: Data([2]), rawAuthenticatorData: Data([3]),
                              signature: Data([4]), userID: Data([5])),
            PlatformAssertion(credentialID: Data([1]), rawClientDataJSON: Data([2]), rawAuthenticatorData: Data(),
                              signature: Data([4]), userID: Data([5])),
            PlatformAssertion(credentialID: Data([1]), rawClientDataJSON: Data([2]), rawAuthenticatorData: Data([3]),
                              signature: Data(), userID: Data([5])),
        ] {
            #expect(throws: PasskeyError.unexpectedResponse) { try PlatformPasskeys.assertionCredential(fields) }
        }
    }

    @Test func platformErrorsMapToPasskeyErrors() {
        #expect(PlatformPasskeys.passkeyError(ASAuthorizationError(.canceled)) == .cancelled)
        #expect(PlatformPasskeys.passkeyError(ASAuthorizationError(.matchedExcludedCredential)) == .alreadyRegistered)
        #expect(PlatformPasskeys.passkeyError(ASAuthorizationError(.deviceNotConfiguredForPasskeyCreation))
            == .userVerificationUnavailable)
        #expect(PlatformPasskeys.passkeyError(ASAuthorizationError(.failed)) == .platformFailed(code: 1004))
        #expect(PlatformPasskeys.passkeyError(ASAuthorizationError(.notHandled)) == .platformFailed(code: 1003))
        #expect(PlatformPasskeys.passkeyError(NSError(domain: "Other", code: 7)) == .platformFailed(code: 7))
    }

    /// What the platform requests are made of: the challenge's bytes, the user, the excluded and allowed ids; and the
    /// same refusals as the app authenticator's.
    @Test func thePlatformRequestsReadTheServersOptions() throws {
        let excluded = Data(repeating: 1, count: 32)
        let creation = try WebAuthnWire.creationRequest(AuthTestVector.creationOptions {
            $0["excludeCredentials"] = AuthTestVector.descriptors([excluded])
                + [["type": "something-else", "id": "AQID"]]
        }, rpID: AuthTestVector.rpID)
        #expect(creation.challenge.bytes == AuthTestVector.hex(
            "e24efe8590b8e86c31f4a72902218c6ea69a9469c7d838dea3edaf8596a0eeb1"))
        #expect(creation.challenge.text == AuthTestVector.registrationChallenge)
        #expect(creation.userID == AuthTestVector.userHandleBytes)
        #expect(creation.userName == "Alice")
        #expect(creation.userDisplayName == "Alice")
        #expect(creation.excludedCredentialIDs == [excluded], "only public-key descriptors")

        let allowed = Data(repeating: 2, count: 32)
        let request = try WebAuthnWire.assertionRequest(AuthTestVector.requestOptions {
            $0["allowCredentials"] = AuthTestVector.descriptors([allowed])
        }, rpID: AuthTestVector.rpID)
        #expect(request.allowedCredentialIDs == [allowed])
        #expect(request.challenge.text == AuthTestVector.assertionChallenge)
        #expect(try WebAuthnWire.assertionRequest(AuthTestVector.requestOptions(), rpID: AuthTestVector.rpID)
            .allowedCredentialIDs.isEmpty)

        #expect(throws: PasskeyError.wrongRelyingParty) {
            try WebAuthnWire.creationRequest(AuthTestVector.creationOptions(), rpID: "demo.example.net")
        }
        #expect(throws: PasskeyError.wrongRelyingParty) {
            try WebAuthnWire.assertionRequest(AuthTestVector.requestOptions(), rpID: "demo.example.net")
        }
    }
}

@Suite("Sign-in path")
struct SignInPathTests {
    static let builtIn = ["hub.example.org", "demo.example.net", ""]

    @Test(arguments: ["hub.example.org", "demo.example.net", "Demo.Example.NET"])
    func aBuiltInDomainUsesThePlatformsPasskeys(rpID: String) {
        #expect(SignInPath(rpID: rpID, builtInDomains: Self.builtIn) == .platformPasskeys)
    }

    @Test(arguments: ["other.example", "app.hub.example.org", "example.org", "hub.example.org.evil.example", ""])
    func everyOtherHubUsesTheAppsKey(rpID: String) {
        #expect(SignInPath(rpID: rpID, builtInDomains: Self.builtIn) == .appAuthenticator)
    }

    @Test func withoutBuiltInDomainsEveryHubUsesTheAppsKey() {
        #expect(SignInPath(rpID: "hub.example.org", builtInDomains: []) == .appAuthenticator)
        #expect(SignInPath(rpID: "", builtInDomains: [""]) == .appAuthenticator)
    }
}

@Suite("WebAuthn wire: base64url")
struct WebAuthnBase64URLTests {
    @Test func everyLengthRoundTrips() {
        for length in 0...70 {
            let data = Data((0..<length).map { UInt8(truncatingIfNeeded: $0 &* 37 &+ 11) })
            let text = WebAuthnWire.base64URL(data)
            #expect(!text.contains("=") && !text.contains("+") && !text.contains("/"))
            #expect(WebAuthnWire.decodeBase64URL(text) == data, "length \(length)")
        }
        #expect(WebAuthnWire.base64URL(Data([0xFB, 0xFF])) == "-_8")
    }

    @Test(arguments: [
        "cGVyX2FsaWNlMjIyMjIyMjIyMjI=", // padding
        "4k7+hZC46Gwx9KcpAiGMbqaalGnH2Djeo/2vhZag7rE", // the standard alphabet
        "A", "AAAAA", // a length no encoding has
        "AB", "AAB", // unused bits that are not zero: not canonical
        " AAAA", "AA AA", "AAAA\n", // white space
        "AAÄA", // not ASCII
    ])
    func decodingIsStrict(text: String) {
        #expect(WebAuthnWire.decodeBase64URL(text) == nil)
    }

    @Test func aChallengeIsAtLeastSixteenBytes() {
        #expect(WebAuthnWire.Challenge(WebAuthnWire.base64URL(Data(count: 15))) == nil)
        #expect(WebAuthnWire.Challenge(WebAuthnWire.base64URL(Data(count: 16)))?.bytes == Data(count: 16))
        #expect(WebAuthnWire.Challenge("") == nil)
    }
}
