import XCTest

/// «All in one» on FakeHub, in English: its row at the bottom of the Services list under a caption, its page with the
/// switches (a switch changes only once the hub answered; adding asks for Face ID), the notice about services connected
/// on their own, the connect section, and ChatGPT's sheet with the name step. An older hub has no row.
@MainActor
final class BundleUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private func launch(_ extra: [String] = []) -> (XCUIApplication, URL) {
        UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty"] + extra)
    }

    private func openPage(_ app: XCUIApplication) {
        let title = app.staticTexts["All in one"]
        for _ in 0..<5 where !title.exists || !title.isHittable { app.swipeUp() }
        XCTAssertTrue(title.waitForExistence(timeout: 10), "the bundle's row shows")
        title.tap()
        XCTAssertTrue(app.navigationBars["All in one"].waitForExistence(timeout: 5), "its page")
    }

    private func tick(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.switches["bundle.tick.\(id)"]
    }

    func testTheRowSitsUnderItsCaptionAndPushesThePage() throws {
        let (app, _) = launch()
        XCTAssertTrue(app.staticTexts["Connect them to ChatGPT or Claude — every service has its own address, and All\u{00A0}in\u{00A0}one is one for all."]
            .waitForExistence(timeout: 10), "the list's intro has the second clause")
        for _ in 0..<3 { app.swipeUp() }
        XCTAssertTrue(app.staticTexts["If your assistant takes only one connector"].exists, "the caption")
        XCTAssertTrue(app.staticTexts["One connector instead of many"].exists, "the row's second line")
        openPage(app)
        XCTAssertTrue(app.staticTexts["What's in “Family Hub”"].waitForExistence(timeout: 5), "the header of the switches")
        XCTAssertTrue(app.staticTexts["After changes, refresh the tool list in Claude or ChatGPT."].exists, "the hint")
        XCTAssertEqual(tick(app, "school").value as? String, "1")
        XCTAssertEqual(tick(app, "photos").value as? String, "1")
    }

    func testUntickingWritesAndTickingInAsksForFaceIDFirst() throws {
        let (app, log) = launch(["-fakeStepUp", "ask"])
        openPage(app)
        let photos = tick(app, "photos")
        XCTAssertTrue(photos.waitForExistence(timeout: 5))
        photos.switches.firstMatch.tap()
        XCTAssertTrue(UITestLaunch.waitFor(log, ["bundle:school"]), "unticking is one write, no step-up")
        XCTAssertEqual(tick(app, "photos").value as? String, "0")
        tick(app, "photos").switches.firstMatch.tap()
        XCTAssertTrue(UITestLaunch.waitFor(log, ["bundle:school", "bundle:photos,school"]),
                      "ticking in is written after the step-up")
        XCTAssertEqual(tick(app, "photos").value as? String, "1")
    }

    func testNothingTickedDimsTheConnectButtonsAndSaysWhy() throws {
        let (app, _) = launch(["-fakeBundle", "none", "-servicesBundle", "connect"])
        let none = app.staticTexts["Switch on at least one service to connect an assistant."]
        XCTAssertTrue(none.waitForExistence(timeout: 10), "one sentence says why")
        let chatGPT = app.buttons.matching(NSPredicate(format: "label CONTAINS 'Connect in ChatGPT'")).firstMatch
        XCTAssertTrue(chatGPT.exists)
        XCTAssertFalse(chatGPT.isEnabled, "dimmed while nothing is ticked")
        XCTAssertEqual(tick(app, "school").value as? String, "0")
    }

    func testTheNoticeNamesTheServicesAlsoConnectedOnTheirOwn() throws {
        let (app, _) = launch(["-servicesBundle", "page"])
        let notice = app.staticTexts["bundle.duplicates"].exists ? app.staticTexts["bundle.duplicates"]
            : app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'Already connected separately'")).firstMatch
        XCTAssertTrue(notice.waitForExistence(timeout: 10), "the notice shows")
        XCTAssertTrue(notice.label.contains("“All in one”"), notice.label)
    }

    func testTheChatGPTSheetAsksForTheNameAndHasItsOwnCopyButton() throws {
        let (app, _) = launch(["-servicesBundle", "sheet"])
        let step2 = app.staticTexts["chatgpt.step.2"]
        XCTAssertTrue(step2.waitForExistence(timeout: 10), "the sheet shows")
        XCTAssertTrue(step2.label.contains("Enter the name “Family Hub” and paste the address as the server URL:"), step2.label)
        XCTAssertTrue(app.staticTexts["chatgpt.sheet.name"].exists, "the name box")
        let copy = app.buttons["chatgpt.sheet.name.copy"]
        XCTAssertEqual(copy.label, "Copy")
        copy.tap()
        XCTAssertEqual(copy.label, "Copied")
        XCTAssertEqual(app.staticTexts["chatgpt.sheet.address"].value as? String, "https://hub.example.org/mcp/all")
    }

    func testAnOlderHubHasNoRow() throws {
        let (app, _) = launch(["-fakeBundle", "older"])
        XCTAssertTrue(app.staticTexts["Connect them to ChatGPT or Claude — every service has its own address."]
            .waitForExistence(timeout: 10), "the intro is the old one")
        for _ in 0..<3 { app.swipeUp() }
        XCTAssertFalse(app.staticTexts["If your assistant takes only one connector"].exists)
        XCTAssertFalse(app.staticTexts["All in one"].exists)
    }
}
