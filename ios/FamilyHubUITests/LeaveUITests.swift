import XCTest

/// «Delete my account» on FakeHub: the person types their own name, steps up, and the hub is forgotten; the refusals
/// (the last owner, the superadmin, a 409 in answer) explain themselves; Face ID cancelled changes nothing; an older
/// hub has no row; in the demo it leaves the demo. Screenshots go to `$FH_SHOTS_DIR` when the runner has it.
@MainActor
final class LeaveUITests: XCTestCase {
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

    /// Scrolls the Family list until the row is on screen.
    private func scrollToRow(_ app: XCUIApplication, timeout: TimeInterval = 20) -> XCUIElement {
        let row = app.buttons["leave.row"]
        XCTAssertTrue(app.buttons["about.privacyPolicy"].waitForExistence(timeout: timeout) || app.buttons["Sign out"].exists
                      || app.buttons.count > 3, "the Family list is up")
        // The list is lazy: the row exists once it is scrolled near.
        for _ in 0..<12 where !(row.exists && row.isHittable) {
            app.swipeUp()
        }
        XCTAssertTrue(row.exists && row.isHittable, "the Delete my account row is on screen\n\(app.debugDescription)")
        return row
    }

    private func launch(_ scenario: String, _ extra: [String] = []) -> XCUIApplication {
        UITestLaunch.app(["-fakeHub", scenario, "-screen", "family", "-appearance", "light"] + extra).0
    }

    private func openSheet(_ app: XCUIApplication) {
        scrollToRow(app).tap()
    }

    private func type(_ text: String, in app: XCUIApplication) {
        let field = app.textFields["leave.field"]
        XCTAssertTrue(field.waitForExistence(timeout: 10), "the name field")
        field.tap()
        field.typeText(text)
    }

    func testAMemberTypesTheirNameConfirmsAndTheHubIsGone() throws {
        let app = launch("leave-member")
        openSheet(app)
        let button = app.buttons["leave.button"]
        XCTAssertTrue(button.waitForExistence(timeout: 10), "the destructive button")
        XCTAssertFalse(button.isEnabled, "disabled until the name is typed")
        shoot(app, "sheet-light")

        type("Alice", in: app)
        XCTAssertFalse(button.isEnabled, "another person's name keeps it disabled")
        let field = app.textFields["leave.field"]
        field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 5))
        type("bella", in: app)
        XCTAssertFalse(button.isEnabled, "the name is case sensitive")
        field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 5))
        type("Bella", in: app)
        XCTAssertTrue(button.isEnabled, "the own name enables it")

        button.tap()
        XCTAssertTrue(app.staticTexts["Your account is deleted"].waitForExistence(timeout: 10), "the farewell")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "family carries on")).firstMatch.exists)
        shoot(app, "farewell-light")
        XCTAssertFalse(app.tabBars.firstMatch.exists, "the tabs are gone")

        try UITestLaunch.tapButton(app, "Close")
        XCTAssertTrue(app.buttons["Try the demo"].waitForExistence(timeout: 10), "no hub is left: the welcome")
        XCTAssertFalse(app.tabBars.firstMatch.exists)
    }

    func testCancellingFaceIDLeavesEverythingAsItWas() throws {
        let app = launch("leave-member", ["-fakeStepUp", "cancel"])
        openSheet(app)
        type("Bella", in: app)
        let button = app.buttons["leave.button"]
        XCTAssertTrue(button.isEnabled)
        button.tap()
        UITestLaunch.pause(1.5)
        XCTAssertTrue(app.textFields["leave.field"].exists, "the sheet stays")
        XCTAssertEqual(app.textFields["leave.field"].value as? String, "Bella", "what was typed stays")
        XCTAssertTrue(button.isEnabled, "and the button works again")
        XCTAssertFalse(app.staticTexts["Your account is deleted"].exists, "no farewell")
        XCTAssertEqual(app.alerts.count, 0, "no alert: the person cancelled")
        try UITestLaunch.tapButton(app, "Cancel")
        XCTAssertTrue(app.buttons["leave.row"].waitForExistence(timeout: 10), "back on the list, still signed in")
        XCTAssertTrue(app.tabBars.firstMatch.exists)
    }

    func testTheLastOwnerIsToldWhyAndOfferedDeletingTheFamily() throws {
        let app = launch("leave-last-owner")
        openSheet(app)
        let why = element(app, "leave.explanation")
        XCTAssertTrue(why.waitForExistence(timeout: 10), "the explanation")
        XCTAssertTrue(why.label.contains("last owner"), why.label)
        XCTAssertFalse(app.textFields["leave.field"].exists, "no form")
        shoot(app, "last-owner-light")
        let all = app.buttons["leave.deleteAll"]
        XCTAssertTrue(all.exists, "the way to Delete everything")
        all.tap()
        XCTAssertTrue(app.navigationBars["Delete everything"].waitForExistence(timeout: 10), "the family's deletion page opens")
    }

    func testTheSuperadminIsToldWhyNot() throws {
        let app = launch("leave-superadmin")
        openSheet(app)
        let why = element(app, "leave.explanation")
        XCTAssertTrue(why.waitForExistence(timeout: 10), "the explanation")
        XCTAssertTrue(why.label.contains("managed on the server"), why.label)
        XCTAssertFalse(app.textFields["leave.field"].exists)
        XCTAssertFalse(app.buttons["leave.deleteAll"].exists, "no way to delete the family from here")
        shoot(app, "superadmin-light")
        try UITestLaunch.tapButton(app, "Close")
        XCTAssertTrue(app.buttons["leave.row"].waitForExistence(timeout: 5), "back on the list")
    }

    func testAnOwnerWithAnotherOwnerMayLeave() throws {
        let app = launch("leave-owner")
        openSheet(app)
        XCTAssertTrue(app.buttons["leave.button"].waitForExistence(timeout: 10), "the form, not an explanation")
        XCTAssertFalse(element(app, "leave.explanation").exists)
    }

    func testARefusalInAnswerSwitchesTheSheetToItsExplanation() throws {
        let app = launch("leave-member", ["-fakeSelfDeleteRace", "YES"])
        openSheet(app)
        type("Bella", in: app)
        app.buttons["leave.button"].tap()
        let why = element(app, "leave.explanation")
        XCTAssertTrue(why.waitForExistence(timeout: 10), "the explanation replaces the form\n\(app.debugDescription)")
        XCTAssertTrue(why.label.contains("last owner"), why.label)
        XCTAssertFalse(app.textFields["leave.field"].exists)
        XCTAssertEqual(app.alerts.count, 0)
    }

    func testAnOlderHubHasNoRow() throws {
        let app = launch("leave-member", ["-fakeSelfDelete", "off", "-familyScreen", "f1-bottom"])
        XCTAssertTrue(app.buttons["Sign out"].waitForExistence(timeout: 20), "the list is up")
        // The list first shows the last snapshot, then the hub's answer replaces it.
        UITestLaunch.pause(3)
        XCTAssertTrue(app.buttons["Sign out"].exists)
        XCTAssertFalse(app.buttons["leave.row"].exists, "the hub does not offer it\n\(app.debugDescription)")
    }

    func testInTheDemoItLeavesTheDemo() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "signed-out", "-fakeFresh", "YES", "-appearance", "light"])
        let start = app.buttons["Try the demo"]
        XCTAssertTrue(start.waitForExistence(timeout: 15))
        start.tap()
        let tab = app.tabBars.buttons["Family"]
        XCTAssertTrue(tab.waitForExistence(timeout: 20))
        tab.tap()
        openSheet(app)
        type("Alice", in: app)
        let button = app.buttons["leave.button"]
        XCTAssertTrue(button.isEnabled, "the demo offers the whole flow")
        button.tap()
        XCTAssertTrue(start.waitForExistence(timeout: 10), "the demo is left: the welcome shows")
        XCTAssertFalse(app.staticTexts["Your account is deleted"].exists, "no farewell in the demo")
        XCTAssertFalse(app.tabBars.firstMatch.exists)
    }
}
