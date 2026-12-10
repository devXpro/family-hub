import UserNotifications
import WatchKit

/// The watch app's delegate, for what SwiftUI has no hook for (as the iPhone's `AppDelegate`): the watch's own alert
/// token, and the notification centre's delegate set before launch ends.
final class WatchAppDelegate: NSObject, WKApplicationDelegate {
    /// The latest alert token, for a listener that comes after it.
    @MainActor private(set) static var alertToken: Data?
    /// Who takes the token (`CallKitSystem`): told the latest one at once.
    @MainActor static var onAlertToken: ((Data) -> Void)? {
        didSet { if let alertToken { onAlertToken?(alertToken) } }
    }

    func applicationDidFinishLaunching() {
        UNUserNotificationCenter.current().delegate = WatchNotificationRouter.shared
    }

    func didRegisterForRemoteNotifications(withDeviceToken deviceToken: Data) {
        Self.alertToken = deviceToken
        Self.onAlertToken?(deviceToken)
    }

    func didFailToRegisterForRemoteNotificationsWithError(_ error: any Error) {}
}

/// The notification centre's delegate on the watch: an alert shows while the app is open (without this delegate
/// watchOS silences it; a quiet duplicate only in the list), and a tap just opens the app (no links on the watch).
final class WatchNotificationRouter: NSObject, UNUserNotificationCenterDelegate, Sendable {
    static let shared = WatchNotificationRouter()

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler(ForegroundPresentation.options(for: notification.request.content))
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler completionHandler: @escaping () -> Void) {
        completionHandler()
    }
}
