import Foundation
import XCTest

/// The tunnel card on the fake hub (`-fakeTunnel`, TunnelDebug.swift): the family's row and page, a module's own
/// home network with Face ID, the question before a kill-switch change ends sessions, a scanned profile refused and
/// taken, the server without tunnels, and the superadmin's hub tunnel.
@MainActor
final class TunnelUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    private func launch(_ extra: [String]) -> XCUIApplication {
        UITestLaunch.app(["-fakeHub", "default", "-appearance", "light"] + extra).0
    }

    /// Any element with this identifier.
    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    /// A text that contains these words.
    private func text(_ app: XCUIApplication, containing words: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words)).firstMatch
    }

    /// Waits until the element's value is this.
    private func waitForValue(_ element: XCUIElement, _ value: String, timeout: TimeInterval = 10) -> Bool {
        let done = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", value), object: element)
        return XCTWaiter().wait(for: [done], timeout: timeout) == .completed
    }

    /// Scrolls until the element shows.
    private func scrollTo(_ element: XCUIElement, in app: XCUIApplication, swipes: Int = 6) -> Bool {
        for _ in 0..<swipes {
            if element.waitForExistence(timeout: 2), element.isHittable { return true }
            app.swipeUp()
        }
        return element.exists
    }

    /// T15 → T04: «Интернет семьи» on Семья says the state and opens the card: the status, the module with its two
    /// sessions, the kill switch alone under «Для всех сервисов» (no general home network).
    func testTheFamilyRowOpensTheWorkingCard() {
        let app = launch(["-fakeTunnel", "up", "-screen", "family"])
        let entry = element(app, "tunnel.entry.family")
        XCTAssertTrue(scrollTo(entry, in: app), "the row shows on Семья")
        XCTAssertTrue(entry.label.contains("Working"), entry.label)
        entry.tap()
        XCTAssertTrue(app.buttons["tunnel.check"].waitForExistence(timeout: 10), "the status row's «Проверить»")
        XCTAssertTrue(app.staticTexts["Working"].exists)
        XCTAssertTrue(text(app, containing: "Alice").exists && text(app, containing: "Bob").exists, "the sessions")
        XCTAssertTrue(app.switches["tunnel.module.browser"].exists)
        XCTAssertTrue(scrollTo(app.switches["tunnel.killswitch"], in: app))
        XCTAssertFalse(app.staticTexts["Home network"].exists, "no general home network")
    }

    /// T09, T10: a module's «Домашняя сеть» opens after Face ID and shows in its row's summary; closing it asks
    /// nothing.
    func testAModulesHomeNetworkOpensWithFaceIDAndShowsInItsRow() {
        let app = launch(["-fakeTunnel", "up", "-screen", "family", "-familyScreen", "internet", "-fakeStepUp", "ask"])
        let more = app.buttons["tunnel.more.browser"]
        XCTAssertTrue(more.waitForExistence(timeout: 10))
        XCTAssertFalse(text(app, containing: "home network").exists)
        more.tap()
        let lan = app.switches["tunnel.override.lan"]
        XCTAssertTrue(lan.waitForExistence(timeout: 5))
        XCTAssertEqual(lan.value as? String, "0", "closed by default")
        lan.tap()
        XCTAssertTrue(waitForValue(lan, "1"), "open after the step-up")
        app.buttons["tunnel.sheet.done"].tap()
        XCTAssertTrue(text(app, containing: "home network").waitForExistence(timeout: 5), "the row's summary says it")
        XCTAssertTrue(text(app, containing: "Alice").exists, "the home network ended no session")

        more.tap()
        XCTAssertTrue(lan.waitForExistence(timeout: 5))
        lan.tap()
        XCTAssertTrue(waitForValue(lan, "0"), "closed at once")
    }

    /// T17: «Напрямую» in the module's sheet while two sessions run asks «Закончить 2 сессии?» first.
    func testAKillSwitchChangeWithSessionsAsksFirst() throws {
        let app = launch(["-fakeTunnel", "up", "-screen", "family", "-familyScreen", "internet",
                          "-tunnelSheet", "confirm:browser"])
        XCTAssertTrue(app.staticTexts["End 2 sessions?"].waitForExistence(timeout: 10), "the question")
        XCTAssertTrue(text(app, containing: "start again with the new address").exists)
        try UITestLaunch.tapButton(app, "End")
        let direct = app.buttons["tunnel.override.direct"]
        let selected = XCTNSPredicateExpectation(predicate: NSPredicate(format: "isSelected == true"), object: direct)
        XCTAssertEqual(XCTWaiter().wait(for: [selected], timeout: 10), .completed, "«Напрямую» is the row's own now")
    }

    /// Unticking a module whose sessions run asks «Закончить 2 сессии?» first; «Отмена» keeps it on.
    func testUntickingAModuleWithSessionsAsksFirst() throws {
        let app = launch(["-fakeTunnel", "up", "-screen", "family", "-familyScreen", "internet"])
        let tick = app.switches["tunnel.module.browser"]
        XCTAssertTrue(tick.waitForExistence(timeout: 10))
        XCTAssertEqual(tick.value as? String, "1")
        tick.tap()
        XCTAssertTrue(app.staticTexts["End 2 sessions?"].waitForExistence(timeout: 5), "the question")
        try UITestLaunch.tapButton(app, UITestLaunch.cancel)
        XCTAssertEqual(tick.value as? String, "1", "cancelled: still on")
        XCTAssertTrue(text(app, containing: "Alice").exists)
        tick.tap()
        try UITestLaunch.tapButton(app, "End")
        XCTAssertTrue(waitForValue(tick, "0"), "off after «Закончить»")
    }

    /// T16, T02: a scanned profile the hub refuses lists its problems by line; the action under them is «Загрузить
    /// другой профиль».
    func testARefusedScanListsItsProblems() {
        let app = launch(["-fakeTunnel", "empty", "-screen", "family", "-familyScreen", "internet", "-fakeScan", "bad"])
        scan(app)
        let problems = element(app, "tunnel.problems")
        XCTAssertTrue(problems.waitForExistence(timeout: 10), "the problem box")
        XCTAssertTrue(problems.label.contains("Line 3"), problems.label)
        XCTAssertTrue(problems.label.contains("Line 6"), problems.label)
        XCTAssertTrue(app.buttons["tunnel.upload"].label.contains("Upload another profile"), app.buttons["tunnel.upload"].label)
    }

    /// T16 → T03 → T04: a scanned profile is taken, connects, and the card comes up with the router's name.
    func testAScannedProfileConnectsAndComesUp() {
        let app = launch(["-fakeTunnel", "empty", "-screen", "family", "-familyScreen", "internet", "-fakeScan", "good",
                          "-fakeStepUp", "ask"])
        scan(app)
        XCTAssertTrue(app.staticTexts["Working"].waitForExistence(timeout: 20), "it comes up")
        XCTAssertTrue(text(app, containing: "vpn.example.net").exists, "the profile row names the router")
        XCTAssertFalse(element(app, "tunnel.problems").exists)
    }

    /// «Загрузить профиль» → «Сканировать код» → a tap on the stand-in viewfinder.
    private func scan(_ app: XCUIApplication) {
        let upload = app.buttons["tunnel.upload"]
        XCTAssertTrue(upload.waitForExistence(timeout: 10))
        upload.tap()
        let choice = app.buttons["Scan code"]
        XCTAssertTrue(choice.waitForExistence(timeout: 5), "the menu offers the camera")
        XCTAssertTrue(app.buttons["Choose a file"].exists, "and a file")
        choice.tap()
        let viewfinder = element(app, "scan.viewfinder")
        XCTAssertTrue(viewfinder.waitForExistence(timeout: 5))
        viewfinder.tap()
    }

    /// T08: a server without tunnels says so in one card and offers nothing else.
    func testAServerWithoutTunnelsSaysSo() {
        let app = launch(["-fakeTunnel", "unavailable", "-screen", "family", "-familyScreen", "internet"])
        XCTAssertTrue(text(app, containing: "Tunnels aren").waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["tunnel.upload"].exists)
        XCTAssertFalse(app.buttons["tunnel.check"].exists)
    }

    /// T13: the hub tunnel: the warning footnote, the module rows (Сейф off with its own home network), the deployer's
    /// words of a route error, and the families' broken tunnels.
    func testTheHubTunnelShowsItsWarningsModulesAndBrokenFamilies() {
        let app = launch(["-fakeTunnel", "hub", "-screen", "admin", "-adminScreen", "tunnel"])
        let footnote = element(app, "tunnel.footnote")
        XCTAssertTrue(footnote.waitForExistence(timeout: 10))
        XCTAssertTrue(footnote.label.contains("1 module not connected"), footnote.label)
        XCTAssertTrue(footnote.label.contains("1 family tunnel with an error"), footnote.label)
        XCTAssertTrue(text(app, containing: "route_refused").exists, "the deployer's words under the route")
        let vault = app.switches["tunnel.module.vault"]
        XCTAssertTrue(scrollTo(vault, in: app))
        XCTAssertEqual(vault.value as? String, "0")
        XCTAssertTrue(text(app, containing: "home network").exists, "Сейф keeps its own home network while off")
        XCTAssertTrue(scrollTo(app.buttons["tunnel.broken.acc_7q2mxk"], in: app), "the broken family tunnel")
    }

    /// The rows are named by their tab titles in the app's language («School diary», not the manifest's «School»), and
    /// ticking on an off module whose workers would move asks first: «Напоминания» has two direct sessions.
    func testTheHubNamesModulesByTitleAndATickOnAsksFirst() throws {
        let app = launch(["-fakeTunnel", "hub", "-screen", "admin", "-adminScreen", "tunnel"])
        // The name is the row's button and its switch's label.
        let school = app.switches["tunnel.module.school"]
        XCTAssertTrue(school.waitForExistence(timeout: 10))
        XCTAssertEqual(school.label, "School diary", "the tab title, never the manifest's «School»")
        XCTAssertTrue(app.buttons["School diary"].exists, "the row's name")
        let tick = app.switches["tunnel.module.reminders"]
        XCTAssertTrue(scrollTo(tick, in: app))
        XCTAssertEqual(tick.value as? String, "0")
        tick.tap()
        XCTAssertTrue(app.staticTexts["End 2 sessions?"].waitForExistence(timeout: 5), "the question names the count")
        try UITestLaunch.tapButton(app, UITestLaunch.cancel)
        XCTAssertEqual(tick.value as? String, "0", "cancelled: still off")
        let notes = app.switches["tunnel.module.notes"]
        XCTAssertTrue(scrollTo(notes, in: app))
        notes.tap()
        XCTAssertTrue(waitForValue(notes, "1"), "no sessions: no question")
        XCTAssertFalse(app.staticTexts["End 2 sessions?"].exists)
    }
}
