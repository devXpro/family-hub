import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// «Delete my account»: the model of its sheet, and what the app forgets afterwards.
@Suite("Delete my account")
@MainActor
struct LeaveModelTests {
    private func model(_ app: FamilyApp) async -> LeaveModel {
        let family = FamilyModel(hub: app.hub)
        await family.load()
        return LeaveModel(hub: app.hub, family: family)
    }

    @Test func theSheetFollowsWhatTheHubSaysAboutThePerson() async throws {
        for (scenario, expected) in [(FakeHub.Scenario.leaveMember, SelfDelete.allowed),
                                     (.leaveOwner, .allowed), (.leaveLastOwner, .lastOwner),
                                     (.leaveSuperadmin, .superadmin)] {
            let app = try await FamilyApp.make(scenario)
            let leave = await model(app)
            #expect(leave.state == expected, "\(scenario)")
        }
    }

    @Test func aHubThatDoesNotOfferItHasNoState() async throws {
        let app = try await FamilyApp.make(.leaveMember)
        await app.fake.setConditions(.init(selfDelete: false))
        let leave = await model(app)
        #expect(leave.state == nil)
        #expect(leave.family.account?.selfDelete == nil)
    }

    @Test func theButtonWaitsForThePersonsOwnName() async throws {
        let app = try await FamilyApp.make(.leaveMember)
        let leave = await model(app)
        #expect(leave.name == "Bella")
        #expect(!leave.matches)
        leave.typed = "bella"
        #expect(!leave.matches, "the name is case sensitive")
        leave.typed = "Our Family"
        #expect(!leave.matches, "the family's name is not the person's")
        leave.typed = " Bella "
        #expect(leave.matches)
    }

    @Test func leavingAsksForAStepUpTellsTheAppAndTheHubForgetsThePerson() async throws {
        let app = try await FamilyApp.make(.leaveMember)
        let leave = await model(app)
        leave.typed = "Bella"
        var told = false
        leave.onLeft = { told = true }
        await leave.leave()
        #expect(told)
        #expect(app.ceremony.count == 1)
        #expect(app.ceremony.reasons.count == 1)
        #expect(await app.fake.currentSession() == nil, "the person and their session are gone")
        #expect(leave.error == nil)
    }

    @Test func anOwnerLeavesWhileAnotherOwnerRemains() async throws {
        let app = try await FamilyApp.make(.leaveOwner, stepUpFresh: true)
        let leave = await model(app)
        #expect(leave.state == .allowed)
        leave.typed = "Sam"
        var told = false
        leave.onLeft = { told = true }
        await leave.leave()
        #expect(told)
    }

    @Test func aWrongNameNeverCallsTheHub() async throws {
        let app = try await FamilyApp.make(.leaveMember, stepUpFresh: true)
        let leave = await model(app)
        leave.typed = "Alice"
        var told = false
        leave.onLeft = { told = true }
        await leave.leave()
        #expect(!told)
        #expect(app.ceremony.count == 0)
        #expect(try await app.fake.account().name == "Our Family")
    }

    @Test func aCancelledStepUpLeavesEverythingAsItWas() async throws {
        let app = try await FamilyApp.make(.leaveMember)
        app.ceremony.failure = .cancelled
        let leave = await model(app)
        leave.typed = "Bella"
        var told = false
        leave.onLeft = { told = true }
        await leave.leave()
        #expect(!told && leave.error == nil && leave.refused == nil)
        #expect(leave.typed == "Bella", "what was typed stays")
        #expect(leave.state == .allowed)
        #expect(!leave.busy)
        #expect(try await app.fake.account().members.contains { $0.name == "Bella" }, "the person is still there")
    }

    @Test func aRefusalThatArrivesInAnswerSwitchesTheSheetBeforeAnyStepUp() async throws {
        let app = try await FamilyApp.make(.leaveMember)
        await app.fake.setConditions(.init(selfDeleteRefusal: .lastOwner))
        let leave = await model(app)
        #expect(leave.state == .allowed, "the account still said allowed")
        leave.typed = "Bella"
        var told = false
        leave.onLeft = { told = true }
        await leave.leave()
        #expect(!told)
        #expect(leave.state == .lastOwner)
        #expect(leave.error == nil, "the sheet explains it, no alert")
        #expect(app.ceremony.count == 0, "a refusal comes before the step-up")
        await leave.leave()
        #expect(app.ceremony.count == 0, "nothing more is sent once the sheet says no")
    }

    @Test func onlyAnOwnerOffersDeletingTheWholeFamilyInstead() async throws {
        let owner = await model(try await FamilyApp.make(.leaveLastOwner))
        #expect(owner.state == .lastOwner && owner.offersDeleteAll)
        let admin = await model(try await FamilyApp.make(.leaveSuperadmin))
        #expect(admin.state == .superadmin && !admin.offersDeleteAll)
        let member = await model(try await FamilyApp.make(.leaveMember))
        #expect(!member.offersDeleteAll)
    }

    @Test func theHubsRefusalsHaveTheWebsWords() {
        #expect(HubErrorCode(wire: "last_owner") == .lastOwner)
        #expect(HubErrorCode(wire: "superadmin") == .superadmin)
        #expect(HubError(code: .lastOwner).text.key == "error.last_owner")
        #expect(HubError(code: .superadmin).text.key == "error.superadmin")
        #expect(String(localized: L.error(.lastOwner)) != String(localized: L.errorGeneric))
        #expect(String(localized: L.error(.superadmin)) != String(localized: L.errorGeneric))
    }
}

/// What the app forgets when the person deleted themselves.
@Suite("Delete my account: the app")
@MainActor
struct LeaveAppTests {
    private func leave(_ app: FamilyApp) async throws {
        let family = FamilyModel(hub: app.hub)
        await family.load()
        let model = LeaveModel(hub: app.hub, family: family)
        model.typed = app.hub.me?.person.name ?? ""
        model.onLeft = { [model = app.model] in await model.personLeft() }
        await model.leave()
    }

    @Test func theAppForgetsTheHubItsKeyAndShowsThePersonsFarewell() async throws {
        let app = try await FamilyApp.make(.leaveMember, origin: TestOrigins.other)
        try await leave(app)
        #expect(app.model.showsFarewell && app.model.farewellIsPerson)
        #expect(app.model.active == nil)
        #expect(app.model.hubs.isEmpty, "the saved hub is gone")
        #expect(app.forgotten.origins == [TestOrigins.other], "the app's key for it is forgotten")
        await app.model.closeFarewell()
        #expect(!app.model.showsFarewell)
        #expect(app.model.rootOnboarding != nil, "no other hub: the welcome")
    }

    @Test func otherSavedHubsAreUntouchedAndTheNextOneOpens() async throws {
        let first = FakeHub(scenario: .leaveMember, stepUpFresh: true, origin: TestOrigins.main)
        let second = FakeHub(scenario: .member, origin: TestOrigins.second)
        let app = await TestApp.make([first, second])
        let hub = try #require(app.model.active)
        #expect(hub.origin == TestOrigins.main)
        let family = FamilyModel(hub: hub)
        await family.load()
        let model = LeaveModel(hub: hub, family: family)
        model.typed = "Bella"
        model.onLeft = { [model = app.model] in await model.personLeft() }
        await model.leave()
        #expect(app.model.showsFarewell)
        #expect(app.model.hubs.map(\.origin) == [TestOrigins.second], "only this hub was forgotten")
        #expect(await second.currentSession() != nil, "the other hub's session is untouched")
        await app.model.closeFarewell()
        #expect(app.model.active?.origin == TestOrigins.second)
    }

    @Test func theFamilysFarewellIsNotThePersons() async throws {
        let app = try await FamilyApp.make(origin: TestOrigins.other)
        await app.model.accountDeleted()
        #expect(app.model.showsFarewell && !app.model.farewellIsPerson)
    }

    @Test func inTheDemoLeavingTheAccountLeavesTheDemoWithNoFarewell() async throws {
        let app = await TestApp.make([], seeded: false)
        await app.model.enterDemo()
        let demo = try #require(app.model.demo)
        await demo.personLeft()
        #expect(app.model.demo == nil && !app.model.showsFarewell)
    }

    @Test func theDemoOffersItAndDeletesOnlyOnTheFakeHub() async throws {
        let app = await TestApp.make([], seeded: false)
        await app.model.enterDemo()
        let demo = try #require(app.model.demo)
        let hub = try #require(demo.active)
        let account = try await hub.call { try await $0.account() }
        #expect(account.selfDelete == .allowed, "the demo shows the whole flow")
        let family = FamilyModel(hub: hub)
        await family.load()
        let model = LeaveModel(hub: hub, family: family)
        model.typed = "Alice"
        model.onLeft = { await demo.personLeft() }
        await model.leave()
        #expect(app.model.demo == nil, "leaving the demo")
        #expect(app.model.hubs.isEmpty, "no real hub was touched")
    }
}
