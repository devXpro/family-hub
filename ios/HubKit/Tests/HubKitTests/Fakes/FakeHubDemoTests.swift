import Foundation
@testable import HubKit
import Testing

/// FakeHub's demo scenario: the English family the app's "Try the demo" runs on.
@Suite("FakeHub: the demo scenario")
struct FakeHubDemoTests {
    /// A hub at a fixed time (Monday 14 December 2026, 10:00 UTC), as the demo's relative dates need.
    /// `confirm`: the hub takes device keys (the screenshots' launch), so the forms sealed to the iPhone are read.
    static func hub(stepUpFresh: Bool = true, confirm: Bool = false) -> FakeHub {
        let now = Date(timeIntervalSince1970: 1_797_242_400)
        return FakeHub(scenario: .demo, conditions: FakeHub.Conditions(confirm: confirm), stepUpFresh: stepUpFresh,
                       origin: FakeHub.demoOrigin, now: { now })
    }

    static func json<T: Encodable>(_ value: T) throws -> String {
        String(decoding: try JSONEncoder().encode(value), as: UTF8.self)
    }

    static func hasCyrillic(_ text: String) -> Bool {
        text.unicodeScalars.contains { (0x0400...0x04FF).contains($0.value) }
    }

    /// The services the demo family runs, in the order the app lists them.
    static let services = ["reminders", "school", "photos", "notes", "bank", "chats", "kindergarten", "car", "pets",
                           "weather", "shopping", "passwords"]

    @Test func aliceOwnsOurFamilyAndIsTheSuperadmin() async throws {
        let hub = Self.hub()
        let me = try await hub.me()
        #expect(me.person.name == FakeHub.demoViewer.name && me.person.id == FakeHub.demoViewer.id)
        #expect(me.account.name == FakeHub.demoViewer.family)
        #expect(me.person.role == .owner && me.person.superadmin)
        let account = try await hub.account()
        #expect(account.members.map(\.name) == ["Alice", "Bob", "Bella", "Riley", "Dana"])
        #expect(account.members.map(\.role) == [.owner, .owner, .member, .member, .member])
        #expect(account.invites.map(\.name) == ["Jordan"])
        #expect(account.modules.map(\.id) == Self.services)
        let families = try await hub.adminAccounts()
        #expect(families.map(\.name) == ["Our Family", "Hilltop Family", "Riverside Family"])
    }

    @Test func theDemoOriginIsAnExampleAddress() {
        #expect(FakeHub.demoOrigin.host == "hub.example.com")
    }

    @Test func noWordTheAppDrawsIsRussian() async throws {
        let hub = Self.hub(confirm: true)
        var texts = [
            try Self.json(try await hub.account()), try Self.json(try await hub.adminModules()),
            try Self.json(try await hub.adminAccounts()), try Self.json(try await hub.connections()),
            try Self.json(try await hub.notifySettings()), try Self.json(try await hub.allowlist()),
            try Self.json(try await hub.accountAudit(before: nil, limit: 50)),
            try Self.json(try await hub.adminAudit(before: nil, limit: 50)),
        ]
        for id in Self.services where id != "photos" && id != "notes" {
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
        #expect(tabs.map(\.0) == ["reminders", "school", "bank", "chats", "kindergarten", "car", "pets", "weather", "shopping",
                                  "passwords"])
        #expect(tabs.map(\.1) == ["Reminders", "Diary", "Bank", "Chats", "Kindergarten", "Car", "Pets", "Weather",
                                  "Shopping list", "Passwords"])

        let reminders = try await hub.tab(moduleID: "reminders", language: "en")
        #expect(reminders.sections.map(\.title) == ["Today", "Later"])
        let rows = reminders.sections.flatMap(\.rows)
        #expect(rows.count == 5 && rows.contains { $0.page } && rows.contains { !$0.page })
        #expect(rows.first { $0.id == "t1" }?.people.map(\.name) == ["You", "Bella"])
        // The viewer's circle shows her own initial, not the first letter of "You".
        #expect(rows.first { $0.id == "t1" }?.people.map(\.displayInitial) == ["A", "B"])
        // The hub's colours by the family's order: Alice, Bob, Bella, Riley, Dana joined in that order.
        #expect(rows.first { $0.id == "t1" }?.people.map(\.color) == [1, 2])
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
        #expect(later.detail == "\(expected), 19:00" && later.subtitle == nil)
        #expect(rows.first { $0.id == "t1" }?.detail == "18:30")
    }

    @Test func theDatesInAnotherLanguageFollowAModulesStyle() throws {
        // A Saturday in December, as a module writes it: the weekday capitalised, no dot after the month.
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = Calendar.current.timeZone
        let date = try #require(calendar.date(from: DateComponents(year: 2026, month: 12, day: 19, hour: 19)))
        let russian = Locale(identifier: "ru")
        #expect(FakeData.demoDateFormatter("EEE, d MMM", locale: russian).string(from: date) == "Сб, 19 дек")
        #expect(FakeData.demoDateFormatter("d MMM", locale: russian).string(from: date) == "19 дек")
        #expect(FakeData.demoDateFormatter("EEE, d MMM").string(from: date) == "Sat, 19 Dec", "English as written")
    }

    @Test func aRowsPageIsReadAndTheFormAddsAReminder() async throws {
        let hub = Self.hub()
        let page = try await hub.tabPage(moduleID: "reminders", language: "en", section: "today", row: "t1")
        #expect(page.title == "Check Bella's homework" && page.edit?.form == "task")

        let opener = TabActionRequest.document("add")
        let form = try await hub.form(moduleID: "reminders", formID: "task", language: "en", opener: opener)
        let people = try #require(form.fields.first { $0.key == "people" }?.options)
        #expect(people.map(\.label) == ["You", "Bob", "Bella", "Riley", "Dana"])
        let done = try await hub.submitForm(
            moduleID: "reminders", formID: "task", language: "en",
            FormRequest(values: ["emoji": "🧺", "title": "Fold the laundry", "text": "", "people": "alice,bob",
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
        #expect(modules.map(\.id) == Self.services)
        #expect(modules.allSatisfy { $0.state == .running })
        // Recipes is known and allowlisted, but not deployed: "Add a module" can install it.
        let recipes = try await hub.plan(PlanRequest(repo: "github.com/example/recipes-module", ref: "main"))
        #expect(recipes.allowed && recipes.manifest.name == "Recipes" && recipes.problems.isEmpty)
    }

    @Test func everyServiceIsOnForOurFamilyAndHasItsOwnIcon() async throws {
        let hub = Self.hub()
        let cards = try await hub.account().modules
        #expect(cards.map(\.id) == Self.services && cards.allSatisfy { $0.enabled && $0.healthy })
        let icons = try await hub.moduleIcons()
        #expect(Set(icons.keys) == Set(Self.services))
        #expect(Set(icons.values).count == Self.services.count, "every icon is its own picture")
        for (id, hash) in icons {
            let png = try await hub.moduleIcon(id: id, hash: hash)
            #expect(png.prefix(8) == Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]), "\(id) is a PNG")
        }
        let modules = try await hub.adminModules()
        for m in modules where m.id != "notes" {
            #expect(m.tag != nil, "\(m.id) has a release tag")
        }
        let allowed = try await hub.allowlist()
        for m in modules { #expect(allowed.patterns.contains { $0.hasPrefix(m.repo) }, "\(m.id) is allowlisted") }
    }

    @Test func onlyRemindersAndTheDiaryAreOnTheBarAtFirst() async throws {
        let hub = Self.hub()
        let pins = try await hub.tabPins()
        #expect(pins.filter(\.pinned).map(\.id) == ["reminders", "school"])
        #expect(pins.map(\.id).count == 10)
    }

    @Test func eachNewServiceHasATabWithBelievableRows() async throws {
        let hub = Self.hub()
        func rows(_ id: String) async throws -> (titles: [String], doc: TabDocument) {
            let doc = try await hub.tab(moduleID: id, language: "en")
            return (doc.sections.flatMap(\.rows).map(\.title), doc)
        }
        let bank = try await rows("bank")
        #expect(bank.titles.first == "$1,284.50" && bank.doc.sections.map(\.title) == ["Family card", "Latest payments"])
        let chats = try await rows("chats")
        #expect(chats.titles == ["Grandma", "Class 3B parents", "Bob", "Dana"])
        #expect(chats.doc.sections.flatMap(\.rows).allSatisfy { $0.badge?.text == "New" })
        let kindergarten = try await rows("kindergarten")
        #expect(kindergarten.doc.sections.map(\.title) == ["Today's menu", "From the teacher", "Absences"])
        #expect(Array(kindergarten.titles.prefix(3)) == ["Breakfast", "Lunch", "Snack"])
        let car = try await rows("car")
        #expect(car.titles.first == "Insurance renews in 12 days")
        #expect(car.doc.sections.flatMap(\.rows).first?.badge?.tone == .warning)
        let pets = try await rows("pets")
        #expect(pets.doc.sections.map(\.title) == ["Max, dog", "Luna, cat"])
        #expect(pets.titles.contains("Vet visit") && pets.titles.contains("Rabies vaccination due"))
        let vet = try #require(pets.doc.sections.flatMap(\.rows).first { $0.title == "Vet visit" })
        // 14 December 2026 is a Monday: three days on is a Thursday, at 10:30.
        #expect(vet.detail?.hasSuffix("10:30") == true)
        let weather = try await rows("weather")
        #expect(weather.doc.sections.map(\.title) == ["Today", "Next days"] && weather.titles.count == 5)
        let shopping = try await rows("shopping")
        #expect(shopping.titles.count == 5)
        for text in [bank, chats, kindergarten, car, pets, weather, shopping].map({ try? Self.json($0.doc) }) {
            #expect(!Self.hasCyrillic(text ?? ""))
        }
    }

    @Test func thePasswordsTabUsesLeadsPreviewsATapAndPages() async throws {
        let hub = Self.hub()
        let doc = try await hub.tab(moduleID: "passwords", language: "en")
        #expect(doc.sections.map(\.id) == ["connections", "logins", "activity"])
        let connections = doc.sections[0].rows
        #expect(connections[0].lead?.drawable == .symbol("laptopcomputer", tone: .neutral, status: false))
        #expect(connections[0].page && connections[0].badge?.tone == .success)
        #expect(connections[1].tap == "pair" && connections[1].lead?.tone == .accent && !connections[1].page)
        #expect(doc.actions.map(\.id) == ["add"] && doc.actions[0].icon == "plus" && doc.actions[0].form == "add")
        #expect(connections[1].actions.first?.form == "pair")
        let logins = doc.sections[1]
        #expect(logins.rows.count == 8 && logins.previewRows?.count == 4)
        #expect(logins.rows.allSatisfy { $0.actions.contains { $0.id == "edit" && $0.form == "edit" } })
        #expect(logins.rows.allSatisfy { if case .monogram = $0.lead?.drawable { $0.page } else { false } })
        let activity = doc.sections[2]
        #expect(activity.previewRows?.count == 3 && activity.footer != nil)
        #expect(activity.rows.allSatisfy { if case .symbol(_, _, true) = $0.lead?.drawable { true } else { false } })

        let page = try await hub.tabPage(moduleID: "passwords", language: "en", section: "logins", row: "l1")
        #expect(page.title == "greenmarket.example" && page.lead?.monogram == "g")
        #expect(page.blocks.first?.facts.count == 2 && page.actions.last?.style == .destructive)
        #expect(page.edit?.form == "edit" && !page.actions.contains { $0.id == "edit" })
        let computer = try await hub.tabPage(moduleID: "passwords", language: "en", section: "connections", row: "c1")
        #expect(computer.blocks.first?.facts.count == 3 && computer.actions.map(\.icon) == ["reset", "disconnect"])

        // The demo takes no device keys: the forms sealed to the iPhone and the pairing answer in words.
        for (form, opener) in [("pair", TabActionRequest(section: "connections", row: "pair", action: "pair")),
                               ("add", TabActionRequest(section: "", row: "", action: "add")),
                               ("edit", TabActionRequest(section: "logins", row: "l2", action: "edit"))] {
            await #expect(throws: HubError.self) {
                try await hub.form(moduleID: "passwords", formID: form, language: "en", opener: opener)
            }
        }
        // The page's destructive action drops the row, and its page is gone.
        _ = try await hub.tabAction(moduleID: "passwords", language: "en",
                                    TabActionRequest(section: "logins", row: "l1", action: "delete"))
        await #expect(throws: HubError.self) {
            try await hub.tabPage(moduleID: "passwords", language: "en", section: "logins", row: "l1")
        }
        await #expect(throws: HubError.self) {
            try await hub.tabPage(moduleID: "passwords", language: "en", section: "activity", row: "a1")
        }
    }

    @Test func aShoppingItemIsDoneAndLeavesTheList() async throws {
        let hub = Self.hub()
        let done = try await hub.tabAction(moduleID: "shopping", language: "en",
                                           TabActionRequest(section: "list", row: "s1", action: "done"))
        #expect(done.toast == "Done")
        let titles = try #require(done.document).sections.flatMap(\.rows).map(\.title)
        #expect(titles.count == 4 && !titles.contains("Milk"))
    }

    @Test func theNewServicesAreOnTheNotificationsScreen() async throws {
        let hub = Self.hub()
        let modules = try await hub.notifySettings().modules
        #expect(modules.map(\.id) == Self.services)
        #expect(modules.first { $0.id == "car" }?.declares(.call) == true)
        #expect(modules.first { $0.id == "bank" }?.declares(.call) == false)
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

@Suite struct FakeHubDemoPasswordFormsTests {
    /// The demo's hub with confirmations on (the screenshots' launch): a vault's forms, the edit form's text prefilled.
    @Test func theFormsAreAVaultsAndEditPrefillsTheText() async throws {
        let hub = FakeHubDemoTests.hub(confirm: true)
        let add = try await hub.form(moduleID: "passwords", formID: "add", language: "en",
                                     opener: TabActionRequest(section: "", row: "", action: "add"))
        #expect(add.fields.map(\.key) == ["site", "login", "password", "alias", "hint"])
        #expect(add.fields.filter(\.sealsToDevice).map(\.key) == ["login", "password"])
        let edit = try await hub.form(moduleID: "passwords", formID: "edit", language: "en",
                                      opener: TabActionRequest(section: "logins", row: "l2", action: "edit"))
        #expect(edit.title.text("en") == "Change login" && edit.bundle == nil)
        #expect(edit.fields.first { $0.key == "site" }?.value == "library.example")
        #expect(edit.fields.first { $0.key == "alias" }?.value == "library.example")
        let pair = try await hub.form(moduleID: "passwords", formID: "pair", language: "en",
                                      opener: TabActionRequest(section: "connections", row: "pair", action: "pair"))
        #expect(pair.scanLayoutField?.key == "code")
    }

    /// A reminder only for the viewer carries no people; a shared one names everyone.
    @Test func aRemindersOwnOnlyRowHasNoPeople() async throws {
        let hub = FakeHubDemoTests.hub()
        let doc = try await hub.tab(moduleID: "reminders", language: "en")
        let rows = doc.sections.flatMap(\.rows)
        #expect(rows.first { $0.id == "t2" }?.people.isEmpty == true)
        #expect(rows.first { $0.id == "t1" }?.people.count == 2)
    }
}
