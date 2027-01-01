import Foundation
import XCTest

/// The screen viewer on the fake hub's live session (`-fakeLive`): a tap on the picture is a click at that point of the
/// page, the field's text and «Done» reach the module, and the end cards show.
@MainActor
final class LiveViewerUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    override func tearDown() {
        // The device's orientation outlives a test (XCTest tears down on the main thread).
        MainActor.assumeIsolated { XCUIDevice.shared.orientation = .portrait }
    }

    /// Waits until `condition` holds, up to `timeout` seconds.
    private func until(_ timeout: TimeInterval = 5, _ condition: () -> Bool) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if condition() { return true }
            UITestLaunch.pause(0.2)
        }
        return condition()
    }

    /// The page's point (0…1) under the centre of the frame's area, by the zoomed picture's frame on screen.
    private func pagePointUnderCentre(_ app: XCUIApplication) -> CGPoint {
        let p = app.images["Page screen"].frame, b = app.scrollViews["live.frame"].frame
        return CGPoint(x: (b.midX - p.minX) / p.width, y: (b.midY - p.minY) / p.height)
    }

    private func launch(_ state: String) -> (XCUIApplication, URL) {
        let log = FileManager.default.temporaryDirectory.appending(path: "live-\(UUID().uuidString).log")
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakeLive", state, "-fakeLiveLog", log.path])
        return (app, log)
    }

    /// The messages the fake module received.
    private func received(_ log: URL) -> [[String: Any]] {
        let text = (try? String(contentsOf: log, encoding: .utf8)) ?? ""
        return text.split(separator: "\n").compactMap {
            try? JSONSerialization.jsonObject(with: Data($0.utf8)) as? [String: Any]
        }
    }

    private func waitFor(_ log: URL, count: Int, timeout: TimeInterval = 5) -> [[String: Any]] {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end, received(log).count < count { UITestLaunch.pause(0.1) }
        return received(log)
    }

    func testATapClicksThatPointOfThePageAndDoneReachesTheModule() throws {
        let (app, log) = launch("live")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10), "the picture shows")
        let done = app.buttons["Done"]
        XCTAssertTrue(done.waitForExistence(timeout: 5))
        let enabled = NSPredicate(format: "isEnabled == true")
        expectation(for: enabled, evaluatedWith: done)
        waitForExpectations(timeout: 5)
        // T1: no text bar.
        XCTAssertFalse(app.buttons["Type"].exists)

        // A quarter across, three quarters down.
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.75)).tap()
        // A single tap waits for the double tap to fail: give it the moment.
        var got = waitFor(log, count: 3)
        let pointers = got.filter { $0["t"] as? String == "pointer" }
        XCTAssertEqual(pointers.map { $0["phase"] as? String }, ["down", "up"])
        let x = try XCTUnwrap(pointers.first?["x"] as? Double)
        let y = try XCTUnwrap(pointers.first?["y"] as? Double)
        XCTAssertEqual(x, 0.25, accuracy: 0.02)
        XCTAssertEqual(y, 0.75, accuracy: 0.02)
        XCTAssertEqual(got.first?["t"] as? String, "hello")
        // Not a field: no keyboard.
        XCTAssertFalse(app.keyboards.firstMatch.waitForExistence(timeout: 1))

        done.tap()
        XCTAssertTrue(app.staticTexts["Your assistant carries on."].waitForExistence(timeout: 5))
        got = waitFor(log, count: 4)
        XCTAssertEqual(got.last?["t"] as? String, "done")
        try UITestLaunch.tapButton(app, "Close")
        XCTAssertFalse(app.images["Page screen"].waitForExistence(timeout: 2))
    }

    /// The fake page's fields (FakeHub's drawn page, 1280 × 800): the e-mail's and the password's centres.
    private static let emailField = CGVector(dx: 395.0 / 1280, dy: 188.0 / 800)
    private static let passwordField = CGVector(dx: 395.0 / 1280, dy: 258.0 / 800)

    /// The element by its identifier, whatever its kind.
    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// Taps a button of the row on the keyboard where it is on screen. XCTest's own `tap()` at times finds no hit point
    /// for a view that lies in the keyboard's window («Computed hit point {-1, -1}» in the runner's log) and touches
    /// nothing.
    private func tapOnKeyboardRow(_ app: XCUIApplication, _ id: String) {
        let button = app.buttons[id]
        XCTAssertTrue(button.waitForExistence(timeout: 5), "\(id) shows")
        button.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
    }

    /// The keys and texts the module received after the first `skip` messages, as `text:…` and `down:Key`/`up:Key`.
    private func typed(_ log: URL, after skip: Int) -> [String] {
        received(log).dropFirst(skip).compactMap { m in
            switch m["t"] as? String {
            case "text": "text:\(m["text"] as? String ?? "")"
            case "key": "\(m["phase"] as? String ?? ""):\(m["key"] as? String ?? "")"
            default: nil
            }
        }
    }

    /// JOY part 2: a tap into the page's e-mail field raises the e-mail keyboard (the module's `focus`), the picture
    /// zooms the field above it, and each character goes live; Backspace, return and «Tab» go as keys, a password
    /// field gets secure entry, and «Hide» lowers it with the stick back.
    func testATapIntoAFieldRaisesTheKeyboardAndTypesLive() throws {
        let (app, log) = launch("live")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
        let stick = element(app, "live.stick")
        XCTAssertTrue(stick.waitForExistence(timeout: 5), "the stick shows in control")
        UITestLaunch.pause(1)
        let rest = page.frame

        page.coordinate(withNormalizedOffset: Self.emailField).tap()
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "the keyboard rises for the field")
        XCTAssertTrue(app.textFields["live.keys"].waitForExistence(timeout: 2))
        XCTAssertTrue(keyboard.keys["@"].waitForExistence(timeout: 2), "the e-mail keyboard")
        XCTAssertTrue(stick.waitForNonExistence(timeout: 3), "the stick hides with the keyboard")
        // The picture zoomed in, the field above the keyboard and inside the area.
        let box = app.scrollViews["live.frame"]
        XCTAssertTrue(until { page.frame.width > rest.width * 1.5 }, "zoomed: \(page.frame) vs \(rest)")
        UITestLaunch.pause(0.5)
        let fieldY = page.frame.minY + Self.emailField.dy * page.frame.height
        XCTAssertLessThan(fieldY, keyboard.frame.minY - 10, "the field above the keyboard")
        XCTAssertGreaterThan(fieldY, box.frame.minY, "the field inside the area")
        XCTAssertLessThanOrEqual(box.frame.maxY, keyboard.frame.minY + 1, "the area ends at the keyboard")
        let before = received(log).count

        app.typeText("ab")
        app.typeText(XCUIKeyboardKey.delete.rawValue)
        app.typeText("\n")
        XCTAssertTrue(until { self.typed(log, after: before).count >= 5 })
        let got = typed(log, after: before)
        XCTAssertEqual(got.filter { $0.hasPrefix("text:") }.map { $0.dropFirst(5) }.joined(), "ab")
        XCTAssertEqual(got.filter { !$0.hasPrefix("text:") }, ["down:Backspace", "up:Backspace", "down:Enter", "up:Enter"])

        // «Tab»: the module moves to the password field, and the keyboard turns secure.
        tapOnKeyboardRow(app, "live.keys.tab")
        XCTAssertTrue(app.secureTextFields["live.keys"].waitForExistence(timeout: 5), "secure entry for a password")
        XCTAssertEqual(Array(typed(log, after: before).suffix(2)), ["down:Tab", "up:Tab"])

        tapOnKeyboardRow(app, "live.keys.hide")
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "«Hide» lowers it")
        XCTAssertTrue(stick.waitForExistence(timeout: 5), "the stick is back")
        // A tap on the focused field raises it again.
        page.coordinate(withNormalizedOffset: Self.passwordField).tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "a tap on the field raises it again")
    }

    /// JOY part 1: pulling the stick down scrolls the page down in single notches at one anchor; a long press moves it
    /// to another corner (and sends nothing); ⌨ raises the keyboard by hand.
    func testTheStickScrollsInNotchesMovesToAnotherCornerAndRaisesTheKeyboard() throws {
        let (app, log) = launch("live")
        XCTAssertTrue(app.images["Page screen"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
        let stick = element(app, "live.stick")
        XCTAssertTrue(stick.waitForExistence(timeout: 5))
        XCTAssertEqual(stick.label, "Scroll the page")
        let box = app.scrollViews["live.frame"]
        // Bottom right of the area by default.
        XCTAssertGreaterThan(stick.frame.midX, box.frame.midX)
        XCTAssertGreaterThan(stick.frame.midY, box.frame.midY)
        UITestLaunch.pause(0.5)

        let centre = stick.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        centre.press(forDuration: 0.05, thenDragTo: centre.withOffset(CGVector(dx: 0, dy: 40)), withVelocity: .slow,
                     thenHoldForDuration: 1.5)
        UITestLaunch.pause(0.5)
        let wheels = received(log).filter { $0["t"] as? String == "wheel" }
        XCTAssertGreaterThanOrEqual(wheels.count, 8, "\(wheels.count) notches")
        XCTAssertLessThanOrEqual(wheels.count, 60)
        for w in wheels {
            XCTAssertEqual(w["dy"] as? Double, 100, "one notch down each")
            XCTAssertEqual(w["dx"] as? Double, 0)
            // The wheel's place: the centre of what shows (zoom 1: the page's centre), the same for the whole drag.
            XCTAssertEqual(w["x"] as? Double ?? 0, 0.5, accuracy: 0.01)
            XCTAssertEqual(w["y"] as? Double ?? 0, 0.5, accuracy: 0.01)
        }
        // Released: the page stops.
        let sent = received(log).count
        UITestLaunch.pause(1)
        XCTAssertEqual(received(log).count, sent, "nothing after the release")

        // A long press, then a drag to the top left: the stick moves there, and nothing goes to the page.
        stick.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 1.0, thenDragTo: box.coordinate(withNormalizedOffset: CGVector(dx: 0.2, dy: 0.2)))
        XCTAssertTrue(until { stick.frame.midX < box.frame.midX && stick.frame.midY < box.frame.midY },
                      "moved: \(stick.frame) in \(box.frame)")
        XCTAssertEqual(received(log).count, sent, "a move sends nothing")
        // ⌨ (below the stick in a top corner) raises the keyboard by hand.
        let keys = app.buttons["live.keyboard"]
        XCTAssertTrue(keys.exists)
        XCTAssertGreaterThan(keys.frame.midY, stick.frame.midY)
        keys.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        tapOnKeyboardRow(app, "live.keys.hide")
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5))

        // Back to the bottom right, as it began (the corner is kept on the device).
        XCTAssertTrue(stick.waitForExistence(timeout: 5))
        stick.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 1.0, thenDragTo: box.coordinate(withNormalizedOffset: CGVector(dx: 0.85, dy: 0.85)))
        XCTAssertTrue(until { stick.frame.midX > box.frame.midX && stick.frame.midY > box.frame.midY })
    }

    private static let watchStrip = "Your assistant is working — you’re watching"

    /// The watch mode (W0): a view-only screen sends nothing; «Take control» sends `take` and the screen becomes the
    /// person's on the module's `live`; «Done» hands it back, and the viewer stays open in watch.
    func testWatchTakeControlAndDoneReturnsToWatch() throws {
        let (app, log) = launch("watch")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10), "the picture shows")
        XCTAssertTrue(app.staticTexts[Self.watchStrip].waitForExistence(timeout: 5), "the strip shows")
        let take = app.buttons["Take control"]
        XCTAssertTrue(take.waitForExistence(timeout: 5))
        expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: take)
        waitForExpectations(timeout: 5)
        // No «Done», no stick, no keyboard while watching.
        XCTAssertFalse(app.buttons["Done"].exists && app.buttons["Done"].isHittable)
        XCTAssertFalse(app.keyboards.firstMatch.exists)
        XCTAssertFalse(element(app, "live.stick").exists)
        XCTAssertFalse(app.buttons["live.keyboard"].exists)

        // A tap on the picture goes nowhere; the zoom works, in and out.
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.75)).tap()
        let rest = page.frame
        let box = app.scrollViews["live.frame"]
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).doubleTap()
        XCTAssertTrue(until { page.frame.width > rest.width * 1.5 }, "the zoom works while watching")
        // Upright, the double tap fills the area's height: no bands above and below.
        XCTAssertTrue(until { page.frame.height >= box.frame.height - 1 }, "\(page.frame) in \(box.frame)")
        box.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).doubleTap()
        XCTAssertTrue(until { abs(page.frame.width - rest.width) < 2 }, "and back")
        UITestLaunch.pause(1.5)
        XCTAssertEqual(received(log).compactMap { $0["t"] as? String }, ["hello"], "nothing but hello while watching")

        // Since T1 control has no field: its line alone is shorter than the watch strip, so its area is taller.
        let watchArea = box.frame
        try UITestLaunch.tapButton(app, "Take control")
        var got = waitFor(log, count: 2)
        XCTAssertEqual(got.last?["t"] as? String, "take")
        XCTAssertTrue(app.staticTexts[Self.watchStrip].waitForNonExistence(timeout: 5), "the strip goes")
        XCTAssertTrue(app.staticTexts["You’re in control: your assistant waits until you tap Done."]
            .waitForExistence(timeout: 5))
        let done = app.buttons["Done"]
        XCTAssertTrue(done.waitForExistence(timeout: 5))
        expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: done)
        waitForExpectations(timeout: 5)
        // The picture re-fitted to control's taller area.
        XCTAssertTrue(until { box.frame.height > watchArea.height + 20 }, "\(box.frame) vs \(watchArea)")
        UITestLaunch.pause(0.5)

        // Now a tap clicks the page, at the right point.
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.75)).tap()
        got = waitFor(log, count: 4)
        let pointers = got.filter { $0["t"] as? String == "pointer" }
        XCTAssertEqual(pointers.map { $0["phase"] as? String }, ["down", "up"])
        XCTAssertEqual(try XCTUnwrap(pointers.first?["x"] as? Double), 0.25, accuracy: 0.02)
        XCTAssertEqual(try XCTUnwrap(pointers.first?["y"] as? Double), 0.75, accuracy: 0.02)

        done.tap()
        got = waitFor(log, count: 5)
        XCTAssertEqual(got.last?["t"] as? String, "done")
        // Back in watch, on the same screen: no done card.
        XCTAssertTrue(app.staticTexts[Self.watchStrip].waitForExistence(timeout: 5), "the strip is back")
        XCTAssertTrue(app.buttons["Take control"].exists)
        XCTAssertFalse(app.staticTexts["Your assistant carries on."].exists)
        XCTAssertTrue(page.exists)
    }

    /// A hand-off while watching: control with the hub's line, and «Done» returns to watch.
    func testAHandOffWhileWatchingAsksThePersonToStepIn() throws {
        let (app, log) = launch("handoff")
        XCTAssertTrue(app.images["Page screen"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["Your assistant asks you to step in"].waitForExistence(timeout: 15))
        XCTAssertFalse(app.staticTexts[Self.watchStrip].exists)
        let done = app.buttons["Done"]
        expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: done)
        waitForExpectations(timeout: 5)
        // The picture re-fitted to control's area: a tap lands at the right page point.
        UITestLaunch.pause(0.5)
        app.images["Page screen"].coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.75)).tap()
        let pointers = waitFor(log, count: 3).filter { $0["t"] as? String == "pointer" }
        XCTAssertEqual(pointers.count, 2)
        XCTAssertEqual(try XCTUnwrap(pointers.first?["x"] as? Double), 0.25, accuracy: 0.02)
        XCTAssertEqual(try XCTUnwrap(pointers.first?["y"] as? Double), 0.75, accuracy: 0.02)
        done.tap()
        XCTAssertEqual(waitFor(log, count: 4).last?["t"] as? String, "done")
        XCTAssertTrue(app.staticTexts[Self.watchStrip].waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["Your assistant asks you to step in"].exists)
    }

    /// «Dark screen» (DV): the moon switch is in the top bar in watch and in control, and each tap flips it. It ends as it
    /// began (the setting lives on the device).
    func testTheDarkScreenSwitchFlipsInWatchAndInControl() throws {
        let (app, log) = launch("watch")
        XCTAssertTrue(app.images["Page screen"].waitForExistence(timeout: 10))
        let toggle = app.descendants(matching: .any).matching(identifier: "live.darkScreen").firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 5), "the switch shows in watch")
        XCTAssertEqual(toggle.label, "Dark screen")
        // A toggle reads its state as a value ("1"/"0") or as selected, by its kind.
        func on() -> Bool { toggle.isSelected || ["1", "on"].contains((toggle.value as? String)?.lowercased()) }
        let start = on()
        toggle.tap()
        XCTAssertTrue(until { on() != start }, "a tap flips it in watch")

        try UITestLaunch.tapButton(app, "Take control")
        XCTAssertTrue(app.staticTexts["You’re in control: your assistant waits until you tap Done."]
            .waitForExistence(timeout: 5))
        XCTAssertTrue(toggle.exists, "the switch shows in control")
        XCTAssertEqual(on(), !start, "the choice stays")
        toggle.tap()
        XCTAssertTrue(until { on() == start }, "a tap flips it in control")
        // The switch is the viewer's own: nothing of it reaches the module.
        XCTAssertEqual(received(log).compactMap { $0["t"] as? String }, ["hello", "take"])
    }

    /// Two fingers zoom the picture: a tap then lands on the zoomed point, not on the box's.
    func testATapUnderZoomClicksTheZoomedPoint() throws {
        let (app, log) = launch("live")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
        UITestLaunch.pause(1)
        // A double tap at the top left quarter zooms in around it (upright: the picture fills the height).
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.25)).doubleTap()
        UITestLaunch.pause(1)
        XCTAssertTrue(received(log).filter { $0["t"] as? String == "pointer" }.isEmpty, "a double tap is no click")
        // A tap at the centre of the area clicks the zoomed picture's point under it, exactly.
        let box = app.scrollViews["live.frame"]
        XCTAssertTrue(box.exists)
        let expected = pagePointUnderCentre(app)
        XCTAssertEqual(expected.x, 0.25, accuracy: 0.15, "zoomed around the double tap")
        box.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        let got = waitFor(log, count: 3).filter { $0["t"] as? String == "pointer" }
        XCTAssertEqual(got.count, 2)
        let x = try XCTUnwrap(got.first?["x"] as? Double)
        let y = try XCTUnwrap(got.first?["y"] as? Double)
        XCTAssertEqual(x, expected.x, accuracy: 0.02)
        XCTAssertEqual(y, expected.y, accuracy: 0.02)
    }

    /// Landscape in control: the picture gets more height, a tap clicks exactly, and zoomed it fills the area.
    func testLandscapeInControlGivesTheFrameMoreHeightAndTapsStayExact() throws {
        let (app, log) = launch("live")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
        UITestLaunch.pause(1)
        let portrait = page.frame.height
        XCUIDevice.shared.orientation = .landscapeLeft
        XCTAssertTrue(until { page.frame.height > portrait + 4 }, "landscape: \(page.frame.height) vs \(portrait)")
        UITestLaunch.pause(1)
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        var got = waitFor(log, count: 3).filter { $0["t"] as? String == "pointer" }
        XCTAssertEqual(got.count, 2)
        XCTAssertEqual(try XCTUnwrap(got.first?["x"] as? Double), 0.5, accuracy: 0.02)
        XCTAssertEqual(try XCTUnwrap(got.first?["y"] as? Double), 0.5, accuracy: 0.02)
        // Zoomed, the picture fills the area's whole height, and a tap still lands exactly.
        let box = app.scrollViews["live.frame"]
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).doubleTap()
        XCTAssertTrue(until { page.frame.height >= box.frame.height - 1 }, "zoomed fills the height")
        UITestLaunch.pause(1)
        let expected = pagePointUnderCentre(app)
        box.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        got = waitFor(log, count: 5).filter { $0["t"] as? String == "pointer" }
        XCTAssertEqual(got.count, 4)
        XCTAssertEqual(try XCTUnwrap(got.last?["x"] as? Double), expected.x, accuracy: 0.02)
        XCTAssertEqual(try XCTUnwrap(got.last?["y"] as? Double), expected.y, accuracy: 0.02)
    }

    /// Landscape in watch: more height, the zoom works, no tap reaches the page; «Take control» still works there.
    func testLandscapeInWatchZoomsAndSendsNothingUntilTakeControl() throws {
        let (app, log) = launch("watch")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Take control"].waitForExistence(timeout: 5))
        UITestLaunch.pause(1)
        let portrait = page.frame.height
        XCUIDevice.shared.orientation = .landscapeLeft
        XCTAssertTrue(until { page.frame.height > portrait + 4 }, "landscape: \(page.frame.height) vs \(portrait)")
        UITestLaunch.pause(1)
        let rest = page.frame
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).doubleTap()
        XCTAssertTrue(until { page.frame.width > rest.width * 1.5 }, "the zoom works while watching")
        UITestLaunch.pause(1)
        app.scrollViews["live.frame"].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        UITestLaunch.pause(1.5)
        XCTAssertEqual(received(log).compactMap { $0["t"] as? String }, ["hello"], "nothing but hello while watching")
        try UITestLaunch.tapButton(app, "Take control")
        XCTAssertEqual(waitFor(log, count: 2).last?["t"] as? String, "take")
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
    }

    // MARK: LIVE-SPEC: the address bar, «Paste», ripples

    /// The paste control above ⌨: the system `PasteButton` (its own label), by the identifier or the label.
    private func pasteButton(_ app: XCUIApplication) -> XCUIElement {
        let byID = element(app, "live.paste")
        return byID.exists ? byID : app.buttons["Paste"]
    }

    /// Watch: the domain shows read-only; no ↻, no editing, no «Paste». Control (after «Take control») has them.
    func testWatchShowsTheDomainWithoutEditReloadOrPaste() throws {
        let (app, log) = launch("watch")
        XCTAssertTrue(app.images["Page screen"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Take control"].waitForExistence(timeout: 5))
        let address = element(app, "live.address")
        XCTAssertTrue(address.waitForExistence(timeout: 5), "the domain shows in watch")
        XCTAssertEqual(address.value as? String, "shop.example.net")
        XCTAssertFalse(app.buttons["live.reload"].exists, "no ↻ in watch")
        XCTAssertFalse(pasteButton(app).exists, "no «Paste» in watch")
        address.tap()
        XCTAssertFalse(app.textFields["live.address.field"].waitForExistence(timeout: 1.5), "no editing in watch")
        XCTAssertEqual(received(log).compactMap { $0["t"] as? String }, ["hello"])

        try UITestLaunch.tapButton(app, "Take control")
        XCTAssertTrue(app.buttons["live.reload"].waitForExistence(timeout: 5), "↻ in control")
        XCTAssertEqual(app.buttons["live.reload"].label, "Reload page")
        XCTAssertTrue(until { self.pasteButton(app).exists }, "«Paste» in control")
        let paste = pasteButton(app), keys = app.buttons["live.keyboard"], stick = element(app, "live.stick")
        XCTAssertTrue(keys.exists)
        // Stacked: «Paste» directly above ⌨, both above the stick (its default corner is the bottom right).
        XCTAssertLessThan(paste.frame.midY, keys.frame.midY)
        XCTAssertLessThan(keys.frame.midY, stick.frame.midY)
        XCTAssertEqual(paste.frame.midX, keys.frame.midX, accuracy: 2)
    }

    /// A tap on the pill edits the full address; Go sends `navigate` with a bare host made https, and the pill shows
    /// the new domain. A refused address comes back as the notice line.
    func testEditingTheAddressNavigatesAndARefusalShowsAsALine() throws {
        let (app, log) = launch("live")
        XCTAssertTrue(app.images["Page screen"].waitForExistence(timeout: 10))
        let done = app.buttons["Done"]
        XCTAssertTrue(done.waitForExistence(timeout: 5))
        expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: done)
        waitForExpectations(timeout: 5)
        let address = element(app, "live.address")
        XCTAssertTrue(address.waitForExistence(timeout: 5))
        XCTAssertEqual(address.value as? String, "shop.example.net")

        func go(_ text: String) {
            address.tap()
            let field = app.textFields["live.address.field"]
            XCTAssertTrue(field.waitForExistence(timeout: 5), "the pill turns into a field")
            XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "with the keyboard")
            let current = field.value as? String ?? ""
            field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: current.count + 1))
            field.typeText(text + "\n")
            XCTAssertTrue(field.waitForNonExistence(timeout: 5), "Go closes the field")
        }

        go("4pda.to")
        XCTAssertTrue(until { self.received(log).contains { $0["t"] as? String == "navigate" } })
        let nav = received(log).filter { $0["t"] as? String == "navigate" }
        XCTAssertEqual(nav.map { $0["url"] as? String }, ["https://4pda.to"])
        XCTAssertTrue(until { address.value as? String == "4pda.to" }, "the pill shows the new domain")

        go("refused.example")
        let notice = element(app, "live.notice")
        XCTAssertTrue(notice.waitForExistence(timeout: 5), "the refusal's line")
        XCTAssertEqual(notice.label, "This address is closed to the browser")
        XCTAssertEqual(received(log).filter { $0["t"] as? String == "navigate" }.last?["url"] as? String,
                       "https://refused.example")
        XCTAssertTrue(notice.waitForNonExistence(timeout: 8), "the line goes by itself")
    }

    /// «Cancel» closes the field without sending anything; ↻ sends `reload`.
    func testReloadSendsReloadAndCancelSendsNothing() throws {
        let (app, log) = launch("live")
        XCTAssertTrue(app.images["Page screen"].waitForExistence(timeout: 10))
        let reload = app.buttons["live.reload"]
        XCTAssertTrue(reload.waitForExistence(timeout: 5))
        expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: app.buttons["Done"])
        waitForExpectations(timeout: 5)
        element(app, "live.address").tap()
        XCTAssertTrue(app.textFields["live.address.field"].waitForExistence(timeout: 5))
        app.buttons["live.address.cancel"].tap()
        XCTAssertTrue(app.textFields["live.address.field"].waitForNonExistence(timeout: 5))
        XCTAssertTrue(reload.waitForExistence(timeout: 5))
        reload.tap()
        XCTAssertTrue(until { self.received(log).last?["t"] as? String == "reload" })
        XCTAssertEqual(received(log).compactMap { $0["t"] as? String }, ["hello", "reload"])
    }

    /// The ripples drawn so far, from the debug probe's value ("person N, agent M").
    private func ripples(_ app: XCUIApplication) -> (person: Int, agent: Int) {
        let value = element(app, "live.ripples").value as? String ?? ""
        let n = value.split(whereSeparator: { !$0.isNumber }).compactMap { Int($0) }
        return n.count == 2 ? (n[0], n[1]) : (-1, -1)
    }

    /// The assistant's clicks (`tap`) draw its ring while the person watches; in control the person's own tap draws
    /// theirs.
    func testAnAgentClickDrawsARippleAndThePersonsTapToo() throws {
        let (app, _) = launch("agent")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        XCTAssertTrue(element(app, "live.ripples").waitForExistence(timeout: 5))
        XCTAssertTrue(until(8) { self.ripples(app).agent >= 2 }, "agent rings: \(ripples(app))")
        XCTAssertEqual(ripples(app).person, 0, "watching: the person's taps draw nothing")
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.75)).tap()
        UITestLaunch.pause(0.5)
        XCTAssertEqual(ripples(app).person, 0)

        try UITestLaunch.tapButton(app, "Take control")
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
        expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: app.buttons["Done"])
        waitForExpectations(timeout: 5)
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.75)).tap()
        XCTAssertTrue(until { self.ripples(app).person == 1 }, "the person's ring: \(ripples(app))")
    }

    /// The states beyond the mock-ups (D-B4): a title, a text and one action each. `gone` (4004) is the closed card,
    /// never «No access».
    func testIdleNoAccessGoneAndUnavailableHaveOneActionEach() throws {
        let cases: [(state: String, title: String, text: String, action: String)] = [
            ("idle", "Screen closed", "Two minutes without any action. Open it again if you still need it.", "Open again"),
            ("noaccess", "No access", "You don’t have access to this screen.", "Close"),
            ("gone", "Screen closed", "This screen has already closed. Open it again if you still need it.", "Close"),
            ("unavailable", "Browser isn’t answering",
             "Try again in a minute. If that doesn’t help, tell your administrator.", "Try again"),
        ]
        for c in cases {
            let (app, _) = launch(c.state)
            XCTAssertTrue(app.staticTexts[c.title].waitForExistence(timeout: 10), c.state)
            XCTAssertTrue(app.staticTexts[c.text].exists, c.state)
            XCTAssertTrue(app.buttons[c.action].exists, c.state)
            // Besides the bar's ✕ (Close), the card has its one action only.
            let closes = app.buttons.matching(NSPredicate(format: "label == %@", "Close")).count
            XCTAssertEqual(closes, c.action == "Close" ? 2 : 1, c.state)
            app.terminate()
        }
    }

    func testOpenedOnAnotherDeviceOffersOpenHere() throws {
        let (app, _) = launch("replaced")
        XCTAssertTrue(app.staticTexts["Opened on another device"].waitForExistence(timeout: 10))
        // L04 has one action, the filled «Open here»: the only Close is the bar's ✕ (D-B3).
        XCTAssertEqual(app.buttons.matching(NSPredicate(format: "label == %@", "Close")).count, 1)
        XCTAssertFalse(app.buttons["Done"].exists && app.buttons["Done"].isHittable)
        try UITestLaunch.tapButton(app, "Open here")
        // The card goes while the screen opens again, and the new line is replaced again a moment later.
        XCTAssertTrue(app.staticTexts["Opened on another device"].waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Opened on another device"].waitForExistence(timeout: 10))
    }
}
