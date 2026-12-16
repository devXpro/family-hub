import HubKit
import XCTest

/// The owner's final screenshots of the polished tabs, pages and forms (hub UX polish), in Russian, on the demo: its
/// reminders and its passwords module (a vault's tab, forms and pairing). Screenshots only: it runs when the runner has
/// `FH_SHOTS_DIR` (with `FH_SHOTS_APPEARANCE` dark|light and `FH_SHOTS_SIZE` default|ax3) and is skipped otherwise.
///
/// The edit sheet after the sealed prefill's Face ID is not taken here: an XCTest screenshot leaves a secure field
/// blank, so it is taken with `xcrun simctl io screenshot` (see ios/README.md, "Screenshots").
@MainActor
final class FinalShotsUITests: XCTestCase {
    private var env: [String: String] { ProcessInfo.processInfo.environment }
    private var dir: String { env["FH_SHOTS_DIR"] ?? "" }
    private var appearance: String { env["FH_SHOTS_APPEARANCE"] ?? "dark" }
    private var size: String { env["FH_SHOTS_SIZE"] ?? "default" }
    private var prefix: String {
        if size == "ax3" { return "ax3-" }
        return appearance == "light" ? "light-" : ""
    }
    private var full: Bool { size == "default" && appearance == "dark" }

    override func setUp() async throws {
        continueAfterFailure = false
        guard !dir.isEmpty else { throw XCTSkip("screenshots only") }
    }

    /// The demo in Russian, on `tab` (the passwords module pinned to the bar), with the badge hidden.
    private func demo(_ extra: [String] = [], tab: String = "passwords") -> XCUIApplication {
        let app = XCUIApplication()
        var args = ["-demo", "YES", "-demoTab", tab, "-demoPin", "passwords", "-demoBadge", "hidden"] + extra
            + ["-appearance", appearance, "-AppleLanguages", "(ru)", "-AppleLocale", "ru_RU"]
        if size == "ax3" { args += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXL"] }
        app.launchArguments = args
        app.launch()
        return app
    }

    private func el(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    private func shoot(_ app: XCUIApplication, _ name: String, pause: TimeInterval = 1.5) {
        UITestLaunch.pause(pause)
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: dir).appending(path: "\(prefix)\(name).png"))
    }

    func test01Reminders() throws {
        let app = demo(tab: "reminders")
        XCTAssertTrue(el(app, "row.today.t1").waitForExistence(timeout: 30))
        shoot(app, "01-reminders", pause: 2.5)
    }

    func test02VaultTopAnd03Activity() throws {
        guard size == "default" else { throw XCTSkip("default size only") }
        let app = demo()
        XCTAssertTrue(el(app, "row.logins.l1").waitForExistence(timeout: 30))
        shoot(app, "02-vault-top", pause: 2.5)
        guard full else { return }
        let showAll = app.buttons["showAll.activity"]
        for _ in 0..<6 where !(showAll.exists && showAll.isHittable) { app.swipeUp(velocity: .slow) }
        app.swipeUp(velocity: .slow)
        shoot(app, "03-vault-activity")
    }

    func test04LoginPage() throws {
        guard full else { throw XCTSkip("dark default only") }
        let app = demo(["-fakeTabPage", "passwords:logins:l1"])
        XCTAssertTrue(app.staticTexts.matching(identifier: "page.title").firstMatch.waitForExistence(timeout: 30))
        XCTAssertTrue(el(app, "page.edit").waitForExistence(timeout: 10), "«Изменить» at the top right")
        shoot(app, "04-login-page", pause: 2.5)
    }

    func test05AddLogin() throws {
        guard full else { throw XCTSkip("dark default only") }
        let app = demo(["-fakeConfirmKeys", "YES", "-fakeTabForm", "passwords:add"])
        let site = app.textFields["field.site"]
        XCTAssertTrue(site.waitForExistence(timeout: 40))
        UITestLaunch.pause(1)
        if !app.keyboards.firstMatch.exists { site.tap() }
        _ = app.keyboards.firstMatch.waitForExistence(timeout: 5)
        shoot(app, "05-add-login")
    }

    func test06Pairing() throws {
        guard full else { throw XCTSkip("dark default only") }
        let app = demo(["-fakePairing", "YES", "-fakeScan", FakeHub.pairingCode, "-fakeNoAutoFaceID", "YES",
                        "-fakeTabConfirm", "passwords:connections:pair:pair"])
        let viewfinder = el(app, "scan.viewfinder")
        XCTAssertTrue(viewfinder.waitForExistence(timeout: 40))
        shoot(app, "06a-pair-scan")
        el(app, "scan.manual").tap()
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.typeText(String(FakeHub.pairingCode.prefix(12)).lowercased())
        shoot(app, "06a2-pair-code")
        el(app, "scan.camera").tap()
        XCTAssertTrue(viewfinder.waitForExistence(timeout: 5))
        viewfinder.tap()
        let approve = app.buttons["confirm.approve"]
        XCTAssertTrue(approve.waitForExistence(timeout: 15))
        shoot(app, "06b-pair-confirm")
        approve.tap()
        // At once: the sheet keeps its height in the done state and closes by itself after 1.5 s.
        XCTAssertTrue(el(app, "confirm.connected").waitForExistence(timeout: 10))
        shoot(app, "06c-pair-done", pause: 0)
    }

    func test07ComputerPage() throws {
        guard full else { throw XCTSkip("dark default only") }
        let app = demo(["-fakeTabPage", "passwords:connections:c1"])
        XCTAssertTrue(app.staticTexts.matching(identifier: "page.title").firstMatch.waitForExistence(timeout: 30))
        shoot(app, "07-computer-page", pause: 2.5)
    }

    func test08AllLogins() throws {
        guard full else { throw XCTSkip("dark default only") }
        let app = demo(["-fakeTabSection", "passwords:logins"])
        XCTAssertTrue(el(app, "sectionPage.logins").waitForExistence(timeout: 30))
        shoot(app, "08-all-logins", pause: 3)
    }

    /// What the public demo says for a form it does not have (the vault's «+» without device keys).
    func test09DemoRefusal() throws {
        guard full else { throw XCTSkip("dark default only") }
        let app = demo(["-fakeTabForm", "passwords:add"])
        XCTAssertTrue(el(app, "demo.refusal.ok").waitForExistence(timeout: 40))
        shoot(app, "09-demo-refusal", pause: 2)
    }
}
