import HubKit
import Observation
import SafariServices
import SwiftUI
import UIKit

// C4: «Подключить в ChatGPT / Claude» (IA §1.6, C4; the gatekeeper UI's `ConnectPage` `copyAndOpen` and
// `features/connect/links.ts`). The service's address is copied (silently for Claude, whose link fills it in), then
// the assistant's page opens. ChatGPT opens in the in-app browser: its app grabs chatgpt.com links but cannot add
// custom connectors, so the page must stay in the browser, where the connector window reaches the hub's /consent.
// Claude's link goes to the system instead: iOS hands it to the Claude app (its universal link), which opens the "Add
// custom connector" dialog filled in, signed in already; without the app it falls back to Safari. The browser-key step
// before it still runs in the in-app browser, since a passkey added there lives in the iCloud Keychain and serves
// Claude's sign-in too. When the person comes back from Claude, the service's connections are read once.

/// Where the assistant buttons go.
enum AssistantLinks {
    /// ChatGPT's Plugins page, where "+ → Add custom MCP server" takes the copied address.
    static let chatGPT = URL(string: "https://chatgpt.com/plugins")!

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

/// The in-app browser: SFSafariViewController, with a WKWebView sheet as the alternative conformance, switched in
/// `AssistantConnector.defaultBrowser`. It keeps its own cookies, which suits ChatGPT and the browser-key step.
@MainActor
protocol InAppBrowser {
    /// Shows `url` over everything; returns when the person closes the browser.
    func open(_ url: URL) async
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

/// SFSafariViewController over the topmost screen.
struct SafariBrowser: InAppBrowser {
    func open(_ url: URL) async {
        await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
            let configuration = SFSafariViewController.Configuration()
            configuration.entersReaderIfAvailable = false
            let controller = SFSafariViewController(url: url, configuration: configuration)
            controller.dismissButtonStyle = .done
            let watcher = SafariCloseWatcher { done.resume() }
            controller.delegate = watcher
            SafariCloseWatcher.open.insert(watcher)
            guard TopController.present(controller) else {
                SafariCloseWatcher.open.remove(watcher)
                return done.resume()
            }
        }
    }
}

/// Tells when the person closed the browser; kept alive while it is open (the controller holds its delegate weakly).
@MainActor
private final class SafariCloseWatcher: NSObject, SFSafariViewControllerDelegate {
    static var open: Set<SafariCloseWatcher> = []
    private var onClose: (() -> Void)?

    init(onClose: @escaping () -> Void) {
        self.onClose = onClose
    }

    nonisolated func safariViewControllerDidFinish(_ controller: SFSafariViewController) {
        MainActor.assumeIsolated {
            onClose?()
            onClose = nil
            Self.open.remove(self)
        }
    }
}

/// The topmost view controller of the key window.
@MainActor
enum TopController {
    /// Presents over everything; false when there is no window (the unit tests' host app).
    static func present(_ controller: UIViewController) -> Bool {
        let windows = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap(\.windows)
        guard var top = (windows.first(where: \.isKeyWindow) ?? windows.first)?.rootViewController else { return false }
        while let presented = top.presentedViewController, !presented.isBeingDismissed { top = presented }
        top.present(controller, animated: true)
        return true
    }
}

/// The two assistants a service can be connected in.
enum AssistantKind: String, Identifiable, Sendable {
    case chatGPT = "chatgpt"
    case claude

    var id: String { rawValue }
    var name: String { Assistant.name(rawValue) }
}

/// The Connect buttons of a service page: copy, the browser-key step where it applies, then the in-app browser.
@Observable
@MainActor
final class AssistantConnector {
    /// A connection waiting for the browser-key step's answer.
    struct Pending: Identifiable, Equatable {
        let assistant: AssistantKind
        let url: URL
        var id: String { assistant.rawValue }
    }

    /// The browser every connector opens (`InAppBrowser`): the one place to switch to a WKWebView sheet.
    static var defaultBrowser: any InAppBrowser = SafariBrowser()

    let hub: ActiveHub
    private weak var app: AppModel?
    var browser: any InAppBrowser
    /// Opens Claude's link outside the app (`URLOpener`).
    var opener: any URLOpener
    /// Reads the service's connections again (what pull-to-refresh does); set by the service page.
    var refresh: () async -> Void
    /// A Claude hand-off is out: the next time the app is active again, `refresh` runs once.
    private(set) var handedOff = false
    /// Grows each time the person comes back from an assistant (Claude's hand-off ended, or ChatGPT's browser closed):
    /// the service page opens its connect section then.
    private(set) var returns = 0
    /// Writes the address to the clipboard.
    var copy: (String) -> Void
    /// The browser-key step on screen (`BrowserKeySheet`), for this connection.
    var pending: Pending?
    /// The step's button is working.
    private(set) var addingKey = false
    /// Checking whether the step is needed.
    private(set) var checking = false
    var error: (any Error)?

    init(hub: ActiveHub, app: AppModel?, browser: (any InAppBrowser)? = nil,
         opener: any URLOpener = SystemURLOpener(), refresh: @escaping () async -> Void = {},
         copy: @escaping (String) -> Void = { UIPasteboard.general.string = $0 }) {
        self.hub = hub
        self.app = app
        self.browser = browser ?? Self.defaultBrowser
        self.opener = opener
        self.refresh = refresh
        self.copy = copy
    }

    /// The assistant's page for a service.
    static func url(_ assistant: AssistantKind, for card: ServiceCard) -> URL? {
        switch assistant {
        case .chatGPT: AssistantLinks.chatGPT
        case .claude: AssistantLinks.claude(name: card.name, mcpURL: card.mcpURL)
        }
    }

    /// «Подключить в ChatGPT / Claude»: copies the address (the capsule for ChatGPT only: Claude's link fills it in),
    /// then opens the assistant's page, after the browser-key step when this hub needs it.
    func connect(_ assistant: AssistantKind, card: ServiceCard) async {
        guard !checking, let url = Self.url(assistant, for: card) else { return }
        // The demo's services are not real: nothing is copied and no assistant opens.
        if let app, app.isDemo {
            app.explainDemo(L.Demo.cantAssistant)
            return
        }
        copy(card.mcpURL)
        if assistant == .chatGPT { app?.showToast(L.Services.copiedFor(assistant.name), symbol: "doc.on.doc.fill", haptic: nil) }
        checking = true
        let needsKey = await BrowserKeyStep.isNeeded(hub)
        checking = false
        if needsKey {
            pending = Pending(assistant: assistant, url: url)
            return
        }
        await open(url, for: assistant)
    }

    /// ChatGPT's page in the in-app browser; Claude's link to the system (the Claude app), noting the hand-off.
    private func open(_ url: URL, for assistant: AssistantKind) async {
        switch assistant {
        case .chatGPT:
            await browser.open(url)
            returns += 1
        case .claude:
            handedOff = true
            await opener.open(url)
        }
    }

    /// The app became active again: after a Claude hand-off, reads the service's connections once (no polling).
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
            let added = try await BrowserKeyStep.addKey(hub: hub, browser: browser)
            self.pending = nil
            guard added else { return }
            // The step's sheet goes first: a browser presented while it is still leaving would not show.
            try? await Task.sleep(for: .milliseconds(450))
            await open(pending.url, for: pending.assistant)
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
                    Image(systemName: "arrow.up.forward")
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                }
            }
            .tint(.accentColor)
            .disabled(connector.checking)
        }
    }
}
