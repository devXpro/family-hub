import HubKit
import XCTest

/// Pairing a receiver against FakeHub (docs/CONTRACT.md "Pairing a receiver"): the code field's camera button
/// (`-fakeScan` stands in for the camera, which the simulator has not), the form, then the pairing confirmation in its
/// three cases: the key matches the code entered on this iPhone, it does not (Approve disabled), nothing was entered
/// here (compare by eye). Screenshots go to `$FH_SHOTS_DIR` as `A5a-<name>.png` when the runner has it
/// (`TEST_RUNNER_FH_SHOTS_DIR=<folder> xcodebuild test …`).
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
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "A5a-\(name).png"))
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id]
    }

    func testScanningTheCodeThenApprovingPairsWithOneFaceID() throws {
        let code = FakeHub.pairingCode
        let app = launch(["-fakePairing", "YES", "-fakeScan", code])
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15))
        tab.tap()
        try UITestLaunch.tapButton(app, "Pair a Mac", timeout: 10)
        XCTAssertTrue(app.navigationBars["Pair a Mac"].waitForExistence(timeout: 10))

        let scan = app.buttons["field.code.scan"]
        XCTAssertTrue(scan.waitForExistence(timeout: 5), "the code field has a camera button:\n\(app.debugDescription)")
        XCTAssertEqual(scan.label, "Scan QR Code")
        shoot(app, "scan-button")
        scan.tap()
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertEqual(field.value as? String, code, "the scanned text goes into the field unchanged")
        shoot(app, "scan-filled")
        app.buttons["form.submit"].tap()
        XCTAssertTrue(app.navigationBars["Pair a Mac"].waitForNonExistence(timeout: 10), "the form was taken")

        // The pairing waits in the banner (the pending list is read once the form is taken).
        let banner = app.buttons["confirm.banner"]
        XCTAssertTrue(banner.waitForExistence(timeout: 20), "the banner shows:\n\(app.debugDescription)")
        banner.tap()
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 10))
        XCTAssertTrue(element(app, "confirm.pair.match").waitForExistence(timeout: 5))
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["Approved"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["macbook-pro is paired with this iPhone."].exists)
    }

    func testAMatchingCodeShowsACheckMark() throws {
        let app = launch(["-fakeConfirm", "pair"])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        XCTAssertTrue(element(app, "confirm.pair.match").exists, "the check row:\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["Matches the code you entered"].exists)
        XCTAssertTrue(app.buttons["confirm.approve"].isEnabled)
        XCTAssertFalse(app.staticTexts["confirm.code"].exists, "no code card: the app checks the code itself")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Expires in")).firstMatch.exists)
        shoot(app, "sheet-match")
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["macbook-pro is paired with this iPhone."].waitForExistence(timeout: 10))
        shoot(app, "paired")
    }

    func testAnotherCodeCannotBeApproved() throws {
        let app = launch(["-fakeConfirm", "pair-mismatch"])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        XCTAssertTrue(element(app, "confirm.pair.mismatch").exists, "the warning:\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["This is not the code you entered"].exists)
        XCTAssertFalse(app.buttons["confirm.approve"].isEnabled, "Approve is disabled")
        shoot(app, "sheet-mismatch")
        app.buttons["confirm.deny"].tap()
        XCTAssertTrue(app.staticTexts["Denied"].waitForExistence(timeout: 10))
    }

    func testWithNothingEnteredHereTheCodeIsShownToCompare() throws {
        let app = launch(["-fakeConfirm", "pair-fallback"])
        XCTAssertTrue(app.staticTexts["Pair macbook-pro?"].waitForExistence(timeout: 15))
        let fingerprint = app.staticTexts["confirm.pair.fingerprint"]
        XCTAssertTrue(fingerprint.exists, "the code to compare:\n\(app.debugDescription)")
        XCTAssertEqual(fingerprint.label, ReceiverCode.grouped(FakeHub.pairingCode))
        XCTAssertTrue(app.staticTexts["Compare it with the code on macbook-pro's screen."].exists)
        XCTAssertTrue(app.buttons["confirm.approve"].isEnabled)
        XCTAssertFalse(app.staticTexts["confirm.code"].exists, "the fingerprint row is what is compared")
        shoot(app, "sheet-compare")
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["macbook-pro is paired with this iPhone."].waitForExistence(timeout: 10))
    }
}
