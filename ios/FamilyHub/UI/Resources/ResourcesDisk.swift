import HubKit
import SwiftUI

// The disk sections of «Ресурсы», concept A (A-p-4 … A-p-7): the server's disk as one stacked bar by kind, what can
// be freed without touching a rollback («Освободить место» → the sheet → Face ID → the job → «Освобождено»), the hub on
// disk by kind, the modules on disk (image, database, files), the hub's core on disk, and the families from the
// modules' own reports.

/// «Диск · обновлено 5 мин назад».
private struct ResDiskLine: View {
    let disk: DiskUsage

    var body: some View {
        Text(L.Res.diskUpdated(ResFormat.ago(disk.measuredAt)))
            .font(.subheadline).foregroundStyle(.secondary)
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets(top: 0, leading: 20, bottom: 0, trailing: 20))
    }
}

struct ResDiskSection: View {
    @Environment(AdminStore.self) private var store
    let disk: DiskUsage
    let clean: () -> Void
    @State private var open: Set<String> = []

    var body: some View {
        let d = disk
        List {
            Section { ResDiskLine(disk: d) }
            Section {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(L.Res.used).font(.headline)
                        Spacer(minLength: 8)
                        Text(L.Res.free(ResFormat.mem(d.disk.free))).font(.subheadline).foregroundStyle(.secondary)
                    }
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(verbatim: ResFormat.mem(d.disk.used)).font(.system(size: 34, weight: .bold))
                        Text(L.Res.of(ResFormat.mem(d.disk.total))).font(.callout).foregroundStyle(.secondary)
                    }
                    ResBar(label: String(localized: L.Res.tabDisk), parts: ResBars.disk(d), shown: { ResFormat.mem(Int($0)) })
                        .padding(.top, 4)
                }
                .monospacedDigit()
                .padding(.vertical, 6)
            }
            Section { reclaimCard(d) }
            Section { hubLines(d) }
            if !d.modules.isEmpty {
                Section {
                    let top = Double(d.modules.map(\.total).max() ?? 1)
                    ForEach(d.modules) { m in moduleRows(m, share: top > 0 ? Double(m.total) / top : 0) }
                } header: {
                    Text(L.Res.modulesOnDisk)
                } footer: {
                    Text(L.Res.modulesOnDiskFooter)
                }
            }
            if !d.core.isEmpty {
                Section {
                    ForEach(Array(d.core.enumerated()), id: \.offset) { _, entry in coreRow(entry, d) }
                } header: {
                    Text(L.Res.coreOnDisk(ResFormat.mem(d.core.reduce(0) { $0 + $1.bytes }))).monospacedDigit()
                }
            }
        }
    }

    // MARK: Можно освободить

    @ViewBuilder private func reclaimCard(_ d: DiskUsage) -> some View {
        switch ResDisk.card(d) {
        case .reclaim(let total):
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top, spacing: 12) {
                    IconTile(symbol: "sparkles", color: Color(tile: .blue))
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L.Res.reclaimTitle(ResFormat.approx(total))).font(.headline)
                        Text(L.Res.reclaimText).font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                Button(action: clean) { Text(L.Res.reclaimButton).fontWeight(.semibold) }
                    .buttonStyle(.glass)
                    .tint(.accentColor)
                    .padding(.leading, 42)
                    .accessibilityIdentifier("res.reclaim")
            }
            .padding(.vertical, 4)
        case .running:
            HStack(spacing: 12) {
                ProgressView().frame(width: 30)
                Text(L.Res.cleaningTitle).font(.headline)
                Spacer(minLength: 8)
                Button(action: clean) { Text(L.Res.cleaningShow) }.buttonStyle(.glass)
                    .accessibilityIdentifier("res.cleaning.show")
            }
        case .cleaned(let freed, let at):
            HStack(spacing: 12) {
                IconTile(symbol: "checkmark", color: Color(tile: .green))
                VStack(alignment: .leading, spacing: 2) {
                    Text(L.Res.cleanedTitle(ResFormat.mem(freed))).font(.headline).monospacedDigit()
                    Text(L.Res.cleanedText(ResFormat.ago(at))).font(.subheadline).foregroundStyle(.secondary)
                }
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("res.cleaned")
        case .nothing:
            HStack(spacing: 12) {
                IconTile(symbol: "checkmark", color: Color(tile: .green))
                VStack(alignment: .leading, spacing: 2) {
                    Text(L.Res.reclaimNothing).font(.headline)
                    Text(L.Res.reclaimNothingText).font(.subheadline).foregroundStyle(.secondary)
                }
            }
            .accessibilityElement(children: .combine)
        }
    }

    // MARK: Хаб целиком

    @ViewBuilder private func hubLines(_ d: DiskUsage) -> some View {
        let dangling = ResDisk.bytes(d, .imagesDangling)
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L.Res.hubWhole).font(.headline)
                Spacer(minLength: 8)
                Text(verbatim: ResFormat.mem(d.hub.total)).font(.title3.weight(.bold))
            }
            line(.solid(ResPalette.kind(.buildCache)), String(localized: L.Res.kindBuildCache), d.hub.buildCache, indent: true,
                 sub: String(localized: L.Res.kindBuildCacheSub(ResFormat.mem(ResDisk.bytes(d, .buildCache)),
                                                                ResFormat.mem(ResDisk.bytes(d, .builderCache)))))
            line(.solid(ResPalette.kind(.images)), String(localized: L.Res.kindImages), d.hub.images, indent: true,
                 sub: dangling > 0 ? String(localized: L.Res.kindImagesSubDangling(ResFormat.mem(dangling)))
                     : String(localized: L.Res.kindImagesSub))
            line(.solid(ResPalette.kind(.data)), String(localized: L.Res.kindData), d.hub.data, indent: true,
                 sub: String(localized: L.Res.kindDataSub(ResFormat.mem(ResDisk.modulesData(d)),
                                                          ResFormat.mem(ResDisk.bytes(d, .dataHub)))))
            if d.hub.files > 0 {
                line(.solid(ResPalette.kind(.files)), String(localized: L.Res.kindFiles), d.hub.files, indent: true)
            }
            line(.solid(ResPalette.other), String(localized: L.Res.otherOnServer), d.other)
            line(.hatched, String(localized: L.Res.reserve), d.disk.reserved)
            line(.solid(ResPalette.free), String(localized: L.Res.freeLegend), d.disk.free, ring: true)
        }
        .monospacedDigit()
        .padding(.vertical, 6)
    }

    private func line(_ fill: BarPart.Fill, _ name: String, _ bytes: Int, indent: Bool = false, sub: String? = nil,
                      ring: Bool = false) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            ResSwatch(fill: fill, ring: ring)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: name)
                if let sub { Text(verbatim: sub).font(.footnote).foregroundStyle(.secondary) }
            }
            Spacer(minLength: 8)
            Text(verbatim: ResFormat.mem(bytes)).fontWeight(.semibold)
        }
        .padding(.leading, indent ? 12 : 0)
        .accessibilityElement(children: .combine)
    }

    // MARK: Модули на диске

    @ViewBuilder private func moduleRows(_ m: ModuleDisk, share: Double) -> some View {
        let isOpen = open.contains(m.id)
        let summary = [String(localized: L.Res.diskImageShort(ResFormat.mem(m.image))),
                       m.db > 0 ? String(localized: L.Res.diskDBShort(ResFormat.mem(m.db))) : nil,
                       m.files > 0 ? String(localized: L.Res.diskFilesShort(ResFormat.mem(m.files))) : nil]
            .compactMap { $0 }.joined(separator: " · ")
        Button {
            withAnimation(.snappy) { if isOpen { open.remove(m.id) } else { open.insert(m.id) } }
        } label: {
            HStack(spacing: 12) {
                ModuleTileView(id: m.id, size: .list)
                VStack(alignment: .leading, spacing: 3) {
                    Text(verbatim: ResourcesModel.name(m.id, in: store)).foregroundStyle(Color.primary).lineLimit(1)
                    Text(verbatim: summary).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                    GeometryReader { geo in
                        let width = max(8, geo.size.width * min(1, share))
                        HStack(spacing: 2) {
                            Capsule().fill(ResPalette.kind(.images))
                                .frame(width: max(3, (width - 2) * Double(m.image) / Double(max(1, m.total))))
                            if m.db + m.files > 0 { Capsule().fill(ResPalette.kind(.data)) }
                        }
                        .frame(width: width)
                    }
                    .frame(height: 6)
                    .padding(.top, 3)
                    .accessibilityHidden(true)
                }
                Text(verbatim: ResFormat.mem(m.total)).fontWeight(.semibold).foregroundStyle(Color.primary)
                Image(systemName: "chevron.down")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Color.secondary.opacity(0.6))
                    .rotationEffect(.degrees(isOpen ? 180 : 0))
                    .accessibilityHidden(true)
            }
            .monospacedDigit()
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        if isOpen {
            Group {
                part(ResPalette.kind(.images), String(localized: L.Res.diskImage), m.image, sub: String(localized: L.Res.diskImageSub))
                if m.db > 0 { part(ResPalette.kind(.data), String(localized: L.Res.roleDB), m.db) }
                if m.files > 0 { part(ResPalette.kind(.data), String(localized: L.Res.kindFiles), m.files) }
            }
            .listRowBackground(Color(uiColor: .tertiarySystemFill).opacity(0.4))
        }
    }

    private func part(_ color: Color, _ name: String, _ bytes: Int, sub: String? = nil) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            ResSwatch(fill: .solid(color))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: name)
                if let sub { Text(verbatim: sub).font(.footnote).foregroundStyle(.secondary) }
            }
            Spacer(minLength: 8)
            Text(verbatim: ResFormat.mem(bytes)).fontWeight(.semibold).monospacedDigit()
        }
        .padding(.leading, 42)
        .accessibilityElement(children: .combine)
    }

    // MARK: Ядро хаба на диске

    private func coreRow(_ entry: DiskItem, _ d: DiskUsage) -> some View {
        let item = ResourceItem(wire: entry.item)
        let reclaim = ResDisk.reclaim(d, item)
        return HStack(alignment: .firstTextBaseline, spacing: 10) {
            ResSwatch(fill: .solid(ResPalette.kind(item.kind)))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: item.label)
                if reclaim > 0 {
                    Text(L.Res.itemReclaim(ResFormat.mem(reclaim))).font(.footnote).foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 8)
            Text(verbatim: ResFormat.mem(entry.bytes)).fontWeight(.semibold)
        }
        .monospacedDigit()
        .accessibilityElement(children: .combine)
    }
}

// MARK: Семьи

struct ResFamiliesSection: View {
    @Environment(AdminStore.self) private var store
    let disk: DiskUsage

    var body: some View {
        let d = disk
        let name = { ResourcesModel.name($0, in: store) }
        let top = Double(d.families.items.map(\.bytes).max() ?? 1)
        let ids = d.modules.map(\.id) + d.families.items.flatMap { $0.modules.map(\.id) }
        List {
            Section { ResDiskLine(disk: d) }
            Section {
                if d.families.items.isEmpty {
                    Text(L.Res.familiesEmpty).foregroundStyle(.secondary)
                }
                ForEach(d.families.items.sorted { $0.bytes > $1.bytes }) { family in
                    HStack(alignment: .top, spacing: 12) {
                        IconTile(symbol: "person.2.fill", color: Color(tile: TilePalette.color(for: family.familyID)))
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(alignment: .firstTextBaseline) {
                                Text(verbatim: family.name).lineLimit(1)
                                Spacer(minLength: 8)
                                Text(verbatim: ResFormat.mem(family.bytes)).fontWeight(.semibold)
                            }
                            familyBar(family, width: top > 0 ? Double(family.bytes) / top : 0, ids: ids)
                            Text(verbatim: ResFamilies.summary(family, name: name))
                                .font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                    .monospacedDigit()
                    .accessibilityElement(children: .combine)
                }
                HStack(alignment: .top, spacing: 12) {
                    ResSwatch(fill: .solid(ResPalette.other))
                        .frame(width: 30, height: 30)
                        .background(ResPalette.free, in: .rect(cornerRadius: 7, style: .continuous))
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(alignment: .firstTextBaseline) {
                            Text(L.Res.shared)
                            Spacer(minLength: 8)
                            Text(verbatim: ResFormat.mem(d.families.shared)).fontWeight(.semibold).monospacedDigit()
                        }
                        Text(L.Res.sharedSub).font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                .accessibilityElement(children: .combine)
            } header: {
                Text(L.Res.familiesHeader)
            } footer: {
                VStack(alignment: .leading, spacing: 6) {
                    if !d.families.notReporting.isEmpty {
                        Text(L.Res.notReporting(d.families.notReporting.map(name).joined(separator: ", ")))
                            .accessibilityIdentifier("res.notReporting")
                    }
                    Text(L.Res.familiesFooter)
                }
            }
        }
    }

    private func familyBar(_ family: FamilyDisk, width: Double, ids: [String]) -> some View {
        let parts = family.modules.sorted { $0.bytes > $1.bytes }
        let total = Double(max(1, parts.reduce(0) { $0 + $1.bytes }))
        return GeometryReader { geo in
            let w = max(8, geo.size.width * min(1, width))
            let room = max(0, w - CGFloat(max(0, parts.count - 1)) * 2)
            HStack(spacing: 2) {
                ForEach(parts, id: \.id) { p in
                    Capsule().fill(ResPalette.color(of: p.id, among: ids))
                        .frame(width: max(2, room * Double(p.bytes) / total))
                }
            }
        }
        .frame(height: 6)
        .accessibilityHidden(true)
    }
}

// MARK: The clean sheet

/// «Освободить ≈ 18 ГБ?» (A-p-6): what goes with sizes and the sum, what stays, «Освободить» with Face ID, then the
/// job's progress in place and «Готово». Closing never stops the job; the disk is read again when the sheet goes.
struct CleanSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(ActiveHub.self) private var hub
    let disk: DiskUsage
    let onClose: () -> Void
    @State private var flow: CleanFlow
    @State private var job: JobModel?

    init(disk: DiskUsage, job: String?, onClose: @escaping () -> Void) {
        self.disk = disk
        self.onClose = onClose
        let flow = CleanFlow(job: job)
        _flow = State(initialValue: flow)
        _job = State(initialValue: job.map { Self.follow($0, flow) })
    }

    /// The job's model, telling the flow when it ends.
    private static func follow(_ id: String, _ flow: CleanFlow) -> JobModel {
        let model = JobModel(id: id)
        model.onEnd = { ended in flow.ended(ended) }
        return model
    }

    private var size: String { ResFormat.approx(disk.reclaimable.total) }

    var body: some View {
        NavigationStack {
            Group {
                switch flow.phase {
                case .confirm, .starting: question
                case .running, .done, .failed:
                    if let job {
                        JobProgressView(model: job, kind: .clean, moduleName: "", doneText: L.Res.cleanDone)
                            .pinnedBottomBar {
                                if flow.phase == .done {
                                    BottomBar {
                                        PrimaryButton(title: L.Admin.done) { dismiss() }
                                            .accessibilityIdentifier("res.clean.done")
                                    }
                                }
                            }
                    }
                }
            }
            .navigationTitle(Text(title))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(role: .close) { dismiss() }.disabled(flow.busy)
                }
            }
        }
        .interactiveDismissDisabled(flow.busy)
        .presentationDetents([.large])
        .onChange(of: flow.phase) { _, phase in
            if case .running(let id) = phase, job?.id != id { job = Self.follow(id, flow) }
        }
        .onDisappear(perform: onClose)
    }

    private var title: LocalizedStringResource {
        switch flow.phase {
        case .confirm, .starting: L.Res.cleanTitle(size)
        default: L.Res.jobTitle
        }
    }

    private var question: some View {
        List {
            Section {
                ForEach(Array(disk.reclaimable.items.enumerated()), id: \.offset) { _, entry in
                    HStack(alignment: .firstTextBaseline) {
                        Text(verbatim: ResourceItem(wire: entry.item).reclaimLabel)
                        Spacer(minLength: 8)
                        Text(verbatim: ResFormat.mem(entry.bytes)).fontWeight(.semibold)
                    }
                    .accessibilityElement(children: .combine)
                }
                HStack(alignment: .firstTextBaseline) {
                    Text(L.Res.cleanTotal).font(.headline)
                    Spacer(minLength: 8)
                    Text(verbatim: ResFormat.mem(disk.reclaimable.total)).font(.headline)
                }
                .accessibilityElement(children: .combine)
            } header: {
                Text(L.Res.cleanLead).font(.body).foregroundStyle(.secondary).textCase(nil)
            } footer: {
                Label { Text(L.Res.cleanKeeps) } icon: {
                    Image(systemName: "checkmark.shield").foregroundStyle(.green)
                }
                .font(.subheadline)
                .padding(.top, 8)
            }
            .monospacedDigit()
            if let problem = flow.problem {
                Section {
                    Text(verbatim: problem).font(.footnote).foregroundStyle(Color.dangerText)
                        .accessibilityIdentifier("res.clean.problem")
                }
            }
        }
        .pinnedBottomBar {
            BottomBar {
                PrimaryButton(title: L.Res.cleanButton, symbol: "faceid", busy: flow.busy) {
                    Task { await flow.start(on: hub, size: size) }
                }
                .accessibilityIdentifier("res.clean.go")
                Button(role: .cancel) { dismiss() } label: { Text(L.cancel).frame(maxWidth: .infinity, minHeight: 30) }
                    .controlSize(.large)
                    .disabled(flow.busy)
            }
        }
    }
}
