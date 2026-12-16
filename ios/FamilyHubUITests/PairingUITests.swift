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

    /// The pairing form's camera (`-fakeScan` stands in for it) reads the code: the form is sent by itself.
    private func scan(_ app: XCUIApplication) {
        let viewfinder = element(app, "scan.viewfinder")
        XCTAssertTrue(viewfinder.waitForExistence(timeout: 10), "it opens on the camera:\n\(app.debugDescription)")
        viewfinder.tap()
    }

    func testScanningTheCodeConnectsWithOneFaceIDThatStartsByItself() throws {
        let app = launch(["-fakePairing", "YES", "-fakeScan", FakeHub.pairingCode])
        try openPairForm(app)
        XCTAssertFalse(app.buttons["form.submit"].exists, "the scan sends it")
        shoot(app, "A5a-scan")
        scan(app)
        // The same sheet turns into the pairing; the code is this sheet's scan, so Face ID starts by itself.
        XCTAssertTrue(element(app, "confirm.question").waitForExistence(timeout: 15),
                      "the pairing in place:\n\(app.debugDescription)")
        XCTAssertTrue(element(app, "confirm.pair.receives").exists, "what the receiver will get, before Face ID")
        XCTAssertTrue(element(app, "confirm.module").exists, "the hub's label of the module")
        XCTAssertTrue(element(app, "confirm.connected").waitForExistence(timeout: 15), "paired")
        XCTAssertTrue(app.staticTexts["macbook-pro is connected"].exists)
        XCTAssertTrue(app.navigationBars["Pair a Mac"].waitForNonExistence(timeout: 5), "the sheet closes by itself")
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
        // Without pins the prefill is an ordinary value of the code typed by hand.
        let manual = element(app, "scan.manual")
        XCTAssertTrue(manual.waitForExistence(timeout: 10))
        manual.tap()
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertEqual(field.value as? String, FakeHub.strangerCode)
        element(app, "scan.camera").tap()
        scan(app)
        // Not a pairing form (no pins): its sheet closes, and the confirmation opens over the tab, where nothing was
        // kept: the sheet asks for the code, and the real Mac's code is not the stranger's key.
        let pairScan = app.buttons["confirm.pair.scan"]
        XCTAssertTrue(pairScan.waitForExistence(timeout: 15), "the sheet asks for the code:\n\(app.debugDescription)")
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled)
        pairScan.tap()
        XCTAssertTrue(element(app, "confirm.pair.wrong").waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled, "the stranger is never approvable")
        shoot(app, "FX3-sheet-wrong")
        app.buttons["confirm.deny"].tap()
        XCTAssertTrue(app.staticTexts["Denied"].waitForExistence(timeout: 10))
    }

    func testAPinsFieldIgnoresThePrefill() throws {
        let app = launch(["-fakePairing", "prefill"])
        try openPairForm(app)
        // No camera on the simulator without -fakeScan: the code typed by hand.
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertNotEqual(field.value as? String, FakeHub.strangerCode, "the prefilled code is never shown")
        XCTAssertNotEqual(field.value as? String, ReceiverCode.grouped(FakeHub.strangerCode))
        XCTAssertTrue(element(app, "scan.count").exists, "how much of the code is typed")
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
