import UserNotifications

/// How a notification shows while the app is open (the iPhone's `NotificationRouter` and the watch's
/// `WatchNotificationRouter`): one the extension made quiet (`AlertContent.quiet`: passive, already shown) only goes to
/// the list, with no banner and no sound; any other shows in full.
enum ForegroundPresentation {
    static func options(for content: UNNotificationContent) -> UNNotificationPresentationOptions {
        content.interruptionLevel == .passive ? [.list] : [.banner, .list, .sound]
    }
}
