import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The owner's "Who can use it": what its row says, and what saving does, on FakeHub and a scripted client.
@Suite("Services: who can use a service")
@MainActor
struct ModuleAccessTests {
    private func ready(scripted: Bool = false) async throws -> (TestApp, ServicesModel, FakeHub, ScriptedHub?) {
        let fake = FakeHub(stepUpFresh: true, origin: TestOrigins.main)
        let front = scripted ? ScriptedHub(fake) : nil
        let app = await TestApp.make([fake], scripted: front.map { [$0] } ?? [])
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        let model = ServicesModel(hub: hub, app: app.model)
        await model.load()
        return (app, model, fake, front)
    }

    private func member(_ id: String, _ name: String, role: Role = .member, you: Bool = false) -> Member {
        Member(id: id, name: name, role: role, joinedAt: Date(timeIntervalSince1970: 0), you: you)
    }

    // MARK: The row's words

    @Test func theRowSaysWhoMayUseTheService() {
        let people = [member("per_alice", "Alice", role: .owner, you: true), member("per_bob", "Bob"),
                      member("per_dana", "Dana"), member("per_eve", "Eve"), member("per_fay", "Fay")]
        func text(_ access: ModuleAccess) -> String { AccessSummary.text(access, members: people) }
        #expect(text(.all) == "Whole family")
        #expect(text(.selected([])) == "Only you")
        #expect(text(.selected(["per_bob"])) == "You, Bob")
        #expect(text(.selected(["per_bob", "per_dana"])) == "You, Bob, Dana")
        #expect(text(.selected(["per_bob", "per_dana", "per_eve"])) == "You and 3 more")
        #expect(text(.selected(["per_bob", "per_dana", "per_eve", "per_fay"])) == "You and 4 more")
    }

    @Test func aPersonTheFamilyNoLongerHasIsSkipped() {
        let people = [member("per_bob", "Bob"), member("per_dana", "Dana")]
        func text(_ ids: [String]) -> String { AccessSummary.text(.selected(ids), members: people) }
        #expect(text(["per_gone"]) == "Only you")
        #expect(text(["per_bob", "per_gone"]) == "You, Bob")
        #expect(text(["per_bob", "per_gone", "per_dana"]) == "You, Bob, Dana")
    }

    @Test func theCardsCarryTheAccessOnlyForTheOwner() async throws {
        let (_, owner, _, _) = try await ready()
        #expect(owner.card("school")?.module?.access == .all)
        #expect(owner.card("photos")?.module?.access == .selected(["per_bob"]))

        let fake = FakeHub(scenario: .member, stepUpFresh: true, origin: TestOrigins.main)
        let app = await TestApp.make([fake])
        let model = ServicesModel(hub: try #require(app.model.active), app: app.model)
        await model.load()
        #expect(!model.cards.isEmpty)
        #expect(model.cards.allSatisfy { $0.module?.access == nil }, "a member has nothing to change")
    }

    // MARK: Saving

    @Test func savingStoresItAndTheAccountIsReadAgain() async throws {
        let (_, model, fake, _) = try await ready()
        let school = try #require(model.card("school"))
        #expect(await model.setAccess(school, .selected(["per_bob"])))
        #expect(model.card("school")?.module?.access == .selected(["per_bob"]))
        #expect(try await fake.account().modules.first { $0.id == "school" }?.access == .selected(["per_bob"]))
        #expect(await fake.receivedAccessChanges() == ["school:selected:per_bob"])
        #expect(model.error == nil)

        #expect(await model.setAccess(try #require(model.card("school")), .all))
        #expect(model.card("school")?.module?.access == .all)
    }

    @Test func aCancelledStepUpChangesNothingAndSaysNothing() async throws {
        let (app, model, fake, _) = try await ready()
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        #expect(await model.setAccess(try #require(model.card("school")), .selected([])) == false)
        #expect(model.card("school")?.module?.access == .all)
        #expect(try await fake.account().modules.first { $0.id == "school" }?.access == .all)
        #expect(await fake.receivedAccessChanges().isEmpty)
        #expect(model.error == nil)
    }

    @Test func anErrorIsKeptForTheScreenAndNothingChanges() async throws {
        let (_, model, fake, scripted) = try await ready(scripted: true)
        let front = try #require(scripted)
        await front.fail("setModuleAccess", with: HubError(code: .invalid, status: 400, message: "bad people"))
        #expect(await model.setAccess(try #require(model.card("school")), .selected(["per_bob"])) == false)
        let error = try #require(model.error as? HubError)
        #expect(error.code == .invalid)
        #expect(model.card("school")?.module?.access == .all)
        #expect(await fake.receivedAccessChanges().isEmpty)
        #expect(await front.count("setModuleAccess") == 1)
    }

    @Test func aRateLimitedSaveShowsTheHubsError() async throws {
        let (_, model, _, scripted) = try await ready(scripted: true)
        let front = try #require(scripted)
        await front.fail("setModuleAccess", with: HubError(code: .rateLimited, status: 429, retryAfter: 30))
        #expect(await model.setAccess(try #require(model.card("school")), .all) == false)
        #expect((model.error as? HubError)?.code == .rateLimited)
    }
}
