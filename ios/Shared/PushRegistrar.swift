import Foundation
import HubKit
import OSLog

/// What a registrar did to an entry that someone else must know (the watch's hand-over, `WatchBridge` and
/// `WatchRegistration`).
enum PushEntryChange: Sendable {
    /// A new device: the hub gave the entry its secret, now saved.
    case secret(PushDeviceEntry)
    /// The hub refused the entry's secret (`404` on its own update): the entry, as it was, with the refused secret.
    case rejected(PushDeviceEntry)
    /// The entry was deleted at its hub (or tried to be) and forgotten here.
    case forgotten(PushDeviceEntry)
    /// The hub refused a watch's alert token (`400 invalid` of a request that carried it): the request went again
    /// without it, and the hub is not sent it again until a fresh discovery says `watch_alerts`.
    case alertTokenRefused(PushDeviceEntry)
}

/// The watch whose device entries this iPhone registers with its sessions (`WatchBridge`).
@MainActor
protocol WatchDeviceSource: AnyObject {
    /// The watch's token, environment and bundle, as the watch last told them; nil while it has not.
    var watchDevice: WatchDevice? { get }
    /// Whether the iPhone sends this watch entry's token (the watch has no secret of its own for it yet).
    func phoneRegisters(_ entry: PushDeviceEntry) -> Bool
}

/// Keeps every hub's record of this device true (docs/PUSH.md, "Devices"); ported from VoxBridge's
/// `HubDeviceRegistrar`. The iPhone's and the watch's, each with its own `platform`.
///
/// - Each (hub, person) has one device entry per platform (`PushDeviceEntry`: a random id, a random seal key, in the
///   Keychain, this device only). On the iPhone `register` puts its own with the session (`PUT /api/me/devices/{id}`:
///   both tokens, the environment, «iPhone», ring on for a new one) and keeps the secret a new device gets; the watch's
///   entries it keeps for the watch (`watch`) are put the same way with the watch's token, bundle and «Apple Watch».
/// - A new token goes with the device's own secret (`POST …/devices/{id}/tokens`): no session, so it works in the
///   background, and on the watch over its own network. Without a secret, or when the hub no longer knows the device,
///   the session's `PUT` is used, when a session is at hand (on the watch: the iPhone's, through `WatchRegistration`).
/// - One loop per device, and the latest word wins: a word that comes while one is being sent replaces any that waits.
///   A word that fails is sent again after each of `retryDelays`, unless a newer one came; then it is left until the
///   next change.
/// - A delete goes through the same loop (`drop`, `unregister`): it waits for a request of that device already on its
///   way, and no later word of that device is sent. A delete flying beside a put could land first and leave the hub
///   with a device this app forgot (VoxBridge's bug, fixed there in 0.15.1).
/// - Signing out of a hub, or removing it: its devices are deleted (the session's `DELETE`, else the device's own),
///   their entries forgotten (`unregister`).
/// - The watch's calls keep working on any hub: a request that carried a watch's alert token and got `400 invalid` goes
///   once more without it, and that hub is not sent the alert token again until a fresh discovery says `watch_alerts`
///   (on the iPhone the next `register`; on the watch the iPhone's report saying the hub does not take it, then that
///   it does).
///
/// The tokens last sent per device are remembered (`defaults`), so a launch sends nothing when nothing changed; only
/// the watch's entries are put once a launch (`register`), so that a watch alert token the hub cleared comes back.
@MainActor
final class PushRegistrar {
    /// A hub to register with, and the client of the person's session there.
    struct Target {
        let origin: HubOrigin
        let personID: String
        let api: any HubAPI
        /// The hub takes a watch's own alert token (discovery's `watch_alerts`, hub v1.9.0): the put of a watch entry
        /// carries it only then. An older hub refuses it with 400.
        var watchAlerts = false
        /// The hub takes device keys (discovery's `confirm`): the iPhone's put carries its keys only then (an older hub
        /// ignores them).
        var confirm = false
    }

    private enum Word {
        /// Register (again) with the session.
        case put(Target)
        /// Send the tokens with the device's secret.
        case tokens
        /// Delete the device at its hub (the session's `DELETE` when given, else the device's own); the entry is
        /// already forgotten here.
        case delete(PushDeviceEntry, (any HubAPI)?)
    }

    private let store: any PushKeyStore
    private let publicAPI: any PushPublicAPI
    private let bundle: String
    private let environment: PushEnvironment
    private let tokens: @MainActor () -> (voip: Data?, alert: Data?)
    /// Whether a hub takes this device's alert token: always on the iPhone; on the watch only where the iPhone said the
    /// hub's discovery says `watch_alerts`.
    private let takesAlertToken: @MainActor (HubOrigin) -> Bool
    /// The device keys of an entry and their proof (docs/PUSH.md, "Device keys"), when the person turned
    /// confirmations on for it.
    private let keys: @MainActor (PushDeviceEntry) -> DeviceKeysWire?
    private let retryDelays: [Duration]
    private let defaults: UserDefaults
    /// The platform of this device's own entries.
    let platform: PushPlatform
    private let log = Logger(subsystem: PushConfig.appBundle, category: "devices")

    /// The paired watch whose entries the iPhone registers (nil on the watch, and without one).
    weak var watch: (any WatchDeviceSource)?
    /// Told when an entry got its secret, lost it, or was forgotten.
    var onChange: (@MainActor (PushEntryChange) -> Void)?
    /// The language the app shows the hub in (a BCP 47 tag, as it passes `?lang=`): sent with this device's puts.
    var language: @MainActor () -> String = { Bundle.main.preferredLocalizations.first ?? "en" }

    private var words: [String: Word] = [:]
    /// The running loop of each device, with a token of its own (a stopped loop that ends late leaves a newer alone).
    private var loops: [String: (token: UUID, task: Task<Void, Never>)] = [:]
    private var waits: [String: Task<Void, Never>] = [:]
    /// The session of each hub, from its latest `register`.
    private var targets: [HubOrigin: Target] = [:]
    /// Devices being deleted or deleted: no other word of theirs is sent.
    private var doomed: Set<String> = []
    /// The watch entries whose memory `register` forgot this launch: once a launch, as this iPhone's own put.
    private var refreshed: Set<String> = []
    /// An entry's last put the hub refused until the person confirms with their passkey (403 `step_up_required`: new
    /// device keys from a session of another passkey than the entry's); not retried, cleared by a put the hub takes.
    private(set) var refusals: [String: HubError] = [:]

    /// - Parameters:
    ///   - store: the device entries.
    ///   - publicAPI: the device's own updates and deletes.
    ///   - bundle: this device's app bundle.
    ///   - tokens: this device's VoIP and alert token as the system gave them.
    ///   - defaults: where the tokens last sent are remembered.
    ///   - platform: this device's platform.
    ///   - takesAlertToken: whether a hub takes this device's alert token (the watch's: only where `watch_alerts`).
    init(store: any PushKeyStore, publicAPI: any PushPublicAPI, bundle: String = PushConfig.appBundle,
         environment: PushEnvironment, tokens: @escaping @MainActor () -> (voip: Data?, alert: Data?),
         retryDelays: [Duration] = [.seconds(5), .seconds(20), .seconds(60)], defaults: UserDefaults,
         platform: PushPlatform = .ios, takesAlertToken: @escaping @MainActor (HubOrigin) -> Bool = { _ in true },
         keys: @escaping @MainActor (PushDeviceEntry) -> DeviceKeysWire? = { _ in nil }) {
        self.store = store
        self.publicAPI = publicAPI
        self.bundle = bundle
        self.environment = environment
        self.tokens = tokens
        self.retryDelays = retryDelays
        self.defaults = defaults
        self.platform = platform
        self.takesAlertToken = takesAlertToken
        self.keys = keys
    }

    // MARK: Words

    /// The person has a session on the hub, and the hub sends pushes: this device is put there (again), and so is each
    /// watch entry of the hub that waits for the iPhone. Waits for a token when the system has given none yet
    /// (`tokensChanged` comes then).
    func register(_ target: Target) {
        targets[target.origin] = target
        setWatchAlerts(target.origin, target.watchAlerts)
        do {
            // Another person signed in on this hub before: their entries go, with the devices' own deletes.
            for old in try store.allEntries() where old.origin == target.origin && old.personID != target.personID {
                drop(old)
            }
            let entry = try store.makeEntry(origin: target.origin, personID: target.personID, platform: platform)
            if hasTokens {
                refusals[entry.deviceID] = nil // this put answers again
                say(entry.deviceID, .put(target))
            }
            // Once a launch the watch's entries are put too, as this iPhone's own: the hub may have cleared the
            // watch's alert token (docs/PUSH.md), and nothing else would send it again before the watch's next change.
            if platform != .watchos {
                for watchEntry in try store.allEntries() where watchEntry.platform == .watchos
                    && watchEntry.origin == target.origin && watchEntry.personID == target.personID
                    && refreshed.insert(watchEntry.deviceID).inserted {
                    remember(watchEntry.deviceID, nil)
                }
            }
            watchChanged()
        } catch {
            log.error("no device entry for a hub: \(String(describing: error), privacy: .public)")
        }
    }

    /// The system gave a new token: each device of this platform whose hub has not got it yet is told.
    func tokensChanged() {
        guard hasTokens, let entries = try? store.allEntries() else { return }
        for entry in entries where entry.platform == platform && sent(entry.deviceID) != fingerprint(entry.origin) {
            if entry.isRegistered {
                say(entry.deviceID, .tokens)
            } else if let target = targets[entry.origin], target.personID == entry.personID {
                say(entry.deviceID, .put(target))
            }
        }
    }

    /// The watch told something new (its token, its entries): each watch entry that waits for the iPhone and whose hub
    /// has a session here is put.
    func watchChanged() {
        guard let entries = try? store.allEntries() else { return }
        for entry in entries {
            if let target = targets[entry.origin], target.personID == entry.personID, needsWatchPut(entry, target) {
                say(entry.deviceID, .put(target))
            }
        }
    }

    /// Whether the hub takes the watch's own alert token, as its discovery said when this iPhone last registered there
    /// (kept across launches, so the watch is not told otherwise before the hub is registered again).
    func takesWatchAlerts(_ origin: HubOrigin) -> Bool {
        watchAlertHubs.contains(origin.string)
    }

    /// Deletes one device at its hub (with the hub's session when this registrar has one for its person, else its own
    /// secret) through its loop, and forgets its entry now. Not waited for.
    func drop(_ entry: PushDeviceEntry) {
        let target = targets[entry.origin]
        drop(entry, api: target?.personID == entry.personID ? target?.api : nil)
    }

    /// Signing out of a hub, or removing it: its devices are deleted at the hub (the session's `DELETE`, else the
    /// device's own), each after any request of it on its way, and their entries are forgotten. Waited for, so that
    /// the session still works.
    func unregister(origin: HubOrigin, api: (any HubAPI)?) async {
        targets[origin] = nil
        setWatchAlerts(origin, false)
        let entries = ((try? store.allEntries()) ?? []).filter { $0.origin == origin }
        for entry in entries { drop(entry, api: api) }
        for entry in entries { await loops[entry.deviceID]?.task.value }
    }

    /// The hubs the iPhone now says take this watch's alert token: a refusal of any other hub is forgotten, so that the
    /// next word that it does take it (a fresh discovery's) sends the token again.
    func alertHubsChanged(_ origins: Set<HubOrigin>) {
        let kept = alertRefusedHubs.filter { origin in origins.contains { $0.string == origin } }
        if kept != alertRefusedHubs { defaults.set(kept.sorted(), forKey: Self.alertRefusedKey) }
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

    /// This device's tokens as a hub gets them: the alert token only where the hub takes it and did not refuse it.
    private func tokens(for origin: HubOrigin) -> (voip: Data?, alert: Data?) {
        let t = tokens()
        return (t.voip, takesAlertToken(origin) && !alertRefusedHubs.contains(origin.string) ? t.alert : nil)
    }

    /// This device's tokens as they would be sent to a hub now.
    /// The confirmation features this iPhone registers with its device keys (`confirm_features`).
    static let confirmFeatures = [ConfirmTrust.feature, ConfirmMint.feature]

    private func fingerprint(_ origin: HubOrigin) -> String {
        let t = tokens(for: origin)
        return [environment.rawValue, t.voip.map(PushToken.hex) ?? "", t.alert.map(PushToken.hex) ?? ""]
            .joined(separator: "|")
    }

    /// The watch's tokens as they would be put now: its alert token only on a hub that takes it.
    private func fingerprint(of watch: WatchDevice, alerts: Bool) -> String {
        [watch.env.rawValue, watch.voipToken ?? "", alerts ? watch.alertToken ?? "" : ""].joined(separator: "|")
    }

    /// A watch entry the iPhone keeps that the hub has not got with the watch's current tokens, while the watch waits
    /// for the iPhone; or, once a launch (`register` forgot what was sent), the watch's alert token on a hub that takes
    /// it, while the watch sends its own tokens.
    private func needsWatchPut(_ entry: PushDeviceEntry, _ target: Target) -> Bool {
        guard entry.platform == .watchos, platform != .watchos, let watch, let device = watch.watchDevice,
              device.voipToken != nil
        else { return false }
        guard watch.phoneRegisters(entry) else {
            return entry.isRegistered && target.watchAlerts && device.alertToken != nil && sent(entry.deviceID) == nil
        }
        return !entry.isRegistered || sent(entry.deviceID) != fingerprint(of: device, alerts: target.watchAlerts)
    }

    private static let watchAlertsKey = "push.watchAlerts"
    private static let alertRefusedKey = "push.alertRefused"

    /// The hubs that refused this watch's own alert token (on the watch), until the iPhone's report says they do not
    /// take it (`alertHubsChanged`).
    private var alertRefusedHubs: Set<String> { Set(defaults.stringArray(forKey: Self.alertRefusedKey) ?? []) }

    /// A hub refused a watch's alert token: on the iPhone its `watch_alerts` is dropped until its next discovery (and
    /// the watch is told so with the iPhone's report); on the watch the hub is marked until the iPhone's report says it.
    private func alertTokenRefused(_ entry: PushDeviceEntry) {
        log.notice("a hub refused the watch's alert token: sent again without it")
        if platform == .watchos {
            defaults.set((alertRefusedHubs.union([entry.origin.string])).sorted(), forKey: Self.alertRefusedKey)
        } else {
            setWatchAlerts(entry.origin, false)
            targets[entry.origin]?.watchAlerts = false
        }
        onChange?(.alertTokenRefused(entry))
    }

    /// The hubs that take the watch's own alert token (their origins).
    private var watchAlertHubs: Set<String> { Set(defaults.stringArray(forKey: Self.watchAlertsKey) ?? []) }

    private func setWatchAlerts(_ origin: HubOrigin, _ on: Bool) {
        var hubs = watchAlertHubs
        if on { hubs.insert(origin.string) } else { hubs.remove(origin.string) }
        defaults.set(hubs.sorted(), forKey: Self.watchAlertsKey)
    }

    private func sent(_ id: String) -> String? { defaults.string(forKey: "push.sent.\(id)") }

    private func remember(_ id: String, _ value: String?) { defaults.set(value, forKey: "push.sent.\(id)") }

    private func say(_ id: String, _ word: Word) {
        if case .delete = word {
            doomed.insert(id)
        } else if doomed.contains(id) {
            return // being deleted: nothing else of it goes
        }
        words[id] = word
        waits.removeValue(forKey: id)?.cancel() // a waiting retry goes at once, with the newer word
        guard loops[id] == nil else { return }
        let token = UUID()
        loops[id] = (token, Task { [weak self] in await self?.run(id, token) })
    }

    /// Forgets an entry here at once and deletes its device at the hub through its loop.
    private func drop(_ entry: PushDeviceEntry, api: (any HubAPI)?) {
        try? store.delete(deviceID: entry.deviceID)
        remember(entry.deviceID, nil)
        say(entry.deviceID, .delete(entry, api))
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
        if case .delete(let entry, let api) = word {
            await delete(entry, api: api)
            return
        }
        guard var entry = try store.entry(deviceID: id) else { return }
        switch word {
        case .put(let target):
            let registration: DeviceRegistration
            let now: String
            if entry.platform == platform {
                let t = tokens(for: target.origin)
                var mine = DeviceRegistration(entry: entry, bundle: bundle, env: environment, voipToken: t.voip,
                                              alertToken: t.alert, ring: entry.isRegistered ? nil : true)
                // The language the app shows the hub in, with every put: the hub writes its own alerts in it. The app
                // starts again when its language changes, and the next put carries the new one.
                mine.lang = DeviceRegistration.languageTag(language())
                // The iPhone's device keys go with every put of its own entry to a hub that takes them, so a device
                // the hub dropped and this put makes again has them too.
                if target.confirm, entry.platform == .ios {
                    mine.keys = keys(entry)
                    // What this app can approve beyond plain confirmations: pairings (`trust`).
                    if mine.keys != nil { mine.confirmFeatures = PushRegistrar.confirmFeatures }
                }
                registration = mine
                now = fingerprint(target.origin)
            } else {
                // A watch entry the iPhone keeps: the watch's own tokens, bundle and environment; its alert token only
                // on a hub that takes it (an older hub refuses the whole put). A watch that has its secret sends its
                // VoIP token itself, and the iPhone's copy may be older: only the alert token goes then.
                guard let watch, let device = watch.watchDevice, let voip = device.voipToken else { return }
                registration = DeviceRegistration(platform: entry.platform, bundle: device.bundle, env: device.env,
                                                  voipToken: watch.phoneRegisters(entry) ? voip : nil,
                                                  alertToken: target.watchAlerts ? device.alertToken : nil,
                                                  sealKey: entry.sealKey.base64EncodedString(),
                                                  name: entry.platform.deviceName, ring: entry.isRegistered ? nil : true)
                now = fingerprint(of: device, alerts: target.watchAlerts)
            }
            let answer: DeviceRegistered
            do {
                answer = try await target.api.registerDevice(id: id, registration)
            } catch let error as HubError where error.code == .deviceTaken {
                // The id is another person's on this hub: this entry goes, and the iPhone's own gets a new one, put at
                // once (a watch's is made again by the watch, which is told).
                try store.delete(deviceID: id)
                remember(id, nil)
                doomed.insert(id)
                onChange?(.forgotten(entry))
                if entry.platform == platform { register(target) }
                return
            } catch let error as HubError where error.code == .stepUpRequired {
                // Only the person can resolve it (a step-up in the session, then a put again): kept for the caller.
                refusals[id] = error
                return
            } catch let error as HubError where error.code == .invalid && entry.platform == .watchos
                && registration.alertToken != nil {
                // The hub refused the watch's alert token: the rest goes again without it, the hub marked.
                alertTokenRefused(entry)
                guard registration.voipToken != nil else { return }
                var plain = target
                plain.watchAlerts = false
                try await send(.put(plain), id)
                return
            }
            refusals[id] = nil
            if let secret = answer.secret, store.entry(deviceIDIfPresent: id) != nil {
                entry.secret = secret
                try store.save(entry)
                onChange?(.secret(entry))
            }
            remember(id, now)
        case .tokens:
            guard entry.isRegistered else {
                if let target = targets[entry.origin], target.personID == entry.personID {
                    try await send(.put(target), id)
                }
                return
            }
            let now = fingerprint(entry.origin)
            let t = tokens(for: entry.origin)
            do {
                try await publicAPI.updateTokens(entry, voipToken: t.voip.map(PushToken.hex),
                                                 alertToken: t.alert.map(PushToken.hex))
            } catch let error as HubError where error.code == .invalid && platform == .watchos && t.alert != nil {
                // The hub refused the watch's alert token: the VoIP token goes again without it, the hub marked.
                alertTokenRefused(entry)
                try await send(.tokens, id)
                return
            } catch let error as HubError where error.code == .notFound {
                // The hub dropped the device (its passkey went) or the secret is not its own: register again.
                let refused = entry
                entry.secret = nil
                try store.save(entry)
                remember(id, nil)
                onChange?(.rejected(refused))
                if let target = targets[entry.origin], target.personID == entry.personID {
                    try await send(.put(target), id)
                }
                return
            }
            remember(id, now)
        case .delete:
            return
        }
    }

    /// Deletes a device at its hub: with the session when given (a device the hub no longer knows counts as deleted),
    /// else, or when that fails, with the device's own secret. Never retried: whatever happens, the entry is gone here.
    private func delete(_ entry: PushDeviceEntry, api: (any HubAPI)?) async {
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
        remember(entry.deviceID, nil) // a put that was on its way may have written it meanwhile
        onChange?(.forgotten(entry))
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
