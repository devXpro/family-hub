import HubKit
import Observation
import SwiftUI

/// The pages the Управление stack pushes.
enum AdminRoute: Hashable {
    /// A6: an installed module.
    case module(String)
    /// A5: install or update a module.
    case deploy(DeployStart)
    /// A11.
    case alerts
    /// A12.
    case allowlist
    /// A13.
    case audit
    /// «Туннель хаба» (the tunnel card, hub scope).
    case tunnel
    /// «Ресурсы», open on a section.
    case resources(ResTab)
}

/// What opens the install page: an update names its module; «Установить снова» names a kept one; a screenshot or a
/// test may name the source too.
struct DeployStart: Hashable {
    var module: String?
    var repo: String?
    var ref: String?
}

/// The sheets the root presents.
enum AdminSheet: Identifiable, Hashable {
    /// A2.
    case createFamily
    /// A3, by account id.
    case family(String)
    /// A4, by module id.
    case kept(String)

    var id: Self { self }
}

/// The stack and the root's sheet, so a deeper page can send the person somewhere (a job's «Открыть модуль»).
@Observable
@MainActor
final class AdminNav {
    var path: [AdminRoute] = []
    var sheet: AdminSheet?

    /// Replaces the page on top (a finished install gives way to the module it made).
    func replaceTop(with route: AdminRoute) {
        if !path.isEmpty { path.removeLast() }
        // Coming back to a module that is already below it: just go back to it.
        if path.last == route { return }
        path.append(route)
    }

    func popToRoot() { path.removeAll() }
}

/// The Управление tab's root (A1, the superadmin only).
struct AdminTab: View {
    @Environment(ActiveHub.self) private var hub

    var body: some View {
        AdminTabStack(hub: hub)
    }
}

/// The tab's stack. Its store is bound with the view, so the first frame already draws the hub's snapshot.
private struct AdminTabStack: View {
    let hub: ActiveHub
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @State private var store: AdminStore
    @State private var nav = AdminNav()
    @State private var launched = false
    /// The hub's tunnel for the «Туннель хаба» row; the page reads its own.
    @State private var tunnel: TunnelModel

    init(hub: ActiveHub) {
        self.hub = hub
        let store = AdminStore()
        store.bind(hub)
        _store = State(initialValue: store)
        _tunnel = State(initialValue: TunnelModel(scope: .hub, hub: hub, app: nil))
    }

    var body: some View {
        @Bindable var nav = nav
        NavigationStack(path: $nav.path) {
            AdminHome()
                .navigationTitle(Text(L.tabAdmin))
                .toolbar { DemoBadgeItem() }
                .navigationDestination(for: AdminRoute.self) { route in
                    switch route {
                    case .module(let id): ModuleView(id: id)
                    case .deploy(let start): DeployView(start: start)
                    case .alerts: AlertsView()
                    case .allowlist: AllowlistView()
                    case .audit: AuditView(hub: hub, scope: .hub)
                    case .tunnel: TunnelPage(scope: .hub, hub: hub, app: app)
                    case .resources(let tab): ResourcesView(tab: tab)
                    }
                }
                .sheet(item: $nav.sheet) { sheet in
                    switch sheet {
                    case .createFamily: CreateFamilySheet()
                    case .family(let id): FamilySheet(accountID: id)
                    case .kept(let id): KeptSheet(moduleID: id)
                    }
                }
        }
        .environment(store)
        .environment(nav)
        .environment(tunnel)
        .task {
            store.bind(hub)
            #if DEBUG
            await AdminLaunch.seed(hub)
            #endif
            await store.refreshAll()
            await tunnel.load()
            #if DEBUG
            if !launched {
                launched = true
                AdminLaunch.apply(to: nav)
            }
            #endif
        }
        .onHubRefresh {
            await store.refreshAll()
            await tunnel.load()
        }
        // Back from «Туннель хаба»: its row shows what the page left.
        .onChange(of: nav.path) { _, now in if now.isEmpty { Task { await tunnel.load() } } }
        .onChange(of: app.opensInstall, initial: true) { _, wanted in
            // Services' empty list sends the administrator here to install the first module.
            guard wanted else { return }
            app.opensInstall = false
            nav.path = [.deploy(DeployStart())]
        }
        .task {
            // Alerts and modules every 60 s while the tab is up (IA §1.3).
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard scenePhase == .active else { continue }
                await store.refreshModules()
                await store.refreshAlerts()
            }
        }
    }
}

/// A1: the families, the modules, the kept data and the system rows.
struct AdminHome: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(AdminStore.self) private var store
    @Environment(AdminNav.self) private var nav
    @Environment(TunnelModel.self) private var tunnel

    @Environment(AppModel.self) private var app

    /// G6: the hub says this person is not its administrator (a role lost while the tab was open).
    private var noAccess: Bool {
        (store.modulesError as? HubError)?.code == .forbidden && store.modules == nil
    }

    var body: some View {
        Group {
            if noAccess {
                NoAccessView { app.tab = .services }
            } else {
                list
            }
        }
    }

    private var list: some View {
        List {
            familiesSection
            modulesSection
            keptSection
            systemSection
        }
        .refreshable {
            await store.refreshAll()
            await ModuleIconStore.for(hub).loadList(force: true)
        }
    }

    // MARK: Семьи

    private var familiesSection: some View {
        Section {
            if let accounts = store.accounts {
                ForEach(accounts) { account in
                    Button { nav.sheet = .family(account.id) } label: {
                        AdaptiveHStack(spacing: 12) {
                            IconTile(symbol: "person.2.fill", color: Color(tile: TilePalette.color(for: account.id)), size: 30)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: account.name).foregroundStyle(Color.primary)
                                Text(verbatim: Self.facts(account)).font(.subheadline).foregroundStyle(Color.secondary)
                                    .readableLineLimit(2)
                            }
                        }
                    }
                    .accessibilityElement(children: .combine)
                }
            } else if let error = store.accountsError {
                CompactError(error: error) { Task { await store.refreshAccounts() } }
            } else {
                PlaceholderRows()
            }
            Button { nav.sheet = .createFamily } label: {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "plus", color: Color(tile: .blue), size: 30)
                    Text(L.Admin.familyCreate)
                }
            }
        } header: {
            Text(L.Admin.families)
        } footer: {
            Text(L.Admin.familiesFooter)
        }
    }

    /// «n человек · n сервисов · с {{date}}».
    static func facts(_ account: AdminAccount) -> String {
        [String(localized: L.Admin.familyPeople(account.members)),
         String(localized: L.Admin.familyServices(account.modules)),
         String(localized: L.Admin.familySince(AppFormat.day(account.createdAt)))].joined(separator: " · ")
    }

    // MARK: Модули

    private var modulesSection: some View {
        Section {
            if let modules = store.modules {
                if modules.isEmpty {
                    ContentUnavailableView {
                        Label { Text(L.Admin.modulesEmptyTitle) } icon: { Image(systemName: "square.grid.2x2") }
                    } description: {
                        Text(L.Admin.modulesEmptyText)
                    } actions: {
                        Button { nav.path.append(.deploy(DeployStart())) } label: { Text(L.Admin.modulesInstall) }
                            .accentFilledButton()
                    }
                    .listRowBackground(Color.clear)
                } else {
                    ForEach(modules) { module in
                        NavigationLink(value: AdminRoute.module(module.id)) {
                            ModuleRow(module: module, alerts: store.alerts(of: module.id))
                        }
                    }
                    NavigationLink(value: AdminRoute.deploy(DeployStart())) {
                        HStack(spacing: 12) {
                            Image(systemName: "plus")
                                .font(.title3.weight(.semibold))
                                .frame(width: 44, height: 44)
                                .background(Color.accentColor.opacity(0.14), in: .rect(cornerRadius: 10, style: .continuous))
                            Text(L.Admin.modulesInstall).foregroundStyle(Color.accentColor)
                        }
                    }
                }
            } else if let error = store.modulesError {
                CompactError(error: error) { Task { await store.refreshModules() } }
            } else {
                PlaceholderRows()
            }
        } header: {
            Text(L.Admin.modules)
        }
    }

    // MARK: Не установлены, данные сохранены

    @ViewBuilder private var keptSection: some View {
        if !store.kept.isEmpty {
            Section {
                ForEach(store.kept) { kept in
                    Button { nav.sheet = .kept(kept.id) } label: {
                        AdaptiveHStack(spacing: 12) {
                            ModuleTileView(id: kept.id, size: .list)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: kept.id).font(.body.monospaced()).foregroundStyle(Color.primary)
                                DotSubtitle(color: .orange, text: String(localized: L.Admin.keptRow(kept.keptIn)))
                                    .font(.subheadline).foregroundStyle(Color.secondary)
                            }
                        }
                    }
                    .accessibilityElement(children: .combine)
                }
            } header: {
                Text(L.Admin.kept)
            } footer: {
                Text(L.Admin.keptFooter)
            }
        }
    }

    // MARK: Система

    private var systemSection: some View {
        Section {
            NavigationLink(value: AdminRoute.alerts) {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "bell.fill", color: .red)
                    Text(L.Admin.alertsTitle)
                    Spacer()
                    if let count = store.alerts?.count, count > 0 {
                        HStack(spacing: 6) {
                            Circle().fill(Color.red).frame(width: 8, height: 8).accessibilityHidden(true)
                            Text(verbatim: "\(count)").monospacedDigit().foregroundStyle(Color.secondary)
                        }
                    }
                }
            }
            // «Ресурсы», once the hub answered it has the page (an older hub answers 404: no row).
            if store.resourcesOffered == true {
                NavigationLink(value: AdminRoute.resources(.overview)) {
                    ResourcesEntryRow(hub: store.resources, alerts: store.resourceAlerts.count)
                }
                .accessibilityIdentifier("admin.resources")
            }
            NavigationLink(value: AdminRoute.allowlist) {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "checklist", color: Color(tile: .green))
                    Text(L.Admin.allowlistTitle)
                    Spacer()
                    if let count = store.allowlist?.patterns.count {
                        Text(verbatim: "\(count)").monospacedDigit().foregroundStyle(Color.secondary)
                    }
                }
            }
            // The hub's tunnel, once the hub answered it (a hub without tunnels answers 404: no row).
            if !tunnel.unsupported, tunnel.state != nil {
                NavigationLink(value: AdminRoute.tunnel) {
                    TunnelEntryRow(scope: .hub, state: tunnel.state)
                }
            }
            NavigationLink(value: AdminRoute.audit) {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "clock.arrow.circlepath", color: Color(tile: .teal))
                    Text(L.Family.auditHubTitle)
                }
            }
        } header: {
            Text(L.Admin.system)
        }
    }
}

/// A module in the list: tile, name, and under it a dot with the alert words or the state, the version and the
/// number of families that have it on.
struct ModuleRow: View {
    let module: AdminModule
    let alerts: ModuleAlerts

    var body: some View {
        AdaptiveHStack(spacing: 12) {
            ModuleTileView(id: module.id, size: .list)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: module.shownName)
                DotSubtitle(color: alertWords == nil ? module.state.tone : .red, text: subtitle)
                    .font(.subheadline).foregroundStyle(Color.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }

    /// The web's red-dot rule: an alert wins over the state.
    private var alertWords: String? {
        if alerts.whole != nil { return String(localized: L.Admin.moduleDown) }
        if !alerts.accounts.isEmpty { return String(localized: L.Admin.moduleAlerts(alerts.accounts.count)) }
        return nil
    }

    private var subtitle: String {
        [alertWords ?? String(localized: module.state.words), "v\(module.version)",
         String(localized: L.Admin.moduleEnabledIn(module.enabledIn))].joined(separator: " · ")
    }
}

/// «Ресурсы» in «Система»: the gauge on indigo, the hub's memory and CPU at the trailing edge, and a red dot with the
/// count of resource alerts.
struct ResourcesEntryRow: View {
    let hub: HubResources?
    let alerts: Int

    var body: some View {
        AdaptiveHStack(spacing: 12) {
            IconTile(symbol: "gauge.with.needle", color: Color(tile: .indigo))
            Text(L.Res.title)
            Spacer()
            HStack(spacing: 6) {
                if alerts > 0 {
                    Circle().fill(Color.red).frame(width: 8, height: 8).accessibilityHidden(true)
                    Text(verbatim: "\(alerts)").foregroundStyle(Color.secondary)
                }
                if let hub {
                    if alerts > 0 { Text(verbatim: "·").foregroundStyle(Color.secondary).accessibilityHidden(true) }
                    Text(verbatim: "\(ResFormat.mem(hub.mem)) · \(ResFormat.cpu(hub.cpu))").foregroundStyle(Color.secondary)
                }
            }
            .monospacedDigit()
        }
    }
}
