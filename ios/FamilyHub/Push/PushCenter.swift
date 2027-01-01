import Foundation
import HubKit
import Observation

/// Whether the system lets the app show notifications.
enum PushPermission: Sendable, Equatable {
    /// Never asked.
    case notDetermined
    /// The person said no, or turned them off in Settings.
    case denied
    /// Allowed (also provisionally).
    case allowed
}

/// The system's side of pushes, as the app needs it: `CallKitSystem` on the iPhone, `FakePushSystem` in tests and on
/// fake hubs. Its calls are the `CallSystem` it also is.
@MainActor
protocol PushSystem: AnyObject, CallSystem {
    /// PushKit's VoIP token, once `start` made the registry and the system answered.
    var voipToken: Data? { get }
    /// The alert token (`registerForRemoteNotifications`).
    var alertToken: Data? { get }
    /// Told on every change of a token.
    var onTokens: (@MainActor () -> Void)? { get set }
    /// Who answers the call screen and PushKit's pushes.
    var coordinator: CallCoordinator? { get set }
    /// Makes the PushKit registry and asks for the alert token: once the person allowed pushes, at every launch.
    func start()
    /// What the system says about notifications now.
    func permission() async -> PushPermission
    /// The system prompt (alert, sound, badge): true when allowed.
    func requestPermission() async -> Bool
}

/// What pushes take from the outside world (`AppEnvironment.push`).
@MainActor
struct PushParts {
    var system: any PushSystem
    /// The device entries: the shared Keychain group in the app.
    var store: any PushKeyStore
    /// The hubs' public notify API (`PublicNotifyClient`).
    var publicAPI: any PushPublicAPI
    var speaker: any CallSpeaker
    /// The APNs environment of this build's tokens.
    var environment: PushEnvironment
    /// Where the person's decision and the tokens last sent are kept.
    var defaults: UserDefaults
    /// Opens an alert's link (`UIApplication.open`).
    var openURL: @MainActor (URL) -> Void
    /// The device keys of confirmations: the Secure Enclave on an iPhone (docs/PUSH.md, "Device keys").
    var keyring = DeviceKeyring(store: InMemoryDeviceKeyStore(),
                                provider: DeviceKeyProviders.platform(verifier: DeviceOwnerVerifier()))
    /// The receivers the person trusted (TOFU), per hub and module.
    var pins: any ReceiverPinStore = InMemoryReceiverPinStore()
    /// The form fields seen sealed to the device, per hub, module and form (a weakened form is refused).
    var formSeals: any FormSealPinStore = InMemoryFormSealPinStore()
    /// The forms seen with a `pins: receiver` field, per hub, module and form (a form that drops it is refused).
    var formPins: any FormSealPinStore = InMemoryFormSealPinStore()
    /// The fields sealed to the device ever drawn masked or seen, per hub and module (the sealed prefill's masking).
    var formMasks: any FormSealPinStore = InMemoryFormSealPinStore()
    var callTiming = CallCoordinator.Timing()
    var retryDelays: [Duration] = [.seconds(5), .seconds(20), .seconds(60)]
    /// The line to the paired watch's app (`WatchSessionChannel`); nil where there is none (fakes, most tests).
    var watchChannel: (any WatchChannel)?
    /// The alerts whose tap was acted on (`PushSeen`): the shared Keychain group in the app.
    var seenTaps: any PushSeenStore = InMemoryPushSeenStore()
    /// The calls that rang on this iPhone (`PushSeen`): the shared Keychain group in the app.
    var seenCalls: any PushSeenStore = InMemoryPushSeenStore()
    /// The clock of the taps' list.
    var now: @Sendable () -> Date = { Date() }
}

/// The app's pushes and calls: the person's decision (the permission screen, once), the registration of this iPhone
/// on every hub that sends pushes, the calls, and the taps on alerts.
@Observable
@MainActor
final class PushCenter {
    /// What the person answered on the permission screen.
    enum Decision: String {
        /// «Разрешить»: registered everywhere.
        case allowed
        /// «Не сейчас»: nothing is registered; Семья → «Уведомления и звонки» offers to turn it on.
        case notNow
    }

    static let decisionKey = "push.decision"
    static let offKey = "push.off"

    /// The person's answer; nil until the permission screen was answered.
    private(set) var decision: Decision?
    /// What the system says about notifications (read again when the settings page shows and on foreground).
    private(set) var permission: PushPermission = .notDetermined
    /// The system said so in this run.
    private(set) var knowsPermission = false
    /// The permission screen is up, for this hub (the first one that sends pushes).
    var prompt: HubOrigin?
    /// The hubs this iPhone was removed from on the settings page: not registered again until the person turns it on.
    private(set) var offHubs: Set<String>

    @ObservationIgnored let registrar: PushRegistrar
    @ObservationIgnored let coordinator: CallCoordinator
    /// Confirmations: the sheet, the pending banner, the device keys and the trusted receivers.
    let confirms: ConfirmCenter
    @ObservationIgnored let parts: PushParts
    /// The paired watch's pushes, registered by this iPhone (nil without a watch line).
    @ObservationIgnored private(set) var watch: WatchBridge?
    /// The app's model: the watch line starts once it is there (the bridge reads the saved hubs).
    @ObservationIgnored weak var model: AppModel? {
        didSet { if oldValue == nil, model != nil { watch?.start() } }
    }

    init(parts: PushParts) {
        self.parts = parts
        decision = Decision(rawValue: parts.defaults.string(forKey: Self.decisionKey) ?? "")
        offHubs = Set(parts.defaults.stringArray(forKey: Self.offKey) ?? [])
        let system = parts.system
        let keyring = parts.keyring
        registrar = PushRegistrar(store: parts.store, publicAPI: parts.publicAPI, environment: parts.environment,
                                  tokens: { [weak system] in (system?.voipToken, system?.alertToken) },
                                  retryDelays: parts.retryDelays, defaults: parts.defaults,
                                  keys: { keyring.record(for: $0)?.wire })
        confirms = ConfirmCenter(parts: parts)
        let store = parts.store
        coordinator = CallCoordinator(system: system,
                                      open: { try PushOpener(store: store, bundle: PushConfig.appBundle).open($0) },
                                      api: parts.publicAPI, speaker: parts.speaker, words: .app(),
                                      timing: parts.callTiming, seen: parts.seenCalls)
        system.coordinator = coordinator
        system.onTokens = { [weak self] in self?.registrar.tokensChanged() }
        if let channel = parts.watchChannel {
            let watch = WatchBridge(channel: channel, store: parts.store, registrar: registrar,
                                    defaults: parts.defaults, hubs: { [weak self] in self?.model?.hubs ?? [] })
            registrar.onChange = { [weak watch] in watch?.entryChanged($0) }
            self.watch = watch
        }
        if decision == .allowed { system.start() }
    }

    // MARK: The decision

    /// A hub's tabs show (first connection, launch, signing in again): the permission screen once, else this iPhone is
    /// registered there when the person allowed it.
    func hubReady(_ hub: ActiveHub) {
        guard hub.document?.push == true, hub.state == .ready, let target = target(hub) else { return }
        switch decision {
        case nil: if prompt == nil { prompt = hub.origin }
        case .allowed?: if !isOff(hub.origin) { registrar.register(target) }
        case .notNow?: break
        }
        watch?.sync()
    }

    /// This iPhone was removed from the hub on the settings page.
    func isOff(_ origin: HubOrigin) -> Bool { offHubs.contains(origin.string) }

    /// After this iPhone's device was removed on the settings page: its entry is forgotten, and the app does not
    /// register it there again on its own.
    func turnOff(_ origin: HubOrigin) async {
        setOff(origin, true)
        for entry in ((try? parts.store.allEntries()) ?? []) where entry.origin == origin && entry.platform == .ios {
            parts.keyring.forget(deviceID: entry.deviceID)
        }
        await registrar.unregister(origin: origin, api: nil)
        watch?.sync()
    }

    /// After the watch's device was removed on the settings page: its entry is forgotten, and the watch is not
    /// registered there again until the person turns it on.
    func turnOffWatch(_ origin: HubOrigin) {
        watch?.turnOff(origin)
    }

    /// «Получать звонки на Apple Watch»: the watch makes a new entry, which this iPhone registers.
    func turnOnWatch(_ origin: HubOrigin) async {
        watch?.turnOn(origin)
        await registrar.idle()
    }

    /// «Получать на этом iPhone»: after «Не сейчас» the whole «Разрешить»; else this hub only, registered now.
    func turnOn(_ hub: ActiveHub) async {
        setOff(hub.origin, false)
        if decision == .allowed {
            hubReady(hub)
        } else {
            await allow()
        }
        await registrar.idle()
    }

    private func setOff(_ origin: HubOrigin, _ off: Bool) {
        if off { offHubs.insert(origin.string) } else { offHubs.remove(origin.string) }
        parts.defaults.set(offHubs.sorted(), forKey: Self.offKey)
    }

    /// «Разрешить» (the screen, or the settings page's row): the system prompt, then the registration everywhere.
    /// Calls ring whatever the system answers (CallKit does not ask), so the registration goes on either way.
    func allow() async {
        prompt = nil
        decide(.allowed)
        _ = await parts.system.requestPermission()
        await refreshPermission()
        parts.system.start()
        await registerEverywhere(includingActive: true)
    }

    /// «Не сейчас»: nothing is registered, and the app never asks again on its own.
    func notNow() {
        prompt = nil
        decide(.notNow)
    }

    private func decide(_ decision: Decision) {
        self.decision = decision
        parts.defaults.set(decision.rawValue, forKey: Self.decisionKey)
    }

    func refreshPermission() async {
        permission = await parts.system.permission()
        knowsPermission = true
    }

    // MARK: Registration

    /// Every saved hub with a session whose discovery says `push`: the active one through its client, the others
    /// through a client of their own (no prompt: a hub whose session ended is registered when it is signed in again).
    func registerEverywhere(includingActive: Bool) async {
        guard decision == .allowed, let model else { return }
        if includingActive, let active = model.active { hubReady(active) }
        for saved in model.hubs where saved.origin != model.active?.origin && !isOff(saved.origin) {
            guard await model.hasSession(saved),
                  case .ok(let document)? = try? await model.discover(saved.origin), document.push
            else { continue }
            let api = model.env.connector.client(for: document, origin: saved.origin, personID: saved.personID)
            registrar.register(.init(origin: saved.origin, personID: saved.personID, api: api,
                                     watchAlerts: document.watchAlerts, confirm: document.confirm))
        }
        watch?.sync()
    }

    /// Signing out of a hub, or removing it: its devices (the watch's too) are deleted there, and forgotten here; the
    /// watch is told to forget its entry.
    func forget(_ origin: HubOrigin, api: (any HubAPI)?) async {
        // The device keys and trusted receivers of the hub go with its devices.
        for entry in ((try? parts.store.allEntries()) ?? []) where entry.origin == origin {
            parts.keyring.forget(deviceID: entry.deviceID)
        }
        parts.pins.deleteAll(origin: origin)
        parts.formSeals.deleteAll(origin: origin)
        parts.formPins.deleteAll(origin: origin)
        parts.formMasks.deleteAll(origin: origin)
        confirms.kept.deleteAll(origin: origin)
        await registrar.unregister(origin: origin, api: api)
        watch?.sync()
    }

    /// The device entry of this iPhone on a hub, if the app made one.
    func entry(for hub: ActiveHub) -> PushDeviceEntry? {
        guard let me = hub.me else { return nil }
        return (try? parts.store.entry(origin: hub.origin, personID: me.person.id, platform: .ios)) ?? nil
    }

    func target(_ hub: ActiveHub) -> PushRegistrar.Target? {
        guard let api = hub.api, let me = hub.me else { return nil }
        return .init(origin: hub.origin, personID: me.person.id, api: api, watchAlerts: hub.document?.watchAlerts == true,
                     confirm: hub.document?.confirm == true)
    }

    // MARK: Taps

    /// A notification's link waiting for the person's yes: its host is shown first, as a tab's links are.
    struct PendingLink: Identifiable, Equatable {
        let id = UUID()
        /// The host in ASCII (`LinkHost`).
        let host: String
        let url: URL
    }

    /// A link of a tapped alert that goes outside its hub: the question is up (`RootView`).
    var linking: PendingLink?

    /// A tap on an alert. Its sealed payload (`r`, `s`) is opened again with the device entry, and only what it says
    /// is used: no other key of `userInfo` is trusted, so a push that does not open, a test alert, or one already acted
    /// on (`PushSeen`, the list `taps`) just opens the app. Then its link opens (at once under the module's own public
    /// path on its hub, else after the person saw the host); else the module's service on its hub (switching hubs when it is another saved one).
    func openNotification(_ userInfo: [AnyHashable: Any]) async {
        guard let opened = try? PushOpener(store: parts.store, bundle: PushConfig.appBundle).open(userInfo),
              opened.payload.kind != .test
        else { return }
        let now = parts.now()
        guard parts.seenTaps.markFirst(opened.seenKey, until: now.addingTimeInterval(PushSeen.alertWindow), now: now)
        else { return }
        // A confirmation opens its sheet, on whichever hub it came from: its public routes need no session.
        if let confirm = opened.confirm {
            await confirms.open(confirm)
            return
        }
        // A live session of the module («Браузер ждёт вас»): its viewer, on its hub (docs/PUSH.md: `live`, else
        // `url`, else the module's tab). On a hub without the viewer the module's tab opens.
        if let live = opened.payload.live, let module = opened.payload.module, opened.payload.kind == .alert,
           let model, let saved = model.hubs.first(where: { $0.origin == opened.origin }) {
            if model.active?.origin != opened.origin { await model.activate(saved) }
            await model.openLive(module: module, session: live, moduleName: opened.payload.moduleName)
            return
        }
        if let url = opened.payload.url.flatMap(URL.init(string:)), url.scheme?.lowercased() == "https",
           let host = LinkHost.ascii(url) {
            // Only the module's own public sub-path on its hub opens at once (R9); any other link, the hub's own
            // other paths included, shows its host first.
            if let module = opened.payload.module, TabLinks.opensAtOnce(url, origin: opened.origin, module: module) {
                parts.openURL(url)
            } else {
                linking = PendingLink(host: host, url: url)
            }
            return
        }
        guard let module = opened.payload.module, let model,
              let saved = model.hubs.first(where: { $0.origin == opened.origin })
        else { return }
        if model.active?.origin != opened.origin { await model.activate(saved) }
        model.openModule(module)
    }

    /// A notification arrived while the app is in front: true when it shows no banner, because it is a confirmation
    /// already on screen (a form's sheet or the confirmation sheet), or one a form's sheet waits for and opens itself
    /// (`ConfirmCenter.arrivedInFront`). Only its sealed payload is trusted, as for a tap.
    func hidesBanner(_ userInfo: [AnyHashable: Any]) -> Bool {
        guard let opened = try? PushOpener(store: parts.store, bundle: PushConfig.appBundle).open(userInfo),
              let ref = opened.confirm
        else { return false }
        return confirms.arrivedInFront(ref)
    }

    /// «Открыть» of the question: the link opens.
    func open(_ link: PendingLink) {
        if linking == link { linking = nil }
        parts.openURL(link.url)
    }
}
