import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The module tabs of the bar: which modules have one, their labels and symbols, the leftmost-tab rule and
/// `openModule`.
@Suite("Module tabs: the tab bar")
@MainActor
struct ModuleTabListTests {
    private func module(_ id: String, name: String = "", enabled: Bool = true, tab: ModuleTab? = nil) -> AccountModule {
        AccountModule(id: id, name: name.isEmpty ? id.capitalized : name, description: "", enabled: enabled,
                      configured: true, healthy: true, mcpURL: "https://hub.example.org/mcp/\(id)", tab: tab)
    }

    // MARK: The list

    @Test func theTabsFollowTheAccountsOrderAndSkipWhatHasNone() {
        let modules = [
            module("notes", tab: ModuleTab(title: ["en": "Notes"], icon: "list")),
            module("photos"),
            module("diary", tab: ModuleTab(title: ["en": "Diary"], icon: "school")),
            module("garage", enabled: false, tab: ModuleTab(title: ["en": "Garage"], icon: "car")),
        ]
        let tabs = ModuleTabItem.list(modules, language: "en")
        #expect(tabs.map(\.id) == ["notes", "diary"])
        #expect(tabs.map(\.label) == ["Notes", "Diary"])
        #expect(tabs.map(\.symbol) == ["list.bullet", "graduationcap"])
    }

    @Test func theLabelIsInTheAppsLanguageElseEnglish() {
        let tab = ModuleTab(title: ["en": "Diary", "ru": "Дневник", "pt-BR": "Diário"], icon: "school")
        let modules = [module("diary", tab: tab)]
        #expect(ModuleTabItem.list(modules, language: "ru").first?.label == "Дневник")
        #expect(ModuleTabItem.list(modules, language: "pt-BR").first?.label == "Diário")
        #expect(ModuleTabItem.list(modules, language: "de").first?.label == "Diary")
        #expect(ModuleTabItem.list(modules, language: "zh-Hans").first?.label == "Diary")
    }

    @Test func aTabWithoutAnyWordsTakesTheModulesName() {
        let modules = [module("diary", name: "School diary", tab: ModuleTab(title: [:], icon: "school"))]
        #expect(ModuleTabItem.list(modules, language: "en").first?.label == "School diary")
    }

    @Test func everyIconHasASymbolAndAnUnknownOneAGenericOne() {
        for name in TabIcons.names {
            let tabs = ModuleTabItem.list([module("m", tab: ModuleTab(title: ["en": "M"], icon: name))], language: "en")
            #expect(tabs.first?.symbol == TabIcons.sfSymbol(name), "\(name)")
        }
        let unknown = ModuleTabItem.list([module("m", tab: ModuleTab(title: ["en": "M"], icon: "spaceship"))],
                                         language: "en")
        #expect(unknown.first?.symbol == ModuleTabItem.unknownSymbol)
    }

    // MARK: On a fake hub

    /// The default hub has one tab (`school`); this adds the `hello` module's, behind it.
    private func addSecondTab(to fake: FakeHub) async throws {
        _ = try await fake.setVisibility(moduleID: "hello", Visibility(all: true))
        try await fake.setModuleEnabled(id: "hello", enabled: true)
    }

    private func ready(_ hubs: [FakeHub] = [FakeHub(scenario: .default, stepUpFresh: true)]) async throws
        -> (TestApp, ActiveHub) {
        let app = await TestApp.make(hubs)
        return (app, try #require(app.model.active))
    }

    @Test func theAppOpensOnTheLeftmostTabOnceItKnowsThem() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        await scripted.hold("account")
        let app = await TestApp.make([fake], scripted: [scripted], seeded: false)
        await app.model.seedFake(fake, at: Date())
        app.model.restartFromSavedHubs()
        let start = Task { await app.model.start() }
        #expect(await eventually { await scripted.waitingAtGate("account") == 1 })
        let hub = try #require(app.model.active)
        #expect(hub.isOpening, "nothing is on show while the tab bar is not known")
        await scripted.release("account")
        await start.value
        #expect(hub.state == .ready && !hub.isOpening)
        let tabs = try #require(hub.moduleTabs)
        #expect(!tabs.isEmpty)
        #expect(app.model.tab == .module(tabs[0].id))
        #expect(app.model.leftmostTab == .module(tabs[0].id))
    }

    @Test func aTabTheCoordinatorChoseBeforeTheTabsLoadedStays() async throws {
        let (app, hub) = try await ready()
        app.model.tab = .family
        await hub.refreshBadges()
        #expect(app.model.tab == .family)
    }

    @Test func withoutModuleTabsTheLeftmostIsServices() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let (app, hub) = try await ready([fake])
        for tab in ["school", "hello"] { try? await fake.setModuleEnabled(id: tab, enabled: false) }
        await hub.refreshBadges()
        #expect(hub.moduleTabs == [])
        #expect(app.model.tab == .services)
        #expect(app.model.leftmostTab == .services)
    }

    @Test func aTabWhoseModuleWentAwayDisappearsAndTheSelectionMovesToTheLeftmost() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        try await addSecondTab(to: fake)
        let (app, hub) = try await ready([fake])
        await hub.refreshBadges()
        let tabs = try #require(hub.moduleTabs)
        try #require(tabs.count >= 2)
        let last = try #require(tabs.last)
        app.model.tab = .module(last.id)
        try await fake.setModuleEnabled(id: last.id, enabled: false)
        await hub.refreshBadges()
        #expect(hub.moduleTabs?.contains { $0.id == last.id } == false)
        #expect(app.model.tab == .module(tabs[0].id))
    }

    @Test func aTabThatStaysIsNotLeftWhenOthersChange() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        try await addSecondTab(to: fake)
        let (app, hub) = try await ready([fake])
        await hub.refreshBadges()
        let tabs = try #require(hub.moduleTabs)
        try #require(tabs.count >= 2)
        app.model.tab = .module(tabs[1].id)
        try await fake.setModuleEnabled(id: tabs[0].id, enabled: false)
        await hub.refreshBadges()
        #expect(app.model.tab == .module(tabs[1].id))
    }

    @Test func aTabWhoseModuleWentAwayWhileSelectedFallsBackToServicesWhenNoTabIsLeft() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let (app, hub) = try await ready([fake])
        await hub.refreshBadges()
        let tabs = try #require(hub.moduleTabs)
        app.model.tab = .module(tabs[0].id)
        for t in tabs { try await fake.setModuleEnabled(id: t.id, enabled: false) }
        await hub.refreshBadges()
        #expect(app.model.tab == .services)
    }

    @Test func switchingHubsOpensTheNewHubsLeftmostTab() async throws {
        let first = FakeHub(scenario: .default, stepUpFresh: true, origin: TestOrigins.main)
        let second = FakeHub(scenario: .member, origin: TestOrigins.second)
        let (app, hub) = try await ready([first, second])
        await hub.refreshBadges()
        app.model.tab = .family
        let other = try #require(app.model.hubs.first { $0.origin == TestOrigins.second })
        await app.model.activate(other)
        let next = try #require(app.model.active)
        #expect(next.origin == TestOrigins.second)
        await next.refreshBadges()
        let expected = next.moduleTabs?.first.map { AppTab.module($0.id) } ?? .services
        #expect(app.model.tab == expected)
    }

    // MARK: openModule

    @Test func openModuleSelectsTheModulesTab() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        try await addSecondTab(to: fake)
        let (app, hub) = try await ready([fake])
        await hub.refreshBadges()
        let tabs = try #require(hub.moduleTabs)
        let id = try #require(tabs.last?.id)
        app.model.tab = .family
        app.model.openModule(id)
        #expect(app.model.tab == .module(id))
        #expect(app.model.opensService == nil)
    }

    @Test func openModuleForAModuleWithoutATabOpensItsCardInServices() async throws {
        let (app, hub) = try await ready()
        await hub.refreshBadges()
        app.model.tab = .family
        app.model.openModule("photos")
        #expect(app.model.tab == .services)
        #expect(app.model.opensService == "photos")
    }
}
