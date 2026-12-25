import Foundation
import HubKit
import Testing
import UIKit
@testable import FamilyHub

/// The scroll stick's speed curve and notch cadence, the keyboard's traits per field, and the keyboard's flow in the
/// model (JOY: option A, part 2, T1).
@MainActor
@Suite("Screen viewer: the stick and the keyboard")
struct LiveStickAndKeysTests {
    // MARK: The stick

    /// Dead zone 6 pt, then 2 + 22 u² notches a second with u = (d − 6) / 26, capped at 24.
    @Test func theSpeedCurve() {
        #expect(LiveStick.rates(.zero) == .zero)
        #expect(LiveStick.rates(CGSize(width: 0, height: 6)) == .zero)
        #expect(LiveStick.rates(CGSize(width: -4, height: 4)) == .zero)
        #expect(abs(LiveStick.rates(CGSize(width: 0, height: 6.01)).dy - 2) < 0.01)
        #expect(LiveStick.rates(CGSize(width: 0, height: 19)).dy == 2 + 22 * 0.25)
        #expect(LiveStick.rates(CGSize(width: 0, height: 32)).dy == 24)
        #expect(LiveStick.rates(CGSize(width: 0, height: 80)).dy == 24)
        // Pulled up and left: the page goes up and left (negative deltas).
        let up = LiveStick.rates(CGSize(width: 0, height: -32))
        #expect(up.dy == -24 && up.dx == 0)
        #expect(LiveStick.rates(CGSize(width: -32, height: 0)).dx == -24)
        // A diagonal splits the speed by the pull's direction.
        let diagonal = LiveStick.rates(CGSize(width: 30, height: 30))
        #expect(abs(diagonal.dx - 24 / 2.0.squareRoot()) < 0.001 && abs(diagonal.dy - diagonal.dx) < 0.001)
        // A pull nearly straight down does not drift sideways.
        let straight = LiveStick.rates(CGSize(width: 5, height: 30))
        #expect(straight.dx == 0 && straight.dy > 20)
        #expect(LiveStick.speed(LiveStick.deadZone) == 0)
        #expect(LiveStick.speed(LiveStick.deadZone + LiveStick.range) == 1)
    }

    /// Ticks every millisecond for `seconds` at a constant offset: the times of the notches each axis sent.
    private func notches(_ offset: CGSize, seconds: Double, random: @escaping () -> Double) -> (x: [Double], y: [Double]) {
        var pacer = LiveStickPacer()
        var xs: [Double] = [], ys: [Double] = []
        for ms in 0..<Int(seconds * 1000) {
            let now = Double(ms) / 1000
            let n = pacer.tick(LiveStick.rates(offset), now: now, random: random)
            if n.dx != 0 { xs.append(now) }
            if n.dy != 0 { ys.append(now) }
            #expect(abs(n.dx) <= 1 && abs(n.dy) <= 1)
        }
        return (xs, ys)
    }

    /// Full speed: 24 notches a second, the first at once, each interval 1/24 s ± 15 % (never a burst), and the
    /// intervals vary.
    @Test func notchesComeAtAHumanCadence() {
        var generator = SystemRandomNumberGenerator()
        let got = notches(CGSize(width: 0, height: 40), seconds: 2) { Double.random(in: -1...1, using: &generator) }
        #expect(got.x.isEmpty)
        #expect(got.y.first == 0)
        #expect((46...51).contains(got.y.count), "\(got.y.count)")
        let gaps = zip(got.y.dropFirst(), got.y).map { $0 - $1 }
        let base = 1.0 / 24
        for gap in gaps { #expect(gap >= base * 0.85 - 0.0011 && gap <= base * 1.15 + 0.0011, "\(gap)") }
        #expect(Set(gaps.map { ($0 * 1000).rounded() }).count > 3, "jittered")
        // The slowest: 2 a second, half a second apart.
        let slow = notches(CGSize(width: 0, height: 6.5), seconds: 1.9) { 0 }
        #expect(slow.y.count == 4)
        #expect(zip(slow.y.dropFirst(), slow.y).allSatisfy { abs($0 - $1 - 0.5) < 0.03 })
    }

    @Test func noNotchInTheDeadZoneAndBothAxesOnADiagonal() {
        let still = notches(CGSize(width: 3, height: -4), seconds: 1) { 0 }
        #expect(still.x.isEmpty && still.y.isEmpty)
        let diagonal = notches(CGSize(width: -30, height: 30), seconds: 1) { 0 }
        #expect((16...18).contains(diagonal.x.count) && diagonal.x.count == diagonal.y.count)
    }

    /// A stall (the app busy for a second) starts the cadence again from now: one notch, never the missed ones at once.
    @Test func aStallSendsNoBurst() {
        var pacer = LiveStickPacer()
        let rates = LiveStick.rates(CGSize(width: 0, height: 40))
        #expect(pacer.tick(rates, now: 0, random: { 0 }).dy == 1)
        #expect(pacer.tick(rates, now: 1, random: { 0 }).dy == 1)
        #expect(pacer.tick(rates, now: 1.001, random: { 0 }).dy == 0)
        #expect(pacer.tick(rates, now: 1.0005 + 1.0 / 24, random: { 0 }).dy == 1)
        // Back in the dead zone, then out again: the first notch at once.
        let rest = pacer.tick(.zero, now: 1.1, random: { 0 })
        #expect(rest.dx == 0 && rest.dy == 0)
        #expect(pacer.tick(rates, now: 1.101, random: { 0 }).dy == 1)
    }

    @Test func theCornerIsTheQuarterTheStickIsDroppedIn() {
        let area = CGSize(width: 390, height: 600)
        #expect(LiveStickCorner.nearest(CGPoint(x: 10, y: 10), in: area) == .topLeft)
        #expect(LiveStickCorner.nearest(CGPoint(x: 300, y: 100), in: area) == .topRight)
        #expect(LiveStickCorner.nearest(CGPoint(x: 100, y: 500), in: area) == .bottomLeft)
        #expect(LiveStickCorner.nearest(CGPoint(x: 380, y: 590), in: area) == .bottomRight)
        // 14 pt in from the corner; the ⌨ button above the stick at the bottom, below it at the top.
        #expect(LiveStickCorner.bottomRight.stick(in: area) == CGPoint(x: 390 - 46, y: 600 - 46))
        #expect(LiveStickCorner.topLeft.stick(in: area) == CGPoint(x: 46, y: 46))
        #expect(abs(LiveStickCorner.bottomRight.keyboard(in: area).y - (600 - 46 - 64)) < 0.001)
        #expect(abs(LiveStickCorner.topLeft.keyboard(in: area).y - (46 + 64)) < 0.001)
    }

    // MARK: The keyboard's traits

    @Test func eachFieldKindHasItsKeyboard() {
        func traits(_ kind: LiveFieldKind, mode: String = "", enter: String = "", otp: Bool = false) -> LiveKeyTraits {
            LiveKeyTraits.of(LiveFocus(editable: true, kind: kind, mode: mode, enter: enter, otp: otp))
        }
        #expect(LiveKeyTraits.of(nil) == LiveKeyTraits())
        #expect(LiveKeyTraits.of(.blur) == LiveKeyTraits())
        #expect(traits(.text) == LiveKeyTraits())
        #expect(traits(.email).keyboard == .emailAddress)
        #expect(traits(.tel).keyboard == .phonePad)
        #expect(traits(.number).keyboard == .decimalPad)
        #expect(traits(.url).keyboard == .URL)
        #expect(traits(.search) == LiveKeyTraits(keyboard: .webSearch, returnKey: .search))
        #expect(traits(.textarea).keyboard == .default)
        #expect(traits(.other).keyboard == .default)
        // A password: secure entry (no suggestions, no learning, no other keyboards), and no AutoFill of the phone's own.
        #expect(traits(.password) == LiveKeyTraits(secure: true))
        #expect(traits(.password, otp: true) == LiveKeyTraits(secure: true))
        // A one-time code: the SMS code suggestion, on the number pad when the field asks for digits.
        #expect(traits(.text, mode: "numeric", otp: true) == LiveKeyTraits(keyboard: .numberPad, content: .oneTimeCode))
        // `inputmode` comes before the kind, as in a browser.
        #expect(traits(.text, mode: "numeric").keyboard == .numberPad)
        #expect(traits(.text, mode: "decimal").keyboard == .decimalPad)
        #expect(traits(.text, mode: "tel").keyboard == .phonePad)
        #expect(traits(.text, mode: "email").keyboard == .emailAddress)
        #expect(traits(.text, mode: "url").keyboard == .URL)
        #expect(traits(.text, mode: "search").keyboard == .webSearch)
        #expect(traits(.email, mode: "text").keyboard == .default)
        #expect(traits(.email, mode: "none").keyboard == .emailAddress)
        // `enterkeyhint` names the return key.
        #expect(traits(.email, enter: "next").returnKey == .next)
        #expect(traits(.text, enter: "go").returnKey == .go)
        #expect(traits(.text, enter: "done").returnKey == .done)
        #expect(traits(.text, enter: "send").returnKey == .send)
        #expect(traits(.text, enter: "search").returnKey == .search)
        #expect(traits(.search, enter: "go").returnKey == .go)
        #expect(traits(.text, enter: "previous").returnKey == .default)
    }

    /// The hidden field keeps nothing: every insert goes out and it stays empty; Backspace on it, return and its
    /// traits reach the page's side.
    @Test func theHiddenFieldStaysEmptyAndPassesEverythingOn() {
        let field = LiveKeyTextField(frame: CGRect(x: 0, y: 0, width: 1, height: 1))
        var texts: [String] = [], keys: [LiveKey] = []
        field.onText = { texts.append($0) }
        field.onKey = { keys.append($0) }
        #expect(field.textField(field, shouldChangeCharactersInRanges: [NSValue(range: NSRange(location: 0, length: 0))],
                                replacementString: "a") == false)
        #expect(field.textField(field, shouldChangeCharactersInRanges: [NSValue(range: NSRange(location: 0, length: 0))],
                                replacementString: "4821 09") == false)
        field.deleteBackward()
        #expect(field.textFieldShouldReturn(field) == false)
        #expect(texts == ["a", "4821 09"])
        #expect(keys == [.backspace, .enter])
        #expect((field.text ?? "").isEmpty)
        #expect(field.hasText)
        #expect(field.autocorrectionType == .no && field.autocapitalizationType == .none
            && field.spellCheckingType == .no)
        field.apply(LiveKeyTraits.of(LiveFocus(editable: true, kind: .password)))
        #expect(field.isSecureTextEntry)
        field.apply(LiveKeyTraits.of(LiveFocus(editable: true, kind: .email, enter: "next")))
        #expect(!field.isSecureTextEntry && field.keyboardType == .emailAddress && field.returnKeyType == .next)
    }

    // MARK: The keyboard's flow

    private static let email = LiveFocus(editable: true, kind: .email, mode: "email", enter: "next",
                                         rect: CGRect(x: 0.2, y: 0.2, width: 0.3, height: 0.05))
    private static let password = LiveFocus(editable: true, kind: .password,
                                            rect: CGRect(x: 0.2, y: 0.3, width: 0.3, height: 0.05))

    private func live() async throws -> (LiveViewerModel, ManualLiveConnection) {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.keyboardGrace = .milliseconds(150)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        #expect(await eventually { model.acceptsInput })
        return (model, line)
    }

    @Test func aFocusedFieldRaisesTheKeyboardAndABlurLowersIt() async throws {
        let (model, line) = try await live()
        #expect(!model.keyboard)
        line.emit(.message(.focus(Self.email)))
        #expect(await eventually { model.keyboard })
        #expect(model.focus == Self.email)
        #expect(model.focusCount == 1)
        line.emit(.message(.focus(.blur)))
        #expect(await eventually { !model.keyboard })
        #expect(model.focus == nil)
    }

    /// A tap outside the field keeps the keyboard a moment for the next report: a tap into another field does not
    /// flicker, a tap on nothing lowers it; a tap on the field itself keeps it.
    @Test func aTapOutsideTheFieldLowersTheKeyboardUnlessAnotherFieldComes() async throws {
        let (model, line) = try await live()
        line.emit(.message(.focus(Self.email)))
        #expect(await eventually { model.keyboard })
        model.tap(x: 0.3, y: 0.22)
        try await Task.sleep(for: .milliseconds(250))
        #expect(model.keyboard, "a tap on the field keeps it")
        model.tap(x: 0.3, y: 0.32)
        line.emit(.message(.focus(Self.password)))
        try await Task.sleep(for: .milliseconds(250))
        #expect(model.keyboard, "another field came within the grace")
        #expect(model.focus == Self.password)
        model.tap(x: 0.9, y: 0.9)
        #expect(model.keyboard, "the grace first")
        #expect(await eventually { !model.keyboard })
        // The page's field still has the focus (no blur came): a tap on it raises the keyboard again.
        #expect(model.focus == Self.password)
        let count = model.focusCount
        model.tap(x: 0.3, y: 0.32)
        #expect(model.keyboard)
        #expect(model.focusCount == count + 1)
    }

    /// «Скрыть» lowers it and keeps the page's field; ⌨ raises it by hand with no field reported; the stick hides
    /// while it is up.
    @Test func hideAndTheKeyboardButton() async throws {
        let (model, line) = try await live()
        line.emit(.message(.frame(FakeLiveFrameJPEG.data)))
        #expect(await eventually { model.frame != nil })
        #expect(model.showsStick)
        // A control screen with no words and no hub line has no bottom bar at all (T1).
        #expect(!LiveBottomBar.shows(model))
        model.showKeyboard()
        #expect(model.keyboard && model.focus == nil)
        #expect(!model.showsStick)
        model.hideKeyboard()
        #expect(!model.keyboard && model.showsStick)
        line.emit(.message(.focus(Self.email)))
        #expect(await eventually { model.keyboard })
        model.hideKeyboard()
        #expect(!model.keyboard && model.focus == Self.email)
    }

    /// The keyboard goes with the screen: on «Готово», on watch, and on a dropped line.
    @Test func theKeyboardGoesWithDoneWatchAndADrop() async throws {
        var (model, line) = try await live()
        line.emit(.message(.focus(Self.email)))
        #expect(await eventually { model.keyboard })
        line.emitState("watching")
        #expect(await eventually { model.watching })
        #expect(!model.keyboard && model.focus == nil)

        (model, line) = try await live()
        line.emit(.message(.focus(Self.email)))
        #expect(await eventually { model.keyboard })
        line.close(code: LiveClose.abnormal)
        #expect(await eventually { model.phase == .reconnecting })
        #expect(!model.keyboard && model.focus == nil)

        (model, line) = try await live()
        line.emit(.message(.focus(Self.email)))
        #expect(await eventually { model.keyboard })
        model.done()
        #expect(!model.keyboard && model.focus == nil)
    }

    @Test func typingGoesLiveAsTextAndKeys() async throws {
        let (model, line) = try await live()
        line.emit(.message(.focus(Self.email)))
        #expect(await eventually { model.keyboard })
        model.type("o")
        model.type("k")
        model.press(.backspace)
        model.press(.tab)
        model.press(.enter)
        model.type("")
        #expect(await eventually { line.sent.count == 8 })
        #expect(line.sent == [.text("o"), .text("k"), .key(.down, .backspace), .key(.up, .backspace),
                              .key(.down, .tab), .key(.up, .tab), .key(.down, .enter), .key(.up, .enter)])
    }
}
