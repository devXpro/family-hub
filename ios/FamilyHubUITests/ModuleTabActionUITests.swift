import HubKit
import XCTest

/// A module tab's destructive action with a question, on FakeHub's school tab (the "Diary" tab), through the swipe and
/// the context menu: the question stays up, nothing is sent before the yes, the row stays until the module's new
/// document drops it, and the yes sends exactly one action.
@MainActor
final class ModuleTabActionUITests: XCTestCase {
    /// The fake's own words for the row and its action (whatever language the fake writes them in).
    private struct Words {
        let rowTitle: String
        let delete: String
        let question: String
    }

    override func setUp() async throws {
        continueAfterFailure = false
    }

    // MARK: Swipe

    func testSwipeDeleteAsksFirstAndSendsOnlyOnTheYes() async throws {
        let words = try await Self.words()
        let (app, log) = UITestLaunch.app(["-fakeHub", "default"])
        let row = try openRow(app, words)

        row.swipeLeft()
        try tapButton(app, words.delete)
        try assertQuestionStays(app, words, row: row)

        try tapButton(app, UITestLaunch.cancel)
        XCTAssertTrue(app.staticTexts[words.question].waitForNonExistence(timeout: 3), "Cancel closes the question")
        UITestLaunch.pause(1)
        XCTAssertTrue(row.exists, "Cancel keeps the row")
        XCTAssertEqual(UITestLaunch.received(log), [], "Cancel sends nothing")

        row.swipeLeft()
        try tapButton(app, words.delete)
        try assertQuestionStays(app, words, row: row)
        try tapButton(app, words.delete)
        XCTAssertTrue(UITestLaunch.waitFor(log, ["messages:m1:delete"]), "the yes sends exactly one action")
        XCTAssertTrue(row.waitForNonExistence(timeout: 5), "the module's new document drops the row")
        UITestLaunch.pause(1)
        XCTAssertEqual(UITestLaunch.received(log), ["messages:m1:delete"], "no second action")
        XCTAssertEqual(app.state, .runningForeground, "the app is still running")
    }

    // MARK: Context menu

    func testContextMenuDeleteAsksFirstAndSendsOnlyOnTheYes() async throws {
        let words = try await Self.words()
        let (app, log) = UITestLaunch.app(["-fakeHub", "default"])
        let row = try openRow(app, words)

        row.press(forDuration: 1.2)
        try tapButton(app, words.delete)
        try assertQuestionStays(app, words, row: row)
        XCTAssertEqual(UITestLaunch.received(log), [], "the question comes before anything is sent")

        try tapButton(app, words.delete)
        XCTAssertTrue(UITestLaunch.waitFor(log, ["messages:m1:delete"]), "the yes sends exactly one action")
        XCTAssertTrue(row.waitForNonExistence(timeout: 5), "the module's new document drops the row")
        UITestLaunch.pause(1)
        XCTAssertEqual(UITestLaunch.received(log), ["messages:m1:delete"], "no second action")
        XCTAssertEqual(app.state, .runningForeground, "the app is still running")
    }

    // MARK: Helpers

    /// FakeHub's school tab as the app reads it: the message `m1` and its `delete`, which asks first.
    private static func words() async throws -> Words {
        let document = try await FakeHub().tab(moduleID: "school", language: "en")
        let row = try XCTUnwrap(document.sections.first { $0.id == "messages" }?.rows.first { $0.id == "m1" })
        let delete = try XCTUnwrap(row.actions.first { $0.id == "delete" })
        XCTAssertEqual(delete.style, .destructive)
        return Words(rowTitle: row.title, delete: delete.title, question: try XCTUnwrap(delete.confirm))
    }

    /// Opens the Diary tab and finds the row, on screen.
    private func openRow(_ app: XCUIApplication, _ words: Words) throws -> XCUIElement {
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the Diary tab is in the bar")
        tab.tap()
        let row = app.cells.containing(NSPredicate(format: "label BEGINSWITH %@", words.rowTitle)).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the message's row is drawn")
        // Clear of the floating tab bar, which covers the bottom of the list.
        let bar = app.tabBars.firstMatch
        func clear() -> Bool { row.isHittable && row.frame.maxY < bar.frame.minY - 20 }
        for _ in 0..<4 where !clear() { app.collectionViews.firstMatch.swipeUp(velocity: .slow) }
        XCTAssertTrue(clear(), "the row is on screen, above the tab bar")
        return row
    }

    /// The question is up, and still up a moment later, over its row, which is still there.
    private func assertQuestionStays(_ app: XCUIApplication, _ words: Words, row: XCUIElement) throws {
        let question = app.staticTexts[words.question]
        XCTAssertTrue(question.waitForExistence(timeout: 3), "the question shows")
        UITestLaunch.pause(1.5)
        XCTAssertTrue(question.exists, "the question stays up")
        XCTAssertTrue(row.exists, "the row stays while the question is up")
    }

    private func tapButton(_ app: XCUIApplication, _ label: String) throws {
        try UITestLaunch.tapButton(app, label)
    }
}
