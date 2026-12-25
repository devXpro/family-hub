import HubKit
import SwiftUI

// «Ресурсы» (DESIGN.md §8.7; the owner's picks: look A «Хранилище», navigation N1a): four sections, «Обзор · Модули ·
// Диск · Семьи», switched by a sub-tab bar right above the app's tab bar. Обзор: the server's memory, CPU and disk as
// thick stacked bars split by module, and the whole hub. Модули: the modules by memory, each opening in place into its
// containers against their own limits, then the hub's core. Диск and Семьи: ResourcesDisk.swift. The live sections
// read every 2 s while they show and the app is in front; the disk is read on open and every 60 s.

struct ResourcesView: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(AdminStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @State private var model: ResourcesModel
    @State private var cleaning: CleanSheetItem?

    init(tab: ResTab = .overview) {
        _model = State(initialValue: ResourcesModel(tab: tab))
    }

    var body: some View {
        @Bindable var model = model
        content
            .id(model.tab)
            .navigationTitle(Text(L.Res.title))
            .navigationBarTitleDisplayMode(.large)
            .safeAreaInset(edge: .bottom, spacing: 0) { ResSubTabBar(selection: $model.tab) }
            .task(id: model.tab) {
                model.bind(hub)
                model.onResources = { [weak store] in store?.noteResources($0) }
                await model.poll { [scenePhase] in scenePhase == .active }
            }
            .refreshable {
                if model.tab.isLive { await model.refreshResources() }
                if model.tab != .modules { await model.refreshDisk() }
            }
            .sheet(item: $cleaning) { item in
                CleanSheet(disk: item.disk, job: item.job) { Task { await model.refreshDisk() } }
            }
            .debugOpen("clean") { if let disk = model.disk { cleaning = CleanSheetItem(disk: disk, job: disk.clean.job) } }
    }

    @ViewBuilder private var content: some View {
        switch model.tab {
        case .overview, .modules:
            if let resources = model.resources {
                if model.tab == .overview {
                    ResOverview(resources: resources, disk: model.disk)
                } else {
                    ResModules(resources: resources)
                }
            } else {
                ResLoading(error: model.resourcesError) { Task { await model.refreshResources() } }
            }
        case .disk, .families:
            if let disk = model.disk {
                if model.tab == .disk {
                    ResDiskSection(disk: disk) { cleaning = CleanSheetItem(disk: disk, job: disk.clean.job) }
                } else {
                    ResFamiliesSection(disk: disk)
                }
            } else {
                ResLoading(error: model.diskError) { Task { await model.refreshDisk() } }
            }
        }
    }
}

/// The clean sheet's subject: the disk as it was asked, and a job that already runs.
struct CleanSheetItem: Identifiable {
    var disk: DiskUsage
    var job: String?
    var id: String { job ?? "new" }
}

/// Before the first answer: placeholder rows, or the error (the deployer's 503 in words of its own) with «Повторить».
private struct ResLoading: View {
    let error: (any Error)?
    let retry: () -> Void

    var body: some View {
        if let error {
            if ResourcesModel.isUnavailable(error) {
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
        } else {
            List { Section { PlaceholderRows(count: 4) } }
        }
    }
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

    var body: some View {
        let r = resources
        let name = { ResourcesModel.name($0, in: store) }
        let memory = ResBars.memory(r, name: name)
        let cpu = ResBars.cpu(r, name: name)
        List {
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
    @State private var open: Set<String> = []

    var body: some View {
        let r = resources
        let modules = r.modules.sorted { $0.mem > $1.mem }
        let top = Double(modules.map(\.mem).max() ?? 1)
        let ids = modules.map(\.moduleID)
        let now = r.sampledAt ?? .now
        List {
            Section { ResLiveLine(resources: r) }
            if !modules.isEmpty {
                Section {
                    ForEach(modules) { group in
                        ResModuleRow(group: group, name: ResourcesModel.name(group.moduleID, in: store),
                                     color: ResPalette.color(of: group.moduleID, among: ids),
                                     share: top > 0 ? Double(group.mem) / top : 0, open: open.contains(group.moduleID)) {
                            withAnimation(.snappy) {
                                if open.contains(group.moduleID) { open.remove(group.moduleID) } else { open.insert(group.moduleID) }
                            }
                        }
                        if open.contains(group.moduleID) {
                            ForEach(group.containers) { c in
                                ResContainerRow(container: c, now: now)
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
                    ForEach(core.containers) { c in ResContainerRow(container: c, now: now) }
                } header: {
                    HStack(spacing: 8) {
                        ResSwatch(fill: .solid(ResPalette.core))
                        Text(L.Res.coreHeader(ResFormat.mem(core.mem), ResFormat.cpu(core.cpu))).monospacedDigit()
                    }
                }
            }
        }
    }
}
