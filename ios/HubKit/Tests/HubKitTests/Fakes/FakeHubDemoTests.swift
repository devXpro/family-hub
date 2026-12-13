import Foundation
@testable import HubKit
import Testing

/// FakeHub's demo scenario: the English family the app's "Try the demo" runs on.
@Suite("FakeHub: the demo scenario")
struct FakeHubDemoTests {
    /// A hub at a fixed time (Monday 14 December 2026, 10:00 UTC), as the demo's relative dates need.
    static func hub(stepUpFresh: Bool = true) -> FakeHub {
        let now = Date(timeIntervalSince1970: 1_797_242_400)
        return FakeHub(scenario: .demo, stepUpFresh: stepUpFresh, origin: FakeHub.demoOrigin, now: { now })
    }

    static func json<T: Encodable>(_ value: T) throws -> String {
        String(decoding: try JSONEncoder().encode(value), as: UTF8.self)
    }

    static func hasCyrillic(_ text: String) -> Bool {
        text.unicodeScalars.contains { (0x0400...0x04FF).contains($0.value) }
    }

    @Test func aliceOwnsOurFamilyAndIsTheSuperadmin() async throws {
        let hub = Self.hub()
        let me = try await hub.me()
        #expect(me.person.name == FakeHub.demoViewer.name && me.person.id == FakeHub.demoViewer.id)
        #expect(me.account.name == FakeHub.demoViewer.family)
        #expect(me.person.role == .owner && me.person.superadmin)
        let account = try await hub.account()
        #expect(account.members.map(\.name) == ["Alice", "Sam", "Bella", "Riley", "Dana"])
        #expect(account.members.map(\.role) == [.owner, .owner, .member, .member, .member])
        #expect(account.invites.map(\.name) == ["Jordan"])
        #expect(account.modules.map(\.id) == ["reminders", "school", "photos", "notes"])
        let families = try await hub.adminAccounts()
        #expect(families.map(\.name) == ["Our Family", "Hilltop Family", "Riverside Family"])
    }

    @Test func theDemoOriginIsAnExampleAddress() {
        #expect(FakeHub.demoOrigin.host == "hub.example.com")
    }

    @Test func noWordTheAppDrawsIsRussian() async throws {
        let hub = Self.hub()
        var texts = [
            try Self.json(try await hub.account()), try Self.json(try await hub.adminModules()),
            try Self.json(try await hub.adminAccounts()), try Self.json(try await hub.connections()),
            try Self.json(try await hub.notifySettings()), try Self.json(try await hub.allowlist()),
            try Self.json(try await hub.accountAudit(before: nil, limit: 50)),
            try Self.json(try await hub.adminAudit(before: nil, limit: 50)),
        ]
        for id in ["reminders", "school"] {
            let doc = try await hub.tab(moduleID: id, language: "en")
            texts.append(try Self.json(doc))
            texts.append(try Self.json(doc.actions))
            for form in Set(doc.actions.compactMap(\.form)) {
                let opener = TabActionRequest.document(try #require(doc.actions.first { $0.form == form }).id)
                texts.append(try Self.json(try await hub.form(moduleID: id, formID: form, language: "en", opener: opener)))
            }
        }
        for repo in ["weather-module", "pets-module", "something-else"] {
            texts.append(try Self.json(try await hub.plan(PlanRequest(repo: "github.com/example/\(repo)", ref: "main"))))
        }
        for text in texts { #expect(!Self.hasCyrillic(text), "\(text.prefix(80))") }
    }

    @Test func theRemindersTabHasPeopleChipsAndPagesAndTheDiaryTheOtherTab() async throws {
        let hub = Self.hub()
        let tabs = try await hub.account().modules.compactMap { m in m.tab.map { (m.id, $0.title["en"]) } }
        #expect(tabs.map(\.0) == ["reminders", "school"] && tabs.map(\.1) == ["Reminders", "Diary"])

        let reminders = try await hub.tab(moduleID: "reminders", language: "en")
        #expect(reminders.sections.map(\.title) == ["Today", "Later"])
        let rows = reminders.sections.flatMap(\.rows)
        #expect(rows.count == 5 && rows.contains { $0.page } && rows.contains { !$0.page })
        #expect(rows.first { $0.id == "t1" }?.people.map(\.name) == ["You", "Bella"])
        #expect(rows.first { $0.id == "t5" }?.people.count == 4)
        #expect(reminders.actions.map(\.id) == ["add"] && reminders.actions.first?.icon == "plus")

        let diary = try await hub.tab(moduleID: "school", language: "en")
        #expect(diary.sections.map(\.title) == ["Today", "New grades", "Messages"])
        #expect(diary.actions.map(\.id) == ["add_note", "portal_login"])
    }

    @Test func theTasksAreDatedFromTheHubsClock() async throws {
        let hub = Self.hub()
        let rows = try await hub.tab(moduleID: "reminders", language: "en").sections.flatMap(\.rows)
        // 14 December 2026 is a Monday; the later rows say their day, in the device's time zone.
        let later = try #require(rows.first { $0.id == "t4" })
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "EEE, d MMM"
        let expected = formatter.string(from: Date(timeIntervalSince1970: 1_797_242_400).addingTimeInterval(3 * 86400))
        #expect(later.subtitle == "· \(expected)")
        #expect(rows.first { $0.id == "t1" }?.detail == "18:30")
    }

    @Test func aRowsPageIsReadAndTheFormAddsAReminder() async throws {
        let hub = Self.hub()
        let page = try await hub.tabPage(moduleID: "reminders", language: "en", section: "today", row: "t1")
        #expect(page.title == "Check Bella's homework" && page.edit?.form == "task")

        let opener = TabActionRequest.document("add")
        let form = try await hub.form(moduleID: "reminders", formID: "task", language: "en", opener: opener)
        let people = try #require(form.fields.first { $0.key == "people" }?.options)
        #expect(people.map(\.label) == ["You", "Sam", "Bella", "Riley", "Dana"])
        let done = try await hub.submitForm(
            moduleID: "reminders", formID: "task", language: "en",
            FormRequest(values: ["emoji": "🧺", "title": "Fold the laundry", "text": "", "people": "alice,sam",
                                 "when": "2026-12-20T09:00:00+00:00", "alert": "none", "repeat": "none"], opener: opener))
        #expect(done.toast == "Added")
        let titles = try #require(done.document).sections.flatMap(\.rows).map(\.title)
        #expect(titles.contains("Fold the laundry") && titles.count == 6)
    }

    @Test func aDiaryMessageIsMarkedReadAndDeletedInEnglish() async throws {
        let hub = Self.hub()
        let read = try await hub.tabAction(moduleID: "school", language: "en",
                                           TabActionRequest(section: "messages", row: "m1", action: "read"))
        #expect(read.toast == "Marked as read")
        let gone = try await hub.tabAction(moduleID: "school", language: "en",
                                           TabActionRequest(section: "messages", row: "m2", action: "delete"))
        #expect(gone.toast == "Deleted")
        let again = await #expect(throws: HubError.self) {
            try await hub.tabAction(moduleID: "school", language: "en",
                                    TabActionRequest(section: "messages", row: "m2", action: "delete"))
        }
        #expect(again?.message == "This is gone: reload the tab.")
    }

    @Test func theAdminCanPlanAnInstallAndSeesAnUpdate() async throws {
        let hub = Self.hub()
        let plan = try await hub.plan(PlanRequest(repo: "github.com/example/weather-module", ref: "main"))
        #expect(plan.allowed && plan.manifest.name == "Weather" && plan.problems.isEmpty)
        let release = try await hub.release(moduleID: "school", refresh: false)
        #expect(release.update && release.latest?.tag == "v1.5.0")
        let modules = try await hub.adminModules()
        #expect(modules.map(\.id) == ["reminders", "school", "photos", "notes", "recipes"])
        #expect(modules.first { $0.id == "recipes" }?.state == .stopped)
    }

    @Test func aPersonalNotebookIsNotConnectedForAliceYet() async throws {
        let hub = Self.hub()
        let setup = try await hub.setup(moduleID: "notes")
        #expect(!setup.configured && setup.step == "login")
        #expect(setup.note?.text("en").contains("demo") == true)
    }

    @Test func theOtherScenariosKeepTheirMockModules() async throws {
        // The catalogue switch must not change a mock hub: the school diary is still the web mocks' Russian sample.
        let hub = FakeHub()
        let doc = try await hub.tab(moduleID: "school", language: "en")
        #expect(Self.hasCyrillic(doc.sections.first?.title ?? ""))
        #expect(Self.hasCyrillic(try await hub.account().modules.first?.name ?? ""))
    }
}
