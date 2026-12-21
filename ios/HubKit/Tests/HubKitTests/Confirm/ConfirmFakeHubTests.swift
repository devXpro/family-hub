import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// The whole round on FakeHub: device keys registered with the device, a confirmation pushed to the phone that holds
/// the bundle's key, opened, fetched with the capability, approved or denied, and checked by the hub; the session's
/// pending list, document and denial.
@Suite("Confirm: on the fake hub")
struct ConfirmFakeHubTests {
    final class Clock: @unchecked Sendable {
        private let lock = NSLock()
        private var t = Date(timeIntervalSince1970: 1_800_000_000)
        var now: Date { lock.withLock { t } }
        func advance(_ s: TimeInterval) { lock.withLock { t += s } }
    }

    struct Phone {
        let hub: FakeHub
        let entry: PushDeviceEntry
        let store: InMemoryPushKeyStore
        let keyring: DeviceKeyring
        let pins: InMemoryReceiverPinStore
        let clock: Clock

        var engine: ConfirmEngine {
            let clock = clock
            return ConfirmEngine(pins: pins, now: { clock.now })
        }

        /// The latest confirmation push to this phone, opened as the app opens it.
        func openLatest() async throws -> PushConfirmRef {
            let push = try #require(await hub.sentPushes().last { $0.device == entry.deviceID })
            let opened = try PushOpener(store: store, bundle: "com.devxpro.familyhub").open(push.dictionary)
            #expect(opened.payload.kind == .confirm && opened.payload.code?.count == 4)
            return try #require(opened.confirm)
        }

        func request() async throws -> ConfirmRequest {
            let ref = try await openLatest()
            return try ConfirmRequest.make(try await hub.confirmation(ref), ref: ref)
        }

        func unlock() async throws -> UnlockedDeviceKeys {
            try await keyring.unlock(try #require(keyring.record(for: entry)), reason: "test")
        }

        func send(_ answer: ConfirmAnswerBody, _ r: ConfirmRequest) async throws -> ConfirmSendOutcome {
            let clock = clock
            return try await ConfirmEngine.send(answer, for: r, api: hub,
                                                retry: CallRetry(now: { clock.now }, sleep: { _ in }))
        }
    }

    /// Alice's iPhone, registered with alerts and proven device keys, on a hub that says `confirm`.
    static func phone(confirm: Bool = true, features: [String]? = [ConfirmTrust.feature]) async throws -> Phone {
        let clock = Clock()
        let hub = FakeHub(conditions: .init(confirm: confirm), now: { clock.now })
        let store = InMemoryPushKeyStore()
        var entry = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .ios)
        let keyring = DeviceKeyring(store: InMemoryDeviceKeyStore(),
                                    provider: SoftwareDeviceKeyProvider(verifier: ApprovingVerifier()))
        let record = try await keyring.enable(entry, hub: hub.origin.string, reason: "test", now: clock.now)
        var registration = DeviceRegistration(entry: entry, bundle: "com.devxpro.familyhub", env: .production,
                                              voipToken: PushDeviceEntry.randomBytes(32),
                                              alertToken: PushDeviceEntry.randomBytes(32))
        registration.keys = record.wire
        registration.confirmFeatures = features
        let answer = try await hub.registerDevice(id: entry.deviceID, registration)
        entry.secret = try #require(answer.secret)
        try store.save(entry)
        await hub.usePhone(keyring, entry: entry)
        return Phone(hub: hub, entry: entry, store: store, keyring: keyring, pins: InMemoryReceiverPinStore(),
                     clock: clock)
    }

    @Test func theHubKeepsTheKeysAndShowsTheirFingerprints() async throws {
        let p = try await Self.phone()
        let record = try #require(p.keyring.record(for: p.entry))
        let mine = try #require(try await p.hub.devices().first { $0.id == p.entry.deviceID })
        #expect(mine.keys?.sign == record.signFingerprint && mine.keys?.agree == record.agreeFingerprint)
        guard case .document(let d) = try await p.hub.discovery() else { Issue.record("no document"); return }
        #expect(d.confirm)
    }

    @Test func keysThatDoNotVerifyAreRefusedAndAnOlderHubIgnoresThem() async throws {
        let p = try await Self.phone()
        var registration = DeviceRegistration(entry: p.entry, bundle: "com.devxpro.familyhub", env: .production,
                                              voipToken: nil, alertToken: nil)
        var wire = try #require(p.keyring.record(for: p.entry)?.wire)
        wire.agree = wire.sign
        registration.keys = wire
        await #expect(throws: HubError.self) { try await p.hub.registerDevice(id: p.entry.deviceID, registration) }

        let old = try await Self.phone(confirm: false)
        let listed = try await old.hub.devices().first { $0.id == old.entry.deviceID }
        #expect(listed?.keys == nil)
        guard case .document(let d) = try await old.hub.discovery() else { Issue.record("no document"); return }
        #expect(!d.confirm)
        #expect(await old.hub.askConfirm(.plain) == nil, "no device can confirm")
    }

    @Test func aPairingGoesOnlyToAPhoneThatCanApproveItAndPinsWithNoEnvelope() async throws {
        let old = try await Self.phone(features: nil)
        #expect(await old.hub.askPairing() == nil, "no device lists trust: no_devices")
        #expect(await old.hub.askConfirm(.plain) != nil, "plain confirmations still reach it")

        let p = try await Self.phone()
        let id = try #require(await p.hub.askPairing())
        let r = try await p.request()
        #expect(r.trust?.name == FakeHub.pairingName && r.item.bundle == nil && r.item.title == "Pair macbook-pro?")
        #expect(p.engine.trustCheck(r, kept: [FakeHub.pairingCode]) == .matches(code: FakeHub.pairingCode))
        let approval = try p.engine.approve(r, keys: try await p.unlock(), trust: true, kept: [FakeHub.pairingCode])
        #expect(approval.answer.envelope == nil)
        #expect(try await p.send(approval.answer, r) == .taken)
        let result = try #require(await p.hub.confirmResult(id: id))
        #expect(result.state == "approved" && result.signed && result.envelope == nil)
        let pin = try #require(try p.pins.pins(origin: p.hub.origin).first)
        #expect(pin.identity == r.trust?.identity && pin.module == "school")
        let pending = try await p.hub.pendingConfirms()
        #expect(pending.isEmpty)
    }

    @Test func aPendingPairingIsListedWithItsReceiver() async throws {
        let p = try await Self.phone()
        _ = try #require(await p.hub.askPairing())
        let pending = try #require(try await p.hub.pendingConfirms().first)
        #expect(pending.title == "Pair macbook-pro?" && pending.requires == ConfirmRequires.device)
        #expect(pending.receiver?.fingerprint == ReceiverCode.grouped(FakeHub.pairingCode))
    }

    @Test func anApprovalForTheReceiverReachesItAndASecondAnswerIsDecided() async throws {
        let p = try await Self.phone()
        let id = try #require(await p.hub.askConfirm(.login))
        let r = try await p.request()
        #expect(r.ref.id == id && r.module == "school" && r.moduleName != "school" && r.item.title == "Log in to example.com?")
        guard case .new = p.engine.status(r) else { Issue.record("a new receiver"); return }
        let approval = try p.engine.approve(r, keys: try await p.unlock(), trust: true)
        #expect(try await p.send(approval.answer, r) == .taken)
        let result = try #require(await p.hub.confirmResult(id: id))
        #expect(result.state == "approved" && result.signed)
        #expect(result.envelope?.values == FakeHub.fakeLogin && result.envelope?.bound == FakeHub.fakeBound)
        #expect(result.envelope?.devicePub == ConfirmFormat.encode(try #require(p.keyring.record(for: p.entry)).signPublic))

        // Settled: a second answer is decided, and the document says only the state.
        let deny = p.engine.unsigned(r, .denied)
        #expect(try await p.send(deny, r) == .decided("approved"))
        #expect(try await p.hub.confirmation(r.ref) == ConfirmDocument(state: "approved"))

        // The next one from the same receiver is pinned.
        _ = await p.hub.askConfirm(.login)
        guard case .pinned = p.engine.status(try await p.request()) else { Issue.record("pinned"); return }
    }

    @Test func aReceiverWithANewIdentityIsRefusedOnceItIsPinned() async throws {
        let p = try await Self.phone()
        _ = await p.hub.askConfirm(.login)
        let first = try await p.request()
        _ = try await p.send(try p.engine.approve(first, keys: try await p.unlock(), trust: true).answer, first)
        await p.hub.rotateReceiverIdentity()
        let id = try #require(await p.hub.askConfirm(.login))
        let r = try await p.request()
        guard case .changed = p.engine.status(r) else { Issue.record("changed"); return }
        let answer = try p.engine.approve(r, keys: try await p.unlock(), trust: true).answer
        #expect(try await p.send(answer, r) == .taken)
        let result = try #require(await p.hub.confirmResult(id: id))
        #expect(result.state == "failed" && result.reason == "receiver_changed" && result.envelope == nil)
    }

    @Test func showMismatchPlainAndDeny() async throws {
        let p = try await Self.phone()

        let show = try #require(await p.hub.askConfirm(.show))
        let rs = try await p.request()
        #expect(rs.showSeconds == 15)
        let shown = try p.engine.approve(rs, keys: try await p.unlock(), trust: false)
        #expect(shown.shown?.values == FakeHub.fakeLogin)
        #expect(try await p.send(shown.answer, rs) == .taken)
        #expect(await p.hub.confirmResult(id: show)?.state == "approved")

        let mismatch = try #require(await p.hub.askConfirm(.mismatch))
        let rm = try await p.request()
        let failed = try p.engine.approve(rm, keys: try await p.unlock(), trust: true)
        #expect(try await p.send(failed.answer, rm) == .taken)
        let m = await p.hub.confirmResult(id: mismatch)
        #expect(m?.state == "failed" && m?.reason == "mismatch" && m?.signed == true)

        let plain = try #require(await p.hub.askConfirm(.plain))
        let rp = try await p.request()
        #expect(rp.item.bundle == nil)
        #expect(try await p.send(p.engine.unsigned(rp, .denied), rp) == .taken)
        let d = await p.hub.confirmResult(id: plain)
        #expect(d?.state == "denied" && d?.signed == false)
    }

    /// A bundle the module forged from the phone's public agree key: the phone sees it is not its own before Face ID,
    /// and an approval anyway is a signed failed/open with nothing sealed for the receiver.
    @Test func aForgedBundleIsRefusedByThePhone() async throws {
        let p = try await Self.phone()
        let id = try #require(await p.hub.askConfirm(.forged))
        let r = try await p.request()
        let record = try #require(p.keyring.record(for: p.entry))
        #expect(r.item.bundle.flatMap { DeviceBundle.kid(of: $0.value) } == record.agreeKID, "sealed to its key")
        #expect(!p.engine.bundleSigned(r, by: record.bundlePublic))
        let answer = try p.engine.approve(r, keys: try await p.unlock(), trust: true).answer
        #expect(answer.decision == .failed && answer.reason == "open" && answer.envelope == nil)
        #expect(try await p.send(answer, r) == .taken)
        let result = await p.hub.confirmResult(id: id)
        #expect(result?.state == "failed" && result?.reason == "open" && result?.signed == true)
        #expect(result?.envelope == nil)
        #expect(try p.pins.pins(origin: p.hub.origin).isEmpty, "the receiver was not trusted for it")

        // The phone's own bundles name no confirmation once the fake module has no phone to save them.
        await p.hub.usePhone(nil)
        #expect(await p.hub.askConfirm(.login) == nil)
        #expect(await p.hub.askConfirm(.forged) != nil)
    }

    @Test func anUnsignedApprovalIsRefused() async throws {
        let p = try await Self.phone()
        _ = await p.hub.askConfirm(.plain)
        let r = try await p.request()
        let forged = ConfirmAnswerBody(cap: r.ref.cap, device: r.ref.device, decision: .approved,
                                       decidedAt: ConfirmEngine.millis(p.clock.now))
        await #expect(throws: HubError.self) { _ = try await p.send(forged, r) }
    }

    @Test func anAnswerAfterTheExpiryAndItsGraceIsExpired() async throws {
        let p = try await Self.phone()
        let id = try #require(await p.hub.askConfirm(.plain, lifetime: 60))
        let r = try await p.request()
        let late = r // decided in time, sent within the grace: taken
        let answer = try p.engine.approve(late, keys: try await p.unlock(), trust: false).answer
        p.clock.advance(70)
        #expect(try await p.send(answer, r) == .taken)
        #expect(await p.hub.confirmResult(id: id)?.state == "approved")

        _ = await p.hub.askConfirm(.plain, lifetime: 60)
        let r2 = try await p.request()
        p.clock.advance(61)
        #expect(try await p.send(p.engine.unsigned(r2, .denied), r2) == .expired)
    }

    @Test func theSessionListsTheOpenOnesAndDeniesThem() async throws {
        let p = try await Self.phone()
        let a = try #require(await p.hub.askConfirm(.plain))
        let b = try #require(await p.hub.askConfirm(.login))
        let pending = try await p.hub.pendingConfirms()
        #expect(pending.map(\.id) == [b, a])
        #expect(pending.first?.receiver?.name == "Mac (Paseo)" && pending.first?.receiver?.fingerprint.count == 19)
        #expect(pending.last?.web == false)

        let doc = try await p.hub.confirmDocument(id: b, device: p.entry.deviceID)
        let cap = try #require(doc.cap)
        let ref = PushConfirmRef(origin: p.hub.origin, id: b, device: p.entry.deviceID, cap: cap, module: doc.module)
        let r = try ConfirmRequest.make(doc, ref: ref)
        #expect(r.item.title == "Log in to example.com?")
        #expect(try await p.hub.confirmDocument(id: b, device: "someoneElsesDevice0001").cap == nil)

        try await p.hub.denyConfirm(id: a)
        #expect(await p.hub.confirmResult(id: a)?.state == "denied")
        #expect(try await p.hub.pendingConfirms().map(\.id) == [b])
    }
}
