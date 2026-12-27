import CoreGraphics
import Foundation
import ImageIO

// The fake hub's live sessions (docs/CONTRACT.md, "Live sessions"): a viewer opens any well-formed session of a module
// the viewer sees and gets the hub's `session` (the session's title) first; then the fake module behind it follows a
// script: `meta` and `state`, a frame every so often, then the end the script names; a click into a field of its page
// sends `focus`. What the viewer sends is recorded. For the app's debug launches (`-fakeLive`), its tests
// and the screenshots; the mock data is the mock-ups' (a made-up shop on example.net).

/// How the fake module behaves when a viewer opens a live session.
public enum FakeLiveScript: Sendable, Hashable {
    /// `meta`, `state` live, and a frame every `FakeHub.liveFrameEvery` until the viewer leaves; the viewer's «done»
    /// is answered with `state` done and a close with 4000, as the browser module does.
    case live
    /// The upgrade happens, then nothing: no `meta`, no frame.
    case silent
    /// As `live`, then after `after`: `state` (when given), and the close with `code` and `reason`.
    case ends(state: String?, code: Int, reason: String, after: Duration)
    /// As `live`, then the line drops after `after` (no close frame), and every later upgrade fails with `offline`
    /// until the script changes.
    case drops(after: Duration)
    /// Every upgrade is refused with this error.
    case refuses(HubError)
    /// A watch screen: `meta`, `state` watching and a frame every so often. The viewer's «take» is answered with
    /// `state` live, its «done» with `state` watching again (the line stays open), as the browser module does. With
    /// `handoffAfter`, the assistant asks for the person once that long after the first frame: `state` live with the
    /// reason `handoff`.
    case watch(handoffAfter: Duration?)
    /// A watch screen whose assistant clicks the page with every frame: a `tap` by the agent, at points that move
    /// over the page.
    case agent
}

/// The fake hub's live state.
struct LiveState: Sendable {
    var script = FakeLiveScript.live
    /// The session's title as `live.create` stored it: the hub's `session` message on every connect.
    var title = "Ваш ассистент говорит: «Решите капчу на shop.example.net и нажмите „Готово“»"
    var meta = LiveMeta(size: LiveWire.defaultSize, title: "Sklep Przykład — logowanie",
                        url: "https://shop.example.net/login?next=/cart")
    /// The JPEG every frame carries; nil for the drawn placeholder page.
    var frame: Data?
    /// What viewers sent, in order.
    var inputs: [LiveInput] = []
    /// Upgrades that happened.
    var opens = 0
    /// Icons of modules installed for live sessions, by module id.
    var icons: [String: (hash: String, png: String)] = [:]
}

extension FakeHub {
    /// How often the fake module sends a frame.
    public static let liveFrameEvery: Duration = .milliseconds(700)

    /// Sets how the fake module answers viewers from now on.
    public func setLiveScript(_ script: FakeLiveScript) { db.live.script = script }

    /// The JPEG every frame carries (the mock-ups' `live-frame.jpg` for the screenshots).
    public func setLiveFrame(_ jpeg: Data?) { db.live.frame = jpeg }

    /// The session's title the hub sends first on every connect (the module's words for the person).
    public func setLiveTitle(_ title: String) { db.live.title = title }

    /// What viewers sent, in order.
    public func liveInputs() -> [LiveInput] { db.live.inputs }

    /// The fields of the fake module's drawn page, as its `focus` reports them: an e-mail, a password, a one-time code.
    public static var liveFields: [LiveFocus] { FakeLiveConnection.fields }

    /// The upgrades that happened.
    public func liveOpens() -> Int { db.live.opens }

    /// Adds the mock-ups' browser module («Браузер», its globe icon), on for every family, unless the hub has a module
    /// of that id already. Debug launches and tests of the viewer use it.
    public func installLiveModule(id: String = "browser", name: String = "Браузер") {
        guard !db.modules.contains(where: { $0.id == id }) else { return }
        let manifest = Manifest(id: id, name: name, description: "Браузер для ассистента.", version: "0.1.0",
                                tools: [], storage: Manifest.Storage(volume: true))
        db.modules.append(MModule(id: id, repo: "github.com/example/\(id)", path: "",
                                  commit: FakeData.commitOf("\(id)-0.1.0"), state: .running, deployedAt: now(),
                                  visibility: Visibility(all: true), manifest: manifest))
        for account in db.accounts {
            let i = switchIndex(account.id, id)
            db.switches[i].enabled = true
            db.switches[i].healthy = true
        }
        db.live.icons[id] = FakeData.liveModuleIcon
    }

    public func openLive(moduleID: String, session: String) async throws -> any LiveConnection {
        try await gate()
        let v = try viewer()
        guard LiveWire.viewerPath(module: moduleID, session: session) != nil else {
            throw fail(400, "invalid", "not a live session of a module")
        }
        let script = db.live.script
        if case .refuses(let error) = script { throw error }
        if case .drops = script, db.live.opens > 0 { throw HubError.offline }
        db.live.opens += 1
        // After the upgrade a refusal is a close code: a module the person does not see is 4003.
        let sees = visible(to: v.account).contains { $0.id == moduleID }
            && db.switches[switchIndex(v.account, moduleID)].enabled
        let frame = db.live.frame ?? FakeLiveFrame.placeholder
        return FakeLiveConnection(script: sees ? script : .ends(state: nil, code: LiveClose.access, reason: "",
                                                                  after: .zero),
                                  title: db.live.title, meta: db.live.meta, frame: frame,
                                  record: { [weak self] input in await self?.recordLive(input) })
    }

    private func recordLive(_ input: LiveInput) { db.live.inputs.append(input) }
}

extension FakeHub {
    /// The table of module icons: the scenario's, and the live modules'.
    var allIcons: [String: (hash: String, png: String)] {
        iconTable.merging(db.live.icons) { first, _ in first }
    }
}

/// One viewer of the fake hub: plays its script into `events` and records what the viewer sends.
final class FakeLiveConnection: LiveConnection, @unchecked Sendable {
    let events: AsyncStream<LiveEvent>
    private let continuation: AsyncStream<LiveEvent>.Continuation
    private let record: @Sendable (LiveInput) async -> Void
    /// A watch screen: «take» and «done» switch the mode and keep the line.
    private let watches: Bool
    /// The page's `meta` now: a `navigate` changes its address.
    private var meta: LiveMeta
    private let frame: Data
    private let lock = NSLock()
    private var finished = false
    private var player: Task<Void, Never>?

    init(script: FakeLiveScript, title: String, meta: LiveMeta, frame: Data,
         record: @escaping @Sendable (LiveInput) async -> Void) {
        (events, continuation) = AsyncStream.makeStream(of: LiveEvent.self, bufferingPolicy: .unbounded)
        self.record = record
        self.meta = meta
        self.frame = frame
        switch script {
        case .watch, .agent: watches = true
        default: watches = false
        }
        player = Task { [weak self] in await self?.play(script, title: title, meta: meta, frame: frame) }
    }

    private func play(_ script: FakeLiveScript, title: String, meta: LiveMeta, frame: Data) async {
        if case .ends(_, let code, _, let after) = script, code == LiveClose.access, after == .zero {
            end(LiveClose(code: code))
            return
        }
        // The hub's own first message, before anything of the module's (UI0 §7.7).
        yield(.message(.session(title: title)))
        if case .silent = script { return }
        yield(.message(.meta(meta)))
        yield(.message(.state(LiveModuleState(state: watches ? "watching" : "live"))))
        yield(.message(.frame(frame)))
        let clock = ContinuousClock()
        let start = clock.now
        var handoffSent = false
        var taps = 0
        while !Task.isCancelled, !isFinished {
            try? await Task.sleep(for: FakeHub.liveFrameEvery)
            if Task.isCancelled || isFinished { return }
            switch script {
            case .ends(let state, let code, let reason, let after) where clock.now - start >= after:
                if let state { yield(.message(.state(LiveModuleState(state: state)))) }
                end(LiveClose(code: code, reason: reason))
                return
            case .drops(let after) where clock.now - start >= after:
                end(LiveClose(code: LiveClose.abnormal))
                return
            case .watch(let after?) where !handoffSent && clock.now - start >= after:
                handoffSent = true
                yield(.message(.state(LiveModuleState(state: "live", reason: "handoff"))))
                yield(.message(.frame(frame)))
            case .agent:
                taps += 1
                yield(.message(.tap(x: 0.2 + Double(taps % 7) * 0.1, y: 0.3 + Double(taps % 4) * 0.1)))
                yield(.message(.frame(frame)))
            default:
                yield(.message(.frame(frame)))
            }
        }
    }

    /// The fields of the drawn page's form card, as the browser module would report them: an e-mail, a password and a
    /// one-time code, top to bottom (`FakeLiveFrame.draw`'s three grey rows).
    static let fields: [LiveFocus] = [
        LiveFocus(editable: true, kind: .email, mode: "email", enter: "next", rect: field(row: 0)),
        LiveFocus(editable: true, kind: .password, enter: "go", rect: field(row: 1)),
        LiveFocus(editable: true, kind: .text, mode: "numeric", otp: true, rect: field(row: 2)),
    ]

    /// A grey row of the drawn page, 0…1 over its 1280 × 800.
    private static func field(row: Int) -> CGRect {
        CGRect(x: 240.0 / 1280, y: Double(170 + row * 70) / 800, width: 310.0 / 1280, height: 36.0 / 800)
    }

    /// The field focused now, by its index in `fields`.
    private var focused: Int?
    /// The runes of the paste coming in, so far.
    private var pasted = 0

    /// The module's focus watch: a click into a field focuses it, a click elsewhere blurs it, Tab moves to the next
    /// field; `focus` goes on change only.
    private func follow(_ input: LiveInput) {
        let next: Int?
        switch input {
        case .pointer(.up, let x, let y):
            let p = CGPoint(x: x, y: y)
            next = Self.fields.firstIndex { $0.rect?.contains(p) == true }
        case .key(.down, .tab):
            next = lock.withLock { focused }.map { ($0 + 1) % Self.fields.count }
        default:
            return
        }
        let changed = lock.withLock { () -> Bool in
            defer { focused = next }
            return focused != next
        }
        if changed { yield(.message(.focus(next.map { Self.fields[$0] } ?? .blur))) }
    }

    private var isFinished: Bool { lock.withLock { finished } }

    func send(_ input: LiveInput) async throws {
        guard !isFinished else { throw HubError.unreachable("the live view is closed") }
        await record(input)
        follow(input)
        switch input {
        case .navigate(let url):
            if URL(string: url)?.host() == "refused.example" {
                yield(.message(.notice(.addressRefused)))
            } else if URL(string: url)?.host() == "failed.example" {
                yield(.message(.notice(.navigateFailed)))
            } else {
                let m = lock.withLock { () -> LiveMeta in
                    meta.url = url
                    meta.title = URL(string: url)?.host() ?? url
                    return meta
                }
                yield(.message(.meta(m)))
                yield(.message(.frame(frame)))
            }
        case .paste(let text, let part, let parts):
            // Each part goes in as it comes; the answer follows the last one.
            let (focusedNow, got) = lock.withLock { () -> (Bool, Int) in
                if part == 1 { pasted = 0 }
                pasted += text.unicodeScalars.count
                return (focused != nil, pasted)
            }
            if part == parts {
                yield(.message(.notice(focusedNow ? .pasteDone(n: got, of: got) : .nothingFocused)))
            }
        case .reload:
            yield(.message(.frame(frame)))
        default:
            break
        }
        if watches {
            // The module pauses its own work for the person on «take», and takes the page back on «done».
            switch input {
            case .take: yield(.message(.state(LiveModuleState(state: "live"))))
            case .done: yield(.message(.state(LiveModuleState(state: "watching"))))
            default: break
            }
            return
        }
        if input == .done {
            // The module has what it needed: it says so and ends the session.
            try? await Task.sleep(for: .milliseconds(150))
            yield(.message(.state(LiveModuleState(state: "done"))))
            end(LiveClose(code: LiveClose.ended, reason: "over"))
        }
    }

    func close() {
        let first = lock.withLock { () -> Bool in
            defer { finished = true }
            return !finished
        }
        player?.cancel()
        if first { continuation.finish() }
    }

    private func yield(_ event: LiveEvent) {
        guard !isFinished else { return }
        continuation.yield(event)
    }

    private func end(_ close: LiveClose) {
        let first = lock.withLock { () -> Bool in
            defer { finished = true }
            return !finished
        }
        guard first else { return }
        continuation.yield(.closed(close))
        continuation.finish()
    }
}

/// The fake module's page when no JPEG was given: a plain made-up page (a header, a form card, a 3 × 3 grid), 1280 ×
/// 800, drawn once.
enum FakeLiveFrame {
    static let placeholder: Data = draw()

    static func draw() -> Data {
        let w = 1280, h = 800
        guard let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
                                  space: CGColorSpace(name: CGColorSpace.sRGB)!,
                                  bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
        else { return Data() }
        func fill(_ r: CGFloat, _ g: CGFloat, _ b: CGFloat, _ rect: CGRect) {
            ctx.setFillColor(CGColor(srgbRed: r, green: g, blue: b, alpha: 1))
            ctx.fill(rect)
        }
        // CoreGraphics' origin is the bottom left: rows are given from the top.
        func top(_ x: Int, _ y: Int, _ rw: Int, _ rh: Int) -> CGRect { CGRect(x: x, y: h - y - rh, width: rw, height: rh) }
        fill(0.96, 0.95, 0.93, top(0, 0, w, h))
        fill(1, 1, 1, top(0, 0, w, 64))
        fill(0.75, 0.22, 0.17, top(40, 22, 150, 20))
        fill(0.93, 0.93, 0.93, top(230, 16, 760, 32))
        fill(1, 1, 1, top(210, 110, 370, 460))
        for row in 0..<3 { fill(0.92, 0.92, 0.92, top(240, 170 + row * 70, 310, 36)) }
        fill(0.85, 0.55, 0.53, top(240, 390, 310, 40))
        fill(1, 1, 1, top(620, 110, 360, 460))
        fill(0.2, 0.4, 0.85, top(620, 110, 360, 92))
        for row in 0..<3 {
            for col in 0..<3 {
                let shade: CGFloat = (row + col) % 2 == 0 ? 0.87 : 0.92
                fill(shade, shade + 0.03, shade - 0.04, top(628 + col * 116, 210 + row * 104, 110, 98))
            }
        }
        fill(0.2, 0.4, 0.85, top(850, 530, 112, 30))
        guard let image = ctx.makeImage() else { return Data() }
        let out = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(out, "public.jpeg" as CFString, 1, nil) else { return Data() }
        CGImageDestinationAddImage(dest, image, [kCGImageDestinationLossyCompressionQuality: 0.7] as CFDictionary)
        guard CGImageDestinationFinalize(dest) else { return Data() }
        return out as Data
    }
}
