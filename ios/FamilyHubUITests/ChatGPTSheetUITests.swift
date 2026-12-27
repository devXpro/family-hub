import XCTest

/// "Connect in ChatGPT" on a service's page (FakeHub): a sheet with the steps and the address, and nothing opens; the
/// browser-key step first on a hub where the person holds only the app's own key.
@MainActor
final class ChatGPTSheetUITests: XCTestCase {
    private let address = "https://hub.example.org/mcp/school"

    override func setUp() {
        continueAfterFailure = false
    }

    private func launch(_ extra: [String] = []) -> XCUIApplication {
        UITestLaunch.app(["-fakeHub", "default", "-fakeTabPins", "empty", "-servicesOpen", "school"] + extra).0
    }

    private func chatGPTButton(_ app: XCUIApplication) -> XCUIElement {
        app.buttons.matching(NSPredicate(format: "label CONTAINS 'Connect in ChatGPT'")).firstMatch
    }

    /// Opens the collapsed connect section and taps ChatGPT's button.
    private func tapChatGPT(_ app: XCUIApplication) {
        XCTAssertTrue(app.staticTexts["Connect to an assistant"].waitForExistence(timeout: 10))
        app.staticTexts["Connect to an assistant"].tap()
        let button = chatGPTButton(app)
        XCTAssertTrue(button.waitForExistence(timeout: 5), "the ChatGPT button shows")
        button.tap()
    }

    func testTheSheetShowsTheStepsAndTheAddressAndOpensNothing() throws {
        let app = launch()
        tapChatGPT(app)

        let step1 = app.staticTexts["chatgpt.step.1"]
        XCTAssertTrue(step1.waitForExistence(timeout: 10), "the sheet shows")
        XCTAssertTrue(app.navigationBars["Connect in ChatGPT"].exists, "its title")
        XCTAssertTrue(app.staticTexts["ChatGPT adds connectors only on its website, not in its app."].exists, "the lead")
        XCTAssertEqual(step1.label, "On a computer, open chatgpt.com in a browser and sign in.")
        XCTAssertTrue(app.staticTexts["chatgpt.step.2"].label.hasPrefix("Open Plugins, press “+” and choose “Add custom MCP server”."))
        XCTAssertEqual(app.staticTexts["chatgpt.step.3"].label,
                       "When ChatGPT opens your hub's page, sign in with your passkey and approve.")
        let box = app.staticTexts["chatgpt.sheet.address"]
        XCTAssertTrue(box.exists)
        XCTAssertEqual(box.label, "Connection address")
        XCTAssertEqual(box.value as? String, address, "the address, as it is")
        XCTAssertTrue(app.buttons["chatgpt.sheet.share"].exists, "Share")
        XCTAssertEqual(app.links.count, 0, "chatgpt.com is plain text: the sheet has no links")
        XCTAssertEqual(app.state, .runningForeground, "nothing opened")

        // Copy confirms in place.
        let copy = app.buttons["chatgpt.sheet.copy"]
        XCTAssertEqual(copy.label, "Copy")
        XCTAssertTrue(UITestLaunch.tapAndSeeCopied(copy), "a tap shows Copied")

        // Done closes it, and the page behind is still the service's.
        app.buttons["chatgpt.sheet.done"].tap()
        XCTAssertTrue(step1.waitForNonExistence(timeout: 5), "the sheet closed")
        XCTAssertEqual(app.state, .runningForeground)
        XCTAssertTrue(chatGPTButton(app).waitForExistence(timeout: 5), "back on the connect section")
    }

    func testTheCloseButtonClosesTheSheetToo() throws {
        let app = launch()
        tapChatGPT(app)
        XCTAssertTrue(app.staticTexts["chatgpt.step.1"].waitForExistence(timeout: 10))
        app.buttons["chatgpt.sheet.close"].tap()
        XCTAssertTrue(app.staticTexts["chatgpt.step.1"].waitForNonExistence(timeout: 5))
    }

    func testTheBrowserKeyStepComesFirstThenTheSheet() throws {
        let app = launch(["-fakeAppKeyOnly", "YES"])
        tapChatGPT(app)

        XCTAssertTrue(app.staticTexts["A key for the browser"].waitForExistence(timeout: 10), "the key step first")
        XCTAssertFalse(app.staticTexts["chatgpt.step.1"].exists, "not the ChatGPT sheet yet")
        try UITestLaunch.tapButton(app, "Add a key for the browser")

        // The fake system sheet saves a passkey and ends: the key step leaves and ChatGPT's sheet shows.
        XCTAssertTrue(app.staticTexts["chatgpt.step.1"].waitForExistence(timeout: 15), "then ChatGPT's sheet")
        XCTAssertFalse(app.staticTexts["A key for the browser"].exists)
    }
}
