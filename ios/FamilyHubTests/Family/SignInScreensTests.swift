import Foundation
import HubKit
import Testing
@testable import FamilyHub

private extension FamilyApp {
    func passkeysModel() -> PasskeysModel {
        PasskeysModel(hub: hub, appModel: model)
    }
}

/// F5 and F6: the passkeys.
@Suite("Passkeys")
@MainActor
struct PasskeysModelTests {
    @Test func listsThePersonsKeys() async throws {
        let app = try await FamilyApp.make()
        let model = app.passkeysModel()
        await model.load()
        #expect(model.passkeys?.map(\.name) == ["iPhone", "MacBook Pro", "Family Hub AI"])
        #expect(model.offersDeviceLinks)
        #expect(model.deviceLinks.isEmpty)
    }

    @Test func theAppsKeyGetsTheGenericKeyGlyphNotTheApps() {
        let app = Passkey(id: "a", name: "Family Hub AI", createdAt: .now, app: "Family Hub AI")
        let iphone = Passkey(id: "b", name: "Bella's iPhone", createdAt: .now)
        let mac = Passkey(id: "c", name: "MacBook Pro", createdAt: .now)
        let other = Passkey(id: "d", name: "Security key", createdAt: .now)
        #expect(PasskeysView.symbol(for: app) == "key.fill")
        #expect(PasskeysView.symbol(for: iphone) == "faceid")
        #expect(PasskeysView.symbol(for: mac) == "touchid")
        #expect(PasskeysView.symbol(for: other) == "key.fill")
    }

    @Test func addingAKeyAsksForStepUpTwiceAtMostAndListsIt() async throws {
        let app = try await FamilyApp.make()
        let model = app.passkeysModel()
        await model.load()
        let added = await model.add()
        #expect(added)
        #expect(model.passkeys?.count == 4)
        #expect(app.ceremony.count >= 2, "the step-up and the registration")
        #expect(model.message == nil)
        #expect(model.error == nil)
    }

    @Test func aCancelledRegistrationSaysNothing() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        app.ceremony.failure = .cancelled
        let model = app.passkeysModel()
        await model.load()
        let added = await model.add()
        #expect(!added)
        #expect(model.message == nil && model.error == nil)
        #expect(model.passkeys?.count == 3)
    }

    @Test func aKeyThisDeviceHoldsAlreadySaysSo() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        app.ceremony.failure = .alreadyRegistered
        let model = app.passkeysModel()
        let added = await model.add()
        #expect(!added)
        #expect(String(localized: try #require(model.message)) == String(localized: L.Family.passkeyExists))
    }

    @Test func aFailedRegistrationSaysCouldNotConfirm() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        app.ceremony.failure = .userVerificationFailed
        let model = app.passkeysModel()
        let added = await model.add()
        #expect(!added)
        #expect(String(localized: try #require(model.message)) == String(localized: L.stepUpFailed))
    }

    @Test func renamingChangesTheRow() async throws {
        let app = try await FamilyApp.make()
        let model = app.passkeysModel()
        await model.load()
        let phone = try #require(model.passkeys?.first)
        try await model.rename(phone, to: "Bella's iPhone")
        #expect(model.passkeys?.first?.name == "Bella's iPhone")
        #expect(try await app.fake.passkeys().first?.name == "Bella's iPhone")
    }

    @Test func removingAKeyNeedsAStepUpAndKeepsThisSession() async throws {
        let app = try await FamilyApp.make()
        let model = app.passkeysModel()
        await model.load()
        let mac = try #require(model.passkeys?.first { $0.name == "MacBook Pro" })
        try await model.remove(mac)
        #expect(app.ceremony.count == 1)
        #expect(model.passkeys?.map(\.name) == ["iPhone", "Family Hub AI"])
        #expect(app.hub.state == .ready)
        #expect(await app.fake.currentSession() != nil)
        #expect(app.forgotten.origins.isEmpty, "not the app's own key")
    }

    @Test func theOnlyKeyCannotBeRemoved() async throws {
        let app = try await FamilyApp.make(.member, stepUpFresh: true)
        let model = app.passkeysModel()
        await model.load()
        let only = try #require(model.passkeys?.first)
        await #expect(throws: HubError.self) { try await model.remove(only) }
        #expect(model.passkeys?.count == 1)
    }

    @Test func removingTheAppsOwnKeyForgetsItOnThisIPhone() async throws {
        let app = try await FamilyApp.make(origin: TestOrigins.other, stepUpFresh: true)
        let model = app.passkeysModel()
        await model.load()
        let own = try #require(model.passkeys?.first { $0.app != nil })
        try await model.remove(own)
        #expect(app.forgotten.origins == [TestOrigins.other])
    }
}

/// F7: «Подключить устройство».
@Suite("Device links")
@MainActor
struct DeviceLinkTests {
    @Test func makesALinkAsTheSheetOpens() async throws {
        let app = try await FamilyApp.make()
        let model = DeviceLinkModel(hub: app.hub)
        await model.make()
        guard case .link(let link) = model.phase else { Issue.record("no link"); return }
        #expect(link.expiresAt.timeIntervalSinceNow > 23 * 3600)
        #expect(app.ceremony.count == 1, "the hub always asks for a step-up first")
        #expect(try await app.fake.deviceLinks().map(\.id) == [link.id])
    }

    @Test func aCancelledStepUpClosesTheSheet() async throws {
        let app = try await FamilyApp.make()
        app.ceremony.failure = .cancelled
        let model = DeviceLinkModel(hub: app.hub)
        await model.make()
        #expect(model.cancelled)
        #expect(try await app.fake.deviceLinks().isEmpty)
    }

    @Test func theSixthLinkIsRefusedWithTheLimitText() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        for _ in 0..<5 { _ = try await app.fake.createDeviceLink() }
        let model = DeviceLinkModel(hub: app.hub)
        await model.make()
        guard case .failed(let error, let limit) = model.phase else { Issue.record("no failure"); return }
        #expect(error.code == .conflict)
        #expect(limit)
    }

    @Test func pendingLinksAreListedAndWithdrawn() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let a = try await app.fake.createDeviceLink()
        _ = try await app.fake.createDeviceLink()
        let model = app.passkeysModel()
        await model.load()
        #expect(model.deviceLinks.count == 2)
        #expect(await model.revoke(try #require(model.deviceLinks.first { $0.id == a.id })))
        #expect(model.deviceLinks.count == 1)
        #expect(try await app.fake.deviceLinks().count == 1)
    }

    @Test func aLinkUsedMeanwhileDisappearsQuietly() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let link = try await app.fake.createDeviceLink()
        let model = app.passkeysModel()
        await model.load()
        let row = try #require(model.deviceLinks.first)
        try await app.fake.deleteDeviceLink(id: link.id)
        #expect(await model.revoke(row))
        #expect(model.deviceLinks.isEmpty)
        #expect(model.error == nil)
    }

    @Test func aFailedRevokeSaysSoAndKeepsTheLinkListedAsTheHubHasIt() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let app = await TestApp.make([fake], scripted: [scripted])
        let hub = try #require(app.model.active)
        let link = try await fake.createDeviceLink()
        let model = PasskeysModel(hub: hub, appModel: app.model)
        await model.load()
        let row = try #require(model.deviceLinks.first { $0.id == link.id })
        await scripted.fail("deleteDeviceLink", with: HubError(code: .internal, status: 500))
        #expect(await model.revoke(row) == false)
        #expect((model.error as? HubError)?.code == .internal, "the failure is shown, not swallowed")
        #expect(model.deviceLinks.map(\.id) == [link.id], "the link stays listed: the hub still has it")
        #expect(try await fake.deviceLinks().map(\.id) == [link.id])
    }

}

/// F8: «Где выполнен вход».
@Suite("Sessions")
@MainActor
struct SessionsModelTests {
    @Test func thisDeviceComesFirst() async throws {
        let app = try await FamilyApp.make()
        let model = SessionsModel(hub: app.hub)
        await model.load()
        let sessions = try #require(model.sessions)
        #expect(sessions.count == 2)
        #expect(sessions.first?.current == true)
        #expect(model.hasOthers)
    }

    @Test func titlesAreBuiltFromClientPlatformAndKind() {
        func session(_ client: String?, _ platform: String?, _ kind: SessionKind) -> SessionInfo {
            SessionInfo(id: "s", kind: kind, label: "Chrome on Mac", client: client, platform: platform, createdAt: .now,
                        lastSeenAt: .now, expiresAt: .now, current: false)
        }
        var english = L.Family.sessionLabel("Chrome", "Mac")
        english.locale = Locale(identifier: "en")
        #expect(String(localized: english) == "Chrome on Mac")
        var russian = L.Family.sessionLabel("Chrome", "Mac")
        russian.locale = Locale(identifier: "ru")
        #expect(String(localized: russian) == "Chrome на Mac")
        #expect(SessionsModel.title(session("Chrome", nil, .browser)) == "Chrome")
        #expect(SessionsModel.symbol(session("Chrome", "Mac", .browser)) == "laptopcomputer")
        #expect(SessionsModel.symbol(session("Family Hub AI", "iPhone", .app)) == "iphone")
        #expect(SessionsModel.symbol(session(nil, "iPad", .browser)) == "ipad")
        #expect(SessionsModel.symbol(session("Safari", nil, .browser)) == "globe")
        #expect(SessionsModel.symbol(session(nil, nil, .app)) == "iphone")
    }

    @Test func signingAnotherSessionOutNeedsAStepUp() async throws {
        let app = try await FamilyApp.make()
        let model = SessionsModel(hub: app.hub)
        await model.load()
        let other = try #require(model.sessions?.first { !$0.current })
        try await model.signOut(other)
        #expect(app.ceremony.count == 1)
        #expect(model.sessions?.count == 1)
        #expect(!model.hasOthers)
    }

    @Test func aSessionEndedMeanwhileRefreshesTheList() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let model = SessionsModel(hub: app.hub)
        await model.load()
        let other = try #require(model.sessions?.first { !$0.current })
        try await app.fake.deleteSession(id: other.id)
        await #expect(throws: HubError.self) { try await model.signOut(other) }
        #expect(model.sessions?.count == 1)
    }

    @Test func signingOutTheOthersKeepsThisOneWithTheRotatedToken() async throws {
        let app = try await FamilyApp.make()
        let before = await app.fake.currentSession()
        let model = SessionsModel(hub: app.hub)
        await model.load()
        try await model.signOutOthers()
        let after = await app.fake.currentSession()
        #expect(after != nil)
        #expect(after?.token != before?.token, "the session was rotated")
        #expect(model.sessions?.count == 1)
        #expect(app.ceremony.count == 1)
        #expect(app.hub.state == .ready)
    }
}
