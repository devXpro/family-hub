import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The demo (Model/Demo.swift): a second model on a fake hub in memory, separate from the app's own saved hubs.
@Suite("The demo")
@MainActor
struct DemoTests {
    /// A real app model (no hub: the welcome screen) on a fake environment with its own defaults.
    private func welcome() async -> TestApp {
        await TestApp.make([], seeded: false)
    }

    @Test func enteringStartsAFakeHubWithTheEnglishFamilyAndLeavingClearsIt() async throws {
        let app = await welcome()
        let model = app.model
        #expect(model.rootOnboarding != nil && model.demo == nil && !model.isDemo)

        await model.enterDemo()
        let demo = try #require(model.demo)
        #expect(demo.isDemo)
        let hub = try #require(demo.active)
        #expect(hub.state == .ready)
        #expect(hub.me?.person.name == "Alice" && hub.isOwner && hub.isSuperadmin)
        await hub.refreshBadges()
        #expect(hub.moduleTabs?.map(\.id) == ["reminders", "school"])
        #expect(demo.tab == .module("reminders"), "the app opens on the leftmost tab")

        model.leaveDemo()
        #expect(model.demo == nil && !demo.isDemo)
        #expect(model.rootOnboarding != nil, "the welcome shows again")
    }

    @Test func theDemoNeverTouchesTheAppsOwnSavedHubs() async throws {
        let real = FakeHub(origin: TestOrigins.main)
        let app = await TestApp.make([real])
        let model = app.model
        let before = model.hubs
        #expect(before.map(\.origin) == [TestOrigins.main])

        await model.enterDemo()
        let demo = try #require(model.demo)
        #expect(demo.hubs.map(\.origin) == [FakeHub.demoOrigin])
        #expect(model.hubs == before && model.active?.origin == TestOrigins.main)
        #expect(demo.env.snapshots == nil, "no snapshot is written")

        // Whatever the demo does to its hubs, the app's own list stays.
        await demo.remove(try #require(demo.hubs.first))
        #expect(model.demo == nil)
        #expect(model.hubs == before)
        #expect(model.env.savedHubs.all().map(\.origin) == [TestOrigins.main])
    }

    @Test func theDemoLivesOnItsOwnDefaultsSuiteThatLeavingEmpties() async throws {
        let app = await welcome()
        await app.model.enterDemo()
        let suite = try #require(UserDefaults(suiteName: AppEnvironment.demoSuite))
        #expect(suite.data(forKey: SavedHubs.key) != nil)
        app.model.leaveDemo()
        #expect(UserDefaults(suiteName: AppEnvironment.demoSuite)?.data(forKey: SavedHubs.key) == nil)
    }

    @Test func signingOutAndDeletingTheFamilyLeaveTheDemoInsteadOfShowingASignIn() async throws {
        let app = await welcome()
        await app.model.enterDemo()
        let demo = try #require(app.model.demo)
        await demo.active?.signOut()
        #expect(app.model.demo == nil, "signing out leaves")

        await app.model.enterDemo()
        await app.model.demo?.accountDeleted()
        #expect(app.model.demo == nil && !app.model.showsFarewell, "deleting the family leaves, with no farewell")
    }

    @Test func addingAHubAndOpeningLinksAreExplainedNotDone() async throws {
        let app = await welcome()
        await app.model.enterDemo()
        let demo = try #require(app.model.demo)
        demo.addHub()
        #expect(demo.onboarding == nil && demo.toast != nil, "a sentence, no onboarding")
        #expect(demo.toast?.symbol == "info.circle.fill")

        // An app link handed to the app while the demo runs is dropped.
        let link = try #require(URL(string: "familyhub://open?hub=https%3A%2F%2Fhub.example.org"))
        app.model.open(url: link)
        demo.open(url: link)
        #expect(app.model.onboarding == nil && demo.onboarding == nil && app.model.linkTask == nil)
    }

    @Test func theDemoDoesNotSwallowEnteringTwice() async throws {
        let app = await welcome()
        await app.model.enterDemo()
        let first = try #require(app.model.demo)
        await app.model.enterDemo()
        #expect(app.model.demo === first)
        await first.enterDemo()
        #expect(first.demo == nil, "a demo has no demo of its own")
    }

    @Test func theDemoDoesNotRegisterOnAnyPushService() async throws {
        let app = await welcome()
        await app.model.enterDemo()
        let demo = try #require(app.model.demo)
        // Pushes are the fake system and the fake hub's device API: the hub knows this iPhone, nothing else does.
        #expect(demo.env.push.system is FakePushSystem)
        #expect(demo.env.push.publicAPI is FakePublicAPI)
        #expect(demo.env.connector is FakeConnector)
        #expect(demo.env.snapshots == nil)
        #expect(demo.push.decision == .allowed, "the permission screen never shows")
    }
}
