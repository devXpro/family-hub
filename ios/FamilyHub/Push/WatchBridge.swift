import Foundation
import HubKit
import OSLog

/// The iPhone's side of its watch's pushes (ios/README.md, "The watch"; HubKit's `WatchLink`).
///
/// - The watch reports its token and its entries (`WatchReport`). Each entry of a hub where this iPhone is registered
///   (its own entry is there) for the same person, and whose watch device was not removed on the settings page, is
///   kept in the iPhone's store, and the registrar puts it with the hub's session (platform `watchos`, the watch's
///   bundle, «Apple Watch», ring on, the watch's alert token on a hub whose discovery says `watch_alerts`) while the
///   watch has no secret for it. A watch entry the watch no longer reports, or replaced by another one of the same
///   hub, is deleted at the hub.
/// - The iPhone reports back (`PhoneReport`): each saved hub, where the watch stands there, whether it takes the
///   watch's alert token (`watch_alerts`), the secrets the watch is still waiting for, and the watch entries it
///   deleted (`dropped`: never registered again, the watch makes new ones).
/// - Signing out of a hub or removing it deletes the watch's device there with the iPhone's own (`PushRegistrar`);
///   the watch, told, forgets its entry.
@MainActor
final class WatchBridge: WatchDeviceSource {
    static let droppedKey = "push.watch.dropped"
    static let offKey = "push.watch.off"
    /// How many deleted ids are remembered and told.
    static let droppedLimit = 64

    private let channel: any WatchChannel
    private let store: any PushKeyStore
    private let registrar: PushRegistrar
    private let defaults: UserDefaults
    /// The saved hubs.
    private let hubs: @MainActor () -> [SavedHub]
    private let log = Logger(subsystem: PushConfig.appBundle, category: "watch")

    /// The watch's latest report.
    private(set) var report: WatchReport?
    /// The hubs whose watch device was removed on the settings page: not registered again until turned on there.
    private(set) var offHubs: Set<String>
    private var lastSent: PhoneReport?

    init(channel: any WatchChannel, store: any PushKeyStore, registrar: PushRegistrar, defaults: UserDefaults,
         hubs: @escaping @MainActor () -> [SavedHub]) {
        self.channel = channel
        self.store = store
        self.registrar = registrar
        self.defaults = defaults
        self.hubs = hubs
        offHubs = Set(defaults.stringArray(forKey: Self.offKey) ?? [])
        registrar.watch = self
        channel.onContext = { [weak self] in self?.received($0) }
        // The line came up, or a watch app was installed: what was sent before may never have arrived.
        channel.onState = { [weak self] in
            self?.lastSent = nil
            self?.refresh()
        }
    }

    /// Starts the line, and reads the watch's report the system kept.
    func start() {
        channel.activate()
        received(channel.receivedContext)
    }

    /// A paired watch has the watch app.
    var hasWatch: Bool { channel.counterpartInstalled }

    // MARK: WatchDeviceSource

    var watchDevice: WatchDevice? { report?.device }

    func phoneRegisters(_ entry: PushDeviceEntry) -> Bool {
        report?.entries.first { $0.entry.deviceID == entry.deviceID }.map { $0.state != .registered } ?? false
    }

    // MARK: The watch's report

    func received(_ context: [String: Any]) {
        guard let report = WatchLink.watchReport(from: context) else { return }
        guard report.device.bundle == PushConfig.watchBundle else {
            log.notice("a watch report of another bundle")
            return
        }
        self.report = report
        sync()
    }

    /// The watch's entries against the iPhone's: the new ones kept, the gone ones deleted, then the puts; then the watch
    /// is told. Also after this iPhone registered on a hub, or left one.
    func sync() {
        guard let report else {
            refresh()
            return
        }
        let dropped = Set(self.dropped)
        let kept = ((try? store.allEntries()) ?? []).filter { $0.platform == .watchos }
        var reported = Set<String>()
        for item in report.entries where !dropped.contains(item.entry.deviceID) {
            let entry = item.entry
            guard wantsWatch(origin: entry.origin, personID: entry.personID) else { continue }
            reported.insert(entry.deviceID)
            if var mine = kept.first(where: { $0.deviceID == entry.deviceID }) {
                // The hub refused the secret the watch had: it goes here too, and the entry is put again.
                if item.state == .rejected, let secret = mine.secret, item.rejected == WatchLink.tag(secret) {
                    mine.secret = nil
                    try? store.save(mine)
                }
            } else {
                // A new entry: one before it for the same hub and person is the watch's predecessor.
                for old in kept where old.origin == entry.origin && old.personID == entry.personID
                    && old.deviceID != entry.deviceID {
                    registrar.drop(old)
                }
                try? store.save(entry)
            }
        }
        for old in kept where !reported.contains(old.deviceID) && ((try? store.entry(deviceID: old.deviceID)) ?? nil) != nil {
            registrar.drop(old) // the watch forgot it, or it may not be registered here any more
        }
        registrar.watchChanged()
        refresh()
    }

    /// The watch is registered on a hub: a saved hub of that person, where this iPhone is registered, and whose watch
    /// device was not removed on the settings page.
    private func wantsWatch(origin: HubOrigin, personID: String) -> Bool {
        hubs().contains { $0.origin == origin && $0.personID == personID } && !isOff(origin)
            && ((try? store.entry(origin: origin, personID: personID, platform: .ios)) ?? nil) != nil
    }

    // MARK: The iPhone's report

    /// Tells the watch where it stands, when that changed.
    func refresh() {
        let report = phoneReport()
        guard report != lastSent else { return }
        lastSent = report
        channel.send(WatchLink.context(report))
    }

    /// Each saved hub with where the watch stands there.
    func phoneReport() -> PhoneReport {
        let watchStates = Dictionary((report?.entries ?? []).map { ($0.entry.deviceID, $0.state) },
                                     uniquingKeysWith: { a, _ in a })
        let hubs = hubs().map { hub -> PhoneReport.Hub in
            let mine = (try? store.entry(origin: hub.origin, personID: hub.personID, platform: .watchos)) ?? nil
            let state: PhoneReport.HubState
            if isOff(hub.origin) {
                state = .watchOff
            } else if !wantsWatch(origin: hub.origin, personID: hub.personID) {
                state = .phoneOff
            } else if mine?.isRegistered == true {
                state = .on
            } else {
                state = .waiting
            }
            // The secret only while the watch has not got it.
            let secret = mine.flatMap { watchStates[$0.deviceID] == .registered ? nil : $0.secret }
            return PhoneReport.Hub(origin: hub.origin, personID: hub.personID, name: hub.name, state: state,
                                   deviceID: state.wantsEntry ? mine?.deviceID : nil,
                                   secret: state.wantsEntry ? secret : nil,
                                   watchAlerts: state.wantsEntry && registrar.takesWatchAlerts(hub.origin))
        }
        return PhoneReport(hubs: hubs, dropped: dropped)
    }

    // MARK: Changes

    /// The registrar changed an entry: a watch entry forgotten is remembered as dropped; the watch is told.
    func entryChanged(_ change: PushEntryChange) {
        if case .forgotten(let entry) = change, entry.platform == .watchos {
            var ids = dropped.filter { $0 != entry.deviceID }
            ids.append(entry.deviceID)
            defaults.set(Array(ids.suffix(Self.droppedLimit)), forKey: Self.droppedKey)
        }
        refresh()
    }

    /// The watch entries deleted here, oldest first.
    var dropped: [String] { defaults.stringArray(forKey: Self.droppedKey) ?? [] }

    // MARK: The settings page

    func isOff(_ origin: HubOrigin) -> Bool { offHubs.contains(origin.string) }

    /// Whether a device of the hub's list is this iPhone's watch (an entry the iPhone keeps for it).
    func isMyWatch(_ deviceID: String) -> Bool {
        ((try? store.entry(deviceID: deviceID)) ?? nil)?.platform == .watchos
    }

    /// The watch's device was removed on the settings page: its entry goes here, and it is not registered there again
    /// until `turnOn`.
    func turnOff(_ origin: HubOrigin) {
        setOff(origin, true)
        for entry in ((try? store.allEntries()) ?? []) where entry.origin == origin && entry.platform == .watchos {
            registrar.drop(entry)
        }
        refresh()
    }

    /// «Получать звонки на Apple Watch»: the watch makes a new entry there, and the iPhone registers it.
    func turnOn(_ origin: HubOrigin) {
        setOff(origin, false)
        sync()
        refresh()
    }

    private func setOff(_ origin: HubOrigin, _ off: Bool) {
        if off { offHubs.insert(origin.string) } else { offHubs.remove(origin.string) }
        defaults.set(offHubs.sorted(), forKey: Self.offKey)
    }
}
