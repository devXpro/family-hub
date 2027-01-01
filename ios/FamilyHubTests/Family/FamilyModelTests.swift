import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// F1 and F2: the people, the counts, who may be tapped, invites.
@Suite("Family tab")
@MainActor
struct FamilyModelTests {
    @Test func loadsThePeopleAndTheCounts() async throws {
        let app = try await FamilyApp.make()
        let family = FamilyModel(hub: app.hub)
        await family.load()
        #expect(family.account?.name == "Наша семья")
        #expect(family.account?.members.map(\.name) == ["Алиса", "Боб"])
        #expect(family.passkeyCount == 3)
        #expect(family.sessionCount == 2)
        #expect(family.title == "Наша семья")
        #expect(family.accountError == nil)
    }

    @Test func anOwnerOpensOthersNeverThemselves() async throws {
        let app = try await FamilyApp.make()
        let family = FamilyModel(hub: app.hub)
        await family.load()
        let alice = try #require(family.account?.members.first { $0.you })
        let bob = try #require(family.account?.members.first { !$0.you })
        #expect(!family.canManage(alice))
        #expect(family.canManage(bob))
        #expect(family.canRecover(bob))
        #expect(!family.canRecover(alice))
    }

    @Test func aMemberOpensNobody() async throws {
        let app = try await FamilyApp.make(.member)
        let family = FamilyModel(hub: app.hub)
        await family.load()
        for member in family.account?.members ?? [] {
            #expect(!family.canManage(member))
            #expect(!family.canRecover(member))
        }
    }

    @Test func recoveryNeedsTheHubToOfferIt() async throws {
        let app = try await FamilyApp.make()
        let family = FamilyModel(hub: app.hub)
        #expect(family.recoveryOn)
        // the document the app holds says it offers recovery; a hub without it hides «Восстановить доступ»
        var document = try #require(app.hub.document)
        document.gatekeeper.recovery = false
        app.hub.preview(document: document, me: try #require(app.hub.me))
        #expect(!family.recoveryOn)
        await family.load()
        let bob = try #require(family.account?.members.first { !$0.you })
        #expect(!family.canRecover(bob))
        #expect(family.canManage(bob), "the sheet still holds «Удалить из семьи»")
    }

    @Test func revokingAnInviteRemovesItAndAsksForStepUpWhenNeeded() async throws {
        let app = try await FamilyApp.make()
        let family = FamilyModel(hub: app.hub)
        await family.load()
        let invite = try #require(family.account?.invites.first)
        #expect(invite.name == "Бабушка")
        try await family.revokeInvite(invite)
        #expect(family.account?.invites.isEmpty == true)
        #expect(try await app.fake.account().invites.isEmpty)
    }

    /// What the person made is in the list under the sheet that shows it, not a moment after the sheet is gone.
    @Test func whatASheetMadeIsInTheListBeforeTheSheetCloses() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let invite = InviteModel(hub: app.hub)
        invite.name = "Carlos"
        await invite.create()
        #expect(invite.created != nil)
        #expect(await eventually { app.hub.data[.account]?.invites.contains { $0.name == "Carlos" } == true })

        let recovery = RecoveryModel(hub: app.hub, person: PersonRef(id: "per_bob", name: "Bob"))
        await recovery.create()
        #expect(await eventually { app.hub.data[.account]?.members.first { $0.id == "per_bob" }?.recovery.link != nil })

        let links = app.hub.data[.deviceLinks]?.count ?? 0
        let link = DeviceLinkModel(hub: app.hub)
        await link.make()
        #expect(await eventually { app.hub.data[.deviceLinks]?.count == links + 1 })
    }

    @Test func aFailedFirstReadShowsItsError() async throws {
        let app = try await FamilyApp.make()
        app.hub.data.reset()
        await app.fake.setConditions(FakeHub.Conditions(unreachable: true))
        let family = FamilyModel(hub: app.hub)
        await family.load()
        #expect(family.account == nil)
        #expect((family.accountError as? HubError)?.code == .unreachable)
        await app.fake.setConditions(FakeHub.Conditions())
        await family.load()
        #expect(family.account != nil)
        #expect(family.accountError == nil)
    }

    @Test func thePendingRecoveryBannerFollowsTheHubUntilItExpires() async throws {
        let app = try await FamilyApp.make(.pendingRecovery)
        let pending = try #require(app.hub.livePendingRecovery)
        #expect(pending.createdBy.name == "Алиса")
        #expect(pending.expiresAt > .now)
        var me = try #require(app.hub.me)
        me.pendingRecovery = PendingRecovery(createdBy: pending.createdBy, expiresAt: .now.addingTimeInterval(-1))
        app.hub.preview(document: try #require(app.hub.document), me: me)
        #expect(app.hub.livePendingRecovery == nil)
        let plain = try await FamilyApp.make(.member)
        #expect(plain.hub.livePendingRecovery == nil)
    }
}

/// F2.
@Suite("Invite")
@MainActor
struct InviteModelTests {
    @Test func aNameIsRequired() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let model = InviteModel(hub: app.hub)
        model.name = "   "
        await model.create()
        #expect(model.created == nil)
        #expect(model.error == String(localized: L.Family.formRequired))
    }

    @Test func makesALinkAfterAStepUp() async throws {
        let app = try await FamilyApp.make()
        let model = InviteModel(hub: app.hub)
        model.name = "  Carlos "
        await model.create()
        let link = try #require(model.created)
        #expect(link.url.hasPrefix("https://hub.example.org/join#t="))
        #expect(model.madeFor == "Carlos")
        #expect(app.ceremony.count == 1)
        #expect(app.ceremony.reasons.first?.contains(String(localized: L.Family.stepUpInvite)) == true)
        #expect(try await app.fake.account().invites.map(\.name).contains("Carlos"))
    }

    @Test func aCancelledStepUpSaysNothing() async throws {
        let app = try await FamilyApp.make()
        app.ceremony.failure = .cancelled
        let model = InviteModel(hub: app.hub)
        model.name = "Carlos"
        await model.create()
        #expect(model.created == nil)
        #expect(model.error == nil)
        #expect(!model.busy)
    }

    @Test func aRefusalStaysUnderTheName() async throws {
        let app = try await FamilyApp.make(.member, stepUpFresh: true)
        let model = InviteModel(hub: app.hub)
        model.name = "Carlos"
        await model.create()
        #expect(model.created == nil)
        #expect(model.error == String(localized: L.error(.forbidden)))
    }

    @Test func theNameStopsAtFortyCharacters() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let model = InviteModel(hub: app.hub)
        model.name = String(repeating: "я", count: 60)
        #expect(model.trimmed.count == 40)
    }
}
