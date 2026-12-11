import Foundation

/// The hub's public notify API (docs/PUSH.md, "The device's own updates" and "Calls"): no session, because the phone
/// may be locked and the session gone. A device proves itself with its secret, a call with the device's capability.
/// `PublicNotifyClient` implements it over HTTPS, `FakeHub` in memory. Every method throws `HubError` (or
/// `CancellationError`); an unknown device, a wrong secret, an unknown call or a wrong capability is `notFound`.
public protocol PushPublicAPI: Sendable {
    /// `POST /api/notify/public/v1/devices/{device}/tokens` with `Authorization: Device <secret>`: a nil token is left
    /// as it is, an `alertToken` of "" clears the alert token.
    func updateTokens(_ entry: PushDeviceEntry, voipToken: String?, alertToken: String?) async throws
    /// `DELETE /api/notify/public/v1/devices/{device}` with `Authorization: Device <secret>`.
    func deleteDevice(_ entry: PushDeviceEntry) async throws
    /// `GET /api/notify/public/v1/calls/{call}?cap=`.
    func callState(_ call: PushCall) async throws -> CallState
    /// `POST /api/notify/public/v1/calls/{call}/answer`: the first answer or decline decides; a later one changes
    /// nothing and still succeeds.
    func answer(_ call: PushCall) async throws
    /// `POST /api/notify/public/v1/calls/{call}/decline`.
    func decline(_ call: PushCall) async throws
    /// `GET /api/notify/public/v1/confirms/{id}?cap=` (docs/PUSH.md, "Confirmations"): the open confirmation with its
    /// item, or only its final state once settled.
    func confirmation(_ ref: PushConfirmRef) async throws -> ConfirmDocument
    /// `POST /api/notify/public/v1/confirms/{id}/answer`: 204 taken; 409 `decided` (`HubError.code` `.other("decided")`,
    /// the state in `details["state"]`), 410 `expired`, 400 `invalid`, 404 `not_found`.
    func answerConfirmation(_ ref: PushConfirmRef, _ body: ConfirmAnswerBody) async throws
}

extension PushPublicAPI {
    // A hub (or a fake) without confirmations answers 404, as a hub without the routes does.
    public func confirmation(_ ref: PushConfirmRef) async throws -> ConfirmDocument {
        throw HubError.notImplemented("confirmation")
    }

    public func answerConfirmation(_ ref: PushConfirmRef, _ body: ConfirmAnswerBody) async throws {
        throw HubError.notImplemented("answerConfirmation")
    }
}

/// The public notify API over HTTPS. The base URL is never configured: a device's updates go to the hub of its entry,
/// a call's to the hub of the device entry its push was opened with (`PushCall`, whose `api` was checked against it).
///
/// An ephemeral URLSession with no cookies, no cache and no redirects (as `HubClient`), a 5-second timeout, the app's
/// User-Agent, no session and no CSRF header (these routes have no session to protect).
public final class PublicNotifyClient: PushPublicAPI {
    /// The timeout of a request and of its whole transfer.
    public static let timeout: TimeInterval = 5

    public let identity: ClientIdentity
    /// The URLSession configuration in use.
    public let sessionConfiguration: URLSessionConfiguration
    private let session: URLSession

    /// - Parameter configuration: the base configuration (tests add their URLProtocol); cookies, caching and the
    ///   timeouts are set on a copy whatever it says.
    public init(identity: ClientIdentity, configuration: URLSessionConfiguration = .ephemeral) {
        self.identity = identity
        let c = HubTransport.hardened(configuration)
        c.timeoutIntervalForRequest = Self.timeout
        c.timeoutIntervalForResource = Self.timeout
        self.sessionConfiguration = c
        self.session = HubTransport.makeSession(c)
    }

    deinit {
        session.finishTasksAndInvalidate()
    }

    // MARK: PushPublicAPI

    public func updateTokens(_ entry: PushDeviceEntry, voipToken: String?, alertToken: String?) async throws {
        var body: [String: String] = [:]
        if let voipToken { body["voip_token"] = voipToken }
        if let alertToken { body["alert_token"] = alertToken }
        let r = try request("POST", entry.origin, "devices/\(HubClient.seg(entry.deviceID))/tokens", body: body,
                            device: entry)
        _ = try await send(r)
    }

    public func deleteDevice(_ entry: PushDeviceEntry) async throws {
        let r = try request("DELETE", entry.origin, "devices/\(HubClient.seg(entry.deviceID))", device: entry)
        _ = try await send(r)
    }

    public func callState(_ call: PushCall) async throws -> CallState {
        let r = try request("GET", call.origin, "calls/\(HubClient.seg(call.id))",
                            query: [URLQueryItem(name: "cap", value: call.cap)])
        let (data, response) = try await send(r)
        guard HubTransport.isJSON(response) else {
            throw HubError.unreachable(status: response.statusCode, "the hub answered without JSON")
        }
        do {
            return try HubJSON.decoder().decode(CallState.self, from: data)
        } catch {
            throw HubError.badAnswer(status: response.statusCode, "CallState: \(error)")
        }
    }

    public func answer(_ call: PushCall) async throws {
        try await decide(call, "answer")
    }

    public func decline(_ call: PushCall) async throws {
        try await decide(call, "decline")
    }

    public func confirmation(_ ref: PushConfirmRef) async throws -> ConfirmDocument {
        let r = try request("GET", ref.origin, "confirms/\(HubClient.seg(ref.id))",
                            query: [URLQueryItem(name: "cap", value: ref.cap)])
        let (data, response) = try await send(r)
        guard HubTransport.isJSON(response) else {
            throw HubError.unreachable(status: response.statusCode, "the hub answered without JSON")
        }
        do {
            return try HubJSON.decoder().decode(ConfirmDocument.self, from: data)
        } catch {
            throw HubError.badAnswer(status: response.statusCode, "ConfirmDocument: \(error)")
        }
    }

    public func answerConfirmation(_ ref: PushConfirmRef, _ body: ConfirmAnswerBody) async throws {
        let r = try request("POST", ref.origin, "confirms/\(HubClient.seg(ref.id))/answer", body: body)
        _ = try await send(r)
    }

    private func decide(_ call: PushCall, _ verb: String) async throws {
        let r = try request("POST", call.origin, "calls/\(HubClient.seg(call.id))/\(verb)",
                            body: ["cap": call.cap, "device": call.device])
        _ = try await send(r)
    }

    // MARK: Requests

    /// Builds `method <origin>/api/notify/public/v1/<path>`. Internal for tests.
    func request(_ method: String, _ origin: HubOrigin, _ path: String, query: [URLQueryItem] = [],
                 body: (any Encodable)? = nil, device: PushDeviceEntry? = nil) throws -> URLRequest {
        var c = URLComponents()
        c.scheme = "https"
        c.host = origin.host
        c.port = origin.port
        c.percentEncodedPath = "/" + PushPublicPath.base + "/" + path
        if !query.isEmpty { c.queryItems = query }
        guard let url = c.url else { throw HubError(code: .invalid, message: "not a URL: \(path)") }
        var r = URLRequest(url: url, timeoutInterval: Self.timeout)
        r.httpMethod = method
        r.setValue("application/json", forHTTPHeaderField: "Accept")
        r.setValue(identity.userAgent, forHTTPHeaderField: "User-Agent")
        if let device {
            guard let secret = device.secret, !secret.isEmpty else {
                throw HubError(code: .invalid, message: "the device has no secret: register it first")
            }
            r.setValue("Device \(secret)", forHTTPHeaderField: "Authorization")
        }
        if let body {
            r.setValue("application/json", forHTTPHeaderField: "Content-Type")
            r.httpBody = try HubJSON.encoder().encode(body)
        }
        return r
    }

    /// Sends a request; anything but a 2xx throws `HubError`.
    private func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let (data, response) = try await HubTransport.send(r, session: session)
        guard (200..<300).contains(response.statusCode) else {
            throw HubTransport.error(data: data, response: response)
        }
        return (data, response)
    }
}

/// The retry of a call's answer and decline (docs/PUSH.md, "Calls"): on 408, 429, 5xx and network errors only; waits
/// 1 s, doubling, or the answer's `Retry-After` (at most 60 s); gives up once the next try would come after the
/// deadline (a call's `answerDeadline`, `exp` + 15 s). Any other error is thrown at once.
public struct CallRetry: Sendable {
    /// The first wait.
    public static let firstDelay: TimeInterval = 1
    /// The longest wait, for `Retry-After` and for the doubling.
    public static let maxDelay: TimeInterval = 60

    /// The clock.
    public var now: @Sendable () -> Date
    /// The wait between tries.
    public var sleep: @Sendable (TimeInterval) async throws -> Void

    /// - Parameters:
    ///   - now: the clock (tests inject theirs).
    ///   - sleep: the wait (tests advance their clock instead).
    public init(now: @escaping @Sendable () -> Date = { Date() },
                sleep: @escaping @Sendable (TimeInterval) async throws -> Void = { try await Task.sleep(for: .seconds($0)) }) {
        self.now = now
        self.sleep = sleep
    }

    /// Runs `attempt` until it succeeds, fails with an error that is not retried, or the deadline comes; the last error
    /// is thrown then.
    public func run<T: Sendable>(until deadline: Date, _ attempt: @Sendable () async throws -> T) async throws -> T {
        var delay = Self.firstDelay
        while true {
            do {
                return try await attempt()
            } catch {
                guard Self.isRetryable(error) else { throw error }
                var wait = delay
                if let e = error as? HubError, let after = e.retryAfter {
                    wait = min(TimeInterval(after), Self.maxDelay)
                }
                guard now().addingTimeInterval(wait) <= deadline else { throw error }
                try await sleep(wait)
                delay = min(delay * 2, Self.maxDelay)
            }
        }
    }

    /// 408, 429 and 5xx, and no answer at all (`offline`, or `unreachable` without a status).
    public static func isRetryable(_ error: any Error) -> Bool {
        guard let e = error as? HubError else { return false }
        if let status = e.status { return status == 408 || status == 429 || (500...599).contains(status) }
        return e.code == .offline || e.code == .unreachable
    }
}
