import HubKit
import XCTest

/// The walk of the film (ios/README.md, "The film"): every screen of the app, opened as a person opens it, on an uneven
/// fake hub (`-fakeUneven YES`), while the simulator's screen is recorded from outside. It judges nothing: it writes
/// each step's name and the wall clock to the film's log just before the tap, waits until the hub's answers and the
/// screen are still, and goes on. `scripts/film/film.swift` reads the recording by that log.
///
/// It runs only with `FILM_LOG` (`TEST_RUNNER_FILM_LOG=<path>`), from `.github/workflows/ios-film.yml`; in the usual
/// suites it is skipped. A step whose element is not there is logged as `miss <step>`, never a failure: the film of
/// the other screens matters more.
@MainActor
final class FilmUITests: XCTestCase {
    private var log = ""
    private var app = XCUIApplication()
    private var prefix = ""

    override func setUp() async throws {
        continueAfterFailure = true
        guard let path = ProcessInfo.processInfo.environment["FILM_LOG"], !path.isEmpty else { throw XCTSkip("the film only") }
        log = path
        app = XCUIApplication()
        // The flashes that set the recording to the wall clock.
        launchApp(["-filmSync", "YES"])
        wait(for: "sync done")
    }

    override func tearDown() async throws {
        guard !log.isEmpty else { return }
        launchApp(["-filmSync", "YES"])
        wait(for: "sync done")
        note("end")
    }

    // MARK: The log

    private func note(_ event: String) {
        let line = Data("\(Int(Date().timeIntervalSince1970 * 1000)) \(event)\n".utf8)
        guard let file = FileHandle(forWritingAtPath: log) ?? { FileManager.default.createFile(atPath: log, contents: nil)
            return FileHandle(forWritingAtPath: log) }() else { return }
        file.seekToEndOfFile()
        file.write(line)
        try? file.close()
    }

    /// The log's lines since the app last started.
    private func lines() -> [(ms: Int, event: Substring)] {
        let text = (try? String(contentsOfFile: log, encoding: .utf8)) ?? ""
        let all = text.split(separator: "\n").compactMap { line -> (Int, Substring)? in
            let parts = line.split(separator: " ", maxSplits: 1)
            return parts.count == 2 ? Int(parts[0]).map { ($0, parts[1]) } : nil
        }
        let start = all.lastIndex { $0.1 == "app" } ?? 0
        return all[start...].map { (ms: $0.0, event: $0.1) }
    }

    private func wait(for event: String, timeout: TimeInterval = 30) {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end, !lines().contains(where: { $0.event == event }) { UITestLaunch.pause(0.2) }
    }

    /// Waits until the hub has answered everything and nothing was asked for `quiet` seconds (at most `most`: a screen
    /// that polls never falls silent). It only reads the log, so the app is not disturbed while it draws.
    private func settle(least: TimeInterval = 1.8, quiet: TimeInterval = 1.1, most: TimeInterval = 9) {
        let start = Date()
        UITestLaunch.pause(least)
        while Date().timeIntervalSince(start) < most {
            var open = 0
            var last = 0
            for line in lines() {
                if line.event.hasPrefix("call ") { open += 1; last = line.ms }
                if line.event.hasPrefix("answer ") { open -= 1; last = line.ms }
                if line.event.hasPrefix("placeholder") || line.event.hasPrefix("phase") { last = line.ms }
            }
            if open <= 0, Date().timeIntervalSince1970 * 1000 - Double(last) > quiet * 1000 { break }
            UITestLaunch.pause(0.2)
        }
        note("still")
    }

    // MARK: Steps

    private static let base = ["-fakeHub", "default", "-fakeUneven", "YES", "-fakePush", "allowed"]
    /// The family of the film: tasks with people and pages, a card, both tunnels, «Ресурсы», workers.
    private static let full = base + ["-fakePeople", "YES", "-fakeFilm", "base", "-fakeTunnel", "up,hub",
                                      "-fakeResources", "production", "-fakeWorkers", "running"]

    /// A switch given twice: the last one counts.
    private func launchApp(_ arguments: [String]) {
        var all: [String] = []
        for i in stride(from: 0, to: arguments.count - 1, by: 2) {
            if let at = stride(from: 0, to: all.count, by: 2).first(where: { all[$0] == arguments[i] }) {
                all[at + 1] = arguments[i + 1]
            } else {
                all += [arguments[i], arguments[i + 1]]
            }
        }
        app.launchArguments = all + ["-filmLog", log, "-appearance", "dark", "-AppleLanguages", "(en)",
                                           "-AppleLocale", "en_US"]
        app.launch()
    }

    /// Starts the app: a step of its own when it has a name.
    private func launch(_ name: String? = nil, _ arguments: [String], least: TimeInterval = 4) {
        note("\(name == nil ? "skip launch" : "launch \(name!)")")
        launchApp(arguments)
        settle(least: least, quiet: name == nil ? 1.1 : 2.5, most: 14)
    }

    private func id(_ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// A button whose label starts with (or, `has`, contains) these words; the last one: the topmost screen's.
    private func button(_ words: String, has: Bool = false) -> XCUIElement {
        let match = NSPredicate(format: has ? "label CONTAINS %@" : "label BEGINSWITH %@", words)
        let all = app.buttons.matching(match)
        return all.allElementsBoundByIndex.last { $0.isHittable } ?? all.firstMatch
    }

    /// A row of the list on screen (never the tab bar's button of the same name).
    private func row(_ words: String) -> XCUIElement {
        let all = app.collectionViews.buttons.matching(NSPredicate(format: "label CONTAINS %@", words))
        return all.allElementsBoundByIndex.last { $0.isHittable } ?? all.firstMatch
    }

    private func any(_ words: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words)).firstMatch
    }

    /// On screen and not under the tab bar or the bars of a sheet.
    private func reachable(_ e: XCUIElement) -> Bool {
        e.exists && e.isHittable
    }

    /// Scrolls until the element can be tapped: down first, then back up.
    private func reach(_ find: () -> XCUIElement) -> XCUIElement? {
        let first = find()
        if reachable(first) || (first.waitForExistence(timeout: 1.5) && first.isHittable) { return first }
        for swipe in 0..<12 {
            if swipe < 6 { app.swipeUp(velocity: 900) } else { app.swipeDown(velocity: 900) }
            UITestLaunch.pause(0.4)
            let e = find()
            if reachable(e) {
                UITestLaunch.pause(1.2) // the scroll indicator fades
                return e
            }
        }
        return nil
    }

    /// One step of the film: the tap on `find()`, and the wait until the screen is still. False when it is not there.
    @discardableResult
    private func step(_ name: String, least: TimeInterval = 1.8, most: TimeInterval = 9, _ find: @autoclosure () -> XCUIElement) -> Bool {
        guard let e = reach(find) else {
            note("miss \(name)")
            return false
        }
        note("step \(name)")
        e.tap()
        settle(least: least, most: most)
        return true
    }

    /// Something else than a tap on an element.
    private func act(_ name: String, least: TimeInterval = 1.8, _ action: () -> Void) {
        note("step \(name)")
        action()
        settle(least: least)
    }

    /// Home, then back to the app.
    private func away(_ name: String) {
        XCUIDevice.shared.press(.home)
        UITestLaunch.pause(1.5)
        note("return \(name)")
        app.activate()
        settle(least: 2.5)
    }

    /// What the launch's arguments open by themselves (a push, the viewer) opens now, over the screen that shows.
    private func cue(_ name: String, least: TimeInterval = 3) {
        note("cue-step \(name)")
        FileManager.default.createFile(atPath: log + ".cue", contents: nil)
        wait(for: "cue", timeout: 15)
        settle(least: least)
    }

    private func tab(_ name: String, _ label: String) { step(name, app.tabBars.buttons[label]) }

    /// Back to the screen before (a step too: the list under a page must not change while it comes back).
    private func back(_ from: String) {
        let bar = app.navigationBars.buttons.element(boundBy: 0)
        guard bar.exists, bar.isHittable else { return note("miss \(from).back") }
        note("step \(from).back")
        bar.tap()
        settle(least: 1.5)
    }

    /// Closes the sheet on top: its close, cancel or done button, else a pull down.
    private func close(_ from: String) {
        note("step \(from).close")
        for words in ["Close", "Cancel", "Done"] {
            let b = app.navigationBars.buttons[words].firstMatch
            if b.exists, b.isHittable {
                b.tap()
                return settle(least: 1.5)
            }
        }
        for name in ["form.close", "setup.close", "leave.cancel", "export.cancel", "confirm.close", "chatgpt.sheet.close",
                     "tunnel.sheet.close", "workers.limit.close"] where id(name).exists {
            id(name).tap()
            return settle(least: 1.5)
        }
        // The big button at the bottom of a sheet that is done.
        for words in ["Done", "Close", "OK"] {
            let b = app.buttons.matching(NSPredicate(format: "label == %@", words)).allElementsBoundByIndex.last { $0.isHittable }
            if let b {
                b.tap()
                return settle(least: 1.5)
            }
        }
        let top = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.12))
        top.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.95)))
        settle(least: 1.5)
    }

    // MARK: Part 1: the kinds of launch, the first opening of every root, and coming back to the app

    func testFilm1() {
        launch(nil, Self.full + ["-fakeUneven", "NO"])
        roots("first", ["-fakeNoSnapshot", "YES"])
        roots("snapshot", [])
        roots("changed", ["-fakeFilm", "changed"])
        // The update from 1.5.0: its snapshot lacks the newer fields.
        roots("old", ["-fakeOldSnapshot", "YES", "-fakeFilm", "changed"])
        // Nothing pinned: the app opens on Services.
        launch(nil, Self.full + ["-fakeUneven", "NO", "-fakeTabPins", "empty"])
        launch("launch.services.first", Self.full + ["-fakeTabPins", "empty", "-fakeNoSnapshot", "YES"])
        launch("launch.services.snapshot", Self.full + ["-fakeTabPins", "empty"])
        launch("launch.services.changed", Self.full + ["-fakeTabPins", "empty", "-fakeFilm", "changed"])
        // Away for a moment, then for ten minutes: the screen on show reads the hub again, which changed meanwhile.
        for (kind, more) in [("away", "0"), ("long-away", "600")] {
            launch(nil, Self.full + ["-fakeFilm", "away", "-fakeAway", more])
            for (name, label) in Self.tabs {
                tab("\(name).before-\(kind)", label)
                away("\(name).\(kind)")
            }
        }
    }

    private static let tabs = [("module", "Diary"), ("services", "Services"), ("family", "Family"), ("admin", "Admin")]

    /// The app started one of the ways, then the first opening of every root.
    private func roots(_ kind: String, _ extra: [String]) {
        launch("launch.\(kind)", Self.full + extra)
        for (name, label) in Self.tabs.dropFirst() { tab("\(name).\(kind)", label) }
    }

    // MARK: Part 2: Services, a module's tab with its pages and forms, the elements

    func testFilm2() {
        launch(nil, Self.full + ["-fakeTabPins", "empty"])
        if step("services.diary", row("Diary")) {
            step("services.diary.connect", id("service.connect"))
            if step("services.diary.chatgpt", button("Connect in ChatGPT", has: true)) { close("services.diary.chatgpt") }
            if step("services.diary.setup", id("service.setup")) { close("services.diary.setup") }
            if step("services.diary.access", id("service.access")) { close("services.diary.access") }
            if step("services.diary.open", id("service.open")) {
                if step("services.diary.open.row", id("row.today.t1")) { back("services.diary.open.row") }
                back("services.diary.open")
            }
            back("services.diary")
        }
        if step("services.photos", row("Фотоальбом")) { back("services.photos") }
        if step("services.bundle", id("bundle.row")) {
            step("services.bundle.connect", id("bundle.connect"))
            if step("services.bundle.chatgpt", button("Connect in ChatGPT", has: true)) { close("services.bundle.chatgpt") }
            back("services.bundle")
        }

        launch(nil, Self.full + ["-fakeNoSnapshot", "YES"])
        if step("module.page", id("row.today.t1")) {
            if step("module.page.edit", id("page.edit")) { close("module.page.edit") }
            step("module.page.action", least: 3.5, id("pageAction.snooze"))
            back("module.page")
        }
        if step("module.add", id("docAction.add")) { close("module.add") }
        // An older hub: nothing is read ahead, the page is cold.
        launch(nil, Self.full + ["-fakeFrames", "off"])
        if step("module.page.cold", id("row.today.t1")) { back("module.page.cold") }

        // The plain diary: its two forms.
        launch(nil, Self.base + ["-fakeNoSnapshot", "YES"])
        if step("diary.note", id("docAction.add_note")) { close("diary.note") }
        if step("diary.login", id("docAction.portal_login")) { close("diary.login") }

        // The generic elements («Browser»): a section's page, its search, a page with facts.
        launch(nil, Self.base + ["-fakeTabElements", "handoff"])
        if step("elements.section", id("showAll.files")) { back("elements.section") }
        if step("elements.search", id("sectionSearch.files")) { back("elements.search") }
        if step("elements.page", id("row.vault.connected")) { back("elements.page") }

        sectionForm()

        // Forms sealed to this iPhone, a pairing by the camera, the checklist of an export.
        launch(nil, Self.base + ["-fakeSavedLogins", "vault", "-fakeConfirmKeys", "YES"], least: 6)
        if step("sealed.form", id("docAction.save_login")) { close("sealed.form") }
        launch(nil, Self.base + ["-fakePairing", "YES", "-fakeScan", FakeHub.pairingCode], least: 6)
        if step("pairing.form", button("Pair a Mac")) { step("pairing.scan", least: 4, id("scan.viewfinder")) }
        launch(nil, Self.base + ["-fakePrefill", "real", "-fakeFilm", "export"], least: 6)
        if step("export.list", id("docAction.export")) { close("export.list") }
        // The saved login is there once the tab was read again.
        away("sealed.away")
        if step("sealed.menu", id("rowActions.logins.k1")) { step("sealed.edit", least: 3, button("Edit")) }
    }

    // MARK: Part 3: Family with every page and sheet, the ways in, the states that stop a hub

    func testFilm3() {
        launch(nil, Self.full + ["-fakeConfirmKeys", "YES"], least: 5)
        tab("family.keys", "Family")
        if step("family.hub", row("hub.example.org")) {
            if step("family.hub.add", button("Add a hub")) { close("family.hub.add") }
            back("family.hub")
        }
        person()
        if step("family.invite", row("Invite to the family")) {
            fill(app.textFields.firstMatch, "Carlos")
            step("family.invite.link", button("Create invite"))
            close("family.invite")
        }
        if step("family.notify", row("Notifications and calls")) {
            if step("family.notify.receivers", id("confirm.settings.receivers")) { back("family.notify.receivers") }
            back("family.notify")
        }
        if step("family.internet", id("tunnel.entry.family")) {
            if step("family.internet.module", id("tunnel.more.browser")) { close("family.internet.module") }
            if step("family.internet.profile", id("tunnel.profile")) { close("family.internet.profile") }
            step("family.internet.check", id("tunnel.check"))
            if step("family.internet.events", id("tunnel.events.all")) { close("family.internet.events") }
            back("family.internet")
        }
        if step("family.passkeys", row("Passkeys")) {
            if step("family.passkeys.key", row("MacBook Pro")) { close("family.passkeys.key") }
            if step("family.passkeys.device", row("Connect a device")) { close("family.passkeys.device") }
            back("family.passkeys")
        }
        if step("family.sessions", row("Where you're signed in")) { back("family.sessions") }
        if step("family.appearance", row("Appearance")) { back("family.appearance") }
        if step("family.log", row("Family log")) {
            if step("family.log.entry", row("Signed in")) { close("family.log.entry") }
            back("family.log")
        }
        if step("family.leave", id("leave.row")) { close("family.leave") }
        if step("family.delete", row("Delete everything")) { back("family.delete") }

        // No hub yet: the welcome and the ways in.
        let none = ["-fakeUneven", "YES", "-fakeFresh", "YES", "-fakeHub"]
        launch("onboarding.welcome", none + ["signed-out"])
        if step("onboarding.scan", button("Scan QR Code")) { close("onboarding.scan") }
        if step("onboarding.address", button("I already have an account")) { back("onboarding.address") }
        step("demo.start", least: 4, button("Try the demo"))
        launch("onboarding.link", none + ["default", "-fakeLink", "invite"])
        step("onboarding.link.start", button("Get started"))
        step("onboarding.link.name", button("Next"))
        step("onboarding.link.passkey", least: 3, button("Create passkey"))
        step("onboarding.link.done", least: 4, button("Open services"))
        launch("onboarding.link.device", none + ["default", "-fakeLink", "device"])
        launch("onboarding.link.dead", none + ["default", "-fakeLink", "dead"])
        launch("onboarding.paste", none + ["default", "-fakeLink", "paste-invite"])

        // The saved hub signed out, and the states that stop it.
        launch(nil, Self.base + ["-fakeUneven", "NO"])
        launch("state.signed-out", Self.base + ["-fakeSaved", "signed-out"])
        step("state.signed-out.in", least: 4, button("Sign in"))
        launch("state.unreachable", Self.base + ["-fakeState", "unreachable", "-fakeNoSnapshot", "YES"])
        launch("state.too-old", Self.base + ["-fakeState", "hub-too-old", "-fakeNoSnapshot", "YES"])
        launch("state.permission", ["-fakeHub", "default", "-fakeUneven", "YES", "-fakePush", "prompt"])
    }

    // MARK: Part 4: Admin with every page and sheet, a confirmation from a push, the viewer, a setup with a code

    func testFilm4() {
        launch(nil, Self.full)
        tab("admin.tab", "Admin")
        if step("admin.family", row("Ковальские")) {
            if step("admin.family.recovery", button("Restore access", has: true)) { close("admin.family.recovery") }
            close("admin.family")
        }
        if step("admin.create", row("Create a family")) {
            fill(app.textFields.element(boundBy: 0), "Rivera")
            fill(app.textFields.element(boundBy: 1), "Dana")
            step("admin.create.link", button("Create and get the link"))
            close("admin.create")
        }
        if step("admin.module", row("Школьный")) {
            if step("admin.module.visibility", row("Who can use it")) { close("admin.module.visibility") }
            if step("admin.module.limit", id("workers.limit")) { close("admin.module.limit") }
            if step("admin.module.secrets", row("Secrets")) { close("admin.module.secrets") }
            if step("admin.module.stop", row("Stop")) {
                step("admin.module.job", least: 8, button("Stop"))
                close("admin.module.job")
            }
            if step("admin.module.remove", row("Remove")) { close("admin.module.remove") }
            back("admin.module")
        }
        if step("admin.deploy", row("Install a module")) {
            fill(app.textFields.firstMatch, "example/weather-mcp")
            if step("admin.deploy.plan", button("Check")) {
                step("admin.deploy.job", least: 9, button("Install"))
            }
            back("admin.deploy")
        }
        if step("admin.kept", row("weather")) { close("admin.kept") }
        if step("admin.alerts", row("Alerts")) {
            if step("admin.alerts.telegram", row("Telegram")) { close("admin.alerts.telegram") }
            back("admin.alerts")
        }
        if step("admin.resources", id("admin.resources")) {
            step("admin.resources.modules", id("res.tab.modules"))
            step("admin.resources.families", id("res.tab.families"))
            step("admin.resources.disk", id("res.tab.disk"))
            if step("admin.resources.clean", id("res.reclaim")) {
                step("admin.resources.cleaning", least: 6, id("res.clean.go"))
                close("admin.resources.clean")
            }
            back("admin.resources")
        }
        if step("admin.repos", row("Allowed repositories")) { back("admin.repos") }
        if step("admin.tunnel", id("tunnel.entry.hub")) { back("admin.tunnel") }
        if step("admin.log", row("Hub log")) { back("admin.log") }

        // A confirmation from a push over the tab on show, and one that waits in the banner.
        launch(nil, Self.base + ["-fakeConfirm", "login", "-filmCue", "YES"], least: 5)
        cue("confirm.push")
        if step("confirm.trust", id("confirm.approve")) { step("confirm.done", least: 3, id("confirm.trust")) }
        launch(nil, Self.base + ["-fakeConfirm", "banner", "-filmCue", "YES"], least: 5)
        cue("confirm.banner", least: 6)
        step("confirm.banner.open", id("confirm.banner"))

        // The screen viewer: in control, and watched, then taken.
        launch(nil, Self.base + ["-fakeLive", "live", "-filmCue", "YES"], least: 4)
        cue("live.open", least: 5)
        launch(nil, Self.base + ["-fakeLive", "watch", "-filmCue", "YES"], least: 4)
        cue("live.watch", least: 5)
        if step("live.take", button("Take control")) { step("live.done", button("Done")) }

        // A setup in two steps, the second with a code; the key for the browser.
        launch(nil, Self.base + ["-fakeTabPins", "empty", "-fakeSetupCode", "auto"])
        if step("setup.service", row("Linked device")), step("setup.sheet", id("service.setup")) {
            fill(id("field.phone"), "+48600000000")
            step("setup.code", least: 6, id("setup.submit"))
        }
        launch(nil, Self.base + ["-fakeTabPins", "empty", "-fakeAppKeyOnly", "YES"])
        if step("key.service", row("Diary")), step("key.connect", id("service.connect")) {
            step("key.browser", button("Connect in Claude", has: true))
        }
        launch(nil, Self.base + ["-screen", "family", "-familyScreen", "notice", "-filmCue", "YES"], least: 4)
        cue("family.notice")
        launch(nil, Self.base + ["-screen", "family", "-familyScreen", "farewell", "-filmCue", "YES"], least: 4)
        cue("family.farewell")
    }

    // MARK: Part 5: only what changed since the last whole film (the workflow's list of parts says which run)

    func testFilm5() {
        launch(nil, Self.full + ["-fakeUneven", "NO"])
        roots("first", ["-fakeNoSnapshot", "YES"])
        roots("snapshot", [])
        roots("changed", ["-fakeFilm", "changed"])
        launch(nil, Self.full + ["-fakeFilm", "away", "-fakeAway", "600"])
        for (name, label) in Self.tabs {
            tab("\(name).before-long-away", label)
            away("\(name).long-away")
        }
        launch(nil, Self.full)
        tab("family.tab", "Family")
        person()
        sectionForm()
        launch(nil, Self.base + ["-fakeTabElements", "handoff"])
        if step("elements.search", id("sectionSearch.files")) { back("elements.search") }
    }

    private func person() {
        guard step("family.person", row("Боб")) else { return }
        if step("family.person.recovery", button("Restore access")) {
            step("family.person.recovery.link", button("Create a recovery link"))
        }
        close("family.person")
    }

    /// A form from a row's menu on a section's own page.
    private func sectionForm() {
        launch(nil, Self.base + ["-fakeFilm", "section", "-fakeNoSnapshot", "YES"])
        guard step("section.page", id("showAll.wall")) else { return }
        if step("section.menu", id("rowActions.wall.w3")), step("section.form", button("Edit")) { close("section.form") }
        back("section.page")
    }

    /// Types into a field between two steps.
    private func fill(_ field: XCUIElement, _ text: String) {
        guard field.waitForExistence(timeout: 3) else { return }
        field.tap()
        field.typeText(text)
        UITestLaunch.pause(1)
    }
}
