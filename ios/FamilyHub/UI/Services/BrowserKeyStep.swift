import HubKit
import SwiftUI

// ─────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
// THE BROWSER-KEY STEP: pending the owner's decision (IA §11 Q1). Kept apart on purpose (this view and `addKey`), so it
// can be swapped or removed in one place if the owner decides otherwise.
//
// An assistant's connector window reaches the hub's /consent in the in-app browser, which has no hub session: the
// person signs in there with a passkey the browser can use. On a hub built into the app that is their Passwords
// passkey. On any other hub, a person who has only the app's own key has none, so before opening the assistant the app
// offers «Добавить ключ для браузера»: a device link (`POST /api/me/device-links`, step-up) opened in the same in-app
// browser, where /join saves a Passwords passkey for the same person. Then the connection goes on.
// ─────────────────────────────────────────────────────────────────────────────────────────────────────────────────────

enum BrowserKeyStep {
    /// The step applies: a hub not built into the app (the app-key sign-in path) that offers device links, whose
    /// person has no passkey besides the app's own (`app == nil` marks one a browser can use).
    static func applies(path: SignInPath, deviceLinks: Bool, passkeys: [Passkey]) -> Bool {
        guard case .appAuthenticator = path, deviceLinks else { return false }
        return !passkeys.contains { $0.app == nil }
    }

    /// Whether the active hub's person needs the step now. A failed read of the passkeys says no: the connection goes
    /// on as it would without the step.
    @MainActor
    static func isNeeded(_ hub: ActiveHub) async -> Bool {
        guard case .appAuthenticator = hub.path, hub.document?.gatekeeper.deviceLinks == true,
              let passkeys = try? await hub.call({ try await $0.passkeys() })
        else { return false }
        return applies(path: hub.path, deviceLinks: true, passkeys: passkeys)
    }

    /// Issues a device link (step-up) and opens it in the in-app browser; when the person closes it, the passkeys are
    /// read again. True when the browser now has a key. A link left unused is withdrawn, so no stray one-time link
    /// stays behind. Throws the hub's error (`device.link.too_many` is a `conflict`); `CancellationError` when the
    /// step-up was cancelled.
    @MainActor
    static func addKey(hub: ActiveHub, browser: any InAppBrowser) async throws -> Bool {
        let link = try await hub.call(stepUp: L.Services.stepUpDeviceLink) { try await $0.createDeviceLink() }
        guard let url = URL(string: link.url) else { return false }
        await browser.open(url)
        let passkeys = (try? await hub.call { try await $0.passkeys() }) ?? []
        if passkeys.contains(where: { $0.app == nil }) { return true }
        _ = try? await hub.call { try await $0.deleteDeviceLink(id: link.id) }
        return false
    }
}

/// The step's sheet: one sentence on why, and the button.
struct BrowserKeySheet: View {
    let connector: AssistantConnector
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            OnboardingPage {
                HaloIcon(size: 72, symbol: "key.fill")
                OnboardingHeading(title: Text(L.Services.browserKeyTitle), text: Text(L.Services.browserKeyText))
            } buttons: {
                PrimaryButton(title: L.Services.browserKeyAction, symbol: "safari", busy: connector.addingKey) {
                    Task { await connector.addBrowserKey() }
                }
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.cancel) }
                }
            }
            .navigationBarTitleDisplayMode(.inline)
        }
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(connector.addingKey)
    }
}
