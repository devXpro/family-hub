import Foundation
import HubKit
import UserNotifications

// Compiled into the app and into its Notification Service Extension (project.yml): the extension shows what this
// maps, the app's tests check the mapping. Foundation and UserNotifications only: the extension has a few MB.

/// What an alert shows once its sealed payload is open (docs/PUSH.md, "Alert push"): the title, the subtitle (else the
/// module's name), the text, the thread (the module), the interruption level, and what a tap needs in `userInfo`.
struct AlertContent: Equatable {
    var title: String
    var subtitle: String
    var body: String
    /// The module: its alerts group together.
    var thread: String
    /// An urgent item breaks through Focus.
    var timeSensitive: Bool
    /// `hub`, `module`, `url` and `kind`, each only when there is one.
    var info: [String: String]

    /// The `userInfo` keys a tap reads.
    enum Key {
        static let hub = "hub"
        static let module = "module"
        static let url = "url"
        static let kind = "kind"
    }

    /// The content of an opened push. A test alert (`kind` `test`) shows the app's own words.
    init(_ opened: OpenedPush, words: AlertWords) {
        let p = opened.payload
        var info = [Key.hub: opened.origin.string, Key.kind: Self.kindName(p.kind)]
        if let module = p.module { info[Key.module] = module }
        if let url = p.url { info[Key.url] = url }
        self.info = info
        timeSensitive = p.urgent
        if p.kind == .test {
            title = words.testTitle
            subtitle = ""
            body = words.testBody
            thread = ""
            return
        }
        let name = p.moduleName ?? p.module
        title = p.title ?? name ?? words.appName
        // The module's name under the title, unless the title already is the name.
        subtitle = p.subtitle ?? (p.title == nil ? nil : name) ?? ""
        body = p.body ?? ""
        thread = p.module ?? ""
    }

    static func kindName(_ kind: PushPayload.Kind) -> String {
        switch kind {
        case .alert: "alert"
        case .call: "call"
        case .test: "test"
        }
    }

    /// Writes the content into the notification the system shows; `userInfo` keeps what it had (`aps`, `r`, `s`).
    func apply(to content: UNMutableNotificationContent) {
        content.title = title
        content.subtitle = subtitle
        content.body = body
        content.threadIdentifier = thread
        content.interruptionLevel = timeSensitive ? .timeSensitive : .active
        var userInfo = content.userInfo
        for (key, value) in info { userInfo[key] = value }
        content.userInfo = userInfo
    }
}

/// The app's own words in an alert: the test alert's, and the name a nameless alert falls back to. Read from the
/// app's string table `Push`, also from the extension (`appBundle`).
struct AlertWords: Equatable {
    var appName = "Family Hub"
    var testTitle: String
    var testBody: String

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
                             comment: "Text of the test notification: it proves notifications arrive."))
    }

    /// The app's bundle: the main bundle in the app, the containing app's in the extension (`App.app/PlugIns/X.appex`).
    static func appBundle() -> Bundle {
        let main = Bundle.main
        guard main.bundleURL.pathExtension == "appex" else { return main }
        return Bundle(url: main.bundleURL.deletingLastPathComponent().deletingLastPathComponent()) ?? main
    }
}
