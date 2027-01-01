import HubKit
import Observation
import SwiftUI
import UIKit

// C4: "Connect in ChatGPT / Claude" (IA §1.6, C4; the gatekeeper UI's `ConnectPage`). The app has no embedded
// browser. ChatGPT's button opens a sheet (`ChatGPTSheet`) and nothing else: ChatGPT adds custom connectors only on
// its website, and a link to chatgpt.com would open the ChatGPT app, which cannot, so the sheet says where to go and
// gives the service's address to copy or share. Claude's link goes to the system: iOS hands it to the Claude app (its
// universal link), which opens the "Add custom connector" dialog filled in, signed in already; without the app it
// falls back to Safari. Before either, a person who holds only the app's own key is offered the browser-key step
// (`BrowserKeyStep`), because the assistant's connector window signs in to the hub in a browser. When the person comes
// back from an assistant, the service's connections are read once.

/// Where the assistant buttons go.
enum AssistantLinks {
    /// claude.ai's install link for a custom connector: its "Add custom connector" dialog with this name and address
    /// filled in (the web's `claudeConnectorLink`).
    static func claude(name: String, mcpURL: String) -> URL? {
        URL(string: "https://claude.ai/customize/connectors?modal=add-custom-connector&connectorName="
            + encodeURIComponent(name) + "&connectorUrl=" + encodeURIComponent(mcpURL))
    }

    /// JavaScript's `encodeURIComponent`: everything but `A-Z a-z 0-9 - _ . ! ~ * ' ( )` is percent-encoded (UTF-8).
    static func encodeURIComponent(_ s: String) -> String {
        var allowed = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
        allowed.insert(charactersIn: "-_.!~*'()")
        return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
    }
}

/// Hands a link to the system, which opens the app that claims it (the Claude app) or else Safari.
@MainActor
protocol URLOpener {
    func open(_ url: URL) async
}

/// `UIApplication.open`: universal links open their app when it is installed.
struct SystemURLOpener: URLOpener {
    func open(_ url: URL) async {
        _ = await UIApplication.shared.open(url)
    }
}

/// The two assistants a service can be connected in.
enum AssistantKind: String, Identifiable, Sendable {
    case chatGPT = "chatgpt"
    case claude

    var id: String { rawValue }
    var name: String { Assistant.name(rawValue) }
}

/// The Connect buttons of a service page: the browser-key step where it applies, then ChatGPT's sheet or Claude's app.
@Observable
@MainActor
final class AssistantConnector {
    /// A connection waiting for the browser-key step's answer.
    struct Pending: Identifiable, Equatable {
        let assistant: AssistantKind
        let card: ServiceCard
        var id: String { assistant.rawValue }
    }

    let hub: ActiveHub
    private weak var app: AppModel?
    /// The system's authentication sheet, where the browser-key step's link opens (the app's own when nil).
    private let webSheet: (any WebSheet)?
    /// Opens Claude's link outside the app (`URLOpener`).
    var opener: any URLOpener
    /// Reads the service's connections again (what pull-to-refresh does); set by the service page.
    var refresh: () async -> Void
    /// An assistant's page is out of sight (Claude's hand-off, or ChatGPT's sheet closed): the next time the app is
    /// active again, `refresh` runs once.
    private(set) var handedOff = false
    /// Grows each time the person comes back from an assistant (Claude's hand-off ended, or ChatGPT's sheet closed):
    /// the service page opens its connect section then.
    private(set) var returns = 0
    /// Writes the address to the clipboard.
    var copy: (String) -> Void
    /// The browser-key step on screen (`BrowserKeySheet`), for this connection.
    var pending: Pending?
    /// ChatGPT's sheet on screen (`ChatGPTSheet`).
    var chatGPTSheet: ChatGPTSheetModel?
    /// The step's button is working.
    private(set) var addingKey = false
    /// The assistant whose button was pressed, while the app looks whether the step is needed: it spins.
    private(set) var checking: AssistantKind?
    var error: (any Error)?

    init(hub: ActiveHub, app: AppModel?, webSheet: (any WebSheet)? = nil, opener: any URLOpener = SystemURLOpener(),
         refresh: @escaping () async -> Void = {}, copy: @escaping (String) -> Void = { UIPasteboard.general.string = $0 }) {
        self.hub = hub
        self.app = app
        self.webSheet = webSheet
        self.opener = opener
        self.refresh = refresh
        self.copy = copy
    }

    /// Claude's add-connector link for a service. The connector is named by the manifest, not by the tab in the app's
    /// language: Claude warns on each tool approval when a connector's name is not ASCII («Браузер»).
    static func claudeURL(for card: ServiceCard) -> URL? {
        AssistantLinks.claude(name: card.module?.name ?? card.name, mcpURL: card.mcpURL)
    }

    /// "Connect in ChatGPT / Claude": after the browser-key step when this hub needs it, ChatGPT's sheet or Claude's
    /// app. ChatGPT never opens a link. Nothing is copied by the tap itself: the sheet's Copy button does it (Claude's
    /// link fills the address in, and the address is copied silently as a spare).
    func connect(_ assistant: AssistantKind, card: ServiceCard) async {
        guard checking == nil else { return }
        // The demo's services are not real: ChatGPT's sheet shows (nothing leaves the device), Claude is explained.
        if let app, app.isDemo {
            switch assistant {
            case .chatGPT: showChatGPT(card)
            case .claude: app.explainDemo(L.Demo.cantClaude)
            }
            return
        }
        if assistant == .claude { copy(card.mcpURL) }
        checking = assistant
        let needsKey = await BrowserKeyStep.isNeeded(hub)
        checking = nil
        if needsKey {
            pending = Pending(assistant: assistant, card: card)
            return
        }
        await open(assistant, card: card)
    }

    /// ChatGPT's sheet; Claude's link to the system (the Claude app), noting the hand-off.
    private func open(_ assistant: AssistantKind, card: ServiceCard) async {
        switch assistant {
        case .chatGPT:
            showChatGPT(card)
        case .claude:
            guard let url = Self.claudeURL(for: card) else { return }
            handedOff = true
            await opener.open(url)
        }
    }

    /// Shows ChatGPT's sheet for this service's address.
    func showChatGPT(_ card: ServiceCard) {
        chatGPTSheet = ChatGPTSheetModel(address: card.mcpURL, name: card.isBundle ? card.name : nil, copy: copy)
    }

    /// ChatGPT's sheet was closed: the connect section opens, and the connections are read now and once more when the
    /// app is next active (the person adds the connector on a computer, then comes back).
    func chatGPTSheetClosed() async {
        chatGPTSheet = nil
        handedOff = true
        returns += 1
        await refresh()
    }

    /// The app became active again: after a hand-off, reads the service's connections once (no polling).
    func becameActive() async {
        guard handedOff else { return }
        handedOff = false
        await refresh()
        returns += 1
    }

    /// The browser-key step's button: adds the key, then continues to the assistant once the browser has one.
    func addBrowserKey() async {
        guard let pending, !addingKey else { return }
        addingKey = true
        defer { addingKey = false }
        do {
            let added = try await BrowserKeyStep.addKey(hub: hub, webSheet: webSheet ?? app?.env.webSheet ?? SystemWebSheet(),
                                                        appScheme: app?.env.appScheme ?? "familyhub")
            self.pending = nil
            guard added else { return }
            // The step's sheet goes first: a sheet presented while it is still leaving would not show.
            try? await Task.sleep(for: .milliseconds(450))
            await open(pending.assistant, card: pending.card)
        } catch is CancellationError {
            // Face ID was cancelled: the step stays on screen.
        } catch {
            self.pending = nil
            self.error = error
        }
    }
}

/// A service page's two Connect buttons.
struct ConnectButtons: View {
    let card: ServiceCard
    let connector: AssistantConnector

    var body: some View {
        ForEach([AssistantKind.chatGPT, .claude]) { assistant in
            Button {
                Task { await connector.connect(assistant, card: card) }
            } label: {
                AdaptiveHStack(spacing: 12) {
                    AssistantTile(assistant: assistant.rawValue)
                    Text(assistant == .chatGPT ? L.Services.chatGPT : L.Services.claude)
                        .fontWeight(.semibold)
                    Spacer(minLength: 0)
                    Image(systemName: assistant == .chatGPT ? "info.circle" : "arrow.up.forward")
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .spins(connector.checking == assistant)
                        .accessibilityHidden(true)
                }
            }
            .tint(.accentColor)
        }
    }
}
