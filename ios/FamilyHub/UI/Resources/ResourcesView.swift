import HubKit
import SwiftUI

// «Ресурсы» (DESIGN.md §8.7; the owner's picks: look A «Хранилище», navigation N1a): four sections, «Обзор · Модули ·
// Диск · Семьи», switched by a sub-tab bar right above the app's tab bar. Обзор: the server's memory, CPU and disk as
// thick stacked bars split by module, and the whole hub. Модули: the modules by memory, each opening in place into its
// containers against their own limits, then the hub's core. Диск and Семьи: ResourcesDisk.swift. The page is one list:
// all four sections are known before it is drawn, and a sub-tab only changes its rows. The numbers of the live section on
// show are read every 2 s while the app is in front, everything every 60 s; what polls keeps its place (`RowKeeper`).

struct ResourcesView: View {
    @Environment(ActiveHub.self) private var hub
    @State private var tab: ResTab
    @State private var cleaning: CleanSheetItem?
    @State private var keeper = RowKeeper()
    /// The modules opened in place on «Модули» and on «Диск».
    @State private var open: Set<String> = []
    @State private var openOnDisk: Set<String> = []

    init(tab: ResTab = .overview) { _tab = State(initialValue: tab) }

    private var resources: ServerResources? { hub.data[.resources(history: tab == .modules)] }

    var body: some View {
        WholeScreen(screen: .resources, poll: .seconds(60),
                    live: tab.isLive ? LiveRead(screen: .resourcesNow(history: tab == .modules), every: .seconds(2)) : nil) { phase in
            List {
                switch phase {
                case .blank: EmptyView()
                case .bars: ResBarRows(tab: tab)
                case .whole: rows
                }
            }
        }
        .navigationTitle(Text(L.Res.title))
        .navigationBarTitleDisplayMode(.large)
        .safeAreaInset(edge: .bottom, spacing: 0) { ResSubTabBar(selection: $tab) }
        .sheet(item: $cleaning) { item in CleanSheet(disk: item.disk, hub: hub, job: item.job) }
        .debugOpen("clean") { if let disk = hub.data[.disk] { clean(disk) } }
    }

    private func clean(_ disk: DiskUsage) { cleaning = CleanSheetItem(disk: disk, job: disk.clean.job) }

    @ViewBuilder private var rows: some View {
        switch tab {
        case .overview:
            if let resources { ResOverview(resources: resources, disk: hub.data[.disk], keeper: keeper) } else { failure }
        case .modules:
            if let resources { ResModules(resources: resources, keeper: keeper, open: $open) } else { failure }
        case .disk:
            if let disk = hub.data[.disk] {
                ResDiskSection(disk: disk, open: $openOnDisk) { clean(disk) }
            } else {
                failure
            }
        case .families:
            if let disk = hub.data[.disk] { ResFamiliesSection(disk: disk, keeper: keeper) } else { failure }
        }
    }

    /// Why the section has nothing to show: the deployer's 503 in words of its own, or the error, with «Повторить».
    @ViewBuilder private var failure: some View {
        let error = tab.isLive ? hub.data.failure(.resources(history: tab == .modules)) : hub.data.failure(.disk)
        if let error {
            let retry = { _ = Task { await hub.data.refresh(.resources, maxAge: .zero) } }
            Group {
                if Self.isUnavailable(error) {
                    ContentUnavailableView {
                        Label { Text(L.Res.unavailableTitle) } icon: { Image(systemName: "shippingbox") }
                    } description: {
                        Text(L.Res.unavailableText)
                    } actions: {
                        Button(action: retry) { Text(L.retry) }.buttonStyle(.glass)
                    }
                } else {
                    ErrorStateView(error: error, retry: retry)
                }
            }
            .frame(maxWidth: .infinity)
            .listRowBackground(Color.clear)
        }
    }

    /// The hub answered that its deployer is down (`503 deployer_unavailable`).
    static func isUnavailable(_ error: any Error) -> Bool {
        guard let error = error as? HubError else { return false }
        return error.status == 503 || error.code == HubErrorCode(wire: "deployer_unavailable")
    }
}

/// The page's still bars, in the shape of the section it opens on.
private struct ResBarRows: View {
    let tab: ResTab

    var body: some View {
        Section {
            SkeletonBar(width: 230)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 0, leading: 20, bottom: 0, trailing: 20))
        }
        switch tab {
        case .overview:
            Section {
                VStack(alignment: .leading, spacing: 20) {
                    SkeletonBar(width: 92, height: 16)
                    meter(0)
                    meter(1)
                    meter(2, tall: false)
                    SkeletonBar(width: 250)
                    SkeletonBar(width: 160, height: 16)
                }
                .padding(.vertical, 8)
            }
        case .modules:
            Section { BarRows(count: 6, tile: TileSize.list.side, lines: 2, ends: true) } header: { BarHeader() }
        case .disk:
            Section { meter(0).padding(.vertical, 6) }
            Section { BarRows(count: 1, lines: 2) }
            Section { BarRows(count: 6, tile: 12, ends: true, seed: 1) }
        case .families:
            Section { BarRows(count: 4, lines: 2, ends: true) } header: { BarHeader() }
        }
    }

    private func meter(_ seed: Int, tall: Bool = true) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            SkeletonBar(width: SkeletonWidths.header(seed))
            if tall { SkeletonBar(width: 140, height: 24) }
            RoundedRectangle(cornerRadius: 5, style: .continuous).fill(Color(.systemFill)).frame(height: tall ? 26 : 14)
        }
    }
}

/// The clean sheet's subject: the disk as it was asked, and a job that already runs.
struct CleanSheetItem: Identifiable {
    var disk: DiskUsage
    var job: String?
    var id: String { job ?? "new" }
}

// MARK: N1a: the sub-tab bar

/// A second, smaller tab bar right above the app's own, on the material with a hairline: an icon and a word each, the
/// selected one in the accent with a 3 pt mark at its top.
struct ResSubTabBar: View {
    @Binding var selection: ResTab

    var body: some View {
        HStack(spacing: 0) {
            ForEach(ResTab.allCases, id: \.self) { tab in
                let on = tab == selection
                Button {
                    selection = tab
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: tab.symbol).font(.system(size: 15, weight: .semibold))
                        Text(tab.title).font(.subheadline.weight(.semibold)).lineLimit(1).minimumScaleFactor(0.7)
                    }
                    .foregroundStyle(on ? Color.accentColor : Color.secondary)
                    .frame(maxWidth: .infinity, minHeight: 46)
                    .overlay(alignment: .top) {
                        if on {
                            UnevenRoundedRectangle(bottomLeadingRadius: 3, bottomTrailingRadius: 3)
                                .fill(Color.accentColor)
                                .frame(height: 3)
                                .padding(.horizontal, 12)
                        }
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(on ? [.isSelected] : [])
                .accessibilityIdentifier("res.tab.\(tab.rawValue)")
            }
        }
        .padding(.horizontal, 8)
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .background(.bar)
        .overlay(alignment: .top) { Divider() }
        .overlay(alignment: .bottom) { Divider() }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(Text(L.Res.tabsLabel))
    }
}

/// «Сейчас · 12:30:07 · обновляется каждые 2 с», with the live dot.
private struct ResLiveLine: View {
    let resources: ServerResources

    var body: some View {
        HStack(spacing: 8) {
            Circle().fill(Color.green).frame(width: 10, height: 10).accessibilityHidden(true)
            Text(L.Res.live(ResFormat.clock(resources.sampledAt), max(1, resources.intervalS)))
                .font(.subheadline).foregroundStyle(.secondary).monospacedDigit()
        }
        .listRowBackground(Color.clear)
        .listRowInsets(EdgeInsets(top: 0, leading: 20, bottom: 0, trailing: 20))
    }
}

// MARK: Обзор

private struct ResOverview: View {
    @Environment(AdminStore.self) private var store
    let resources: ServerResources
    let disk: DiskUsage?
    let keeper: RowKeeper

    var body: some View {
        let r = resources
        let name = { store.shownName(of: $0) }
        let memory = ResBars.memory(r, keeper: keeper, name: name)
        let cpu = ResBars.cpu(r, keeper: keeper, name: name)
        Section { ResLiveLine(resources: r) }
        Section {
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .firstTextBaseline) {
                    Text(L.Res.server).font(.title3.weight(.semibold))
                    Spacer(minLength: 8)
                    Text(L.Res.serverFacts(r.host.cpus, ResFormat.mem(r.host.memTotal)))
                        .font(.subheadline).foregroundStyle(.secondary).monospacedDigit()
                }
                ResMeter(title: L.Res.memory, big: ResFormat.mem(r.host.memUsed),
                         of: String(localized: L.Res.of(ResFormat.mem(r.host.memTotal))),
                         free: String(localized: L.Res.free(ResFormat.mem(r.host.memFree))), parts: memory,
                         shown: { ResFormat.mem(Int($0)) })
                ResMeter(title: L.Res.cpu, big: ResFormat.cpu(r.host.cpu),
                         of: String(localized: L.Res.ofCores(r.host.cpus)),
                         free: String(localized: L.Res.free(ResFormat.cpu(max(0, 100 - r.host.cpu)))), parts: cpu,
                         shown: { ResFormat.cpu($0) })
                if let disk { ResDiskMini(disk: disk) }
                ResLegend(parts: ResBars.legend(memory: memory, cpu: cpu))
                Divider()
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L.Res.hubWhole).font(.headline)
                        Text(L.Res.containers(r.hub.containers)).font(.footnote).foregroundStyle(.secondary)
                    }
                    Spacer(minLength: 8)
                    VStack(alignment: .trailing, spacing: 2) {
                        Text(verbatim: "\(ResFormat.mem(r.hub.mem)) · \(ResFormat.cpu(r.hub.cpu))")
                            .font(.title3.weight(.bold))
                        if let disk {
                            Text(L.Res.onDisk(ResFormat.mem(disk.hub.total))).font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                    .monospacedDigit()
                    .multilineTextAlignment(.trailing)
                }
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("res.hub.whole")
            }
            .padding(.vertical, 8)
        }
    }
}

/// The overview's compact disk bar: the hub, the rest of the server, the reserve (hatched), free.
private struct ResDiskMini: View {
    let disk: DiskUsage

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(L.Res.tabDisk).font(.headline)
                Text(verbatim: ResFormat.mem(disk.disk.used)).fontWeight(.semibold)
                Text(L.Res.of(ResFormat.mem(disk.disk.total))).font(.subheadline).foregroundStyle(.secondary)
                Spacer(minLength: 8)
                Text(L.Res.free(ResFormat.mem(disk.disk.free))).font(.subheadline).foregroundStyle(.secondary)
            }
            .monospacedDigit()
            .lineLimit(1)
            .minimumScaleFactor(0.7)
            ResBar(label: String(localized: L.Res.tabDisk), parts: ResBars.diskMini(disk),
                   shown: { ResFormat.mem(Int($0)) }, height: 14, radius: 3)
        }
    }
}

// MARK: Модули

private struct ResModules: View {
    @Environment(AdminStore.self) private var store
    let resources: ServerResources
    let keeper: RowKeeper
    @Binding var open: Set<String>

    var body: some View {
        let r = resources
        let modules = keeper.order("modules", r.modules.sorted { $0.mem > $1.mem }, by: \.moduleID)
        let top = Double(modules.map(\.mem).max() ?? 1)
        let ids = modules.map(\.moduleID)
        let now = r.sampledAt ?? .now
        Section { ResLiveLine(resources: r) }
        if !modules.isEmpty {
            Section {
                ForEach(modules) { group in
                    ResModuleRow(group: group, name: store.shownName(of: group.moduleID),
                                 color: ResPalette.color(of: group.moduleID, among: ids),
                                 share: top > 0 ? Double(group.mem) / top : 0, open: open.contains(group.moduleID)) {
                        withAnimation(.snappy) {
                            if open.contains(group.moduleID) { open.remove(group.moduleID) } else { open.insert(group.moduleID) }
                        }
                    }
                    if open.contains(group.moduleID) {
                        ForEach(group.containers) { c in
                            ResContainerRow(container: c, keeper: keeper, now: now)
                                .listRowBackground(Color(uiColor: .tertiarySystemFill).opacity(0.4))
                        }
                    }
                }
            } header: {
                Text(L.Res.modulesHeader)
            } footer: {
                Text(L.Res.modulesFooter)
            }
        }
        if let core = r.core {
            Section {
                ForEach(core.containers) { c in ResContainerRow(container: c, keeper: keeper, now: now) }
            } header: {
                HStack(spacing: 8) {
                    ResSwatch(fill: .solid(ResPalette.core))
                    Text(L.Res.coreHeader(ResFormat.mem(core.mem), ResFormat.cpu(core.cpu))).monospacedDigit()
                }
            }
        }
    }
}
