import OSLog
import UIKit
import UserNotifications

/// The app delegate, for what SwiftUI has no hook for (ported from VoxBridge's `PhoneAppDelegate`): the alert token,
/// and the notification centre's delegate set before launch ends, so that the tap that launched the app is handed over.
final class AppDelegate: NSObject, UIApplicationDelegate {
    /// The latest alert token, for a listener that comes after it.
    @MainActor private(set) static var alertToken: Data?
    /// Who takes the token (`CallKitSystem`): told the latest one at once.
    @MainActor static var onAlertToken: ((Data) -> Void)? {
        didSet { if let alertToken { onAlertToken?(alertToken) } }
    }

    func application(_ application: UIApplication,
                      didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = NotificationRouter.shared
        return true
    }

    /// Portrait, and landscape too while the screen viewer is up (`OrientationLock`).
    @MainActor
    func application(_ application: UIApplication,
                     supportedInterfaceOrientationsFor window: UIWindow?) -> UIInterfaceOrientationMask {
        OrientationLock.mask
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Self.alertToken = deviceToken
        Self.onAlertToken?(deviceToken)
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: any Error) {}
}

/// The notification centre's delegate: alerts show while the app is in front (a quiet duplicate only in the list),
/// and a tap goes to whoever handles it (`PushCenter.openNotification`), kept until there is one when the tap
/// launched the app.
final class NotificationRouter: NSObject, UNUserNotificationCenterDelegate, Sendable {
    static let shared = NotificationRouter()

    /// The tap's handler; a tap that came before it is handed over when it is set.
    @MainActor static var onTap: (@MainActor (_ userInfo: [AnyHashable: Any]) -> Void)? {
        didSet {
            guard let onTap, let pending = pendingTap else { return }
            pendingTap = nil
            onTap(pending.userInfo)
        }
    }

    @MainActor private static var pendingTap: UserInfoBox?

    /// Whether a notification shown in front gets no banner at all (`PushCenter.hidesBanner`: its confirmation is on
    /// screen already).
    @MainActor static var hidesBanner: (@MainActor (_ userInfo: [AnyHashable: Any]) -> Bool)?

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        #if DEBUG
        // What the notification extension made of it, for `-fakePush demo` (`log show`); never in a release build.
        let content = notification.request.content
        Logger(subsystem: PushConfig.appBundle, category: "notifications")
            .notice("presented: \(content.title, privacy: .public) | \(content.subtitle, privacy: .public) | \(content.body, privacy: .public) | thread \(content.threadIdentifier, privacy: .public)")
        #endif
        let options = ForegroundPresentation.options(for: notification.request.content)
        let box = UserInfoBox(userInfo: notification.request.content.userInfo)
        nonisolated(unsafe) let done = completionHandler // called once, on the main actor
        Task { @MainActor in
            done(Self.hidesBanner?(box.userInfo) == true ? [] : options)
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler completionHandler: @escaping () -> Void) {
        let box = UserInfoBox(userInfo: response.notification.request.content.userInfo)
        let isTap = response.actionIdentifier == UNNotificationDefaultActionIdentifier
        nonisolated(unsafe) let done = completionHandler // called once, on the main actor
        Task { @MainActor in
            if isTap {
                if let onTap = Self.onTap { onTap(box.userInfo) } else { Self.pendingTap = box }
            }
            done()
        }
    }
}

/// A notification's `userInfo`, handed to the main actor (property-list values only).
struct UserInfoBox: @unchecked Sendable {
    let userInfo: [AnyHashable: Any]
}
