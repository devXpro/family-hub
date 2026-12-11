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

    private func outcome(_ app: XCUIApplication, _ text: String) {
        XCTAssertTrue(app.staticTexts[text].waitForExistence(timeout: 10), "\(text) shows:\n\(app.debugDescription)")
    }

    func testApprovingForANewReceiverAsksToTrustItFirst() throws {
        let app = launch("login")
        XCTAssertTrue(app.staticTexts["Log in to example.com?"].waitForExistence(timeout: 15))
        XCTAssertTrue(app.staticTexts["Mac (Paseo)"].exists)
        XCTAssertTrue(app.staticTexts["confirm.code"].exists)
        app.buttons["confirm.approve"].tap()

        XCTAssertTrue(app.staticTexts["Trust Mac (Paseo)?"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["confirm.trust.fingerprint"].exists)
        app.buttons["confirm.trust"].tap()

        outcome(app, "Approved")
        XCTAssertTrue(app.staticTexts["Approved and sent to Mac (Paseo)."].exists)
        app.buttons["confirm.done"].tap()
        XCTAssertTrue(app.staticTexts["Log in to example.com?"].waitForNonExistence(timeout: 5))
    }

    func testDenyingEndsTheRequest() throws {
        let app = launch("plain")
        XCTAssertTrue(app.staticTexts["Send the message?"].waitForExistence(timeout: 15))
        XCTAssertTrue(app.staticTexts["To: Bella's teacher"].exists)
        app.buttons["confirm.deny"].tap()
        outcome(app, "Denied")
    }

    func testAReceiverWithAChangedKeyIsRefusedAndThePersonWarned() throws {
        let app = launch("changed")
        outcome(app, "The receiver's key has changed")
        XCTAssertFalse(app.buttons["confirm.approve"].exists)
    }

    func testShowRevealsTheValuesHereAndHidesThem() throws {
        let app = launch("show")
        XCTAssertTrue(app.staticTexts["Show the login for example.com?"].waitForExistence(timeout: 15))
        app.buttons["confirm.approve"].tap()
        XCTAssertTrue(app.staticTexts["correct horse battery staple"].waitForExistence(timeout: 10))
        app.buttons["confirm.hide"].tap()
        outcome(app, "Approved")
        XCTAssertFalse(app.staticTexts["correct horse battery staple"].exists)
    }

    func testTheBannerOpensWhatWaits() throws {
        let app = launch("banner")
        let banner = app.buttons["confirm.banner"]
        XCTAssertTrue(banner.waitForExistence(timeout: 20), "the banner shows:\n\(app.debugDescription)")
        banner.tap()
        XCTAssertTrue(app.staticTexts["Send the message?"].waitForExistence(timeout: 10))
        app.buttons["confirm.approve"].tap()
        outcome(app, "Approved")
    }
}
