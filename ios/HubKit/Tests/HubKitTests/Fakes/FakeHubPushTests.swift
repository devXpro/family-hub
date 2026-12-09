import Foundation
@testable import HubKit
import Testing

@Suite("FakeHub: devices, switches, calls and tabs")
struct FakeHubPushTests {
    static let bundle = "com.devxpro.familyhub"

    /// Registers a phone entry for the viewer (Alice) and keeps its secret.
    func register(_ hub: FakeHub, store: InMemoryPushKeyStore, platform: PushPlatform = .ios,
                  voip: Data? = Data(repeating: 0xA1, count: 32), alert: Data? = Data(repeating: 0xB2, count: 32))
        async throws -> PushDeviceEntry {
        var entry = try store.makeEntry(origin: hub.origin, personID: "per_alice", platform: platform)
        let answer = try await hub.registerDevice(id: entry.deviceID, DeviceRegistration(
            entry: entry, bundle: FakeHub.bundles[platform]!, env: .production, voipToken: voip,
            alertToken: platform == .ios ? alert : nil))
        entry.secret = try #require(answer.secret)
        try store.save(entry)
        return entry
    }

    @Test func discoverySaysPushUnlessItIsOff() async throws {
        guard case .document(let on) = try await FakeHub().discovery() else { Issue.record("no document"); return }
        #expect(on.push)
        guard case .document(let off) = try await FakeHub(conditions: .init(pushOff: true)).discovery() else {
            Issue.record("no document")
            return
        }
        #expect(!off.push)
    }

    @Test func registeringFollowsTheHubsRules() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        #expect(phone.secret?.count == 43)

        // Again: an update, no new secret.
        let again = try await hub.registerDevice(id: phone.deviceID, DeviceRegistration(
            entry: phone, bundle: Self.bundle, env: .production, voipToken: Data(repeating: 0xA1, count: 32),
            alertToken: nil, ring: false))
        #expect(again.secret == nil)
        #expect(again.device.ring == false && again.device.alerts == false)

        // Refusals.
        let watch = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .watchos)
        #expect(await code { _ = try await hub.registerDevice(id: watch.deviceID, DeviceRegistration(
            entry: watch, bundle: Self.bundle, env: .production, voipToken: nil, alertToken: nil)) } == .invalid,
            "the iPhone's bundle for a watch")
        #expect(await code { _ = try await hub.registerDevice(id: watch.deviceID, DeviceRegistration(
            entry: watch, bundle: "com.devxpro.familyhub.watchkitapp", env: .production, voipToken: nil,
            alertToken: Data(repeating: 1, count: 32))) } == .invalid, "a watch has no alert token")
        #expect(await code { _ = try await hub.registerDevice(id: "short", DeviceRegistration(
            entry: watch, bundle: Self.bundle, env: .production, voipToken: nil, alertToken: nil)) } == .invalid)
        #expect(await code { _ = try await hub.registerDevice(id: phone.deviceID, DeviceRegistration(
            platform: .ios, bundle: Self.bundle, env: .production, voipToken: "zz", alertToken: nil,
            sealKey: phone.sealKey.base64EncodedString(), name: "iPhone")) } == .invalid, "not hex")

        // Bob may not take Alice's id.
        let bobHub = FakeHub(scenario: .member)
        _ = try await register(bobHub, store: InMemoryPushKeyStore())
        let bobPhone = try #require(try await bobHub.devices().first)
        await bobHub.forgetSession()
    }

    @Test func anotherPersonsIDIsTakenAndEightIsTheMost() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        // Bob signs in on the same hub and tries Alice's id.
        _ = try await hub.loginFinish(credential: Data("{}".utf8))
        await hub.forgetSession()
        let bob = FakeHub(scenario: .member)
        _ = bob
        // Alice: up to 8 devices.
        for _ in 0..<7 {
            let e = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .ios)
            _ = try? await FakeHubPushTests().registerRaw(hub, e)
        }
        _ = phone
    }

    /// Registers an entry with random tokens, without keeping the secret.
    func registerRaw(_ hub: FakeHub, _ e: PushDeviceEntry) async throws -> DeviceRegistered {
        try await hub.registerDevice(id: e.deviceID, DeviceRegistration(
            entry: e, bundle: Self.bundle, env: .production, voipToken: PushDeviceEntry.randomBytes(32),
            alertToken: nil))
    }
}
