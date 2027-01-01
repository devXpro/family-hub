import Foundation
import HubKit
import SwiftUI
import Testing
@testable import FamilyHub

/// The rules of «Ресурсы» without a view: RES-SPEC's display rule, the thresholds, the colours, the labels, the bars'
/// parts, the disk card and the families' lines.
@Suite("Resources: logic")
struct ResourcesLogicTests {
    let ru = Locale(identifier: "ru_RU")
    let en = Locale(identifier: "en_US")
    static let mib = 1_048_576
    static let gib = 1_073_741_824

    /// A narrow or plain no-break space reads as a space.
    func plain(_ s: String) -> String {
        s.replacingOccurrences(of: "\u{00A0}", with: " ").replacingOccurrences(of: "\u{202F}", with: " ")
    }

    // MARK: Formats

    @Test func sizesFollowTheDisplayRule() {
        #expect(plain(ResFormat.mem(8_912_896, locale: ru)) == "8,5 МБ", "under 10 MB: one decimal")
        #expect(plain(ResFormat.mem(92_274_688, locale: ru)) == "88 МБ", "from 10 MB: whole")
        #expect(plain(ResFormat.mem(2_883_584_000, locale: ru)) == "2,7 ГБ", "from 1 GB: GB, one decimal (1024-based)")
        #expect(plain(ResFormat.mem(Self.gib - 100, locale: ru)) == "1,0 ГБ", "what would read 1 024 MB is GB")
        #expect(plain(ResFormat.mem(10 * Self.mib - 1000, locale: ru)) == "10 МБ")
        #expect(plain(ResFormat.mem(524_288, locale: ru)) == "0,5 МБ")
        #expect(plain(ResFormat.mem(1809, locale: ru)) == "2 КБ", "under 0.1 MB: KB")
        #expect(plain(ResFormat.mem(0, locale: ru)) == "0 МБ")
        #expect(plain(ResFormat.mem(78_112_698_368, locale: en)) == "72.7 GB")
        #expect(plain(ResFormat.mem(402_653_184, locale: en)) == "384 MB")
    }

    @Test func sharesHaveASpaceBeforeTheSign() {
        #expect(plain(ResFormat.cpu(14.3, locale: ru)) == "14,3 %")
        #expect(plain(ResFormat.cpu(0.35, locale: ru)) == "0,4 %")
        #expect(plain(ResFormat.cpu(0.03, locale: ru)) == "< 0,1 %")
        #expect(plain(ResFormat.cpu(0, locale: en)) == "< 0.1 %")
        #expect(plain(ResFormat.share(0.76, locale: ru)) == "76 %")
        #expect(plain(ResFormat.percent(94, locale: ru)) == "94 %")
        #expect(plain(ResFormat.approx(18_900_000_000, locale: ru)) == "≈ 18 ГБ")
        #expect(plain(ResFormat.approx(321_912_832, locale: ru)) == "≈ 307 МБ")
    }

    @Test func aDiskMeasuredAMomentAgoIsJustNow() {
        let now = Date()
        #expect(ResFormat.ago(now.addingTimeInterval(-20), now: now) == String(localized: L.Res.justNow))
        #expect(ResFormat.ago(nil, now: now) == String(localized: L.Res.justNow))
        #expect(ResFormat.ago(now.addingTimeInterval(-300), now: now) != String(localized: L.Res.justNow))
    }

    // MARK: Thresholds

    @Test func levelsTurnAmberAt75AndRedAt90() {
        #expect(ResLevel(share: 0.74) == .ok)
        #expect(ResLevel(share: 0.75) == .near)
        #expect(ResLevel(share: 0.899) == .near)
        #expect(ResLevel(share: 0.9) == .critical)
        #expect(ResLevel(share: nil) == .ok, "no limit, no level")
        #expect(ResLevel.near.words != nil && ResLevel.ok.words == nil)
        let group = [container(mem: 10, limit: 100), container(mem: 76, limit: 100)]
        #expect(ResLevel.worst(group) == .near)
    }

    // MARK: Colours and labels

    @Test func aModulesColourIsStableAndDistinct() {
        let ids = ["vault", "browser", "librus", "telegram", "reminders", "monobank", "kindergarten"]
        let tiles = ids.map { ResPalette.tile(of: $0, among: ids) }
        #expect(Set(tiles).count == 7, "seven modules, seven colours")
        #expect(!tiles.contains(.gray), "gray is the core's")
        #expect(ResPalette.tile(of: "browser", among: ids.reversed()) == ResPalette.tile(of: "browser", among: ids),
                "the memory order does not move a colour")
    }

    @Test func containersAreLabelledByTheirRole() {
        #expect(container(role: .main).label == String(localized: L.Res.roleMain))
        #expect(container(role: .db).label == String(localized: L.Res.roleDB))
        #expect(container(role: .process, process: "fetch").label == String(localized: L.Res.roleProcess("fetch")))
        var worker = container(role: .worker)
        #expect(worker.label == String(localized: L.Res.roleWorkerAnon))
        worker.person = ContainerPerson(name: "Роман", color: 1)
        #expect(worker.label == String(localized: L.Res.roleWorker("Роман")))
        #expect(container(role: .service, service: "mongo").label == String(localized: L.Res.serviceMongo))
        #expect(container(role: .service, service: "redis").label == "redis", "an unknown service shows raw")
        #expect(container(role: .tunnel, tunnel: "wg0").label == String(localized: L.Res.roleTunnel("wg0")))
        #expect(container(role: .other("x")).label == "c")
    }

    @Test func thePeakAndTheSparklineShowOnlyWhenTheySaySomething() {
        var c = container(mem: 100, limit: 1000)
        c.peakMem1h = 104
        #expect(c.shownPeak == nil)
        c.peakMem1h = 200
        #expect(c.shownPeak == 200)
        c.history = ResourceHistory(stepS: 10, mem: [100, 101, 102], cpu: [])
        #expect(c.sparkline == nil, "a flat line is not drawn")
        c.history = ResourceHistory(stepS: 10, mem: [0, 120_000_000], cpu: [])
        #expect(c.sparkline == [0, 120_000_000])
    }

    @Test func aMemoryAlertNamesTheRoleNeverThePerson() {
        let alert = ModuleAlert(kind: .memory, module: "browser", since: .now, role: "worker", container: "fh-mod-browser.w-1",
                                percent: 94)
        #expect(alert.containerLabel == String(localized: L.Res.roleWorkerAnon))
        #expect(ModuleAlert(kind: .disk, module: "", since: .now, freePercent: 8).containerLabel == nil)
    }

    @Test func moduleAlertsLeaveTheResourceAlertsOut() {
        let alerts = [ModuleAlert(module: "browser", since: .now),
                      ModuleAlert(kind: .memory, module: "browser", since: .now, role: "worker", percent: 94)]
        let mine = ModuleAlerts.of(alerts, module: "browser")
        #expect(mine.whole != nil && mine.accounts.isEmpty, "the memory alert is no «module down»")
    }

    @Test func aCleanJobsStepsAreNamedByTheirItems() {
        #expect(humanStepName("images_dangling") == ResourceItem.imagesDangling.label)
        #expect(humanStepName("clean") == String(localized: L.Res.stepClean))
        #expect(JobKind("clean") == .clean)
    }

    // MARK: Bars

    static let sample: ServerResources = {
        func group(_ id: String, _ mem: Int, _ cpu: Double) -> ResourceGroup {
            ResourceGroup(kind: .module, moduleID: id, mem: mem, cpu: cpu, containers: [])
        }
        return ServerResources(
            sampledAt: nil, intervalS: 2,
            host: HostResources(cpus: 4, memTotal: 8 * gib, memUsed: 3 * gib, memFree: 5 * gib, cpu: 14.3),
            hub: HubResources(mem: 2 * gib, cpu: 12.8, containers: 20), other: OtherResources(mem: gib, cpu: 1.5),
            groups: [ResourceGroup(kind: .core, mem: 300 * mib, cpu: 1.0, containers: []),
                     group("browser", 1500 * mib, 10.5), group("librus", 296 * mib, 0.2), group("telegram", 124 * mib, 0.1),
                     group("vault", 114 * mib, 0.3)])
    }()

    @Test func theMemoryBarIsTheModulesTheCoreTheRestAndFree() {
        let parts = ResBars.memory(Self.sample, keeper: RowKeeper()) { $0.uppercased() }
        #expect(parts.map(\.id) == ["browser", "librus", "telegram", "vault", "core", "other", "free"])
        #expect(parts.first?.name == "BROWSER")
        #expect(parts.last?.isFree == true && parts.last?.value == Double(5 * Self.gib))
    }

    @Test func theCPUBarMergesTheModulesUnderOnePercent() {
        let parts = ResBars.cpu(Self.sample, keeper: RowKeeper()) { $0 }
        #expect(parts.map(\.id) == ["browser", "rest", "core", "other", "free"])
        let rest = try? #require(parts.first { $0.id == "rest" })
        #expect(abs((rest?.value ?? 0) - 0.6) < 0.0001)
        if case .stripes(let colors)? = rest?.fill { #expect(colors.count == 3) } else { Issue.record("stripes") }
        #expect(abs((parts.last?.value ?? 0) - 85.7) < 0.0001, "free is 100 − the host's CPU")
        let legend = ResBars.legend(memory: ResBars.memory(Self.sample, keeper: RowKeeper()) { $0 }, cpu: parts)
        #expect(legend.map(\.id) == ["browser", "librus", "telegram", "vault", "core", "rest", "other", "free"])
    }

    @Test func aSingleSmallModuleIsNotMerged() {
        var r = Self.sample
        r.groups = Array(r.groups.prefix(3))
        #expect(ResBars.cpu(r, keeper: RowKeeper()) { $0 }.map(\.id) == ["browser", "librus", "core", "other", "free"])
    }

    @Test func whileThePageIsOpenNothingChangesPlacesWhenNumbersCross() {
        let keeper = RowKeeper()
        _ = ResBars.memory(Self.sample, keeper: keeper) { $0 }
        #expect(ResBars.cpu(Self.sample, keeper: keeper) { $0 }.map(\.id) == ["browser", "rest", "core", "other", "free"])
        var next = Self.sample
        for i in next.groups.indices {
            switch next.groups[i].moduleID {
            case "telegram": (next.groups[i].mem, next.groups[i].cpu) = (3000 * Self.mib, 40)
            case "browser": (next.groups[i].mem, next.groups[i].cpu) = (10 * Self.mib, 0.1)
            default: break
            }
        }
        #expect(ResBars.memory(next, keeper: keeper) { $0 }.map(\.id)
            == ["browser", "librus", "telegram", "vault", "core", "other", "free"])
        // One that works hard now gets its own part; the quiet one keeps the part it had.
        #expect(ResBars.cpu(next, keeper: keeper) { $0 }.map(\.id) == ["browser", "telegram", "rest", "core", "other", "free"])
        #expect(ResBars.memory(next, keeper: RowKeeper()) { $0 }.first?.id == "telegram", "opened again: sorted afresh")
    }

    @Test func aContainersLevelAndPeakKeepTheirLinesWhileThePageIsOpen() {
        let keeper = RowKeeper()
        var c = container(mem: 500, limit: 1000)
        #expect(!keeper.keepsLevel(of: c) && keeper.peak(of: c) == nil)
        c.mem = 800
        c.peakMem1h = 900
        #expect(keeper.keepsLevel(of: c) && keeper.peak(of: c) == 900)
        // Calm again, and the peak is the memory now: the lines stay.
        c.mem = 500
        c.peakMem1h = 510
        #expect(ResLevel(share: c.limitShare) == .ok && keeper.keepsLevel(of: c))
        #expect(c.shownPeak == nil && keeper.peak(of: c) == 510)
        c.peakMem1h = nil
        #expect(keeper.peak(of: c) == 500)
        #expect(!RowKeeper().keepsLevel(of: c) && RowKeeper().peak(of: c) == nil, "opened again: only what holds now")
    }

    @Test func aRowGoneForAMomentComesBackToItsPlaceAndANewOneComesLast() {
        let keeper = RowKeeper()
        #expect(keeper.order("x", ["b", "a", "c"], by: \.self) == ["b", "a", "c"])
        #expect(keeper.order("x", ["c", "b"], by: \.self) == ["b", "c"])
        #expect(keeper.order("x", ["d", "a", "b", "c"], by: \.self) == ["b", "a", "c", "d"])
        #expect(!keeper.once("peak", false) && keeper.once("peak", true) && keeper.once("peak", false))
    }

    @Test func tinyPartsAreNotDrawn() {
        let parts = [BarPart(id: "a", name: "a", fill: .hatched, value: 1000),
                     BarPart(id: "b", name: "b", fill: .hatched, value: 5),
                     BarPart(id: "c", name: "c", fill: .hatched, value: 0)]
        #expect(ResBars.drawn(parts).map(\.id) == ["a"])
        #expect(ResBars.drawn([]).isEmpty)
    }

    // MARK: The disk

    static func disk(reclaim: Int, running: Bool = false, last: CleanStatus.Last? = nil) -> DiskUsage {
        DiskUsage(measuredAt: nil, disk: DiskTotals(total: 100, used: 50, free: 40, reserved: 10),
                  hub: HubDisk(total: 40, buildCache: 10, images: 20, data: 8, files: 2), other: 10,
                  modules: [ModuleDisk(id: "a", total: 30, image: 20, imageVersions: 2, db: 7, files: 3)],
                  core: [DiskItem(item: "build_cache", bytes: 9), DiskItem(item: "data_hub", bytes: 4)],
                  reclaimable: Reclaimable(total: reclaim, items: [DiskItem(item: "build_cache", bytes: reclaim)]),
                  families: DiskFamilies(), clean: CleanStatus(running: running, job: running ? "job_1" : nil, last: last))
    }

    @Test func theReclaimCardSaysWhatThereIsToDo() {
        let at = Date()
        #expect(ResDisk.card(Self.disk(reclaim: 18 * Self.gib)) == .reclaim(18 * Self.gib))
        #expect(ResDisk.card(Self.disk(reclaim: 18 * Self.gib, running: true)) == .running("job_1"))
        #expect(ResDisk.card(Self.disk(reclaim: 5 * Self.mib, last: .init(at: at, freed: 18 * Self.gib)))
                == .cleaned(freed: 18 * Self.gib, at: at))
        #expect(ResDisk.card(Self.disk(reclaim: 0)) == .nothing)
        let d = Self.disk(reclaim: 7)
        #expect(ResDisk.bytes(d, .buildCache) == 9 && ResDisk.reclaim(d, .buildCache) == 7 && ResDisk.reclaim(d, .dataHub) == 0)
        #expect(ResDisk.modulesData(d) == 10)
        #expect(ResBars.disk(d).map(\.id) == ["buildCache", "images", "data", "files", "other", "reserve", "free"])
        #expect(ResBars.diskMini(d).map(\.value) == [40, 10, 10, 40])
    }

    @Test func aFamilysLineNamesItsBiggestThreeModules() {
        let family = FamilyDisk(familyID: "f", name: "Our family", bytes: 0, modules: [
            .init(id: "a", bytes: 1 * Self.mib), .init(id: "b", bytes: 14 * Self.mib), .init(id: "c", bytes: 10 * Self.mib),
            .init(id: "d", bytes: 6 * Self.mib), .init(id: "e", bytes: 3 * Self.mib),
        ])
        let line = plain(ResFamilies.summary(family, name: { $0.uppercased() }, locale: ru))
        #expect(line == "B 14 МБ · C 10 МБ · D 6,0 МБ · ещё 2")
    }

    // MARK: Helpers

    func container(role: ContainerRole = .main, process: String? = nil, service: String? = nil, tunnel: String? = nil,
                   mem: Int = 1, limit: Int = 10) -> ResourceContainer {
        ResourceContainer(name: "c", role: role, service: service, process: process, tunnel: tunnel, mem: mem,
                          memLimit: limit, cpu: 0)
    }
}
