import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The tab redesign in the app's own logic: what a screen maps from a document (people, pages, icons), a row's page and
/// its actions on FakeHub's people-and-pages sample, and the new form fields' values.
@Suite("Module tabs: people, pages and the new form fields")
@MainActor
struct TabRedesignAppTests {
    private func ready() async throws -> (TestApp, ModuleTabModel, FakeHub) {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        await fake.offerPeoplePages()
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        let model = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "en")
        await model.load()
        return (app, model, fake)
    }

    @Test func aScreenKeepsPeopleAndOnlyHonoursPagesWhenTheHubServesThem() {
        let people = (1 ... 10).map { TabPerson(id: "p\($0)", name: "P\($0)") }
        let doc = TabDocument(sections: [TabSection(id: "s", rows: [
            TabRow(id: "r", title: "T", actions: [TabAction(id: "a", title: "A")], people: people, page: true),
        ])], actions: [TabAction(id: "add", title: "New", form: "f", icon: "plus"), TabAction(id: "x", title: "X", icon: "rocket")])
        let on = TabScreen(doc, label: "L", pages: true)
        #expect(on.sections[0].rows[0].page)
        #expect(on.sections[0].rows[0].people.count == TabLimits.maxPeople, "at most 8 are drawn")
        #expect(on.actions.map(\.symbol) == ["plus", nil], "an icon this app does not know is a text button")
        #expect(!TabScreen(doc, label: "L", pages: false).sections[0].rows[0].page, "an older hub: no pages")
    }

    @Test func theHubsDiscoveryGatesThePages() async throws {
        let (_, model, _) = try await ready()
        let row = try #require(model.screen?.row(section: "today", row: "t1"))
        #expect(row.page && row.people.count == 2)
        #expect(try #require(model.screen?.row(section: "today", row: "t3")).page == false)

        let old = FakeHub(scenario: .default, conditions: .init(tabPages: false), stepUpFresh: true)
        await old.offerPeoplePages()
        let app = await TestApp.make([old])
        let hub = try #require(app.model.active)
        let oldModel = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "en")
        await oldModel.load()
        #expect(try #require(oldModel.screen?.row(section: "today", row: "t1")).page == false)
    }

    @Test func aPageActionRefreshesTheListAndAGoneRowEndsThePage() async throws {
        let (_, list, fake) = try await ready()
        let page = RowPageModel(route: RowPageRoute(section: "today", row: "t1"), list: list, language: "en")
        await page.load()
        #expect(page.page?.title == "Check Bella's homework" && page.page?.blocks.count == 3)
        let snooze = try #require(page.page?.actions.first { $0.id == "snooze" })
        page.choose(snooze)
        try await Task.sleep(for: .milliseconds(300))
        #expect(page.page?.badge?.text == "snoozed")
        #expect(list.screen?.row(section: "today", row: "t1")?.badge?.text == "snoozed", "the list behind took the answer")

        let delete = try #require(page.page?.actions.first { $0.id == "delete" })
        page.choose(delete)
        let asked = try #require(page.confirming)
        #expect(asked.confirm == "Delete this task?")
        #expect(await fake.receivedTabActions().map(\.action) == ["snooze"], "nothing before the yes")
        await page.confirm(asked)
        #expect(page.gone, "the row is gone: the screen goes back")
        #expect(list.screen?.row(section: "today", row: "t1") == nil)
    }

    @Test func theEditFormIsPrefilledAndTogglesPeopleInTheOptionsOrder() async throws {
        let (_, list, _) = try await ready()
        let page = RowPageModel(route: RowPageRoute(section: "today", row: "t1"), list: list, language: "en")
        await page.load()
        page.edit()
        let form = try #require(page.openForm)
        await form.load()
        #expect(form.headerFields?.emoji.key == "emoji" && form.headerFields?.title.key == "title")
        #expect(form.values["emoji"] == "👧" && form.values["people"] == "alice,bella" && form.values["alert"] == "call")
        let people = try #require(form.fields.first { $0.key == "people" })
        #expect(form.options(people).map(\.id) == ["alice", "bella", "carlos", "dana"])
        form.toggle("dana", in: people)
        form.toggle("bella", in: people)
        form.toggle("alice", in: people)
        form.toggle("alice", in: people)
        #expect(form.values["people"] == "alice,dana", "in the options' order, whatever order they were chosen in")
        form.toggle("alice", in: people)
        form.toggle("dana", in: people)
        #expect(form.values["people"] == "", "none is the empty string")
        #expect(!form.canSubmit, "a required people field needs one")
        form.toggle("bella", in: people)
        #expect(form.canSubmit)
    }
}
