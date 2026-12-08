import HubKit
import SwiftUI

/// The Сервисы tab's root (C1): the family's services as rows (tile, name, description, status), each pushing its page
/// (C2); the services the person can only leave; the empty and error states; pull to refresh.
struct ServicesTab: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app
    @State private var model: ServicesModel?
    @State private var path: [String] = ServicesDebug.path

    var body: some View {
        NavigationStack(path: $path) {
            Group {
                if let model {
                    ServicesList(model: model)
                } else {
                    LoadingRows()
                }
            }
            .navigationTitle(Text(L.Services.title))
            .navigationDestination(for: String.self) { id in
                if let model {
                    ServiceView(id: id, model: model, home: { path = [] })
                }
            }
        }
        .task {
            if model == nil { model = ServicesModel(hub: hub, app: app) }
            await model?.load()
        }
    }
}

/// C1's content.
private struct ServicesList: View {
    let model: ServicesModel
    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        @Bindable var model = model
        content
            .refreshable { await refresh() }
            .onChange(of: scenePhase) { _, phase in
                if phase == .active { Task { await model.load() } }
            }
            .errorAlert($model.error)
    }

    @ViewBuilder private var content: some View {
        if model.account == nil {
            if let error = model.loadError {
                ErrorStateView(error: error) { Task { await model.load(force: true) } }
            } else {
                LoadingRows()
            }
        } else if model.cards.isEmpty {
            ScrollView {
                ServicesEmptyView(empty: model.empty) {
                    app.opensInstall = true
                    app.tab = .admin
                }
                    .padding(.top, 80)
            }
        } else {
            List {
                Section {
                    ForEach(model.cards) { card in
                        NavigationLink(value: card.id) {
                            ServiceRow(card: card, model: model)
                        }
                    }
                } header: {
                    Text(L.Services.intro)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .textCase(nil)
                        .padding(.bottom, 4)
                }
            }
        }
    }

    private func refresh() async {
        async let services: Void = model.load(force: true)
        async let icons: Void = ModuleIconStore.for(hub).loadList(force: true)
        _ = await (services, icons)
        await hub.refreshBadges()
    }
}

/// C1's empty state: the words by who looks, and the superadmin's «Установить модуль».
struct ServicesEmptyView: View {
    let empty: ServicesEmpty
    let install: () -> Void

    var body: some View {
        ContentUnavailableView {
            Label { Text(L.Services.emptyTitle) } icon: { Image(systemName: "square.grid.2x2") }
        } description: {
            Text(empty.text)
        } actions: {
            if empty == .admin {
                Button(action: install) {
                    Text(L.Services.install).onAccent()
                }
                .accentFilledButton()
                .controlSize(.large)
            }
        }
    }
}

/// A service's row: its tile (dimmed when off), name, description and why it is unwell, and its status capsule; a
/// service the person can only leave says why it is there, without a status.
struct ServiceRow: View {
    let card: ServiceCard
    let model: ServicesModel
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        HStack(spacing: 12) {
            ModuleTileView(id: card.id, size: .list, dimmed: !card.enabled)
            VStack(alignment: .leading, spacing: 2) {
                if typeSize.isAccessibilitySize, let look = model.look(card) {
                    // At the largest sizes the capsule goes above the name, so the name keeps the row's width.
                    StatusCapsule(look: look)
                }
                Text(verbatim: card.name)
                    .font(.headline)
                    .lineLimit(2)
                if card.isBare, let leaving = card.leaving {
                    Text(leaving.hidden ? L.Services.leavingHidden : L.Services.leavingOff)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                } else if !card.description.isEmpty {
                    Text(verbatim: card.description)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                if let detail = model.detail(card) {
                    Text(verbatim: detail)
                        .font(.footnote)
                        .foregroundStyle(.orange)
                        .lineLimit(2)
                }
            }
            Spacer(minLength: 8)
            if !typeSize.isAccessibilitySize, let look = model.look(card) {
                StatusCapsule(look: look)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
    }
}
