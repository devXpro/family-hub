import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The app shows the last snapshot first (stale-while-revalidate): a launch with a snapshot is ready at once, reads the
/// hub again quietly, and still obeys the hub's discovery and the session; every way out of a hub deletes its snapshot;
/// nothing secret is ever written.
@Suite("Snapshots: the launch, reading again, wiping")
@MainActor
struct SnapshotLaunchTests {
    private let origin = TestOrigins.main

    private func tempStore() -> SnapshotStore {
        SnapshotStore(directory: FileManager.default.temporaryDirectory
            .appendingPathComponent("app-snapshots-\(UUID().uuidString)", isDirectory: true), salt: SnapshotStore.makeSalt())
    }

    /// The first launch on a hub: every screen reads once, as a person going through the tabs would, and the snapshot
    /// is written.
    private func firstLaunch(_ fake: FakeHub, store: SnapshotStore, scripted: [ScriptedHub] = []) async throws
        -> (TestApp, ActiveHub) {
        let app = await TestApp.make([fake], scripted: scripted, snapshots: store)
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        await hub.refreshBadges()
        await ServicesModel(hub: hub, app: app.model).load()
        await FamilyModel(hub: hub).load()
        await ModuleTabModel(moduleID: "school", label: "School", hub: hub, app: app.model).load()
        await NotifySettingsModel(hub: hub, push: app.model.push).load()
        await PasskeysModel(hub: hub, makeCeremony: { FakeCeremony() }, forgetKeys: {}).load()
        await SessionsModel(hub: hub).load()
        await AdminStore(hub: hub).refresh()
        await hub.snapshotSettled()
        #expect(await store.read(origin: origin, personID: "per_alice") != nil)
        return (app, hub)
    }

    /// The app launched again with the hubs it saved (the hub may be offline meanwhile: nothing is read to seed it).
    private func relaunch(_ fakes: [FakeHub], saved: [SavedHub], store: SnapshotStore,
                          conditions: FakeHub.Conditions? = nil) async -> TestApp {
        if let conditions { for fake in fakes { await fake.setConditions(conditions) } }
        let app = await TestApp.make(fakes, seeded: false, snapshots: store)
        for hub in saved { app.model.remember(hub) }
        app.model.restartFromSavedHubs()
        await app.model.start()
        await app.model.active?.ahead?.value
        return app
    }

    // MARK: The launch

    @Test func aLaunchWithASnapshotAndTheHubOfflineShowsTheContent() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (first, _) = try await firstLaunch(fake, store: store)

        let app = await relaunch([fake], saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(app.model.active)

        // Ready, with the banner: no connecting screen, no offline screen.
        #expect(hub.state == .ready)
        #expect(hub.connection.problem == .deviceOffline)
        #expect(hub.me?.person.id == "per_alice")
        #expect(hub.document != nil)
        #expect(hub.moduleTabs?.contains { $0.id == "school" } == true)
        #expect(app.model.tab == .module("school")) // the leftmost tab, at once
        // Every screen draws at once: no placeholder.
        let services = ServicesModel(hub: hub, app: app.model)
        #expect(services.account != nil && !services.cards.isEmpty && services.connections != nil)
        let family = FamilyModel(hub: hub)
        #expect(family.account != nil && family.passkeyCount != nil && family.sessionCount != nil)
        #expect(ModuleTabModel(moduleID: "school", label: "School", hub: hub, app: app.model).screen != nil)
        #expect(NotifySettingsModel(hub: hub, push: app.model.push).settings != nil)
        #expect(PasskeysModel(hub: hub, makeCeremony: { FakeCeremony() }, forgetKeys: {}).passkeys != nil)
        #expect(SessionsModel(hub: hub).sessions != nil)
        let admin = AdminStore(hub: hub)
        #expect(admin.modules != nil && admin.accounts != nil && admin.alerts != nil && admin.allowlist != nil)
        #expect(hub.data[.icons] != nil)
        // Nothing of them comes in later: each screen is whole from the snapshot alone.
        for screen in [Screen.bar, .services, .family, .passkeys, .sessions, .notify] {
            #expect(hub.data.isWhole(screen), "\(screen.name) is whole in the first frame")
        }

        // Reading again while offline keeps what is on screen, without an alert.
        await services.load(force: true)
        #expect(services.account != nil && services.loadError == nil && services.error == nil)
    }

    @Test func withoutASnapshotTheLaunchConnectsAsBefore() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let me = try await fake.me()
        let saved = SavedHub(origin: origin, name: me.account.name, personID: me.person.id,
                             personName: me.person.name, lastUsedAt: Date())
        let app = await relaunch([fake], saved: [saved], store: tempStore(),
                                 conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(app.model.active)
        guard case .unreachable = hub.state else {
            Issue.record("expected the offline screen, got \(hub.state)")
            return
        }
    }

    // MARK: Reading again

    @Test func readingAgainAppliesAChangeAndLeavesTheRestAlone() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (first, _) = try await firstLaunch(fake, store: store)
        try await fake.setModuleEnabled(id: "photos", enabled: false)
        _ = try await fake.renamePasskey(id: "pk_mac", name: "Work laptop")

        // The hub does not answer while the app starts: what is on screen is the snapshot's.
        let app = await relaunch([fake], saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(offline: true))
        await fake.setConditions(FakeHub.Conditions())
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)

        let services = ServicesModel(hub: hub, app: app.model)
        let before = services.allCards
        #expect(services.card("photos")?.enabled == true) // the snapshot
        await services.load(force: true)
        let after = services.allCards
        #expect(services.card("photos")?.enabled == false)
        // The same rows, in the same order; only the changed one differs.
        #expect(after.map(\.id) == before.map(\.id))
        #expect(after.first { $0.id == "school" } == before.first { $0.id == "school" })

        let passkeys = PasskeysModel(hub: hub, makeCeremony: { FakeCeremony() }, forgetKeys: {})
        let keysBefore = try #require(passkeys.passkeys)
        await passkeys.load()
        let keysAfter = try #require(passkeys.passkeys)
        #expect(keysAfter.map(\.id) == keysBefore.map(\.id))
        #expect(keysAfter.first { $0.id == "pk_mac" }?.name == "Work laptop")
        #expect(keysAfter.first { $0.id == "pk_iphone" }?.name == keysBefore.first { $0.id == "pk_iphone" }?.name)

        // The change reaches the snapshot.
        await hub.snapshotSettled()
        let kept = try #require(await store.read(origin: origin, personID: "per_alice"))
        #expect(kept.account?.modules.first { $0.id == "photos" }?.enabled == false)
        #expect(kept.passkeys?.first { $0.id == "pk_mac" }?.name == "Work laptop")
    }

    @Test func aHubThatNowBlocksDiscoveryIsBlocked() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        _ = try await firstLaunch(fake, store: store)

        await fake.setConditions(FakeHub.Conditions(discovery: .nativeSessionsOff))
        let app = await TestApp.make([fake], snapshots: store)
        let hub = try #require(app.model.active)
        guard case .blocked(.notAllowed) = hub.state else {
            Issue.record("expected the hub blocked, got \(hub.state)")
            return
        }
    }

    @Test func aStepUpNeverTrustsTheSnapshotsDiscovery() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (first, _) = try await firstLaunch(fake, store: store)
        // Launched offline: the tabs show the snapshot, discovery not read again yet.
        let app = await relaunch([fake], saved: first.model.hubs, store: store,
                                 conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)

        // The hub is back, and no longer lets apps in; a write that needs a step-up reads discovery first.
        await fake.setConditions(FakeHub.Conditions(discovery: .nativeSessionsOff))
        await fake.expireStepUp()
        await #expect(throws: CancellationError.self) {
            _ = try await hub.call(stepUp: L.Family.stepUpInviteRevoke) {
                try await $0.createInvite(InviteRequest(name: "Carlos"))
            }
        }
        guard case .blocked(.notAllowed) = hub.state else {
            Issue.record("expected the hub blocked, got \(hub.state)")
            return
        }
        #expect(app.ceremony.count == 0)
    }

    @Test func anExpiredSessionGoesToSignInAndTheSnapshotGoes() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        _ = try await firstLaunch(fake, store: store)

        // The client still holds a session, the hub refuses it, and signing in again is cancelled.
        let scripted = ScriptedHub(fake)
        await scripted.fail("me", with: HubError(code: .noSession, status: 401, message: "no session"))
        let app = await TestApp.make([fake], scripted: [scripted], ceremony: FakeCeremony(failure: .cancelled),
                                     snapshots: store)
        let hub = try #require(app.model.active)
        #expect(hub.state == .signedOut(expired: true))
        #expect(hub.snapshot == nil)
        #expect(await store.files().isEmpty)
    }

    @Test func noSessionInTheKeychainGoesToSignIn() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (first, _) = try await firstLaunch(fake, store: store)
        // The record stays; only the session is gone.
        let saved = try #require(first.model.hubs.first)
        await fake.forgetSession()

        let app = await TestApp.make([fake], seeded: false, snapshots: store)
        app.model.remember(saved)
        app.model.restartFromSavedHubs()
        await app.model.start()
        let hub = try #require(app.model.active)
        #expect(hub.state == .signedOut(expired: false))
        #expect(hub.me == nil)
    }

    /// Nobody is signed in: the page is there before the hub answers anything, and signs in with what it read itself. It
    /// stays, its button waiting, until the tabs can be drawn.
    @Test func theSignInPageIsThereAtOnceAndStaysUntilTheTabsAre() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let me = try await fake.me()
        let saved = SavedHub(origin: origin, name: me.account.name, personID: me.person.id, personName: me.person.name,
                             lastUsedAt: Date())
        await fake.forgetSession()
        let scripted = ScriptedHub(fake)
        let app = await TestApp.make([fake], scripted: [scripted], seeded: false)
        app.model.remember(saved)
        app.model.restartFromSavedHubs()
        await app.model.start()
        let hub = try #require(app.model.active)
        #expect(hub.state == .signedOut(expired: false) && hub.showsSignIn)
        #expect(hub.document == nil, "the page asks the hub itself")

        let flow = SignInFlow(origin: origin, hub: hub, model: app.model)
        await flow.start()
        await scripted.hold("account")
        let signIn = Task { await flow.signIn() }
        #expect(await eventually { await scripted.waitingAtGate("account") > 0 })
        #expect(hub.state == .ready && hub.isOpening)
        #expect(hub.showsSignIn && flow.busy, "no empty page between the two")
        await scripted.release("account")
        await signIn.value
        #expect(!hub.showsSignIn && !hub.isOpening)
        #expect(hub.data.isWhole(.bar) && hub.moduleTabs?.isEmpty == false)
    }

    /// The hub's own website signs the person in (`AppConnectFlow`): the page that opened it stays too.
    @Test func aSignInElsewhereGoesOnWithTheHubWhosePageIsTheScreen() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        let (document, api, me) = (try #require(hub.document), try #require(hub.api), try #require(hub.me))
        await hub.endSession(expired: false)
        let shell = hub.shell
        await fake.nextSignIn(as: me.person.id)
        let signedIn = try await fake.loginFinish(credential: Data())
        await app.model.adopt(signedIn, origin: origin, document: document, api: api, showsNotice: false)
        #expect(app.model.active === hub && hub.shell == shell, "the same page all the way")
        #expect(hub.state == .ready && !hub.showsSignIn)
        let used = try #require(app.model.hubs.first?.lastUsedAt)
        #expect(abs(hub.saved.lastUsedAt.timeIntervalSince(used)) < 1, "the record that was saved (to the second)")
    }

    @Test func whatIsNotTheHubsIsKnownAheadOfItsPages() async throws {
        let app = await TestApp.make([FakeHub(scenario: .default, stepUpFresh: true, origin: origin)])
        #expect(app.model.hubsWithSession == [origin], "the Hub page slides in whole")
        #expect(app.model.push.knowsPermission, "and so does Notifications")
    }

    // MARK: Wiping

    @Test func signingOutWipesTheSnapshot() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (app, hub) = try await firstLaunch(fake, store: store)
        LiveShape(width: 390, height: 844, bar: .words).keep(for: "wipe-test", in: .standard)
        await hub.signOut()
        #expect(hub.snapshot == nil)
        #expect(LiveShape.last(of: "wipe-test", in: .standard) == nil, "nor the size of a page they looked at")
        #expect(await store.files().isEmpty)
        // A read that lands after signing out writes nothing.
        hub.keep { $0.connections = [] }
        await hub.snapshotSettled()
        #expect(await store.files().isEmpty)
        withExtendedLifetime(app) {} // the hub holds its app weakly
    }

    @Test func removingTheHubWipesItsSnapshot() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (app, _) = try await firstLaunch(fake, store: store)
        let saved = try #require(app.model.hubs.first)
        await app.model.remove(saved)
        #expect(await store.files().isEmpty)
    }

    @Test func removingAnotherSavedHubWipesItsSnapshotOnly() async throws {
        let store = tempStore()
        let main = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let second = FakeHub(scenario: .member, origin: TestOrigins.second)
        let app = await TestApp.make([main, second], snapshots: store)
        let active = try #require(app.model.active)
        #expect(active.origin == origin)
        await store.write(HubSnapshot(origin: TestOrigins.second, personID: "per_bob"))
        await active.snapshotSettled()

        let other = try #require(app.model.hubs.first { $0.origin == TestOrigins.second })
        await app.model.remove(other)
        #expect(await store.read(origin: TestOrigins.second, personID: "per_bob") == nil)
        #expect(await store.read(origin: origin, personID: "per_alice") != nil)
    }

    @Test func anotherPersonSigningInWipesTheFormerOnesSnapshot() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (app, hub) = try await firstLaunch(fake, store: store)
        let document = try #require(hub.document)
        let api = try #require(hub.api)
        await fake.nextSignIn(as: "per_bob")
        let bob = try await fake.loginFinish(credential: Data())
        #expect(bob.person.id == "per_bob")
        await app.model.adopt(bob, origin: origin, document: document, api: api, showsNotice: false)
        await app.model.active?.snapshotSettled()
        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
        #expect(app.model.active?.snapshot?.personID == "per_bob")
    }

    @Test func signingInToTheHubInUseMakesItsTabsAnew() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        let (shell, document, api, me) = (hub.shell, try #require(hub.document), try #require(hub.api), try #require(hub.me))
        await app.model.adopt(SignedIn(person: me.person, account: me.account), origin: origin, document: document,
                              api: api, showsNotice: false)
        let next = try #require(app.model.active)
        #expect(next !== hub && hub.retired)
        #expect(next.shell != shell, "a tab made for the hub before would go on asking it")
        await next.ahead?.value
        #expect(next.data.isWhole(.services) && !next.isOpening)
    }

    @Test func signingInAgainWithAnotherPersonsKeyLeavesNothingOfTheOneBefore() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (app, hub) = try await firstLaunch(fake, store: store)
        let shell = hub.shell
        let tab = hub.document(of: "school")
        #expect(hub.isOwner && hub.data[.adminModules] != nil && tab.document != nil)

        // The session ends; the next read signs in again, and Bob's key is chosen.
        await fake.nextSignIn(as: "per_bob")
        await fake.endSession()
        await hub.data.refresh(.services, maxAge: .zero)
        #expect(hub.state == .ready)
        #expect(hub.me?.person.id == "per_bob")
        #expect(hub.shell != shell, "the tabs are made anew")
        for _ in 0..<200 where hub.isOpening { try await Task.sleep(for: .milliseconds(20)) }
        #expect(!hub.isOpening)
        // Bob's own, read for him.
        #expect(hub.data.isWhole(.bar) && hub.data[.account] != nil)
        #expect(hub.moduleTabs != nil)
        #expect(hub.data[.adminModules] == nil && hub.badges.admin == 0)
        #expect(hub.document(of: "school") !== tab)
        await hub.snapshotSettled()
        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
        #expect(hub.snapshot?.personID == "per_bob")
        withExtendedLifetime(app) {}
    }

    @Test func aHangingFirstTabKeepsNobodyFromTheOthers() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let scripted = ScriptedHub(fake)
        await scripted.hold("tab")
        let began = ContinuousClock.now
        let app = await TestApp.make([fake], scripted: [scripted], settles: false)
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready && !hub.isOpening)
        #expect(began.duration(to: .now) < ActiveHub.tabHold + .seconds(2))
        #expect(hub.moduleTabs?.isEmpty == false)
        #expect(hub.document(of: "school").document == nil, "it shows its own still bars")
        await scripted.release("tab")
        withExtendedLifetime(app) {}
    }

    @Test func deletingTheFamilyWipesTheSnapshot() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (app, _) = try await firstLaunch(fake, store: store)
        await app.model.accountDeleted()
        #expect(await store.files().isEmpty)
    }

    @Test func aModuleGoneFromTheAccountLosesItsTabDocument() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (app, hub) = try await firstLaunch(fake, store: store)
        #expect(hub.snapshot?.tab("school", language: AppLanguage.tag) != nil)
        try await fake.setModuleEnabled(id: "school", enabled: false)
        await hub.refreshBadges()
        await hub.snapshotSettled()
        #expect(hub.snapshot?.tab("school", language: AppLanguage.tag) == nil)
        let kept = try #require(await store.read(origin: origin, personID: "per_alice"))
        #expect(kept.tab("school", language: AppLanguage.tag) == nil)
        withExtendedLifetime(app) {}
    }

    // MARK: A damaged snapshot

    @Test func aDamagedSnapshotIsIgnored() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        let (first, _) = try await firstLaunch(fake, store: store)
        let url = store.fileURL(origin: origin, personID: "per_alice")
        try Data("{\"schema\":1,\"snapshot\":{\"origin\":\"https://hub.example.org\"".utf8).write(to: url)

        // Offline: without a usable snapshot the launch is the usual offline screen, not the tabs.
        let offline = await relaunch([fake], saved: first.model.hubs, store: store,
                                     conditions: FakeHub.Conditions(offline: true))
        let hub = try #require(offline.model.active)
        guard case .unreachable = hub.state else {
            Issue.record("expected the offline screen, got \(hub.state)")
            return
        }
        #expect(!FileManager.default.fileExists(atPath: url.path))

        // Online again: the usual connect, and a fresh snapshot.
        let online = await relaunch([fake], saved: first.model.hubs, store: store, conditions: FakeHub.Conditions())
        let fresh = try #require(online.model.active)
        #expect(fresh.state == .ready)
        await fresh.snapshotSettled()
        #expect(await store.read(origin: origin, personID: "per_alice")?.me?.person.id == "per_alice")
    }

    // MARK: Nothing secret

    @Test func nothingSecretLandsOnDisk() async throws {
        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        // Secrets the hub knows of: an invite's and a device link's tokens, a setup password, a bot token, a push
        // device's secret.
        let invite = try await fake.createInvite(InviteRequest(name: "Carlos")).url
        let deviceLink = try await fake.createDeviceLink().url
        let password = "correct-horse-battery-staple-42"
        _ = try await fake.putSetup(moduleID: "school", values: ["login": "dana", "password": password])
        let botToken = "123456:AAH-secret_bot_token_value"
        _ = try await fake.updateTelegramSettings(TelegramUpdate(chatID: "-1001234", token: botToken))
        let device = try await fake.registerEntry(in: InMemoryPushKeyStore(), fresh: true)

        let (app, hub) = try await firstLaunch(fake, store: store)
        await hub.data.refresh(.alerts)
        let session = try #require(await fake.currentSession())
        let services = ServicesModel(hub: hub, app: app.model)
        await services.load(force: true)
        await hub.snapshotSettled()

        var secrets = [session.token, password, botToken]
        secrets += [invite, deviceLink].compactMap { $0.components(separatedBy: "#t=").last }
        secrets += [device.secret].compactMap { $0 }
        #expect(secrets.count == 6)
        let files = await store.files()
        #expect(!files.isEmpty)
        for file in files {
            let text = try String(contentsOf: file, encoding: .utf8)
            for secret in secrets {
                #expect(!text.contains(secret), "a secret is in \(file.lastPathComponent)")
            }
            #expect(!text.contains("recovery_notice"))
            #expect(!text.contains("\"token\""))
        }
    }

    @Test func snapshotsStayInTheAppsOwnContainerOutOfBackups() async throws {
        // The app's own Application Support: no app group, so the notification extensions can't read it.
        let directory = try #require(SnapshotStore.defaultDirectory())
        let support = try #require(FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first)
        #expect(directory.path.hasPrefix(support.path))
        #expect(!directory.path.contains("Shared/AppGroup") && !directory.path.contains("Group Containers"))
        #if targetEnvironment(simulator)
        // The simulator keeps files on the Mac's file system, which has no protection class to keep.
        #expect(SnapshotStore.defaultProtection == nil)
        #else
        #expect(SnapshotStore.defaultProtection == .complete)
        #endif
        #expect(SnapshotStore.writeOptions(.complete).contains(.completeFileProtection))

        let store = tempStore()
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: origin)
        _ = try await firstLaunch(fake, store: store)
        let url = store.fileURL(origin: origin, personID: "per_alice")
        #expect(try url.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup == true)
        #expect(try store.directory.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup == true)
    }
}
