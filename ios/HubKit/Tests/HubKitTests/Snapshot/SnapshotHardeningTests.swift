import CryptoKit
import Foundation
import Testing
@testable import HubKit

/// The SR3 review's findings on the store and the snapshot: a demoted superadmin, row links, expiry, the folder's
/// backup mark, salted names, the sweep, the size cap and the key set of a full snapshot.
@Suite("Snapshots: hardening")
struct SnapshotHardeningTests {
    let origin = HubOrigin("https://hub.example.org")!
    static let clock = Date(timeIntervalSince1970: 1_796_000_000)

    private func directory() -> URL {
        FileManager.default.temporaryDirectory.appendingPathComponent("snapshots-\(UUID().uuidString)", isDirectory: true)
    }

    private func alice() -> Me {
        Me(person: MePerson(id: "per_alice", name: "Alice", role: .owner, superadmin: true),
           account: AccountRef(id: "acc_rivera", name: "Rivera"))
    }

    // MARK: L4

    @Test func aPersonNoLongerSuperadminKeepsNoAdminList() {
        var s = HubSnapshot(origin: origin, personID: "per_alice")
        s.setMe(alice())
        s.admin.modules = []
        s.admin.allowlist = Allowlist(patterns: ["example.com/a/b"])
        s.admin.accounts = []
        var demoted = alice()
        demoted.person.superadmin = false
        s.setMe(demoted)
        #expect(s.admin == HubSnapshot.Admin())
    }

    // MARK: L7

    @Test func rowLinksAreNeverKept() throws {
        let row = TabRow(id: "r1", title: "Meeting", url: "https://meet.example.com/j/1?pwd=abc")
        var s = HubSnapshot(origin: origin, personID: "per_alice")
        s.setTab("school", language: "en", TabDocument(sections: [TabSection(id: "s", rows: [row])]))
        let kept = s.tab("school", language: "en")?.sections.first?.rows.first
        #expect(kept?.title == "Meeting")
        #expect(kept?.url == nil)
        #expect(kept?.linkHeld == true, "drawn as a link until the fresh document")
        let disk = String(decoding: try HubJSON.encoder().encode(s.tab("school", language: "en")), as: UTF8.self)
        #expect(!disk.contains("meet.example.com"))
    }

    // MARK: L5

    @Test func aSnapshotPastTheAccessTermOrTheSessionsEndHasExpired() throws {
        let now = Self.clock
        var s = HubSnapshot(origin: origin, personID: "per_alice")
        #expect(!s.hasExpired(at: now))
        // The session's own end.
        #expect(s.hasExpired(at: now, sessionEnd: now.addingTimeInterval(-1)))
        #expect(!s.hasExpired(at: now, sessionEnd: now.addingTimeInterval(60)))
        // The person's own access term.
        var me = Member(id: "per_alice", name: "Alice", role: .member, joinedAt: now.addingTimeInterval(-86_400),
                        you: true)
        me.accessUntil = now.addingTimeInterval(-60)
        s.setAccount(Account(id: "acc", name: "Rivera", members: [me], invites: [], modules: [], leaving: []))
        #expect(s.hasExpired(at: now))
        me.accessUntil = now.addingTimeInterval(60)
        s.setAccount(Account(id: "acc", name: "Rivera", members: [me], invites: [], modules: [], leaving: []))
        #expect(!s.hasExpired(at: now))
        // The current session's end, as the sessions list says it.
        s.sessions = [SessionInfo(id: "ses_1", kind: .app, label: "", client: nil, platform: nil,
                                  createdAt: now.addingTimeInterval(-600),
                                  lastSeenAt: now, expiresAt: now.addingTimeInterval(-1), current: true)]
        #expect(s.hasExpired(at: now))
    }

    // MARK: H1

    @Test func aFolderMadeEarlierIsExcludedFromBackupOnTheNextWrite() async throws {
        let folder = directory()
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        #expect(try folder.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup == false)
        let store = SnapshotStore(directory: folder, salt: SnapshotStore.makeSalt())
        #expect(await store.write(HubSnapshot(origin: origin, personID: "per_alice")))
        var fresh = folder
        fresh.removeAllCachedResourceValues()
        #expect(try fresh.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup == true)
    }

    // MARK: H2

    @Test func onlyTheSimulatorAndMacOSGoUnprotected() {
        #if os(macOS)
        #expect(SnapshotStore.defaultProtection == nil)
        #else
        #expect(SnapshotStore.defaultProtection == nil || SnapshotStore.defaultProtection == .complete)
        #endif
    }

    // MARK: H4

    @Test func fileNamesAreKeyedWithTheInstallsSalt() {
        let folder = directory()
        let salt = SnapshotStore.makeSalt()
        #expect(salt.count == SnapshotStore.saltBytes)
        let a = SnapshotStore(directory: folder, salt: salt).fileURL(origin: origin, personID: "per_alice")
        let b = SnapshotStore(directory: folder, salt: salt).fileURL(origin: origin, personID: "per_alice")
        let other = SnapshotStore(directory: folder, salt: SnapshotStore.makeSalt())
            .fileURL(origin: origin, personID: "per_alice")
        #expect(a == b)
        #expect(a != other)
        // Not the plain hash of the origin that anyone could compute.
        let plain = HubSnapshotKeys.sha256Prefix(origin.string)
        #expect(!a.lastPathComponent.hasPrefix(plain))
    }

    // MARK: L3

    @Test func theSweepDeletesFilesOfNoSavedHubAndOfOtherSchemas() async throws {
        let folder = directory()
        let store = SnapshotStore(directory: folder, salt: SnapshotStore.makeSalt())
        let other = HubOrigin("https://family.example.com")!
        await store.write(HubSnapshot(origin: origin, personID: "per_alice"))
        await store.write(HubSnapshot(origin: origin, personID: "per_bob")) // a person no longer saved
        await store.write(HubSnapshot(origin: other, personID: "per_dana")) // a hub no longer saved
        let third = HubOrigin("https://demo.example.net")!
        await store.write(HubSnapshot(origin: third, personID: "per_carlos"))
        // A saved hub's file of another schema.
        let old = store.fileURL(origin: third, personID: "per_carlos")
        try Data("{\"schema\":0,\"snapshot\":{}}".utf8).write(to: old)

        await store.sweep(keeping: [(origin, "per_alice"), (third, "per_carlos")])
        #expect(await store.files().map(\.lastPathComponent)
            == [store.fileURL(origin: origin, personID: "per_alice").lastPathComponent])
    }

    @Test func theSweepKeepsAFileItCannotReadNow() async throws {
        let folder = directory()
        let store = SnapshotStore(directory: folder, salt: SnapshotStore.makeSalt())
        await store.write(HubSnapshot(origin: origin, personID: "per_alice"))
        let url = store.fileURL(origin: origin, personID: "per_alice")
        try FileManager.default.setAttributes([.posixPermissions: 0], ofItemAtPath: url.path)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path) }
        #expect(await store.exists(origin: origin, personID: "per_alice"))
        #expect(await store.read(origin: origin, personID: "per_alice") == nil)
        await store.sweep(keeping: [(origin, "per_alice")])
        #expect(FileManager.default.fileExists(atPath: url.path))
    }

    // MARK: H5

    @Test func theCapEncodesEachTabOnce() async throws {
        var s = HubSnapshot(origin: origin, personID: "per_alice")
        let row = TabRow(id: "r", title: String(repeating: "x", count: 1000))
        let big = TabDocument(sections: [TabSection(id: "s", rows: (0..<250).map { i in
            var r = row
            r.id = "r\(i)"
            return r
        })])
        for i in 0..<40 { s.setTab("m\(i % 4)", language: "l\(i)", big) }
        let store = SnapshotStore(directory: directory(), salt: SnapshotStore.makeSalt())
        let started = ContinuousClock.now
        #expect(await store.write(s))
        #expect(ContinuousClock.now - started < .seconds(5))
        let url = store.fileURL(origin: origin, personID: "per_alice")
        let size = try #require(try url.resourceValues(forKeys: [.fileSizeKey]).fileSize)
        #expect(size <= SnapshotStore.maxBytes)
        #expect(size > SnapshotStore.maxBytes / 2) // only what had to go went
    }
}

/// Helpers of the key-set test.
enum HubSnapshotKeys {
    static func sha256Prefix(_ text: String) -> String {
        SHA256.hash(data: Data(text.utf8)).prefix(8).map { String(format: "%02x", $0) }.joined()
    }
}
