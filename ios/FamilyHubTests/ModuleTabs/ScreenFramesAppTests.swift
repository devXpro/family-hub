import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// «Screen = one frame» in the app's logic, on FakeHub with latency: the phases a row's page goes through, the pages
/// read ahead, the push that waits for its page, one commit per action, and the older hub's flow.
@Suite("Module tabs: a screen in one frame")
@MainActor
struct ScreenFramesAppTests {
    private func ready(_ conditions: FakeHub.Conditions = .init()) async throws -> (TestApp, ModuleTabModel, FakeHub) {
        let fake = FakeHub(scenario: .default, conditions: conditions, stepUpFresh: true)
        await fake.offerPeoplePages()
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        let model = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "en")
        await model.load()
        return (app, model, fake)
    }

    private let t1 = RowPageRoute(section: "today", row: "t1")
    private var key: PageStore.Key { PageStore.Key(section: "today", row: "t1") }

    private func names(_ page: RowPageModel) -> [String] { page.phases.map(\.0) }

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
        #expect(names(page) == ["ready"], "whole from the first frame")
        #expect(page.editTitle == "Edit", "«Edit» with the content, never after it")
        await page.start()
        #expect(names(page) == ["ready"])
        #expect(await pageReads(fake).isEmpty, "a fresh page is not read again")
    }

    @Test func aShortMissHoldsThePushUntilThePageIsThere() async throws {
        let (_, list, fake) = try await ready()
        await fake.setPageLatency(.milliseconds(40))
        let row = try #require(list.screen?.row(section: "today", row: "t1"))
        var heldAtPush = false
        await list.openPage(row, push: { _ in heldAtPush = list.pages.entry(key) != nil })
        #expect(heldAtPush, "a page under 120 ms arrives before the push")
        let page = RowPageModel(route: t1, list: list, language: "en")
        #expect(names(page) == ["ready"])
    }

    @Test func aLongMissShowsTheRowsHeaderThenTheSkeletonForAtLeast300msThenThePage() async throws {
        let (_, list, fake) = try await ready()
        await fake.setPageLatency(.milliseconds(400))
        let row = try #require(list.screen?.row(section: "today", row: "t1"))
        let tapped = ContinuousClock.now
        var pushedAt: ContinuousClock.Instant?
        await list.openPage(row, push: { _ in pushedAt = .now })
        let waited = tapped.duration(to: try #require(pushedAt))
        #expect(waited >= .milliseconds(110) && waited < .milliseconds(350), "the push waits about 120 ms: \(waited)")
        let page = RowPageModel(route: t1, list: list, language: "en")
        #expect(page.preview?.title == row.title, "the real header from the row")
        await page.start()
        #expect(names(page) == ["preview", "skeleton", "ready"])
        let skeleton = try #require(page.phases.first { $0.0 == "skeleton" }?.1)
        let shown = try #require(page.phases.first { $0.0 == "ready" }?.1)
        #expect(skeleton.duration(to: shown) >= .milliseconds(295), "the skeleton stays 300 ms")
    }

    @Test func aQuickColdReadShowsNoSkeleton() async throws {
        let (_, list, fake) = try await ready()
        await fake.setPageLatency(.milliseconds(30))
        let page = RowPageModel(route: t1, list: list, language: "en")
        await page.start()
        #expect(names(page) == ["preview", "ready"], "under 150 ms: no placeholder at all")
    }

    @Test func theSkeletonTakesTheShapeOfTheSectionsLastPage() async throws {
        let (_, list, _) = try await ready()
        let first = RowPageModel(route: t1, list: list, language: "en")
        await first.start()
        let shown = try #require(first.page)
        let second = RowPageModel(route: RowPageRoute(section: "today", row: "t2"), list: list, language: "en")
        #expect(second.shape == PageShape(shown))
        #expect(second.editTitle == nil, "a cold page's «Edit» commits with its body (mockups/02)")
    }

    @Test func anUnchangedPageReadAgainCommitsNothing() async throws {
        let (_, list, fake) = try await ready()
        let page = RowPageModel(route: t1, list: list, language: "en")
        await page.start()
        await page.load()
        await page.load()
        #expect(names(page) == ["preview", "ready"])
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
        #expect(names(page) == ["preview", "ready"] && page.page != nil)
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
