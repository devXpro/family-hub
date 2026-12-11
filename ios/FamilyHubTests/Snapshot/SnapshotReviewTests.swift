import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The SR3 review's findings in the app: no session traffic before discovery's verdict (M1), ceremonies on a fresh
/// document only (L1), retired hubs write nothing (L2), leftovers deleted (L3), expiry (L5), and a locked file never
/// overwritten (H3).
@Suite("Snapshots: the review's fixes")
@MainActor
struct SnapshotReviewTests {
    private let origin = TestOrigins.main

    private func tempStore() -> SnapshotStore {
        SnapshotStore(directory: FileManager.default.temporaryDirectory
            .appendingPathComponent("app-snapshots-\(UUID().uuidString)", isDirectory: true), salt: SnapshotStore.makeSalt())
    }

    /// A first launch that reads the screens once, so the snapshot is complete on disk.
    private func firstLaunch(_ fake: FakeHub, store: SnapshotStore) async throws -> TestApp {
        let app = await TestApp.make([fake], snapshots: store)
        let hub = try #require(app.model.active)
        await hub.refreshBadges()
        await ServicesModel(hub: hub, app: app.model).load()
        await FamilyModel(hub: hub).load()
        await hub.snapshotSettled()
        #expect(await store.read(origin: origin, personID: "per_alice") != nil)
        return app
    }

    /// The app launched again with the saved hubs, a scripted client in front of the fake hub.
    private func relaunch(_ fake: FakeHub, scripted: ScriptedHub? = nil, saved: [SavedHub], store: SnapshotStore,
                          conditions: FakeHub.Conditions? = nil) async -> TestApp {
        if let conditions { await fake.setConditions(conditions) }
        let app = await TestApp.make([fake], scripted: scripted.map { [$0] } ?? [], seeded: false, snapshots: store)
        for hub in saved { app.model.remember(hub) }
        app.model.restartFromSavedHubs()
        await app.model.start()
        return app
    }

    // MARK: M1

    @Test func noSessionTrafficReachesAHubWhoseDiscoveryNowRefusesTheApp() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        let scripted = ScriptedHub(fake)
        let app = await relaunch(fake, scripted: scripted, saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(discovery: .nativeSessionsOff))
        let hub = try #require(app.model.active)
        guard case .blocked(.notAllowed) = hub.state else {
            Issue.record("expected the hub blocked, got \(hub.state)")
            return
        }
        // A screen still mounted reads: nothing goes out.
        await ServicesModel(hub: hub, app: app.model).load(force: true)
        await #expect(throws: CancellationError.self) { _ = try await hub.call { try await $0.account() } }
        #expect(await scripted.count("me") == 0)
        #expect(await scripted.count("account") == 0)
        #expect(await scripted.count("connections") == 0)
    }

    @Test func offlineTheCallsWaitForDiscoveryAndSendNothing() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        let scripted = ScriptedHub(fake)
        let app = await relaunch(fake, scripted: scripted, saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        let services = ServicesModel(hub: hub, app: app.model)
        await services.load(force: true)
        #expect(services.account != nil) // the snapshot stays on screen
        #expect(await scripted.count("account") == 0)

        // The hub is back: the first call reads discovery, then goes.
        await fake.setConditions(FakeHub.Conditions())
        await services.load(force: true)
        #expect(hub.documentVerified)
        #expect(await scripted.count("account") == 1)
    }

    // MARK: L1

    @Test func addingAPasskeyNeverUsesTheSnapshotsDiscovery() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        let app = await relaunch(fake, saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(app.model.active)
        #expect(!hub.documentVerified)

        await fake.setConditions(FakeHub.Conditions(discovery: .nativeSessionsOff))
        let passkeys = PasskeysModel(hub: hub, appModel: app.model)
        #expect(await passkeys.add() == false)
        #expect(app.ceremony.count == 0)
        guard case .blocked = hub.state else {
            Issue.record("expected the hub blocked, got \(hub.state)")
            return
        }
    }

    @Test func theSignInScreenOfAHubLaunchedFromTheSnapshotReadsDiscovery() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        let app = await relaunch(fake, saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(app.model.active)
        await hub.signOut()
        #expect(hub.state == .signedOut(expired: false))

        let flow = SignInFlow(origin: origin, hub: hub, model: app.model)
        #expect(flow.phase == .checking)
        await fake.setConditions(FakeHub.Conditions())
        await flow.start()
        #expect(flow.phase == .ready)
    }

    // MARK: L2

    @Test func aHubSwitchedAwayFromWritesNothing() async throws {
        let store = tempStore()
        let main = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let second = FakeHub(scenario: .member, origin: TestOrigins.second)
        let app = await TestApp.make([main, second], snapshots: store)
        let old = try #require(app.model.active)
        #expect(old.origin == origin)
        await old.snapshotSettled()

        let other = try #require(app.model.hubs.first { $0.origin == TestOrigins.second })
        await app.model.activate(other)
        #expect(old.retired)
        await store.deleteAll(origin: origin)

        // A late answer of the old instance: dropped, and nothing reaches the disk.
        await #expect(throws: CancellationError.self) { _ = try await old.call { try await $0.account() } }
        old.keep { $0.connections = [] }
        await old.snapshotSettled()
        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
    }

    @Test func anAnswerThatLandsAfterSigningOutIsDropped() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let app = await TestApp.make([fake], snapshots: store)
        let hub = try #require(app.model.active)
        // A read already at the hub when the person signs out (its answer comes back afterwards).
        let late = Task { @MainActor in
            try await hub.call { api in
                try await Task.sleep(for: .milliseconds(300))
                return try await api.connections()
            }
        }
        try await Task.sleep(for: .milliseconds(50))
        await hub.wipeSnapshot() // as signing out does
        await #expect(throws: CancellationError.self) { _ = try await late.value }
        withExtendedLifetime(app) {}
    }

    // MARK: L3

    @Test func aLaunchWithNoSessionDeletesTheSnapshot() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        await fake.forgetSession()
        let app = await relaunch(fake, saved: first.model.hubs, store: store)
        #expect(app.model.active?.state == .signedOut(expired: false))
        #expect(await store.files().isEmpty)
    }

    @Test func theStartSweepsFilesOfNoSavedHub() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        // A hub removed long ago.
        await store.write(HubSnapshot(origin: TestOrigins.other, personID: "per_dana"))
        let app = await relaunch(fake, saved: first.model.hubs, store: store)
        await app.model.active?.snapshotSettled()
        #expect(await store.read(origin: TestOrigins.other, personID: "per_dana") == nil)
        #expect(await store.files().count == 1)
    }

    // MARK: L5

    @Test func anExpiredSnapshotIsNeitherShownNorKept() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        var stored = try #require(await store.read(origin: origin, personID: "per_alice"))
        var account = try #require(stored.account)
        let i = try #require(account.members.firstIndex { $0.you })
        account.members[i].accessUntil = Date().addingTimeInterval(-60)
        stored.setAccount(account)
        await store.write(stored)

        let app = await relaunch(fake, saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(app.model.active)
        guard case .unreachable = hub.state else {
            Issue.record("expected the offline screen, got \(hub.state)")
            return
        }
        #expect(await store.files().isEmpty)
    }

    // MARK: H3

    @Test func aFileThatCannotBeReadIsNeverOverwritten() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let first = try await firstLaunch(fake, store: store)
        let url = store.fileURL(origin: origin, personID: "per_alice")
        let before = try Data(contentsOf: url)
        // As a locked device: the file is there and can't be read.
        try FileManager.default.setAttributes([.posixPermissions: 0], ofItemAtPath: url.path)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path) }

        let app = await relaunch(fake, saved: first.model.hubs, store: store)
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        await ServicesModel(hub: hub, app: app.model).load(force: true)
        await hub.snapshotSettled()
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
        #expect(try Data(contentsOf: url) == before)

        // Readable again: the snapshot goes on from the file.
        await hub.resumeSnapshot()
        #expect(hub.snapshot?.account != nil)
    }
}
