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

    static func origin(_ s: String) -> HubOrigin { HubOrigin(s)! }

    @Test(arguments: ["hub.example.org", "demo.example.net", "Demo.Example.NET"])
    func aBuiltInDomainsOwnOriginUsesThePlatformsPasskeys(host: String) throws {
        let origin = Self.origin("https://\(host)")
        let path = SignInPath(origin: origin, rpID: origin.host, builtInDomains: Self.builtIn)
        guard case .platformPasskeys(let relyingParty) = path else {
            Issue.record("expected the platform path, got \(path)")
            return
        }
        #expect(relyingParty.rpID == origin.host)
        #expect(relyingParty.origin == origin)
        // The explicit default port is the same origin.
        #expect(SignInPath(origin: Self.origin("https://\(host):443"), rpID: origin.host,
                           builtInDomains: Self.builtIn) == path)
    }

    /// A hostile hub that names a built-in domain as its RP ID must never get the platform's passkeys of that
    /// domain: its origin is not the built-in domain's own.
    @Test(arguments: [
        "https://evil.example.net", // another host, the built-in RP ID declared
        "https://app.hub.example.org", // a subdomain of the built-in host
        "https://hub.example.org.evil.example", // the built-in host as a prefix
        "https://hub.example.org:8443", // the built-in host on another port
        "https://example.org",
    ])
    func aHubThatDeclaresABuiltInDomainFromAnotherOriginUsesTheAppsKey(hub: String) {
        for rpID in ["hub.example.org", "demo.example.net", "example.org"] {
            #expect(SignInPath(origin: Self.origin(hub), rpID: rpID, builtInDomains: Self.builtIn) == .appAuthenticator,
                    "\(hub) with rp_id \(rpID)")
        }
    }

    @Test func aBuiltInOriginWithAnotherRPIDUsesTheAppsKey() {
        let origin = Self.origin("https://hub.example.org")
        for rpID in ["example.org", "", "demo.example.net", "other.example", "Hub.Example.Org"] {
            #expect(SignInPath(origin: origin, rpID: rpID, builtInDomains: Self.builtIn) == .appAuthenticator, Comment(rawValue: rpID))
        }
    }

    @Test(arguments: ["other.example", "app.hub.example.org", "example.org", "hub.example.org.evil.example"])
    func everyOtherHubUsesTheAppsKey(host: String) {
        let origin = Self.origin("https://\(host)")
        #expect(SignInPath(origin: origin, rpID: origin.host, builtInDomains: Self.builtIn) == .appAuthenticator)
    }

    @Test func withoutBuiltInDomainsEveryHubUsesTheAppsKey() {
        let origin = Self.origin("https://hub.example.org")
        #expect(SignInPath(origin: origin, rpID: "hub.example.org", builtInDomains: []) == .appAuthenticator)
        #expect(SignInPath(origin: origin, rpID: "", builtInDomains: [""]) == .appAuthenticator)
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
