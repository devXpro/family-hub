import HubKit
import UserNotifications

/// The Notification Service Extension (docs/PUSH.md, "Alert push"): an alert arrives with the app's fallback words
/// (`PUSH_TITLE`, `PUSH_BODY`) and the sealed payload (`r`, `s`). The extension opens it with the device entry of `r`
/// from the Keychain group it shares with the app, and shows the real title and text. When it cannot (no entry, another
/// key, a damaged payload, the Keychain locked since boot), the fallback words stay.
final class NotificationService: UNNotificationServiceExtension {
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
        let opener = PushOpener(store: PushConfig.keyStore(), bundle: PushConfig.appBundle)
        if let opened = try? opener.open(request.content.userInfo) {
            AlertContent(opened, words: .fromApp()).apply(to: content)
        }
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
