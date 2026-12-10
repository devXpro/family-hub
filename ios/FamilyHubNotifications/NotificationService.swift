import HubKit
import UserNotifications

/// The Notification Service Extension (docs/PUSH.md, "Alert push"): an alert arrives with the app's fallback words
/// (`PUSH_TITLE`, `PUSH_BODY`) and the sealed payload (`r`, `s`). The extension opens it with the device entry of `r`
/// from the Keychain group it shares with the app, and shows the real title and text; a notification it showed already
/// (the same hub and id) goes to the list quietly. When it cannot open it (no entry, another key, a damaged payload, the
/// Keychain locked since boot), the fallback words stay.
///
/// The same code is the watch's extension (`FamilyHubWatchNotifications`): there the pushes are sealed for the watch
/// app's bundle, the entries are the watch's own (its Keychain), and the test alert's words are the watch app's.
final class NotificationService: UNNotificationServiceExtension {
    #if os(watchOS)
    private static let bundle = PushConfig.watchBundle
    private static func words() -> AlertWords { .fromWatch() }
    #else
    private static let bundle = PushConfig.appBundle
    private static func words() -> AlertWords { .fromApp() }
    #endif

    private var contentHandler: ((UNNotificationContent) -> Void)?
    private var original: UNNotificationContent?

    override func didReceive(_ request: UNNotificationRequest,
                             withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {
        self.contentHandler = contentHandler
        original = request.content
        guard let content = request.content.mutableCopy() as? UNMutableNotificationContent else {
            finish(request.content)
            return
        }
        AlertContent.prepare(content, opener: PushOpener(store: PushConfig.keyStore(), bundle: Self.bundle),
                             seen: PushConfig.seenStore(.alerts), words: Self.words())
        finish(content)
    }

    /// The system's time is up: the alert goes with the fallback words.
    override func serviceExtensionTimeWillExpire() {
        if let original { finish(original) }
    }

    private func finish(_ content: UNNotificationContent) {
        contentHandler?(content)
        contentHandler = nil
    }
}
