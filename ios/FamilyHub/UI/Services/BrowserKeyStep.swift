import HubKit
import SwiftUI

// ─────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
// THE BROWSER-KEY STEP: pending the owner's decision (IA §11 Q1). Kept apart on purpose (this view and `addKey`), so it
// can be swapped or removed in one place if the owner decides otherwise.
//
// An assistant's connector window reaches the hub's /consent in a browser that has no hub session: the person signs
// in there with a passkey the browser can use. A person who has only the app's own key has none, so before the
// assistant the app offers "Add a key for the browser": a device link (`POST /api/me/device-links`, step-up) opened in
// the system's authentication sheet (`ASWebAuthenticationSession`, not ephemeral: its passkey lands in the person's
// Passwords and its sign-in is shared with Safari), where /join saves a passkey for the same person. Then the
// connection goes on. The app has no embedded browser.
// ─────────────────────────────────────────────────────────────────────────────────────────────────────────────────────

enum BrowserKeyStep {
    /// The step applies: a hub that offers device links, whose person has no passkey besides the app's own
    /// (`app == nil` marks one a browser can use).
    static func applies(deviceLinks: Bool, passkeys: [Passkey]) -> Bool {
        guard deviceLinks else { return false }
        return !passkeys.contains { $0.app == nil }
    }

    /// Whether the active hub's person needs the step now. The keys the app read in this run will do (it reads them when it
    /// starts and each time it comes back to the front), so the tap is answered at once. A failed read of the passkeys says
    /// no: the connection goes on as it would without the step.
    @MainActor
    static func isNeeded(_ hub: ActiveHub) async -> Bool {
        guard hub.document?.gatekeeper.deviceLinks == true else { return false }
        await hub.data.refresh(.passkeys, maxAge: .seconds(3600))
        guard let passkeys = hub.data[.passkeys] else { return false }
        return applies(deviceLinks: true, passkeys: passkeys)
    }

    /// Issues a device link (step-up) and opens it in the system's authentication sheet; when the sheet ends, the
    /// passkeys are read again. The sheet ends when the person taps Cancel (`WebSheetError.closed`) or when the /join
    /// page's done screen sends them back with «Open in the app» (`<scheme>://open?hub=…`, which carries nothing the
    /// app uses): both are the same here. True when the browser now has a key. A link left unused is withdrawn, so no
    /// stray one-time link stays behind. Throws the hub's error (`device.link.too_many` is a `conflict`),
    /// `WebSheetError.unavailable` when the sheet could not be shown (the link is withdrawn too), and
    /// `CancellationError` when the step-up was cancelled.
    @MainActor
    static func addKey(hub: ActiveHub, webSheet: any WebSheet, appScheme: String) async throws -> Bool {
        let link = try await hub.call(stepUp: L.Services.stepUpDeviceLink) { try await $0.createDeviceLink() }
        guard let url = URL(string: link.url) else { return false }
        var unavailable = false
        do {
            _ = try await webSheet.open(url, callbackScheme: appScheme)
        } catch {
            unavailable = error == .unavailable
        }
        await hub.data.refresh(.passkeys, maxAge: .zero)
        if hub.data[.passkeys]?.contains(where: { $0.app == nil }) == true { return true }
        _ = try? await hub.call { try await $0.deleteDeviceLink(id: link.id) }
        if unavailable { throw WebSheetError.unavailable }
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
                PrimaryButton(title: L.Services.browserKeyAction, busy: connector.addingKey) {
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
