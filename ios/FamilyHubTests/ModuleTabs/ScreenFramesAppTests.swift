import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// «Screen = one frame» in the app's logic, on FakeHub with latency: the pages read ahead, the push that waits for its
/// page, the shapes the still bars are drawn in, one commit per action, and the older hub's flow. (When the bars show and
/// how long they stay is `Gate`'s, filmed by `FlickerUITests`.)
@Suite("Module tabs: a screen in one frame")
@MainActor
final class ScreenFramesAppTests {
    private var scripted: ScriptedHub?

    /// - Parameter isScripted: the app talks to `scripted`, whose tab reads can fail; it does not pass the pages' reads on.
    private func ready(_ conditions: FakeHub.Conditions = .init(), isScripted: Bool = false) async throws
        -> (TestApp, ModuleTabModel, FakeHub) {
        let fake = FakeHub(scenario: .default, conditions: conditions, stepUpFresh: true)
        await fake.offerPeoplePages()
        let scripted = ScriptedHub(fake)
        let store = SnapshotStore(directory: FileManager.default.temporaryDirectory
            .appendingPathComponent("frames-\(UUID().uuidString)", isDirectory: true), salt: SnapshotStore.makeSalt())
        let app = await TestApp.make([fake], scripted: isScripted ? [scripted] : [], snapshots: store)
        let hub = try #require(app.model.active)
        await app.settle(scripted)
        let model = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "en")
        await model.load()
        self.scripted = scripted
        return (app, model, fake)
    }

    private let t1 = RowPageRoute(section: "today", row: "t1")
    private var key: PageStore.Key { PageStore.Key(section: "today", row: "t1") }

    /// Waits until `condition` holds (at most 3 s).
    private func until(_ condition: () -> Bool) async {
        for _ in 0..<300 where !condition() { try? await Task.sleep(for: .milliseconds(10)) }
    }

    private func pageReads(_ fake: FakeHub) async -> [String] {
        await fake.readLog().filter { $0.hasPrefix("page ") }
    }

    @Test func theRowsOnScreenAreReadAheadAndATapOpensThePageWholeAtOnce() async throws {
        let (_, list, fake) = try await ready()
        let row = try #require(list.screen?.row(section: "today", row: "t1"))
        list.rowShown(row, true)
        await until { list.pages.isFresh(key) }
        #expect(await fake.readLog().contains { $0.hasPrefix("pages ") }, "one batch read")

        var pushed: [RowPageRoute] = []
        await list.openPage(row, push: { pushed.append($0) })
        #expect(pushed == [t1])
        let page = RowPageModel(route: t1, list: list, language: "en")
        #expect(page.page != nil && page.waitingSince == nil, "whole from the first frame")
        #expect(page.editTitle == "Edit", "«Edit» with the content, never after it")
        await page.start()
        #expect(await pageReads(fake).isEmpty, "a fresh page is not read again")
    }

    @Test func aShortMissHoldsThePushUntilThePageIsThere() async throws {
        let (_, list, fake) = try await ready()
        await fake.setPageLatency(.milliseconds(40))
        let row = try #require(list.screen?.row(section: "today", row: "t1"))
        var heldAtPush = false
        await list.openPage(row, push: { _ in heldAtPush = list.pages.entry(key) != nil })
        #expect(heldAtPush, "a page under 150 ms arrives before the push")
        #expect(RowPageModel(route: t1, list: list, language: "en").page != nil)
    }

    @Test func aLongMissOpensThePageOverItsStillBars() async throws {
        let (_, list, fake) = try await ready()
        await fake.setPageLatency(.milliseconds(1500))
        let row = try #require(list.screen?.row(section: "today", row: "t1"))
        let tapped = ContinuousClock.now
        var pushedAt: ContinuousClock.Instant?
        await list.openPage(row, push: { _ in pushedAt = .now })
        let waited = tapped.duration(to: try #require(pushedAt))
        #expect(waited >= .milliseconds(140) && waited < .seconds(1), "the push waits about 150 ms: \(waited)")
        let page = RowPageModel(route: t1, list: list, language: "en")
        #expect(page.page == nil && page.preview?.title == row.title, "the real header from the row")
        let since = try #require(page.waitingSince)
        #expect(since.duration(to: .now) >= ScreenTiming.threshold, "the blank moment was spent before the push")
        await page.start()
        #expect(page.page != nil)
    }

    @Test func aColdPageHasTheShapeOfTheSectionsLastPageAlsoAfterALaunch() async throws {
        let (app, list, _) = try await ready()
        #expect(list.pageShape("today") == .anyShape, "none was seen yet")
        let first = RowPageModel(route: t1, list: list, language: "en")
        await first.start()
        let shown = try #require(first.page)
        let second = RowPageModel(route: RowPageRoute(section: "today", row: "t2"), list: list, language: "en")
        #expect(second.shape == shown.shape && second.shape.edit != nil, "«Edit» has its place too")
        #expect(second.editTitle == nil)
        let kept = try #require(app.model.active?.snapshot)
        #expect(kept.pageShapes?["school"]?[HubSnapshot.sectionKey("today")] == shown.shape)
    }

    /// A read that says nothing about the tab: the hub's limit, a module that is down or slow, the hub's own fault.
    @Test(arguments: [HubError(code: .rateLimited, status: 429, message: "slow down"),
                      HubError(code: .upstream, status: 502, message: "down", module: "school"),
                      HubError(code: .internal, status: 500, message: "oops"), .offline])
    func aReadThatFailsLeavesTheTabOnScreenAndOnDisk(_ error: HubError) async throws {
        let (app, list, _) = try await ready(isScripted: true)
        let hub = try #require(app.model.active)
        list.pages.keep(TabPage(title: "A page"), rev: nil, for: key)
        let (document, kept) = (list.document, hub.snapshot?.tab("school", language: "en"))
        for asks in [false, true] {
            await scripted?.fail("tab", with: error)
            await list.source.read(force: true, asks: asks)
            #expect(list.source.readError != nil)
            #expect(list.document == document && list.loadError == nil)
            #expect(list.pages.entry(key) != nil, "its pages too")
            #expect(kept != nil && hub.snapshot?.tab("school", language: "en") == kept)
        }
        #expect(app.model.toast == nil, "nobody asked for these reads")
        await scripted?.fail("tab", with: error)
        await list.reload()
        #expect(list.document == document)
        #expect((app.model.toast == nil) == error.isConnectivity, "a pull that failed is said, by the toast or the banner")
    }

    @Test(arguments: [HubErrorCode.moduleOff, .notFound, .forbidden, .accessEnded])
    func aTabThePersonMayNotSeeLeavesNothing(_ code: HubErrorCode) async throws {
        let (app, list, _) = try await ready(isScripted: true)
        let hub = try #require(app.model.active)
        list.source.remember(TabPage(title: "A page"), section: "today")
        await scripted?.fail("tab", with: HubError(code: code, status: 403, message: "no"))
        await list.source.read(force: true, asks: false)
        #expect(list.document == nil && list.loadError != nil)
        #expect(list.source.shape == .anyShape && list.pageShape("today") == .anyShape)
        #expect(hub.snapshot?.tab("school", language: "en") == nil && hub.snapshot?.tabShape("school") == nil)
        #expect(hub.snapshot?.pageShapes?["school"] == nil)
    }

    @Test func aReadAheadThatFailsWithNothingToShowLeavesItToTheTab() async throws {
        let (app, _, _) = try await ready(isScripted: true)
        let hub = try #require(app.model.active)
        hub.keep { $0.forgetTabs("school") }
        let cold = ModuleDocument(moduleID: "school", language: "en", hub: hub)
        await scripted?.fail("tab", with: HubError(code: .rateLimited, status: 429, message: "slow down"))
        await cold.read(asks: false)
        #expect(cold.document == nil && cold.loadError == nil, "no error flashes when the tab is opened")
        await cold.read()
        #expect(cold.document != nil)
    }

    @Test func theTabsShapeOutlivesADocumentTheAppCannotRead() async throws {
        let (app, list, _) = try await ready(isScripted: true)
        let shape = list.source.shape
        #expect(shape == list.document?.shape && shape != .anyShape)
        await scripted?.fail("tab", with: HubError.badAnswer(status: 200, "TabDocument"))
        await list.load(force: true)
        #expect(list.document == nil && list.loadError != nil)
        #expect(list.source.shape == shape)
        let hub = try #require(app.model.active)
        #expect(hub.snapshot?.tab("school", language: "en") == nil)
        #expect(ModuleDocument(moduleID: "school", language: "en", hub: hub).shape == shape, "the next launch's bars")
    }

    @Test func theStillBarsAreTheTabsOwnRowsWithoutWords() throws {
        let doc = TabDocument(sections: [TabSection(id: "s", title: "Today", rows: [
            TabRow(id: "a", title: "Pills", subtitle: "every day", emoji: "💊", page: true),
            TabRow(id: "b", title: "A laptop", actions: [TabAction(id: "x", title: "X"), TabAction(id: "y", title: "Y")]),
        ] + (0..<6).map { TabRow(id: "r\($0)", title: "Row") }, preview: 3)],
                              actions: [TabAction(id: "add", title: "Add", form: "add", icon: "plus")])
        let (real, bars) = (TabScreen(doc, label: "M"), TabScreen(doc.shape, label: "M"))
        #expect(bars.sections.map(\.shownRows.count) == real.sections.map(\.shownRows.count))
        #expect(bars.sections.map(\.foldsRows) == [true])
        #expect(LeadColumn(bars.sections[0]) == .emoji && LeadColumn(real.sections[0]) == .emoji, "the same column")
        #expect(bars.sections[0].rows[1].showsMore && real.sections[0].rows[1].showsMore)
        #expect(bars.actions.map { $0.symbol != nil && $0.isHeld } == [true], "the button's place")
        #expect(bars.sections[0].rows.allSatisfy { !$0.page && $0.url == nil })
    }

    @Test func anUnchangedPageReadAgainCommitsNothing() async throws {
        let (_, list, fake) = try await ready()
        let page = RowPageModel(route: t1, list: list, language: "en")
        await page.start()
        let shown = page.page
        await page.load()
        await page.load()
        #expect(page.page == shown)
        #expect(await pageReads(fake).count == 3, "each read asks with the rev held (a 304 on the hub)")
    }

    @Test func aFailedRefreshKeepsThePage() async throws {
        let (_, list, fake) = try await ready()
        let page = RowPageModel(route: t1, list: list, language: "en")
        await page.start()
        var broken = await fake.conditions
        broken.unreachable = true
        await fake.setConditions(broken)
        await page.load()
        #expect(page.page != nil && page.loadError == nil)
    }

    @Test func anActionCommitsTheListAndThePageTogetherWithTheAnswersPage() async throws {
        let (_, list, fake) = try await ready()
        let page = RowPageModel(route: t1, list: list, language: "en")
        await page.start()
        let before = await pageReads(fake).count
        let snooze = try #require(page.page?.actions.first { $0.id == "snooze" })
        page.choose(snooze)
        await until { page.page?.badge?.text == "snoozed" }
        #expect(page.page?.badge?.text == "snoozed")
        #expect(list.screen?.row(section: "today", row: "t1")?.badge?.text == "snoozed")
        #expect(await pageReads(fake).count == before, "the page came with the answer: no second read")
        #expect(list.pages.isFresh(key), "the answer's page is the one in memory")
    }

    @Test func anOlderHubReadsThePageAfterTheActionAndReadsNothingAhead() async throws {
        let (_, list, fake) = try await ready(.init(screenFrames: false))
        let row = try #require(list.screen?.row(section: "today", row: "t1"))
        list.rowShown(row, true)
        try await Task.sleep(for: .milliseconds(200))
        #expect(await fake.readLog().allSatisfy { !$0.hasPrefix("pages") }, "no batch on an older hub")
        let page = RowPageModel(route: t1, list: list, language: "en")
        await page.start()
        let snooze = try #require(page.page?.actions.first { $0.id == "snooze" })
        page.choose(snooze)
        await until { page.page?.badge?.text == "snoozed" }
        #expect(page.page?.badge?.text == "snoozed")
        #expect(await pageReads(fake).count == 2, "the page is read again after the action")
    }

    @Test func aStructuralRefreshWaitsWhileTheQuestionIsUp() async throws {
        let (_, list, fake) = try await ready()
        let page = RowPageModel(route: t1, list: list, language: "en")
        await page.start()
        let delete = try #require(page.page?.actions.first { $0.id == "delete" })
        page.choose(delete)
        #expect(page.confirming != nil)
        // The task changes on the hub (another device paused it): a new button.
        _ = try await fake.tabAction(moduleID: "school", language: "en",
                                     TabActionRequest(section: "today", row: "t1", action: "pause"))
        await page.load()
        #expect(page.page?.actions.contains { $0.id == "pause" } == true, "held while the question is up")
        page.confirming = nil
        #expect(page.page?.actions.contains { $0.id == "resume" } == true, "applied once the person is done")
    }

    @Test func aTabReadOfAnUnchangedDocumentIsSame() async throws {
        let (_, list, fake) = try await ready()
        let document = list.document
        await list.load(force: true)
        #expect(list.document == document)
        #expect(await fake.readLog().filter { $0 == "tab" }.count == 2)
    }

    @Test func theSnapshotKeepsTheShapeWithHeldLinksAndActions() throws {
        var s = HubSnapshot(origin: HubOrigin("https://hub.example.org")!, personID: "per_alice")
        let doc = TabDocument(sections: [TabSection(id: "s", rows: [
            TabRow(id: "l", title: "L", url: "https://example.com/x"),
            TabRow(id: "c", title: "C", actions: [TabAction(id: "copy", title: "Copy", copy: "secret")]),
        ])], attention: TabAttention(title: "Allow it?", action: TabAction(id: "allow", title: "Allow")))
        s.setTab("m", language: "en", doc)
        let screen = TabScreen(try #require(s.tab("m", language: "en")), label: "M")
        let link = try #require(screen.row(section: "s", row: "l"))
        #expect(link.routing == .link && link.hasLink && link.url == nil, "drawn as the link it will be")
        let copy = try #require(screen.row(section: "s", row: "c")?.actions.first)
        #expect(copy.isHeld && copy.kind == nil, "in place, with nothing to copy")
        let card = try #require(screen.attention, "the attention card stays where it will be")
        #expect(card.isPlaceholder && card.title == "xxxxx xxx", "without its words")
        #expect(card.action.isHeld, "and its button posts nothing, though the action has no payload")
        #expect(TabScreen(doc, label: "M").attention?.isPlaceholder == false)
    }
}
