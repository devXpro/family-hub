import XCTest

/// The confirmation sheet against FakeHub (`-fakeConfirm`): this iPhone's keys are made and registered, the fake
/// module asks, and the sheet opens as from a tapped push. What only the real UI shows: the trust step between
/// «Approve» and Face ID, the outcome, a changed receiver's warning, the values of `show`, a sign-up's "To save" facts
/// and the banner.
@MainActor
final class ConfirmSheetUITests: XCTestCase {
    override func setUp() {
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

    /// SR1 M3: another receiver of the same name is trusted for the module, so the trust step warns, lists it, and
    /// makes neither button the filled default; the sheet names the module with its id.
    func testANewReceiverNamedLikeATrustedOneIsWarnedAbout() throws {
        let app = launch("twin")
        XCTAssertTrue(app.staticTexts["Log in to example.com?"].waitForExistence(timeout: 15))
        let from = app.staticTexts.matching(NSPredicate(format: "label ENDSWITH %@", "· school")).firstMatch
        XCTAssertTrue(from.exists, "the module's id after its name:\n\(app.debugDescription)")
        app.buttons["confirm.approve"].tap()

        XCTAssertTrue(app.staticTexts["Trust Mac (Paseo)?"].waitForExistence(timeout: 5))
        let warning = app.descendants(matching: .any)["confirm.trust.warning.samename"]
        XCTAssertTrue(warning.waitForExistence(timeout: 5), "the same-name warning:\n\(app.debugDescription)")
        XCTAssertTrue(app.descendants(matching: .any)["confirm.trust.trusted"].exists, "the trusted one is listed")
        shoot(app, "fxa-trust-twin")
        app.buttons["confirm.distrust"].tap()
        outcome(app, "Denied")
    }

    /// A mint (a sign-up): the sheet lists what this iPhone saves first, the bound site leading as «Website» above the
    /// module's title (the bound texts and the login in full, named plainly), and the password it makes by its length
    /// only; approving trusts the receiver first, then one Face ID makes the password, saves it and sends it.
    func testASignUpShowsWhatItSavesAndMakesThePasswordHere() throws {
        let app = launch("signup")
        let title = app.staticTexts["Create a login on example.com?"]
        XCTAssertTrue(title.waitForExistence(timeout: 15))
        XCTAssertTrue(app.staticTexts["alice@example.com"].exists, "the login in full:\n\(app.debugDescription)")
        let site = app.staticTexts["https://example.com"]
        XCTAssertTrue(site.exists)
        // «Website» and «Alias», or the form's own labels when an earlier test of this run read the form: never the raw
        // keys.
        XCTAssertFalse(app.staticTexts["site"].exists || app.staticTexts["alias"].exists,
                       "no raw keys:\n\(app.debugDescription)")
        XCTAssertLessThan(site.frame.minY, title.frame.minY, "the bound site leads, above the module's title")
        XCTAssertTrue(app.staticTexts["20 characters, made on this iPhone"].exists)
        shoot(app, "sheet-signup")
        app.buttons["confirm.approve"].tap()

        XCTAssertTrue(app.staticTexts["Trust Mac (Paseo)?"].waitForExistence(timeout: 5))
        app.buttons["confirm.trust"].tap()
        outcome(app, "Approved")
        XCTAssertTrue(app.staticTexts["Approved and sent to Mac (Paseo)."].exists)
        shoot(app, "signup-approved")
    }

    /// A mint whose password rule no value fits is refused at once, with nothing to approve.
    func testASignUpThisIPhoneCannotMakeSaysSo() throws {
        let app = launch("signup-rules")
        outcome(app, "This iPhone can't make a password that fits this site's rules.")
        shoot(app, "signup-rules")
        XCTAssertFalse(app.buttons["confirm.approve"].exists)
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
