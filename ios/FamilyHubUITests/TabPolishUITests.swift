import HubKit
import XCTest

/// The polished module tab on the demo's Passwords sample (pinned with `-demoPin`): a section folded by `preview` and
/// its «Show all» page with a search field, a call-to-action row whose tap runs its action, a row whose tap opens its
/// page, and the reminders' people pills. Screenshots go to `$FH_SHOTS_DIR` when the runner has it, suffixed with
/// `$FH_SHOTS_SUFFIX`.
@MainActor
final class TabPolishUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        let env = ProcessInfo.processInfo.environment
        guard let folder = env["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.8)
        let suffix = env["FH_SHOTS_SUFFIX"].map { "-\($0)" } ?? ""
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name)\(suffix).png"))
    }

    private func passwords(_ extra: [String] = []) -> XCUIApplication {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", "passwords", "-demoPin", "passwords",
                                         "-demoBadge", "hidden"] + extra)
        if extra.isEmpty {
            XCTAssertTrue(element(app, "row.logins.l1").waitForExistence(timeout: 20), "the Passwords tab shows")
        }
        return app
    }

    func testAFoldedSectionOpensItsOwnPageWithSearch() throws {
        let app = passwords()
        XCTAssertTrue(element(app, "row.logins.l4").exists, "the first four logins show")
        XCTAssertFalse(element(app, "row.logins.l5").exists, "the fifth waits behind «Show all»")
        let showAll = app.buttons["showAll.logins"]
        XCTAssertTrue(showAll.exists)
        XCTAssertEqual(showAll.label, "Show all (8)")
        shoot(app, "polish-vault-top")

        showAll.tap()
        XCTAssertTrue(element(app, "sectionPage.logins").waitForExistence(timeout: 5))
        XCTAssertTrue(element(app, "row.logins.l8").waitForExistence(timeout: 5), "every login on the section's page")
        XCTAssertTrue(app.navigationBars["Logins"].exists, "the section's title")
        let search = app.searchFields.firstMatch
        XCTAssertTrue(search.exists, "a search field on top")
        shoot(app, "polish-section")
        search.tap()
        search.typeText("bank")
        XCTAssertTrue(element(app, "row.logins.l5").waitForExistence(timeout: 3))
        XCTAssertFalse(element(app, "row.logins.l1").exists, "the search filters on the device")
        search.typeText("zzz")
        XCTAssertTrue(app.staticTexts["Nothing found"].waitForExistence(timeout: 3))
    }

    func testTheActivityFoldsToo() throws {
        let app = passwords()
        let showAll = app.buttons["showAll.activity"]
        for _ in 0..<5 where !(showAll.exists && showAll.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertEqual(showAll.label, "Show all (5)")
        XCTAssertTrue(element(app, "row.activity.a3").exists && !element(app, "row.activity.a4").exists)
        app.swipeUp()
        shoot(app, "polish-vault-activity")
    }

    func testACallToActionRunsItsActionAndARowOpensItsPage() throws {
        let app = passwords()
        let pair = element(app, "row.connections.pair")
        XCTAssertTrue(pair.exists)
        XCTAssertFalse(element(app, "rowActions.connections.pair").exists, "a row whose only action is its tap has no «⋯»")
        pair.tap()
        XCTAssertTrue(app.staticTexts["This isn't available in the demo"].waitForExistence(timeout: 5),
                      "the tap opened the row's pairing form, which the demo (no device keys) answers in words")
        XCTAssertFalse(app.buttons["Retry"].exists, "a final state: no retry")
        app.buttons["demo.refusal.ok"].tap()
        XCTAssertTrue(app.buttons["form.close"].waitForNonExistence(timeout: 5), "the sheet closes")

        element(app, "row.connections.c1").tap()
        let title = app.staticTexts.matching(identifier: "page.title").firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 10), "the computer's page")
        XCTAssertTrue(app.buttons["pageAction.reset"].exists && app.buttons["pageAction.delete"].exists)
        shoot(app, "polish-computer-page")
        app.buttons["pageAction.delete"].tap()
        XCTAssertTrue(app.staticTexts["Disconnect this computer?"].waitForExistence(timeout: 3), "its question first")
        try UITestLaunch.tapButton(app, "Disconnect")
        XCTAssertTrue(title.waitForNonExistence(timeout: 10), "the row is gone, and the page with it")
        XCTAssertFalse(element(app, "row.connections.c1").exists)
    }

    func testALoginsPage() throws {
        let app = passwords(["-fakeTabPage", "passwords:logins:l1"])
        XCTAssertTrue(app.staticTexts.matching(identifier: "page.title").firstMatch.waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["pageAction.show"].exists && app.buttons["pageAction.delete"].exists)
        XCTAssertTrue(app.buttons["page.edit"].exists, "«Edit» at the top right, as a vault's login page has it")
        shoot(app, "polish-login-page")
    }

    func testRemindersShowTheirPeopleAsPills() throws {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", "reminders", "-demoBadge", "hidden"])
        let row = element(app, "row.today.t1")
        XCTAssertTrue(row.waitForExistence(timeout: 20))
        XCTAssertTrue(row.label.contains("For You and Bella"), row.label)
        XCTAssertTrue(app.buttons["rowActions.today.t3"].exists, "a row with actions and no page keeps its «⋯»")
        shoot(app, "polish-reminders")
    }

    /// FX-D 2: a row's height is a whole number of points whatever its variant (one line, two lines, pills, the
    /// «paused» badge, «⋯», emoji), so that two rows never leave a hairline of the list's background between their
    /// fills. In Russian, where the demo's titles wrap to two lines.
    func testEveryRowVariantHasAWholePointHeight() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-demo", "YES", "-demoTab", "reminders", "-demoBadge", "hidden",
                               "-AppleLanguages", "(ru)", "-AppleLocale", "ru_RU"]
        app.launch()
        XCTAssertTrue(element(app, "row.today.t1").waitForExistence(timeout: 30))
        for id in ["today.t1", "today.t2", "today.t3", "later.t4", "later.t5"] {
            let row = element(app, "row.\(id)")
            XCTAssertTrue(row.exists, "row \(id)")
            let height = row.frame.height
            XCTAssertEqual(height, height.rounded(), accuracy: 0.01, "row \(id) is \(height) pt tall")
        }
        // The vault's rows: a monogram lead, a badge, a single line next to two.
        app.terminate()
        let vault = passwords()
        for id in ["l1", "l2", "l3", "l4"] {
            let height = element(vault, "row.logins.\(id)").frame.height
            XCTAssertEqual(height, height.rounded(), accuracy: 0.01, "row logins.\(id) is \(height) pt tall")
        }
    }
}
