import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// The sealed prefill's Face ID gives an opener, never a signer (SR1 P-M2): `DeviceKeyring.openBundle` loads only the
/// key agreement key under one verification, opens one bundle, and ends the opener at once.
@Suite("Sealed prefill: the opener")
struct DeviceBundleOpenerTests {
    final class Counting: UserVerifier, @unchecked Sendable {
        private let lock = NSLock()
        private var asked = 0
        var cancels = false
        var count: Int { lock.withLock { asked } }
        func verifyUser(reason: String) async throws(PasskeyError) {
            lock.withLock { asked += 1 }
            if cancels { throw .cancelled }
        }
    }

    static let origin = HubOrigin("https://hub.example.org")!

    private func keyring(_ verifier: Counting) -> (DeviceKeyring, DeviceKeyRecord, PushDeviceEntry) {
        let store = InMemoryDeviceKeyStore()
        let provider = SoftwareDeviceKeyProvider(verifier: verifier)
        let entry = PushDeviceEntry.make(origin: Self.origin, personID: "per_1", platform: .ios)
        var record = (try? provider.make(deviceID: entry.deviceID, origin: Self.origin, now: Date()))!
        record.proof = Data("p".utf8)
        try? store.save(record)
        return (DeviceKeyring(store: store, provider: provider), record, entry)
    }

    private func seal(_ keyring: DeviceKeyring, _ entry: PushDeviceEntry) throws -> String {
        try #require(try keyring.sealBundle(values: ["password": "hunter2"], bound: ["site": "https://a.example"],
                                            entry: entry, hub: Self.origin.string, module: "vault", account: "acc_1",
                                            person: "per_1", form: "add"))
    }

    @Test func oneVerificationOpensOneBundleWithTheAgreeKeyOnly() async throws {
        let verifier = Counting()
        let (keyring, record, entry) = keyring(verifier)
        let value = try seal(keyring, entry)
        // A signing key that does not load: the opener never needs it.
        let noSigner = DeviceKeyRecord(deviceID: record.deviceID, origin: record.origin, kind: record.kind,
                                       signBlob: Data([1, 2, 3]), agreeBlob: record.agreeBlob,
                                       bundleBlob: record.bundleBlob, signPublic: record.signPublic,
                                       agreePublic: record.agreePublic, bundlePublic: record.bundlePublic,
                                       proof: record.proof, createdAt: record.createdAt)
        let opened = try await keyring.openBundle(value, record: noSigner, hub: Self.origin.string, module: "vault",
                                                  account: "acc_1", person: "per_1", form: "add", reason: "Open")
        #expect(opened.values == ["password": "hunter2"] && opened.bound == ["site": "https://a.example"])
        #expect(verifier.count == 1)
        _ = try await keyring.openBundle(value, record: record, hub: Self.origin.string, module: "vault",
                                         account: "acc_1", person: "per_1", form: "add", reason: "Open")
        #expect(verifier.count == 2, "no second open without a new verification")
    }

    @Test func anEndedOpenerOpensNothing() async throws {
        let verifier = Counting()
        let (keyring, record, _) = keyring(verifier)
        let opener = try await keyring.provider.unlockOpener(record, reason: "Open")
        opener.invalidate()
        #expect(opener.isInvalidated)
        #expect(throws: DeviceKeyError.self) { _ = try opener.open(Data(), info: Data()) }
    }

    @Test func aCancelIsCancelledAndNothingOpens() async throws {
        let verifier = Counting()
        verifier.cancels = true
        let (keyring, record, entry) = keyring(verifier)
        let value = try seal(keyring, entry)
        await #expect(throws: DeviceKeyError.cancelled) {
            _ = try await keyring.openBundle(value, record: record, hub: Self.origin.string, module: "vault",
                                             account: "acc_1", person: "per_1", form: "add", reason: "Open")
        }
        #expect(keyring.record(for: entry) != nil, "the keys stay")
    }
}
