import Foundation
import HubKit
import Observation
import UserNotifications
import WatchKit

/// The watch app: the hub's calls on the wrist, on its own PushKit token, and the hub's alerts on its own alert token,
/// also on LTE or Wi-Fi with no iPhone near (ios/README.md, "The watch"). The calls are the iPhone's (`CallCoordinator`,
/// `CallKitSystem`) with the watch's timing; the alerts are opened by the watch's own Notification Service Extension;
/// the registration goes through the iPhone (`WatchRegistration`); the screen shows each hub's state, whether
/// notifications are allowed here, and the last call.
@Observable
@MainActor
final class WatchAppModel {
    let registration: WatchRegistration
    /// The last call that rang here.
    private(set) var lastCall: WatchCalls.LastCall?
    /// A hub sends its alerts to this watch, and the system does not let them show here.
    private(set) var notificationsOff = false

    /// The hubs the screen shows: the registration's (the demo family's in `-watchDemo` screenshots).
    var hubs: [WatchRegistration.HubStatus] {
        #if DEBUG
        if WatchDemo.on { return WatchDemo.hubs }
        #endif
        return registration.hubs
    }

    @ObservationIgnored private let coordinator: CallCoordinator
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var checking = false

    /// The real thing: CallKit and PushKit first (a VoIP push may have launched the app), the entries in the watch's
    /// Keychain, the hubs' public API over the watch's own network, the iPhone over WatchConnectivity.
    static func live() -> WatchAppModel {
        let system = CallKitSystem.shared
        let store = PushConfig.keyStore()
        let identity = ClientIdentity(version: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString")
                                          as? String ?? "0",
                                      model: "Apple Watch", systemVersion: WKInterfaceDevice.current().systemVersion)
        let publicAPI = PublicNotifyClient(identity: identity)
        let coordinator = CallCoordinator(
            system: system, open: { try PushOpener(store: store, bundle: PushConfig.watchBundle).open($0) },
            api: publicAPI, speaker: SystemSpeaker(), words: .watch(), timing: WatchCalls.timing,
            seen: PushConfig.seenStore(.calls))
        let registration = WatchRegistration(store: store, publicAPI: publicAPI, channel: WatchSessionChannel.shared,
                                             environment: .current, token: { [weak system] in system?.voipToken },
                                             alertToken: { [weak system] in system?.alertToken },
                                             defaults: .standard)
        let model = WatchAppModel(coordinator: coordinator, registration: registration, defaults: .standard)
        system.coordinator = coordinator
        system.onTokens = { [weak registration] in registration?.tokensChanged() }
        system.start() // calls need no permission: the registry and the alert token at once
        registration.start()
        return model
    }

    init(coordinator: CallCoordinator, registration: WatchRegistration, defaults: UserDefaults) {
        self.coordinator = coordinator
        self.registration = registration
        self.defaults = defaults
        lastCall = WatchCalls.lastCall(in: defaults)
        notificationsOff = WatchCalls.alertsOff(in: defaults)
        #if DEBUG
        if WatchDemo.on { lastCall = WatchDemo.lastCall() }
        #endif
        coordinator.onOutcome = { [weak self] caller, at, outcome in
            guard let self else { return }
            let call = WatchCalls.LastCall(caller: caller, at: at, outcome: outcome)
            WatchCalls.save(call, in: self.defaults)
            lastCall = call
        }
    }

    /// The app is on screen, or a hub began or stopped sending alerts to this watch. The system's prompt the first
    /// time a hub sends alerts here (the person opened the app: the moment the question makes sense; the iPhone's
    /// answer does not cover the watch app, which asks for itself); then whether they show.
    func checkNotifications() async {
        guard !checking else { return } // one prompt at a time: on screen and a new hub may come together
        checking = true
        defer { checking = false }
        let center = UNUserNotificationCenter.current()
        var status = await center.notificationSettings().authorizationStatus
        if status == .notDetermined, registration.alertsWanted {
            _ = try? await center.requestAuthorization(options: [.alert, .sound])
            status = await center.notificationSettings().authorizationStatus
        }
        let off = registration.alertsWanted && status == .denied
        guard off != notificationsOff else { return }
        notificationsOff = off
        WatchCalls.save(alertsOff: off, in: defaults)
    }
}

extension CallWords {
    /// The watch's words on the call screen.
    static func watch() -> CallWords {
        CallWords(testHandle: String(localized: WatchWords.testCall),
                  testSpeech: String(localized: WatchWords.testCallSpeech))
    }
}
