import SwiftUI

/// G2 and G3 over the tabs: the iPhone has no network, or the hub does not answer. Under the top of the screen on every
/// tab; the device-offline banner has no button (the app reconnects by itself), the hub one offers «Повторить».
struct ConnectionBanner: View {
    let problem: HubConnection.Problem
    let isRetrying: Bool
    let retry: @MainActor () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: problem == .deviceOffline ? "wifi.slash" : "icloud.slash")
                .foregroundStyle(.orange)
                .accessibilityHidden(true)
            Text(title)
                .font(.subheadline.weight(.semibold))
                .lineLimit(2)
                .minimumScaleFactor(0.8)
                .accessibilityHint(Text(text))
            Spacer(minLength: 0)
            if problem == .hubUnreachable {
                Button(action: retry) {
                    HStack(spacing: 6) {
                        if isRetrying { ProgressView() }
                        Text(L.retry)
                    }
                }
                .buttonStyle(.glass)
                .controlSize(.small)
                .disabled(isRetrying)
            }
        }
        .padding(.horizontal, 16)
        // The accessory has the tab bar's fixed height, like the tab bar's own words: its text stops growing here.
        // VoiceOver reads it whatever the size, and `announcement` says it when it appears.
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .onAppear {
            UIAccessibility.post(notification: .announcement, argument: String(localized: title))
        }
    }

    private var title: LocalizedStringResource {
        problem == .deviceOffline ? L.deviceOfflineTitle : L.offlineTitle
    }

    private var text: LocalizedStringResource {
        problem == .deviceOffline ? L.error(.offline) : L.offlineText
    }
}

// MARK: Reading again

extension View {
    /// Runs `action` when the screens should read their data again: the app came back to the foreground, or the hub
    /// answers again after a problem (`ActiveHub.refreshEpoch`).
    func onHubRefresh(_ action: @escaping () async -> Void) -> some View {
        modifier(HubRefreshModifier(action: action))
    }
}

private struct HubRefreshModifier: ViewModifier {
    @Environment(ActiveHub.self) private var hub
    let action: () async -> Void

    func body(content: Content) -> some View {
        content.onChange(of: hub.refreshEpoch) { Task { await action() } }
    }
}

// MARK: Where it sits

extension View {
    /// The banner as the tab bar's bottom accessory (iOS 26.1 and later switch it off with no problem; on 26.0 an empty
    /// accessory is not drawn when it has no content).
    @MainActor @ViewBuilder
    func connectionAccessory(_ problem: HubConnection.Problem?, isRetrying: Bool,
                             retry: @escaping @MainActor () -> Void) -> some View {
        if #available(iOS 26.1, *) {
            tabViewBottomAccessory(isEnabled: problem != nil) {
                if let problem { ConnectionBanner(problem: problem, isRetrying: isRetrying, retry: retry) }
            }
        } else {
            tabViewBottomAccessory {
                if let problem { ConnectionBanner(problem: problem, isRetrying: isRetrying, retry: retry) }
            }
        }
    }
}
