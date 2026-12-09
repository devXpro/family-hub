import Foundation
import HubKit
import Observation
import WatchKit

/// The watch app: the hub's calls on the wrist, on its own PushKit token, also on LTE or Wi-Fi with no iPhone near
/// (ios/README.md, "The watch"). The calls are the iPhone's (`CallCoordinator`, `CallKitSystem`) with the watch's
/// timing; the registration goes through the iPhone (`WatchRegistration`); the screen shows each hub's state and the
/// last call.
@Observable
@MainActor
final class WatchAppModel {
    let registration: WatchRegistration
    /// The last call that rang here.
    private(set) var lastCall: WatchCalls.LastCall?

    @ObservationIgnored private let coordinator: CallCoordinator
    @ObservationIgnored private let defaults: UserDefaults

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
                                             defaults: .standard)
        let model = WatchAppModel(coordinator: coordinator, registration: registration, defaults: .standard)
        system.coordinator = coordinator
        system.onTokens = { [weak registration] in registration?.tokensChanged() }
        system.start() // calls need no permission: the registry at once
        registration.start()
        return model
    }

    init(coordinator: CallCoordinator, registration: WatchRegistration, defaults: UserDefaults) {
        self.coordinator = coordinator
        self.registration = registration
        self.defaults = defaults
        lastCall = WatchCalls.lastCall(in: defaults)
        coordinator.onOutcome = { [weak self] caller, at, outcome in
            guard let self else { return }
            let call = WatchCalls.LastCall(caller: caller, at: at, outcome: outcome)
            WatchCalls.save(call, in: self.defaults)
            lastCall = call
        }
    }
}

extension CallWords {
    /// The watch's words on the call screen.
    static func watch() -> CallWords {
        CallWords(testHandle: String(localized: WatchWords.testCall),
                  testSpeech: String(localized: WatchWords.testCallSpeech))
    }
}
