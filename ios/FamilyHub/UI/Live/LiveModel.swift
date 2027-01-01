import CoreGraphics
import Foundation
import HubKit
import Observation
import SwiftUI

// The native screen viewer's state (mockups FORKS.md, Part L; docs/CONTRACT.md, "Live sessions"): one viewer WebSocket
// of a module's live session at a time, its frames decoded off the main thread (the newest wins), the person's taps,
// scrolls, keys, text and «Готово» sent in order, the module's `meta` drawn strictly as text, and the end states by the hub's
// close codes. A lost line, the hub stopping or the app going to the background is a calm reconnect that keeps the last
// picture; the end states never reconnect on their own. A screen the module sends as `watching` is view-only (the watch
// mode): no input goes until the person takes control («Взять управление», `take`), and on a screen that started so,
// «Готово» hands the page back and the viewer stays open in watch. In control, the module's `focus` raises the phone's
// keyboard (JOY part 2): each character goes live as `text`, Backspace, Enter and Tab as `key`.
// «Screen = one frame»: what a line says first (`session`, `meta`, `state`, a picture) waits as one `Arrival` and is
// shown in one turn, the first time and after every reconnect.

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
    /// 4004: the hub has no such session for this person, seen live or not: it is over already (e.g. opened from a
    /// push or the tab just after it closed). Never someone else's: the hub says 4003 for that.
    case gone
    /// The module's `state` ended with reason `idle`: it closed the person's own screen because nobody used it.
    case endedIdle
    /// 4008 `idle`: two minutes without a frame or input. «Открыть снова».
    case idle
    /// 4003, or an upgrade the hub refused: the person may not open it (any more).
    case noAccess
    /// 4009, or another 4008: the module does not answer. «Попробовать снова».
    case unavailable

    /// The person may open it again from the card.
    var reopens: Bool { self == .replaced || self == .idle || self == .unavailable }
}

/// Where the viewer is.
enum LivePhase: Equatable {
    /// Nothing of the screen is shown yet: still bars in its last shape (`LiveShape`).
    case connecting
    /// The screen is shown (`Arrival`): frames flow, input goes.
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

/// Who drives the page while the screen is live.
enum LiveMode: Equatable {
    /// Today's screen (a hand-off, or the person took control): the person's input goes to the page.
    case control
    /// The module's `watching`: the assistant works and the person watches; nothing of theirs goes to the page.
    case watching
}

/// The hub's own line in the words card's place while the person drives a screen reached from watch (its title is
/// empty).
enum LiveControlLine: Equatable {
    /// The assistant asked the person to step in: «Ассистент просит вас вмешаться».
    case handoff
    /// The person took control: «Вы управляете: ассистент ждёт, пока вы не нажмёте „Готово“.»
    case youControl
}

/// The viewer's rules, without state (the tests check them one by one).
enum LiveRules {
    /// The end a close of the viewer's WebSocket means; nil for one to reconnect from (the hub stopping, a drop).
    /// - Parameters:
    ///   - doneSent: the person tapped «Готово»: the module's normal end is that done.
    ///   - wasLive: this viewer saw the session. An unknown session is one that is over either way (`gone`).
    static func end(for close: LiveClose, doneSent: Bool, wasLive: Bool) -> LiveEnd? {
        switch close.code {
        case LiveClose.ended, LiveClose.normal: doneSent ? .done : .ended
        case LiveClose.expired: .expired
        case LiveClose.replaced: .replaced
        case LiveClose.access: .noAccess
        case LiveClose.unknown: .gone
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

    /// The mode the module's `state` says: `watching` is watch, `live` is control; nil for any other word, which keeps
    /// the mode as it is.
    static func mode(forState state: LiveModuleState) -> LiveMode? {
        if state.isWatching { return .watching }
        return state.state == "live" ? .control : nil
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

    /// Text cut into pieces of at most `LiveWire.maxTextInput` UTF-8 bytes, never inside a character.
    static func pieces(of text: String) -> [String] {
        var out: [String] = [], piece = ""
        for c in text {
            if piece.utf8.count + c.utf8.count > LiveWire.maxTextInput {
                out.append(piece)
                piece = ""
            }
            piece.append(c)
        }
        if !piece.isEmpty { out.append(piece) }
        return out
    }
}

/// The assistant's click the module reported (`tap`): the viewer draws the agent's ripple there. `id` counts them, so
/// two clicks at one point still draw twice.
struct LiveAgentTap: Equatable {
    let id: Int
    let x: Double
    let y: Double
}

/// A `notice` line on screen; `id` counts them, so the same notice again shows (and hides) again.
struct LiveNoticeLine: Equatable {
    let id: Int
    let notice: LiveNotice
}

extension LiveRules {
    /// The address bar's text as the address `navigate` sends (LIVE-SPEC): trimmed; a bare host like `4pda.to` (or
    /// `localhost:8080`) gets `https://`; anything with a scheme goes as it is, and the module's own rules decide.
    /// Nil for nothing or for text with a space or a line break inside.
    static func address(_ raw: String) -> String? {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, !s.contains(where: { $0.isWhitespace }) else { return nil }
        if hasScheme(s) { return s }
        return "https://" + s
    }

    /// `scheme:` at the start (RFC 3986 letters), not a host's `:port`.
    private static func hasScheme(_ s: String) -> Bool {
        guard let colon = s.firstIndex(of: ":") else { return false }
        let scheme = s[..<colon].unicodeScalars
        func letter(_ u: Unicode.Scalar) -> Bool { ("a"..."z").contains(u) || ("A"..."Z").contains(u) }
        guard let first = scheme.first, letter(first),
              scheme.allSatisfy({ letter($0) || ("0"..."9").contains($0) || "+-.".unicodeScalars.contains($0) })
        else { return false }
        if s[colon...].hasPrefix("://") { return true }
        // `host:8080/path` is a port, not a scheme.
        return !(s[s.index(after: colon)...].first?.isNumber ?? true)
    }

    /// Whether the person's tap or the agent's click draws as a moving ring or, with Reduce Motion, a still one.
    static func ripple(reduceMotion: Bool) -> LiveRipple.Style {
        reduceMotion ? LiveRipple.still : LiveRipple.moving
    }
}

/// The tap feedback (LIVE-SPEC «Ripples»): a 2 pt ring at the point, 44 pt across at full size, growing from 0.3× to
/// 1.6× and fading out over 350 ms; with Reduce Motion a still ring fading over 200 ms. The person's taps are accent
/// blue, the agent's clicks orange.
enum LiveRipple {
    struct Style: Equatable {
        let fromScale: Double
        let toScale: Double
        let duration: Double
    }

    static let size: CGFloat = 44
    static let stroke: CGFloat = 2
    static let moving = Style(fromScale: 0.3, toScale: 1.6, duration: 0.35)
    static let still = Style(fromScale: 1, toScale: 1, duration: 0.2)
    /// #0A84FF, the person's.
    static let personRGB: UInt32 = 0x0A84FF
    /// #FF9F0A, the agent's.
    static let agentRGB: UInt32 = 0xFF9F0A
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
        var line: (any LiveConnection)?
        do {
            return try await hub.call { api in
                let opened = try await api.openLive(moduleID: target.module, session: target.session)
                line = opened
                return opened
            }
        } catch {
            // It opened, but for a person who is not here any more: nobody would close it.
            line?.close()
            throw error
        }
    }
}

extension LiveSize {
    /// The picture has this size's shape (a module may send it smaller than the page).
    func fits(_ image: CGImage) -> Bool {
        abs(Double(image.width) / Double(max(image.height, 1)) / aspect - 1) < 0.02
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

/// The shape a module's screen had when it was last opened on this iPhone: what the still bars are drawn in. Sizes and a
/// kind only, never an address or a word.
struct LiveShape: Codable, Equatable {
    /// What the bottom bar had.
    enum Bar: String, Codable { case none, words, watching }

    let width: Int
    let height: Int
    let bar: Bar

    var size: LiveSize { LiveSize(width: width, height: height) }

    private static let prefix = "fh.live.shape."
    static func key(_ module: String) -> String { prefix + module }

    static func last(of module: String, in defaults: UserDefaults) -> LiveShape? {
        defaults.data(forKey: key(module)).flatMap { try? JSONDecoder().decode(LiveShape.self, from: $0) }
    }

    func keep(for module: String, in defaults: UserDefaults) {
        defaults.set(try? JSONEncoder().encode(self), forKey: Self.key(module))
    }

    /// The person left this iPhone: the sizes of the pages they looked at go too.
    static func forgetAll(in defaults: UserDefaults = .standard) {
        for key in defaults.dictionaryRepresentation().keys where key.hasPrefix(prefix) { defaults.removeObject(forKey: key) }
    }
}

@Observable
@MainActor
final class LiveViewerModel: Identifiable {
    nonisolated let target: LiveTarget
    nonisolated var id: String { target.id }
    /// The screen's shape the last time, for the still bars; nil the first time.
    let last: LiveShape?
    /// Grows when the viewer starts again with nothing to show (`reopen` before any picture): its bars take their time.
    private(set) var openings = 0
    private(set) var phase: LivePhase = .connecting
    /// The module's last `meta`: the frame's size, the page's title and address.
    private(set) var meta: LiveMeta?
    /// The words card: the session's title from the hub's first `session` message (UI0 §7.7), the module's words with
    /// their own attribution («Ваш ассистент говорит: «…»»). Plain text; nil until it came, or when it was empty.
    private(set) var words: String?
    /// The newest decoded frame.
    private(set) var frame: CGImage?
    /// The page's focused field as the module last reported it (`focus`), while it takes typing; nil otherwise.
    private(set) var focus: LiveFocus?
    /// Counts the module's reports of a field: each one pans the picture to it again.
    private(set) var focusCount = 0
    /// The phone's keyboard is up for the page (JOY part 2): the hidden field has it, with the focus's traits.
    private(set) var keyboard = false
    /// The viewer should close (signing in again did not happen).
    private(set) var closes = false
    /// The person tapped «Готово».
    private(set) var doneSent = false
    /// Who drives the page: the module's last `live` or `watching`; nil until it is known (no input goes, and nothing is
    /// offered).
    private(set) var mode: LiveMode?
    /// The assistant asked the person to step in while they watched (`live` with the reason `handoff`): the hub's line
    /// «Ассистент просит вас вмешаться» shows until the screen is back in watch.
    private(set) var handoff = false
    /// «Взять управление» went: the button waits for the module's `live`.
    private(set) var taking = false
    /// «Готово» went on a screen that started in watch: input stops until the module's `watching`.
    private(set) var handingBack = false
    /// The program behind the screen restarted (a `live`, `waiting` or `watching` with the reason `memory` or `crash`)
    /// and the screen goes on: the hub's line says why until the module's next `state` without it, or the person's
    /// «Взять управление» or «Готово» back to watch. A reconnect or the background keeps it, and so does the end (the bar
    /// keeps its height then, drawn empty).
    private(set) var restart: LiveRestartReason?
    /// The assistant's last click (`tap`), for its ripple.
    private(set) var agentTap: LiveAgentTap?
    /// The `notice` line showing now; it goes by itself after `noticeTime`.
    private(set) var notice: LiveNoticeLine?
    /// The person edits the address bar: the stick and ⌨ step aside.
    private(set) var editingAddress = false

    @ObservationIgnored private let opener: any LiveOpener
    @ObservationIgnored private var run: Task<Void, Never>?
    @ObservationIgnored private var connection: (any LiveConnection)?
    @ObservationIgnored private var sender: Task<Void, Never>?
    @ObservationIgnored private var outbox: AsyncStream<LiveInput>.Continuation?
    @ObservationIgnored private var frames: LiveFrameQueue!
    @ObservationIgnored private var wasLive = false
    /// What the line has said so far, until it is shown.
    @ObservationIgnored private var arrival: Arrival?
    /// A `meta` of another page size: shown with the first picture of that shape.
    @ObservationIgnored private var nextMeta: LiveMeta?
    /// The end of the wait for a picture.
    @ObservationIgnored private var limit: Task<Void, Never>?
    @ObservationIgnored private let defaults: UserDefaults
    /// The hub's `session` came: any later one is ignored.
    @ObservationIgnored private var sawSession = false
    @ObservationIgnored private var attempts = 0
    /// The module has sent `watching` on this screen: «Готово» returns it to watch instead of ending it.
    private(set) var watchScreen = false
    @ObservationIgnored private var background = false
    /// What the viewer tells the module about its size (`hello`), sent on every connect.
    @ObservationIgnored var hello: LiveInput?
    /// Scales every wait before trying again (tests make it short).
    @ObservationIgnored var delayScale = 1.0
    /// How long what a line said waits for its picture.
    @ObservationIgnored var pictureLimit: Duration = .seconds(1)
    /// How long the viewer keeps the line after «Готово» for the module's own close.
    @ObservationIgnored var doneGrace: Duration = .seconds(3)
    /// How long the keyboard stays up after a tap outside the field, for the module's next `focus` (a tap into another
    /// field does not flicker).
    @ObservationIgnored var keyboardGrace: Duration = .milliseconds(400)
    @ObservationIgnored private var keyboardDrop: Task<Void, Never>?
    /// How long a `notice` line stays.
    @ObservationIgnored var noticeTime: Duration = .seconds(4)
    @ObservationIgnored private var noticeDrop: Task<Void, Never>?
    /// The notices shown so far: each line's id.
    @ObservationIgnored private var noticeCount = 0
    /// The clipboard's length when the last paste went cut (past 20 000 characters): the module's answer counts only
    /// what it got, so its «n of m» is said of this.
    @ObservationIgnored private var pasteTotal: Int?

    /// What a line says before it is shown: all of it together, in one turn.
    private struct Arrival {
        var title = ""
        var meta: LiveMeta?
        var state: LiveModuleState?
        var focus: LiveFocus?
        var frame: CGImage?

        var isWhole: Bool { meta != nil && state != nil && frame != nil }
    }

    init(target: LiveTarget, opener: any LiveOpener, defaults: UserDefaults = .standard) {
        self.target = target
        self.opener = opener
        self.defaults = defaults
        last = LiveShape.last(of: target.module, in: defaults)
        frames = LiveFrameQueue { [weak self] image in
            await MainActor.run { self?.show(image) }
        }
    }

    /// The frame's size: `meta`'s, else the last time's, else the contract's default.
    var size: LiveSize { meta?.size ?? last?.size ?? LiveWire.defaultSize }

    /// Input goes to the module now: the screen is live, in control, and not being handed back.
    var acceptsInput: Bool { phase == .live && mode == .control && !handingBack }

    /// The picture's local zoom and pan work: in watch and in control alike, and on the last picture while the line is
    /// away.
    var zoomable: Bool { phase == .live || phase == .reconnecting }

    /// The person's controls («Готово», ↻, the stick) have their place. They wait while the line is away (`acceptsInput`)
    /// and do not go: a reconnect moves nothing.
    var drives: Bool { mode == .control && !phase.isOver }

    /// The watch strip shows: the screen is view-only and not over.
    var watching: Bool { mode == .watching && !phase.isOver }

    /// The hub's line in control: the hand-off's, or on a screen that started in watch the person's own control; nil
    /// otherwise (a control screen keeps its words card as today). Kept once over: the bar is drawn empty then.
    var controlLine: LiveControlLine? {
        guard mode == .control else { return nil }
        if handoff { return .handoff }
        return watchScreen ? .youControl : nil
    }

    /// «Взять управление» can go now.
    var canTake: Bool { phase == .live && mode == .watching && !taking }

    /// The scroll stick and the keyboard button show: the person drives a picture and the keyboard is down.
    var showsStick: Bool { drives && frame != nil && !keyboard && !editingAddress }

    /// The pill's dot on an upright phone: orange after a hand-off, grey while the line is away or «Взять управление» or
    /// «Готово» waits for the module, green otherwise.
    var statusDot: LiveStatusDot {
        if phase == .reconnecting { return .connecting }
        if taking || handingBack { return .waiting }
        return controlLine == .handoff ? .handoff : .live
    }

    /// The address bar edits and ↻ reloads: the person drives (control or a hand-off), never in watch.
    var addressEditable: Bool { acceptsInput }

    // MARK: The line

    /// The viewer shows: it connects.
    func start() {
        guard run == nil, !phase.isOver else { return }
        background = false
        run = Task { await self.loop() }
    }

    /// Waits until the screen can be drawn whole (or is over, or will not open), at most `time`.
    func untilShown(atMost time: Duration) async {
        let end = ContinuousClock.now.advanced(by: time)
        while phase == .connecting, !closes, ContinuousClock.now < end { try? await Task.sleep(for: .milliseconds(10)) }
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
        if frame == nil { openings += 1 }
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
            if arrival != nil {
                arrival?.title = title
            } else if !title.isEmpty {
                words = title
            }
        case .message(.meta(let m)):
            if arrival != nil {
                arrival?.meta = m
                arrived()
            } else if frame != nil, m.size != size {
                nextMeta = m
                waitForPicture()
            } else {
                nextMeta = nil
                meta = m
            }
        case .message(.state(let s)):
            if let end = LiveRules.end(forState: s) {
                finish(end)
            } else if arrival != nil {
                arrival?.state = s
                arrived()
            } else {
                // The bars may change with it: one move.
                withAnimation(.calmChange) { settle(s) }
            }
        case .message(.focus(let f)):
            if arrival != nil { arrival?.focus = f } else { follow(f) }
        case .message(.frame(let jpeg)):
            let queue = frames!
            Task { await queue.submit(jpeg) }
        case .message(.tap(let x, let y)):
            guard !phase.isOver else { return }
            agentTap = LiveAgentTap(id: (agentTap?.id ?? 0) + 1, x: x, y: y)
        case .message(.notice(let n)):
            switch n {
            case .pasteDone(let got, _) where pasteTotal != nil, .pastePartial(let got, _) where pasteTotal != nil:
                show(.pastePartial(n: got, of: pasteTotal ?? got))
                pasteTotal = nil
            default:
                show(n)
            }
        case .closed(let close):
            if let end = LiveRules.end(for: close, doneSent: doneSent, wasLive: wasLive) { finish(end) }
        }
    }

    // MARK: One turn

    /// A part of the arrival came: shown once it is whole.
    private func arrived() {
        if arrival?.isWhole == true { land() } else { waitForPicture() }
    }

    /// What came is shown without a picture after `pictureLimit`.
    private func waitForPicture() {
        guard limit == nil else { return }
        let time = pictureLimit
        limit = Task { [weak self] in
            try? await Task.sleep(for: time)
            guard !Task.isCancelled else { return }
            self?.land()
        }
    }

    /// Shows what the line said, all in this turn: the first time as the screen's first frame, after a reconnect as one
    /// change of the screen that stayed.
    private func land() {
        limit?.cancel()
        limit = nil
        if let m = nextMeta {
            nextMeta = nil
            meta = m
        }
        guard let a = arrival else { return }
        arrival = nil
        guard !phase.isOver else { return }
        let isFirst = !wasLive
        wasLive = true
        attempts = 0
        withAnimation(isFirst ? nil : .calmChange) {
            take(a)
            phase = .live
        }
        if let f = a.focus { follow(f) }
        if isFirst, meta != nil {
            LiveShape(width: size.width, height: size.height, bar: LiveBottomBar.kind(self))
                .keep(for: target.module, in: defaults)
        }
    }

    private func take(_ a: Arrival) {
        if !a.title.isEmpty { words = a.title }
        if let m = a.meta { meta = m }
        if let image = a.frame { frame = image }
        if let s = a.state {
            settle(s)
        } else if a.frame != nil, mode == nil {
            // The contract puts the state before the pictures: this module says none.
            mode = .control
        }
    }

    /// The module's `state`, an end aside. Every one says the restart again: one without the reason clears the line.
    private func settle(_ s: LiveModuleState) {
        guard !phase.isOver else { return }
        restart = s.restartReason
        if let mode = LiveRules.mode(forState: s) {
            enter(mode, handoff: s.controlReason == .handoff)
        } else if mode == nil {
            mode = .control
        }
    }

    /// The module switched the screen's mode: watch clears the hand-off line and makes «Готово» a hand-back from now
    /// on; control after a hand-off shows the line.
    private func enter(_ mode: LiveMode, handoff: Bool) {
        self.mode = mode
        taking = false
        handingBack = false
        if mode == .watching {
            editingAddress = false
            watchScreen = true
            doneSent = false
            self.handoff = false
            forgetFocus()
        } else if handoff {
            self.handoff = true
        }
    }

    private func show(_ image: CGImage) {
        // Once over, the last picture stays.
        guard !phase.isOver else { return }
        if arrival != nil {
            arrival?.frame = image
            arrived()
            return
        }
        // A decode that outlived its line, before anything was shown.
        guard wasLive else { return }
        if let m = nextMeta, m.size.fits(image) { land() }
        frame = image
        if mode == nil { mode = .control }
    }

    private func finish(_ end: LiveEnd) {
        guard !phase.isOver else { return }
        limit?.cancel()
        limit = nil
        // An end waits for nothing: what came before it goes with it.
        if let a = arrival {
            arrival = nil
            take(a)
        }
        withAnimation(wasLive ? .calmChange : nil) { phase = .over(end) }
        editingAddress = false
        dropNotice()
        forgetFocus()
    }

    /// A `notice` as a short line for `noticeTime`; a `paste_done` without its counts stays silent.
    private func show(_ n: LiveNotice) {
        guard !phase.isOver, n != .pasteDone(n: 0, of: 0) else { return }
        noticeCount += 1
        let line = LiveNoticeLine(id: noticeCount, notice: n)
        notice = line
        noticeDrop?.cancel()
        let time = noticeTime
        noticeDrop = Task { [weak self] in
            try? await Task.sleep(for: time)
            guard !Task.isCancelled, self?.notice == line else { return }
            self?.notice = nil
        }
    }

    private func dropNotice() {
        noticeDrop?.cancel()
        notice = nil
    }

    private func attach(_ line: any LiveConnection) {
        connection = line
        arrival = Arrival()
        // A new line: what was asked on the old one may be lost, and the module says its state again.
        taking = false
        handingBack = false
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
        limit?.cancel()
        limit = nil
        arrival = nil
        nextMeta = nil
        // The module says the focus again on the next line, after the person's next tap.
        forgetFocus()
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

    /// A tap at x and y (0…1 over the frame): a click, down and up (while the address bar edits, it cancels that). With the keyboard up, a tap outside the field lowers
    /// it unless the module reports another field within `keyboardGrace`; with it down, a tap on the focused field (after
    /// «Скрыть») raises it again.
    func tap(x: Double, y: Double) {
        guard acceptsInput else { return }
        // A tap on the picture while the address edits only cancels the edit.
        if editingAddress {
            editingAddress = false
            return
        }
        send(.pointer(.down, x: x, y: y))
        send(.pointer(.up, x: x, y: y))
        let onField = focus?.rect?.contains(CGPoint(x: x, y: y)) == true
        if keyboard {
            if !onField { dropKeyboardSoon() }
        } else if onField {
            raise(true)
            focusCount += 1
        }
    }

    /// A scroll by dx and dy page pixels at x and y.
    func scroll(x: Double, y: Double, dx: Double, dy: Double) {
        guard acceptsInput, dx != 0 || dy != 0 else { return }
        send(.wheel(x: x, y: y, dx: dx, dy: dy))
    }

    /// The module's `focus`: a field raises the keyboard with its traits (in control only), a blur lowers it.
    private func follow(_ f: LiveFocus) {
        guard f.editable, acceptsInput else {
            forgetFocus()
            return
        }
        keyboardDrop?.cancel()
        focus = f
        focusCount += 1
        raise(true)
    }

    /// The keyboard goes up or down; the bottom bar leaves its room to it in the same move.
    private func raise(_ up: Bool) {
        guard keyboard != up else { return }
        withAnimation(.calmChange) { keyboard = up }
    }

    /// ⌨: the keyboard up by hand (a module that reports no focus, a field it does not see as one); the traits are the
    /// focused field's when there is one.
    func showKeyboard() {
        guard acceptsInput else { return }
        keyboardDrop?.cancel()
        raise(true)
    }

    /// «Скрыть», a tap beside the picture, or the keyboard going by itself: down at once. The page's field keeps its
    /// focus, and a tap on it raises the keyboard again.
    func hideKeyboard() {
        keyboardDrop?.cancel()
        raise(false)
    }

    private func dropKeyboardSoon() {
        keyboardDrop?.cancel()
        let grace = keyboardGrace
        keyboardDrop = Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard !Task.isCancelled else { return }
            self?.raise(false)
        }
    }

    private func forgetFocus() {
        keyboardDrop?.cancel()
        focus = nil
        raise(false)
    }

    /// Characters the keyboard inserted (one, or a paste or an SMS code at once): typed live, in pieces within the
    /// contract's 4 KiB.
    func type(_ text: String) {
        guard acceptsInput else { return }
        for piece in LiveRules.pieces(of: text) { send(.text(piece)) }
    }

    /// Backspace, Enter or Tab: the key goes down and up.
    func press(_ key: LiveKey) {
        guard acceptsInput else { return }
        send(.key(.down, key))
        send(.key(.up, key))
    }

    /// «Вставить» (the system paste control): the clipboard's text goes to the page's focused field at once, in
    /// `paste` parts sent in order (one message over 8 KiB would close the screen). Past 20 000 characters the rest is
    /// not sent, and the line says how much went («n of m»); the module's own notice follows the last part.
    func paste(_ text: String) {
        guard acceptsInput, !text.isEmpty else { return }
        let cut = LiveInput.pasteParts(text)
        for part in cut.parts { send(part) }
        // A cut is never silent: «n of m» now, and the module's answer to the last part is said of the whole text.
        pasteTotal = cut.sent < cut.total ? cut.total : nil
        if let pasteTotal { show(.pastePartial(n: cut.sent, of: pasteTotal)) }
    }

    /// The address bar's «Перейти»: the address goes as `navigate` (the module's rules decide; a refusal comes back as
    /// a notice). Nothing goes for an empty or unusable text.
    func navigate(_ raw: String) {
        editingAddress = false
        guard acceptsInput, let url = LiveRules.address(raw) else { return }
        send(.navigate(url))
    }

    /// ↻: the active tab reloads.
    func reload() {
        guard acceptsInput else { return }
        send(.reload)
    }

    /// The address bar opens for editing (the page's keyboard goes down), or closes without going anywhere.
    func editAddress(_ on: Bool) {
        guard !on || addressEditable else {
            editingAddress = false
            return
        }
        if on { hideKeyboard() }
        editingAddress = on
    }

    /// «Взять управление»: the module is asked for control; the screen switches when its `live` comes.
    func take() {
        guard canTake else { return }
        taking = true
        withAnimation(.calmChange) { restart = nil }
        send(.take)
    }

    /// «Готово»: the module is told. On a screen that started in watch, input stops and the viewer stays until the
    /// module's `watching`; otherwise the done card shows at once, and the line stays a moment for the module's own
    /// close.
    func done() {
        guard acceptsInput else { return }
        doneSent = true
        send(.done)
        forgetFocus()
        if watchScreen {
            withAnimation(.calmChange) { restart = nil }
            handingBack = true
            return
        }
        finish(.done)
        let grace = doneGrace
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            self?.stop()
        }
    }
}
