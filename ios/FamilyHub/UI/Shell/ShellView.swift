import HubKit
import SwiftUI

/// The tabs: one per module that has a tab, then Сервисы · Семья · Управление (the superadmin only), each with its own
/// stack, and their badges. The app opens on the leftmost one.
struct ShellView: View {
    @Environment(AppModel.self) private var model
    @Environment(ActiveHub.self) private var hub
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// When the app left the foreground.
    @State private var leftAt: Date?

    var body: some View {
        let problem = hub.connection.problem
        tabs
            // Confirmations waiting for this person on the hub (a hub whose discovery says `confirm`).
            .safeAreaInset(edge: .top, spacing: 0) { ConfirmBanner() }
            .connectionAccessory(problem, isRetrying: hub.connection.isRetrying) { hub.connection.retryNow() }
            // G2: nothing takes taps while the iPhone has no network. G3 leaves the content alone: the next call may
            // work, and the banner offers «Повторить».
            .disabled(problem == .deviceOffline)
            // Only the dimming is animated: a data commit made in the same turn as the problem's change (a read that
            // answers after a blip clears the banner) is never animated by accident.
            .animation(reduceMotion ? .easeOut(duration: 0.15) : .smooth(duration: 0.3)) {
                $0.opacity(problem == .deviceOffline ? 0.55 : 1)
            }
            .sensoryFeedback(.warning, trigger: problem) { _, new in new != nil }
            .onChange(of: model.env.network.isOnline, initial: true) { _, online in
                hub.connection.networkChanged(online: online)
            }
    }

    private var tabs: some View {
        @Bindable var model = model
        return TabView(selection: $model.tab) {
            ForEach(hub.moduleTabs ?? []) { item in
                Tab(value: AppTab.module(item.id)) {
                    ModuleTabRoot(item: item)
                } label: {
                    Label { Text(verbatim: item.label) } icon: { Image(systemName: item.symbol) }
                }
            }
            Tab(value: AppTab.services) {
                ServicesTab()
            } label: {
                Label { Text(L.tabServices) } icon: { Image(systemName: "square.grid.2x2") }
            }
            .badge(hub.badges.services)
            Tab(value: AppTab.family) {
                FamilyTab()
            } label: {
                Label { Text(L.tabFamily) } icon: { Image(systemName: "person.2") }
            }
            if hub.isSuperadmin {
                Tab(value: AppTab.admin) {
                    AdminTab()
                } label: {
                    Label { Text(L.tabAdmin) } icon: { Image(systemName: "shield.lefthalf.filled") }
                }
                .badge(hub.badges.admin)
            }
        }
        .task(id: hub.origin) {
            // The badges: read with the first screen, then every 60 s for the superadmin while the app is in front
            // (IA §1.2).
            guard hub.isSuperadmin else { return }
            await pace(every: .seconds(60)) { await hub.refreshBadges() }
        }
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .background:
                leftAt = Date()
            case .active:
                // Only a real return: the system's Face ID sheet and the control centre make the scene inactive only.
                guard let left = leftAt else { break }
                #if DEBUG
                let away = Duration.seconds(Date().timeIntervalSince(left) + UserDefaults.standard.double(forKey: "fakeAway"))
                #else
                let away = Duration.seconds(Date().timeIntervalSince(left))
                #endif
                leftAt = nil
                Task {
                    async let back: Void = hub.sceneBecameActive(awayFor: away)
                    await hub.refreshBadges()
                    await back
                }
            default:
                break
            }
        }
        .onChange(of: hub.isSuperadmin) { _, isSuperadmin in
            if !isSuperadmin, model.tab == .admin { model.tab = .services }
        }
    }
}

/// A tab root that is not built yet: package A2, A3 or A4 replaces it.
struct TabPlaceholder: View {
    let symbol: String

    var body: some View {
        ContentUnavailableView {
            Image(systemName: symbol)
        } description: {
            Text(L.placeholderText)
        }
    }
}
