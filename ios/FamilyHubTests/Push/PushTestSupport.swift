import Foundation
import HubKit
@testable import FamilyHub

/// A clock the tests move by hand, shared by a FakeHub and the code under test.
final class PushClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date

    init(_ start: Date = Date(timeIntervalSince1970: 1_765_357_200)) {
        current = start
    }

    var now: Date { lock.withLock { current } }

    func advance(_ seconds: TimeInterval) { lock.withLock { current = current.addingTimeInterval(seconds) } }
}

/// Waits until `condition` holds, polling, for `timeout` at most; answers whether it held.
@MainActor
func eventually(_ timeout: Duration = .seconds(3), _ condition: @MainActor () async -> Bool) async -> Bool {
    let clock = ContinuousClock()
    let end = clock.now + timeout
    while clock.now < end {
        if await condition() { return true }
        try? await Task.sleep(for: .milliseconds(20))
    }
    return await condition()
}

/// Random bytes for a made-up APNs token: two devices of one hub never share one (the hub would take it over).
func randomToken() -> Data {
    Data((0..<32).map { _ in UInt8.random(in: 0...255) })
}

/// The public notify API of fake hubs, recording what was asked of it and how it went.
final class RecordingPublicAPI: PushPublicAPI, @unchecked Sendable {
    struct Call: Equatable {
        var method: String
        var device: String
        var voip: String?
        var alert: String?
        var ok: Bool
    }

    private let base: FakePublicAPI
    private let lock = NSLock()
    private var recorded: [Call] = []

    init(hubs: [FakeHub]) {
        base = FakePublicAPI(hubs: hubs)
    }

    var calls: [Call] { lock.withLock { recorded } }

    private func record(_ call: Call) { lock.withLock { recorded.append(call) } }

    func updateTokens(_ entry: PushDeviceEntry, voipToken: String?, alertToken: String?) async throws {
        do {
            try await base.updateTokens(entry, voipToken: voipToken, alertToken: alertToken)
            record(Call(method: "tokens", device: entry.deviceID, voip: voipToken, alert: alertToken, ok: true))
        } catch {
            record(Call(method: "tokens", device: entry.deviceID, voip: voipToken, alert: alertToken, ok: false))
            throw error
        }
    }

    func deleteDevice(_ entry: PushDeviceEntry) async throws {
        do {
            try await base.deleteDevice(entry)
            record(Call(method: "delete", device: entry.deviceID, ok: true))
        } catch {
            record(Call(method: "delete", device: entry.deviceID, ok: false))
            throw error
        }
    }

    func callState(_ call: PushCall) async throws -> CallState { try await base.callState(call) }
    func answer(_ call: PushCall) async throws { try await base.answer(call) }
    func decline(_ call: PushCall) async throws { try await base.decline(call) }
}

/// Opens links for the tests: records them.
@MainActor
final class OpenedURLs {
    private(set) var urls: [URL] = []
    func open(_ url: URL) { urls.append(url) }
}

extension FakeHub {
    /// Registers a device entry of this hub's viewer with made-up tokens, as the app does, and keeps its secret.
    func registerEntry(in store: any PushKeyStore, person: String = "per_alice",
                       fresh: Bool = false) async throws -> PushDeviceEntry {
        var entry = fresh ? PushDeviceEntry.make(origin: origin, personID: person, platform: .ios)
            : try store.makeEntry(origin: origin, personID: person, platform: .ios)
        let answer = try await registerDevice(id: entry.deviceID, DeviceRegistration(
            entry: entry, bundle: PushConfig.appBundle, env: .sandbox, voipToken: randomToken(),
            alertToken: randomToken(), ring: true))
        entry.secret = answer.secret
        try store.save(entry)
        return entry
    }
}

extension TestApp {
    /// The fake system of the model's pushes.
    var pushSystem: FakePushSystem { model.push.parts.system as! FakePushSystem }
}
