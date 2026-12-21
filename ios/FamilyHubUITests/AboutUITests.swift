import XCTest

/// The Family tab's About group on FakeHub: Privacy Policy, Support and the version are rows of the list.
@MainActor
final class AboutUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    func testAboutRowsAreInTheFamilyList() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-familyScreen", "f1-about", "-appearance", "light"])
        let tab = app.tabBars.buttons["Family"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the Family tab is in the bar")
        tab.tap()
        let privacy = app.buttons["about.privacyPolicy"]
        XCTAssertTrue(privacy.waitForExistence(timeout: 10), "the Privacy Policy row")
        XCTAssertTrue(app.buttons["about.support"].exists, "the Support row")
        XCTAssertEqual(privacy.label, "Privacy Policy")
        XCTAssertEqual(app.buttons["about.support"].label, "Support")
        let version = app.descendants(matching: .any).matching(identifier: "about.version").firstMatch
        XCTAssertTrue(version.exists, "the version row")
        XCTAssertTrue(version.label.contains("Version"), version.label)
        XCTAssertTrue(version.label.contains("1.0.1"), version.label)
    }
}
