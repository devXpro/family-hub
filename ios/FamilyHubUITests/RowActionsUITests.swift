import HubKit
import XCTest

/// A row's actions in plain sight, on FakeHub's school tab (the "Diary" tab): a row with actions and no page or link
/// keeps a quiet "…" menu, and a tap on the row opens the same menu: the message `m1` has two actions; `m2` has three
/// and a link on the row itself, so its tap shows the link and its actions are in the long press; once `m1` is read it
/// has one, still in the menu. The question of a destructive action stays as it is, and the swipe still works. Screenshots go to `$FH_SHOTS_DIR` when
/// the runner has it: `TEST_RUNNER_FH_SHOTS_DIR=<dir> xcodebuild test …`.
@MainActor
final class RowActionsUITests: XCTestCase {
    /// The fake's own words, whatever language it writes them in.
    private struct Words {
        let read: String
        let delete: String
        let question: String
        let archive: String
        let pin: String
    }

    override func setUp() async throws {
        continueAfterFailure = false
    }

    private static func words() async throws -> Words {
        let document = try await FakeHub().tab(moduleID: "school", language: "en")
        let messages = try XCTUnwrap(document.sections.first { $0.id == "messages" })
        let m1 = try XCTUnwrap(messages.rows.first { $0.id == "m1" })
        let m2 = try XCTUnwrap(messages.rows.first { $0.id == "m2" })
        func title(_ row: TabRow, _ id: String) throws -> String {
            try XCTUnwrap(row.actions.first { $0.id == id }).title
        }
        let delete = try XCTUnwrap(m1.actions.first { $0.id == "delete" })
        return Words(read: try title(m1, "read"), delete: delete.title, question: try XCTUnwrap(delete.confirm),
                     archive: try title(m2, "archive"), pin: try title(m2, "pin"))
    }

    // MARK: A menu, then a button

    func testAQuietMenuForEveryRowWithActions() async throws {
        let words = try await Self.words()
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-appearance", "light"])
        try openMessages(app)

        let menu1 = app.buttons["rowActions.messages.m1"]
        let menu2 = app.buttons["rowActions.messages.m2"]
        XCTAssertTrue(menu1.waitForExistence(timeout: 10), "two actions: a menu button, no swipe needed")
        XCTAssertFalse(menu2.exists, "a row with a link has no «⋯»: its tap shows the link")
        XCTAssertEqual(menu1.label, "More actions")
        XCTAssertEqual(UITestLaunch.received(log), [], "looking sends nothing")
        shoot(app, "A5b-light-menus")

        // The three actions of m2, in its long press.
        app.descendants(matching: .any).matching(identifier: "row.messages.m2").firstMatch.press(forDuration: 1.2)
        for title in [words.archive, words.pin, words.delete] {
            XCTAssertTrue(app.buttons[title].waitForExistence(timeout: 5), "the menu has \(title)")
        }
        shoot(app, "A5b-light-menu-open")
        dismissMenu(app)
        XCTAssertEqual(UITestLaunch.received(log), [], "closing the menu sends nothing")

        // "Read" is sent at once; m1 then has one action left, still in its menu.
        menu1.tap()
        try UITestLaunch.tapButton(app, words.read)
        XCTAssertTrue(UITestLaunch.waitFor(log, ["messages:m1:read"]))
        UITestLaunch.pause(1)
        XCTAssertTrue(menu1.waitForExistence(timeout: 5), "one action: still the menu")
        XCTAssertFalse(app.buttons["rowAction.messages.m1.delete"].exists, "never a visible button")
        shoot(app, "A5b-light-one-and-three")

        // Its question comes first, as with the swipe; the yes sends one action.
        menu1.tap()
        try UITestLaunch.tapButton(app, words.delete)
        let question = app.staticTexts[words.question]
        XCTAssertTrue(question.waitForExistence(timeout: 3), "the question shows")
        UITestLaunch.pause(1)
        XCTAssertTrue(question.exists, "and stays")
        XCTAssertEqual(UITestLaunch.received(log), ["messages:m1:read"], "nothing is sent before the yes")
        try UITestLaunch.tapButton(app, UITestLaunch.cancel)
        XCTAssertTrue(question.waitForNonExistence(timeout: 3))
        XCTAssertTrue(menu1.exists, "Cancel keeps the row and its menu")

        menu1.tap()
        try UITestLaunch.tapButton(app, words.delete)
        XCTAssertTrue(question.waitForExistence(timeout: 3))
        try UITestLaunch.tapButton(app, words.delete)
        XCTAssertTrue(UITestLaunch.waitFor(log, ["messages:m1:read", "messages:m1:delete"]))
        XCTAssertTrue(menu1.waitForNonExistence(timeout: 5), "the module's new document drops the row")
        XCTAssertEqual(app.state, .runningForeground)
    }

    func testATapOnTheRowOpensTheSameMenu() async throws {
        let words = try await Self.words()
        let (app, log) = UITestLaunch.app(["-fakeHub", "default"])
        try openMessages(app)
        app.descendants(matching: .any).matching(identifier: "row.messages.m1").firstMatch.tap()
        XCTAssertTrue(app.buttons[words.read].waitForExistence(timeout: 5), "the row's tap shows its actions")
        XCTAssertTrue(app.buttons[words.delete].exists)
        XCTAssertEqual(UITestLaunch.received(log), [], "opening the menu sends nothing")
        try UITestLaunch.tapButton(app, words.read)
        XCTAssertTrue(UITestLaunch.waitFor(log, ["messages:m1:read"]))
    }

    func testTheMenusDestructiveActionAsksFirstToo() async throws {
        let words = try await Self.words()
        let (app, log) = UITestLaunch.app(["-fakeHub", "default"])
        try openMessages(app)
        app.buttons["rowActions.messages.m1"].tap()
        try UITestLaunch.tapButton(app, words.delete)
        XCTAssertTrue(app.staticTexts[words.question].waitForExistence(timeout: 3))
        XCTAssertEqual(UITestLaunch.received(log), [], "the question comes before anything is sent")
        try UITestLaunch.tapButton(app, UITestLaunch.cancel)
        UITestLaunch.pause(0.5)
        XCTAssertEqual(UITestLaunch.received(log), [])
    }

    func testTheSwipeStillWorksNextToTheButton() async throws {
        let words = try await Self.words()
        let (app, log) = UITestLaunch.app(["-fakeHub", "default"])
        try openMessages(app)
        let row = app.cells.containing(NSPredicate(format: "identifier == %@", "rowActions.messages.m1")).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 5))
        row.swipeLeft()
        try UITestLaunch.tapButton(app, words.delete)
        XCTAssertTrue(app.staticTexts[words.question].waitForExistence(timeout: 3))
        try UITestLaunch.tapButton(app, UITestLaunch.cancel)
        XCTAssertEqual(UITestLaunch.received(log), [])
    }

    // MARK: Dark, and large text

    func testDarkAndTheLargestText() async throws {
        let words = try await Self.words()
        let (dark, darkLog) = UITestLaunch.app(["-fakeHub", "default", "-appearance", "dark"])
        try openMessages(dark)
        dark.buttons["rowActions.messages.m1"].tap()
        try UITestLaunch.tapButton(dark, words.read)
        XCTAssertTrue(UITestLaunch.waitFor(darkLog, ["messages:m1:read"]))
        XCTAssertTrue(dark.buttons["rowActions.messages.m1"].waitForExistence(timeout: 5))
        UITestLaunch.pause(1)
        shoot(dark, "A5b-dark-one-and-three")
        dark.terminate()

        let (large, _) = UITestLaunch.app(["-fakeHub", "default", "-appearance", "light",
                                           "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXL"])
        try openMessages(large)
        XCTAssertTrue(large.buttons["rowActions.messages.m1"].waitForExistence(timeout: 5),
                      "the menu is still there at the accessibility sizes")
        UITestLaunch.pause(1)
        shoot(large, "A5b-accessibility-xl")
    }

    // MARK: Helpers

    /// Opens the Diary tab and scrolls to the messages' rows, above the floating tab bar.
    private func openMessages(_ app: XCUIApplication) throws {
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the Diary tab is in the bar")
        tab.tap()
        let menu = app.descendants(matching: .any).matching(identifier: "row.messages.m2").firstMatch
        let bar = app.tabBars.firstMatch
        for _ in 0..<6 where !(menu.exists && menu.isHittable && menu.frame.maxY < bar.frame.minY - 20) {
            app.collectionViews.firstMatch.swipeUp(velocity: .slow)
        }
        XCTAssertTrue(menu.waitForExistence(timeout: 10), "the messages' rows are drawn")
    }

    private func dismissMenu(_ app: XCUIApplication) {
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.1)).tap()
        UITestLaunch.pause(0.8)
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        guard let folder = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.6)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name).png"))
    }
}
