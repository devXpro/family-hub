import XCTest

/// The tab redesign on FakeHub's people-and-pages sample (`-fakePeople YES`, the "Diary" tab): the A3 list (people on
/// rows, no "⋯" on a row with a page, a quiet one on a row with actions only), a row's page and its buttons, and the
/// edit form with its emoji, text area, people and choices. What the fake hub received is read from `-fakeTabLog`.
/// Screenshots go to `$FH_SHOTS_DIR` when the runner has it.
@MainActor
final class PeoplePagesUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// What the page itself shows (its scroll view), not the list behind it.
    private func onPage(_ app: XCUIApplication, _ label: String) -> XCUIElement {
        app.scrollViews["page.scroll"].descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", label))
            .firstMatch
    }

    private func openDiary(_ app: XCUIApplication) {
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the Diary tab is in the bar")
        tab.tap()
    }

    func testTheListHasPeopleAndNoMoreOnRowsWithAPage() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakePeople", "YES", "-appearance", "dark"])
        openDiary(app)
        XCTAssertTrue(element(app, "row.today.t1").waitForExistence(timeout: 10))
        XCTAssertFalse(element(app, "rowActions.today.t1").exists, "a row with a page shows no more button")
        XCTAssertTrue(app.buttons["rowActions.today.t3"].exists, "a row with actions and no page has the quiet one")
        let plus = app.buttons["docAction.add"]
        XCTAssertTrue(plus.exists, "the header's round plus")
        XCTAssertEqual(plus.label, "New task", "its title is its accessibility label")
        XCTAssertTrue(element(app, "row.today.t1").label.contains("For You and Bella"), element(app, "row.today.t1").label)
        shoot(app, "list")
    }

    func testListToPageToAction() throws {
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-fakePeople", "YES"])
        openDiary(app)
        let row = element(app, "row.today.t1")
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        row.tap()
        let title = app.staticTexts.matching(identifier: "page.title").firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 10), "the page opens")
        XCTAssertTrue(title.label.hasPrefix("Check Bella's homework"), "the header reads as one: \(title.label)")
        XCTAssertTrue(onPage(app, "Bella").exists, "the people block")
        XCTAssertTrue(onPage(app, "Repeat").exists, "the facts block")
        XCTAssertEqual(UITestLaunch.received(log), [], "looking sends nothing")
        shoot(app, "page")

        // An action without a question is sent at once; the page reads again with its new badge.
        app.buttons["pageAction.snooze"].tap()
        XCTAssertTrue(UITestLaunch.waitFor(log, ["today:t1:snooze"]))
        XCTAssertTrue(app.staticTexts["snoozed"].waitForExistence(timeout: 5))

        // A destructive one asks first, then the row is gone and the page goes back to the list.
        app.buttons["pageAction.delete"].tap()
        XCTAssertTrue(app.staticTexts["Delete this task?"].waitForExistence(timeout: 3))
        XCTAssertEqual(UITestLaunch.received(log), ["today:t1:snooze"], "nothing before the yes")
        try UITestLaunch.tapButton(app, "Delete task")
        XCTAssertTrue(UITestLaunch.waitFor(log, ["today:t1:snooze", "today:t1:delete"]))
        XCTAssertTrue(app.staticTexts.matching(identifier: "page.title").firstMatch.waitForNonExistence(timeout: 10), "the page is gone")
        XCTAssertTrue(element(app, "row.today.t2").waitForExistence(timeout: 10), "back on the list")
        XCTAssertFalse(element(app, "row.today.t1").exists)
    }

    func testEditAndSaveSendTheValues() throws {
        // The row's page is opened by a tap, as a person opens it. `-fakeTabPage` pushes it on fixed timers once the
        // tab shows (up to 5 s for its document, then four pushes 0.6 s apart), and on the CI runner it never showed.
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-fakePeople", "YES"])
        openDiary(app)
        let row = element(app, "row.today.t1")
        XCTAssertTrue(row.waitForExistence(timeout: 30), "the row")
        row.tap()
        if !app.staticTexts.matching(identifier: "page.title").firstMatch.waitForExistence(timeout: 30) { shoot(app, "debug-no-page") }
        XCTAssertTrue(app.staticTexts.matching(identifier: "page.title").firstMatch.exists, "the page opens")
        let edit = app.buttons["page.edit"]
        XCTAssertTrue(edit.waitForExistence(timeout: 15), "its Edit button")
        edit.tap()
        XCTAssertTrue(app.navigationBars["Task"].waitForExistence(timeout: 30), "the form's title")
        let save = app.buttons["form.submit"]
        XCTAssertTrue(save.waitForExistence(timeout: 15))
        XCTAssertFalse(save.isEnabled, "an edit form's ✓ waits until something changed")
        XCTAssertTrue(element(app, "field.emoji").exists, "the emoji tile")
        XCTAssertEqual(element(app, "field.title").value as? String, "Check Bella's homework", "beside it, the title")
        XCTAssertTrue(app.buttons["Call"].exists || app.buttons["📞 Call"].exists, "the segmented choice")
        shoot(app, "edit")

        // Add Carlos, switch the alert to the list only, and save.
        app.buttons["people.people.carlos"].tap()
        let list = app.buttons["🔕 List only"]
        XCTAssertTrue(list.waitForExistence(timeout: 10))
        list.tap()
        let enabled = XCTNSPredicateExpectation(predicate: NSPredicate(format: "isEnabled == true"), object: save)
        XCTAssertEqual(XCTWaiter().wait(for: [enabled], timeout: 15), .completed, "changed: ✓ is on")
        save.tap()
        XCTAssertTrue(UITestLaunch.waitFor(log, ["form:task:today:t1:edit"], timeout: 30), "sent once, with its opener")
        let sent = try XCTUnwrap(UITestLaunch.receivedValues(log).first)
        XCTAssertTrue(sent.hasPrefix("task:alert=none;emoji=👧;people=alice,bella,carlos;repeat=none;text=See whether"), sent)
        XCTAssertTrue(sent.contains(";title=Check Bella's homework;when=2026-12-12T21:15:00+01:00"), sent)
        XCTAssertTrue(app.navigationBars["Task"].waitForNonExistence(timeout: 30), "the sheet closes")
        XCTAssertTrue(onPage(app, "Carlos").waitForExistence(timeout: 30), "the page shows the new person")
    }

    func testTheAccessibilityTextSizeStacksTheRows() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakePeople", "YES", "-appearance", "dark",
                                         "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXL"])
        openDiary(app)
        XCTAssertTrue(element(app, "row.today.t1").waitForExistence(timeout: 10))
        shoot(app, "list-accessibility")
        element(app, "row.today.t1").tap()
        XCTAssertTrue(app.staticTexts.matching(identifier: "page.title").firstMatch.waitForExistence(timeout: 10))
        shoot(app, "page-accessibility")
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        guard let folder = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.8)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name).png"))
    }
}
