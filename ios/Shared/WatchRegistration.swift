import Foundation
import HubKit
import Observation

/// The watch's side of its pushes (ios/README.md, "The watch"; HubKit's `WatchLink`). Compiled into both apps so the
/// iPhone's tests can run it; only the watch app makes one.
///
/// - The iPhone reports its hubs (`PhoneReport`). For each hub where the watch is wanted (`on`, `waiting`) the watch
///   keeps one device entry (a random id, a random seal key, in its own Keychain), and takes the secret the iPhone
///   hands back for it; an entry of a hub no longer wanted, or one the iPhone dropped, is forgotten here and deleted at
///   the hub with its own secret.
/// - It reports back (`WatchReport`): its PushKit token, its alert token, environment and bundle, and its entries with
///   their state (`new`: the iPhone puts it with its session; `registered`; `rejected`: the hub refused its secret).
/// - Its token changes go from the watch itself, with each entry's secret, over its own network (`PushRegistrar`,
///   platform `watchos`); an entry without a secret waits for the iPhone, which has the new tokens in the report.
/// - The alert token goes only to a hub the iPhone says takes it (`PhoneReport.Hub.watchAlerts`, the hub's discovery
///   `watch_alerts`): an older hub refuses a watch's alert token, and the watch's calls must keep working there. A hub
///   that refuses it all the same (`400 invalid`) gets the VoIP token again without it, and the alert token only after
///   the iPhone has said that hub does not take it, then that it does (`PushRegistrar.alertHubsChanged`).
@Observable
@MainActor
final class WatchRegistration {
    /// What the watch's status screen shows for one hub.
    struct HubStatus: Sendable, Equatable, Identifiable {
        enum State: Sendable, Equatable {
            /// Calls ring on this watch.
            case on
            /// The watch is being registered: the iPhone is needed for that.
            case waiting
            /// The iPhone gets no calls from the hub, so neither does the watch.
            case phoneOff
            /// The watch's device was removed on the iPhone.
            case watchOff
        }

        let id: String
        let name: String
        let state: State
    }

    static let rejectedKey = "push.watch.rejected"

    /// The hubs as the iPhone last reported them, with where this watch stands.
    private(set) var hubs: [HubStatus] = []
    /// The iPhone has reported at least once.
    private(set) var heardFromPhone = false
    /// A hub where the watch is wanted sends its alerts to the watch itself: notifications are worth asking for here.
    private(set) var alertsWanted = false

    @ObservationIgnored let registrar: PushRegistrar
    @ObservationIgnored private let store: any PushKeyStore
    @ObservationIgnored private let channel: any WatchChannel
    @ObservationIgnored private let bundle: String
    @ObservationIgnored private let environment: PushEnvironment
    @ObservationIgnored private let token: @MainActor () -> Data?
    @ObservationIgnored private let alertToken: @MainActor () -> Data?
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var phone: PhoneReport?
    @ObservationIgnored private var lastSent: WatchReport?
    @ObservationIgnored private let alertHubs: AlertHubs

    /// The hubs the iPhone says take the watch's alert token.
    @MainActor private final class AlertHubs {
        var origins: Set<HubOrigin> = []
    }

    /// - Parameters:
    ///   - store: the watch's device entries (its own Keychain).
    ///   - publicAPI: the hubs' public notify API, over the watch's own network.
    ///   - channel: the line to the iPhone app.
    ///   - bundle: the watch app's bundle.
    ///   - token: the watch's PushKit token.
    ///   - alertToken: the watch's own notification token.
    ///   - defaults: the tokens last sent, the tags of refused secrets.
    init(store: any PushKeyStore, publicAPI: any PushPublicAPI, channel: any WatchChannel,
         bundle: String = PushConfig.watchBundle, environment: PushEnvironment, token: @escaping @MainActor () -> Data?,
         alertToken: @escaping @MainActor () -> Data? = { nil },
         retryDelays: [Duration] = [.seconds(5), .seconds(20), .seconds(60)], defaults: UserDefaults) {
        self.store = store
        self.channel = channel
        self.bundle = bundle
        self.environment = environment
        self.token = token
        self.alertToken = alertToken
        self.defaults = defaults
        // The hubs that take the alert token, as the iPhone last said: set below, read on every word.
        let alertHubs = AlertHubs()
        self.alertHubs = alertHubs
        registrar = PushRegistrar(store: store, publicAPI: publicAPI, bundle: bundle, environment: environment,
                                  tokens: { (token(), alertToken()) }, retryDelays: retryDelays, defaults: defaults,
                                  platform: .watchos, takesAlertToken: { alertHubs.origins.contains($0) })
        registrar.onChange = { [weak self] in self?.entryChanged($0) }
        channel.onContext = { [weak self] in self?.received($0) }
        // The line came up, or the iPhone app was installed: what was sent before may never have arrived.
        channel.onState = { [weak self] in
            self?.lastSent = nil
            self?.report()
        }
    }

    /// Starts the line, reads the iPhone's report the system kept, and tells the iPhone this watch's state.
    func start() {
        channel.activate()
        received(channel.receivedContext)
        report()
    }

    /// The system gave a new token (or took it back): each registered entry sends it itself; the iPhone hears it too,
    /// for the entries that wait for it.
    func tokensChanged() {
        registrar.tokensChanged()
        report()
    }

    // MARK: The iPhone's report

    func received(_ context: [String: Any]) {
        guard let phone = WatchLink.phoneReport(from: context) else { return }
        self.phone = phone
        heardFromPhone = true
        alertHubs.origins = Set(phone.hubs.filter { $0.state.wantsEntry && $0.watchAlerts }.map(\.origin))
        registrar.alertHubsChanged(alertHubs.origins)
        let dropped = Set(phone.dropped)
        let wanted = phone.hubs.filter(\.state.wantsEntry)
        for entry in entries() {
            let stillWanted = wanted.contains { $0.origin == entry.origin && $0.personID == entry.personID }
            if dropped.contains(entry.deviceID) || !stillWanted { forget(entry) }
        }
        for hub in wanted {
            guard var entry = try? store.makeEntry(origin: hub.origin, personID: hub.personID, platform: .watchos)
            else { continue }
            if hub.deviceID == entry.deviceID, let secret = hub.secret, secret != entry.secret,
               rejected[entry.deviceID] != WatchLink.tag(secret) {
                entry.secret = secret
                try? store.save(entry)
                setRejected(entry.deviceID, nil)
            }
        }
        // A secret just taken sends the tokens the hub may not have; a hub that now takes the alert token gets it.
        registrar.tokensChanged()
        updateStatus()
        report()
    }

    /// The watch's own entries.
    private func entries() -> [PushDeviceEntry] {
        ((try? store.allEntries()) ?? []).filter { $0.platform == .watchos }
    }

    /// Forgets an entry here and deletes its device at the hub with its own secret (the iPhone may have done it).
    private func forget(_ entry: PushDeviceEntry) {
        setRejected(entry.deviceID, nil)
        registrar.drop(entry)
    }

    private func updateStatus() {
        let mine = entries()
        hubs = (phone?.hubs ?? []).map { hub in
            let entry = mine.first { $0.origin == hub.origin && $0.personID == hub.personID }
            let state: HubStatus.State
            switch hub.state {
            case .on, .waiting: state = entry?.isRegistered == true ? .on : .waiting
            case .phoneOff: state = .phoneOff
            case .watchOff: state = .watchOff
            }
            return HubStatus(id: hub.id, name: hub.name, state: state)
        }
        alertsWanted = !alertHubs.origins.isEmpty
    }

    // MARK: The watch's report

    /// Tells the iPhone this watch's token and entries, when they changed.
    func report() {
        let report = watchReport()
        guard report != lastSent else { return }
        lastSent = report
        channel.send(WatchLink.context(report))
    }

    func watchReport() -> WatchReport {
        let device = WatchDevice(voipToken: token().map(PushToken.hex), alertToken: alertToken().map(PushToken.hex),
                                 env: environment, bundle: bundle)
        let items = entries().map { entry -> WatchReport.Entry in
            if entry.isRegistered { return .init(entry, state: .registered) }
            if let tag = rejected[entry.deviceID] { return .init(entry, state: .rejected, rejected: tag) }
            return .init(entry, state: .new)
        }
        return WatchReport(device: device, entries: items)
    }

    // MARK: Changes

    private func entryChanged(_ change: PushEntryChange) {
        if case .rejected(let refused) = change, let secret = refused.secret {
            setRejected(refused.deviceID, WatchLink.tag(secret))
        }
        updateStatus()
        report()
    }

    /// The tag of the secret the hub refused, per entry.
    private var rejected: [String: String] {
        defaults.dictionary(forKey: Self.rejectedKey) as? [String: String] ?? [:]
    }

    private func setRejected(_ id: String, _ tag: String?) {
        var all = rejected
        all[id] = tag
        defaults.set(all, forKey: Self.rejectedKey)
    }
}
