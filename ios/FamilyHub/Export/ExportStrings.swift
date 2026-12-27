import Foundation
import HubKit

// The words of the export of logins to another app (an action with `export`), in their own table `Export.xcstrings`.
// The checklist's title is the module's action title, never translated here.

extension L {
    /// The export's words.
    enum Export {}
}

extension L.Export {
    static var selectAll: LocalizedStringResource {
        .init("ios.export.select_all", defaultValue: "Select all", table: "Export",
              comment: "Button at the top of the list of logins to move to another app (for example 1Password): ticks every login. Short.")
    }

    static var deselectAll: LocalizedStringResource {
        .init("ios.export.deselect_all", defaultValue: "Deselect all", table: "Export",
              comment: "Button at the top of the list of logins to move to another app, once every login is ticked: unticks them all. Short.")
    }

    static func limit(_ count: Int) -> LocalizedStringResource {
        .init("ios.export.limit", defaultValue: "Up to \(count) at a time.", table: "Export",
              comment: "Under the list of logins to move to another app. The placeholder is the most logins one move takes (50).")
    }

    static var empty: LocalizedStringResource {
        .init("ios.export.empty", defaultValue: "No logins to move.", table: "Export",
              comment: "The list of logins to move to another app when the service has none.")
    }

    static func move(_ count: Int) -> LocalizedStringResource {
        .init("ios.export.move", defaultValue: "Move \(count) logins", table: "Export",
              comment: "The button that moves the ticked logins to another app (the system then asks which app, e.g. 1Password). The placeholder is how many are ticked.")
    }

    static func faceID(_ count: Int) -> LocalizedStringResource {
        .init("ios.export.faceid", defaultValue: "Move \(count) logins to another app", table: "Export",
              comment: "The reason shown with Face ID before logins saved on this iPhone are opened and moved to another app (e.g. 1Password). The placeholder is how many.")
    }

    static func moved(_ count: Int) -> LocalizedStringResource {
        .init("ios.export.moved", defaultValue: "Moved \(count) logins", table: "Export",
              comment: "Short confirmation after logins were handed to another app (e.g. 1Password). The placeholder is how many.")
    }

    static var noneTitle: LocalizedStringResource {
        .init("ios.export.none.title", defaultValue: "Nothing to move", table: "Export",
              comment: "Title of the message when none of the chosen logins can be moved from this iPhone. Short.")
    }

    static var noneText: LocalizedStringResource {
        .init("ios.export.none.text", defaultValue: "None of these logins can be moved from this iPhone.",
              table: "Export",
              comment: "The message when none of the chosen logins can be moved from this iPhone (they were saved on another iPhone, for example). Above the list of reasons.")
    }

    static var notMoved: LocalizedStringResource {
        .init("ios.export.not_moved", defaultValue: "Not moved:", table: "Export",
              comment: "Header of the list of logins that were not moved to another app, each with its reason. Short.")
    }

    static func dropped(_ count: Int) -> LocalizedStringResource {
        .init("ios.export.dropped", defaultValue: "Left out by the hub: \(count)", table: "Export",
              comment: "A line in the list of logins that were not moved: how many the hub left out because their saved data did not pass its checks. The placeholder is how many.")
    }

    static var noKeys: LocalizedStringResource {
        .init("ios.export.nokeys",
              defaultValue: "Confirmations aren't turned on on this iPhone. Only the device that saved a login can open it.",
              table: "Export",
              comment: "Shown when the person tries to move logins to another app but this iPhone has no confirmation keys for the hub.")
    }

    static var failed: LocalizedStringResource {
        .init("ios.export.failed",
              defaultValue: "The logins were not moved. Make sure an app that takes logins, such as 1Password, is on this iPhone, and try again.",
              table: "Export",
              comment: "Shown when handing logins to another app failed (the system's sheet that lists apps such as 1Password could not finish). 1Password is a product name; keep it.")
    }

    /// Why a login was not moved.
    static func reason(_ skip: ExportSkip) -> LocalizedStringResource {
        switch skip {
        case .otherPhone:
            .init("ios.export.skip.other_phone", defaultValue: "On another iPhone", table: "Export",
                  comment: "Why a login was not moved: it was saved on another of the person's iPhones. Short.")
        case .otherDevice:
            .init("ios.export.skip.other_device", defaultValue: "On another device", table: "Export",
                  comment: "Why a login was not moved: it was saved on another of the person's devices that is not an iPhone (an Android phone). Short.")
        case .notHere:
            .init("ios.export.skip.not_here", defaultValue: "Not on this iPhone", table: "Export",
                  comment: "Why a login was not moved: it was saved with keys this iPhone does not have (an old or unknown device). Short.")
        case .notMade:
            .init("ios.export.skip.not_made", defaultValue: "Not made by this iPhone", table: "Export",
                  comment: "Why a login was not moved: its saved data was not made by this iPhone (it may have been altered). Short.")
        case .mismatch:
            .init("ios.export.skip.mismatch", defaultValue: "Does not match its entry", table: "Export",
                  comment: "Why a login was not moved: its saved data belongs to another entry (for example another website). Short.")
        case .noPassword:
            .init("ios.export.skip.no_password", defaultValue: "No password", table: "Export",
                  comment: "Why a login was not moved: it has no password. Short.")
        case .noWebsite:
            .init("ios.export.skip.no_website", defaultValue: "No website", table: "Export",
                  comment: "Why a login was not moved: it has no website address the other app can use. Short.")
        case .failed:
            .init("ios.export.skip.failed", defaultValue: "Did not open", table: "Export",
                  comment: "Why a login was not moved: its saved data could not be opened. Short.")
        }
    }
}
