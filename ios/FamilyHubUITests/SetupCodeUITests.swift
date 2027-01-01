import XCTest

/// Setup codes on FakeHub's "Linked device" (`-fakeSetupCode`): the phone number, then the pairing code drawn
/// read-only and large with its Copy button, "Check" (a GET, no PUT) or the sheet's own re-read finishing it the same
/// way (the done card in place), reads that fail five times in a row stopping with «Couldn't refresh» and «Retry», and
/// a sign-out that never names the code's key; and a module with nothing to set up (`-fakeNoSetup`) that has no Setup
/// row. Dark screenshots go to `$FH_SHOTS_DIR` when the runner has it.
@MainActor
final class SetupCodeUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        guard let folder = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.8)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name).png"))
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// The keys of the setup PUTs the fake hub received, `<module>:key,key` each (`-fakeTabLog`'s `.setup`).
    private func setupPuts(_ log: URL) -> [String] {
        let text = (try? String(contentsOf: URL(filePath: log.path + ".setup"), encoding: .utf8)) ?? ""
        return text.split(separator: "\n").map(String.init)
    }

    private func waitForPuts(_ log: URL, _ expected: [String], timeout: TimeInterval = 10) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if setupPuts(log) == expected { return true }
            UITestLaunch.pause(0.2)
        }
        return setupPuts(log) == expected
    }

    /// The service's page with its setup sheet open, on the phone step.
    private func launch(_ linking: String, waitSeconds: Int? = nil) -> (XCUIApplication, URL) {
        UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-fakeSetupCode", linking,
                          "-servicesOpen", "linked", "-servicesSheet", "setup", "-appearance", "dark"]
                         + (waitSeconds.map { ["-setupWaitSeconds", String($0)] } ?? []))
    }

    /// Types the phone number and goes on to the code.
    private func passThePhoneStep(_ app: XCUIApplication) {
        let phone = element(app, "field.phone")
        // `-servicesSheet setup` opens the sheet once the services are read; on a slow runner the row is tapped instead.
        if !phone.waitForExistence(timeout: 15) {
            let row = element(app, "service.setup")
            if row.waitForExistence(timeout: 10), row.isHittable { row.tap() }
        }
        XCTAssertTrue(phone.waitForExistence(timeout: 20), "the phone step\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["Step 1 of 2"].exists)
        XCTAssertTrue(app.staticTexts["The service checks them on the next step."].exists, "a first step saves nothing")
        phone.tap()
        phone.typeText("+48600000000")
        let next = element(app, "setup.submit")
        XCTAssertTrue(next.waitForExistence(timeout: 5))
        next.tap()
    }

    private func code(_ app: XCUIApplication) -> XCUIElement {
        let code = element(app, "setup.code.pairing")
        XCTAssertTrue(code.waitForExistence(timeout: 10), "the code step\n\(app.debugDescription)")
        return code
    }

    func testTheCodeShowsWithCopyAndCheckFinishesInPlace() throws {
        // The sheet reads the step again only every 10 minutes: what it shows changes on "Check" alone.
        let (app, log) = launch("check", waitSeconds: 600)
        passThePhoneStep(app)
        let code = code(app)
        XCTAssertTrue(app.staticTexts["Step 2 of 2"].exists)
        XCTAssertEqual(code.label, "Pairing code")
        XCTAssertEqual(code.value as? String, "K7QM-2X9P", "the code is its value, read as its characters")
        XCTAssertTrue(app.staticTexts["Type this code on your other device: Settings → Linked devices."].exists, "the note")
        XCTAssertTrue(app.staticTexts["This screen checks again by itself every few seconds."].exists, "the footer")
        XCTAssertFalse(element(app, "setup.submit").exists, "a waiting step has no ✓")
        XCTAssertFalse(element(app, "field.phone").exists, "nothing to type at this step")
        shoot(app, "setup-code-dark")

        let copy = element(app, "setup.code.pairing.copy")
        XCTAssertEqual(copy.label, "Copy")
        copy.tap()
        let copied = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == 'Copied'"), object: copy)
        XCTAssertEqual(XCTWaiter().wait(for: [copied], timeout: 5), .completed, "the button says Copied")

        let check = element(app, "setup.check")
        XCTAssertTrue(check.exists && check.label == "Check")
        check.tap()
        // The same ending as the sheet's own re-read: the done card in place, no "Settings saved".
        let done = app.staticTexts["You're signed in. To change anything, sign out and set it up again."]
        XCTAssertTrue(done.waitForExistence(timeout: 10), "linked: the done card\n\(app.debugDescription)")
        XCTAssertFalse(app.staticTexts["Settings saved"].exists)
        XCTAssertFalse(element(app, "setup.code.pairing").exists)
        XCTAssertEqual(setupPuts(log), ["linked:phone"], "Check is a read: no PUT")

        element(app, "setup.close").tap()
        let row = element(app, "service.setup")
        XCTAssertTrue(row.waitForExistence(timeout: 5))
        let configured = NSPredicate(format: "label CONTAINS %@", "Done")
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: configured, object: row)], timeout: 10),
                       .completed, "the row says it is set up: \(row.label)")
    }

    func testReadsThatKeepFailingStopWithRetry() throws {
        let (app, log) = launch("fail", waitSeconds: 1)
        passThePhoneStep(app)
        let code = code(app)
        // Five failed reads a second apart, then the sheet stops reading by itself.
        let failed = app.staticTexts["Couldn't refresh. The code may be out of date."]
        XCTAssertTrue(failed.waitForExistence(timeout: 30), "the reads stopped\n\(app.debugDescription)")
        XCTAssertTrue(code.exists, "the code stays: no answer said the step changed")
        XCTAssertFalse(app.staticTexts["This screen checks again by itself every few seconds."].exists)
        XCTAssertFalse(element(app, "setup.check").exists)
        let retry = element(app, "setup.retry")
        XCTAssertTrue(retry.exists && retry.label == "Retry" && retry.isEnabled)
        shoot(app, "setup-code-refresh-failed-dark")
        XCTAssertEqual(setupPuts(log), ["linked:phone"], "reads are GETs")
    }

    func testTheWaitingStepFinishesByItselfAndSignOutLeavesTheCodeOut() throws {
        let (app, log) = launch("auto")
        passThePhoneStep(app)
        _ = code(app)
        // About two reads of 3 s each, with nothing pressed.
        let done = app.staticTexts["You're signed in. To change anything, sign out and set it up again."]
        XCTAssertTrue(done.waitForExistence(timeout: 30), "linked by itself\n\(app.debugDescription)")
        XCTAssertFalse(element(app, "setup.code.pairing").exists)
        shoot(app, "setup-code-done-dark")

        try UITestLaunch.tapButton(app, "Sign out")
        try UITestLaunch.tapButton(app, "Sign out")
        XCTAssertTrue(waitForPuts(log, ["linked:phone", "linked:phone"]), "the sign-out names the phone only: \(setupPuts(log))")
    }

    func testAModuleWithNothingToSetUpHasNoSetupRow() throws {
        let app = UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-fakeNoSetup", "school",
                                    "-servicesOpen", "school", "-appearance", "dark"]).0
        XCTAssertTrue(app.staticTexts["Connect to an assistant"].waitForExistence(timeout: 15), "the page is up")
        XCTAssertTrue(app.switches.firstMatch.exists, "the owner's switch is there")
        XCTAssertFalse(element(app, "service.setup").exists, "no Setup row")
        XCTAssertFalse(app.staticTexts["Needs setup"].exists)
        shoot(app, "no-setup-row-dark")
        app.terminate()

        // Another service keeps its row.
        let photos = UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-fakeNoSetup", "school",
                                       "-servicesOpen", "photos"]).0
        XCTAssertTrue(element(photos, "service.setup").waitForExistence(timeout: 15), "a module with a setup keeps it")
    }
}
