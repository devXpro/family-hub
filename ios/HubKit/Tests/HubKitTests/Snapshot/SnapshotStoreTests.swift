import Foundation
import Testing
@testable import HubKit

/// The snapshots on disk: write, read, wipe, the protection and backup attributes, the schema version, a damaged file
/// and the bounds.
@Suite("Snapshots")
struct SnapshotStoreTests {
    let origin = HubOrigin("https://hub.example.org")!
    let other = HubOrigin("https://family.example.com")!

    private func tempStore(salt: Data = SnapshotStore.makeSalt()) -> SnapshotStore {
        tempStore(at: FileManager.default.temporaryDirectory
            .appendingPathComponent("snapshots-\(UUID().uuidString)", isDirectory: true), salt: salt)
    }

    private func tempStore(at directory: URL, salt: Data = SnapshotStore.makeSalt()) -> SnapshotStore {
        SnapshotStore(directory: directory, salt: salt)
    }

    /// FakeHub's clock: a whole second, so its times are whole milliseconds as the hub's are (a file keeps
    /// milliseconds, as the hub writes them).
    static let clock = Date(timeIntervalSince1970: 1_796_000_000)

    /// Every read the app keeps, from FakeHub's default scenario (Alice, owner and superadmin).
    private func fullSnapshot(_ hub: FakeHub) async throws -> HubSnapshot {
        guard case .document(let document) = try await hub.discovery() else {
            Issue.record("no discovery document")
            return HubSnapshot(origin: hub.origin, personID: "")
        }
        let me = try await hub.me()
        var s = HubSnapshot(origin: hub.origin, personID: me.person.id)
        s.document = document
        s.setMe(me)
        s.setAccount(try await hub.account())
        s.connections = try await hub.connections()
        s.serviceDetails = ["photos": "The photo library does not answer."]
        s.ownSetups = ["school": .configured]
        s.setTab("school", language: "en", try await hub.tab(moduleID: "school", language: "en"))
        s.icons = try await hub.moduleIcons()
        s.passkeys = try await hub.passkeys()
        s.deviceLinks = try await hub.deviceLinks()
        s.sessions = try await hub.sessions()
        s.notify = try await hub.notifySettings()
        s.admin.modules = try await hub.adminModules()
        s.admin.kept = try await hub.keptModules()
        s.admin.alerts = try await hub.alerts()
        s.admin.accounts = try await hub.adminAccounts()
        s.admin.allowlist = try await hub.allowlist()
        return s
    }

    @Test func aSnapshotIsReadBackAsItWasWritten() async throws {
        let hub = FakeHub(scenario: .default, origin: origin, now: { Self.clock })
        let snapshot = try await fullSnapshot(hub)
        #expect(snapshot.account != nil && snapshot.tab("school", language: "en") != nil)
        let store = tempStore()
        #expect(await store.write(snapshot))
        let read = try #require(await store.read(origin: origin, personID: snapshot.personID))
        #expect(read == snapshot)
        // Another person on the same hub has none.
        #expect(await store.read(origin: origin, personID: "per_other") == nil)
    }

    @Test func theRecoveryNoticeIsNeverKept() async throws {
        let hub = FakeHub(scenario: .default, origin: origin, now: { Self.clock })
        var me = try await hub.me()
        me.recoveryNotice = RecoveryNotice(at: Date(), by: PersonRef(id: "per_dana", name: "Dana"))
        var s = HubSnapshot(origin: origin, personID: me.person.id)
        s.setMe(me)
        #expect(s.me?.recoveryNotice == nil)
        #expect(s.me?.person == me.person)
    }

    @Test func wipingDeletesOneOrEveryFileOfAHub() async throws {
        let store = tempStore()
        await store.write(HubSnapshot(origin: origin, personID: "per_alice"))
        await store.write(HubSnapshot(origin: origin, personID: "per_bob"))
        await store.write(HubSnapshot(origin: other, personID: "per_alice"))
        #expect(await store.files().count == 3)

        await store.delete(origin: origin, personID: "per_bob")
        #expect(await store.read(origin: origin, personID: "per_bob") == nil)
        #expect(await store.read(origin: origin, personID: "per_alice") != nil)

        await store.write(HubSnapshot(origin: origin, personID: "per_bob"))
        await store.deleteAll(origin: origin)
        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
        #expect(await store.read(origin: origin, personID: "per_bob") == nil)
        #expect(await store.read(origin: other, personID: "per_alice") != nil)

        await store.deleteAll()
        #expect(await store.files().isEmpty)
    }

    @Test func theFileNameSaysNothingAboutTheHubOrThePerson() {
        let url = tempStore().fileURL(origin: origin, personID: "per_alice")
        #expect(!url.lastPathComponent.contains("example"))
        #expect(!url.lastPathComponent.contains("alice"))
        #expect(url.lastPathComponent.range(of: #"^[0-9a-f]{16}-[0-9a-f]{16}\.json$"#, options: .regularExpression) != nil)
    }

    @Test func filesAreNeverBackedUp() async throws {
        let store = tempStore()
        #expect(await store.write(HubSnapshot(origin: origin, personID: "per_alice")))
        let url = store.fileURL(origin: origin, personID: "per_alice")
        for item in [url, store.directory] {
            let values = try item.resourceValues(forKeys: [.isExcludedFromBackupKey])
            #expect(values.isExcludedFromBackup == true, "\(item.lastPathComponent) is backed up")
        }
        // Written again (an atomic write is a new file): still excluded.
        #expect(await store.write(HubSnapshot(origin: origin, personID: "per_alice")))
        #expect(try url.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup == true)
    }

    @Test func filesAreWrittenAtomicallyWithTheirProtectionClass() {
        // The class itself only holds on a device: the Mac's file system (macOS, the simulator) has none to keep.
        #expect(SnapshotStore.writeOptions(.complete) == [.atomic, .completeFileProtection])
        #expect(SnapshotStore.writeOptions(nil) == [.atomic])
        #if os(macOS)
        #expect(SnapshotStore.defaultProtection == nil)
        #endif
        #expect(SnapshotStore(directory: FileManager.default.temporaryDirectory, salt: SnapshotStore.makeSalt(), protection: .complete).protection == .complete)
    }

    @Test func aFileOfAnotherSchemaIsDeletedAndIgnored() async throws {
        let store = tempStore()
        await store.write(HubSnapshot(origin: origin, personID: "per_alice"))
        let url = store.fileURL(origin: origin, personID: "per_alice")
        var json = try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
        #expect(json["schema"] as? Int == SnapshotStore.schemaVersion)
        json["schema"] = SnapshotStore.schemaVersion + 1
        try JSONSerialization.data(withJSONObject: json).write(to: url)

        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
        #expect(!FileManager.default.fileExists(atPath: url.path))
    }

    @Test func shapesAreDroppedBeforeTheFileIsGivenUp() async throws {
        let store = tempStore()
        var s = HubSnapshot(origin: origin, personID: "per_alice")
        s.passkeys = []
        s.setTab("x", language: "en", TabShapeTests.tab)
        // More than a file holds, in the pages' shapes alone.
        let long = TabPage(title: "x", blocks: (0..<12).map { _ in TabBlock(type: "text", text: String(repeating: "y", count: 600)) })
        for module in 0..<60 {
            for section in 0..<12 { s.setPageShape("m\(module)", section: "s\(section)", long.shape) }
        }
        #expect(try HubJSON.encoder().encode(s).count > SnapshotStore.maxBytes)
        #expect(await store.write(s))
        let read = try #require(await store.read(origin: origin, personID: "per_alice"))
        #expect(read.pageShapes == nil && read.passkeys == [])
        #expect(read.tabShape("x") != nil, "the tabs' shapes are small, they go last")
    }

    @Test func ofAFileOfAnotherSchemaOnlyTheShapesStay() async throws {
        let store = tempStore()
        var old = HubSnapshot(origin: origin, personID: "per_alice")
        old.setTab("x", language: "en", TabShapeTests.tab)
        old.setPageShape("x", section: "logins", TabShapeTests.page.shape)
        await store.write(old)
        let url = store.fileURL(origin: origin, personID: "per_alice")
        var json = try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
        json["schema"] = 1
        // As the app before 1.5.0 wrote it: documents, no shapes.
        var snapshot = try #require(json["snapshot"] as? [String: Any])
        snapshot["tabShapes"] = nil
        json["snapshot"] = snapshot
        try JSONSerialization.data(withJSONObject: json).write(to: url)

        await store.sweep(keeping: [(origin, "per_alice")])
        let read = try #require(await store.read(origin: origin, personID: "per_alice"))
        #expect(read.tabShape("x") == old.tab("x", language: "en")?.shape)
        #expect(read.pageShapes == old.pageShapes)
        #expect(read.tab("x", language: "en") == nil && read.document == nil && read.me == nil)
        let disk = String(decoding: try Data(contentsOf: url), as: UTF8.self)
        #expect(!disk.contains("Login") && !disk.contains("Bob"), "no word of it is left on disk")
    }

    @Test(arguments: ["{\"schema\":1,\"snapshot\":{\"origin\":", "not json at all", "{\"schema\":1}", ""])
    func aDamagedFileIsDeletedAndIgnored(_ content: String) async throws {
        let store = tempStore()
        await store.write(HubSnapshot(origin: origin, personID: "per_alice"))
        let url = store.fileURL(origin: origin, personID: "per_alice")
        try Data(content.utf8).write(to: url)

        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
        #expect(!FileManager.default.fileExists(atPath: url.path))
    }

    @Test func aFileThatNamesAnotherPersonIsDeleted() async throws {
        let store = tempStore()
        await store.write(HubSnapshot(origin: origin, personID: "per_bob"))
        let bob = store.fileURL(origin: origin, personID: "per_bob")
        let alice = store.fileURL(origin: origin, personID: "per_alice")
        try FileManager.default.moveItem(at: bob, to: alice)

        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
        #expect(!FileManager.default.fileExists(atPath: alice.path))
    }

    @Test func aMissingFileIsNoSnapshot() async {
        #expect(await tempStore().read(origin: origin, personID: "per_alice") == nil)
    }

    @Test func aTabGoesWhenItsModuleLeavesTheAccount() async throws {
        let hub = FakeHub(scenario: .default, origin: origin, now: { Self.clock })
        var s = try await fullSnapshot(hub)
        var account = try #require(s.account)
        #expect(s.tab("school", language: "en") != nil)
        s.setTab("school", language: "ru", try await hub.tab(moduleID: "school", language: "ru"))

        // Switched off: its documents go, in every language.
        let i = try #require(account.modules.firstIndex { $0.id == "school" })
        account.modules[i].enabled = false
        s.setAccount(account)
        #expect(s.tab("school", language: "en") == nil && s.tab("school", language: "ru") == nil)

        // Gone from the account: its setup and details go too.
        s.ownSetups["photos"] = .failed
        s.serviceDetails["photos"] = "Down."
        account.modules.removeAll { $0.id == "photos" }
        s.setAccount(account)
        #expect(s.ownSetups["photos"] == nil && s.serviceDetails["photos"] == nil)
    }

    @Test func aTooLargeSnapshotLosesItsTabDocumentsFirst() async throws {
        let hub = FakeHub(scenario: .default, origin: origin, now: { Self.clock })
        var s = try await fullSnapshot(hub)
        let small = try #require(s.tab("school", language: "en"))
        // 20 documents of about 250 KiB each: 5 MiB, over the cap.
        let row = TabRow(id: "r", title: String(repeating: "x", count: 1000))
        let big = TabDocument(sections: [TabSection(id: "s", rows: Array(repeating: row, count: 250).enumerated().map {
            var r = $0.element
            r.id = "r\($0.offset)"
            return r
        })])
        for i in 0..<20 { s.setTab("school", language: "l\(i)", big) }
        let store = tempStore()
        #expect(await store.write(s))
        let url = store.fileURL(origin: origin, personID: s.personID)
        let size = try #require(try url.resourceValues(forKeys: [.fileSizeKey]).fileSize)
        #expect(size <= SnapshotStore.maxBytes)
        let read = try #require(await store.read(origin: origin, personID: s.personID))
        // The small document is the last to go; the account stays whole.
        #expect(read.tab("school", language: "en") == small)
        #expect(read.account == s.account)
    }

    @Test func atMostMaxFilesAreKept() async throws {
        let store = tempStore()
        for i in 0..<(SnapshotStore.maxFiles + 3) {
            await store.write(HubSnapshot(origin: origin, personID: "per_\(i)"))
        }
        #expect(await store.files().count == SnapshotStore.maxFiles)
        // The newest is always kept.
        #expect(await store.read(origin: origin, personID: "per_\(SnapshotStore.maxFiles + 2)") != nil)
    }
}
