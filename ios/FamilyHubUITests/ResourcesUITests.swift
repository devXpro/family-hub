import Foundation
import XCTest

/// «Ресурсы» on the fake hub (`-fakeResources`): the Admin row opens the page, the N1a sub-tabs switch its sections,
/// «Освободить место» asks, runs the job and shows what it freed, and the resource alerts show on «Оповещения».
@MainActor
final class ResourcesUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    private func launch(_ extra: [String]) -> XCUIApplication {
        UITestLaunch.app(["-fakeHub", "default", "-appearance", "dark"] + extra).0
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    /// Any element whose label contains these words (a row reads its parts as one element).
    private func text(_ app: XCUIApplication, _ words: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words)).firstMatch
    }

    private func scrollTo(_ element: XCUIElement, in app: XCUIApplication, swipes: Int = 8) -> Bool {
        for _ in 0..<swipes {
            if element.waitForExistence(timeout: 2), element.isHittable { return true }
            app.swipeUp()
        }
        return element.exists && element.isHittable
    }

    /// The row in «Система» says the hub's numbers and opens the page on «Обзор»; the sub-tabs reach every section.
    func testTheRowOpensThePageAndTheSubTabsSwitchSections() {
        let app = launch(["-fakeResources", "production", "-screen", "admin"])
        let row = element(app, "admin.resources")
        XCTAssertTrue(scrollTo(row, in: app), "the «Ресурсы» row shows in «Система»")
        XCTAssertTrue(row.label.contains("Resources") && row.label.contains("%"), row.label)
        row.tap()
        XCTAssertTrue(element(app, "res.hub.whole").waitForExistence(timeout: 10), "«Обзор» with the whole hub")
        XCTAssertTrue(text(app, "Server").exists)

        app.buttons["res.tab.modules"].tap()
        let module = element(app, "res.module.school")
        XCTAssertTrue(module.waitForExistence(timeout: 10), "the modules by memory")
        module.tap()
        XCTAssertTrue(text(app, "fh-mod-school.w-7f3a").waitForExistence(timeout: 5), "its containers open in place")
        XCTAssertTrue(text(app, "Session · Alice").exists, "a session is named by its person")

        app.buttons["res.tab.families"].tap()
        XCTAssertTrue(element(app, "res.notReporting").waitForExistence(timeout: 10), "«не сообщают: …» names a module")

        app.buttons["res.tab.disk"].tap()
        XCTAssertTrue(app.buttons["res.reclaim"].waitForExistence(timeout: 10), "«Освободить место»")
    }

    /// «Освободить место» → the sheet with what goes → «Освободить» (the step-up is fresh) → the job → «Место
    /// освобождено» → «Готово» → the card says what was freed.
    func testFreeingUpSpaceRunsTheJobAndShowsWhatItFreed() {
        let app = launch(["-fakeResources", "production", "-screen", "admin", "-adminScreen", "resources:disk"])
        let reclaim = app.buttons["res.reclaim"]
        XCTAssertTrue(reclaim.waitForExistence(timeout: 10))
        reclaim.tap()
        XCTAssertTrue(text(app, "Leftover images from builds").waitForExistence(timeout: 5), "what goes, with sizes")
        XCTAssertTrue(text(app, "Total").exists)
        let go = app.buttons["res.clean.go"]
        XCTAssertTrue(go.exists)
        go.tap()
        XCTAssertTrue(text(app, "Space freed").waitForExistence(timeout: 20), "the job ended well")
        app.buttons["res.clean.done"].tap()
        XCTAssertTrue(element(app, "res.cleaned").waitForExistence(timeout: 10), "«Освобождено …» replaces the button")
        XCTAssertFalse(app.buttons["res.reclaim"].exists)
    }

    /// A session at 94 % and the disk at 8 %: both alerts on «Оповещения», the red dot with the count on the row, and
    /// a memory alert opens «Модули».
    func testResourceAlertsShowOnTheAlertsPageAndTheRow() {
        let app = launch(["-fakeResources", "alerts", "-screen", "admin"])
        let row = element(app, "admin.resources")
        XCTAssertTrue(scrollTo(row, in: app))
        XCTAssertTrue(row.label.contains("2"), "the count of resource alerts: \(row.label)")
        let alerts = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Alerts'")).firstMatch
        XCTAssertTrue(alerts.exists)
        alerts.tap()
        let memory = element(app, "alerts.resource.memory")
        XCTAssertTrue(memory.waitForExistence(timeout: 10))
        XCTAssertTrue(memory.label.contains("94"), memory.label)
        XCTAssertTrue(element(app, "alerts.resource.disk").exists)
        memory.tap()
        XCTAssertTrue(element(app, "res.module.school").waitForExistence(timeout: 10), "«Модули» with the module")
    }

    /// The deployer is down: the page says so in its own words.
    func testADownDeployerIsSaidInWords() {
        let app = launch(["-fakeResources", "unavailable", "-screen", "admin", "-adminScreen", "resources"])
        XCTAssertTrue(text(app, "The deployer isn't answering").waitForExistence(timeout: 10))
    }
}
