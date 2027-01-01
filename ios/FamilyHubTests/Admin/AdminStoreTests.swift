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
    let store: AdminStore

    init() async throws {
        let clock = clock
        fake = FakeHub(stepUpFresh: true, origin: TestOrigins.main, now: { clock.now })
        app = await TestApp.make([fake])
        hub = try #require(app.model.active)
        store = AdminStore(hub: hub)
    }

    private func module(_ id: String) throws -> AdminModule { try #require(store.module(id)) }

    // MARK: Reads

    @Test func theRootReadsEverythingAtOnce() async throws {
        await store.refresh()
        #expect(store.modules?.map(\.id) == ["school", "photos", "hello"])
        #expect(store.accounts?.count == 3)
        #expect(store.kept.map(\.id) == ["weather"])
        #expect(store.kept.first?.keptIn == 2)
        #expect(store.allowlist?.patterns.count == 5)
        #expect(store.alerts?.isEmpty == true)
    }

    @Test func aFailedReadShowsItsErrorUntilItWorks() async throws {
        let other = FakeHub(stepUpFresh: true, origin: TestOrigins.second)
        let scripted = ScriptedHub(other)
        let app = await TestApp.make([other], scripted: [scripted])
        let hub = try #require(app.model.active)
        let store = AdminStore(hub: hub)
        hub.data.reset()
        await scripted.fail("adminModules", with: HubError(code: .other("internal"), status: 500))
        await store.refresh()
        #expect(store.modules == nil && hub.data.failure(.adminModules) != nil)
        #expect(hub.data.isWhole(.admin) && store.accounts != nil, "the rest of the tab shows")
        await store.refresh()
        #expect(store.modules != nil && hub.data.failure(.adminModules) == nil)
    }

    @Test func alertsReachTheModuleRow() async throws {
        let trouble = FakeHub(scenario: .trouble, stepUpFresh: true, origin: TestOrigins.main)
        let app = await TestApp.make([trouble])
        let hub = try #require(app.model.active)
        let store = AdminStore(hub: hub)
        await store.refresh()
        #expect(store.alerts(of: "school").accounts.map(\.account) == ["acc_kowalscy"])
        #expect(try #require(store.module("hello")).state == .failed)
        await hub.data.refresh(.alerts)
        #expect(store.telegram?.tokenSet == true && store.telegram?.watched == ["school"])
    }

    @Test func aReleaseCheckIsReadOnceAndCanBeRefreshed() async throws {
        await store.refresh()
        #expect(store.isAskingRelease("school"))
        await store.loadRelease("school")
        #expect(!store.isAskingRelease("school"))
        #expect(UpdateLook(store.release("school")) == .update(from: "v1.4.0", to: "v1.5.0"))
        #expect(store.release("school")?.latest?.url == "https://github.com/example/school-module/releases/tag/v1.5.0")
        try await store.checkRelease("photos")
        if case .latest = UpdateLook(store.release("photos")) {} else { Issue.record("photos should be on the latest version") }
    }

    // MARK: Families

    @Test func aNewFamilyComesWithItsOwnersInviteAndShowsInTheList() async throws {
        await store.refresh()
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
        await store.refresh()
        let family = try #require(store.accounts?.first { $0.name == "Новаки" })
        await #expect(throws: HubError.self) { try await store.deleteFamily(family, typed: "Nowak") }
        #expect(store.accounts?.count == 3)
        try await store.deleteFamily(family, typed: "Новаки")
        #expect(store.accounts?.count == 2)
    }

    @Test func anOwnersRecoveryLinkShowsInTheListAndIsWithdrawnWithoutError() async throws {
        await store.refresh()
        let owner = try #require(store.accounts?.first { $0.id == "acc_kowalscy" }?.owners?.first)
        #expect(owner.recovery.link == nil)
        // The Family tab's sheet makes the link on the hub's route; this tab reads the list again afterwards.
        let model = RecoveryModel(hub: hub, person: PersonRef(id: owner.id, name: owner.name), route: .hub)
        await model.create()
        guard case .link = model.phase else { Issue.record("expected the link"); return }
        await store.refresh()
        #expect(store.accounts?.first { $0.id == "acc_kowalscy" }?.owners?.first?.recovery.link != nil)
        try await store.withdrawRecovery(for: owner)
        #expect(store.accounts?.first { $0.id == "acc_kowalscy" }?.owners?.first?.recovery.link == nil)
        // Withdrawing a link that is gone already is not an error.
        try await store.withdrawRecovery(for: owner)
    }

    // MARK: Modules

    private func finishJobs() { clock.advance(60) }

    @Test func stoppingAModuleStartsAJobThatEndsWithItStopped() async throws {
        await store.refresh()
        let job = try await store.run(.stop, on: try module("school"))
        #expect(job.kind == "stop")
        let model = JobModel(job, interval: .milliseconds(5))
        finishJobs()
        await model.run(on: hub)
        #expect(model.outcome == .succeeded)
        await store.jobEnded(on: "school")
        #expect(try module("school").state == .stopped)
    }

    @Test func aModuleActionNamesTheModuleInTheFaceIDWords() async throws {
        await store.refresh()
        await fake.expireStepUp()
        _ = try await store.run(.rollback, on: try module("school"))
        #expect(app.ceremony.reasons.first?.contains("roll back") == true)
        #expect(app.ceremony.reasons.first?.contains("Школьный дневник") == true)
    }

    @Test func removingAModuleKeepingItsDataLeavesItKept() async throws {
        await store.refresh()
        // A family has data of it: «Hello» was never switched on, so nothing of it would be kept.
        let job = try #require(try await store.remove(try module("photos"), wipe: false))
        #expect(job.kind == "remove")
        finishJobs()
        await store.jobEnded(on: "photos")
        #expect(store.module("photos") == nil)
        #expect(store.kept.contains { $0.id == "photos" })
    }

    @Test func aKeptModulesDataIsErasedOnlyWithItsIDTyped() async throws {
        await store.refresh()
        await #expect(throws: HubError.self) { _ = try await store.wipeKept("weather", typed: "weathe") }
        let job = try #require(try await store.wipeKept("weather", typed: "weather"))
        #expect(job.kind == "wipe")
        finishJobs()
        await store.jobEnded(on: "weather")
        #expect(store.kept.isEmpty)
    }

    @Test func visibilityAndSecretsAreSaved() async throws {
        await store.refresh()
        try await store.setVisibility(try module("school"), Visibility(all: false, accounts: ["acc_family"]))
        #expect(try module("school").visibility == Visibility(all: false, accounts: ["acc_family"]))
        try await store.saveSecrets(try module("school"), values: ["API_TOKEN": "value"])
        await #expect(throws: HubError.self) { try await store.saveSecrets(try module("school"), values: ["bad name": "x"]) }
    }

    // MARK: Alerts

    @Test func telegramIsSavedAndTheTokenNeverComesBack() async throws {
        await hub.data.refresh(.alerts)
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
        await hub.data.refresh(.alerts)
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

    @Test func aWatchSwitchMovesAtOnceAndSendsTheOthersOnTheirWay() async throws {
        await hub.data.refresh(.alerts)
        async let school: Void = store.setWatched("school", on: true)
        async let photos: Void = store.setWatched("photos", on: true)
        _ = try await (school, photos)
        #expect(store.watching.isEmpty)
        #expect(store.telegram?.watched == ["photos", "school"])
    }

    /// The sheet opened before Telegram was read had an empty chat, and «Save» sent it.
    @Test func theTelegramSheetStartsFromTheChatThatIsSet() async throws {
        _ = try await fake.updateTelegramSettings(TelegramUpdate(chatID: "-1001234567890"))
        #expect(!hub.data.isWhole(.alerts) && store.telegram == nil, "no row to open it from yet")
        await hub.data.refresh(.alerts)
        #expect(hub.data.isWhole(.alerts))
        #expect(TelegramDraft(try #require(store.telegram)).chat == "-1001234567890")
    }

    // MARK: One step per write

    /// A tab on a hub whose lists answer when the test says.
    private func heldHub() async throws -> (TestApp, ScriptedHub, AdminNav) {
        let other = FakeHub(stepUpFresh: true, origin: TestOrigins.second)
        let scripted = ScriptedHub(other)
        let app = await TestApp.make([other], scripted: [scripted])
        let store = AdminStore(hub: try #require(app.model.active))
        await store.refresh()
        return (app, scripted, AdminNav(store: store))
    }

    private func wait(for scripted: ScriptedHub, _ method: String) async throws {
        for _ in 0..<400 where await scripted.waitingAtGate(method) == 0 { try await Task.sleep(for: .milliseconds(5)) }
        #expect(await scripted.waitingAtGate(method) > 0, "\(method) was asked")
    }

    @Test func aRemovedModulesPageClosesBeforeTheModuleIsGone() async throws {
        let (app, scripted, nav) = try await heldHub()
        let hello = try #require(nav.store.module("hello"))
        nav.path = [.module("hello")]
        let job = try #require(try await nav.store.remove(hello, wipe: false))
        nav.sheet = .job(JobRun(job: job, kind: .remove, moduleID: "hello", moduleName: "Hello"))
        await scripted.hold("adminModules")
        let removed = Task { await nav.removed("hello") }
        try await wait(for: scripted, "adminModules")
        #expect(nav.path.isEmpty && nav.sheet == nil)
        #expect(nav.store.module("hello") != nil, "the page slides away as it was")
        await scripted.release("adminModules")
        await removed.value
        withExtendedLifetime(app) {}
    }

    @Test func anActionSpinsFromTheTapToItsJobsSheetAndOnlyOneRuns() async throws {
        let (app, scripted, nav) = try await heldHub()
        let school = try #require(nav.store.module("school"))
        await scripted.hold("stop")
        let stopping = Task { await nav.run(.stop, school) }
        try await wait(for: scripted, "stop")
        #expect(nav.starts(.stop, on: "school") && !nav.starts(.start, on: "school") && !nav.starts(.stop, on: "hello"))
        #expect(nav.sheet == nil)
        await nav.run(.rollback, school)
        await nav.remove(school, wipe: false)
        #expect(await scripted.count("rollback") == 0)
        #expect(await scripted.count("removeModule") == 0)
        await scripted.release("stop")
        await stopping.value
        #expect(nav.starting == nil)
        guard case .job(let run) = nav.sheet else { Issue.record("expected the job's sheet"); return }
        #expect(run.kind == .stop && run.moduleID == "school")

        // A refusal ends it too.
        nav.sheet = nil
        await scripted.fail("stop", with: HubError(code: .other("busy"), status: 409))
        await nav.run(.stop, school)
        #expect(nav.starting == nil && nav.sheet == nil && nav.error != nil)
        withExtendedLifetime(app) {}
    }

    @Test func aDeletedFamilysSheetClosesBeforeTheFamilyIsGone() async throws {
        let (app, scripted, nav) = try await heldHub()
        let family = try #require(nav.store.accounts?.first { $0.name == "Новаки" })
        var closed = false
        await scripted.hold("adminAccounts")
        let deleted = Task { try await nav.store.deleteFamily(family, typed: "Новаки") { closed = true } }
        try await wait(for: scripted, "adminAccounts")
        #expect(closed && nav.store.accounts?.contains { $0.id == family.id } == true)
        await scripted.release("adminAccounts")
        try await deleted.value
        #expect(nav.store.accounts?.contains { $0.id == family.id } == false)
        withExtendedLifetime(app) {}
    }

    @Test func aJobsEndIsShownAfterWhatItChangedWasRead() async throws {
        await store.refresh()
        let model = JobModel(try await store.run(.stop, on: try module("school")), interval: .milliseconds(5))
        var order: [String] = []
        model.onEnd = { [store] job in
            #expect(model.outcome == nil && job.state == .succeeded)
            await store.jobEnded(on: "school")
            order.append("read")
        }
        finishJobs()
        await model.run(on: hub)
        #expect(order == ["read"] && model.outcome == .succeeded)
        #expect(try module("school").state == .stopped)
        await model.run(on: hub)
        #expect(order == ["read"], "an end is told once")
    }

    // MARK: Polling

    /// Whether the app was in front was asked once, when the page opened.
    @Test func aPageOpenedWhileTheAppIsNotInFrontReadsOnceItIs() async {
        var front = false, reads = 0
        let polling = Task { await pace(every: .milliseconds(5), isFront: { front }) { reads += 1 } }
        try? await Task.sleep(for: .milliseconds(60))
        #expect(reads == 0)
        front = true
        for _ in 0..<400 where reads < 2 { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(reads >= 2)
        polling.cancel()
        await polling.value
    }
}
