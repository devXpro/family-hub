import XCTest

/// A module opened from Services is the same screen as its tab: the same large title, «Show all» pushes the section's
/// page, a row with a page pushes it with the standard push, and the edge swipe or Back returns. On the demo's
/// Passwords sample (logins fold at four), opened from its service page («Open»), as a notification opens it
/// (`-demoTab passwords`: a tab that is not pinned), and in its own tab (`-demoPin passwords`); and on FakeHub's
/// elements sample (the files section has a search), whose header magnifier pushes the section's page from Services.
@MainActor
final class ServicesModuleScreenUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// The service page's «Open», a button or a cell depending on the list's style.
    private func open(_ app: XCUIApplication) -> XCUIElement {
        let button = app.buttons["service.open"]
        let cell = app.cells["service.open"]
        let end = Date().addingTimeInterval(20)
        while Date() < end, !button.exists, !cell.exists { UITestLaunch.pause(0.2) }
        return button.exists ? button : cell
    }

    /// The interactive pop: a swipe from the screen's leading edge.
    private func swipeBack(_ app: XCUIApplication) {
        let window = app.windows.firstMatch
        let start = window.coordinate(withNormalizedOffset: CGVector(dx: 0.01, dy: 0.5))
        start.press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.85, dy: 0.5)))
    }

    /// The Passwords screen, wherever it is: «Show all» opens the logins' page, a login there opens its page, the edge
    /// swipe and Back come back the same way; then the computer's row opens its page and Back returns.
    private func checkPasswordsScreen(_ app: XCUIApplication) {
        let first = element(app, "row.logins.l1")
        XCTAssertTrue(first.waitForExistence(timeout: 20), "the Passwords screen shows")
        let bar = app.navigationBars["Passwords"]
        XCTAssertTrue(bar.exists, "its title")
        XCTAssertGreaterThan(bar.frame.height, 70, "the large title, as the tab has it: \(bar.frame)")
        XCTAssertFalse(element(app, "row.logins.l5").exists, "the fifth login waits behind «Show all»")

        let showAll = app.buttons["showAll.logins"]
        XCTAssertTrue(showAll.exists)
        showAll.tap()
        XCTAssertTrue(element(app, "sectionPage.logins").waitForExistence(timeout: 5), "«Show all» opens the section")
        XCTAssertTrue(app.navigationBars["Logins"].exists)
        let last = element(app, "row.logins.l8")
        XCTAssertTrue(last.waitForExistence(timeout: 5), "every login on the section's page")

        last.tap()
        let title = app.staticTexts.matching(identifier: "page.title").firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 10), "a login's row opens its page")
        XCTAssertTrue(title.label.hasPrefix("travel.example"), title.label)
        swipeBack(app)
        XCTAssertTrue(title.waitForNonExistence(timeout: 5), "the edge swipe goes back from the page")
        XCTAssertTrue(element(app, "sectionPage.logins").exists, "to the section's page")

        app.navigationBars.buttons.firstMatch.tap()
        XCTAssertTrue(first.waitForExistence(timeout: 5), "Back returns to the module's screen")
        XCTAssertFalse(element(app, "sectionPage.logins").exists)

        element(app, "row.connections.c1").tap()
        XCTAssertTrue(title.waitForExistence(timeout: 10), "the computer's row opens its page")
        XCTAssertTrue(title.label.hasPrefix("alice-macbook"), title.label)
        app.navigationBars.buttons.firstMatch.tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 5))
        XCTAssertTrue(first.waitForExistence(timeout: 5), "Back returns to the module's screen")
    }

    func testAScreenOpenedFromItsServicePageOpensItsSectionsAndPages() throws {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", "services", "-servicesOpen", "passwords",
                                         "-demoBadge", "hidden"])
        let open = open(app)
        XCTAssertTrue(open.exists, "the service page's «Open»")
        open.tap()
        checkPasswordsScreen(app)

        app.navigationBars.buttons.firstMatch.tap()
        XCTAssertTrue(self.open(app).exists, "Back from the screen returns to the service's page")
    }

    func testAScreenOpenedAsANotificationOpensItsSectionsAndPages() throws {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", "passwords", "-demoBadge", "hidden"])
        checkPasswordsScreen(app)
        XCTAssertTrue(app.tabBars.buttons["Services"].isSelected, "on the Services stack: the tab is not pinned")
    }

    func testTheSameScreenInItsOwnTab() throws {
        let (app, _) = UITestLaunch.app(["-demo", "YES", "-demoTab", "passwords", "-demoPin", "passwords",
                                         "-demoBadge", "hidden"])
        checkPasswordsScreen(app)
        XCTAssertFalse(app.tabBars.buttons["Services"].isSelected, "in its own tab, not on the Services stack")
    }

    func testASectionsSearchOpensItsPageFromServices() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-fakeTabElements", "running",
                                         "-servicesOpen", "school"])
        let open = open(app)
        XCTAssertTrue(open.exists, "the service page's «Open»")
        open.tap()

        let search = element(app, "sectionSearch.files")
        XCTAssertTrue(search.waitForExistence(timeout: 20), "the files section's magnifier")
        search.tap()
        XCTAssertTrue(element(app, "sectionPage.files").waitForExistence(timeout: 5), "it opens the section's page")
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 5), "with its search")
        // The keyboard comes with the push's end; without the focus this fails.
        UITestLaunch.pause(1.5)
        field.typeText("a")
        app.navigationBars.buttons.firstMatch.tap()
        XCTAssertTrue(search.waitForExistence(timeout: 5), "Back returns to the module's screen")

        let showAll = app.buttons["showAll.files"]
        for _ in 0..<5 where !(showAll.exists && showAll.isHittable) { app.swipeUp(velocity: .slow) }
        showAll.tap()
        XCTAssertTrue(element(app, "sectionPage.files").waitForExistence(timeout: 5), "«Show all» opens it too")
    }
}
