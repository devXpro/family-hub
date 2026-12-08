import HubKit
import SwiftUI

/// The tabs: Сервисы · Семья · Управление (the superadmin only), each with its own stack, and their badges.
struct ShellView: View {
    @Environment(AppModel.self) private var model
    @Environment(ActiveHub.self) private var hub
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        @Bindable var model = model
        TabView(selection: $model.tab) {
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
            // The badges: now, then every 60 s for the superadmin while the app is in front (IA §1.2).
            await hub.refreshBadges()
            while hub.isSuperadmin, !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard scenePhase == .active else { continue }
                await hub.refreshBadges()
            }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await hub.refreshBadges() } }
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
