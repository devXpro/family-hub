import XCTest

/// A service's page on FakeHub with tab pins (`-fakeTabPins empty`: nothing pinned yet): its "Open" button and the
/// "Show in tab bar" switch above a connect section that is collapsed until it is opened, and a pinned tab showing up
/// in the bar.
@MainActor
final class ServicePageUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private func launch(_ extra: [String] = []) -> XCUIApplication {
        UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-servicesOpen", "school"] + extra).0
    }

    /// The assistants' buttons, found by their words (each button's label also names its tile).
    private func claudeButton(_ app: XCUIApplication) -> XCUIElement {
        app.buttons.matching(NSPredicate(format: "label CONTAINS 'Claude'")).firstMatch
    }

    func testTheConnectSectionIsCollapsedAndOpensOnTap() throws {
        let app = launch()
        XCTAssertTrue(app.buttons["service.connect"].waitForExistence(timeout: 10) || app.staticTexts["service.connect"].waitForExistence(timeout: 2),
                      "the connect section's header shows")
        XCTAssertTrue(app.staticTexts["Connect to an assistant"].exists)
        XCTAssertTrue(app.staticTexts["Connected: Claude"].waitForExistence(timeout: 5)
                      || app.staticTexts["Connected: ChatGPT, Claude"].exists
                      || app.staticTexts["Connected: ChatGPT"].exists, "the header says who it is connected to")
        XCTAssertFalse(claudeButton(app).exists, "collapsed: no assistant button")
        app.staticTexts["Connect to an assistant"].tap()
        XCTAssertTrue(claudeButton(app).waitForExistence(timeout: 5), "opened: the assistant buttons show")
        app.staticTexts["Connect to an assistant"].tap()
        XCTAssertTrue(claudeButton(app).waitForNonExistence(timeout: 5), "closed again")
    }

    func testPinningAddsTheTabAndOpenPushesTheScreen() throws {
        let app = launch()
        let pin = app.switches["service.pin"]
        XCTAssertTrue(pin.waitForExistence(timeout: 10), "the pin switch shows")
        XCTAssertEqual(pin.value as? String, "0", "nothing is pinned yet")
        XCTAssertFalse(app.tabBars.buttons["Diary"].exists, "no module tab in the bar")

        pin.switches.firstMatch.tap()
        XCTAssertTrue(app.tabBars.buttons["Diary"].waitForExistence(timeout: 5), "the pinned tab joins the bar")

        pin.switches.firstMatch.tap()
        XCTAssertTrue(app.tabBars.buttons["Diary"].waitForNonExistence(timeout: 5), "unpinned: the tab leaves the bar")

        let open = app.buttons["service.open"].exists ? app.buttons["service.open"] : app.cells["service.open"]
        XCTAssertTrue(open.waitForExistence(timeout: 5), "Open shows")
        open.tap()
        XCTAssertTrue(app.navigationBars["Diary"].waitForExistence(timeout: 10), "the module's screen is pushed")
        XCTAssertFalse(app.tabBars.buttons["Diary"].exists, "still not in the bar")
    }

    func testAnOlderHubHasNoPinSwitchButStillOpens() throws {
        let app = UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "none", "-servicesOpen", "school"]).0
        // Every tab is in the bar on such a hub, so the app opens on the Diary tab.
        XCTAssertTrue(app.tabBars.buttons["Diary"].waitForExistence(timeout: 10))
        app.tabBars.buttons["Services"].tap()
        XCTAssertTrue(app.staticTexts["Connect to an assistant"].waitForExistence(timeout: 10))
        XCTAssertFalse(app.switches["service.pin"].exists, "no pins on an older hub")
        XCTAssertTrue(app.buttons["service.open"].exists || app.cells["service.open"].exists, "Open still shows")
    }

    // MARK: Who can use it

    /// The owner's "Who can use it" row, scrolled into view.
    private func accessRow(_ app: XCUIApplication) -> XCUIElement {
        let row = app.buttons["service.access"]
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the owner's access row shows")
        for _ in 0..<4 where !row.isHittable { app.swipeUp() }
        return row
    }

    func testTheOwnerPicksSelectedPeopleAndSaves() throws {
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-servicesOpen", "school"])
        let row = accessRow(app)
        XCTAssertTrue(row.label.contains("Who can use it") && row.label.contains("Whole family"),
                      "a service open to the family says so: \(row.label)")
        row.tap()

        let modes = app.segmentedControls["access.mode"]
        XCTAssertTrue(modes.waitForExistence(timeout: 5), "the sheet's segmented control shows")
        XCTAssertTrue(modes.buttons["Whole family"].isSelected)
        XCTAssertFalse(app.buttons["access.save"].isEnabled, "nothing to save yet")
        XCTAssertFalse(app.staticTexts["People"].exists, "no people list while the whole family is in")

        modes.buttons["Selected people"].tap()
        XCTAssertTrue(app.staticTexts["People"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Owner · always has access"].exists, "the owner's row is there, locked")
        XCTAssertTrue(app.staticTexts["People you leave out lose their connections to this service at once. Their data in it stays."].exists)
        let owner = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'access.owner.'")).firstMatch
        XCTAssertTrue(owner.exists)
        XCTAssertFalse(owner.isEnabled, "the owner cannot be unticked")
        XCTAssertTrue(app.buttons["access.save"].isEnabled, "nobody but the owner is a change")

        let bob = app.buttons["access.person.per_bob"]
        XCTAssertTrue(bob.waitForExistence(timeout: 5))
        XCTAssertFalse(bob.isSelected)
        bob.tap()
        XCTAssertTrue(bob.isSelected, "ticked")
        app.buttons["access.save"].tap()

        XCTAssertTrue(UITestLaunch.waitFor(log, ["access:school:selected:per_bob"]), "the hub received the PUT")
        XCTAssertTrue(app.segmentedControls["access.mode"].waitForNonExistence(timeout: 5), "the sheet closed")
        let after = accessRow(app)
        XCTAssertTrue(after.label.contains("You, "), "the row names who is in: \(after.label)")
    }

    func testCancelLeavesTheAccessAsItWas() throws {
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-servicesOpen", "school"])
        accessRow(app).tap()
        let modes = app.segmentedControls["access.mode"]
        XCTAssertTrue(modes.waitForExistence(timeout: 5))
        modes.buttons["Selected people"].tap()
        XCTAssertTrue(app.buttons["access.person.per_bob"].waitForExistence(timeout: 5))
        try UITestLaunch.tapButton(app, UITestLaunch.cancel)
        XCTAssertTrue(modes.waitForNonExistence(timeout: 5), "the sheet closed")
        XCTAssertTrue(accessRow(app).label.contains("Whole family"))
        UITestLaunch.pause(0.5)
        XCTAssertTrue(UITestLaunch.received(log).isEmpty, "nothing reached the hub")
    }
}
