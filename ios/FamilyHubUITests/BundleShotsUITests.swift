import XCTest

/// The screenshots of the “All in one” row and page for the owner's mock-ups (reports/I-shots), in Russian, on the demo. Screenshots only:
/// it runs when the runner has `FH_SHOTS_DIR` (with `FH_SHOTS_APPEARANCE` light|dark) and is skipped otherwise. Each file
/// is `<name>-<appearance>.png`, named like the mock-up it answers.
@MainActor
final class BundleShotsUITests: XCTestCase {
    private var env: [String: String] { ProcessInfo.processInfo.environment }
    private var dir: String { env["FH_SHOTS_DIR"] ?? "" }
    private var appearance: String { env["FH_SHOTS_APPEARANCE"] ?? "light" }

    override func setUp() async throws {
        continueAfterFailure = false
        guard !dir.isEmpty else { throw XCTSkip("screenshots only") }
    }

    private func demo(_ bundle: String, _ extra: [String] = []) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-demo", "YES", "-demoTab", "services", "-demoBadge", "hidden", "-fakeBundle", bundle]
            + extra + ["-appearance", appearance, "-AppleLanguages", "(ru)", "-AppleLocale", "ru_RU"]
        app.launch()
        return app
    }

    private func shoot(_ app: XCUIApplication, _ name: String, pause: TimeInterval = 1.2) {
        UITestLaunch.pause(pause)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: dir).appending(path: "\(name)-\(appearance).png"))
    }

    private func toBottom(_ app: XCUIApplication) {
        for _ in 0..<8 { app.swipeUp(velocity: .fast) }
        UITestLaunch.pause(0.8)
    }

    private func el(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    private func waitForPage(_ app: XCUIApplication) {
        XCTAssertTrue(app.switches["bundle.tick.bank"].waitForExistence(timeout: 40), "the bundle's page")
    }

    func test01TheList() throws {
        let app = demo("nodups")
        XCTAssertTrue(app.tabBars.firstMatch.waitForExistence(timeout: 40))
        UITestLaunch.pause(3)
        shoot(app, "01a-list-top★", pause: 2)
        toBottom(app)
        XCTAssertTrue(el(app, "bundle.row").waitForExistence(timeout: 10), "the bundle's row")
        shoot(app, "01-list-collapsed-separate★")
    }

    func test02Page() throws {
        let app = demo("nodups,new", ["-servicesBundle", "page"])
        waitForPage(app)
        shoot(app, "02a-page-header★", pause: 2)
        toBottom(app)
        shoot(app, "02b-page-ticks★")
    }

    func test03ConnectAndCopied() throws {
        let app = demo("nodups", ["-servicesBundle", "connect"])
        waitForPage(app)
        toBottom(app)
        shoot(app, "02c-page-connect★")
        let copy = app.buttons["copy.address"]
        XCTAssertTrue(copy.waitForExistence(timeout: 5))
        copy.tap()
        shoot(app, "02d-address-copied★", pause: 0.7)
    }

    func test04NothingTicked() throws {
        let app = demo("nodups,none", ["-servicesBundle", "connect"])
        waitForPage(app)
        shoot(app, "03a-nothing-ticked-top★", pause: 2)
        toBottom(app)
        shoot(app, "03-nothing-ticked★")
    }

    func test05Connected() throws {
        let app = demo("nodups,connected", ["-servicesBundle", "connect"])
        waitForPage(app)
        toBottom(app)
        shoot(app, "04-connected★", pause: 2)
    }

    func test06ConnectedFolded() throws {
        let app = demo("nodups,connected", ["-servicesBundle", "page"])
        waitForPage(app)
        toBottom(app)
        XCTAssertTrue(el(app, "bundle.connect").waitForExistence(timeout: 10), "the folded connect row")
        shoot(app, "04a-connected-folded★")
    }

    func test07Duplicates() throws {
        let app = demo("dups", ["-servicesBundle", "page"])
        waitForPage(app)
        XCTAssertTrue(app.textViews.firstMatch.waitForExistence(timeout: 10))
        shoot(app, "05-duplicates★", pause: 2)
    }

    func test08PendingThenConfirmed() throws {
        let app = demo("nodups,new,slow", ["-servicesBundle", "page"])
        waitForPage(app)
        toBottom(app)
        let weather = app.switches["bundle.tick.weather"]
        XCTAssertTrue(weather.waitForExistence(timeout: 10))
        weather.switches.firstMatch.tap()
        shoot(app, "06-faceid-step-up★", pause: 1)
    }

    func test09Confirmed() throws {
        let app = demo("nodups,new", ["-servicesBundle", "page"])
        waitForPage(app)
        toBottom(app)
        let weather = app.switches["bundle.tick.weather"]
        XCTAssertTrue(weather.waitForExistence(timeout: 10))
        weather.switches.firstMatch.tap()
        let on = NSPredicate(format: "value == '1'")
        expectation(for: on, evaluatedWith: app.switches["bundle.tick.weather"])
        waitForExpectations(timeout: 10)
        shoot(app, "06b-faceid-step-up-confirmed★")
    }

    func test10Sheet() throws {
        let app = demo("nodups", ["-servicesBundle", "sheet"])
        XCTAssertTrue(app.staticTexts["chatgpt.step.2"].waitForExistence(timeout: 40))
        shoot(app, "07-chatgpt-sheet★", pause: 1.5)
    }

    // Long-address shots (the module's service page and its ChatGPT sheet, and the bundle's): a production-length address.
    private func long(_ extra: [String]) -> XCUIApplication {
        demo("nodups", ["-demoOrigin", "https://family-hub.example-household-network.net"] + extra)
    }

    func test11LongAddressConnect() throws {
        let app = long(["-servicesConnect", "kindergarten"])
        XCTAssertTrue(app.buttons["copy.address"].waitForExistence(timeout: 40))
        for _ in 0..<2 { app.swipeUp(velocity: .fast) }
        shoot(app, "00b-long-address-connect★", pause: 1.5)
    }

    func test12LongAddressSheet() throws {
        let app = long(["-servicesOpen", "kindergarten", "-servicesSheet", "chatgpt"])
        XCTAssertTrue(app.staticTexts["chatgpt.step.2"].waitForExistence(timeout: 40))
        shoot(app, "00c-long-address-chatgpt-sheet★", pause: 1.5)
    }

    func test13LongAddressBundle() throws {
        let app = long(["-servicesBundle", "connect"])
        waitForPage(app)
        toBottom(app)
        shoot(app, "00d-long-address-bundle-connect★", pause: 1.5)
    }
}
