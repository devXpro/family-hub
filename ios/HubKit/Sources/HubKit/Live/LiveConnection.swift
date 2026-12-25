import Foundation

/// What a viewer's connection reports, in order: the module's messages, then one `closed` at the end.
public enum LiveEvent: Sendable, Equatable {
    case message(LiveMessage)
    case closed(LiveClose)
}

/// One open viewer WebSocket of a live session (`HubAPI.openLive`): the module's messages come as `events`, the
/// person's input goes with `send`. It ends once: the hub or the module closes it (a `closed` event with the code), the
/// line drops (`closed` with `LiveClose.abnormal`), or the viewer closes it (`close`, after which no event comes).
public protocol LiveConnection: AnyObject, Sendable {
    /// The module's messages and the end. The stream finishes after `closed`, and after `close()`.
    var events: AsyncStream<LiveEvent> { get }
    /// Sends one input. Throws once the connection is over.
    func send(_ input: LiveInput) async throws
    /// Closes it normally (1000): the viewer leaves; the session lives on.
    func close()
}

/// True for the first `take` only.
private final class Once: @unchecked Sendable {
    private let lock = NSLock()
    private var taken = false

    func take() -> Bool {
        lock.withLock {
            defer { taken = true }
            return !taken
        }
    }
}

// MARK: The hub's WebSocket

/// The viewer's WebSocket on a URLSession: `wss://<hub>/api/account/modules/{module}/live/{session}` with the app's
/// `Authorization: Session <token>` and User-Agent, no cookies, no `Origin` (a native client sends none) and no
/// redirects. Made by `HubClient.openLive`, which waits for the upgrade.
final class URLSessionLiveConnection: NSObject, LiveConnection, URLSessionWebSocketDelegate, @unchecked Sendable {
    let events: AsyncStream<LiveEvent>
    private let continuation: AsyncStream<LiveEvent>.Continuation
    private let lock = NSLock()
    private var session: URLSession!
    private var task: URLSessionWebSocketTask!
    /// Resumed once: with nil when the upgrade succeeded, else with the error to throw.
    private var opening: CheckedContinuation<Void, any Error>?
    private var opened = false
    private var finished = false
    /// The code and reason the hub's close frame carried (the delegate may tell it before or after `receive` fails).
    private var closeFrame: LiveClose?
    /// A message came already: a `session` from now on is not the hub's.
    private var sawMessage = false

    /// How long the upgrade may take.
    static let openTimeout: TimeInterval = 20
    /// How often the viewer pings: a dead line (the network gone without a word) shows within one period and a pong.
    static let pingEvery: Duration = .seconds(15)

    init(request: URLRequest, configuration: URLSessionConfiguration) {
        (events, continuation) = AsyncStream.makeStream(of: LiveEvent.self, bufferingPolicy: .unbounded)
        super.init()
        // swiftlint:disable:next force_cast
        let c = configuration.copy() as! URLSessionConfiguration
        // A quiet page sends no frame for a while: the hub's own idle close (120 s) ends it, never URLSession's.
        c.timeoutIntervalForRequest = 180
        session = URLSession(configuration: c, delegate: self, delegateQueue: nil)
        task = session.webSocketTask(with: request)
        // Frames are at most 512 KiB with their type byte; the hub closes anything larger first.
        task.maximumMessageSize = LiveWire.maxBinary + 1024
    }

    /// Starts the upgrade and waits for it: throws `HubError` for an answer that is not an upgrade (401 `no_session`,
    /// 403 `forbidden`, 429 `rate_limited`, anything else `unreachable`) and for a network failure (`offline`,
    /// `unreachable`, also when it takes longer than `openTimeout`).
    func open() async throws {
        DispatchQueue.global().asyncAfter(deadline: .now() + Self.openTimeout) { [weak self] in
            guard let self, !self.lock.withLock({ self.opened }) else { return }
            self.resumeOpening(HubError.unreachable("the live view did not open in time"))
            self.close()
        }
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, any Error>) in
                lock.withLock { opening = c }
                task.resume()
            }
        } onCancel: {
            self.close()
        }
        receiveNext()
        ping()
    }

    /// Pings while it is open; a ping without a pong ends it as a drop.
    private func ping() {
        Task { [weak self] in
            while true {
                try? await Task.sleep(for: Self.pingEvery)
                guard let self, !self.lock.withLock({ self.finished }) else { return }
                let alive = await withCheckedContinuation { (c: CheckedContinuation<Bool, Never>) in
                    let once = Once()
                    self.task.sendPing { error in if once.take() { c.resume(returning: error == nil) } }
                    DispatchQueue.global().asyncAfter(deadline: .now() + 10) {
                        if once.take() { c.resume(returning: false) }
                    }
                }
                guard alive else {
                    self.task.cancel()
                    self.end(LiveClose(code: LiveClose.abnormal))
                    return
                }
            }
        }
    }

    func send(_ input: LiveInput) async throws {
        guard let json = input.json else { return }
        guard !lock.withLock({ finished }) else { throw HubError.unreachable("the live view is closed") }
        do {
            try await task.send(.string(json))
        } catch {
            throw HubError.from(transport: error)
        }
    }

    func close() {
        let first = lock.withLock { () -> Bool in
            let was = finished
            finished = true
            return !was
        }
        task.cancel(with: .normalClosure, reason: nil)
        session.finishTasksAndInvalidate()
        if first { continuation.finish() }
        resumeOpening(CancellationError())
    }

    // MARK: Receiving

    private func receiveNext() {
        task.receive { [weak self] result in
            guard let self else { return }
            switch result {
            case .success(let message):
                // The hub's `session` is its own first message on connect, before anything of the module (UI0 §7.7):
                // a `session` after any other message is a module's, forged, and goes. URLSession hands a text frame
                // over as a String with a leading byte order mark already taken out, so the decoder alone cannot see
                // the mark that let one past the hub's filter (SR3-hub I1); its place in the line can.
                let first = self.lock.withLock { () -> Bool in
                    defer { self.sawMessage = true }
                    return !self.sawMessage
                }
                switch message {
                case .data(let data):
                    if let m = LiveMessage.decode(binary: data) { self.yield(.message(m)) }
                case .string(let text):
                    if let m = LiveMessage.decode(text: text), first || !m.isSession { self.yield(.message(m)) }
                @unknown default:
                    break
                }
                self.receiveNext()
            case .failure:
                self.receiveFailed()
            }
        }
    }

    /// `receive` failed: the hub closed it (its code may reach the delegate a moment later) or the line dropped.
    private func receiveFailed() {
        if let frame = lock.withLock({ closeFrame }) {
            end(frame)
            return
        }
        let code = task.closeCode.rawValue
        if code != URLSessionWebSocketTask.CloseCode.invalid.rawValue {
            end(LiveClose(code: code, reason: task.closeReason.map { String(decoding: $0, as: UTF8.self) } ?? ""))
            return
        }
        // Give the delegate's close a moment to arrive before calling it a drop.
        DispatchQueue.global().asyncAfter(deadline: .now() + 0.4) { [weak self] in
            guard let self else { return }
            self.end(self.lock.withLock { self.closeFrame } ?? LiveClose(code: LiveClose.abnormal))
        }
    }

    private func yield(_ event: LiveEvent) {
        guard !lock.withLock({ finished }) else { return }
        continuation.yield(event)
    }

    /// The one end: `closed`, then the stream finishes.
    private func end(_ close: LiveClose) {
        let first = lock.withLock { () -> Bool in
            let was = finished
            finished = true
            return !was
        }
        guard first else { return }
        continuation.yield(.closed(close))
        continuation.finish()
        session.finishTasksAndInvalidate()
    }

    private func resumeOpening(_ error: (any Error)?) {
        let c = lock.withLock { () -> CheckedContinuation<Void, any Error>? in
            let c = opening
            opening = nil
            return c
        }
        if let error { c?.resume(throwing: error) } else { c?.resume() }
    }

    // MARK: The delegate

    func urlSession(_ session: URLSession, webSocketTask: URLSessionWebSocketTask,
                    didOpenWithProtocol protocol: String?) {
        lock.withLock { opened = true }
        resumeOpening(nil)
    }

    func urlSession(_ session: URLSession, webSocketTask: URLSessionWebSocketTask,
                    didCloseWith closeCode: URLSessionWebSocketTask.CloseCode, reason: Data?) {
        let close = LiveClose(code: closeCode.rawValue, reason: reason.map { String(decoding: $0, as: UTF8.self) } ?? "")
        lock.withLock { closeFrame = close }
        end(close)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: (any Error)?) {
        if !lock.withLock({ opened }) {
            resumeOpening(Self.upgradeError(response: task.response as? HTTPURLResponse, error: error))
            return
        }
        if let error { _ = error }
        receiveFailed()
    }

    /// A redirect would carry the session header elsewhere: never followed.
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest) async -> URLRequest? {
        nil
    }

    /// The error of an upgrade that did not happen: the hub's refusals by their status, the network's by `URLError`.
    static func upgradeError(response: HTTPURLResponse?, error: (any Error)?) -> any Error {
        if let status = response?.statusCode, status != 101 {
            switch status {
            case 401: return HubError(code: .noSession, status: status, message: "no session")
            case 403: return HubError(code: .forbidden, status: status, message: "forbidden")
            case 404: return HubError(code: .notFound, status: status, message: "not found")
            case 429:
                let retry = response?.value(forHTTPHeaderField: "Retry-After").flatMap { Int($0) }
                return HubError(code: .rateLimited, status: status, message: "rate limited", retryAfter: retry)
            default: return HubError.unreachable(status: status, "the hub answered \(status) to the upgrade")
            }
        }
        if let error { return HubError.from(transport: error) }
        return HubError.unreachable("the upgrade did not happen")
    }
}
