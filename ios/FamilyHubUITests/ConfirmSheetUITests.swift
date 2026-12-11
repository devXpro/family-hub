import XCTest

/// The confirmation sheet against FakeHub (`-fakeConfirm`): this iPhone's keys are made and registered, the fake
/// module asks, and the sheet opens as from a tapped push. What only the real UI shows: the trust step between
/// «Approve» and Face ID, the outcome, a changed receiver's warning, the values of `show` and the banner.
@MainActor
final class ConfirmSheetUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private func launch(_ kind: String) -> XCUIApplication {
        UITestLaunch.app(["-fakeHub", "default", "-fakePush", "allowed", "-fakeConfirm", kind]).0
    }

    /// A screenshot of the app for the work package's report, written only when the runner's environment names a
    /// folder (`TEST_RUNNER_FH_SHOTS_DIR=<folder> xcodebuild test …`).
    private func shoot(_ app: XCUIApplication, _ name: String) {
        guard let folder = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.6)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "S-app-\(name).png"))
    }

    private func outcome(_ app: XCUIApplication, _ text: String) {
        XCTAssertTrue(app.staticTexts[text].waitForExistence(timeout: 10), "\(text) shows:\n\(app.debugDescription)")
    }

    func testApprovingForANewReceiverAsksToTrustItFirst() throws {
        let app = launch("login")
        XCTAssertTrue(app.staticTexts["Log in to example.com?"].waitForExistence(timeout: 15))
        XCTAssertTrue(app.staticTexts["Mac (Paseo)"].exists)
        XCTAssertTrue(app.staticTexts["confirm.code"].exists)
        shoot(app, "sheet-login")
        app.buttons["confirm.approve"].tap()

        XCTAssertTrue(app.staticTexts["Trust Mac (Paseo)?"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["confirm.trust.fingerprint"].exists)
        shoot(app, "trust-step")
        app.buttons["confirm.trust"].tap()

        outcome(app, "Approved")
        XCTAssertTrue(app.staticTexts["Approved and sent to Mac (Paseo)."].exists)
        shoot(app, "approved")
        app.buttons["confirm.done"].tap()
        XCTAssertTrue(app.staticTexts["Log in to example.com?"].waitForNonExistence(timeout: 5))

        // The receiver is trusted now: Family → Notifications and calls → Trusted receivers, with Forget.
        app.tabBars.buttons["Family"].tap()
        try UITestLaunch.tapButton(app, "Notifications and calls")
        let fingerprint = app.staticTexts["confirm.settings.fingerprint"]
        XCTAssertTrue(app.navigationBars["Notifications and calls"].waitForExistence(timeout: 10))
        for _ in 0..<6 where !fingerprint.exists {
            app.swipeUp()
            UITestLaunch.pause(0.4)
        }
        XCTAssertTrue(fingerprint.waitForExistence(timeout: 5), "this iPhone's fingerprint shows:\n\(app.debugDescription)")
        shoot(app, "settings")
        app.buttons["confirm.settings.receivers"].tap()
        let row = app.staticTexts["Mac (Paseo)"]
        XCTAssertTrue(row.waitForExistence(timeout: 5))
        shoot(app, "trusted-receivers")
        row.swipeLeft()
        try UITestLaunch.tapButton(app, "Forget")
        try UITestLaunch.tapButton(app, "Forget")
        XCTAssertTrue(app.staticTexts["Mac (Paseo)"].waitForNonExistence(timeout: 5))
    }

    func testDenyingEndsTheRequest() throws {
        let app = launch("plain")
        XCTAssertTrue(app.staticTexts["Send the message?"].waitForExistence(timeout: 15))
        XCTAssertTrue(app.staticTexts["To: Bella's teacher"].exists)
        shoot(app, "sheet-plain")
        app.buttons["confirm.deny"].tap()
        outcome(app, "Denied")
    }

    func testAReceiverWithAChangedKeyIsRefusedAndThePersonWarned() throws {
        let app = launch("changed")
        outcome(app, "The receiver's key has changed")
        shoot(app, "receiver-changed")
        XCTAssertFalse(app.buttons["confirm.approve"].exists)
    }

    func testShowRevealsTheValuesHereAndHidesThem() throws {
        let app = launch("show")
        XCTAssertTrue(app.staticTexts["Show the login for example.com?"].waitForExistence(timeout: 15))
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["correct horse battery staple"].waitForExistence(timeout: 10))
        shoot(app, "show-values")
        app.buttons["confirm.hide"].tap()
        outcome(app, "Approved")
        XCTAssertFalse(app.staticTexts["correct horse battery staple"].exists)
    }

    func testTheBannerOpensWhatWaits() throws {
        let app = launch("banner")
        let banner = app.buttons["confirm.banner"]
        XCTAssertTrue(banner.waitForExistence(timeout: 20), "the banner shows:\n\(app.debugDescription)")
        shoot(app, "banner")
        banner.tap()
        XCTAssertTrue(app.staticTexts["Send the message?"].waitForExistence(timeout: 10))
        app.buttons["confirm.approve"].tap()
        outcome(app, "Approved")
    }
}
