import Foundation
import HubKit

/// Text from the app's scanner or the system paste control, read as a one-time link (`HubLink`): the only two ways a
/// token link enters the app besides a universal link of a built-in domain.
enum LinkInput {
    enum Outcome: Equatable {
        /// A `/join` link.
        case link(HubLink)
        /// Not a Family Hub link.
        case notLink
        /// A `/join` link of another hub than the one the app link named (`familyhub://open?hub=…`).
        case otherHub(HubOrigin)
        /// A setup link (`/setup#…`): web only, handed to Safari unchanged (O9).
        case setup(URL)
    }

    /// Reads scanned or pasted text. Only a `/join` link is taken; an app link (`familyhub://…`) carries no token, so
    /// it is not something to paste or scan.
    ///
    /// - Parameter expected: the hub of the app link the paste screen was opened with; a link of another hub is
    ///   refused.
    static func read(_ text: String, appScheme: String, expected: HubOrigin?) -> Outcome {
        guard let link = try? HubLink(parsing: text, appScheme: appScheme), case .join(let hub, _) = link else {
            return setupURL(text).map(Outcome.setup) ?? .notLink
        }
        if let expected, expected != hub { return .otherHub(hub) }
        return .link(link)
    }

    /// The URL of a setup link (`https://<host>/setup…`), which the app never parses further or keeps.
    static func setupURL(_ text: String) -> URL? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let components = URLComponents(string: trimmed), components.scheme?.lowercased() == "https",
              components.host?.isEmpty == false, components.path == "/setup",
              let url = components.url
        else { return nil }
        return url
    }
}

extension AppModel {
    /// The system paste control handed over `text` (O1, O2b). Opens the link, or answers the words that say why not.
    /// The clipboard item is cleared once the link is used.
    func paste(_ text: String, expected: HubOrigin?) -> LocalizedStringResource? {
        switch LinkInput.read(text, appScheme: env.appScheme, expected: expected) {
        case .link(let link):
            open(link, pastedChangeCount: env.pasteboard.changeCount)
            return nil
        case .otherHub(let hub):
            return L.pasteOtherHub(hub.string)
        case .notLink, .setup:
            return L.pasteNotLink
        }
    }
}
