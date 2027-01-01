import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// F11: the log.
@Suite("Audit log")
@MainActor
struct AuditModelTests {
    private func entry(_ id: String, _ action: String, at: Date, actor: String? = nil, actorName: String? = nil) -> AuditEntry {
        AuditEntry(id: id, at: at, action: action, actorID: actor, actorName: actorName)
    }

    @Test func anOwnerSeesTheFamilysLogANamedActorAndTheSystem() async throws {
        let app = try await FamilyApp.make()
        let model = AuditModel(hub: app.hub, scope: .family)
        await model.load()
        let entries = try #require(model.entries)
        #expect(entries.count == 5, "the family's own entries; the hub's system entries are not here")
        #expect(!model.isMine)
        #expect(model.who(entries[0]) == "Алиса")
        let system = entry("x", "admin.setup-link", at: .now)
        #expect(model.who(system) == String(localized: L.Family.auditSystem))
        #expect(!model.hasMore)
    }

    @Test func aMemberSeesTheirOwnEntriesWithTheIntroTitle() async throws {
        let app = try await FamilyApp.make(.member)
        let model = AuditModel(hub: app.hub, scope: .family)
        await model.load()
        #expect(model.isMine)
        #expect(String(localized: model.title) == String(localized: L.Family.auditMineTitle))
        #expect(model.entries?.allSatisfy { $0.actorID == "per_bob" || $0.target == "per_bob" || $0.action == "oauth.grant.create" } == true)
    }

    @Test func theSuperadminReadsTheHubsLog() async throws {
        let app = try await FamilyApp.make()
        let model = AuditModel(hub: app.hub, scope: .hub)
        await model.load()
        #expect(String(localized: model.title) == String(localized: L.Family.auditHubTitle))
        #expect(model.entries?.isEmpty == false)
    }

    @Test func pagesWhileAFullPageComesBack() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        // 60 more entries: an invite made each time
        for i in 0..<60 { _ = try await app.fake.createInvite(InviteRequest(name: "Guest \(i)")) }
        let model = AuditModel(hub: app.hub, scope: .family)
        await model.load()
        #expect(model.entries?.count == 50)
        #expect(model.hasMore)
        await model.loadMore()
        #expect((model.entries?.count ?? 0) > 50)
        #expect(!model.hasMore)
        let ids = model.entries?.map(\.id) ?? []
        #expect(Set(ids).count == ids.count, "no entry twice")
    }

    @Test func newEntriesPushNothingOutOfTheLog() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        for i in 0..<60 { _ = try await app.fake.createInvite(InviteRequest(name: "Guest \(i)")) }
        let model = AuditModel(hub: app.hub, scope: .family)
        await model.load()
        await model.loadMore()
        let before = try #require(model.entries).map(\.id)
        for i in 0..<5 { _ = try await app.fake.createInvite(InviteRequest(name: "New \(i)")) }
        await model.load()
        let after = try #require(model.entries).map(\.id)
        #expect(after.count == before.count + 5)
        #expect(Array(after.dropFirst(5)) == before, "what fell out of the newest page is still in its place")
        #expect(!model.hasMore)

        // More than a page at once: nobody knows what lies between, so the log goes on from the newest page.
        for i in 0..<70 { _ = try await app.fake.createInvite(InviteRequest(name: "Crowd \(i)")) }
        await model.load()
        #expect(model.entries?.count == 50 && model.hasMore)
        while model.hasMore { await model.loadMore() }
        let all = try #require(model.entries).map(\.id)
        #expect(all.count == after.count + 70 && Set(all).count == all.count)
        #expect(Array(all.dropFirst(70)) == after)
    }

    @Test func knownActionsHaveTheWebsWordsAndUnknownOnesShowThemselves() {
        for action in ["auth.device-link.create", "auth.device-link.revoke", "auth.device", "auth.session.revoke",
                       "account.recovery.create", "account.recovery.revoke", "auth.recover", "admin.issue-link"] {
            #expect(L.Family.auditAction(action) != nil, "\(action)")
        }
        #expect(AuditModel.words("auth.login") == String(localized: L.Family.auditAction("auth.login")!))
        #expect(AuditModel.words("future.thing") == "future.thing")
        var russian = L.Family.auditAction("auth.recover")!
        russian.locale = Locale(identifier: "ru")
        #expect(String(localized: russian) == "Доступ восстановлен")
    }

    @Test func theHubLogShowsWordsForModuleAlertAndPersonActions() throws {
        let web = try String(contentsOf: URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appending(path: "web/src/i18n/en.json"), encoding: .utf8)
        let words = try #require(try JSONSerialization.jsonObject(with: Data(web.utf8)) as? [String: String])
        let actions = words.keys.filter { $0.hasPrefix("audit.action.") }.map { String($0.dropFirst("audit.action.".count)) }
        #expect(actions.count >= 20)
        for action in actions {
            var resource = try #require(L.Family.auditAction(action), "\(action)")
            resource.locale = Locale(identifier: "en")
            #expect(String(localized: resource) == words["audit.action.\(action)"], "\(action)")
        }
        var russian = try #require(L.Family.auditAction("module.deploy"))
        russian.locale = Locale(identifier: "ru")
        #expect(String(localized: russian) == "Модуль установлен")
    }

    @Test func tilesFollowTheActionsPrefix() {
        #expect(AuditModel.look("auth.login").symbol == "key.fill")
        #expect(AuditModel.look("oauth.grant.create").color == .green)
        #expect(AuditModel.look("module.deploy").color == .blue)
        #expect(AuditModel.look("account.recovery.create").color == .indigo)
        #expect(AuditModel.look("admin.setup-link").color == .orange)
        #expect(AuditModel.look("other").symbol == "clock.arrow.circlepath")
    }

    @Test func daysAreTodayYesterdayOrTheDate() throws {
        let calendar = Calendar(identifier: .gregorian)
        let now = try #require(calendar.date(from: DateComponents(year: 2026, month: 12, day: 8, hour: 12)))
        #expect(AuditModel.day(now.addingTimeInterval(-3600), now: now, calendar: calendar) == String(localized: L.Family.auditToday))
        #expect(AuditModel.day(now.addingTimeInterval(-86_400), now: now, calendar: calendar) == String(localized: L.Family.auditYesterday))
        #expect(AuditModel.day(now.addingTimeInterval(-3 * 86_400), now: now, calendar: calendar) == AppFormat.day(now.addingTimeInterval(-3 * 86_400)))
    }
}

/// F12 and F13.
@Suite("Delete everything")
@MainActor
struct DeleteModelTests {
    private func model(_ app: FamilyApp) async -> DeleteModel {
        let family = FamilyModel(hub: app.hub)
        await family.load()
        return DeleteModel(hub: app.hub, family: family)
    }

    @Test func theButtonWaitsForTheFamilysName() async throws {
        let app = try await FamilyApp.make()
        let delete = await model(app)
        #expect(delete.familyName == "Наша семья")
        #expect(!delete.matches)
        delete.typed = "наша семья"
        #expect(!delete.matches, "the name is case sensitive, as on the web")
        delete.typed = " Наша семья "
        #expect(delete.matches)
        #expect(delete.modules.map(\.id).sorted() == ["photos", "school"])
    }

    @Test func deletingAsksForAStepUpAndTellsTheApp() async throws {
        let app = try await FamilyApp.make()
        let delete = await model(app)
        delete.typed = "Наша семья"
        var told = false
        delete.onDeleted = { told = true }
        await delete.delete()
        #expect(told)
        #expect(app.ceremony.count == 1)
        #expect(await app.fake.currentSession() == nil, "the family and its session are gone")
    }

    @Test func aServiceThatFailsKeepsTheFamilyUntilARetryWorks() async throws {
        let app = try await FamilyApp.make(.deleteFails, stepUpFresh: true)
        let delete = await model(app)
        delete.typed = "Наша семья"
        var told = 0
        delete.onDeleted = { told += 1 }
        await delete.delete()
        #expect(told == 0)
        #expect(delete.isRetry)
        var expected = L.Family.deleteUpstream("Школьный дневник")
        expected.locale = Locale(identifier: "ru")
        // the failure names the service as its tab does
        let failure = try #require(delete.failure)
        let school = try #require(delete.modules.first { $0.id == "school" })
        #expect(school.tab != nil)
        #expect(String(localized: failure).contains(school.displayName(AppLanguage.tag)))
        await delete.delete()
        #expect(told == 1)
        #expect(!delete.isRetry)
    }

    @Test func aServiceThatIsNotInstalledSaysSo() async throws {
        let app = try await FamilyApp.make(.deleteKept, stepUpFresh: true)
        let delete = await model(app)
        delete.typed = "Наша семья"
        await delete.delete()
        let failure = try #require(delete.failure)
        #expect(String(localized: failure).contains("weather"))
        #expect(String(localized: failure) != String(localized: L.Family.deleteUpstream("weather")))
    }

    @Test func aCancelledStepUpChangesNothing() async throws {
        let app = try await FamilyApp.make()
        app.ceremony.failure = .cancelled
        let delete = await model(app)
        delete.typed = "Наша семья"
        var told = false
        delete.onDeleted = { told = true }
        await delete.delete()
        #expect(!told && delete.failure == nil && delete.error == nil)
    }

    @Test func aWrongNameNeverCallsTheHub() async throws {
        let app = try await FamilyApp.make(stepUpFresh: true)
        let delete = await model(app)
        delete.typed = "Другая"
        await delete.delete()
        #expect(app.ceremony.count == 0)
        #expect(try await app.fake.account().name == "Наша семья")
    }

    @Test func theFarewellForgetsTheHubItsKeyAndShowsOnceUntilClosed() async throws {
        let app = try await FamilyApp.make(origin: TestOrigins.other)
        let family = FamilyModel(hub: app.hub)
        await family.load()
        let delete = DeleteModel(hub: app.hub, family: family)
        delete.typed = "Наша семья"
        delete.onDeleted = { [model = app.model] in await model.accountDeleted() }
        await delete.delete()
        #expect(app.model.showsFarewell)
        #expect(app.model.active == nil)
        #expect(app.model.hubs.isEmpty)
        #expect(app.forgotten.origins == [TestOrigins.other])
        await app.model.closeFarewell()
        #expect(!app.model.showsFarewell)
        #expect(app.model.rootOnboarding != nil, "no other hub: the welcome")
    }

    @Test func closingTheFarewellGoesToTheNextSavedHub() async throws {
        let first = FakeHub(stepUpFresh: true, origin: TestOrigins.main)
        let second = FakeHub(scenario: .member, origin: TestOrigins.second)
        let app = await TestApp.make([first, second])
        #expect(app.model.hubs.count == 2)
        let hub = try #require(app.model.active)
        let family = FamilyModel(hub: hub)
        await family.load()
        let delete = DeleteModel(hub: hub, family: family)
        delete.typed = "Наша семья"
        delete.onDeleted = { [model = app.model] in await model.accountDeleted() }
        await delete.delete()
        #expect(app.model.showsFarewell)
        await app.model.closeFarewell()
        #expect(app.model.active?.origin == TestOrigins.second)
        #expect(app.model.hubs.map(\.origin) == [TestOrigins.second])
        #expect(app.model.rootOnboarding == nil)
    }
}
