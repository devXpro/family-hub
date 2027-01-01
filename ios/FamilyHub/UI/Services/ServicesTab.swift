import HubKit
import SwiftUI

/// The Сервисы tab's root (C1): the family's services as rows (tile, name, description, status), each pushing its page
/// (C2); the services the person can only leave; the empty and error states; pull to refresh.
struct ServicesTab: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app

    var body: some View {
        ServicesRoot(hub: hub, app: app)
    }
}

/// A page of the Services stack: a service's page, or a module's screen opened from it (or from a notification).
enum ServicesRoute: Hashable {
    case service(String)
    case screen(String)
    /// The «all in one» connector's page.
    case bundle
}

/// The tab's stack. Its model is made with the view, so the first frame already draws the hub's snapshot.
private struct ServicesRoot: View {
    let app: AppModel
    @State private var model: ServicesModel
    /// Any route, not only `ServicesRoute`: a module's screen pushed here pushes its own rows' and sections' pages
    /// (`RowPageRoute`, `SectionPageRoute`), as in its tab. A typed path would swallow those links.
    @State private var path = NavigationPath(ServicesDebug.path)
    /// This stack, for `PushRowPage`.
    @State private var stack = UUID()

    init(hub: ActiveHub, app: AppModel) {
        self.app = app
        _model = State(initialValue: ServicesModel(hub: hub, app: app))
    }

    var body: some View {
        NavigationStack(path: $path) {
            ServicesList(model: model)
                .navigationTitle(Text(L.Services.title))
                .toolbar { DemoBadgeItem() }
                .navigationDestination(for: ServicesRoute.self) { route in
                    switch route {
                    case .service(let id): ServiceView(id: id, model: model, home: { path = NavigationPath() })
                    case .screen(let id): ModuleScreenPage(id: id)
                    case .bundle: BundleView(model: model)
                    }
                }
        }
        .environment(\.pushRowPage, PushRowPage(stack: stack) { path.append($0) })
        .task {
            await model.load()
        }
        // `AppModel.openModule` for a module without a tab: its card.
        .onChange(of: app.opensService, initial: true) { _, id in
            guard let id else { return }
            path = NavigationPath([ServicesRoute.service(id)])
            app.opensService = nil
        }
        // `AppModel.openModule` for a module whose tab is not pinned: its screen.
        .onChange(of: app.opensScreen, initial: true) { _, id in
            guard let id else { return }
            path = NavigationPath([ServicesRoute.screen(id)])
            app.opensScreen = nil
        }
    }
}

/// C1's content.
private struct ServicesList: View {
    let model: ServicesModel
    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app

    var body: some View {
        @Bindable var model = model
        content
            .refreshable { await refresh() }
            .onHubRefresh { await model.load() }
            .errorAlert($model.error)
    }

    private var content: some View {
        LoadingGate(isLoading: model.account == nil && model.loadError == nil) { loaded }
    }

    @ViewBuilder private var loaded: some View {
        if model.account == nil {
            if let error = model.loadError {
                ErrorStateView(error: error) { Task { await model.load(force: true) } }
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
                        NavigationLink(value: ServicesRoute.service(card.id)) {
                            ServiceRow(card: card, model: model)
                        }
                    }
                } header: {
                    UnhyphenatedText(text: model.bundleCard == nil
                        ? String(localized: L.Services.intro)
                        : String(localized: L.Services.bundleIntro(Self.unbreakable(L.Services.bundleTitle))),
                                     color: .secondaryLabel)
                        .textCase(nil)
                        .padding(.bottom, 4)
                }
                if model.bundleCard != nil {
                    BundleListSection()
                }
            }
        }
    }

    /// A name that never breaks across lines: its spaces are non-breaking.
    private static func unbreakable(_ name: LocalizedStringResource) -> String {
        String(localized: name).replacingOccurrences(of: " ", with: "\u{00A0}")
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
        // From the accessibility sizes on the row stacks: tile, texts, then the capsule.
        AdaptiveHStack(spacing: 12) {
            ModuleTileView(id: card.id, size: .list, dimmed: !card.enabled)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: card.name)
                    .font(.headline)
                    .nameText()
                if card.isBare, let leaving = card.leaving {
                    Text(leaving.hidden ? L.Services.leavingHidden : L.Services.leavingOff)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                } else if !card.description.isEmpty {
                    Text(verbatim: card.description)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
                }
                if let detail = model.detail(card) {
                    Text(verbatim: detail)
                        .font(.footnote)
                        .foregroundStyle(Color.warningText)
                }
            }
            Spacer(minLength: 8)
            if let look = model.look(card) {
                StatusCapsule(look: look)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
    }
}
