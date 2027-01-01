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

/// The sheets of the stack. They hang on it, not on a page that may go away with its module, and each has its own copy of
/// what it shows.
enum AdminSheet: Identifiable, Hashable {
    /// A2.
    case createFamily
    /// A3.
    case family(AdminAccount)
    /// A4, by module id.
    case kept(String)
    /// A9.
    case remove(AdminModule)
    /// A7.
    case visibility(AdminModule)
    /// A8.
    case secrets(AdminModule)
    /// WA2: how many sessions of the module run at once.
    case sessionLimit(String, AdminWorkers)
    /// A10: what a module's action started.
    case job(JobRun)
    /// A11.
    case telegram(TelegramSettings)

    var id: Self { self }
}

/// The stack, its sheet, and the module actions that go from a question over a job to another page.
@Observable
@MainActor
final class AdminNav {
    let store: AdminStore
    var path: [AdminRoute] = []
    var sheet: AdminSheet?
    /// An action's error, for `errorAlert`.
    var error: (any Error)?
    /// The action that waits for the hub to take it, from the tap to its job's sheet, and its module: one at a time.
    private(set) var starting: (kind: JobKind, moduleID: String)?

    init(store: AdminStore) { self.store = store }

    /// The row of this action spins.
    func starts(_ kind: JobKind, on id: String) -> Bool { starting?.kind == kind && starting?.moduleID == id }

    /// Replaces the page on top (a finished install gives way to the module it made).
    func replaceTop(with route: AdminRoute) {
        if !path.isEmpty { path.removeLast() }
        // Coming back to a module that is already below it: just go back to it.
        if path.last == route { return }
        path.append(route)
    }

    func popToRoot() { path.removeAll() }

    /// A6: starts, stops or rolls back a module, with its job in the sheet.
    func run(_ action: AdminStore.Action, _ module: AdminModule) async {
        guard starting == nil else { return }
        let kind: JobKind = switch action {
        case .start: .start
        case .stop: .stop
        case .rollback: .rollback
        }
        starting = (kind, module.id)
        defer { starting = nil }
        do {
            let started = try await store.run(action, on: module)
            sheet = .job(JobRun(job: started, kind: kind, moduleID: module.id, moduleName: module.shownName))
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    /// A9: removes a module, with its job in the sheet when there is something to do.
    func remove(_ module: AdminModule, wipe: Bool) async {
        guard starting == nil else { return }
        starting = (.remove, module.id)
        defer { starting = nil }
        do {
            if let started = try await store.remove(module, wipe: wipe) {
                sheet = .job(JobRun(job: started, kind: .remove, moduleID: module.id, moduleName: module.shownName))
            } else {
                starting = nil
                await removed(module.id)
            }
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    /// The module is gone: its page and the job's sheet close first, then the lists follow.
    func removed(_ id: String) async {
        sheet = nil
        popToRoot()
        await store.jobEnded(on: id)
    }
}

/// The Управление tab's root (A1, the superadmin only).
struct AdminTab: View {
    @Environment(ActiveHub.self) private var hub

    var body: some View {
        AdminTabStack(hub: hub)
    }
}

/// The tab's stack.
private struct AdminTabStack: View {
    let hub: ActiveHub
    @Environment(AppModel.self) private var app
    @State private var store: AdminStore
    @State private var nav: AdminNav
    @State private var launched = false
    /// This stack, for `OpenScreen`.
    @State private var stack = UUID()

    init(hub: ActiveHub) {
        self.hub = hub
        let store = AdminStore(hub: hub)
        _store = State(initialValue: store)
        _nav = State(initialValue: AdminNav(store: store))
    }

    var body: some View {
        @Bindable var nav = nav
        NavigationStack(path: $nav.path) {
            AdminHome()
                .navigationTitle(Text(L.tabAdmin))
                .toolbar { DemoBadgeItem() }
                .navigationDestination(for: AdminRoute.self) { route in
                    switch route {
                    case .module(let id): ModuleView(id: id, hub: hub, app: app)
                    case .deploy(let start): DeployView(start: start, store: store)
                    case .alerts: AlertsView()
                    case .allowlist: AllowlistView()
                    case .audit: AuditView(hub: hub, scope: .hub)
                    case .tunnel: TunnelPage(scope: .hub, hub: hub, app: app)
                    case .resources(let tab): ResourcesView(tab: tab)
                    }
                }
        }
        .sheet(item: $nav.sheet) { sheet in
            switch sheet {
            case .createFamily: CreateFamilySheet()
            case .family(let account): FamilySheet(opened: account)
            case .kept(let id): KeptSheet(moduleID: id)
            case .remove(let module): RemoveSheet(module: module) { wipe in Task { await nav.remove(module, wipe: wipe) } }
            case .visibility(let module): VisibilitySheet(module: module)
            case .secrets(let module): SecretsSheet(module: module)
            case .sessionLimit(let id, let workers): WorkersLimitSheet(moduleID: id, workers: workers)
            case .job(let run): JobSheet(run: run)
            case .telegram(let settings): TelegramSheet(settings: settings)
            }
        }
        .errorAlert($nav.error)
        .environment(store)
        .environment(nav)
        .environment(\.openScreen, OpenScreen(stack: stack) { if let route = $0 as? AdminRoute { nav.path.append(route) } })
        #if DEBUG
        .task {
            guard !launched else { return }
            await AdminLaunch.seed(hub)
            await store.refresh()
            launched = true
            AdminLaunch.apply(to: nav)
        }
        #endif
        .onChange(of: app.opensInstall, initial: true) { _, wanted in
            // Services' empty list sends the administrator here to install the first module.
            guard wanted else { return }
            app.opensInstall = false
            nav.path = [.deploy(DeployStart())]
        }
    }
}

/// A1: the families, the modules, the kept data and the system rows. The modules, the alerts and the tab's badge are read
/// again every 60 s by the shell (`Screen.bar`): the same values, for both.
struct AdminHome: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(AdminStore.self) private var store
    @Environment(AdminNav.self) private var nav
    @Environment(AppModel.self) private var app

    /// G6: the hub says this person is not its administrator (a role lost while the tab was open).
    private var noAccess: Bool { (hub.data.failure(.adminModules) as? HubError)?.code == .forbidden }

    var body: some View {
        WholeScreen(screen: .admin) { phase in
            List {
                switch phase {
                case .blank: EmptyView()
                case .bars: bars
                case .whole:
                    if noAccess {
                        NoAccessView { app.tab = .services }
                            .frame(maxWidth: .infinity)
                            .listRowBackground(Color.clear)
                    } else {
                        familiesSection
                        modulesSection
                        keptSection
                        systemSection
                    }
                }
            }
        }
    }

    /// The tab's shape: two families and «create», the modules, the system rows.
    @ViewBuilder private var bars: some View {
        Section {
            BarRows(count: 2, lines: 2)
            BarRows(count: 1, seed: 2)
        } header: { BarHeader() }
        Section { BarRows(count: 5, tile: TileSize.list.side, lines: 2, seed: 1) } header: { BarHeader(seed: 1) }
        Section { BarRows(count: 5, ends: true, seed: 3) } header: { BarHeader(seed: 2) }
    }

    // MARK: Семьи

    private var familiesSection: some View {
        Section {
            if let accounts = store.accounts {
                ForEach(accounts) { account in
                    Button { nav.sheet = .family(account) } label: {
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
            } else if let error = hub.data.failure(.adminAccounts) {
                CompactError(error: error) { Task { await store.refresh() } }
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
                        ScreenLink(AdminRoute.module(module.id), screen: .adminModule(module.id)) {
                            ModuleRow(module: module, alerts: store.alerts(of: module.id))
                        }
                    }
                    ScreenLink(AdminRoute.deploy(DeployStart()), screen: nil) {
                        HStack(spacing: 12) {
                            Image(systemName: "plus")
                                .font(.title3.weight(.semibold))
                                .frame(width: 44, height: 44)
                                .background(Color.accentColor.opacity(0.14), in: .rect(cornerRadius: 10, style: .continuous))
                            Text(L.Admin.modulesInstall).foregroundStyle(Color.accentColor)
                        }
                    }
                }
            } else if let error = hub.data.failure(.adminModules) {
                CompactError(error: error) { Task { await store.refresh() } }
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
            ScreenLink(AdminRoute.alerts, screen: .alerts) {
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
            // «Ресурсы», on a hub that has the page (an older hub answers 404: no row).
            if let resources = store.resources {
                ScreenLink(AdminRoute.resources(.overview), screen: .resources) {
                    ResourcesEntryRow(hub: resources, alerts: store.resourceAlerts.count)
                }
                .accessibilityIdentifier("admin.resources")
            }
            ScreenLink(AdminRoute.allowlist, screen: .allowlist) {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "checklist", color: Color(tile: .green))
                    Text(L.Admin.allowlistTitle)
                    Spacer()
                    if let count = store.allowlist?.patterns.count {
                        Text(verbatim: "\(count)").monospacedDigit().foregroundStyle(Color.secondary)
                    }
                }
            }
            // The hub's tunnel (a hub without tunnels answers 404: no row).
            if let phase = hub.data[.tunnelPhase(.hub)] {
                ScreenLink(AdminRoute.tunnel, screen: .tunnel(.hub)) {
                    TunnelEntryRow(scope: .hub, phase: phase)
                }
            }
            ScreenLink(AdminRoute.audit, screen: .audit(hub: true)) {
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
    let hub: ResourcesGlance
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
                if let mem = hub.mem, let cpu = hub.cpu {
                    if alerts > 0 { Text(verbatim: "·").foregroundStyle(Color.secondary).accessibilityHidden(true) }
                    Text(verbatim: "\(ResFormat.mem(mem)) · \(ResFormat.cpu(cpu))").foregroundStyle(Color.secondary)
                }
            }
            .monospacedDigit()
        }
    }
}
