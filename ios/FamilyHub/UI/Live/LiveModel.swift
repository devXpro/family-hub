import CoreGraphics
import Foundation
import HubKit
import Observation

// The native screen viewer's state (mockups FORKS.md, Part L; docs/CONTRACT.md, "Live sessions"): one viewer WebSocket
// of a module's live session at a time, its frames decoded off the main thread (the newest wins), the person's taps,
// scrolls, text and «Готово» sent in order, the module's `meta` drawn strictly as text, and the end states by the hub's
// close codes. A lost line, the hub stopping or the app going to the background is a calm reconnect that keeps the last
// picture; the end states never reconnect on their own.

/// What the viewer opens: a module's live session on a hub.
struct LiveTarget: Identifiable, Hashable {
    let origin: HubOrigin
    let module: String
    let session: String
    /// The module's name when the entry knows it (a push's `module_name`); else the hub's list of modules says it.
    var moduleName: String?

    var id: String { "\(origin.string)|\(module)|\(session)" }
}

/// How a screen ended (FORKS Part L): each has its card.
enum LiveEnd: Equatable {
    /// 4002: opened on another device. «Открыть здесь» takes it back.
    case replaced
    /// The person's «Готово», or the module's `state` done.
    case done
    /// 4001: the session's time ran out.
    case expired
    /// 4000 without «Готово», or the module's `state` ended: the module closed it.
    case ended
    /// The module's `state` ended with reason `idle`: it closed the person's own screen because nobody used it.
    case endedIdle
    /// 4008 `idle`: two minutes without a frame or input. «Открыть снова».
    case idle
    /// 4003, or 4004 for a session this viewer never saw: not this person's (any more).
    case noAccess
    /// 4009, or another 4008: the module does not answer. «Попробовать снова».
    case unavailable

    /// The person may open it again from the card.
    var reopens: Bool { self == .replaced || self == .idle || self == .unavailable }
}

/// Where the viewer is.
enum LivePhase: Equatable {
    /// Before this viewer's first `meta`: «Подключение…» in the frame's box.
    case connecting
    /// `meta` came: frames flow, input goes.
    case live
    /// The line went (no network, the hub restarting, the app in the background): the last picture stays, input waits,
    /// and the viewer connects again by itself.
    case reconnecting
    /// The screen is over; its card shows.
    case over(LiveEnd)

    var isOver: Bool {
        if case .over = self { true } else { false }
    }

    var end: LiveEnd? {
        if case .over(let end) = self { end } else { nil }
    }
}

/// The viewer's rules, without state (the tests check them one by one).
enum LiveRules {
    /// The end a close of the viewer's WebSocket means; nil for one to reconnect from (the hub stopping, a drop).
    /// - Parameters:
    ///   - doneSent: the person tapped «Готово»: the module's normal end is that done.
    ///   - wasLive: this viewer saw the session: an unknown session afterwards is one that is over.
    static func end(for close: LiveClose, doneSent: Bool, wasLive: Bool) -> LiveEnd? {
        switch close.code {
        case LiveClose.ended, LiveClose.normal: doneSent ? .done : .ended
        case LiveClose.expired: .expired
        case LiveClose.replaced: .replaced
        case LiveClose.access: .noAccess
        case LiveClose.unknown: wasLive ? .ended : .noAccess
        case LiveClose.limits: close.reason == "idle" ? .idle : .unavailable
        case LiveClose.unavailable: .unavailable
        default: nil
        }
    }

    /// The end the module's `state` says; nil for `live`, `waiting` and words this app does not know. An `ended` with
    /// a reason the app knows (HubKit's `endReason`) has its own card; any other reason is a plain `ended`.
    static func end(forState state: LiveModuleState) -> LiveEnd? {
        switch state.state {
        case "done": .done
        case "ended": state.endReason == .idle ? .endedIdle : .ended
        default: nil
        }
    }

    /// The end of an upgrade the hub refused; nil for a failure to try again (no network, no answer, too many).
    static func end(forOpenError error: any Error) -> LiveEnd? {
        guard let error = error as? HubError else { return nil }
        switch error.code {
        case .forbidden, .notFound, .accessEnded, .moduleOff, .invalid: return .noAccess
        default: return nil
        }
    }

    /// How long to wait before the `attempt`-th try again (1, 2, 4, 8, then 15 s), or what a 429 asks.
    static func retryDelay(attempt: Int, after error: (any Error)? = nil) -> Duration {
        if let e = error as? HubError, e.code == .rateLimited {
            return .seconds(max(2, min(e.retryAfter ?? 5, 60)))
        }
        let steps = [1, 2, 4, 8, 15]
        return .seconds(steps[min(max(attempt, 1), steps.count) - 1])
    }
}

/// Opens a viewer's connection: the app's is the active hub's (`ActiveHubLiveOpener`); tests may script one.
@MainActor
protocol LiveOpener {
    /// The connection, once the upgrade is done. `CancellationError` when the hub's sign-in did not happen (the root
    /// shows the sign-in screen, and the viewer closes).
    func open(_ target: LiveTarget) async throws -> any LiveConnection
}

/// The active hub's viewer: waits until the hub is in use (a push may launch the app), then opens it through the call
/// helper, which signs in again on `no_session`.
@MainActor
struct ActiveHubLiveOpener: LiveOpener {
    let hub: ActiveHub

    func open(_ target: LiveTarget) async throws -> any LiveConnection {
        try await hub.untilReady()
        return try await hub.call { try await $0.openLive(moduleID: target.module, session: target.session) }
    }
}

extension ActiveHub {
    /// Returns once the hub is in use; throws `CancellationError` when it shows sign-in or a stop instead, and
    /// `unreachable` while it does not answer (the viewer tries again).
    func untilReady() async throws {
        for _ in 0..<300 {
            switch state {
            case .ready: return
            case .signedOut, .blocked, .failed: throw CancellationError()
            case .unreachable(let error): throw error
            case .starting, .connecting: try await Task.sleep(for: .milliseconds(100))
            }
        }
        throw HubError.unreachable("the hub did not get ready")
    }
}

@Observable
@MainActor
final class LiveViewerModel {
    let target: LiveTarget
    private(set) var phase: LivePhase = .connecting
    /// The module's last `meta`: the frame's size, the page's title and address.
    private(set) var meta: LiveMeta?
    /// The words card: the session's title from the hub's first `session` message (UI0 §7.7), the module's words with
    /// their own attribution («Ваш ассистент говорит: «…»»). Plain text; nil until it came, or when it was empty.
    private(set) var words: String?
    /// The newest decoded frame.
    private(set) var frame: CGImage?
    /// The text field.
    var text = ""
    /// The viewer should close (signing in again did not happen).
    private(set) var closes = false
    /// The person tapped «Готово».
    private(set) var doneSent = false

    @ObservationIgnored private let opener: any LiveOpener
    @ObservationIgnored private var run: Task<Void, Never>?
    @ObservationIgnored private var connection: (any LiveConnection)?
    @ObservationIgnored private var sender: Task<Void, Never>?
    @ObservationIgnored private var outbox: AsyncStream<LiveInput>.Continuation?
    @ObservationIgnored private var frames: LiveFrameQueue!
    @ObservationIgnored private var wasLive = false
    /// The hub's `session` came: any later one is ignored.
    @ObservationIgnored private var sawSession = false
    @ObservationIgnored private var attempts = 0
    @ObservationIgnored private var background = false
    /// What the viewer tells the module about its size (`hello`), sent on every connect.
    @ObservationIgnored var hello: LiveInput?
    /// Scales every wait before trying again (tests make it short).
    @ObservationIgnored var delayScale = 1.0
    /// How long the viewer keeps the line after «Готово» for the module's own close.
    @ObservationIgnored var doneGrace: Duration = .seconds(3)

    init(target: LiveTarget, opener: any LiveOpener) {
        self.target = target
        self.opener = opener
        frames = LiveFrameQueue { [weak self] image in
            await MainActor.run { self?.show(image) }
        }
    }

    /// The frame's size: `meta`'s, else the contract's default.
    var size: LiveSize { meta?.size ?? LiveWire.defaultSize }

    /// Input goes to the module now.
    var acceptsInput: Bool { phase == .live }

    /// The text field's text can be sent: something, within the contract's 4 KiB.
    var canSendText: Bool { acceptsInput && !text.isEmpty && text.utf8.count <= LiveWire.maxTextInput }

    // MARK: The line

    /// The viewer shows: it connects.
    func start() {
        guard run == nil, !phase.isOver else { return }
        background = false
        run = Task { await self.loop() }
    }

    /// The viewer goes away: the line closes normally (the session lives on).
    func stop() {
        run?.cancel()
        run = nil
        dropLine()
    }

    /// The app went to the background: the line closes cleanly, and opens again on return.
    func enterBackground() {
        guard !phase.isOver else { return }
        background = true
        stop()
        phase = wasLive ? .reconnecting : .connecting
    }

    /// The app is back.
    func enterForeground() {
        guard background, !phase.isOver else { return }
        attempts = 0
        start()
    }

    /// «Открыть здесь», «Открыть снова», «Попробовать снова»: the card goes, and the viewer connects again.
    func reopen() {
        guard let end = phase.end, end.reopens else { return }
        stop()
        attempts = 0
        phase = frame == nil ? .connecting : .reconnecting
        start()
    }

    private func loop() async {
        while !Task.isCancelled {
            let line: any LiveConnection
            do {
                line = try await opener.open(target)
            } catch is CancellationError {
                if !Task.isCancelled { closes = true }
                return
            } catch {
                if Task.isCancelled { return }
                if let end = LiveRules.end(forOpenError: error) {
                    finish(end)
                    return
                }
                attempts += 1
                await wait(LiveRules.retryDelay(attempt: attempts, after: error))
                continue
            }
            if Task.isCancelled {
                line.close()
                return
            }
            attach(line)
            if let hello { send(hello) }
            for await event in line.events {
                if phase.isOver, case .closed = event { break }
                handle(event)
                if phase.isOver, doneSent == false { break }
            }
            let over = Task.isCancelled || phase.isOver
            release(line)
            if over { return }
            // A drop, or the hub stopping: a calm try again that keeps the last picture.
            phase = wasLive ? .reconnecting : .connecting
            attempts += 1
            await wait(LiveRules.retryDelay(attempt: attempts))
        }
    }

    private func handle(_ event: LiveEvent) {
        switch event {
        case .message(.session(let title)):
            // The first one only: the title is the session's, the same on every connect.
            guard !sawSession else { return }
            sawSession = true
            if !title.isEmpty { words = title }
        case .message(.meta(let m)):
            meta = m
            becomeLive()
        case .message(.state(let s)):
            if let end = LiveRules.end(forState: s) { finish(end) }
        case .message(.frame(let jpeg)):
            let queue = frames!
            Task { await queue.submit(jpeg) }
        case .closed(let close):
            if let end = LiveRules.end(for: close, doneSent: doneSent, wasLive: wasLive) { finish(end) }
        }
    }

    private func becomeLive() {
        guard !phase.isOver else { return }
        wasLive = true
        attempts = 0
        phase = .live
    }

    private func show(_ image: CGImage) {
        frame = image
        // A frame before `meta` (the contract sends `meta` first) shows all the same.
        if phase == .connecting || phase == .reconnecting, connection != nil { becomeLive() }
    }

    private func finish(_ end: LiveEnd) {
        guard !phase.isOver else { return }
        phase = .over(end)
    }

    private func attach(_ line: any LiveConnection) {
        connection = line
        let (stream, continuation) = AsyncStream.makeStream(of: LiveInput.self)
        outbox = continuation
        // One sender per line: the inputs go in the order the person made them.
        sender = Task {
            for await input in stream {
                do {
                    try await line.send(input)
                } catch {
                    return
                }
            }
        }
    }

    private func dropLine() {
        outbox?.finish()
        outbox = nil
        sender = nil
        connection?.close()
        connection = nil
    }

    /// A loop is done with its line: closed, and forgotten unless a newer loop has its own already.
    private func release(_ line: any LiveConnection) {
        if connection === line {
            dropLine()
        } else {
            line.close()
        }
    }

    private func wait(_ d: Duration) async {
        let scaled = Duration.milliseconds(Int64(Double(d.components.seconds * 1000) * delayScale))
        try? await Task.sleep(for: scaled)
    }

    // MARK: The person's input

    private func send(_ input: LiveInput) {
        outbox?.yield(input)
    }

    /// A tap at x and y (0…1 over the frame): a click, down and up.
    func tap(x: Double, y: Double) {
        guard acceptsInput else { return }
        send(.pointer(.down, x: x, y: y))
        send(.pointer(.up, x: x, y: y))
    }

    /// A scroll by dx and dy page pixels at x and y.
    func scroll(x: Double, y: Double, dx: Double, dy: Double) {
        guard acceptsInput, dx != 0 || dy != 0 else { return }
        send(.wheel(x: x, y: y, dx: dx, dy: dy))
    }

    /// «Ввести»: the field's text goes to the page, and the field empties.
    func sendText() {
        guard canSendText else { return }
        send(.text(text))
        text = ""
    }

    /// «Готово»: the module is told, and the done card shows at once; the line stays a moment for the module's own
    /// close.
    func done() {
        guard acceptsInput else { return }
        doneSent = true
        send(.done)
        finish(.done)
        let grace = doneGrace
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            self?.stop()
        }
    }
}
