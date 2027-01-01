import Foundation
import HubKit
import SwiftUI

// The rules of the «Ресурсы» page that are not drawing (RES-SPEC "Measures" and "Labels"), in one place so they can be
// tested without a view: the display rule of sizes and shares, the thresholds, the colours of the bars, the labels of
// containers and disk items, and the parts each bar is made of. Generic: nothing here knows a module.

// MARK: Formats

/// The display rule: memory and disk under 10 MB with one decimal, from 10 MB in whole MB, from 1 GB in GB with one
/// decimal (1024-based), under 0.1 MB in KB; CPU with one decimal and «< 0,1 %» below that; a space before %.
enum ResFormat {
    static let nbsp = "\u{00A0}"
    private static let kib = 1024.0
    private static let mib = 1_048_576.0
    private static let gib = 1_073_741_824.0

    static func fixed(_ n: Double, _ digits: Int, _ locale: Locale = .current) -> String {
        n.formatted(.number.precision(.fractionLength(digits)).locale(locale))
    }

    private static func words(_ resource: LocalizedStringResource, _ locale: Locale) -> String {
        var r = resource
        r.locale = locale
        return String(localized: r)
    }

    /// A size: «8,5 МБ», «88 МБ», «2,7 ГБ», «2 КБ».
    static func mem(_ bytes: Int, locale: Locale = .current) -> String {
        let b = Double(max(0, bytes))
        if b == 0 { return words(L.Res.unitMB(fixed(0, 0, locale)), locale) }
        // 1023.96 MB rounds to «1 024 МБ»: from there it is GB.
        if b >= gib * 0.9995 { return words(L.Res.unitGB(fixed(b / gib, 1, locale)), locale) }
        let mb = b / mib
        if mb >= 9.95 { return words(L.Res.unitMB(fixed(mb, 0, locale)), locale) }
        if mb >= 0.1 { return words(L.Res.unitMB(fixed(mb, 1, locale)), locale) }
        return words(L.Res.unitKB(fixed(max(1, b / kib), 0, locale)), locale)
    }

    /// A share of the machine's CPU: «14,3 %», «< 0,1 %».
    static func cpu(_ percent: Double, locale: Locale = .current) -> String {
        if percent < 0.1 { return "<" + nbsp + fixed(0.1, 1, locale) + nbsp + "%" }
        return fixed(percent, 1, locale) + nbsp + "%"
    }

    /// A share of a whole (of a limit, of the disk): a whole percentage, «76 %».
    static func share(_ fraction: Double, locale: Locale = .current) -> String {
        fixed((fraction * 100).rounded(), 0, locale) + nbsp + "%"
    }

    /// A whole percentage the hub gave: «94 %».
    static func percent(_ value: Int, locale: Locale = .current) -> String {
        fixed(Double(value), 0, locale) + nbsp + "%"
    }

    /// About how much: «≈ 18 ГБ» in whole GB, «≈ 307 МБ» under a GB.
    static func approx(_ bytes: Int, locale: Locale = .current) -> String {
        let b = Double(max(0, bytes))
        if b >= gib { return "≈" + nbsp + words(L.Res.unitGB(fixed((b / gib).rounded(), 0, locale)), locale) }
        return "≈" + nbsp + mem(bytes, locale: locale)
    }

    /// How long a container has run: «12 мин», «5 ч», «14 дн.».
    static func uptime(since: Date, now: Date = .now) -> String {
        let seconds = max(60, Int(now.timeIntervalSince(since)))
        return Duration.seconds(seconds).formatted(.units(allowed: [.days, .hours, .minutes], width: .abbreviated,
                                                          maximumUnitCount: 1))
    }

    /// When the disk was measured: «только что», «5 мин назад».
    static func ago(_ date: Date?, now: Date = .now) -> String {
        guard let date, now.timeIntervalSince(date) >= 60 else { return String(localized: L.Res.justNow) }
        return AppFormat.relative(date, now: now)
    }

    /// The sample's time, with seconds.
    static func clock(_ date: Date?) -> String {
        (date ?? .now).formatted(.dateTime.hour().minute().second())
    }
}

// MARK: Thresholds

/// A container against its own memory limit: ≥ 75 % amber, ≥ 90 % red, always with words.
enum ResLevel: Equatable, Comparable {
    case ok, near, critical

    init(share: Double?) {
        guard let share else {
            self = .ok
            return
        }
        self = share >= 0.9 ? .critical : share >= 0.75 ? .near : .ok
    }

    /// The worst level of a group's containers.
    static func worst(_ containers: [ResourceContainer]) -> ResLevel {
        containers.map { ResLevel(share: $0.limitShare) }.max() ?? .ok
    }

    var words: LocalizedStringResource? {
        switch self {
        case .ok: nil
        case .near: L.Res.levelNear
        case .critical: L.Res.levelCritical
        }
    }

    /// The meter's fill.
    var fill: Color {
        switch self {
        case .ok: .accentColor
        case .near: .orange
        case .critical: .red
        }
    }

    /// The words' colour (`--warning-text`, `--danger-text`).
    var text: Color {
        switch self {
        case .ok: .secondary
        case .near: .warningText
        case .critical: .dangerText
        }
    }
}

// MARK: Colours

/// The bars' colours: the hub's tile palette, nothing invented. A module's colour is its place among the modules
/// sorted by id (stable while the page polls, distinct for up to seven), in an order the web validated for neighbours on
/// a bar; the core is gray, the rest of the server `--label-3`, free space `--fill`.
enum ResPalette {
    static let modules: [TileColor] = [.blue, .pink, .indigo, .teal, .orange, .purple, .green]

    static func tile(of id: String, among ids: [String]) -> TileColor {
        let sorted = Array(Set(ids)).sorted()
        let index = sorted.firstIndex(of: id) ?? TilePalette.index(for: id)
        return modules[index % modules.count]
    }

    static func color(of id: String, among ids: [String]) -> Color { Color(tile: tile(of: id, among: ids)) }

    static let core = Color(tile: .gray)
    static let other = Color(uiColor: .tertiaryLabel)
    static let free = Color(uiColor: .tertiarySystemFill)

    static func kind(_ kind: DiskKind) -> Color {
        switch kind {
        case .buildCache: Color(tile: .teal)
        case .images: Color(tile: .indigo)
        case .data: Color(tile: .green)
        case .files: Color(tile: .purple)
        }
    }
}

// MARK: Labels

extension ResourceContainer {
    /// Its label (RES-SPEC "Labels"): the role in words, with the process's, tunnel's or person's name.
    var label: String {
        switch role {
        case .main: String(localized: L.Res.roleMain)
        case .process: String(localized: L.Res.roleProcess(process ?? name))
        case .db: String(localized: L.Res.roleDB)
        case .worker:
            if let person = person?.name, !person.isEmpty { String(localized: L.Res.roleWorker(person)) }
            else { String(localized: L.Res.roleWorkerAnon) }
        case .tunnel: String(localized: L.Res.roleTunnel(tunnel ?? name))
        case .builder: String(localized: L.Res.roleBuilder)
        case .service:
            switch service {
            case "hub": String(localized: L.Res.serviceHub)
            case "mongo": String(localized: L.Res.serviceMongo)
            case "deployer": String(localized: L.Res.serviceDeployer)
            case "cloudflared": String(localized: L.Res.serviceCloudflared)
            default: service ?? name
            }
        case .other: name
        }
    }

    /// The SF Symbol of its tile (a worker shows its person instead).
    var symbol: String {
        switch role {
        case .main: "shippingbox"
        case .process: "gearshape"
        case .db: "cylinder"
        case .worker: "person"
        case .tunnel: "network"
        case .builder: "hammer"
        case .service:
            switch service {
            case "hub": "server.rack"
            case "mongo": "cylinder"
            case "deployer": "square.and.arrow.down.on.square"
            case "cloudflared": "cloud"
            default: "shippingbox"
            }
        case .other: "shippingbox"
        }
    }

    /// The peak of the last hour, when it is clearly above now (5 %).
    var shownPeak: Int? {
        guard let peak = peakMem1h, Double(peak) > Double(mem) * 1.05 else { return nil }
        return peak
    }

    /// The history's memory, when it changes enough to draw (more than 5 % of its top).
    var sparkline: [Int]? {
        guard let mem = history?.mem, mem.count > 1, let top = mem.max(), let bottom = mem.min(), top > 0,
              Double(top - bottom) > Double(top) * 0.05 else { return nil }
        return mem
    }
}

extension ResourceItem {
    /// The item's name in the hub's core list.
    var label: String {
        switch self {
        case .buildCache: String(localized: L.Res.itemBuildCache)
        case .builderCache: String(localized: L.Res.itemBuilderCache)
        case .imagesDangling: String(localized: L.Res.itemImagesDangling)
        case .imagesStack: String(localized: L.Res.itemImagesStack)
        case .imagesStackOld: String(localized: L.Res.itemImagesStackOld)
        case .imagesDB: String(localized: L.Res.itemImagesDB)
        case .imagesBuilder: String(localized: L.Res.itemImagesBuilder)
        case .imagesModulesOld: String(localized: L.Res.itemImagesModulesOld)
        case .dataHub: String(localized: L.Res.itemDataHub)
        case .files: String(localized: L.Res.itemFiles)
        case .other(let wire): wire
        }
    }

    /// The item's name in the clean-up's list (the old hub versions say the newest stays).
    var reclaimLabel: String {
        self == .imagesStackOld ? String(localized: L.Res.itemImagesStackOldReclaim) : label
    }
}

extension DiskKind {
    var label: LocalizedStringResource {
        switch self {
        case .buildCache: L.Res.kindBuildCache
        case .images: L.Res.kindImages
        case .data: L.Res.kindData
        case .files: L.Res.kindFiles
        }
    }
}

// MARK: What a page that polls keeps

/// What the page keeps where it is while it is open, though its numbers cross: the rows' order and the parts that came
/// once. Made with the page; the next time it opens everything is sorted afresh.
final class RowKeeper {
    private var orders: [String: [String]] = [:]
    private var seen: Set<String> = []

    /// `items` in the order `list` had before; new ones come after them, in their own order.
    func order<Item>(_ list: String, _ items: [Item], by id: (Item) -> String) -> [Item] {
        let byID = Dictionary(items.map { (id($0), $0) }, uniquingKeysWith: { first, _ in first })
        let known = orders[list] ?? []
        // One that is gone for a moment comes back to its place.
        let order = known + items.map(id).filter { !known.contains($0) }
        orders[list] = order
        return order.compactMap { byID[$0] }
    }

    /// `holds`, or that it held once.
    func once(_ key: String, _ holds: Bool) -> Bool {
        if holds { seen.insert(key) }
        return seen.contains(key)
    }

    /// The container's row has the line of its level's words: it is near its limit, or was since the page opened.
    func keepsLevel(of c: ResourceContainer) -> Bool { once("level.\(c.name)", ResLevel(share: c.limitShare) != .ok) }

    /// What the row's peak line says; nil: no line, the peak was never clearly above the moment's memory.
    func peak(of c: ResourceContainer) -> Int? {
        once("peak.\(c.name)", c.shownPeak != nil) ? c.peakMem1h ?? c.mem : nil
    }
}

// MARK: Bars

/// One part of a stacked bar, and of its legend.
struct BarPart: Identifiable, Equatable {
    enum Fill: Equatable {
        case solid(Color)
        /// Several colours side by side (the modules under 1 % of CPU, merged).
        case stripes([Color])
        /// Hatched (the system's reserve).
        case hatched
    }

    var id: String
    var name: String
    var fill: Fill
    var value: Double
    /// Free space: the legend's swatch has a ring.
    var isFree = false
}

enum ResBars {
    /// The memory bar: the modules by memory, the core, the rest of the server, free.
    static func memory(_ r: ServerResources, keeper: RowKeeper, name: (String) -> String) -> [BarPart] {
        let ids = r.modules.map(\.moduleID)
        var parts = keeper.order("modules", r.modules.sorted { $0.mem > $1.mem }, by: \.moduleID).map {
            BarPart(id: $0.moduleID, name: name($0.moduleID), fill: .solid(ResPalette.color(of: $0.moduleID, among: ids)),
                    value: Double($0.mem))
        }
        if let core = r.core {
            parts.append(BarPart(id: "core", name: String(localized: L.Res.core), fill: .solid(ResPalette.core),
                                 value: Double(core.mem)))
        }
        parts.append(otherPart(Double(r.other.mem)))
        parts.append(freePart(Double(r.host.memFree)))
        return parts
    }

    /// The CPU bar: the modules at 1 % or more each, the others merged into one striped part (when there are two or
    /// more), the core, the rest of the server, free. One that had its own part keeps it, and so does the merged one.
    static func cpu(_ r: ServerResources, keeper: RowKeeper, name: (String) -> String) -> [BarPart] {
        let ids = r.modules.map(\.moduleID)
        let modules = keeper.order("cpu", r.modules.sorted { $0.cpu > $1.cpu }, by: \.moduleID)
        let small = modules.filter { !keeper.once("cpu.\($0.moduleID)", $0.cpu >= 1) }
        let merges = keeper.once("cpu", small.count > 1)
        let shown = merges ? modules.filter { m in !small.contains { $0.moduleID == m.moduleID } } : modules
        var parts = shown.map {
            BarPart(id: $0.moduleID, name: name($0.moduleID), fill: .solid(ResPalette.color(of: $0.moduleID, among: ids)),
                    value: $0.cpu)
        }
        if merges {
            parts.append(BarPart(id: "rest", name: String(localized: L.Res.otherModules),
                                 fill: .stripes(small.map { ResPalette.color(of: $0.moduleID, among: ids) }),
                                 value: small.reduce(0) { $0 + $1.cpu }))
        }
        if let core = r.core {
            parts.append(BarPart(id: "core", name: String(localized: L.Res.core), fill: .solid(ResPalette.core), value: core.cpu))
        }
        parts.append(otherPart(r.other.cpu))
        parts.append(freePart(max(0, 100 - r.host.cpu)))
        return parts
    }

    /// The legend under both bars: the memory bar's parts, with the merged CPU part before the rest of the server.
    static func legend(memory: [BarPart], cpu: [BarPart]) -> [BarPart] {
        guard let rest = cpu.first(where: { $0.id == "rest" }) else { return memory }
        var parts = memory
        let at = parts.firstIndex { $0.id == "other" } ?? parts.endIndex
        parts.insert(rest, at: at)
        return parts
    }

    /// The overview's small disk bar: the hub, the rest of the server, the reserve, free.
    static func diskMini(_ d: DiskUsage) -> [BarPart] {
        [BarPart(id: "hub", name: String(localized: L.Res.hubWhole), fill: .solid(Color(uiColor: .secondaryLabel)),
                 value: Double(d.hub.total)),
         otherPart(Double(d.other)),
         BarPart(id: "reserve", name: String(localized: L.Res.reserve), fill: .hatched, value: Double(d.disk.reserved)),
         freePart(Double(d.disk.free))]
    }

    /// The disk bar: the hub by kind, the rest of the server, the reserve, free.
    static func disk(_ d: DiskUsage) -> [BarPart] {
        let kinds: [(DiskKind, Int)] = [(.buildCache, d.hub.buildCache), (.images, d.hub.images), (.data, d.hub.data),
                                        (.files, d.hub.files)]
        return kinds.map { BarPart(id: "\($0.0)", name: String(localized: $0.0.label), fill: .solid(ResPalette.kind($0.0)),
                                   value: Double($0.1)) }
            + [otherPart(Double(d.other)),
               BarPart(id: "reserve", name: String(localized: L.Res.reserve), fill: .hatched, value: Double(d.disk.reserved)),
               freePart(Double(d.disk.free))]
    }

    /// The parts a bar draws: none at zero or under 0.6 % of the whole.
    static func drawn(_ parts: [BarPart]) -> [BarPart] {
        let total = parts.reduce(0) { $0 + $1.value }
        guard total > 0 else { return [] }
        return parts.filter { $0.value > 0 && $0.value / total >= 0.006 }
    }

    private static func otherPart(_ value: Double) -> BarPart {
        BarPart(id: "other", name: String(localized: L.Res.other), fill: .solid(ResPalette.other), value: value)
    }

    private static func freePart(_ value: Double) -> BarPart {
        BarPart(id: "free", name: String(localized: L.Res.freeLegend), fill: .solid(ResPalette.free), value: value, isFree: true)
    }
}

// MARK: The disk

enum ResDisk {
    /// The bytes of one item of the core list, or 0.
    static func bytes(_ d: DiskUsage, _ item: ResourceItem) -> Int {
        d.core.filter { ResourceItem(wire: $0.item) == item }.reduce(0) { $0 + $1.bytes }
    }

    /// What the clean-up would take of an item, or 0.
    static func reclaim(_ d: DiskUsage, _ item: ResourceItem) -> Int {
        d.reclaimable.items.filter { ResourceItem(wire: $0.item) == item }.reduce(0) { $0 + $1.bytes }
    }

    /// The modules' databases and files together.
    static func modulesData(_ d: DiskUsage) -> Int { d.modules.reduce(0) { $0 + $1.db + $1.files } }

    /// What the reclaim card says.
    enum Card: Equatable {
        /// Something to free: the button.
        case reclaim(Int)
        /// A clean-up runs (its job id).
        case running(String?)
        /// A clean-up freed this, and nothing much is left.
        case cleaned(freed: Int, at: Date)
        /// Nothing worth freeing.
        case nothing
    }

    /// Under 100 MB is nothing worth a clean-up.
    static let worthIt = 100 * 1_048_576

    static func card(_ d: DiskUsage) -> Card {
        if d.clean.running { return .running(d.clean.job) }
        if d.reclaimable.total >= worthIt { return .reclaim(d.reclaimable.total) }
        if let last = d.clean.last { return .cleaned(freed: last.freed, at: last.at) }
        return .nothing
    }
}

// MARK: The families

enum ResFamilies {
    /// A family's line: its three biggest modules with their sizes, and «ещё N».
    static func summary(_ family: FamilyDisk, name: (String) -> String, locale: Locale = .current) -> String {
        let top = family.modules.sorted { $0.bytes > $1.bytes }
        var parts = top.prefix(3).map { "\(name($0.id)) \(ResFormat.mem($0.bytes, locale: locale))" }
        if top.count > 3 {
            var more = L.Res.familiesMore(top.count - 3)
            more.locale = locale
            parts.append(String(localized: more))
        }
        return parts.joined(separator: " · ")
    }
}

// MARK: Sections

/// The page's four sections (N1a's sub-tabs).
enum ResTab: String, CaseIterable, Hashable {
    case overview, modules, disk, families

    var title: LocalizedStringResource {
        switch self {
        case .overview: L.Res.tabOverview
        case .modules: L.Res.tabModules
        case .disk: L.Res.tabDisk
        case .families: L.Res.tabFamilies
        }
    }

    var symbol: String {
        switch self {
        case .overview: "gauge.with.needle"
        case .modules: "square.stack.3d.up"
        case .disk: "internaldrive"
        case .families: "person.2"
        }
    }

    /// The live sections poll every 2 s; the disk sections read the disk on open and every 60 s.
    var isLive: Bool { self == .overview || self == .modules }
}

// MARK: Alerts

extension ModuleAlert {
    /// A memory alert's container label, from its role (no person: the alert never names one).
    var containerLabel: String? {
        guard kind == .memory else { return nil }
        let c = ResourceContainer(name: container ?? "", role: ContainerRole(wire: role ?? ""), mem: 0, memLimit: 0, cpu: 0)
        return c.role == .worker ? String(localized: L.Res.roleWorkerAnon) : c.label
    }
}
