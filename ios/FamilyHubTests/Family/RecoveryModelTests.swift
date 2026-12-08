import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// F3 and F4: «Восстановить доступ».
@Suite("Recovery")
@MainActor
struct RecoveryModelTests {
    private func bob() -> PersonRef { PersonRef(id: "per_bob", name: "Боб") }

    @Test func makesTheLinkAfterAStepUpWithThePersonsNameInTheReason() async throws {
        let app = try await FamilyApp.make()
        let model = RecoveryModel(hub: app.hub, person: bob())
        await model.create()
        guard case .link(let link) = model.phase else { Issue.record("no link"); return }
        #expect(link.person.name == "Боб")
        #expect(link.url.contains("/join#t="))
        #expect(app.ceremony.reasons.first?.contains("Боб") == true)
        let live = try await app.fake.account().members.first { $0.id == "per_bob" }?.recovery.link
        #expect(live?.id == link.id, "the family's list now shows the live link")
    }

    @Test func aNewLinkReplacesTheOldOne() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let first = RecoveryModel(hub: app.hub, person: bob())
        await first.create()
        let second = RecoveryModel(hub: app.hub, person: bob())
        await second.create()
        guard case .link(let a) = first.phase, case .link(let b) = second.phase else { Issue.record("no links"); return }
        #expect(a.id != b.id)
        #expect(try await app.fake.account().members.first { $0.id == "per_bob" }?.recovery.link?.id == b.id)
    }

    @Test func oneselfIsRefusedAndNeverRetried() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let model = RecoveryModel(hub: app.hub, person: PersonRef(id: "per_alice", name: "Алиса"))
        await model.create()
        #expect(model.error?.code == .recoveryRefused)
        #expect(model.refused)
        #expect(!model.finished)
        if case .link = model.phase { Issue.record("a refused person got a link") }
        #expect(ErrorWords.text(for: model.error) == String(localized: L.error(.recoveryRefused)))
    }

    @Test func aPersonWhoLeftClosesTheSheet() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let model = RecoveryModel(hub: app.hub, person: PersonRef(id: "per_nobody", name: "Никто"))
        await model.create()
        #expect(model.finished)
        #expect(model.outcome == .gone)
    }

    @Test func revokingWithdrawsTheLinkAndAGoneOneCountsAsDone() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let model = RecoveryModel(hub: app.hub, person: bob())
        await model.create()
        await model.revoke()
        #expect(model.finished)
        #expect(model.outcome == .revoked)
        #expect(try await app.fake.account().members.first { $0.id == "per_bob" }?.recovery.link == nil)
        let again = RecoveryModel(hub: app.hub, person: bob())
        await again.revoke()
        #expect(again.finished, "404 counts as done, as on the web")
        #expect(again.outcome == .revoked)
    }

    @Test func aCancelledStepUpLeavesTheSheetAsItWas() async throws {
        let app = try await FamilyApp.make()
        app.ceremony.failure = .cancelled
        let model = RecoveryModel(hub: app.hub, person: bob())
        await model.create()
        #expect(model.error == nil)
        #expect(!model.busy)
        if case .link = model.phase { Issue.record("cancelled but a link was made") }
    }

    @Test func theSuperadminRecoversAnOwnerOfAnotherFamilyOnTheHubRoute() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let model = RecoveryModel(hub: app.hub, person: PersonRef(id: "per_marek", name: "Марек"), route: .hub)
        await model.create()
        guard case .link(let link) = model.phase else { Issue.record("no link: \(String(describing: model.error))"); return }
        #expect(link.person.id == "per_marek")
        let owners = try await app.fake.adminAccounts().flatMap { $0.owners ?? [] }
        #expect(owners.first { $0.id == "per_marek" }?.recovery.link?.id == link.id)
        await model.revoke()
        #expect(model.outcome == .revoked)
    }

    @Test func aMemberCannotMakeOne() async throws {
        let app = try await FamilyApp.make(.member, stepUpFresh: true)
        let model = RecoveryModel(hub: app.hub, person: PersonRef(id: "per_alice", name: "Алиса"))
        await model.create()
        #expect(model.error?.code == .forbidden)
    }
}
