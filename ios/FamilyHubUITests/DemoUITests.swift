import XCTest

/// «Try the demo» from the welcome screen: the badge on every tab, every tab, a row's page, a form, and leaving, which
/// shows the welcome again with no saved hub. The app starts on an empty fake environment (`-fakeHub signed-out -fakeFresh YES`).
/// Screenshots go to `$FH_SHOTS_DIR` when the runner has it.
@MainActor
final class DemoUITests: XCTestCase {
    override func setUp() {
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

    /// The Services list is alphabetical and longer than the screen: swipes up until the card's name is on screen. The
    /// card is looked up in the list, as a module with a tab is named as its tab there («Diary») and the tab bar has one too.
    @discardableResult
    private func scrollToCard(_ app: XCUIApplication, _ name: String) -> XCUIElement {
        let card = app.collectionViews.staticTexts[name]
        for _ in 0..<6 where !card.exists || !card.isHittable { app.swipeUp() }
        return card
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
        XCTAssertTrue(app.staticTexts["Bank"].waitForExistence(timeout: 10), "the demo family's services")
        XCTAssertTrue(scrollToCard(app, "Diary").exists)
        XCTAssertTrue(scrollToCard(app, "Photo Album").exists)
        openTab(app, "Family")
        XCTAssertTrue(app.staticTexts["Bob"].waitForExistence(timeout: 10), "the people of the family")
        openTab(app, "Admin")
        XCTAssertTrue(app.staticTexts["Weather"].waitForExistence(timeout: 10) || app.staticTexts["Reminders"].exists,
                      "the hub's modules")
    }

    /// The launch arguments the store screenshots use: an unpinned module's tab. One launch per test: eight launches in
    /// one test hung XCTest's terminate on the CI runner, and a failure there cannot be retried on its own.
    private func checkUnpinnedTab(_ module: String, shows text: String) {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", module, "-demoBadge", "hidden"])
        XCTAssertTrue(app.staticTexts[text].waitForExistence(timeout: 40), "\(module): its tab shows \(text)")
        XCTAssertEqual(app.tabBars.buttons.count, 5, "the bar still holds only Reminders, Diary, Services, Family, Admin")
    }

    func testTheUnpinnedBankTabOpensFromLaunchArguments() throws {
        checkUnpinnedTab("bank", shows: "$1,284.50")
    }

    func testTheUnpinnedChatsTabOpensFromLaunchArguments() throws {
        checkUnpinnedTab("chats", shows: "Grandma")
    }

    func testTheUnpinnedKindergartenTabOpensFromLaunchArguments() throws {
        checkUnpinnedTab("kindergarten", shows: "Breakfast")
    }

    func testTheUnpinnedCarTabOpensFromLaunchArguments() throws {
        checkUnpinnedTab("car", shows: "Insurance renews in 12 days")
    }

    func testTheUnpinnedPetsTabOpensFromLaunchArguments() throws {
        checkUnpinnedTab("pets", shows: "Vet visit")
    }

    func testTheUnpinnedWeatherTabOpensFromLaunchArguments() throws {
        checkUnpinnedTab("weather", shows: "Partly cloudy")
    }

    func testTheUnpinnedShoppingTabOpensFromLaunchArguments() throws {
        checkUnpinnedTab("shopping", shows: "Milk")
    }

    /// The launch arguments the store screenshots use: a service's connect section.
    func testTheConnectSectionOpensFromLaunchArguments() throws {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", "services", "-servicesConnect", "pets",
                                          "-demoBadge", "hidden"])
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Connect in ChatGPT")).firstMatch
            .waitForExistence(timeout: 40), "the connect section is open")
    }

    func testChatGPTShowsItsSheetAndClaudeExplainsItself() throws {
        let app = enterDemo()
        openTab(app, "Services")
        XCTAssertTrue(app.staticTexts["Bank"].waitForExistence(timeout: 15))
        let card = scrollToCard(app, "Diary")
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

    /// FX-D 6: what the demo cannot do (the vault's «+», which seals to a real iPhone) is a calm, final state: an info
    /// glyph, what is missing, one line why, and a single «Got it» that closes the sheet. No retry.
    func testADemoRefusalIsFinalWithASingleButton() throws {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", "passwords", "-demoPin", "passwords",
                                         "-demoBadge", "hidden", "-fakeTabForm", "passwords:add"])
        let ok = app.buttons["demo.refusal.ok"]
        XCTAssertTrue(ok.waitForExistence(timeout: 30), "the refusal shows")
        XCTAssertTrue(app.staticTexts["This isn't available in the demo"].exists)
        XCTAssertTrue(app.staticTexts["Passwords are stored only on a real iPhone connected to a hub."].exists)
        XCTAssertFalse(app.buttons["Retry"].exists, "no retry")
        XCTAssertFalse(app.staticTexts["That didn't work"].exists)
        shoot(app, "demo-refusal")
        ok.tap()
        XCTAssertTrue(ok.waitForNonExistence(timeout: 10), "the sheet is closed")
        XCTAssertTrue(app.tabBars.firstMatch.exists)
    }
}
