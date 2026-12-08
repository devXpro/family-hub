import HubKit
import Observation
import SafariServices
import SwiftUI
import UIKit

// C4: «Подключить в ChatGPT / Claude» (IA §1.6, C4; the gatekeeper UI's `ConnectPage` `copyAndOpen` and
// `features/connect/links.ts`). The service's address is copied (silently for Claude, whose link fills it in), then
// the assistant's page opens in the in-app browser, so the ChatGPT or Claude app cannot take it over; the assistant's
// connector window then reaches the hub's /consent in the same browser.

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

/// The in-app browser. SFSafariViewController today (the expected winner of the device spike); a WKWebView sheet would
/// be another conformance, switched in `AssistantConnector.defaultBrowser`.
@MainActor
protocol InAppBrowser {
    /// Shows `url` over everything; returns when the person closes the browser.
    func open(_ url: URL) async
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
         copy: @escaping (String) -> Void = { UIPasteboard.general.string = $0 }) {
        self.hub = hub
        self.app = app
        self.browser = browser ?? Self.defaultBrowser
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
        copy(card.mcpURL)
        if assistant == .chatGPT { app?.showToast(L.Services.copiedFor(assistant.name), symbol: "doc.on.doc.fill", haptic: nil) }
        checking = true
        let needsKey = await BrowserKeyStep.isNeeded(hub)
        checking = false
        if needsKey {
            pending = Pending(assistant: assistant, url: url)
            return
        }
        await browser.open(url)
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
            await browser.open(pending.url)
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
