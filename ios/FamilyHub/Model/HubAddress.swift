import Foundation
import HubKit
import Observation

/// O1a: the hub's address as a person types it (the address they open the hub at in a browser).
enum HubAddress {
    enum Outcome: Equatable {
        /// A hub's origin: O7 for it.
        case origin(HubOrigin)
        /// A `/join` link was typed or pasted: handled as O1's paste control handles the same text.
        case link(String)
        /// Not a hub's address.
        case refused
    }

    /// Reads the field: spaces and newlines around are trimmed; a `/join` link is a link; otherwise `https://` is
    /// prepended when no scheme is given, only `https` is taken, path, query and fragment are dropped, and the rest
    /// must pass `HubOrigin` (lowercase, no `:443`, no IP, no single label, no user info). A non-ASCII host is taken
    /// in the punycode Foundation turns it into.
    static func read(_ text: String, appScheme: String) -> Outcome {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return .refused }
        if case .link = LinkInput.read(trimmed, appScheme: appScheme, expected: nil) { return .link(trimmed) }
        let full: String
        if let separator = trimmed.range(of: "://") {
            guard trimmed[..<separator.lowerBound].lowercased() == "https" else { return .refused }
            full = "https://" + trimmed[separator.upperBound...]
        } else {
            full = "https://" + trimmed
        }
        guard let components = URLComponents(string: full), components.user == nil, components.password == nil,
              let host = components.encodedHost, !host.isEmpty,
              let origin = HubOrigin("https://" + host + (components.port.map { ":\($0)" } ?? ""))
        else { return .refused }
        return .origin(origin)
    }
}

/// O1a's field and its answer. The address is kept nowhere: the hub is saved only once a sign-in succeeds.
@Observable
@MainActor
final class AddressFlow: Hashable, Identifiable {
    let id = UUID()
    var text: String
    /// The words under the field after a refused address or a link that could not be used.
    private(set) var problem: LocalizedStringResource?

    private weak var model: AppModel?
    private weak var onboarding: Onboarding?

    /// The address a link prefilled (`familyhub://open?hub=…&kind=connect`), while the field still holds it: the
    /// screen then asks the person to confirm it, and shows it prominently.
    private let linkedText: String?

    init(text: String = "", onboarding: Onboarding, model: AppModel) {
        self.text = text
        linkedText = text.isEmpty ? nil : text
        self.onboarding = onboarding
        self.model = model
    }

    nonisolated static func == (lhs: AddressFlow, rhs: AddressFlow) -> Bool { lhs === rhs }
    nonisolated func hash(into hasher: inout Hasher) { hasher.combine(ObjectIdentifier(self)) }

    /// The field holds the address a link brought, untouched: the person is asked whether it is the hub they mean.
    var asksToConfirmLink: Bool { linkedText != nil && text == linkedText }

    /// «Продолжить» stays off while the field is blank.
    var canGoOn: Bool { !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    /// «Продолжить» and the return key.
    func goOn() {
        guard canGoOn, let model, let onboarding else { return }
        switch HubAddress.read(text, appScheme: model.env.appScheme) {
        case .origin(let origin):
            problem = nil
            onboarding.signIn(to: origin)
        case .link(let link):
            problem = model.paste(link, expected: nil)
        case .refused:
            problem = L.addressRefused
        }
    }
}
