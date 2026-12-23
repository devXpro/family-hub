import Foundation
import XCTest

/// The screen viewer on the fake hub's live session (`-fakeLive`): a tap on the picture is a click at that point of the
/// page, the field's text and «Done» reach the module, and the end cards show.
@MainActor
final class LiveViewerUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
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

        let field = app.textFields["Text for the page…"]
        field.tap()
        field.typeText("4821 09")
        // The field stays right above the keyboard.
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        XCTAssertLessThanOrEqual(field.frame.maxY, app.keyboards.firstMatch.frame.minY + 1)
        app.buttons["Type"].tap()
        got = waitFor(log, count: 4)
        XCTAssertEqual(got.last?["t"] as? String, "text")
        XCTAssertEqual(got.last?["text"] as? String, "4821 09")

        done.tap()
        XCTAssertTrue(app.staticTexts["Your assistant carries on."].waitForExistence(timeout: 5))
        got = waitFor(log, count: 5)
        XCTAssertEqual(got.last?["t"] as? String, "done")
        try UITestLaunch.tapButton(app, "Close")
        XCTAssertFalse(app.images["Page screen"].waitForExistence(timeout: 2))
    }

    /// Two fingers zoom the picture: a tap then lands on the zoomed point, not on the box's.
    func testATapUnderZoomClicksTheZoomedPoint() throws {
        let (app, log) = launch("live")
        let page = app.images["Page screen"]
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
        UITestLaunch.pause(1)
        // A double tap at the top left quarter zooms 2.5 times around it.
        page.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.25)).doubleTap()
        UITestLaunch.pause(1)
        XCTAssertTrue(received(log).filter { $0["t"] as? String == "pointer" }.isEmpty, "a double tap is no click")
        // The centre of the box is now the point that was double tapped.
        let box = app.scrollViews["live.frame"]
        XCTAssertTrue(box.exists)
        box.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        let got = waitFor(log, count: 3).filter { $0["t"] as? String == "pointer" }
        XCTAssertEqual(got.count, 2)
        let x = try XCTUnwrap(got.first?["x"] as? Double)
        let y = try XCTUnwrap(got.first?["y"] as? Double)
        XCTAssertEqual(x, 0.25, accuracy: 0.06)
        XCTAssertEqual(y, 0.25, accuracy: 0.06)
    }

    /// The states beyond the mock-ups (D-B4): a title, a text and one action each.
    func testIdleNoAccessAndUnavailableHaveOneActionEach() throws {
        let cases: [(state: String, title: String, text: String, action: String)] = [
            ("idle", "Screen closed", "Two minutes without any action. Open it again if you still need it.", "Open again"),
            ("noaccess", "No access", "This screen is open for another person in the family.", "Close"),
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
