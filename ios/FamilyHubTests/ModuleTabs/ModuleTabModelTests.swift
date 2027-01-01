import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// A module tab's screen: the document mapped to what is drawn, and the reads and actions on FakeHub's sample tab (the
/// `school` module).
@Suite("Module tabs: the document and its actions")
@MainActor
struct ModuleTabModelTests {
    // MARK: The mapping

    private let full = TabDocument(
        title: "Diary of Dana",
        sections: [
            TabSection(id: "today", title: "Today", footer: "Updated at 8:00", rows: [
                TabRow(id: "r1", title: "Maths", subtitle: "Room 12", detail: "8:00", emoji: "📐",
                       badge: TabBadge(text: "Moved", tone: .warning), url: "https://school.example.org/a/1",
                       actions: [TabAction(id: "read", title: "Read"),
                                 TabAction(id: "delete", title: "Delete", style: .destructive, confirm: "Delete it?")]),
                TabRow(id: "r2", title: "Plain"),
            ]),
            TabSection(id: "bare", rows: [TabRow(id: "r1", title: "Same id, other section")]),
        ],
        empty: TabEmpty(title: "All quiet", text: "Nothing new."), refreshAfter: 60)

    @Test func everyFieldOfTheDocumentReachesTheScreen() throws {
        let screen = TabScreen(full, label: "Diary")
        #expect(screen.title == "Diary of Dana")
        #expect(screen.empty == TabScreen.Empty(title: "All quiet", text: "Nothing new."))
        #expect(!screen.isEmpty)
        #expect(screen.sections.map(\.id) == ["today", "bare"])
        let today = screen.sections[0]
        #expect(today.header == "Today" && today.footer == "Updated at 8:00")
        #expect(screen.sections[1].header == nil && screen.sections[1].footer == nil)
        let row = today.rows[0]
        #expect(row.id == "r1" && row.section == "today")
        #expect(row.title == "Maths" && row.subtitle == "Room 12" && row.detail == "8:00" && row.emoji == "📐")
        #expect(row.badge == TabScreen.Badge(text: "Moved", tone: .warning))
        #expect(row.url == URL(string: "https://school.example.org/a/1") && row.host == "school.example.org")
        #expect(row.actions.map(\.id) == ["read", "delete"])
        #expect(row.actions.map(\.isDestructive) == [false, true])
        #expect(row.actions.map(\.confirm) == [nil, "Delete it?"])
        #expect(row.leadingActions.map(\.id) == ["read"] && row.trailingActions.map(\.id) == ["delete"])
        let plain = today.rows[1]
        #expect(plain.subtitle == nil && plain.detail == nil && plain.emoji == nil && plain.badge == nil)
        #expect(plain.url == nil && plain.host == nil && plain.actions.isEmpty)
    }

    /// The host before a link opens is ASCII: a look-alike name shows as its punycode, never as the letters it imitates.
    @Test func aLinksHostShowsInASCII() throws {
        let row = TabScreen.Row(id: "r", section: "s", title: "t",
                                url: URL(string: "https://ex\u{0430}mple.com/login"), actions: [])
        let host = try #require(row.host)
        #expect(host.hasPrefix("xn--") && host != "example.com" && host.utf8.allSatisfy { $0 < 0x80 })
        let upper = TabScreen.Row(id: "r", section: "s", title: "t", url: URL(string: "https://School.Example.ORG/"),
                                  actions: [])
        #expect(upper.host == "school.example.org")
    }

    @Test func theTitleIsTheLabelWhenTheDocumentHasNone() {
        let doc = TabDocument(sections: [TabSection(id: "s", rows: [TabRow(id: "r", title: "T")])])
        #expect(TabScreen(doc, label: "Diary").title == "Diary")
    }

    @Test func aDocumentWithoutRowsIsEmptyEvenWithSections() {
        let doc = TabDocument(sections: [TabSection(id: "s", rows: [])])
        let screen = TabScreen(doc, label: "Diary")
        #expect(screen.isEmpty && screen.empty == nil)
        #expect(TabScreen(TabDocument(sections: []), label: "Diary").isEmpty)
    }

    @Test func everyToneSurvivesTheMapping() {
        let rows = TabTone.allCases.map { TabRow(id: $0.rawValue, title: "T", badge: TabBadge(text: "b", tone: $0)) }
        let screen = TabScreen(TabDocument(sections: [TabSection(id: "s", rows: rows)]), label: "L")
        #expect(screen.sections[0].rows.compactMap { $0.badge?.tone } == TabTone.allCases)
    }

    @Test func onlyAnHTTPSLinkMakesALinkRow() {
        func url(_ text: String) -> URL? {
            TabScreen(TabDocument(sections: [TabSection(id: "s", rows: [TabRow(id: "r", title: "T", url: text)])]),
                      label: "L").sections[0].rows[0].url
        }
        #expect(url("https://example.com/x") != nil)
        #expect(url("http://example.com/x") == nil)
        #expect(url("javascript:alert(1)") == nil)
        #expect(url("https:///path") == nil)
        #expect(url("familyhub://open?hub=x") == nil)
    }

    @Test func aModulesTextIsNeverMarkup() {
        // The screen holds the text as it is: Markdown, HTML and links stay characters (the view draws it verbatim).
        let text = "**bold** <b>x</b> [a](https://evil.example.com)"
        let doc = TabDocument(title: text, sections: [TabSection(id: "s", title: text, rows: [
            TabRow(id: "r", title: text, subtitle: text, detail: text, badge: TabBadge(text: text))])])
        let screen = TabScreen(doc, label: "L")
        #expect(screen.title == text && screen.sections[0].header == text)
        #expect(screen.sections[0].rows[0].title == text && screen.sections[0].rows[0].subtitle == text)
    }

    // MARK: On FakeHub's school tab

    private func ready(_ fake: FakeHub = FakeHub(scenario: .default, stepUpFresh: true),
                       scripted: ScriptedHub? = nil) async throws -> (TestApp, ModuleTabModel, FakeHub) {
        let app = await TestApp.make([fake], scripted: scripted.map { [$0] } ?? [])
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        await app.settle(scripted)
        let model = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "ru")
        return (app, model, fake)
    }

    private func row(_ model: ModuleTabModel, _ section: String, _ id: String) throws -> TabScreen.Row {
        try #require(model.screen?.row(section: section, row: id))
    }

    @Test func theFirstReadFillsTheScreen() async throws {
        let (_, model, _) = try await ready()
        #expect(model.document == nil && model.screen == nil)
        await model.load()
        let screen = try #require(model.screen)
        #expect(screen.title == "Diary")
        #expect(screen.sections.map(\.id) == ["today", "grades", "messages"])
        #expect(model.refreshAfter == 300)
        #expect(model.loadError == nil)
    }

    @Test func aReadAsksInTheAppsLanguage() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        _ = try row(model, "messages", "m1")
        #expect(await scripted.tabLanguages == ["ru"])
    }

    @Test func aRecentReadIsNotRepeatedUnlessForced() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        await model.load()
        #expect(await scripted.count("tab") == 1)
        await model.load(force: true)
        #expect(await scripted.count("tab") == 2)
    }

    @Test func anActionWithAQuestionWaitsForTheYes() async throws {
        let (app, model, _) = try await ready()
        await model.load()
        let message = try row(model, "messages", "m1")
        let delete = try #require(message.actions.first { $0.id == "delete" })
        model.choose(delete, on: message)
        // Nothing was sent: the document is as it was, and the question is waiting.
        #expect(model.confirming?.action.id == "delete" && model.confirming?.row.id == "m1")
        #expect(model.confirming?.action.confirm == "Удалить сообщение?")
        #expect(model.screen?.row(section: "messages", row: "m1") != nil)
        await model.confirm(try #require(model.confirming))
        #expect(model.confirming == nil)
        #expect(model.screen?.row(section: "messages", row: "m1") == nil)
        #expect(app.model.toast?.text == "Удалено")
        #expect(model.error == nil)
    }

    @Test func aCancelledQuestionSendsNothing() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (app, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        let message = try row(model, "messages", "m1")
        model.choose(try #require(message.actions.first { $0.id == "delete" }), on: message)
        model.confirming = nil
        #expect(await scripted.count("tabAction") == 0)
        #expect(app.model.toast == nil)
    }

    @Test func theYesSendsTheActionEvenOnceTheClosingDialogClearedTheQuestion() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        let message = try row(model, "messages", "m1")
        model.choose(try #require(message.actions.first { $0.id == "delete" }), on: message)
        let pending = try #require(model.confirming)
        // The dialog's binding clears the question as it closes, before the yes's task runs.
        model.confirming = nil
        await model.confirm(pending)
        #expect(await scripted.count("tabAction") == 1)
        #expect(await fake.receivedTabActions() == [TabActionRequest(section: "messages", row: "m1", action: "delete")])
        #expect(model.screen?.row(section: "messages", row: "m1") == nil)
    }

    @Test func anActionWithoutAQuestionRunsAtOnceAndTheAnswerReplacesTheDocument() async throws {
        let (app, model, _) = try await ready()
        await model.load()
        let message = try row(model, "messages", "m1")
        let read = try #require(message.actions.first { $0.id == "read" })
        await model.perform(read, on: message)
        let after = try row(model, "messages", "m1")
        #expect(after.badge == nil && !after.actions.contains { $0.id == "read" })
        #expect(app.model.toast?.text == "Отмечено прочитанным")
    }

    @Test func aRefusalShowsTheModulesSentenceAndReadsTheTabAgain() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (app, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        let message = try row(model, "messages", "m2")
        let archive = try #require(message.actions.first { $0.id == "archive" })
        await model.perform(archive, on: message)
        let error = try #require(model.error as? HubError)
        #expect(error.code == .actionRefused && error.status == 422)
        #expect(ErrorWords.text(for: error) == "Это действие в демо недоступно.")
        #expect(app.model.toast == nil)
        #expect(await scripted.count("tab") == 2)
        #expect(model.document != nil)
    }

    @Test func anActionOnARowThatIsGoneIsRefusedWithTheModulesWords() async throws {
        let (_, model, _) = try await ready()
        await model.load()
        let ghost = TabScreen.Row(id: "gone", section: "messages", title: "x", actions: [])
        let action = TabScreen.Action(id: "delete", title: "Delete", isDestructive: true, confirm: nil)
        await model.perform(action, on: ghost)
        #expect((model.error as? HubError)?.refusal == "Этого уже нет: обновите вкладку.")
    }

    @Test func aFailedActionKeepsTheDocumentAndSaysSo() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (app, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        await scripted.fail("tabAction", with: HubError(code: .upstream, status: 502, message: "down"))
        let message = try row(model, "messages", "m1")
        await model.perform(try #require(message.actions.first { $0.id == "read" }), on: message)
        #expect((model.error as? HubError)?.code == .upstream)
        #expect(model.screen?.row(section: "messages", row: "m1")?.badge != nil)
        #expect(app.model.toast == nil)
    }

    @Test func anActionWithoutADocumentInTheAnswerReadsTheTabAgain() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        await scripted.replyWithoutDocument()
        let message = try row(model, "messages", "m1")
        await model.perform(try #require(message.actions.first { $0.id == "read" }), on: message)
        #expect(await scripted.count("tab") == 2)
        #expect(model.error == nil)
    }

    @Test func aLinkRowShowsItsHostBeforeAnythingOpens() async throws {
        let (_, model, _) = try await ready()
        await model.load()
        model.tap(try row(model, "messages", "m2"))
        #expect(model.linking?.host == "school.example.org")
        #expect(model.linking?.url.absoluteString == "https://school.example.org/messages/42")
        model.linking = nil
        model.tap(try row(model, "today", "l1"))
        #expect(model.linking == nil)
    }

    // MARK: Failures

    @Test func aFirstReadThatFailsIsTheErrorState() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model, _) = try await ready(fake, scripted: scripted)
        await scripted.fail("tab", with: HubError(code: .upstream, status: 502, message: "down", module: "school"))
        await model.load()
        #expect(model.screen == nil && (model.loadError as? HubError)?.code == .upstream)
        await model.load()
        #expect(model.screen != nil && model.loadError == nil)
    }

    @Test func aDocumentTheAppCannotReadReplacesTheShownOneButAnErrorOfTheWayDoesNot() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model, _) = try await ready(fake, scripted: scripted)
        await model.load()
        await scripted.fail("tab", with: HubError.offline)
        await model.load(force: true)
        #expect(model.screen != nil && model.loadError == nil)
        await scripted.fail("tab", with: HubError(code: .upstream, status: 502, message: "slow"))
        await model.load(force: true)
        #expect(model.screen != nil && model.loadError == nil)
        await scripted.fail("tab", with: HubError.badAnswer(status: 200, "TabDocument"))
        await model.load(force: true)
        #expect(model.screen == nil && model.loadError != nil)
    }

    @Test func aModuleSwitchedOffDropsItsTabFromTheBar() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let (app, model, _) = try await ready(fake)
        let hub = try #require(app.model.active)
        await hub.refreshBadges()
        #expect(hub.moduleTabs?.contains { $0.id == "school" } == true)
        try await fake.setModuleEnabled(id: "school", enabled: false)
        await model.load()
        #expect((model.loadError as? HubError)?.code == .notFound || (model.loadError as? HubError)?.code == .moduleOff)
        #expect(hub.moduleTabs?.contains { $0.id == "school" } == false)
    }
}
