import XCTest

/// «Screen = one frame»: a row's page appears whole. The app runs with `-flickerProbe <file>`, which records what each
/// screen committed (`FlickerProbe`: phases, how a tap opened the page, a toolbar item that came after the content, how
/// long each placeholder stayed) in that file; each test prints a `FLICKER` line into the xcodebuild log and fails on
/// a page drawn piece by piece. On FakeHub's people-and-pages sample (`-fakePeople YES`), from the module's tab and
/// from Services.
@MainActor
final class FlickerUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// The probe's file for this launch.
    private var probeFile = FileManager.default.temporaryDirectory.appending(path: "flicker-\(UUID().uuidString).log")

    /// The app, with its probe writing to `probeFile`.
    private func launch(_ arguments: [String]) -> (XCUIApplication, URL) {
        UITestLaunch.app(arguments + ["-flickerProbe", probeFile.path])
    }

    /// The probe's lines so far (`t=<ms> <event>`).
    private func probe(_ app: XCUIApplication) -> [String] {
        let text = (try? String(contentsOf: probeFile, encoding: .utf8)) ?? ""
        return text.split(separator: "\n").map(String.init)
    }

    /// The row page's phases in these lines.
    private func phases(_ lines: [String]) -> [String] {
        lines.filter { $0.contains(" phase rowPage ") }.compactMap { $0.split(separator: " ").last.map(String.init) }
    }

    /// The time of a line, in ms since the app's start.
    private func time(_ line: String) -> Int? {
        line.split(separator: " ").first.flatMap { Int($0.dropFirst(2)) }
    }

    /// The lines recorded after the first `before` ones.
    private func since(_ before: Int, _ app: XCUIApplication) -> [String] { Array(probe(app).dropFirst(before)) }

    private func log(_ screen: String, latency: Double, _ lines: [String]) {
        let phases = lines.filter { $0.contains(" phase \(screen) ") }.compactMap { $0.split(separator: " ").last }
        let late = lines.filter { $0.contains(" toolbarLate ") }.count
        let held = lines.compactMap { line -> Int? in
            guard let range = line.range(of: "placeholder hide ms=") else { return nil }
            return Int(line[range.upperBound...])
        }
        print("FLICKER \(screen) latency=\(latency) phases=\(phases.joined(separator: ",")) commits=\(phases.count + 1) "
              + "toolbarLate=\(late) placeholderMs=\(held.map(String.init).joined(separator: ","))")
    }

    /// Every placeholder that showed stayed at least 300 ms.
    private func assertNoFlash(_ lines: [String], file: StaticString = #filePath, line: UInt = #line) {
        for l in lines {
            guard let range = l.range(of: "placeholder hide ms="), let ms = Int(l[range.upperBound...]) else { continue }
            XCTAssertGreaterThanOrEqual(ms, 295, "a placeholder flashed: \(l)", file: file, line: line)
        }
    }

    private func openDiary(_ app: XCUIApplication) {
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the Diary tab is in the bar")
        tab.tap()
    }

    /// Taps the row and waits for the page's title; the lines recorded on the way.
    private func openPage(_ app: XCUIApplication) -> [String] {
        let row = element(app, "row.today.t1")
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        // The rows on screen are read ahead in one batch: let it land.
        UITestLaunch.pause(1.5)
        let before = probe(app).count
        row.tap()
        let title = app.staticTexts.matching(identifier: "page.title").firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 10), "the page opens")
        // A cold page has its row's title over still bars, and «Edit» with the rest.
        XCTAssertTrue(app.buttons["page.edit"].waitForExistence(timeout: 5), "«Edit» is there")
        XCTAssertTrue(app.buttons["page.edit"].isEnabled, "and works")
        // The probe's last lines (the skeleton's end) may land a moment after the title.
        UITestLaunch.pause(0.5)
        return since(before, app)
    }

    func testAPageReadAheadOpensInOneFrameFromTheTab() throws {
        let (app, _) = launch(["-fakeHub", "default", "-fakePeople", "YES",
                                         "-fakeLatency", "0.05"])
        openDiary(app)
        let lines = openPage(app)
        log("rowPage", latency: 0.05, lines)
        XCTAssertEqual(phases(lines), ["ready"], "a page in memory opens ready, in one commit: \(lines)")
        XCTAssertFalse(lines.contains { $0.contains("toolbarLate") }, "«Edit» came with the content: \(lines)")
        XCTAssertFalse(app.descendants(matching: .any)["page.skeleton"].exists)
        assertNoFlash(probe(app))
    }

    func testAColdPageHoldsItsSkeletonAtLeast300ms() throws {
        // An older hub: nothing is read ahead, so the tap finds the page cold; each page read takes 0.6 s.
        let (app, _) = launch(["-fakeHub", "default", "-fakePeople", "YES",
                                         "-fakeFrames", "off", "-fakePageLatency", "0.6"])
        openDiary(app)
        let lines = openPage(app)
        log("rowPage", latency: 0.6, lines)
        XCTAssertTrue(lines.contains { $0.hasSuffix("open rowPage cold") }, "the tap found no page in memory: \(lines)")
        let skeleton = lines.first { $0.contains("phase rowPage skeleton") }
        let ready = lines.first { $0.contains("phase rowPage ready") }
        XCTAssertNotNil(skeleton, "a cold page shows its skeleton: \(lines)")
        XCTAssertNotNil(ready, "then the page: \(lines)")
        if let skeleton, let ready, let from = time(skeleton), let to = time(ready) {
            XCTAssertGreaterThanOrEqual(to - from, 295, "the skeleton stays at least 300 ms: \(lines)")
        }
        XCTAssertEqual(phases(lines), ["skeleton", "ready"],
                       "the push waited, so the page comes with its bars, then whole: nothing in between: \(lines)")
        assertNoFlash(probe(app))
    }

    /// The bars are hidden from VoiceOver, so something says in their place that the screen is loading (`Gate`, which draws
    /// the bars of every screen).
    func testVoiceOverHearsLoadingWhileBarsShow() throws {
        let (app, _) = launch(["-fakeHub", "default", "-fakePeople", "YES", "-fakeFrames", "off", "-fakePageLatency", "8"])
        openDiary(app)
        let row = element(app, "row.today.t1")
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        row.tap()
        let loading = app.descendants(matching: .any).matching(NSPredicate(format: "label == 'Loading'"))
        XCTAssertTrue(loading.firstMatch.waitForExistence(timeout: 6))
        XCTAssertEqual(loading.count, 1, "one element, not one per bar")
        XCTAssertTrue(app.navigationBars.buttons.firstMatch.isHittable, "it covers no button")
        // «Edit» has its place while the bars show, so it does not tell that the page is there: the word goes with the bars.
        XCTAssertTrue(loading.firstMatch.waitForNonExistence(timeout: 15))
        XCTAssertTrue(app.buttons["page.edit"].isHittable)
    }

    func testAPageOpensInOneFrameFromServices() throws {
        let (app, _) = launch(["-fakeHub", "default", "-fakePeople", "YES",
                                         "-fakeTabPins", "empty", "-servicesOpen", "school"])
        let button = app.buttons["service.open"]
        let cell = app.cells["service.open"]
        let end = Date().addingTimeInterval(20)
        while Date() < end, !button.exists, !cell.exists { UITestLaunch.pause(0.2) }
        (button.exists ? button : cell).tap()
        let lines = openPage(app)
        log("rowPage.services", latency: 0, lines)
        XCTAssertEqual(phases(lines), ["ready"], "a page in memory opens ready from Services too: \(lines)")
        XCTAssertFalse(lines.contains { $0.contains("toolbarLate") }, "«Edit» came with the content: \(lines)")
        assertNoFlash(probe(app))
    }

    func testAnActionChangesThePageInOneCommit() throws {
        let (app, log) = launch(["-fakeHub", "default", "-fakePeople", "YES"])
        openDiary(app)
        _ = openPage(app)
        let before = probe(app).count
        app.buttons["pageAction.snooze"].tap()
        XCTAssertTrue(UITestLaunch.waitFor(log, ["today:t1:snooze"]))
        // The header reads as one element (title, subtitle, badge): the new badge is in its label.
        let title = app.staticTexts.matching(identifier: "page.title").firstMatch
        let snoozed = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label CONTAINS 'snoozed'"), object: title)
        XCTAssertEqual(XCTWaiter().wait(for: [snoozed], timeout: 5), .completed, "the page took the answer: \(title.label)")
        let lines = since(before, app)
        self.log("rowPage.action", latency: 0, lines)
        XCTAssertEqual(phases(lines), [], "the page stays ready, its words change in place: \(lines)")
        XCTAssertTrue(app.buttons["pageAction.snooze"].exists || app.buttons["pageAction.pause"].exists)
    }
}
