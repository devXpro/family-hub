import AVFAudio
import CallKit
import Foundation
import PushKit
#if os(iOS)
import UIKit
import UserNotifications
#elseif os(watchOS)
import WatchKit
#endif

extension CallEnd {
    /// What the system's call screen is told.
    fileprivate var reason: CXCallEndedReason {
        switch self {
        case .failed: .failed
        case .remoteEnded: .remoteEnded
        case .answeredElsewhere: .answeredElsewhere
        case .declinedElsewhere: .declinedElsewhere
        }
    }
}

/// The system's side of pushes and calls (ported from VoxBridge's `CallKitSystem`), on the iPhone and on the watch:
/// CallKit's provider, PushKit's registry and the alert token; on the iPhone also the notification permission.
///
/// The one object that holds the `CXProvider` and the `PKPushRegistry`, made first thing in the app's `init`: a VoIP
/// push launches the app in the background, and the system wants the call reported inside the callback that brings
/// it, or it ends the app and, after repeated failures, stops sending it pushes. The provider comes first, then the
/// registry (`start`: on the iPhone once the person allowed pushes, on the watch at once), both on the main queue, and
/// the registry is held for the life of the process. One call at a time, voice only, a generic handle, nothing in
/// Recents, no holding or grouping.
///
/// It decides nothing: what a push and the screen's buttons mean is `CallCoordinator`'s.
@MainActor
final class CallKitSystem: NSObject, CallSystem {
    /// The app's one instance (made in the app's `init`).
    static let shared = CallKitSystem()

    weak var coordinator: CallCoordinator?
    var onTokens: (@MainActor () -> Void)?

    private(set) var voipToken: Data? {
        didSet { if voipToken != oldValue { onTokens?() } }
    }

    /// The alert token (`registerForRemoteNotifications`): the iPhone's from `AppDelegate`, the watch's from
    /// `WatchAppDelegate`.
    private(set) var alertToken: Data? {
        didSet { if alertToken != oldValue { onTokens?() } }
    }

    private let provider: CXProvider
    private var registry: PKPushRegistry?

    private override init() {
        // The app's name is the system's: `CXProviderConfiguration(localizedName:)` is gone on the watch.
        let configuration = CXProviderConfiguration()
        configuration.supportedHandleTypes = [.generic]
        configuration.maximumCallGroups = 1
        configuration.maximumCallsPerCallGroup = 1
        configuration.supportsVideo = false
        configuration.includesCallsInRecents = false // a module's text would land in the Phone app's Recents
        provider = CXProvider(configuration: configuration)
        super.init()
        provider.setDelegate(self, queue: .main)
        #if os(iOS)
        AppDelegate.onAlertToken = { [weak self] token in self?.alertToken = token }
        #elseif os(watchOS)
        WatchAppDelegate.onAlertToken = { [weak self] token in self?.alertToken = token }
        #endif
    }

    /// Makes the PushKit registry (once), and asks for the alert token.
    func start() {
        if registry == nil {
            let registry = PKPushRegistry(queue: .main)
            registry.delegate = self // before the push types, as PushKit asks
            registry.desiredPushTypes = [.voIP]
            self.registry = registry
            voipToken = registry.pushToken(for: .voIP)
        }
        // The token comes whether or not alerts are allowed; what they show depends on the permission. Asked on the
        // next turn: `start` may run in the app's `init`, before the application finished launching.
        #if os(iOS)
        Task { @MainActor in UIApplication.shared.registerForRemoteNotifications() }
        #elseif os(watchOS)
        Task { @MainActor in WKApplication.shared().registerForRemoteNotifications() }
        #endif
    }
}

#if os(iOS)
extension CallKitSystem: PushSystem {
    func permission() async -> PushPermission {
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        return PushPermission(settings.authorizationStatus)
    }

    func requestPermission() async -> Bool {
        (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
    }
}

extension PushPermission {
    init(_ status: UNAuthorizationStatus) {
        switch status {
        case .notDetermined: self = .notDetermined
        case .denied: self = .denied
        default: self = .allowed // authorized, provisional, ephemeral
        }
    }
}
#endif

// MARK: CallSystem

extension CallKitSystem {
    func reportIncoming(_ call: UUID, caller: String, handle: String,
                        completion: @escaping @MainActor ((any Error)?) -> Void) {
        let update = CXCallUpdate()
        update.remoteHandle = CXHandle(type: .generic, value: handle)
        update.localizedCallerName = caller
        update.hasVideo = false
        update.supportsHolding = false
        update.supportsGrouping = false
        update.supportsUngrouping = false
        update.supportsDTMF = false
        provider.reportNewIncomingCall(with: call, update: update) { error in
            Task { @MainActor in completion(error) }
        }
    }

    func reportEnded(_ call: UUID, reason: CallEnd) {
        provider.reportCall(with: call, endedAt: nil, reason: reason.reason)
    }
}

extension CallKitSystem: @preconcurrency CXProviderDelegate {
    func providerDidReset(_ provider: CXProvider) {
        coordinator?.reset()
    }

    func provider(_ provider: CXProvider, perform action: CXAnswerCallAction) {
        if coordinator?.answer(action.callUUID) == true {
            action.fulfill()
        } else {
            action.fail()
        }
    }

    func provider(_ provider: CXProvider, perform action: CXEndCallAction) {
        let call = action.callUUID
        Task {
            await coordinator?.end(call)
            action.fulfill()
        }
    }

    func provider(_ provider: CXProvider, perform action: CXSetMutedCallAction) {
        action.fulfill() // nothing listens: the call only speaks
    }

    func provider(_ provider: CXProvider, didActivate audioSession: AVAudioSession) {
        coordinator?.audioActivated()
    }

    func provider(_ provider: CXProvider, didDeactivate audioSession: AVAudioSession) {}
}

extension CallKitSystem: @preconcurrency PKPushRegistryDelegate {
    func pushRegistry(_ registry: PKPushRegistry, didUpdate pushCredentials: PKPushCredentials, for type: PKPushType) {
        voipToken = pushCredentials.token
    }

    func pushRegistry(_ registry: PKPushRegistry, didInvalidatePushTokenFor type: PKPushType) {
        voipToken = nil
    }

    /// Before iOS and watchOS 26.4: every push must be reported.
    func pushRegistry(_ registry: PKPushRegistry, didReceiveIncomingPushWith payload: PKPushPayload,
                      for type: PKPushType, completion: @escaping () -> Void) {
        received(payload, mustReport: true, completion: completion)
    }

    /// From iOS and watchOS 26.4: the system says whether the push must be reported (not when the app is in front, a
    /// call is up, or the push is long late). It prefers this method when it is there.
    @available(iOS 26.4, watchOS 26.4, *)
    func pushRegistry(_ registry: PKPushRegistry, didReceiveIncomingVoIPPushWith payload: PKPushPayload,
                      metadata: PKVoIPPushMetadata, withCompletionHandler completion: @escaping () -> Void) {
        received(payload, mustReport: metadata.mustReport, completion: completion)
    }

    private func received(_ payload: PKPushPayload, mustReport: Bool, completion: @escaping () -> Void) {
        let box = PushCompletion(finish: completion)
        let done: @MainActor () -> Void = { box.finish() }
        guard let coordinator else {
            // Not possible in the app (the coordinator exists before the main queue runs a callback), and fatal if it
            // were: the call is reported all the same, named generically, and ended.
            let uuid = UUID()
            reportIncoming(uuid, caller: "Family Hub", handle: "Family Hub") { [self] _ in
                reportEnded(uuid, reason: .failed)
                done()
            }
            return
        }
        coordinator.pushReceived(payload.dictionaryPayload, mustReport: mustReport, completion: done)
    }
}

/// PushKit's completion block, which the system hands over to be called on the main queue, where this app calls it.
private struct PushCompletion: @unchecked Sendable {
    let finish: () -> Void
}
