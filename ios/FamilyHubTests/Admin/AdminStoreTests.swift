import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// A clock a test moves by hand, so the fake hub's jobs finish when the test says.
final class TestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var time = Date()

    var now: Date {
        lock.lock()
        defer { lock.unlock() }
        return time
    }

    func advance(_ seconds: TimeInterval) {
        lock.lock()
        time = time.addingTimeInterval(seconds)
        lock.unlock()
    }
}

/// The Управление store on a fake hub: reads, and every write with its step-up.
@Suite("Admin store")
@MainActor
struct AdminStoreTests {
    let clock = TestClock()
    let fake: FakeHub
    let app: TestApp
    let hub: ActiveHub
    let store = AdminStore()

    init() async throws {
        let clock = clock
        fake = FakeHub(stepUpFresh: true, origin: TestOrigins.builtIn, now: { clock.now })
        app = await TestApp.make([fake])
        hub = try #require(app.model.active)
        store.bind(hub)
    }

    private func module(_ id: String) throws -> AdminModule { try #require(store.module(id)) }

    // MARK: Reads

    @Test func theRootReadsEverythingAtOnce() async throws {
        await store.refreshAll()
        #expect(store.modules?.map(\.id) == ["school", "photos", "hello"])
        #expect(store.accounts?.count == 3)
        #expect(store.kept.map(\.id) == ["weather"])
        #expect(store.kept.first?.keptIn == 2)
        #expect(store.allowlist?.patterns.count == 5)
        #expect(store.alerts?.isEmpty == true)
        #expect(store.icons["school"] != nil)
        #expect(store.icons["photos"] == nil)
    }

    @Test func aFailedReadShowsItsErrorUntilItWorks() async throws {
        let other = FakeHub(stepUpFresh: true, origin: TestOrigins.second)
        let scripted = ScriptedHub(other)
        let app = await TestApp.make([other], scripted: [scripted])
        let store = AdminStore()
        store.bind(try #require(app.model.active))
        await scripted.fail("adminModules", with: HubError.unreachable())
        await store.refreshModules()
        #expect(store.modules == nil && store.modulesError != nil)
        await store.refreshModules()
        #expect(store.modules != nil && store.modulesError == nil)
    }

    @Test func alertsReachTheModuleRow() async throws {
        let trouble = FakeHub(scenario: .trouble, stepUpFresh: true, origin: TestOrigins.builtIn)
        let app = await TestApp.make([trouble])
        let store = AdminStore()
        store.bind(try #require(app.model.active))
        await store.refreshAll()
        #expect(store.alerts(of: "school").accounts.map(\.account) == ["acc_kowalscy"])
        #expect(try #require(store.module("hello")).state == .failed)
        #expect(store.telegram == nil)
        await store.refreshTelegram()
        #expect(store.telegram?.tokenSet == true && store.telegram?.watched == ["school"])
    }

    @Test func aReleaseCheckIsReadOnceAndCanBeRefreshed() async throws {
        await store.refreshModules()
        await store.loadRelease("school")
        #expect(UpdateLook(store.releases["school"]) == .update(from: "v1.4.0", to: "v1.5.0", url: URL(string: "https://github.com/example/school-module/releases/tag/v1.5.0")))
        try await store.refreshRelease("photos", refresh: true)
        if case .latest = UpdateLook(store.releases["photos"]) {} else { Issue.record("photos should be on the latest version") }
    }

    // MARK: Families

    @Test func aNewFamilyComesWithItsOwnersInviteAndShowsInTheList() async throws {
        await store.refreshAccounts()
        let created = try await store.createFamily(name: "Rivera", owner: "Dana")
        #expect(created.account.name == "Rivera")
        #expect(created.invite.url.hasPrefix("https://hub.example.org/join#t="))
        #expect(store.accounts?.contains { $0.name == "Rivera" } == true)
    }

    @Test func creatingAFamilyAsksForFaceIDWhenTheWindowRanOut() async throws {
        await fake.expireStepUp()
        _ = try await store.createFamily(name: "Rivera", owner: "Dana")
        #expect(app.ceremony.count == 1)
        #expect(app.ceremony.reasons.first?.contains("create a family") == true)
    }

    @Test func aCancelledFaceIDCreatesNothing() async throws {
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        await #expect(throws: CancellationError.self) { _ = try await store.createFamily(name: "Rivera", owner: "Dana") }
        #expect(try await fake.adminAccounts().count == 3)
    }

    @Test func aFamilyIsDeletedOnlyWithItsNameTyped() async throws {
        await store.refreshAccounts()
        let family = try #require(store.accounts?.first { $0.name == "Новаки" })
        await #expect(throws: HubError.self) { try await store.deleteFamily(family, typed: "Nowak") }
        #expect(store.accounts?.count == 3)
        try await store.deleteFamily(family, typed: "Новаки")
        #expect(store.accounts?.count == 2)
    }

    @Test func anOwnersRecoveryLinkIsMadeShownAndWithdrawn() async throws {
        await store.refreshAccounts()
        let owner = try #require(store.accounts?.first { $0.id == "acc_kowalscy" }?.owners?.first)
        #expect(owner.recovery == nil)
        let link = try await store.issueRecovery(for: owner)
        #expect(link.person.id == owner.id)
        #expect(link.url.hasPrefix("https://hub.example.org/join#t="))
        try await Task.sleep(for: .milliseconds(200))
        let live = store.accounts?.first { $0.id == "acc_kowalscy" }?.owners?.first?.recovery
        #expect(live != nil)
        try await store.withdrawRecovery(for: owner)
        try await Task.sleep(for: .milliseconds(200))
        #expect(store.accounts?.first { $0.id == "acc_kowalscy" }?.owners?.first?.recovery == nil)
        // Withdrawing a link that is gone already is not an error.
        try await store.withdrawRecovery(for: owner)
    }

    @Test func recoveryAsksForFaceIDAndNamesTheOwner() async throws {
        await fake.expireStepUp()
        await store.refreshAccounts()
        let owner = try #require(store.accounts?.first { $0.id == "acc_kowalscy" }?.owners?.first)
        _ = try await store.issueRecovery(for: owner)
        #expect(app.ceremony.reasons.first?.contains(owner.name) == true)
    }

    @Test func recoveryOfANonOwnerIsRefusedWithoutALink() async throws {
        let ola = AdminOwner(id: "per_ola", name: "Оля")
        await #expect(throws: HubError.self) { _ = try await store.issueRecovery(for: ola) }
    }

    // MARK: Modules

    private func finishJobs() { clock.advance(60) }

    @Test func stoppingAModuleStartsAJobThatEndsWithItStopped() async throws {
        await store.refreshModules()
        let job = try await store.run(.stop, on: try module("school"))
        #expect(job.kind == "stop")
        let model = JobModel(job, interval: .milliseconds(5))
        finishJobs()
        await model.run(on: hub)
        #expect(model.job?.state == .succeeded)
        #expect(model.ended)
        await store.jobEnded()
        #expect(try module("school").state == .stopped)
    }

    @Test func aModuleActionNamesTheModuleInTheFaceIDWords() async throws {
        await store.refreshModules()
        await fake.expireStepUp()
        _ = try await store.run(.rollback, on: try module("school"))
        #expect(app.ceremony.reasons.first?.contains("roll back") == true)
        #expect(app.ceremony.reasons.first?.contains("Школьный дневник") == true)
    }

    @Test func removingAModuleKeepingItsDataLeavesItKept() async throws {
        await store.refreshAll()
        let job = try #require(try await store.remove(try module("hello"), wipe: false))
        #expect(job.kind == "remove")
        finishJobs()
        await store.jobEnded()
        #expect(store.module("hello") == nil)
    }

    @Test func aKeptModulesDataIsErasedOnlyWithItsIDTyped() async throws {
        await store.refreshAll()
        await #expect(throws: HubError.self) { _ = try await store.wipeKept("weather", typed: "weathe") }
        let job = try #require(try await store.wipeKept("weather", typed: "weather"))
        #expect(job.kind == "wipe")
        finishJobs()
        await store.jobEnded()
        #expect(store.kept.isEmpty)
    }

    @Test func visibilityAndSecretsAreSaved() async throws {
        await store.refreshModules()
        try await store.setVisibility(try module("school"), Visibility(all: false, accounts: ["acc_family"]))
        #expect(try module("school").visibility == Visibility(all: false, accounts: ["acc_family"]))
        try await store.saveSecrets(try module("school"), values: ["API_TOKEN": "value"])
        await #expect(throws: HubError.self) { try await store.saveSecrets(try module("school"), values: ["bad name": "x"]) }
    }

    // MARK: Alerts

    @Test func telegramIsSavedAndTheTokenNeverComesBack() async throws {
        await store.refreshTelegram()
        #expect(store.telegram?.tokenSet == false)
        try await store.saveTelegram(chatID: "-1001234567890", token: "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ012345678")
        #expect(store.telegram?.chatID == "-1001234567890")
        #expect(store.telegram?.tokenSet == true)
        // An empty token keeps the one that is set.
        try await store.saveTelegram(chatID: "-1001234567891", token: "")
        #expect(store.telegram?.tokenSet == true && store.telegram?.chatID == "-1001234567891")
        try await store.sendTelegramTest()
    }

    @Test func aTestMessageNeedsATokenAndAChat() async throws {
        await #expect(throws: HubError.self) { try await store.sendTelegramTest() }
    }

    @Test func watchingAModuleIsOptimisticAndGoesBackWhenFaceIDIsCancelled() async throws {
        await store.refreshAll()
        await store.refreshTelegram()
        try await store.setWatched("school", on: true)
        #expect(store.telegram?.watched == ["school"])
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        await #expect(throws: CancellationError.self) { try await store.setWatched("photos", on: true) }
        #expect(store.telegram?.watched == ["school"])
        app.ceremony.failure = nil
        try await store.setWatched("school", on: false)
        #expect(store.telegram?.watched.isEmpty == true)
    }
}
