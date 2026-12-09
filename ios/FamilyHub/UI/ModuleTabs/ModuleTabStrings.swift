import Foundation

// The words of the module tabs, in their own table `ModuleTabs.xcstrings`. What a module's document says is the
// module's own text and is never translated here.

extension L {
    /// The module tabs' words.
    enum Tabs {}
}

extension L.Tabs {
    static var emptyTitle: LocalizedStringResource {
        .init("ios.tabs.empty.title", defaultValue: "Nothing here yet", table: "ModuleTabs",
              comment: "Title of a module's tab that has nothing to show, when the module sent no words of its own. Short.")
    }

    static var emptyText: LocalizedStringResource {
        .init("ios.tabs.empty.text", defaultValue: "When there is something to show, it appears here.",
              table: "ModuleTabs",
              comment: "Under the empty title of a module's tab that has nothing to show.")
    }

    static var linkTitle: LocalizedStringResource {
        .init("ios.tabs.link.title", defaultValue: "Open this link?", table: "ModuleTabs",
              comment: "Title of the question before a link from a module's tab opens in the browser.")
    }

    static func linkMessage(_ host: String) -> LocalizedStringResource {
        .init("ios.tabs.link.message", defaultValue: "This opens \(host) in your browser.", table: "ModuleTabs",
              comment: "Under the question before a link opens. The placeholder is the website's address, e.g. example.com; keep it as it is.")
    }

    static var linkOpen: LocalizedStringResource {
        .init("ios.tabs.link.open", defaultValue: "Open", table: "ModuleTabs",
              comment: "Button that opens a link in the browser. Short.")
    }

    static var linkHint: LocalizedStringResource {
        .init("ios.tabs.link.hint", defaultValue: "Opens a link", table: "ModuleTabs",
              comment: "VoiceOver hint of a row of a module's tab that opens a website. Short.")
    }
}
