import Foundation

// The fake hub's «Ресурсы» page (RES-API) with the hub's rules where the app can see them: the superadmin only, the
// clean job behind a step-up and refused while one runs (`409 busy`), `503 deployer_unavailable` while the deployer is
// down, 404 for a module that is not installed and on a hub that never offered the page. The numbers are the ones
// measured on a production server on 25.12 (the build's PLAN.md), spread over the fake hub's own modules.
// Not on the watch, which has no such page: its devices (arm64_32) have a 32-bit Int, too small for these byte counts;
// there the fake hub answers the protocol's default (404), as an older hub.

#if !os(watchOS)
/// What the page shows on the fake hub.
public enum FakeResourcesSample: String, Sendable, Hashable, CaseIterable {
    /// The production numbers: a session at 76 % of its limit (amber), 18,9 GB to free.
    case production
    /// A session at 94 % of its limit and the disk at 8 % free: red levels and both resource alerts.
    case alerts
    /// The deployer is down: every read answers `503 deployer_unavailable`.
    case unavailable
}

/// The page's state on the fake hub.
struct FakeResources: Sendable {
    var sample: FakeResourcesSample
    /// The clean job's id while it runs or after it.
    var cleanJob: String?
    /// The last clean that finished: when and how much it freed.
    var lastClean: (at: Date, freed: Int)?
    /// How many cleans reached the hub.
    var cleans = 0
}

extension FakeHub {
    /// The hub offers the «Ресурсы» page with this sample (an older hub, the default, answers 404).
    public func offerResources(_ sample: FakeResourcesSample = .production) {
        db.resources = FakeResources(sample: sample)
        if sample == .alerts {
            let t = now()
            db.alerts.removeAll { $0.kind.isResource }
            db.alerts.append(ModuleAlert(kind: .memory, module: Self.workerModule(db), since: t.addingTimeInterval(-240),
                                         role: "worker", container: "fh-mod-\(Self.workerModule(db)).w-7f3a", percent: 94))
            db.alerts.append(ModuleAlert(kind: .disk, module: "", since: t.addingTimeInterval(-900), freePercent: 8))
        }
    }

    /// How many cleans reached the hub.
    public func resourceCleans() -> Int { db.resources?.cleans ?? 0 }

    // MARK: HubAPI

    public func resources(history: Bool) async throws -> ServerResources {
        try await gate()
        try viewer(superadmin: true)
        let r = try resourcesOffered()
        return Self.serverResources(db, sample: r.sample, history: history, now: now())
    }

    public func resourcesDisk() async throws -> DiskUsage {
        try await gate()
        try viewer(superadmin: true)
        let r = try resourcesOffered()
        applyFinishedJobs()
        return diskUsage(r)
    }

    public func cleanDisk() async throws -> String {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        _ = try resourcesOffered()
        applyFinishedJobs()
        if let id = db.resources?.cleanJob, let i = db.jobs.firstIndex(where: { $0.id == id }), jobOut(i).finishedAt == nil {
            throw fail(409, "busy", "a clean job runs")
        }
        let job = startJob("", "clean", .clean)
        db.resources?.cleanJob = job.id
        db.resources?.cleans += 1
        return job.id
    }

    public func moduleResources(moduleID: String) async throws -> ModuleResources {
        try await gate()
        try viewer(superadmin: true)
        let r = try resourcesOffered()
        guard db.modules.contains(where: { $0.id == moduleID }) else { throw fail(404, "not_found", "no such module") }
        let all = Self.serverResources(db, sample: r.sample, history: false, now: now())
        let group = all.groups.first { $0.kind == .module && $0.moduleID == moduleID }
        let containers = group?.containers ?? []
        let disk = diskUsage(r).modules.first { $0.id == moduleID }.map {
            ModuleDisk(total: $0.total, image: $0.image, imageVersions: $0.imageVersions, db: $0.db, files: $0.files)
        }
        return ModuleResources(id: moduleID, mem: group?.mem ?? 0, cpu: group?.cpu ?? 0,
                               memLimit: containers.reduce(0) { $0 + $1.memLimit }, disk: disk, containers: containers)
    }

    /// The clean job ended well: what it removed is gone, and it is the last clean.
    func applyClean() {
        guard db.resources != nil else { return }
        db.resources?.lastClean = (now(), Self.reclaimableTotal)
        audit("resources.clean", detail: ["freed": String(Self.reclaimableTotal)])
    }

    // MARK: The numbers

    private func resourcesOffered() throws -> FakeResources {
        guard let r = db.resources else { throw fail(404, "not_found", "no such route") }
        if r.sample == .unavailable { throw fail(503, "deployer_unavailable", "the deployer is not available") }
        return r
    }

    /// The module whose session runs: the first installed one.
    private static func workerModule(_ db: State) -> String { db.modules.first?.id ?? "browser" }

    /// The installed modules' memory, CPU and limits, by their place in the list.
    private static let moduleShapes: [(main: Int, db: Int?, limit: Int, cpu: Double)] = [
        (9_437_184, nil, 402_653_184, 0.03),
        (104_857_600, 191_889_408, 536_870_912, 0.2),
        (52_428_800, 77_594_624, 268_435_456, 0.1),
        (41_943_040, 81_788_928, 268_435_456, 0.4),
        (36_700_160, 72_351_744, 268_435_456, 0.3),
    ]

    static func serverResources(_ db: State, sample: FakeResourcesSample, history: Bool, now: Date) -> ServerResources {
        let started = now.addingTimeInterval(-5 * 3600)
        func flat(_ mem: Int, _ cpu: Double) -> ResourceHistory? {
            history ? ResourceHistory(stepS: 10, mem: Array(repeating: mem, count: 360), cpu: Array(repeating: cpu, count: 360)) : nil
        }
        let core: [ResourceContainer] = [
            ResourceContainer(name: "fh-hub", role: .service, service: "hub", mem: 28_311_552, memLimit: 268_435_456,
                              cpu: 0.35, startedAt: started, peakMem1h: 30_000_000, peakCPU1h: 2.1, history: flat(28_311_552, 0.35)),
            ResourceContainer(name: "fh-mongo", role: .service, service: "mongo", mem: 109_051_904, memLimit: 2_147_483_648,
                              cpu: 0.6, startedAt: now.addingTimeInterval(-14 * 86400), history: flat(109_051_904, 0.6)),
            ResourceContainer(name: "fh-deployer", role: .service, service: "deployer", mem: 14_680_064,
                              memLimit: 536_870_912, cpu: 0.05, startedAt: started, history: flat(14_680_064, 0.05)),
            ResourceContainer(name: "fh-cloudflared", role: .service, service: "cloudflared", mem: 27_262_976,
                              memLimit: 268_435_456, cpu: 0.0, startedAt: started, history: flat(27_262_976, 0)),
            ResourceContainer(name: "fh-modules", role: .builder, mem: 167_772_160, memCache: 1_535_115_264,
                              memLimit: 2_147_483_648, cpu: 0, startedAt: started, history: flat(167_772_160, 0)),
        ]
        var groups: [ResourceGroup] = []
        for (i, module) in db.modules.enumerated() {
            let shape = moduleShapes[i % moduleShapes.count]
            var containers = [ResourceContainer(name: "fh-mod-\(module.id)", role: .main, mem: shape.main,
                                                memLimit: shape.limit, cpu: shape.cpu, startedAt: started,
                                                history: flat(shape.main, shape.cpu))]
            if let dbMem = shape.db {
                containers.append(ResourceContainer(name: "fh-mod-\(module.id).db", role: .db, mem: dbMem,
                                                    memLimit: 1_073_741_824, cpu: 0.1, startedAt: started,
                                                    history: flat(dbMem, 0.1)))
            }
            if i == 0 {
                let limit = 2_147_483_648
                let mem = sample == .alerts ? Int(Double(limit) * 0.94) : 1_631_584_256
                let series = history ? (0..<360).map { k in k < 290 ? 0 : min(mem, (k - 290) * 25_000_000) } : []
                containers.append(ResourceContainer(
                    name: "fh-mod-\(module.id).w-7f3a", role: .worker, worker: "w-7f3a",
                    person: ContainerPerson(name: "Alice", color: 1), mem: mem, memCache: 12_582_912, memLimit: limit,
                    cpu: 10.5, startedAt: now.addingTimeInterval(-12 * 60), peakMem1h: max(mem, 1_793_000_000),
                    peakCPU1h: 34.6,
                    history: history ? ResourceHistory(stepS: 10, mem: series, cpu: series.map { $0 > 0 ? 10.5 : 0 }) : nil))
            }
            groups.append(ResourceGroup(kind: .module, moduleID: module.id, mem: containers.reduce(0) { $0 + $1.mem },
                                        cpu: containers.reduce(0) { $0 + $1.cpu }, containers: containers))
        }
        groups.sort { $0.mem > $1.mem }
        let coreGroup = ResourceGroup(kind: .core, mem: core.reduce(0) { $0 + $1.mem }, cpu: core.reduce(0) { $0 + $1.cpu },
                                      containers: core)
        groups.insert(coreGroup, at: 0)
        let hubMem = groups.reduce(0) { $0 + $1.mem }
        let hubCPU = groups.reduce(0) { $0 + $1.cpu }
        let count = groups.reduce(0) { $0 + $1.containers.count }
        let other = OtherResources(mem: 767_138_201, cpu: 1.5)
        let total = 8_326_922_240
        let used = hubMem + other.mem
        return ServerResources(sampledAt: now, intervalS: 2,
                               host: HostResources(cpus: 4, memTotal: total, memUsed: used, memFree: total - used,
                                                   cpu: hubCPU + other.cpu),
                               hub: HubResources(mem: hubMem, cpu: hubCPU, containers: count), other: other, groups: groups)
    }

    private static let reclaimItems = [
        DiskItem(item: "build_cache", bytes: 11_800_000_000),
        DiskItem(item: "images_dangling", bytes: 5_590_000_000),
        DiskItem(item: "images_stack_old", bytes: 1_390_000_000),
    ]
    private static var reclaimableTotal: Int { reclaimItems.reduce(0) { $0 + $1.bytes } }

    /// The modules on disk, by their place in the list.
    private static let moduleDisks: [(image: Int, db: Int, files: Int)] = [
        (4_233_000_000, 0, 1809),
        (2_506_000_000, 497_497_949, 0),
        (1_950_000_000, 472_000_000, 524_288),
        (1_020_000_000, 455_000_000, 0),
    ]

    private func diskUsage(_ r: FakeResources) -> DiskUsage {
        let cleaned = r.lastClean != nil
        let freed = cleaned ? Self.reclaimableTotal : 0
        let total = 78_112_698_368
        let reserved = 3_989_389_312
        var used = 47_590_903_808 - freed
        var free = total - used - reserved
        if r.sample == .alerts && !cleaned {
            free = total / 100 * 8
            used = total - free - reserved
        }
        let modules = db.modules.enumerated().map { i, m in
            let d = Self.moduleDisks[i % Self.moduleDisks.count]
            return ModuleDisk(id: m.id, total: d.image + d.db + d.files, image: d.image, imageVersions: 2, db: d.db, files: d.files)
        }.sorted { $0.total > $1.total }
        let buildCache = 20_990_000_000 - (cleaned ? 11_800_000_000 : 0)
        let images = 19_740_000_000 - (cleaned ? 6_980_000_000 : 0)
        let hub = HubDisk(total: buildCache + images + 2_780_000_000 + 480_000_000, buildCache: buildCache, images: images,
                          data: 2_780_000_000, files: 480_000_000)
        var core = [
            DiskItem(item: "build_cache", bytes: cleaned ? 1_510_000_000 : 13_310_000_000),
            DiskItem(item: "builder_cache", bytes: 7_682_000_000),
            DiskItem(item: "images_stack", bytes: 2_100_000_000),
            DiskItem(item: "images_db", bytes: 1_200_000_000),
            DiskItem(item: "images_builder", bytes: 717_000_000),
            DiskItem(item: "data_hub", bytes: 536_870_912),
            DiskItem(item: "files", bytes: 430_000_000),
        ]
        if !cleaned {
            core.insert(DiskItem(item: "images_dangling", bytes: 5_590_000_000), at: 2)
            core.insert(DiskItem(item: "images_stack_old", bytes: 1_390_000_000), at: 4)
        }
        let names = Dictionary(db.accounts.map { ($0.id, $0.name) }, uniquingKeysWith: { a, _ in a })
        let ids = db.modules.map(\.id)
        var families: [FamilyDisk] = []
        let shapes: [[Int]] = [[14_600_000, 9_900_000, 6_400_000], [3_100_000, 1_800_000, 1_100_000], [700_000, 300_000]]
        for (i, account) in db.accounts.prefix(3).enumerated() {
            let parts = zip(ids.dropLast(), shapes[i]).map { FamilyDisk.Module(id: $0, bytes: $1) }
            families.append(FamilyDisk(familyID: account.id, name: names[account.id] ?? "", bytes: parts.reduce(0) { $0 + $1.bytes },
                                       modules: parts))
        }
        let notReporting = ids.last.map { [$0] } ?? []
        var job: String?
        if let id = r.cleanJob, let i = db.jobs.firstIndex(where: { $0.id == id }), jobOut(i).finishedAt == nil { job = id }
        return DiskUsage(
            measuredAt: now().addingTimeInterval(cleaned ? 0 : -300),
            disk: DiskTotals(total: total, used: used, free: free, reserved: reserved),
            hub: hub, other: 3_600_903_808, modules: modules, core: core,
            reclaimable: cleaned ? Reclaimable(total: 0, items: []) : Reclaimable(total: Self.reclaimableTotal, items: Self.reclaimItems),
            families: DiskFamilies(items: families, shared: 2_210_000_000, notReporting: notReporting),
            clean: CleanStatus(running: job != nil, job: job,
                               last: r.lastClean.map { CleanStatus.Last(at: $0.at, freed: $0.freed) }))
    }
}
#endif
