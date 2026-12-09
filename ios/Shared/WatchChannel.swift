import Foundation
import WatchConnectivity

/// The line between the iPhone app and its watch app, as the watch's pushes need it (HubKit's `WatchLink`): each side
/// sends its whole state as an application context, the system delivers the latest one when it can (also to an app
/// that is not running, and after a relaunch), and the latest one wins. `WatchSessionChannel` on both devices; a
/// loopback pair in tests.
@MainActor
protocol WatchChannel: AnyObject {
    /// The other app is there to be told: on the iPhone a paired watch with the watch app installed, on the watch the
    /// iPhone app.
    var counterpartInstalled: Bool { get }
    /// The other side's latest context, as received (empty before any).
    var receivedContext: [String: Any] { get }
    /// Told every context the other side sends.
    var onContext: (@MainActor ([String: Any]) -> Void)? { get set }
    /// Told when `counterpartInstalled` may have changed (activation, pairing, the other app installed or removed).
    var onState: (@MainActor () -> Void)? { get set }
    /// Starts the line; `onState` follows.
    func activate()
    /// Sends this side's whole state. Kept and sent once the line is up when it is not yet.
    func send(_ context: [String: Any])
}

/// WatchConnectivity's default session, on the iPhone and on the watch.
@MainActor
final class WatchSessionChannel: NSObject, WatchChannel {
    static let shared = WatchSessionChannel()

    var onContext: (@MainActor ([String: Any]) -> Void)?
    var onState: (@MainActor () -> Void)?

    private let session: WCSession? = WCSession.isSupported() ? .default : nil
    /// A context that waits for the session to activate.
    private var pending: [String: Any]?

    private override init() {
        super.init()
    }

    var counterpartInstalled: Bool {
        guard let session, session.activationState == .activated else { return false }
        #if os(iOS)
        return session.isPaired && session.isWatchAppInstalled
        #else
        return session.isCompanionAppInstalled
        #endif
    }

    var receivedContext: [String: Any] {
        session?.receivedApplicationContext ?? [:]
    }

    func activate() {
        guard let session, session.delegate == nil else { return }
        session.delegate = self
        session.activate()
    }

    func send(_ context: [String: Any]) {
        guard let session, session.activationState == .activated else {
            pending = context
            return
        }
        pending = nil
        guard counterpartInstalled else { return }
        try? session.updateApplicationContext(context)
    }

    private func activated() {
        if let pending { send(pending) }
        onState?()
        // A context that came while the app was not running is in `receivedApplicationContext`.
        if let session, !session.receivedApplicationContext.isEmpty { onContext?(session.receivedApplicationContext) }
    }
}

extension WatchSessionChannel: WCSessionDelegate {
    nonisolated func session(_ session: WCSession, activationDidCompleteWith activationState: WCSessionActivationState,
                             error: (any Error)?) {
        Task { @MainActor in self.activated() }
    }

    nonisolated func session(_ session: WCSession, didReceiveApplicationContext applicationContext: [String: Any]) {
        // Property-list values only: handed over as their data.
        guard let data = try? PropertyListSerialization.data(fromPropertyList: applicationContext, format: .binary,
                                                             options: 0)
        else { return }
        Task { @MainActor in
            guard let context = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any]
            else { return }
            self.onContext?(context)
        }
    }

    #if os(iOS)
    nonisolated func sessionDidBecomeInactive(_ session: WCSession) {}

    /// The person switched to another watch: the session starts again for it.
    nonisolated func sessionDidDeactivate(_ session: WCSession) {
        session.activate()
    }

    nonisolated func sessionWatchStateDidChange(_ session: WCSession) {
        Task { @MainActor in self.onState?() }
    }
    #else
    nonisolated func sessionCompanionAppInstalledDidChange(_ session: WCSession) {
        Task { @MainActor in self.onState?() }
    }
    #endif
}
