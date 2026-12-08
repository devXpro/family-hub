import Foundation
import Testing
@testable import HubKit

@Suite("HubError: every answer mapped")
struct HubErrorTests {
    func failing(_ outcome: StubURLProtocol.Outcome) async -> HubError? {
        let (origin, config) = StubURLProtocol.register { _, _ in outcome }
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity,
                          store: InMemorySessionStore(), configuration: config)
        do {
            _ = try await c.me()
            return nil
        } catch let e as HubError {
            return e
        } catch {
            Issue.record("not a HubError: \(error)")
            return nil
        }
    }

    @Test(arguments: [
        (401, "no_session", HubErrorCode.noSession),
        (403, "step_up_required", .stepUpRequired),
        (403, "forbidden", .forbidden),
        (403, "access_ended", .accessEnded),
        (403, "recovery_refused", .recoveryRefused),
        (403, "module_off", .moduleOff),
        (403, "other_browser", .otherBrowser),
        (400, "invalid_permission", .invalidPermission),
        (404, "not_found", .notFound),
        (409, "conflict", .conflict),
        (400, "invalid", .invalid),
        (429, "rate_limited", .rateLimited),
        (502, "upstream", .upstream),
        (500, "internal", .internal),
        (418, "teapot", .other("teapot")),
    ])
    func theHubsCodes(status: Int, wire: String, code: HubErrorCode) async throws {
        let e = try #require(await failing(.answer(.json(status, #"{"error":"\#(wire)","message":"words"}"#))))
        #expect(e.code == code)
        #expect(e.status == status)
        #expect(e.message == "words")
        #expect(e.code.wire == wire)
    }

    @Test func rateLimitedCarriesRetryAfter() async throws {
        let e = try #require(await failing(.answer(.json(429, #"{"error":"rate_limited","message":"slow down"}"#,
                                                          headers: ["Retry-After": "17"]))))
        #expect(e.code == .rateLimited)
        #expect(e.retryAfter == 17)
    }

    @Test func upstreamCarriesTheModuleAndTheReasonAndOtherKeys() async throws {
        let e = try #require(await failing(.answer(.json(502,
            #"{"error":"upstream","message":"a module is not installed","module":"weather","reason":"not_deployed","fields":["a"]}"#))))
        #expect(e.code == .upstream)
        #expect(e.module == "weather")
        #expect(e.reason == "not_deployed")
        #expect(e.details["fields"] == .array([.string("a")]))
        #expect(e.details["error"] == nil && e.details["message"] == nil)
    }

    @Test func aJSONErrorWithoutACodeIsInternal() async throws {
        let e = try #require(await failing(.answer(.json(500, "{}"))))
        #expect(e.code == .internal)
    }

    @Test(arguments: [502, 503, 504, 520, 521, 522, 523, 524, 530, 500, 404])
    func aProxyPageIsUnreachable(status: Int) async throws {
        let e = try #require(await failing(.answer(.html(status))))
        #expect(e.code == .unreachable)
        #expect(e.status == status)
        #expect(e.isConnectivity)
    }

    @Test func aCaptivePortalsHTML200IsUnreachable() async throws {
        let e = try #require(await failing(.answer(.html(200, "<html>Sign in to the Wi-Fi</html>"))))
        #expect(e.code == .unreachable)
    }

    @Test func aRedirectIsNotFollowed() async throws {
        let e = try #require(await failing(.answer(.init(status: 302,
            headers: ["Location": "https://login.example.net/", "Content-Type": "text/html"], body: Data()))))
        #expect(e.code == .unreachable)
    }

    @Test(arguments: [URLError.Code.notConnectedToInternet, .dataNotAllowed, .internationalRoamingOff])
    func noNetworkIsOffline(code: URLError.Code) async throws {
        let e = try #require(await failing(.failure(code)))
        #expect(e.code == .offline)
    }

    @Test(arguments: [URLError.Code.timedOut, .cannotFindHost, .cannotConnectToHost, .secureConnectionFailed,
                      .networkConnectionLost])
    func noAnswerIsUnreachable(code: URLError.Code) async throws {
        let e = try #require(await failing(.failure(code)))
        #expect(e.code == .unreachable)
    }

    @Test func aWrongShapeIsABadAnswer() async throws {
        let e = try #require(await failing(.answer(.json(200, #"{"person":{"id":1}}"#))))
        #expect(e.code == .badAnswer)
        #expect(e.status == 200)
    }

    @Test func theWordsMirrorTheWeb() {
        #expect(HubErrorText.of(.noSession).key == "error.no_session")
        #expect(HubErrorText.of(.noSession).english == "Session expired — please sign in again")
        #expect(HubErrorText.of(.moduleOff).russian == "Сервис выключен: войти в него сейчас нельзя.")
        #expect(HubErrorText.of(.unreachable).key == "error.offline")
        #expect(HubErrorText.of(.offline).key == "ios.offline.device.text")
        // No words of its own: the generic ones, as the web's errorText.
        for code in [HubErrorCode.recoveryRefused, .badAnswer, .other("x"), .otherBrowser] {
            #expect(HubErrorText.of(code) == .generic)
        }
        for code in [HubErrorCode.accessEnded, .conflict, .forbidden, .internal, .invalid, .invalidPermission,
                     .notFound, .rateLimited, .stepUpRequired, .upstream] {
            #expect(HubErrorText.of(code).key == "error.\(code.wire)")
            #expect(!HubErrorText.of(code).english.isEmpty && !HubErrorText.of(code).russian.isEmpty)
        }
        #expect(HubErrorText.title.key == "error.title")
    }

    @Test func wireCodesRoundTrip() {
        for w in ["no_session", "step_up_required", "forbidden", "access_ended", "recovery_refused", "module_off",
                  "other_browser", "invalid_permission", "not_found", "conflict", "invalid", "rate_limited",
                  "upstream", "internal", "something_new"] {
            #expect(HubErrorCode(wire: w).wire == w)
        }
    }
}
