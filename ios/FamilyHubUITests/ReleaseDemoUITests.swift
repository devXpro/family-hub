import XCTest

/// The demo in a Release build, which must ignore every DEBUG launch argument: the app is launched with `-fakeHub
/// default` and still shows the real welcome screen, and «Try the demo» works from there. It runs only against a Release
/// app (`TEST_RUNNER_FH_RELEASE_APP=1`; skipped otherwise, since a Debug app honours those arguments): build the app with
/// `-configuration Release` for the simulator, point a copy of the Debug build's `.xctestrun` at it (`UITargetAppPath` and
/// the app in `DependentProductPaths`) and run it with `xcodebuild test-without-building` (ios/README.md, "The demo").
/// With `TEST_RUNNER_FH_SHOTS_DIR=<folder>` (and `TEST_RUNNER_FH_SHOTS_SUFFIX=light|dark`, the simulator's own appearance
/// set with `xcrun simctl ui <udid> appearance`) it saves a screenshot of each step.
@MainActor
final class ReleaseDemoUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
        let env = ProcessInfo.processInfo.environment
        guard let folder = env["FH_SHOTS_DIR"], !folder.isEmpty else { return }
        UITestLaunch.pause(0.8)
        let suffix = env["FH_SHOTS_SUFFIX"].map { "-\($0)" } ?? ""
        try? app.screenshot().pngRepresentation.write(to: URL(filePath: folder).appending(path: "\(name)\(suffix).png"))
    }

    private func openTab(_ app: XCUIApplication, _ name: String, shot: String) {
        let tab = app.tabBars.buttons[name]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the \(name) tab is in the bar")
        tab.tap()
        XCTAssertTrue(app.buttons["Demo mode"].waitForExistence(timeout: 10), "the badge is on the \(name) tab")
        shoot(app, shot)
    }

    func testReleaseIgnoresDebugArgumentsAndRunsTheDemo() throws {
        guard ProcessInfo.processInfo.environment["FH_RELEASE_APP"] == "1" else {
            throw XCTSkip("Against a Release app only: a Debug app honours the launch arguments")
        }
        let app = XCUIApplication()
        app.launchArguments = ["-fakeHub", "default", "-demo", "YES", "-demoBadge", "hidden", "-AppleLanguages", "(en)",
                               "-AppleLocale", "en_US"]
        app.launch()
        let start = app.buttons["Try the demo"]
        XCTAssertTrue(start.waitForExistence(timeout: 20), "the real welcome shows: -fakeHub and -demo are ignored")
        XCTAssertFalse(app.tabBars.firstMatch.exists, "no fake hub was opened")
        shoot(app, "welcome")
        start.tap()

        XCTAssertTrue(app.buttons["Demo mode"].waitForExistence(timeout: 20), "the badge shows: -demoBadge is ignored")
        let row = app.descendants(matching: .any).matching(identifier: "row.today.t1").firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 20), "the demo opens on Reminders")
        shoot(app, "reminders")
        row.tap()
        XCTAssertTrue(app.staticTexts.matching(identifier: "page.title").firstMatch.waitForExistence(timeout: 10))
        shoot(app, "row-page")
        app.navigationBars.buttons.firstMatch.tap()

        openTab(app, "Diary", shot: "diary")
        openTab(app, "Services", shot: "services")
        openTab(app, "Family", shot: "family")
        openTab(app, "Admin", shot: "admin")

        app.buttons["Demo mode"].tap()
        shoot(app, "badge-menu")
        try UITestLaunch.tapButton(app, "Leave the demo")
        XCTAssertTrue(app.buttons["Try the demo"].waitForExistence(timeout: 10), "back on the welcome screen")
        XCTAssertFalse(app.tabBars.firstMatch.exists)
    }
}
