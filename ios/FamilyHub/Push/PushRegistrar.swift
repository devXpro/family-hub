import Foundation
import HubKit
import OSLog

/// Keeps every hub's record of this iPhone true (docs/PUSH.md, "Devices"); ported from VoxBridge's
/// `HubDeviceRegistrar`.
///
/// - Each (hub, person) has one device entry (`PushDeviceEntry`: a random id, a random seal key, in the shared
///   Keychain group, this device only). `register` puts it with the session (`PUT /api/me/devices/{id}`: both tokens,
///   the environment, «iPhone», ring on for a new one) and keeps the secret a new device gets.
/// - A new token goes with the device's own secret (`POST …/devices/{id}/tokens`): no session, so it works in the
///   background. Without a secret, or when the hub no longer knows the device, the session's `PUT` is used, when a
///   session is at hand.
/// - One loop per device, and the latest word wins: a word that comes while one is being sent replaces any that waits.
///   A word that fails is sent again after each of `retryDelays`, unless a newer one came; then it is left until the
///   next change.
/// - Signing out of a hub, or removing it: its devices are deleted (the session's `DELETE`, else the device's own),
///   then their entries forgotten (`unregister`).
///
/// The tokens last sent per device are remembered (`defaults`), so a launch sends nothing when nothing changed.
@MainActor
final class PushRegistrar {
    /// A hub to register with, and the client of the person's session there.
    struct Target {
        let origin: HubOrigin
        let personID: String
        let api: any HubAPI
    }

    private enum Word {
        /// Register (again) with the session.
        case put(Target)
        /// Send the tokens with the device's secret.
        case tokens
    }

    private let store: any PushKeyStore
    private let publicAPI: any PushPublicAPI
    private let bundle: String
    private let environment: PushEnvironment
    private let tokens: @MainActor () -> (voip: Data?, alert: Data?)
    private let retryDelays: [Duration]
    private let defaults: UserDefaults
    private let log = Logger(subsystem: PushConfig.appBundle, category: "devices")

    private var words: [String: Word] = [:]
    /// The running loop of each device, with a token of its own (a stopped loop that ends late leaves a newer alone).
    private var loops: [String: (token: UUID, task: Task<Void, Never>)] = [:]
    private var waits: [String: Task<Void, Never>] = [:]
    /// The session of each hub, from its latest `register`.
    private var targets: [HubOrigin: Target] = [:]

    /// - Parameters:
    ///   - store: the device entries.
    ///   - publicAPI: the device's own updates and deletes.
    ///   - tokens: the VoIP and the alert token as the system gave them.
    ///   - defaults: where the tokens last sent are remembered.
    init(store: any PushKeyStore, publicAPI: any PushPublicAPI, bundle: String = PushConfig.appBundle,
         environment: PushEnvironment, tokens: @escaping @MainActor () -> (voip: Data?, alert: Data?),
         retryDelays: [Duration] = [.seconds(5), .seconds(20), .seconds(60)], defaults: UserDefaults) {
        self.store = store
        self.publicAPI = publicAPI
        self.bundle = bundle
        self.environment = environment
        self.tokens = tokens
        self.retryDelays = retryDelays
        self.defaults = defaults
    }

    // MARK: Words

    /// The person has a session on the hub, and the hub sends pushes: this iPhone is put there (again). Waits for a
    /// token when the system has given none yet (`tokensChanged` comes then).
    func register(_ target: Target) {
        targets[target.origin] = target
        do {
            // Another person signed in on this hub before: their entry goes, with the device's own delete.
            for old in try store.allEntries()
            where old.origin == target.origin && old.personID != target.personID && old.platform == .ios {
                forget(old)
            }
            let entry = try store.makeEntry(origin: target.origin, personID: target.personID, platform: .ios)
            guard hasTokens else { return }
            say(entry.deviceID, .put(target))
        } catch {
            log.error("no device entry for a hub: \(String(describing: error), privacy: .public)")
        }
    }

    /// The system gave a new token: each device whose hub has not got it yet is told.
    func tokensChanged() {
        guard hasTokens, let entries = try? store.allEntries() else { return }
        for entry in entries where entry.platform == .ios && sent(entry.deviceID) != fingerprint {
            if entry.isRegistered {
                say(entry.deviceID, .tokens)
            } else if let target = targets[entry.origin], target.personID == entry.personID {
                say(entry.deviceID, .put(target))
            }
        }
    }

    /// Signing out of a hub or removing it: its devices are deleted at the hub (the session's `DELETE`, else the
    /// device's own), then their entries are forgotten. Waited for, so that the session still works.
    func unregister(origin: HubOrigin, api: (any HubAPI)?) async {
        targets[origin] = nil
        let entries = ((try? store.allEntries()) ?? []).filter { $0.origin == origin }
        for entry in entries {
            stop(entry.deviceID)
            var deleted = false
            if let api {
                do {
                    try await api.deleteDevice(id: entry.deviceID)
                    deleted = true
                } catch let error as HubError where error.code == .notFound {
                    deleted = true
                } catch {}
            }
            if !deleted, entry.isRegistered { try? await publicAPI.deleteDevice(entry) }
            try? store.delete(deviceID: entry.deviceID)
            remember(entry.deviceID, nil)
        }
    }

    /// Waits until no word is being sent (tests).
    func idle() async {
        while let loop = loops.values.first { await loop.task.value }
    }

    // MARK: The loops

    private var hasTokens: Bool {
        let t = tokens()
        return t.voip != nil || t.alert != nil
    }

    /// The tokens as they would be sent now.
    private var fingerprint: String {
        let t = tokens()
        return [environment.rawValue, t.voip.map(PushToken.hex) ?? "", t.alert.map(PushToken.hex) ?? ""]
            .joined(separator: "|")
    }

    private func sent(_ id: String) -> String? { defaults.string(forKey: "push.sent.\(id)") }

    private func remember(_ id: String, _ value: String?) { defaults.set(value, forKey: "push.sent.\(id)") }

    private func say(_ id: String, _ word: Word) {
        words[id] = word
        waits.removeValue(forKey: id)?.cancel() // a waiting retry goes at once, with the newer word
        guard loops[id] == nil else { return }
        let token = UUID()
        loops[id] = (token, Task { [weak self] in await self?.run(id, token) })
    }

    private func stop(_ id: String) {
        words[id] = nil
        waits.removeValue(forKey: id)?.cancel()
        loops.removeValue(forKey: id)?.task.cancel()
    }

    /// Forgets another person's entry on a hub: deleted by its own secret, without waiting.
    private func forget(_ entry: PushDeviceEntry) {
        stop(entry.deviceID)
        try? store.delete(deviceID: entry.deviceID)
        remember(entry.deviceID, nil)
        guard entry.isRegistered else { return }
        let publicAPI = publicAPI
        Task { try? await publicAPI.deleteDevice(entry) }
    }

    private func run(_ id: String, _ token: UUID) async {
        var failures = 0
        while let word = words.removeValue(forKey: id), !Task.isCancelled {
            do {
                try await send(word, id)
                failures = 0
            } catch is CancellationError {
                break
            } catch {
                log.notice("a device was not registered: \(String(describing: error), privacy: .public)")
                guard Self.isRetryable(error), failures < retryDelays.count else { continue }
                if words[id] == nil { words[id] = word } // a newer word wins
                let delay = retryDelays[failures]
                failures += 1
                let wait = Task { _ = try? await Task.sleep(for: delay) }
                waits[id] = wait
                await wait.value
                waits[id] = nil
            }
        }
        if loops[id]?.token == token { loops[id] = nil }
    }

    private func send(_ word: Word, _ id: String) async throws {
        guard var entry = try store.entry(deviceID: id) else { return }
        let now = fingerprint
        let t = tokens()
        switch word {
        case .put(let target):
            let registration = DeviceRegistration(entry: entry, bundle: bundle, env: environment, voipToken: t.voip,
                                                  alertToken: t.alert, ring: entry.isRegistered ? nil : true)
            let answer: DeviceRegistered
            do {
                answer = try await target.api.registerDevice(id: id, registration)
            } catch let error as HubError where error.code == .deviceTaken {
                // The id is another person's on this hub: a new entry, put at once.
                try store.delete(deviceID: id)
                remember(id, nil)
                register(target)
                return
            }
            if let secret = answer.secret, store.entry(deviceIDIfPresent: id) != nil {
                entry.secret = secret
                try store.save(entry)
            }
        case .tokens:
            guard entry.isRegistered else {
                if let target = targets[entry.origin], target.personID == entry.personID {
                    try await send(.put(target), id)
                }
                return
            }
            do {
                try await publicAPI.updateTokens(entry, voipToken: t.voip.map(PushToken.hex),
                                                 alertToken: t.alert.map(PushToken.hex))
            } catch let error as HubError where error.code == .notFound {
                // The hub dropped the device (its passkey went) or the secret is not its own: register again.
                entry.secret = nil
                try store.save(entry)
                remember(id, nil)
                if let target = targets[entry.origin], target.personID == entry.personID {
                    try await send(.put(target), id)
                }
                return
            }
        }
        remember(id, now)
    }

    /// The network, 408, 429 and 5xx: worth another try.
    static func isRetryable(_ error: any Error) -> Bool {
        CallRetry.isRetryable(error)
    }
}

private extension PushKeyStore {
    /// The entry of an id, nil also when the Keychain fails.
    func entry(deviceIDIfPresent id: String) -> PushDeviceEntry? {
        (try? entry(deviceID: id)) ?? nil
    }
}
