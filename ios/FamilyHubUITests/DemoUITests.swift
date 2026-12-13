import XCTest

/// «Try the demo» from the welcome screen: the badge on every tab, every tab, a row's page, a form, and leaving, which
/// shows the welcome again with no saved hub. The app starts on an empty fake environment (`-fakeHub signed-out -fakeFresh YES`).
/// Screenshots go to `$FH_SHOTS_DIR` when the runner has it.
@MainActor
final class DemoUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        guard let folder = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.8)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name).png"))
    }

    private func enterDemo(_ extra: [String] = []) -> XCUIApplication {
        let (app, _) = UITestLaunch.app(["-fakeHub", "signed-out", "-fakeFresh", "YES"] + extra)
        let start = app.buttons["Try the demo"]
        XCTAssertTrue(start.waitForExistence(timeout: 15), "the welcome offers the demo")
        shoot(app, "welcome")
        start.tap()
        return app
    }

    private func openTab(_ app: XCUIApplication, _ name: String) {
        let tab = app.tabBars.buttons[name]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the \(name) tab is in the bar")
        tab.tap()
        XCTAssertTrue(app.buttons["Demo mode"].waitForExistence(timeout: 10), "the badge is on the \(name) tab")
    }

    func testEveryTabHasTheBadgeAndItsContent() throws {
        let app = enterDemo()
        XCTAssertTrue(app.buttons["Demo mode"].waitForExistence(timeout: 20), "the badge shows in the demo")
        XCTAssertTrue(element(app, "row.today.t1").waitForExistence(timeout: 15), "the demo opens on Reminders")

        openTab(app, "Diary")
        XCTAssertTrue(app.staticTexts["Parent meeting"].waitForExistence(timeout: 10))
        openTab(app, "Services")
        XCTAssertTrue(app.staticTexts["School Diary"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["Photo Album"].exists)
        openTab(app, "Family")
        XCTAssertTrue(app.staticTexts["Sam"].waitForExistence(timeout: 10), "the people of the family")
        openTab(app, "Admin")
        XCTAssertTrue(app.staticTexts["Weather"].waitForExistence(timeout: 10) || app.staticTexts["Reminders"].exists,
                      "the hub's modules")
    }

    func testChatGPTShowsItsSheetAndClaudeExplainsItself() throws {
        let app = enterDemo()
        openTab(app, "Services")
        let card = app.staticTexts["School Diary"]
        XCTAssertTrue(card.waitForExistence(timeout: 15))
        card.tap()
        // The connect section is collapsed: open it, then tap an assistant.
        let summary = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Connected")).firstMatch
        if summary.waitForExistence(timeout: 5) { summary.tap() }

        let chatGPT = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Connect in ChatGPT")).firstMatch
        XCTAssertTrue(chatGPT.waitForExistence(timeout: 5))
        chatGPT.tap()
        XCTAssertTrue(app.staticTexts["chatgpt.step.1"].waitForExistence(timeout: 10), "ChatGPT: the sheet, with the demo's address")
        XCTAssertTrue((app.staticTexts["chatgpt.sheet.address"].value as? String)?.contains("/mcp/") == true)
        app.buttons["chatgpt.sheet.done"].tap()
        XCTAssertTrue(app.staticTexts["chatgpt.step.1"].waitForNonExistence(timeout: 5))

        let claude = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Claude")).firstMatch
        XCTAssertTrue(claude.waitForExistence(timeout: 5))
        claude.tap()
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "The demo can't connect Claude"))
            .firstMatch.waitForExistence(timeout: 5), "one sentence instead of opening Claude")
        XCTAssertEqual(app.state, .runningForeground)
    }

    func testRowPageFormAndLeaving() throws {
        let app = enterDemo()
        let row = element(app, "row.today.t1")
        XCTAssertTrue(row.waitForExistence(timeout: 20))
        shoot(app, "reminders")
        row.tap()
        let title = app.staticTexts.matching(identifier: "page.title").firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 10), "the row's page opens")
        XCTAssertTrue(title.label.hasPrefix("Check Bella's homework"))
        shoot(app, "row-page")
        app.navigationBars.buttons.firstMatch.tap()

        // The header's plus opens the form; a new reminder lands on the list.
        let plus = app.buttons["docAction.add"]
        XCTAssertTrue(plus.waitForExistence(timeout: 10))
        plus.tap()
        let field = element(app, "field.title")
        XCTAssertTrue(field.waitForExistence(timeout: 10), "the form's title field")
        field.tap()
        field.typeText("Fold the laundry")
        app.buttons["form.submit"].tap()
        XCTAssertTrue(app.staticTexts["Fold the laundry"].waitForExistence(timeout: 10), "the new reminder is listed")

        // The badge's menu: the way out.
        app.buttons["Demo mode"].tap()
        shoot(app, "badge-menu")
        try UITestLaunch.tapButton(app, "Leave the demo")
        XCTAssertTrue(app.buttons["Try the demo"].waitForExistence(timeout: 10), "back on the welcome screen")
        XCTAssertTrue(app.buttons["Scan QR Code"].exists, "the real ways in are there")
        XCTAssertFalse(app.tabBars.firstMatch.exists, "no tabs: no hub was added")
        XCTAssertFalse(app.buttons["Demo mode"].exists)
    }
}
