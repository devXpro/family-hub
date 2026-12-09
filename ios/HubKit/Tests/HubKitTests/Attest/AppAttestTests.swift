import CryptoKit
import Foundation
import Testing
@testable import HubKit

@Suite("App Attest: the binding, the exchange, the fakes")
struct AppAttestTests {
    let publicURL = "https://hub.example.org"
    let sample = AppConnectTests.code
    let verifier = AppConnectTests.verifier

    // MARK: The binding (APPATTEST.md "The binding")

    @Test func theClientDataBytesArePinned() {
        let data = AppAttest.clientData(publicURL: publicURL, code: sample, verifier: verifier)
        let expected = "mcp-gatekeeper-app-connect-v1\nhttps://hub.example.org\n" + String(repeating: "A", count: 43)
            + "\n" + "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
        #expect(String(decoding: data, as: UTF8.self) == expected)
        #expect(data.count == expected.utf8.count, "no trailing newline, no BOM")
        // SHA-256 of those bytes, from `shasum -a 256` (not from this code).
        let hash = AppAttest.clientDataHash(publicURL: publicURL, code: sample, verifier: verifier)
        #expect(hash.map { String(format: "%02x", $0) }.joined()
            == "d56c03c09b6f044654614d45426df1b82403a8b0f48c814e177a485457ab269e")
    }

    @Test func everyPartOfTheBindingChangesTheHash() {
        let base = AppAttest.clientDataHash(publicURL: publicURL, code: sample, verifier: verifier)
        #expect(base != AppAttest.clientDataHash(publicURL: "https://other.example.org", code: sample, verifier: verifier))
        #expect(base != AppAttest.clientDataHash(publicURL: publicURL, code: String(repeating: "B", count: 43),
                                                 verifier: verifier))
        #expect(base != AppAttest.clientDataHash(publicURL: publicURL, code: sample,
                                                 verifier: AppConnectTests.state))
    }

    // MARK: The wire form

    @Test func theWireFormIsBase64urlOfTheKeyBytesAndTheObject() throws {
        // 32 bytes that need the url alphabet and padding in Apple's base64.
        let bytes = Data((0..<32).map { UInt8(0xF8 &+ UInt8($0 % 8)) })
        let apple = bytes.base64EncodedString()
        let object = Data([0xA3, 0xFB, 0xFF, 0x01])
        let attestation = try #require(AppAttestation(keyID: apple, object: object))
        #expect(apple.contains("+") || apple.contains("/") || apple.contains("="))
        #expect(attestation.wireKeyID == WebAuthnWire.base64URL(bytes))
        #expect(!attestation.wireKeyID.contains("=") && !attestation.wireKeyID.contains("+")
            && !attestation.wireKeyID.contains("/"))
        #expect(attestation.wireKeyID.utf8.count == 43)
        #expect(attestation.wireObject == "o_v_AQ")
    }

    @Test func aKeyIDThatIsNotThirtyTwoBytesIsRefused() {
        #expect(AppAttestation(keyID: "not base64!", object: Data()) == nil)
        #expect(AppAttestation(keyID: Data(count: 31).base64EncodedString(), object: Data()) == nil)
        #expect(AppAttestation(keyID: Data(count: 33).base64EncodedString(), object: Data()) == nil)
    }

    // MARK: HubClient

    func client(_ answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome)
        -> (HubClient, RequestLog) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        return (HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity,
                          store: InMemorySessionStore(), configuration: config), log)
    }

    static let ok = #"{"token":"\#(String(repeating: "T", count: 43))","expires_at":"2026-12-09T10:10:00Z"}"#

    @Test func theExchangeCarriesKeyIDAndAttestationAsBase64url() async throws {
        let (c, log) = client { _, _ in .answer(.json(200, Self.ok)) }
        let attester = FakeAppAttester()
        let attestation = try await attester.attest(publicURL: publicURL, code: sample, verifier: verifier)
        _ = try await c.exchangeAppConnect(code: sample, verifier: verifier, attestation: attestation)
        let (_, body) = try #require(log.last)
        let json = try #require(try JSONSerialization.jsonObject(with: body) as? [String: String])
        #expect(json == ["code": sample, "verifier": verifier, "key_id": attestation.wireKeyID,
                         "attestation": attestation.wireObject])
        #expect(json["key_id"]?.utf8.count == 43)
        #expect(WebAuthnWire.decodeBase64URL(json["attestation"] ?? "") == attestation.object)
    }

    @Test func theExchangeWithoutAnAttestationSendsNeitherField() async throws {
        let (c, log) = client { _, _ in .answer(.json(200, Self.ok)) }
        _ = try await c.exchangeAppConnect(code: sample, verifier: verifier)
        let (_, body) = try #require(log.last)
        let json = try #require(try JSONSerialization.jsonObject(with: body) as? [String: String])
        #expect(json == ["code": sample, "verifier": verifier])
    }

    @Test func attestationInvalidIsItsOwnCodeAndHasWords() async {
        let (c, _) = client { _, _ in
            .answer(.json(400, #"{"error":"attestation_invalid","message":"attestation invalid"}"#))
        }
        #expect(await code { _ = try await c.exchangeAppConnect(code: sample, verifier: verifier) }
            == .attestationInvalid)
        #expect(HubErrorCode.attestationInvalid.wire == "attestation_invalid")
        #expect(HubErrorCode(wire: "attestation_invalid") == .attestationInvalid)
        #expect(HubErrorText.of(.attestationInvalid) != HubErrorText.generic)
    }

    // MARK: Discovery

    @Test func discoveryReadsAppAttestAndAMissingKeyIsFalse() throws {
        let on = DiscoveryTests.native.replacingOccurrences(of: #""recovery": true"#,
                                                            with: #""recovery": true, "app_connect": true, "app_attest": true"#)
        #expect(try DiscoveryTests.doc(on).gatekeeper.appAttest)
        #expect(try DiscoveryTests.doc().gatekeeper.appAttest == false)
        let off = DiscoveryTests.native.replacingOccurrences(of: #""recovery": true"#,
                                                             with: #""recovery": true, "app_attest": false"#)
        #expect(try DiscoveryTests.doc(off).gatekeeper.appAttest == false)
    }

    // MARK: FakeAppAttester

    @Test func theAttesterAttestsAKeyOnceAndANewKeyIsNewEachTime() async throws {
        let attester = FakeAppAttester()
        let hash = Data(repeating: 7, count: 32)
        let first = try await attester.generateKey()
        let second = try await attester.generateKey()
        #expect(first != second)
        _ = try await attester.attestKey(first, clientDataHash: hash)
        await #expect(throws: AppAttestError.self) { _ = try await attester.attestKey(first, clientDataHash: hash) }
        _ = try await attester.attestKey(second, clientDataHash: hash)
        await #expect(throws: AppAttestError.self) { _ = try await attester.attestKey("unknown", clientDataHash: hash) }
    }

    @Test func attestGivesUnsupportedFirstAndFailedForAnyServiceFailure() async throws {
        await #expect(throws: AppAttestError.unsupported) {
            _ = try await FakeAppAttester(supported: false).attest(publicURL: publicURL, code: sample, verifier: verifier)
        }
        for behavior in [FakeAppAttester.Behavior.failsToGenerate, .failsToAttest] {
            await #expect(throws: AppAttestError.failed) {
                _ = try await FakeAppAttester(behavior: behavior)
                    .attest(publicURL: publicURL, code: sample, verifier: verifier)
            }
        }
        let unsupported = FakeAppAttester(supported: false)
        _ = try? await unsupported.attest(publicURL: publicURL, code: sample, verifier: verifier)
        #expect(unsupported.keys.isEmpty, "an unsupported device makes no key")
    }

    @Test func attestBindsTheHashOfTheBinding() async throws {
        let attester = FakeAppAttester()
        _ = try await attester.attest(publicURL: publicURL, code: sample, verifier: verifier)
        #expect(attester.hashes == [AppAttest.clientDataHash(publicURL: publicURL, code: sample, verifier: verifier)])
    }

    // MARK: FakeHub

    private func hub(_ attest: Bool, origin: String = "https://hub.example.org") -> FakeHub {
        FakeHub(conditions: .init(appConnect: true, appAttest: attest), origin: HubOrigin(origin)!)
    }

    private func grant(on hub: FakeHub) async throws -> (code: String, pkce: AppConnectPKCE) {
        let pkce = try AppConnectPKCE.make()
        return (try await hub.issueAppConnectGrant(challenge: pkce.challenge), pkce)
    }

    @Test func discoveryOfTheFakeHubSaysAppAttestOnlyWhenItIsOn() async throws {
        func flag(_ hub: FakeHub) async throws -> Bool? {
            guard case .document(let d) = try await hub.discovery() else { return nil }
            return d.gatekeeper.appAttest
        }
        #expect(try await flag(hub(false)) == false)
        #expect(try await flag(hub(true)) == true)
    }

    @Test func aHubWithAppAttestRefusesAnExchangeWithoutOneAndKeepsTheGrant() async throws {
        let hub = hub(true)
        let (grant, pkce) = try await grant(on: hub)
        #expect(await code { _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier) }
            == .attestationInvalid)
        // The code check comes after: an unknown code with no attestation is still the attestation's answer.
        #expect(await code { _ = try await hub.exchangeAppConnect(code: "x", verifier: pkce.verifier) }
            == .attestationInvalid)
        let attestation = try await FakeAppAttester().attest(publicURL: hub.origin.string, code: grant,
                                                             verifier: pkce.verifier)
        let token = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier, attestation: attestation)
        #expect(token.token.utf8.count == 43, "the failed tries did not burn the grant")
    }

    @Test func anAttestationIsBoundToTheCodeTheVerifierAndTheHub() async throws {
        let hub = hub(true)
        let (grant, pkce) = try await grant(on: hub)
        let attester = FakeAppAttester()
        let forOtherHub = try await attester.attest(publicURL: "https://other.example.org", code: grant,
                                                    verifier: pkce.verifier)
        let forOtherCode = try await attester.attest(publicURL: hub.origin.string, code: String(repeating: "B", count: 43),
                                                     verifier: pkce.verifier)
        let forOtherVerifier = try await attester.attest(publicURL: hub.origin.string, code: grant,
                                                         verifier: AppConnectTests.verifier)
        for attestation in [forOtherHub, forOtherCode, forOtherVerifier] {
            #expect(await code {
                _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier, attestation: attestation)
            } == .attestationInvalid)
        }
        // An object of another key than the key_id says is refused too, and so is garbage.
        let good = try await attester.attest(publicURL: hub.origin.string, code: grant, verifier: pkce.verifier)
        let otherKey = try #require(AppAttestation(keyID: Data(repeating: 1, count: 32).base64EncodedString(),
                                                   object: good.object))
        #expect(await code {
            _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier, attestation: otherKey)
        } == .attestationInvalid)
        let garbage = try await FakeAppAttester(behavior: .attestsGarbage)
            .attest(publicURL: hub.origin.string, code: grant, verifier: pkce.verifier)
        #expect(await code {
            _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier, attestation: garbage)
        } == .attestationInvalid)
        _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier, attestation: good)
    }

    @Test func aHubWithoutAppAttestIgnoresAnAttestation() async throws {
        let hub = hub(false)
        let (grant, pkce) = try await grant(on: hub)
        let token = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier, attestation: nil)
        #expect(token.token.utf8.count == 43)
        let audit = try await hub.accountAudit().first { $0.action == "auth.app-connect.exchange" }
        #expect(audit?.detail["attested_app"] == nil)
    }

    @Test func theAuditNamesTheAttestedApp() async throws {
        let hub = hub(true)
        let (grant, pkce) = try await grant(on: hub)
        let attestation = try await FakeAppAttester().attest(publicURL: hub.origin.string, code: grant,
                                                             verifier: pkce.verifier)
        _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier, attestation: attestation)
        let audit = try await hub.accountAudit().first { $0.action == "auth.app-connect.exchange" }
        #expect(audit?.detail["attested_app"] == FakeHub.attestedApp)
    }
}

