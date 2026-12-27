import SwiftUI
import UIKit

// The scroll stick (JOY part 1, option A): a 64 pt ball in a corner of the free area, over the picture at any zoom,
// in control only. The direction the knob is pulled scrolls the remote page and the distance sets the speed; released,
// it springs back and the page stops. On the wire it is wheel notches (a delta of 100 each) at a human cadence: one
// message per notch, its interval jittered. A long press moves it to another corner, kept on this iPhone; idle, it fades
// to 60 %; the ⌨ button above it raises the keyboard by hand, and the system's round «Вставить» above ⌨ sends the
// clipboard's text to the page's field at once (LIVE-SPEC). VoiceOver reads it as one element with four actions.

/// The stick's numbers.
enum LiveStick {
    /// The base's and the knob's diameters, and the space to the free area's edges.
    static let base: CGFloat = 64
    static let knob: CGFloat = 30
    static let inset: CGFloat = 14
    /// The knob's farthest travel from the centre on screen (the finger may go further: the speed is its distance).
    static let travel: CGFloat = 17
    /// No scroll within this distance of the centre; full speed `range` beyond it.
    static let deadZone: CGFloat = 6
    static let range: CGFloat = 26
    /// The notches a second at the dead zone's edge and at full speed.
    static let slowest = 2.0
    static let fastest = 24.0
    /// An axis whose share of the pull is below this goes still (about 20° off the other axis): a pull straight down
    /// does not drift sideways.
    static let axisShare = 0.35
    /// One wheel notch in page pixels (the contract's delta per notch).
    static let notch = 100.0
    /// A notch's interval varies by up to this share either way.
    static let jitter = 0.15
    /// The speed (0…1) from which a light tap says the top speed.
    static let topBand = 0.8
    /// A press this long without moving picks the stick up to move it.
    static let longPress: Duration = .milliseconds(500)
    /// Untouched this long, it fades to `idleOpacity`.
    static let idleAfter: Duration = .seconds(2)
    static let idleOpacity = 0.6
    /// A VoiceOver action or swipe scrolls this many notches.
    static let accessibilityNotches = 3.0
    /// The ⌨ button's size and its space to the stick.
    static let keyboardButton: CGFloat = 44
    static let gap: CGFloat = 10
    /// The `UserDefaults` key of its corner (`@AppStorage`).
    static let cornerKey = "fh.live.stickCorner"

    /// The speed, 0…1, for the finger's distance from the centre: 0 in the dead zone, 1 at the range's end and beyond.
    static func speed(_ distance: CGFloat) -> Double {
        min(max(Double((distance - deadZone) / range), 0), 1)
    }

    /// Signed notches a second along each axis for the finger's offset from the centre in points (right and down
    /// positive, as the page's wheel): 2 + 22 u², split by the pull's direction.
    static func rates(_ offset: CGSize) -> CGVector {
        let d = hypot(offset.width, offset.height)
        let u = speed(d)
        guard u > 0 else { return .zero }
        let rate = slowest + (fastest - slowest) * u * u
        let sx = Double(offset.width / d), sy = Double(offset.height / d)
        return CGVector(dx: abs(sx) < axisShare ? 0 : rate * sx, dy: abs(sy) < axisShare ? 0 : rate * sy)
    }
}

/// When each axis's next notch is due: the first at once, then one every 1/rate seconds, jittered by ±15 %; a new speed
/// counts at once. A tick far behind (the app was busy) starts again from now instead of sending a burst.
struct LiveStickPacer {
    private var lastX: Double?
    private var lastY: Double?
    private var jitterX = 0.0
    private var jitterY = 0.0

    /// The notches due at `now` (seconds) for the rates: -1, 0 or 1 per axis. `random` gives -1…1.
    mutating func tick(_ rates: CGVector, now: Double, random: () -> Double) -> (dx: Int, dy: Int) {
        (Self.step(&lastX, &jitterX, rate: Double(rates.dx), now: now, random: random),
         Self.step(&lastY, &jitterY, rate: Double(rates.dy), now: now, random: random))
    }

    /// The interval after a notch at `rate`, with the notch's jitter (-1…1).
    static func interval(rate: Double, jitter: Double) -> Double {
        1 / abs(rate) * (1 + LiveStick.jitter * jitter)
    }

    private static func step(_ last: inout Double?, _ jitter: inout Double, rate: Double, now: Double,
                             random: () -> Double) -> Int {
        guard rate != 0 else {
            last = nil
            return 0
        }
        if let l = last {
            let due = l + interval(rate: rate, jitter: jitter)
            guard now >= due else { return 0 }
            // On time (within a poll or two): keep the cadence; far behind: from now.
            last = now - due < 0.03 ? due : now
        } else {
            last = now
        }
        jitter = min(max(random(), -1), 1)
        return rate > 0 ? 1 : -1
    }
}

/// Polls the pacer while the knob is held and sends the notches due.
@MainActor
final class LiveStickDriver {
    /// The finger's offset from the centre.
    var offset = CGSize.zero
    private var task: Task<Void, Never>?

    /// Starts sending: each notch due goes to `send` as -1, 0 or 1 per axis.
    func start(_ send: @escaping @MainActor (Int, Int) -> Void) {
        stop()
        let clock = ContinuousClock()
        let start = clock.now
        task = Task { [weak self] in
            var pacer = LiveStickPacer()
            while !Task.isCancelled, let self {
                let elapsed = (clock.now - start).components
                let now = Double(elapsed.seconds) + Double(elapsed.attoseconds) / 1e18
                let n = pacer.tick(LiveStick.rates(self.offset), now: now) { Double.random(in: -1...1) }
                if n.dx != 0 || n.dy != 0 { send(n.dx, n.dy) }
                try? await Task.sleep(for: .milliseconds(8))
            }
        }
    }

    func stop() {
        task?.cancel()
        task = nil
        offset = .zero
    }
}

/// The four corners the stick may sit in.
enum LiveStickCorner: String, CaseIterable {
    case topLeft = "tl", topRight = "tr", bottomLeft = "bl", bottomRight = "br"

    var left: Bool { self == .topLeft || self == .bottomLeft }
    var top: Bool { self == .topLeft || self == .topRight }

    /// The corner of the area's quarter a point is in.
    static func nearest(_ p: CGPoint, in area: CGSize) -> LiveStickCorner {
        switch (p.x < area.width / 2, p.y < area.height / 2) {
        case (true, true): .topLeft
        case (false, true): .topRight
        case (true, false): .bottomLeft
        case (false, false): .bottomRight
        }
    }

    /// The stick's centre in an area of that size.
    func stick(in area: CGSize) -> CGPoint {
        let r = LiveStick.inset + LiveStick.base / 2
        return CGPoint(x: left ? r : area.width - r, y: top ? r : area.height - r)
    }

    /// The ⌨ button's centre: above the stick in a bottom corner, below it in a top one.
    func keyboard(in area: CGSize) -> CGPoint {
        let s = stick(in: area)
        let d = LiveStick.base / 2 + LiveStick.gap + LiveStick.keyboardButton / 2
        return CGPoint(x: s.x, y: top ? s.y + d : s.y - d)
    }

    /// «Вставить»'s centre: stacked on ⌨, on its far side from the stick (LIVE-SPEC).
    func paste(in area: CGSize) -> CGPoint {
        let k = keyboard(in: area)
        let d = LiveStick.keyboardButton + LiveStick.gap
        return CGPoint(x: k.x, y: top ? k.y + d : k.y - d)
    }
}

/// The stick and the ⌨ button over the free area (`area` is its size).
struct LiveScrollStick: View {
    let area: CGSize
    /// The page's point (0…1) at the centre of what shows: the wheel's place, fixed for one drag.
    let anchor: () -> CGPoint
    /// A scroll at a page point by page pixels.
    let scroll: (CGPoint, CGVector) -> Void
    let showKeyboard: () -> Void
    /// The clipboard's text, from the system paste control (no permission prompt).
    let paste: @MainActor (String) -> Void

    @AppStorage(LiveStick.cornerKey) private var cornerStored = LiveStickCorner.bottomRight.rawValue
    @State private var knob = CGSize.zero
    /// While moving: the finger's travel since the press.
    @State private var moving: CGSize?
    @State private var grabbed = false
    @State private var fast = false
    @State private var idle = false
    @State private var driver = LiveStickDriver()
    @State private var hold: Task<Void, Never>?
    @State private var fade: Task<Void, Never>?

    private var corner: LiveStickCorner { LiveStickCorner(rawValue: cornerStored) ?? .bottomRight }

    var body: some View {
        let shift = moving ?? .zero
        let s = corner.stick(in: area), k = corner.keyboard(in: area), p = corner.paste(in: area)
        ZStack {
            pasteButton
                .position(x: p.x + shift.width, y: p.y + shift.height)
            keyboardButton
                .position(x: k.x + shift.width, y: k.y + shift.height)
            stick
                .position(x: s.x + shift.width, y: s.y + shift.height)
        }
        .frame(width: area.width, height: area.height)
        .opacity(idle ? LiveStick.idleOpacity : 1)
        .animation(.easeInOut(duration: 0.3), value: idle)
        .onAppear { rest() }
        .onDisappear {
            driver.stop()
            hold?.cancel()
            fade?.cancel()
        }
    }

    private var keyboardButton: some View {
        Button {
            rest()
            showKeyboard()
        } label: {
            Image(systemName: "keyboard")
                .font(.body.weight(.semibold))
                .foregroundStyle(Color(.label))
                .frame(width: LiveStick.keyboardButton, height: LiveStick.keyboardButton)
                .background(.regularMaterial, in: .circle)
                .overlay { Circle().strokeBorder(Color(.separator), lineWidth: 0.5) }
                .contentShape(.circle)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(L.Live.keyboard))
        .accessibilityIdentifier("live.keyboard")
    }

    /// The system `PasteButton`: icon only, a circle, in the accent. Its own label («Вставить») is VoiceOver's.
    private var pasteButton: some View {
        let paste = paste
        return PasteButton(payloadType: String.self) { strings in
            guard let text = strings.first else { return }
            Task { @MainActor in paste(text) }
        }
        .labelStyle(.iconOnly)
        .buttonBorderShape(.circle)
        .controlSize(.large)
        .tint(Color.accentColor)
        .frame(width: LiveStick.keyboardButton, height: LiveStick.keyboardButton)
        .accessibilityIdentifier("live.paste")
        .simultaneousGesture(TapGesture().onEnded { rest() })
    }

    private var stick: some View {
        ZStack {
            Circle().fill(.regularMaterial)
            Circle().strokeBorder(Color(.separator), lineWidth: 0.5)
            ForEach(0..<4) { i in
                Image(systemName: "chevron.up")
                    .font(.system(size: 10, weight: .bold))
                    .foregroundStyle(Color.secondary)
                    .offset(y: -(LiveStick.base / 2 - 9))
                    .rotationEffect(.degrees(Double(i) * 90))
            }
            Circle()
                .fill(Color(white: 0.96))
                .overlay { Circle().strokeBorder(Color.black.opacity(0.12), lineWidth: 0.5) }
                .shadow(color: .black.opacity(0.3), radius: 3, y: 1)
                .frame(width: LiveStick.knob, height: LiveStick.knob)
                .offset(knob)
        }
        .frame(width: LiveStick.base, height: LiveStick.base)
        .scaleEffect(moving == nil ? 1 : 1.12)
        .contentShape(.circle)
        .gesture(drag)
        .accessibilityElement()
        .accessibilityLabel(Text(L.Live.stick))
        .accessibilityIdentifier("live.stick")
        .accessibilityAction(named: Text(L.Live.stickUp)) { step(dx: 0, dy: -1) }
        .accessibilityAction(named: Text(L.Live.stickDown)) { step(dx: 0, dy: 1) }
        .accessibilityAction(named: Text(L.Live.stickLeft)) { step(dx: -1, dy: 0) }
        .accessibilityAction(named: Text(L.Live.stickRight)) { step(dx: 1, dy: 0) }
    }

    private var drag: some Gesture {
        // Global: the stick itself moves under the finger while it is carried to another corner.
        DragGesture(minimumDistance: 0, coordinateSpace: .global)
            .onChanged { v in
                if !grabbed { grab() }
                if moving != nil {
                    moving = v.translation
                    return
                }
                let t = v.translation
                let d = hypot(t.width, t.height)
                // Moved off the centre: no corner move.
                if d > LiveStick.deadZone { hold?.cancel() }
                let shown = min(d, LiveStick.travel)
                knob = d > 0 ? CGSize(width: t.width / d * shown, height: t.height / d * shown) : .zero
                driver.offset = t
                let top = LiveStick.speed(d) >= LiveStick.topBand
                if top, !fast { UIImpactFeedbackGenerator(style: .light).impactOccurred() }
                fast = top
            }
            .onEnded { v in
                if moving != nil {
                    let s = corner.stick(in: area)
                    let to = LiveStickCorner.nearest(CGPoint(x: s.x + v.translation.width, y: s.y + v.translation.height),
                                                     in: area)
                    withAnimation(.spring(duration: 0.3)) {
                        cornerStored = to.rawValue
                        moving = nil
                    }
                }
                release()
            }
    }

    /// The finger is down: the wheel's place is fixed for this drag, the notches start once it leaves the dead zone,
    /// and a still press picks the stick up.
    private func grab() {
        grabbed = true
        fade?.cancel()
        idle = false
        UISelectionFeedbackGenerator().selectionChanged()
        let at = anchor()
        let scroll = scroll
        driver.start { nx, ny in
            scroll(at, CGVector(dx: Double(nx) * LiveStick.notch, dy: Double(ny) * LiveStick.notch))
        }
        hold?.cancel()
        hold = Task {
            try? await Task.sleep(for: LiveStick.longPress)
            guard !Task.isCancelled, grabbed, moving == nil else { return }
            driver.stop()
            knob = .zero
            withAnimation(.spring(duration: 0.2)) { moving = .zero }
            UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        }
    }

    private func release() {
        grabbed = false
        fast = false
        hold?.cancel()
        driver.stop()
        withAnimation(.spring(duration: 0.25)) { knob = .zero }
        rest()
    }

    /// Full opacity now, faded after `idleAfter` without a touch.
    private func rest() {
        fade?.cancel()
        idle = false
        fade = Task {
            try? await Task.sleep(for: LiveStick.idleAfter)
            guard !Task.isCancelled, !grabbed else { return }
            idle = true
        }
    }

    /// A VoiceOver action: three notches one way, at once.
    private func step(dx: Double, dy: Double) {
        let n = LiveStick.notch * LiveStick.accessibilityNotches
        scroll(anchor(), CGVector(dx: dx * n, dy: dy * n))
        rest()
    }
}
