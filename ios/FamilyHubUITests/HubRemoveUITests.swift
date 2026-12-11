import XCTest

/// Hub settings' Remove of a saved hub through the swipe: its question stays up over the row, and the row goes only
/// once the hub is removed.
@MainActor
final class HubRemoveUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    func testSwipeRemoveAsksFirstAndRemovesOnTheYes() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakeSecondHub", "YES", "-screen", "family"])
        let hubRow = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "hub.example.org")).firstMatch
        XCTAssertTrue(hubRow.waitForExistence(timeout: 15), "Family shows the hub's row")
        hubRow.tap()
        let host = "demo.example.net"
        let row = app.cells.containing(NSPredicate(format: "label CONTAINS %@", host)).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 15), "the second hub's row is drawn")

        row.swipeLeft()
        try UITestLaunch.tapButton(app, "Remove")
        let question = app.staticTexts["Remove https://\(host) from this iPhone?"]
        XCTAssertTrue(question.waitForExistence(timeout: 3), "the question shows")
        UITestLaunch.pause(1.5)
        XCTAssertTrue(question.exists, "the question stays up")
        XCTAssertTrue(row.exists, "the row stays while the question is up")

        try UITestLaunch.tapButton(app, "Remove")
        XCTAssertTrue(row.waitForNonExistence(timeout: 5), "the removed hub's row goes")
        XCTAssertEqual(app.state, .runningForeground, "the app is still running")
    }
}
