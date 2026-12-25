import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The tab bar's pins: which tabs the bar holds (on a hub with pins and on one without), where a module opens from a
/// notification, the "Show in tab bar" switch and the connect section's summary.
@Suite("Tab pins")
@MainActor
struct TabPinTests {
    private func module(_ id: String, pinned: Bool? = nil, tab: Bool = true, enabled: Bool = true) -> AccountModule {
        AccountModule(id: id, name: id.capitalized, description: "", enabled: enabled, configured: true, healthy: true,
                      mcpURL: "https://hub.example.org/mcp/\(id)",
                      tab: tab ? ModuleTab(title: ["en": id.capitalized], icon: "list", pinned: pinned) : nil)
    }

    // MARK: The list and the bar

    @Test func withoutPinsEveryTabIsInTheBar() {
        let items = ModuleTabItem.list([module("notes"), module("diary", pinned: false), module("photos", tab: false)],
                                       language: "en")
        #expect(items.map(\.id) == ["notes", "diary"])
        #expect(items.allSatisfy { $0.pinned }, "an older hub's pins mean nothing")
        #expect(ModuleTabItem.bar(items).map(\.id) == ["notes", "diary"])
    }

    @Test func withPinsOnlyThePinnedOnesAreInTheBar() {
        let modules = [module("notes", pinned: true), module("diary", pinned: false), module("garage"),
                       module("photos", tab: false), module("old", pinned: true, enabled: false)]
        let items = ModuleTabItem.list(modules, language: "en", pins: true)
        #expect(items.map(\.id) == ["notes", "diary", "garage"], "every module with a tab, pinned or not")
        #expect(items.map(\.pinned) == [true, false, false], "a pin the hub did not send is off")
        #expect(ModuleTabItem.bar(items).map(\.id) == ["notes"])
    }

    // MARK: Where a module opens

    @Test func aModuleOpensInItsTabItsScreenOrItsServicePage() {
        let items = ModuleTabItem.list([module("notes", pinned: true), module("diary", pinned: false)], language: "en",
                                       pins: true)
        #expect(ModuleTabItem.destination(for: "notes", in: items) == .tab("notes"))
        #expect(ModuleTabItem.destination(for: "diary", in: items) == .screen("diary"))
        #expect(ModuleTabItem.destination(for: "photos", in: items) == .service("photos"), "no tab at all")
        #expect(ModuleTabItem.destination(for: "notes", in: nil) == .service("notes"), "the account is not read yet")
    }

    // MARK: On a fake hub

    private func ready(_ mode: FakeHub.TabPinMode, scripted: Bool = false) async throws
        -> (TestApp, ActiveHub, FakeHub, ScriptedHub) {
        let fake = FakeHub(scenario: .default, conditions: .init(tabPins: mode), stepUpFresh: true,
                           origin: TestOrigins.main)
        let script = ScriptedHub(fake)
        let app = await TestApp.make([fake], scripted: scripted ? [script] : [])
        let hub = try #require(app.model.active)
        await hub.refreshBadges()
        return (app, hub, fake, script)
    }

    @Test func aHubWithPinsStartsWithAnEmptyBarWhenNothingIsPinned() async throws {
        let (app, hub, _, _) = try await ready(.startsOff)
        #expect(hub.hasTabPins)
        #expect(hub.moduleTabs == [])
        #expect(hub.moduleScreens?.map(\.id) == ["school"])
        #expect(app.model.tab == .services && app.model.leftmostTab == .services)
    }

    @Test func aModuleIsNamedAsItsTabWhereverItIsListed() async throws {
        let (_, hub, _, _) = try await ready(.startsOff)
        let label = try #require(hub.moduleScreens?.first { $0.id == "school" }?.label)
        #expect(label != "Школьный дневник", "the tab's title, not the manifest's name")
        #expect(hub.moduleName("school", fallback: "Школьный дневник") == label)
        #expect(hub.moduleName("photos", fallback: "Фотоальбом") == "Фотоальбом", "no tab: the name it came with")
    }

    @Test func aHubWithoutPinsKeepsEveryTabInTheBar() async throws {
        let (app, hub, _, _) = try await ready(.unsupported)
        #expect(!hub.hasTabPins)
        #expect(hub.moduleTabs?.map(\.id) == ["school"])
        #expect(app.model.tab == .module("school"))
    }

    @Test func aPinnedTabIsInTheBarAndOpensAsATab() async throws {
        let (app, hub, _, _) = try await ready(.startsOn)
        #expect(hub.moduleTabs?.map(\.id) == ["school"])
        app.model.tab = .family
        app.model.openModule("school")
        #expect(app.model.tab == .module("school"))
        #expect(app.model.opensScreen == nil && app.model.opensService == nil)
    }

    @Test func anUnpinnedTabOpensItsScreenInServices() async throws {
        let (app, _, _, _) = try await ready(.startsOff)
        app.model.tab = .family
        app.model.openModule("school")
        #expect(app.model.tab == .services)
        #expect(app.model.opensScreen == "school")
        #expect(app.model.opensService == nil)
    }

    @Test func aModuleWithoutATabStillOpensItsServicePage() async throws {
        let (app, _, _, _) = try await ready(.startsOff)
        app.model.openModule("photos")
        #expect(app.model.tab == .services)
        #expect(app.model.opensService == "photos" && app.model.opensScreen == nil)
    }

    @Test func aTappedNotificationOfAnUnpinnedTabOpensItsScreen() async throws {
        let fake = FakeHub(scenario: .default, conditions: .init(tabPins: .startsOff), stepUpFresh: true,
                           origin: TestOrigins.main)
        let app = await PushFlowTests.make([fake], decision: .allowed)
        let hub = try #require(app.model.active)
        await hub.refreshBadges()
        app.model.tab = .family
        await app.model.push.openNotification(try PushFlowTests.alert(app, on: fake, module: "school"))
        #expect(app.model.tab == .services)
        #expect(app.model.opensScreen == "school")
        #expect(app.opened.urls.isEmpty)
    }

    @Test func aNotificationLinkStillShowsItsHostFirst() async throws {
        let fake = FakeHub(scenario: .default, conditions: .init(tabPins: .startsOff), stepUpFresh: true,
                           origin: TestOrigins.main)
        let app = await PushFlowTests.make([fake], decision: .allowed)
        let hub = try #require(app.model.active)
        await hub.refreshBadges()
        await app.model.push.openNotification(try PushFlowTests.alert(app, on: fake, module: "school",
                                                                       url: "https://example.com/page"))
        #expect(app.model.push.linking?.host == "example.com")
        #expect(app.opened.urls.isEmpty)
        #expect(app.model.opensScreen == nil)
    }

    // MARK: The switch

    private func servicesModel(_ hub: ActiveHub, _ app: TestApp) async -> ServicesModel {
        let model = ServicesModel(hub: hub, app: app.model)
        await model.load()
        return model
    }

    @Test func theServicePageKnowsWhichServicesHaveAScreen() async throws {
        let (app, hub, _, _) = try await ready(.startsOff)
        let model = await servicesModel(hub, app)
        let school = try #require(model.card("school"))
        let photos = try #require(model.card("photos"))
        #expect(model.hasScreen(school) && !model.hasScreen(photos))
        #expect(!model.isPinned(school))
    }

    @Test func pinningPutsTheTabInTheBarAndUnpinningTakesItOut() async throws {
        let (app, hub, fake, _) = try await ready(.startsOff)
        let model = await servicesModel(hub, app)
        let school = try #require(model.card("school"))
        await model.setPinned(school, true)
        #expect(model.isPinned(try #require(model.card("school"))))
        #expect(hub.moduleTabs?.map(\.id) == ["school"])
        #expect(try await fake.tabPins().first?.pinned == true)
        #expect(model.error == nil && model.pinning.isEmpty)
        await model.setPinned(try #require(model.card("school")), false)
        #expect(hub.moduleTabs == [])
        #expect(try await fake.tabPins().first?.pinned == false)
        // The screen stays reachable from the service's page.
        #expect(hub.moduleScreens?.map(\.id) == ["school"])
    }

    @Test func aRefusedPinFlipsBackAndSaysWhy() async throws {
        let (app, hub, fake, script) = try await ready(.startsOff, scripted: true)
        let model = await servicesModel(hub, app)
        await script.fail("setTabPin", with: HubError(code: .notFound, status: 404, message: "no such module tab"))
        await model.setPinned(try #require(model.card("school")), true)
        #expect(!model.isPinned(try #require(model.card("school"))))
        #expect(hub.moduleTabs == [])
        #expect((model.error as? HubError)?.code == .notFound)
        #expect(try await fake.tabPins().first?.pinned == false)
    }

    @Test func thePinsFollowTheHubWhenTheAccountIsReadAgain() async throws {
        let (app, hub, fake, _) = try await ready(.startsOff)
        let model = await servicesModel(hub, app)
        // Pinned on another device.
        try await fake.setTabPin(moduleID: "school", pinned: true)
        await model.load(force: true)
        #expect(model.isPinned(try #require(model.card("school"))))
        #expect(hub.moduleTabs?.map(\.id) == ["school"])
    }

    // MARK: The connect section's summary

    private func connection(_ assistant: String, person: String = "per_alice", name: String = "") -> Connection {
        Connection(id: "grt_\(assistant)_\(person)", resource: ResourceRef(id: "school"), assistant: assistant,
                   clientName: name, person: PersonRef(id: person, name: person))
    }

    @Test func theSummaryNamesTheAssistantsTheViewerConnected() {
        #expect(ConnectSummary(nil, viewer: "per_alice") == .unknown)
        #expect(ConnectSummary([], viewer: "per_alice") == .none)
        #expect(ConnectSummary([connection("claude")], viewer: "per_alice") == .some(["Claude"]))
        #expect(ConnectSummary([connection("claude"), connection("chatgpt")], viewer: "per_alice")
            == .some(["ChatGPT", "Claude"]), "ChatGPT first")
        #expect(ConnectSummary([connection("claude"), connection("claude")], viewer: "per_alice")
            == .some(["Claude"]), "one name for two grants")
    }

    @Test func theSummaryIgnoresOthersConnectionsAndSiteKeys() {
        let others = connection("claude", person: "per_bob")
        let site = connection("site", name: "Homework")
        #expect(ConnectSummary([others, site], viewer: "per_alice") == .none)
        #expect(ConnectSummary([others, site, connection("chatgpt")], viewer: "per_alice") == .some(["ChatGPT"]))
    }

    @Test func theSummaryReadsAsAPhrase() {
        #expect(ConnectSummary.unknown.text == nil)
        #expect(ConnectSummary.none.text.map { String(localized: $0) } == "Not connected")
        #expect(ConnectSummary.some(["Claude"]).text.map { String(localized: $0) } == "Connected: Claude")
        #expect(ConnectSummary.some(["ChatGPT", "Claude"]).text.map { String(localized: $0) }
            == "Connected: ChatGPT, Claude")
    }

    @Test func theSummaryOfAServiceOnAFakeHub() async throws {
        let (app, hub, _, _) = try await ready(.startsOff)
        let model = await servicesModel(hub, app)
        let school = try #require(model.card("school"))
        // Alice's own grant on the default hub.
        let summary = model.connectSummary(school)
        guard case .some(let names) = summary else {
            Issue.record("expected a connection of the viewer, got \(summary)")
            return
        }
        #expect(!names.isEmpty)
    }
}
