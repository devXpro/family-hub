import Foundation
@testable import HubKit
import Testing

@Suite("Push: the public notify API and the call retry")
struct PublicNotifyClientTests {
    static let secret = String(repeating: "S", count: 43)
    static let cap = String(repeating: "C", count: 43)

    func client(answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome)
        -> (PublicNotifyClient, RequestLog, HubOrigin) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        return (PublicNotifyClient(identity: testIdentity, configuration: config), log, origin)
    }

    func entry(_ origin: HubOrigin, secret: String? = PublicNotifyClientTests.secret) -> PushDeviceEntry {
        var e = PushDeviceEntry(deviceID: "dAlice-iPhone-000001", origin: origin, personID: "per_alice",
                                platform: .ios, sealKey: Data(count: 32))!
        e.secret = secret
        return e
    }

    func call(_ origin: HubOrigin) -> PushCall {
        PushCall(origin: origin, id: "ntf_k3v7q2m9x4b8c1d5", device: "dAlice-iPhone-000001", cap: Self.cap,
                 t0: Date(timeIntervalSince1970: 1_765_357_200), exp: Date(timeIntervalSince1970: 1_765_357_245))
    }

    /// The headers every public request has, and none it must not.
    func expectPublic(_ r: URLRequest, _ method: String, _ path: String) {
        #expect(r.httpMethod == method)
        #expect(r.url?.path(percentEncoded: true) == path)
        #expect(r.value(forHTTPHeaderField: "User-Agent") == "FamilyHub/1.0.0 (iPhone; iOS 26.1)")
        #expect(r.value(forHTTPHeaderField: "Accept") == "application/json")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == nil)
        #expect(r.value(forHTTPHeaderField: "Cookie") == nil)
        #expect(r.timeoutInterval == 5)
    }

    @Test func theSessionIsEphemeralWithAFiveSecondTimeout() {
        let c = PublicNotifyClient(identity: testIdentity)
        #expect(c.sessionConfiguration.timeoutIntervalForRequest == 5)
        #expect(c.sessionConfiguration.timeoutIntervalForResource == 5)
        #expect(c.sessionConfiguration.httpCookieStorage == nil)
        #expect(c.sessionConfiguration.urlCache == nil)
    }

    // MARK: The device's own updates

    @Test func aTokenUpdateCarriesTheDevicesSecretAndOnlyTheGivenTokens() async throws {
        let (c, log, origin) = client { _, _ in .answer(.noContent) }
        try await c.updateTokens(entry(origin), voipToken: "ab01", alertToken: nil)
        let (r, body) = try #require(log.last)
        expectPublic(r, "POST", "/api/notify/public/v1/devices/dAlice-iPhone-000001/tokens")
        #expect(r.url?.host == origin.host)
        #expect(r.value(forHTTPHeaderField: "Authorization") == "Device \(Self.secret)")
        #expect(r.value(forHTTPHeaderField: "Content-Type") == "application/json")
        #expect(String(decoding: body, as: UTF8.self) == #"{"voip_token":"ab01"}"#)

        try await c.updateTokens(entry(origin), voipToken: nil, alertToken: "")
        #expect(String(decoding: try #require(log.last).1, as: UTF8.self) == #"{"alert_token":""}"#)
    }

    @Test func theSelfDeleteCarriesTheSecret() async throws {
        let (c, log, origin) = client { _, _ in .answer(.noContent) }
        try await c.deleteDevice(entry(origin))
        let (r, body) = try #require(log.last)
        expectPublic(r, "DELETE", "/api/notify/public/v1/devices/dAlice-iPhone-000001")
        #expect(r.value(forHTTPHeaderField: "Authorization") == "Device \(Self.secret)")
        #expect(body.isEmpty)
    }

    @Test func anEntryWithoutASecretSendsNothing() async throws {
        let (c, log, origin) = client { _, _ in .answer(.noContent) }
        let err = await #expect(throws: HubError.self) { try await c.deleteDevice(entry(origin, secret: nil)) }
        #expect(err?.code == .invalid)
        #expect(log.all.isEmpty)
    }

    @Test func anUnknownDeviceOrWrongSecretIsNotFound() async throws {
        let (c, _, origin) = client { _, _ in .answer(.json(404, #"{"error":"not_found"}"#)) }
        let err = await #expect(throws: HubError.self) {
            try await c.updateTokens(entry(origin), voipToken: "ab", alertToken: nil)
        }
        #expect(err?.code == .notFound)
    }

    // MARK: Calls

    @Test func theCallsStateIsAskedWithTheCapability() async throws {
        let (c, log, origin) = client { _, _ in .answer(.json(200, #"{"state":"answered","device":"Apple Watch"}"#)) }
        let state = try await c.callState(call(origin))
        #expect(state == CallState(state: .answered, device: "Apple Watch"))
        #expect(!state.isRinging)
        let (r, _) = try #require(log.last)
        expectPublic(r, "GET", "/api/notify/public/v1/calls/ntf_k3v7q2m9x4b8c1d5")
        #expect(r.url?.query == "cap=\(Self.cap)")
        #expect(r.value(forHTTPHeaderField: "Authorization") == nil)
    }

    @Test(arguments: [("ringing", CallState.Phase.ringing), ("declined", .declined), ("missed", .missed),
                      ("ended", .other("ended"))])
    func everyStateReads(wire: String, phase: CallState.Phase) async throws {
        let (c, _, origin) = client { _, _ in .answer(.json(200, #"{"state":"\#(wire)"}"#)) }
        let state = try await c.callState(call(origin))
        #expect(state.state == phase)
        #expect(state.isRinging == (phase == .ringing))
        #expect(phase.wire == wire)
    }

    @Test func aStateThatIsNotJSONOrOfAnotherShapeFails() async throws {
        let (c, _, origin) = client { r, _ in
            r.url!.path.contains("ntf_a") ? .answer(.html(200)) : .answer(.json(200, #"{"status":1}"#))
        }
        let html = PushCall(origin: origin, id: "ntf_a", device: "dAlice-iPhone-000001", cap: Self.cap,
                            t0: Date(), exp: Date())
        await #expect(throws: HubError.unreachable(status: 200, "the hub answered without JSON")) {
            _ = try await c.callState(html)
        }
        let err = await #expect(throws: HubError.self) { _ = try await c.callState(call(origin)) }
        #expect(err?.code == .badAnswer)
    }

    @Test func answerAndDeclineSendTheCapabilityAndTheDevice() async throws {
        let (c, log, origin) = client { _, _ in .answer(.noContent) }
        try await c.answer(call(origin))
        let (a, abody) = try #require(log.last)
        expectPublic(a, "POST", "/api/notify/public/v1/calls/ntf_k3v7q2m9x4b8c1d5/answer")
        #expect(a.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(jsonObject(abody) as NSDictionary == ["cap": Self.cap, "device": "dAlice-iPhone-000001"] as NSDictionary)

        try await c.decline(call(origin))
        let (d, dbody) = try #require(log.last)
        expectPublic(d, "POST", "/api/notify/public/v1/calls/ntf_k3v7q2m9x4b8c1d5/decline")
        #expect(jsonObject(dbody) as NSDictionary == ["cap": Self.cap, "device": "dAlice-iPhone-000001"] as NSDictionary)
    }

    @Test func aCallGoesToTheHubOfItsDeviceEntryNotToThePayloadsText() throws {
        // A call is made by the opener only after `api` matched the entry's hub; its base is the entry's origin.
        let origin = HubOrigin("https://hub.example.com:8443")!
        #expect(call(origin).api.absoluteString == "https://hub.example.com:8443/api/notify/public/v1")
        let c = PublicNotifyClient(identity: testIdentity)
        let r = try c.request("GET", origin, "calls/x")
        #expect(r.url?.absoluteString == "https://hub.example.com:8443/api/notify/public/v1/calls/x")
    }

    // MARK: The retry

    /// A clock that the retry's sleep moves forward, recording every wait.
    final class TestClock: @unchecked Sendable {
        private let lock = NSLock()
        private var t: Date
        private var waits: [TimeInterval] = []

        init(_ start: Date) { t = start }
        var now: Date { lock.withLock { t } }
        var slept: [TimeInterval] { lock.withLock { waits } }
        func sleep(_ s: TimeInterval) { lock.withLock { waits.append(s); t = t.addingTimeInterval(s) } }

        var retry: CallRetry {
            CallRetry(now: { self.now }, sleep: { self.sleep($0) })
        }
    }

    /// An attempt that fails with `errors` in order, then succeeds; counts its tries.
    final class Script: @unchecked Sendable {
        private let lock = NSLock()
        private var errors: [any Error]
        private(set) var tries = 0

        init(_ errors: [any Error]) { self.errors = errors }

        func attempt() throws -> String {
            try lock.withLock {
                tries += 1
                if errors.isEmpty { return "ok" }
                throw errors.removeFirst()
            }
        }
    }

    static let t0 = Date(timeIntervalSince1970: 1_765_357_200)

    static func status(_ s: Int, retryAfter: Int? = nil) -> HubError {
        HubError(code: s == 429 ? .rateLimited : .internal, status: s, message: "", retryAfter: retryAfter)
    }

    @Test func itRetriesWithDoublingWaitsUntilItSucceeds() async throws {
        let clock = TestClock(Self.t0)
        let script = Script([Self.status(503), HubError.offline, HubError.unreachable("timed out"), Self.status(408),
                             Self.status(500)])
        let out = try await clock.retry.run(until: Self.t0.addingTimeInterval(60)) { try script.attempt() }
        #expect(out == "ok")
        #expect(script.tries == 6)
        #expect(clock.slept == [1, 2, 4, 8, 16])
    }

    @Test func retryAfterIsHonouredUpToSixtySeconds() async throws {
        let clock = TestClock(Self.t0)
        let script = Script([Self.status(429, retryAfter: 7), Self.status(429, retryAfter: 600), Self.status(502)])
        _ = try await clock.retry.run(until: Self.t0.addingTimeInterval(300)) { try script.attempt() }
        #expect(clock.slept == [7, 60, 4], "the doubling goes on under Retry-After")
    }

    @Test func itStopsAtTheDeadlineWithTheLastError() async throws {
        let clock = TestClock(Self.t0)
        let script = Script(Array(repeating: Self.status(503), count: 100))
        // A call that rang 45 s: the deadline is exp + 15 s.
        let call = PushCall(origin: HubOrigin("https://hub.example.com")!, id: "ntf_1", device: "dAlice-iPhone-000001",
                            cap: Self.cap, t0: Self.t0, exp: Self.t0.addingTimeInterval(45))
        let err = await #expect(throws: HubError.self) {
            _ = try await clock.retry.run(until: call.answerDeadline) { try script.attempt() }
        }
        #expect(err?.status == 503)
        // 1 + 2 + 4 + 8 + 16 = 31 s; the next wait (32 s) would end after 60 s.
        #expect(clock.slept == [1, 2, 4, 8, 16])
        #expect(script.tries == 6)
        #expect(clock.now <= call.answerDeadline)
    }

    @Test(arguments: [400, 401, 403, 404, 409, 410, 422])
    func aRefusalIsNotRetried(status: Int) async throws {
        let clock = TestClock(Self.t0)
        let script = Script([HubError(code: .notFound, status: status, message: "")])
        await #expect(throws: HubError.self) {
            _ = try await clock.retry.run(until: Self.t0.addingTimeInterval(60)) { try script.attempt() }
        }
        #expect(script.tries == 1)
        #expect(clock.slept.isEmpty)
    }

    @Test func otherErrorsAreNotRetried() async throws {
        #expect(!CallRetry.isRetryable(CancellationError()))
        #expect(!CallRetry.isRetryable(URLError(.timedOut)), "HubKit maps transport errors to HubError first")
        #expect(!CallRetry.isRetryable(HubError.badAnswer(status: 200, "shape")))
        #expect(CallRetry.isRetryable(HubError.unreachable(status: 502, "a proxy's page")))
        #expect(CallRetry.isRetryable(HubError.offline))
    }

    @Test func theRetryWorksOverTheRealClient() async throws {
        let counter = Script([Self.status(503), Self.status(503)])
        let (c, log, origin) = client { _, _ in
            (try? counter.attempt()) != nil ? .answer(.noContent)
                : .answer(.json(503, #"{"error":"internal","message":"busy"}"#))
        }
        let clock = TestClock(Self.t0)
        let theCall = call(origin)
        #expect(theCall.t0 == Self.t0)
        try await clock.retry.run(until: theCall.answerDeadline) {
            try await c.answer(theCall)
        }
        #expect(log.all.count == 3)
        #expect(clock.slept == [1, 2])
    }
}
