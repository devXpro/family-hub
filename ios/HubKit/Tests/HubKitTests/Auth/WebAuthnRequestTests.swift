import Foundation
@testable import HubKit
import Testing

/// How the server's options are read into the requests the app authenticator answers.
@Suite("WebAuthn wire: requests")
struct WebAuthnRequestTests {
    /// What the requests are made of: the challenge's bytes, the user, the excluded and allowed ids; and the refusals
    /// of an RP ID other than the hub's.
    @Test func theRequestsReadTheServersOptions() throws {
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
