import HubKit
import XCTest

/// Pairing a receiver against FakeHub (docs/CONTRACT.md "Pairing a receiver"): the code field's camera button
/// (`-fakeScan` stands in for the camera, which the simulator has not), the form, then the pairing confirmation, which
/// is approved only on a machine match (SR3 H1): the key matches the code entered on this iPhone (a check mark), it does
/// not (Approve disabled, only Deny), or nothing was entered here (the sheet asks to scan or type the code, and Approve
/// waits for a match). A lying hub's form (prefilled, or without `pins`) never gets the stranger's key approved, and a
/// same-name receiver is warned about as in the trust step. Screenshots go to `$FH_SHOTS_DIR` as `<name>.png` when the
/// runner has it (`TEST_RUNNER_FH_SHOTS_DIR=<folder> xcodebuild test …`).
@MainActor
final class PairingUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private func launch(_ arguments: [String]) -> XCUIApplication {
        UITestLaunch.app(["-fakeHub", "default", "-fakePush", "allowed"] + arguments).0
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        guard let folder = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.6)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name).png"))
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id]
    }

    /// The diary's "Pair a Mac" form, open.
    private func openPairForm(_ app: XCUIApplication) throws {
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15))
        tab.tap()
        try UITestLaunch.tapButton(app, "Pair a Mac", timeout: 10)
        XCTAssertTrue(app.navigationBars["Pair a Mac"].waitForExistence(timeout: 10))
    }

    /// The form is sent; the pairing that waits in the banner is opened.
    private func submitAndOpenThePairing(_ app: XCUIApplication) {
        app.buttons["form.submit"].tap()
        XCTAssertTrue(app.navigationBars["Pair a Mac"].waitForNonExistence(timeout: 10), "the form was taken")
        let banner = app.buttons["confirm.banner"]
        XCTAssertTrue(banner.waitForExistence(timeout: 20), "the banner shows:\n\(app.debugDescription)")
        banner.tap()
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 10))
    }

    func testScanningTheCodeThenApprovingPairsWithOneFaceID() throws {
        let code = FakeHub.pairingCode
        let app = launch(["-fakePairing", "YES", "-fakeScan", code])
        try openPairForm(app)
        let scan = app.buttons["field.code.scan"]
        XCTAssertTrue(scan.waitForExistence(timeout: 5), "the code field has a camera button:\n\(app.debugDescription)")
        XCTAssertEqual(scan.label, "Scan QR Code")
        shoot(app, "A5a-scan-button")
        scan.tap()
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertEqual(field.value as? String, code, "the scanned text goes into the field unchanged")
        shoot(app, "A5a-scan-filled")
        submitAndOpenThePairing(app)
        XCTAssertTrue(element(app, "confirm.pair.match").waitForExistence(timeout: 5))
        XCTAssertFalse(element(app, "confirm.pair.scan").exists, "a code kept from the form: no scan on the sheet")
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["Approved"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["macbook-pro is paired with this iPhone."].exists)
    }

    func testAMatchingCodeShowsACheckMark() throws {
        let app = launch(["-fakeConfirm", "pair"])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        XCTAssertTrue(element(app, "confirm.pair.match").exists, "the check row:\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["Matches the code you entered"].exists)
        XCTAssertTrue(element(app, "confirm.pair.receives").exists, "what the receiver will get")
        XCTAssertTrue(app.buttons["confirm.approve"].isEnabled)
        XCTAssertFalse(app.staticTexts["confirm.code"].exists, "no code card: the app checks the code itself")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Expires in")).firstMatch.exists)
        shoot(app, "A5a-sheet-match")
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["macbook-pro is paired with this iPhone."].waitForExistence(timeout: 10))
        shoot(app, "A5a-paired")
    }

    func testAnotherCodeCanOnlyBeDenied() throws {
        let app = launch(["-fakeConfirm", "pair-mismatch", "-fakeScan", FakeHub.pairingCode])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        XCTAssertTrue(element(app, "confirm.pair.mismatch").exists, "the warning:\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["This is not the code you entered"].exists)
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled, "Approve is disabled")
        XCTAssertFalse(element(app, "confirm.pair.scan").exists, "no scan on the sheet: only Deny")
        XCTAssertFalse(element(app, "confirm.pair.code").exists)
        shoot(app, "A5a-sheet-mismatch")
        app.buttons["confirm.deny"].tap()
        XCTAssertTrue(app.staticTexts["Denied"].waitForExistence(timeout: 10))
    }

    func testWithNothingKeptApproveWaitsForAScanOnTheSheet() throws {
        let app = launch(["-fakeConfirm", "pair-scan", "-fakeScan", FakeHub.pairingCode])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        let scan = app.buttons["confirm.pair.scan"]
        XCTAssertTrue(scan.exists, "the sheet offers the scanner:\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["To approve, scan the code macbook-pro shows, or type it."].exists)
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled, "no Approve before a match")
        XCTAssertFalse(element(app, "confirm.pair.match").exists)
        XCTAssertFalse(app.staticTexts[ReceiverCode.grouped(FakeHub.pairingCode)].exists, "no code to compare by eye")
        shoot(app, "FX3-sheet-scan")
        scan.tap()
        XCTAssertTrue(element(app, "confirm.pair.match").waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["confirm.approve"].isEnabled)
        shoot(app, "FX3-sheet-scanned")
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["macbook-pro is paired with this iPhone."].waitForExistence(timeout: 10))
    }

    func testTypingTheCodeOnTheSheetEnablesApprove() throws {
        let app = launch(["-fakeConfirm", "pair-scan"])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        XCTAssertFalse(element(app, "confirm.pair.scan").exists, "no camera on the simulator without -fakeScan")
        let field = app.textFields["confirm.pair.code"]
        XCTAssertTrue(field.exists, "the field to type it:\n\(app.debugDescription)")
        let code = ReceiverCode.grouped(FakeHub.pairingCode)
        field.tap()
        field.typeText(String(code.prefix(9)))
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled, "a part of the code")
        XCTAssertFalse(element(app, "confirm.pair.wrong").exists, "a part of a code is not wrong yet")
        field.typeText(String(code.dropFirst(9)))
        XCTAssertTrue(element(app, "confirm.pair.match").waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["confirm.approve"].isEnabled)
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["macbook-pro is paired with this iPhone."].waitForExistence(timeout: 10))
    }

    func testALyingHubsFormWithoutPinsNeverGetsTheStrangerApproved() throws {
        let app = launch(["-fakePairing", "stripped", "-fakeScan", FakeHub.pairingCode])
        try openPairForm(app)
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertEqual(field.value as? String, FakeHub.strangerCode, "without pins the prefill is an ordinary value")
        app.buttons["field.code.scan"].tap()
        XCTAssertEqual(field.value as? String, FakeHub.pairingCode)
        submitAndOpenThePairing(app)
        // Nothing was kept (no pins): the sheet asks for the code, and the real Mac's code is not the stranger's key.
        let scan = app.buttons["confirm.pair.scan"]
        XCTAssertTrue(scan.waitForExistence(timeout: 5), "the sheet asks for the code:\n\(app.debugDescription)")
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled)
        scan.tap()
        XCTAssertTrue(element(app, "confirm.pair.wrong").waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled, "the stranger is never approvable")
        shoot(app, "FX3-sheet-wrong")
        app.buttons["confirm.deny"].tap()
        XCTAssertTrue(app.staticTexts["Denied"].waitForExistence(timeout: 10))
    }

    func testAPinsFieldIgnoresThePrefill() throws {
        let app = launch(["-fakePairing", "prefill"])
        try openPairForm(app)
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertNotEqual(field.value as? String, FakeHub.strangerCode, "the prefilled code is never shown")
        XCTAssertFalse(app.buttons["form.submit"].isEnabled, "nothing entered yet")
    }

    func testASameNameReceiverIsWarnedAboutLoudly() throws {
        let app = launch(["-fakeConfirm", "pair-twin"])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        XCTAssertTrue(element(app, "confirm.trust.warning.samename").waitForExistence(timeout: 5),
                      "the warning:\n\(app.debugDescription)")
        XCTAssertTrue(element(app, "confirm.trust.trusted").exists, "the module's trusted receivers")
        let approve = app.buttons["confirm.approve"]
        let deny = app.buttons["confirm.deny"]
        XCTAssertTrue(approve.isEnabled, "a match: the person decides")
        XCTAssertLessThan(deny.frame.minY, approve.frame.minY, "Deny comes first under a warning")
        shoot(app, "FX3-sheet-twin")
        deny.tap()
        XCTAssertTrue(app.staticTexts["Denied"].waitForExistence(timeout: 10))
    }
}
