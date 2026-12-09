import Foundation
import Testing
@testable import HubKit

@Suite("App connect: exchange, key without a prompt, FakeHub")
struct AppConnectFlowTests {
    let cred = Data("{}".utf8)
    let verifier = AppConnectTests.verifier
    let challenge = AppConnectTests.challenge

    // MARK: Discovery

    @Test func discoveryReadsAppConnectAndAMissingKeyIsFalse() throws {
        let on = DiscoveryTests.native.replacingOccurrences(of: #""recovery": true"#,
                                                            with: #""recovery": true, "app_connect": true"#)
        #expect(try DiscoveryTests.doc(on).gatekeeper.appConnect)
        #expect(try DiscoveryTests.doc().gatekeeper.appConnect == false)
        let off = DiscoveryTests.native.replacingOccurrences(of: #""recovery": true"#,
                                                             with: #""recovery": true, "app_connect": false"#)
        #expect(try DiscoveryTests.doc(off).gatekeeper.appConnect == false)
    }

    @Test func appConnectDoesNotChangeTheVerdictOrTheLevel() throws {
        let on = DiscoveryTests.native.replacingOccurrences(of: #""recovery": true"#,
                                                            with: #""recovery": true, "app_connect": true"#)
        let d = try DiscoveryTests.doc(on)
        #expect(d.gatekeeper.nativeLevel == 1)
        #expect(Discovery.verdict(for: .document(d), linkOrigin: HubOrigin("https://hub.example.org")!) == .ok(d))
    }

    // MARK: HubClient

    func client(_ answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome)
        -> (HubClient, RequestLog) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity,
                          store: InMemorySessionStore(), configuration: config)
        return (c, log)
    }

    @Test func theExchangePostsCodeAndVerifierWithNativeHeadersAndNoOrigin() async throws {
        let token = String(repeating: "T", count: 43)
        let (c, log) = client { _, _ in
            .answer(.json(200, #"{"token":"\#(token)","expires_at":"2026-12-09T10:10:00Z"}"#))
        }
        let got = try await c.exchangeAppConnect(code: AppConnectTests.code, verifier: verifier)
        #expect(got.token == token)
        #expect(got.expiresAt == ISO8601DateFormatter().date(from: "2026-12-09T10:10:00Z"))
        let (r, body) = try #require(log.last)
        #expect(r.httpMethod == "POST")
        #expect(r.url?.path == "/api/auth/app-connect/token")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(r.value(forHTTPHeaderField: "User-Agent") == "FamilyHub/1.0.0 (iPhone; iOS 26.1)")
        #expect(r.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(r.value(forHTTPHeaderField: "Origin") == nil)
        #expect(r.value(forHTTPHeaderField: "Cookie") == nil)
        let json = try #require(try JSONSerialization.jsonObject(with: body) as? [String: String])
        #expect(json == ["code": AppConnectTests.code, "verifier": verifier])
    }

    @Test func aHeldSessionIsNotSentWithTheExchange() async throws {
        let store = InMemorySessionStore()
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return .answer(.json(200, #"{"token":"\#(String(repeating: "T", count: 43))","expires_at":"2026-12-09T10:10:00Z"}"#))
        }
        try store.save(StoredSession(origin: origin, personID: "per_alice22222222222", sessionID: "ses_phone22222222222",
                                     token: String(repeating: "S", count: 43), expiresAt: .distantFuture))
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: "per_alice22222222222", configuration: config)
        #expect(await c.currentSession() != nil)
        _ = try await c.exchangeAppConnect(code: AppConnectTests.code, verifier: verifier)
        #expect(try #require(log.last).0.value(forHTTPHeaderField: "Authorization") == nil)
    }

    @Test func theExchangeMapsTheErrors() async {
        let (c, _) = client { _, _ in .answer(.json(404, #"{"error":"not_found","message":"not found"}"#)) }
        #expect(await code { _ = try await c.exchangeAppConnect(code: AppConnectTests.code, verifier: verifier) }
            == .notFound)
        let (limited, _) = client { _, _ in
            .answer(.json(429, #"{"error":"rate_limited","message":"slow down"}"#, headers: ["Retry-After": "9"]))
        }
        do {
            _ = try await limited.exchangeAppConnect(code: AppConnectTests.code, verifier: verifier)
            Issue.record("expected an error")
        } catch let e as HubError {
            #expect(e.code == .rateLimited && e.retryAfter == 9)
        } catch {
            Issue.record("\(error)")
        }
    }

    @Test func aBadAnswerIsABadAnswer() async {
        let (c, _) = client { _, _ in .answer(.json(200, #"{"nope":1}"#)) }
        #expect(await code { _ = try await c.exchangeAppConnect(code: AppConnectTests.code, verifier: verifier) }
            == .badAnswer)
    }

    // MARK: AppAuthenticator

    @Test func theGrantRegistersWithoutAPrompt() async throws {
        let log = AuthTestLog()
        let store = AuthTestKeyStore(log: log)
        let verifier = AuthTestVerifier(log: log)
        let authenticator = try AuthTestVector.authenticator(store: store, verifier: verifier)
        let registration = try await authenticator.register(options: AppAuthenticatorTests.options(), reason: "Connect",
                                                            verification: .appConnectGrant)
        #expect(verifier.reasons.isEmpty)
        #expect(log.all == ["add"])
        #expect(registration.key.isPending)
        // The credential still claims UV (0x04) with UP (0x01) and AT (0x40): the server's check does not change.
        let credential = try AuthTestVector.object(registration.credential)
        let response = try #require(credential["response"] as? [String: Any])
        let attestation = try AuthTestVector.bytes(response["attestationObject"])
        #expect(attestation.range(of: Data([0x45])) != nil) // flags 0x01 | 0x04 | 0x40
    }

    @Test func everyOtherRegistrationStillAsks() async throws {
        let log = AuthTestLog()
        let verifier = AuthTestVerifier(log: log)
        let authenticator = try AuthTestVector.authenticator(store: AuthTestKeyStore(log: log), verifier: verifier)
        _ = try await authenticator.register(options: AppAuthenticatorTests.options(), reason: "Default")
        let second = try AuthTestVector.authenticator(store: AuthTestKeyStore(log: log), verifier: verifier)
        _ = try await second.register(options: AppAuthenticatorTests.options(), reason: "Explicit",
                                      verification: .deviceOwner)
        #expect(verifier.reasons == ["Default", "Explicit"])
    }

    @Test func aFailedPromptStillStopsADeviceOwnerRegistration() async throws {
        let store = AuthTestKeyStore()
        let authenticator = try AuthTestVector.authenticator(store: store,
                                                             verifier: AuthTestVerifier(failing: .cancelled))
        await #expect(throws: PasskeyError.cancelled) {
            _ = try await authenticator.register(options: AppAuthenticatorTests.options(), reason: "Connect",
                                                 verification: .deviceOwner)
        }
        #expect(store.keys(rpID: AuthTestVector.rpID).isEmpty)
    }

    @Test func theGrantDoesNotLoosenAnAssertion() async throws {
        let log = AuthTestLog()
        let verifier = AuthTestVerifier(log: log)
        let authenticator = try AuthTestVector.authenticator(store: AuthTestKeyStore(log: log), verifier: verifier)
        let registration = try await authenticator.register(options: AppAuthenticatorTests.options(), reason: "Connect",
                                                            verification: .appConnectGrant)
        try authenticator.commit(registration.key)
        #expect(verifier.reasons.isEmpty)
        _ = try await authenticator.assert(options: AuthTestVector.requestOptions(), reason: "Sign in")
        #expect(verifier.reasons == ["Sign in"]) // every later use of the key asks
    }

    // MARK: FakeHub

    func newPKCE() throws -> AppConnectPKCE { try AppConnectPKCE.make() }

    @Test func discoveryOfTheFakeHubSaysAppConnectOnlyWhenItIsOn() async throws {
        func flag(_ hub: FakeHub) async throws -> Bool? {
            guard case .document(let d) = try await hub.discovery() else { return nil }
            return d.gatekeeper.appConnect
        }
        #expect(try await flag(FakeHub()) == false)
        #expect(try await flag(FakeHub(conditions: .init(appConnect: true))) == true)
    }

    @Test func aGrantIsExchangedOnceThenRedeemedAsADeviceLink() async throws {
        let hub = FakeHub(scenario: .signedOut, conditions: .init(appConnect: true))
        let pkce = try newPKCE()
        let grant = try await hub.issueAppConnectGrant(challenge: pkce.challenge, person: "per_alice")
        let exchanged = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier)
        #expect(exchanged.token.utf8.count == 43)
        // A second use of the same grant fails the same way as an unknown code.
        #expect(await code { _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier) } == .notFound)
        // The token is a device link: tokenInfo, registerBegin, registerFinish.
        let info = try await hub.tokenInfo(token: exchanged.token)
        #expect(info.kind == .device && info.name == "Алиса")
        _ = try await hub.registerBegin(token: exchanged.token, name: nil, accountName: nil)
        let signedIn = try await hub.registerFinish(credential: cred)
        #expect(signedIn.person.id == "per_alice" && signedIn.session != nil)
        #expect(await code { _ = try await hub.tokenInfo(token: exchanged.token) } == .notFound)
    }

    @Test func aWrongVerifierIs404AndDoesNotBurnTheGrant() async throws {
        let hub = FakeHub(scenario: .signedOut, conditions: .init(appConnect: true))
        let pkce = try newPKCE()
        let other = try newPKCE()
        let grant = try await hub.issueAppConnectGrant(challenge: pkce.challenge, person: "per_alice")
        #expect(await code { _ = try await hub.exchangeAppConnect(code: grant, verifier: other.verifier) } == .notFound)
        #expect(await code { _ = try await hub.exchangeAppConnect(code: "x", verifier: pkce.verifier) } == .notFound)
        _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier)
    }

    @Test func anExpiredGrantIs404() async throws {
        let clock = ClockBox()
        let hub = FakeHub(scenario: .signedOut, conditions: .init(appConnect: true), now: { clock.now })
        let pkce = try newPKCE()
        let grant = try await hub.issueAppConnectGrant(challenge: pkce.challenge, person: "per_alice")
        clock.advance(5 * 60 + 1)
        #expect(await code { _ = try await hub.exchangeAppConnect(code: grant, verifier: pkce.verifier) } == .notFound)
    }

    @Test func atMostFiveLiveGrantsPerPerson() async throws {
        let hub = FakeHub(scenario: .signedOut, conditions: .init(appConnect: true))
        for _ in 0..<5 { _ = try await hub.issueAppConnectGrant(challenge: try newPKCE().challenge, person: "per_alice") }
        #expect(await code { _ = try await hub.issueAppConnectGrant(challenge: try newPKCE().challenge,
                                                                    person: "per_alice") } == .conflict)
    }

    @Test func theFakeHubKeepsTheNativeConditions() async throws {
        let hub = FakeHub(scenario: .signedOut, conditions: .init(offline: true, appConnect: true))
        #expect(await code { _ = try await hub.exchangeAppConnect(code: "x", verifier: "y") } == .offline)
    }
}

final class ClockBox: @unchecked Sendable {
    private let lock = NSLock()
    private var date = Date(timeIntervalSince1970: 1_800_000_000)
    var now: Date { lock.withLock { date } }
    func advance(_ seconds: TimeInterval) { lock.withLock { date = date.addingTimeInterval(seconds) } }
}
