import Foundation
import HubKit
import UserNotifications

// Compiled into the app and into the Notification Service Extensions of the iPhone and of the watch (project.yml): the
// extensions show what this maps, the app's tests check the mapping. Foundation and UserNotifications only: an
// extension has a few MB.

/// What an alert shows once its sealed payload is open (docs/PUSH.md, "Alert push"): the title, the sender, the text,
/// the thread (the module) and the interruption level.
///
/// The sender is always the hub's word, never the module's: the subtitle is the module's name as the hub knows it
/// (`module_name`, else its id), so that one module cannot pass for another. A module's own `subtitle` is the first line
/// of the text. Nothing is written into `userInfo`: a tap opens the sealed payload again and trusts nothing else.
struct AlertContent: Equatable {
    var title: String
    var subtitle: String
    var body: String
    /// The module: its alerts group together.
    var thread: String
    /// An urgent item breaks through Focus.
    var timeSensitive: Bool

    /// The content of an opened push. A test alert (`kind` `test`) shows the app's own words.
    init(_ opened: OpenedPush, words: AlertWords) {
        let p = opened.payload
        timeSensitive = p.urgent
        if p.kind == .test {
            title = words.testTitle
            subtitle = ""
            body = words.testBody
            thread = ""
            return
        }
        let sender = p.moduleName ?? p.module
        if p.kind == .confirm {
            // A confirmation (docs/PUSH.md, "Confirmations"): its title, the hub's name of the module and its id as
            // the sender, and the app's own words with the code; time-sensitive only when the hub marked it urgent
            // (the first few of an hour). Its lines and bundle are never in the push.
            let label = p.module.map { ConfirmRequest.moduleLabel(p.moduleName, module: $0) } ?? sender
            title = p.title ?? label ?? words.appName
            subtitle = p.title == nil ? "" : label ?? words.appName
            body = words.confirmBody(p.code ?? "")
            thread = p.module ?? ""
            return
        }
        body = [p.subtitle, p.body].compactMap { $0 }.joined(separator: "\n")
        thread = p.module ?? ""
        if let title = p.title {
            self.title = title
            subtitle = sender ?? words.appName
        } else {
            // No title: the sender is the title, and nothing more is needed under it.
            title = sender ?? words.appName
            subtitle = ""
        }
    }

    /// Writes the content into the notification the system shows; `userInfo` stays as it came (`aps`, `r`, `s`).
    func apply(to content: UNMutableNotificationContent) {
        content.title = title
        content.subtitle = subtitle
        content.body = body
        content.threadIdentifier = thread
        content.interruptionLevel = timeSensitive ? .timeSensitive : .active
    }

    /// What the extension does with an alert: opens `r`/`s` from its `userInfo` and writes the opened words in, quietly
    /// when the same notification was shown already (`seen`, the list `alerts`). One that does not open keeps the
    /// fallback words it came with.
    ///
    /// An alert the hub sent quiet (its `aps` has no sound and asks for `passive`, such as the tunnel's «restored», which
    /// replaces the «down» of the same drop through their shared collapse id) stays passive: the words change, the level
    /// does not (UI0 §2.4).
    static func prepare(_ content: UNMutableNotificationContent, opener: PushOpener, seen: any PushSeenStore,
                        words: AlertWords, now: Date = Date()) {
        guard let opened = try? opener.open(content.userInfo) else { return }
        let sentQuiet = content.interruptionLevel == .passive
        AlertContent(opened, words: words).apply(to: content)
        let first = seen.markFirst(opened.seenKey, until: now.addingTimeInterval(PushSeen.alertWindow), now: now)
        if sentQuiet || !first {
            quiet(content)
        }
    }

    /// A notification already shown (the same hub and id within `PushSeen.alertWindow`): it goes to the list quietly,
    /// with no banner, sound or Focus break-through. Hiding it altogether needs Apple's filtering entitlement, which
    /// the app does not have.
    static func quiet(_ content: UNMutableNotificationContent) {
        content.sound = nil
        content.interruptionLevel = .passive
    }
}

/// The app's own words in an alert: the test alert's, and the name a nameless alert falls back to. Read from the
/// containing app's bundle (`appBundle`), also from an extension: the iPhone's in its table `Push`, the watch's in its
/// table `Watch`.
struct AlertWords: Equatable {
    var appName = "Family Hub"
    var testTitle: String
    var testBody: String
    /// A confirmation's body, a format with the code (`%@`): "Code 4821. Tap to review."
    var confirmFormat = "Code %@. Tap to review."

    /// A confirmation's body with its code.
    func confirmBody(_ code: String) -> String {
        String(format: confirmFormat, code)
    }

    /// The words in the person's language, from the app's bundle.
    static func fromApp() -> AlertWords {
        let bundle = appBundle()
        return AlertWords(
            testTitle: String(localized: "push.test.alert", defaultValue: "Test notification", table: "Push",
                              bundle: bundle,
                              comment: "Button on «Notifications and calls» that has the hub send a test notification to this iPhone; also the title of that notification."),
            testBody: String(localized: "push.test.alert.body",
                             defaultValue: "Notifications from your family's services reach this iPhone.",
                             table: "Push", bundle: bundle,
                             comment: "Text of the test notification: it proves notifications arrive."),
            // A format read as it is (`%@` is the code); its entry in Confirm.xcstrings is kept by hand.
            confirmFormat: bundle.localizedString(forKey: "push.confirm.body", value: "Code %@. Tap to review.",
                                                  table: "Confirm"))
    }

    /// The watch app's words, from the watch app's bundle: its test alert says "this Apple Watch".
    static func fromWatch() -> AlertWords {
        let bundle = appBundle()
        return AlertWords(
            testTitle: String(localized: "watch.test.alert", defaultValue: "Test notification", table: "Watch",
                              bundle: bundle,
                              comment: "Title of the test notification the hub sends to this Apple Watch (from «Test notification» on the iPhone's «Notifications and calls»). Watch screen: short."),
            testBody: String(localized: "watch.test.alert.body",
                             defaultValue: "Notifications from your family's services reach this Apple Watch.",
                             table: "Watch", bundle: bundle,
                             comment: "Text of the test notification on the Apple Watch: it proves notifications reach the watch itself."))
    }

    /// The app's bundle: the main bundle in the app, the containing app's in the extension (`App.app/PlugIns/X.appex`).
    static func appBundle() -> Bundle {
        let main = Bundle.main
        guard main.bundleURL.pathExtension == "appex" else { return main }
        return Bundle(url: main.bundleURL.deletingLastPathComponent().deletingLastPathComponent()) ?? main
    }
}
