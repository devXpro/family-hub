import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// This iPhone's registration (docs/PUSH.md, "Devices"): the first `PUT`, the device's own token updates without a
/// session, the fall-backs, the retries, the latest word, and the deletes of signing out.
@MainActor
@Suite("Device registration")
struct PushRegistrarTests {
    /// Tokens the test changes by hand.
    final class Tokens {
        var voip: Data? = randomToken()
        var alert: Data? = randomToken()
    }

    @MainActor
    struct Harness {
        let hub: FakeHub
        let store: InMemoryPushKeyStore
        let publicAPI: RecordingPublicAPI
        let tokens: Tokens
        let defaults: UserDefaults
        let registrar: PushRegistrar

        init(hub: FakeHub = FakeHub(scenario: .default, stepUpFresh: true),
             retryDelays: [Duration] = [.milliseconds(10), .milliseconds(10), .milliseconds(10)]) {
            let tokens = Tokens()
            let store = InMemoryPushKeyStore()
            let publicAPI = RecordingPublicAPI(hubs: [hub])
            let defaults = UserDefaults(suiteName: "familyhub.tests.\(UUID().uuidString)")!
            self.hub = hub
            self.tokens = tokens
            self.store = store
            self.publicAPI = publicAPI
            self.defaults = defaults
            registrar = PushRegistrar(store: store, publicAPI: publicAPI, environment: .sandbox,
                                      tokens: { (tokens.voip, tokens.alert) }, retryDelays: retryDelays,
                                      defaults: defaults)
        }

        func target(_ api: (any HubAPI)? = nil) -> PushRegistrar.Target {
            .init(origin: hub.origin, personID: "per_alice", api: api ?? hub)
        }

        /// The one entry of this iPhone.
        var entry: PushDeviceEntry? { try? store.allEntries().first }

        /// The hub's devices of Alice, without the seed's old iPhone.
        func hubDevices() async throws -> [PushDevice] {
            try await hub.devices().filter { $0.id != "seedOldIphone000000000" }
        }
    }

    @Test func theFirstRegistrationPutsTheDeviceAndKeepsItsSecret() async throws {
        let h = Harness()
        h.registrar.register(h.target())
        await h.registrar.idle()
        let entry = try #require(h.entry)
        #expect(entry.isRegistered)
        let devices = try await h.hubDevices()
        #expect(devices.map(\.id) == [entry.deviceID])
        #expect(devices[0].ring)
        #expect(devices[0].alerts)
        #expect(devices[0].name == "iPhone")
        // A token the hub has: nothing goes again.
        h.registrar.tokensChanged()
        await h.registrar.idle()
        #expect(h.publicAPI.calls.isEmpty)
    }

    @Test func registrationWaitsForAToken() async throws {
        let h = Harness()
        h.tokens.voip = nil
        h.tokens.alert = nil
        h.registrar.register(h.target())
        await h.registrar.idle()
        #expect(try await h.hubDevices().isEmpty)
        h.tokens.voip = randomToken()
        h.registrar.tokensChanged()
        await h.registrar.idle()
        #expect(try await h.hubDevices().count == 1)
    }

    @Test func aNewTokenGoesWithTheDevicesSecretWithoutASession() async throws {
        let h = Harness()
        h.registrar.register(h.target())
        await h.registrar.idle()
        let entry = try #require(h.entry)
        await h.hub.endSession() // no session: the phone is locked, the session gone
        h.tokens.voip = randomToken()
        h.registrar.tokensChanged()
        await h.registrar.idle()
        let call = try #require(h.publicAPI.calls.last)
        #expect(call == .init(method: "tokens", device: entry.deviceID, voip: PushToken.hex(h.tokens.voip!),
                              alert: PushToken.hex(h.tokens.alert!), ok: true))
    }

    @Test func withoutASessionAFirstRegistrationWaits() async throws {
        let h = Harness()
        await h.hub.endSession()
        h.registrar.register(h.target())
        await h.registrar.idle()
        let entry = try #require(h.entry)
        #expect(!entry.isRegistered)
        // A new token with no secret and no session: nothing to send it with, and nothing breaks.
        h.tokens.alert = randomToken()
        h.registrar.tokensChanged()
        await h.registrar.idle()
        #expect(h.publicAPI.calls.isEmpty)
        #expect(h.entry?.isRegistered == false)
    }

    @Test func aDeviceTheHubDroppedIsRegisteredAgain() async throws {
        let h = Harness()
        h.registrar.register(h.target())
        await h.registrar.idle()
        let first = try #require(h.entry)
        try await h.hub.deleteDevice(id: first.deviceID) // the web removed it
        h.tokens.voip = randomToken()
        h.registrar.tokensChanged()
        await h.registrar.idle()
        #expect(h.publicAPI.calls.map(\.ok) == [false])
        #expect(try await h.hubDevices().map(\.id) == [first.deviceID])
        #expect(h.entry?.isRegistered == true)
        #expect(h.entry?.secret != first.secret)
    }

    @Test func aFailureWorthRetryingIsSentAgain() async throws {
        let base = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(base)
        await scripted.fail("registerDevice", with: HubError(code: .internal, status: 503), times: 2)
        let h = Harness(hub: base)
        h.registrar.register(h.target(scripted))
        await h.registrar.idle()
        #expect(await scripted.count("registerDevice") == 3)
        #expect(h.entry?.isRegistered == true)
    }

    @Test func aRefusalIsNotRetried() async throws {
        let base = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(base)
        await scripted.fail("registerDevice", with: HubError(code: .invalid, status: 400))
        let h = Harness(hub: base)
        h.registrar.register(h.target(scripted))
        await h.registrar.idle()
        #expect(await scripted.count("registerDevice") == 1)
        #expect(h.entry?.isRegistered == false)
    }

    @Test func theRetriesEnd() async throws {
        let base = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(base)
        await scripted.fail("registerDevice", with: HubError(code: .internal, status: 502), times: 10)
        let h = Harness(hub: base)
        h.registrar.register(h.target(scripted))
        await h.registrar.idle()
        #expect(await scripted.count("registerDevice") == 4) // the first and three retries
    }

    /// Words that come while one is on its way: only the latest goes after it.
    @Test func theLatestWordWins() async throws {
        let slow = FakeHub(scenario: .default, stepUpFresh: true, latency: .milliseconds(150))
        let scripted = ScriptedHub(slow)
        let h = Harness(hub: slow)
        h.registrar.register(h.target(scripted))
        try await Task.sleep(for: .milliseconds(40)) // the first put is on its way
        h.tokens.voip = randomToken()
        h.registrar.tokensChanged()
        h.tokens.voip = randomToken()
        h.registrar.tokensChanged()
        await h.registrar.idle()
        #expect(await scripted.count("registerDevice") == 2)
        let entry = try #require(h.entry)
        #expect(h.defaults.string(forKey: "push.sent.\(entry.deviceID)")?.contains(PushToken.hex(h.tokens.voip!)) == true)
    }

    @Test func signingOutDeletesTheDeviceThenTheEntry() async throws {
        let h = Harness()
        h.registrar.register(h.target())
        await h.registrar.idle()
        await h.registrar.unregister(origin: h.hub.origin, api: h.hub)
        #expect(try await h.hubDevices().isEmpty)
        #expect(h.entry == nil)
        #expect(h.publicAPI.calls.isEmpty)
    }

    @Test func withoutASessionTheDeviceDeletesItself() async throws {
        let h = Harness()
        h.registrar.register(h.target())
        await h.registrar.idle()
        let entry = try #require(h.entry)
        await h.registrar.unregister(origin: h.hub.origin, api: nil)
        #expect(h.publicAPI.calls == [.init(method: "delete", device: entry.deviceID, ok: true)])
        #expect(try await h.hubDevices().isEmpty)
        #expect(h.entry == nil)
    }
}
