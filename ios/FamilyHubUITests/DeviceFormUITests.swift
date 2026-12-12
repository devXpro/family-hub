import XCTest

/// A form sealed to the device on FakeHub's school diary (`-fakeSavedLogins YES`), end to end: without confirmation
/// keys "Save a login" says to turn confirmations on first and opens «Notifications and calls» in the sheet; once on,
/// back in the form the fields are drawn, the login is saved (sent once, the password only in the bundle), the saved
/// login's "Log in" asks a confirmation that waits in the banner, and approving it opens that bundle on this iPhone
/// and hands it to the receiver. Screenshots go to `$FH_SHOTS_DIR` when the runner has it.
@MainActor
final class DeviceFormUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    func testALoginSavedThroughADeviceSealedFormIsOpenedByAConfirmation() throws {
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-fakePush", "allowed", "-fakeSavedLogins", "YES"])
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the Diary tab is in the bar")
        tab.tap()

        // No keys yet: the form explains, and sends nothing.
        let button = app.buttons["docAction.save_login"]
        XCTAssertTrue(button.waitForExistence(timeout: 10), "Save a login is a header button")
        button.tap()
        XCTAssertTrue(app.navigationBars["Save a login"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["Turn on Confirmations on this iPhone first"].waitForExistence(timeout: 10),
                      "the gate shows:\n\(app.debugDescription)")
        XCTAssertFalse(app.secureTextFields["field.password"].exists, "no field drawn")
        shoot(app, "AW1-gate")
        let settings = app.buttons["form.device.settings"]
        XCTAssertTrue(settings.exists)
        settings.tap()

        // Notifications and calls, in the sheet: Confirm on This iPhone.
        XCTAssertTrue(app.navigationBars["Notifications and calls"].waitForExistence(timeout: 10))
        let on = app.buttons["confirm.settings.on"]
        for _ in 0..<6 where !on.isHittable {
            app.swipeUp()
            UITestLaunch.pause(0.4)
        }
        XCTAssertTrue(on.waitForExistence(timeout: 5), "Confirm on This iPhone shows:\n\(app.debugDescription)")
        on.tap()
        let fingerprint = app.staticTexts["confirm.settings.fingerprint"]
        XCTAssertTrue(fingerprint.waitForExistence(timeout: 10), "the keys are made and registered")
        app.navigationBars["Notifications and calls"].buttons.firstMatch.tap()

        // Back in the form: it reads again and draws the fields.
        let password = app.secureTextFields["field.password"]
        XCTAssertTrue(password.waitForExistence(timeout: 10), "the form is drawn:\n\(app.debugDescription)")
        let lock = app.descendants(matching: .any)["field.password.device"]
        XCTAssertTrue(lock.exists, "the lock only a field sealed to this iPhone shows")
        XCTAssertEqual(lock.label, "Sealed to this iPhone", "what VoiceOver says; no sentence under the field")
        XCTAssertFalse(app.staticTexts["Sealed to this iPhone: only your iPhone can open it."].exists)
        XCTAssertEqual(UITestLaunch.received(log), [], "nothing sent yet")
        let site = app.textFields["field.site"]
        site.tap()
        site.typeText("https://login.example.com")
        let login = app.textFields["field.login"]
        login.tap()
        login.typeText("alice@example.com")
        password.tap()
        password.typeText("correct horse battery staple")
        shoot(app, "UXF2-after-device-form")
        let submit = app.buttons["form.submit"]
        XCTAssertTrue(submit.isEnabled)
        submit.tap()
        XCTAssertTrue(UITestLaunch.waitFor(log, ["form:add:::save_login"]), "sent once, with its opener")
        XCTAssertTrue(app.navigationBars["Save a login"].waitForNonExistence(timeout: 5), "the sheet closes")

        // The saved login's "Log in": a confirmation for this iPhone.
        let row = app.cells.containing(NSPredicate(format: "label CONTAINS %@", "login.example.com")).firstMatch
        for _ in 0..<8 where !row.exists { app.collectionViews.firstMatch.swipeUp(velocity: .slow) }
        XCTAssertTrue(row.waitForExistence(timeout: 5), "the module's new row:\n\(app.debugDescription)")
        row.press(forDuration: 1.2)
        try UITestLaunch.tapButton(app, "Log in")
        XCTAssertTrue(UITestLaunch.waitFor(log, ["logins:k1:log_in", "form:add:::save_login"]),
                      "the action is sent: \(UITestLaunch.received(log))")

        // The banner reads the pending list when the app comes back to the front (or within 20 s).
        XCUIDevice.shared.press(.home)
        UITestLaunch.pause(1)
        app.activate()
        let banner = app.buttons["confirm.banner"]
        XCTAssertTrue(banner.waitForExistence(timeout: 30), "the banner shows:\n\(app.debugDescription)")
        banner.tap()
        XCTAssertTrue(app.staticTexts["Log in to login.example.com?"].waitForExistence(timeout: 10))
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["Trust Mac (Paseo)?"].waitForExistence(timeout: 5))
        app.buttons["confirm.trust"].tap()
        XCTAssertTrue(app.staticTexts["Approved and sent to Mac (Paseo)."].waitForExistence(timeout: 10),
                      "the bundle opened on this iPhone and reached the receiver:\n\(app.debugDescription)")
        shoot(app, "AW1-approved")
        XCTAssertEqual(app.state, .runningForeground)
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        guard let folder = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.6)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name).png"))
    }
}
