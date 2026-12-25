import Foundation

// The superadmin's «Ресурсы» page (docs/DESIGN.md §8.7, RES-API): the memory and CPU of the server and of every
// container of the hub (`GET /api/admin/resources`), the disk (`GET /api/admin/resources/disk`), the clean job
// (`POST /api/admin/resources/disk/clean`) and one module's share (`GET /api/admin/modules/{id}/resources`). Bytes are
// integers; CPU is a percentage of the WHOLE machine (all its cores together are 100). Module names and icons are not
// in these answers: the app names a module from the admin module list. Every field a hub may leave out reads as zero,
// empty or nil, and an unknown role, group or item stays readable.

/// `GET /api/admin/resources[?history=1]`.
public struct ServerResources: Sendable, Hashable, Decodable {
    public var sampledAt: Date?
    /// How often the deployer samples now, in seconds (2 while the page is watched).
    public var intervalS: Int
    public var host: HostResources
    /// The hub's containers together.
    public var hub: HubResources
    /// What the server holds besides the hub (host used − hub, never below zero).
    public var other: OtherResources
    /// The hub's core first, then the modules by memory, descending.
    public var groups: [ResourceGroup]

    enum CodingKeys: String, CodingKey {
        case host, hub, other, groups
        case sampledAt = "sampled_at"
        case intervalS = "interval_s"
    }

    public init(sampledAt: Date?, intervalS: Int, host: HostResources, hub: HubResources, other: OtherResources,
                groups: [ResourceGroup]) {
        self.sampledAt = sampledAt
        self.intervalS = intervalS
        self.host = host
        self.hub = hub
        self.other = other
        self.groups = groups
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sampledAt = try c.decodeIfPresent(Date.self, forKey: .sampledAt)
        intervalS = try c.decodeIfPresent(Int.self, forKey: .intervalS) ?? 0
        host = try c.decodeIfPresent(HostResources.self, forKey: .host) ?? HostResources()
        hub = try c.decodeIfPresent(HubResources.self, forKey: .hub) ?? HubResources()
        other = try c.decodeIfPresent(OtherResources.self, forKey: .other) ?? OtherResources()
        groups = try c.decodeList([ResourceGroup].self, forKey: .groups)
    }

    /// The hub's core group, when the hub sent one.
    public var core: ResourceGroup? { groups.first { $0.kind == .core } }

    /// The modules' groups, in the hub's order (by memory).
    public var modules: [ResourceGroup] { groups.filter { $0.kind == .module } }
}

/// The whole machine.
public struct HostResources: Sendable, Hashable, Decodable {
    public var cpus: Int
    public var memTotal: Int
    public var memUsed: Int
    public var memFree: Int
    public var cpu: Double

    enum CodingKeys: String, CodingKey {
        case cpus, cpu
        case memTotal = "mem_total"
        case memUsed = "mem_used"
        case memFree = "mem_free"
    }

    public init(cpus: Int = 0, memTotal: Int = 0, memUsed: Int = 0, memFree: Int = 0, cpu: Double = 0) {
        self.cpus = cpus
        self.memTotal = memTotal
        self.memUsed = memUsed
        self.memFree = memFree
        self.cpu = cpu
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        cpus = try c.decodeIfPresent(Int.self, forKey: .cpus) ?? 0
        memTotal = try c.decodeBytes(.memTotal)
        memUsed = try c.decodeBytes(.memUsed)
        memFree = try c.decodeBytes(.memFree)
        cpu = try c.decodeIfPresent(Double.self, forKey: .cpu) ?? 0
    }
}

/// The hub's containers together.
public struct HubResources: Sendable, Hashable, Decodable {
    public var mem: Int
    public var cpu: Double
    public var containers: Int

    enum CodingKeys: String, CodingKey { case mem, cpu, containers }

    public init(mem: Int = 0, cpu: Double = 0, containers: Int = 0) {
        self.mem = mem
        self.cpu = cpu
        self.containers = containers
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mem = try c.decodeBytes(.mem)
        cpu = try c.decodeIfPresent(Double.self, forKey: .cpu) ?? 0
        containers = try c.decodeCount(forKey: .containers)
    }
}

/// What the server holds besides the hub.
public struct OtherResources: Sendable, Hashable, Decodable {
    public var mem: Int
    public var cpu: Double

    enum CodingKeys: String, CodingKey { case mem, cpu }

    public init(mem: Int = 0, cpu: Double = 0) {
        self.mem = mem
        self.cpu = cpu
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mem = try c.decodeBytes(.mem)
        cpu = try c.decodeIfPresent(Double.self, forKey: .cpu) ?? 0
    }
}

/// A group of containers: the hub's core, or one module's.
public struct ResourceGroup: Sendable, Hashable, Decodable, Identifiable {
    public enum Kind: Sendable, Hashable {
        case core, module
        case other(String)

        init(wire: String) {
            switch wire {
            case "core": self = .core
            case "module": self = .module
            default: self = .other(wire)
            }
        }
    }

    public var kind: Kind
    /// The module's id; empty for the core.
    public var moduleID: String
    public var mem: Int
    public var cpu: Double
    public var containers: [ResourceContainer]

    enum CodingKeys: String, CodingKey { case kind, id, mem, cpu, containers }

    public init(kind: Kind, moduleID: String = "", mem: Int, cpu: Double, containers: [ResourceContainer]) {
        self.kind = kind
        self.moduleID = moduleID
        self.mem = mem
        self.cpu = cpu
        self.containers = containers
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = Kind(wire: try c.decodeIfPresent(String.self, forKey: .kind) ?? "")
        moduleID = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        mem = try c.decodeBytes(.mem)
        cpu = try c.decodeIfPresent(Double.self, forKey: .cpu) ?? 0
        containers = try c.decodeList([ResourceContainer].self, forKey: .containers)
    }

    /// "core" for the core, else the module's id: a stable identity in a list.
    public var id: String { kind == .core ? "core" : moduleID }
}

/// What a container is for.
public enum ContainerRole: Sendable, Hashable {
    /// A compose service of the hub's own stack (`service` names it).
    case service
    /// The module builder (BuildKit).
    case builder
    /// A tunnel daemon (`tunnel` names it).
    case tunnel
    /// A module's main container.
    case main
    /// One of a module's processes (`process` names it).
    case process
    /// A module's managed database.
    case db
    /// A worker of a module (`worker` is its id, `person` who it runs for).
    case worker
    /// A role of a newer hub.
    case other(String)

    public init(wire: String) {
        switch wire {
        case "service": self = .service
        case "builder": self = .builder
        case "tunnel": self = .tunnel
        case "main": self = .main
        case "process": self = .process
        case "db": self = .db
        case "worker": self = .worker
        default: self = .other(wire)
        }
    }
}

/// The person a worker runs for, as the hub's workers registry knows them: never their family's name.
public struct ContainerPerson: Sendable, Hashable, Decodable {
    public var name: String
    /// The person's `PeoplePalette` index; nil when the hub gives none.
    public var color: Int?

    public init(name: String, color: Int? = nil) {
        self.name = name
        self.color = color
    }

    enum CodingKeys: String, CodingKey { case name, color }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        color = try c.decodeIfPresent(Int.self, forKey: .color)
    }
}

/// A container's last hour, oldest first, one point every `stepS` seconds.
public struct ResourceHistory: Sendable, Hashable, Decodable {
    public var stepS: Int
    public var mem: [Int]
    public var cpu: [Double]

    enum CodingKeys: String, CodingKey {
        case mem, cpu
        case stepS = "step_s"
    }

    public init(stepS: Int, mem: [Int], cpu: [Double]) {
        self.stepS = stepS
        self.mem = mem
        self.cpu = cpu
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        stepS = try c.decodeIfPresent(Int.self, forKey: .stepS) ?? 0
        if let whole = try? c.decodeList([Int].self, forKey: .mem) {
            mem = whole
        } else {
            mem = try c.decodeList([Double].self, forKey: .mem).map { Int($0) }
        }
        cpu = try c.decodeList([Double].self, forKey: .cpu)
    }
}

/// One container of the hub: what it holds without the file cache (`mem`), that cache (`memCache`), its own limit,
/// and its share of the machine's CPU.
public struct ResourceContainer: Sendable, Hashable, Decodable, Identifiable {
    public var name: String
    public var role: ContainerRole
    public var service: String?
    public var process: String?
    public var worker: String?
    public var tunnel: String?
    public var person: ContainerPerson?
    public var mem: Int
    public var memCache: Int
    /// Its own memory limit; 0 when it has none.
    public var memLimit: Int
    public var cpu: Double
    public var startedAt: Date?
    public var peakMem1h: Int?
    public var peakCPU1h: Double?
    /// Only with `?history=1`.
    public var history: ResourceHistory?

    enum CodingKeys: String, CodingKey {
        case name, role, service, process, worker, tunnel, person, mem, cpu, history
        case memCache = "mem_cache"
        case memLimit = "mem_limit"
        case startedAt = "started_at"
        case peakMem1h = "peak_mem_1h"
        case peakCPU1h = "peak_cpu_1h"
    }

    public init(name: String, role: ContainerRole, service: String? = nil, process: String? = nil,
                worker: String? = nil, tunnel: String? = nil, person: ContainerPerson? = nil, mem: Int,
                memCache: Int = 0, memLimit: Int, cpu: Double, startedAt: Date? = nil, peakMem1h: Int? = nil,
                peakCPU1h: Double? = nil, history: ResourceHistory? = nil) {
        self.name = name
        self.role = role
        self.service = service
        self.process = process
        self.worker = worker
        self.tunnel = tunnel
        self.person = person
        self.mem = mem
        self.memCache = memCache
        self.memLimit = memLimit
        self.cpu = cpu
        self.startedAt = startedAt
        self.peakMem1h = peakMem1h
        self.peakCPU1h = peakCPU1h
        self.history = history
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        role = ContainerRole(wire: try c.decodeIfPresent(String.self, forKey: .role) ?? "")
        service = try c.nonEmpty(.service)
        process = try c.nonEmpty(.process)
        worker = try c.nonEmpty(.worker)
        tunnel = try c.nonEmpty(.tunnel)
        person = try c.decodeIfPresent(ContainerPerson.self, forKey: .person)
        mem = try c.decodeBytes(.mem)
        memCache = try c.decodeBytes(.memCache)
        memLimit = try c.decodeBytes(.memLimit)
        cpu = try c.decodeIfPresent(Double.self, forKey: .cpu) ?? 0
        startedAt = try c.decodeIfPresent(Date.self, forKey: .startedAt)
        peakMem1h = try c.decodeIfPresent(Double.self, forKey: .peakMem1h).map { Int($0) }
        peakCPU1h = try c.decodeIfPresent(Double.self, forKey: .peakCPU1h)
        history = try c.decodeIfPresent(ResourceHistory.self, forKey: .history)
    }

    public var id: String { name }

    /// Its memory as a share of its own limit (0...), nil without a limit.
    public var limitShare: Double? { memLimit > 0 ? Double(mem) / Double(memLimit) : nil }
}

// MARK: The disk

/// `GET /api/admin/resources/disk`: measured every few minutes on the server.
public struct DiskUsage: Sendable, Hashable, Decodable {
    public var measuredAt: Date?
    public var disk: DiskTotals
    public var hub: HubDisk
    /// The server's used bytes the hub does not hold.
    public var other: Int
    /// By `total`, descending.
    public var modules: [ModuleDisk]
    /// The hub's core on disk, by item (`ResourceItem`).
    public var core: [DiskItem]
    public var reclaimable: Reclaimable
    public var families: DiskFamilies
    public var clean: CleanStatus

    enum CodingKeys: String, CodingKey {
        case disk, hub, other, modules, core, reclaimable, families, clean
        case measuredAt = "measured_at"
    }

    public init(measuredAt: Date?, disk: DiskTotals, hub: HubDisk, other: Int, modules: [ModuleDisk], core: [DiskItem],
                reclaimable: Reclaimable, families: DiskFamilies, clean: CleanStatus) {
        self.measuredAt = measuredAt
        self.disk = disk
        self.hub = hub
        self.other = other
        self.modules = modules
        self.core = core
        self.reclaimable = reclaimable
        self.families = families
        self.clean = clean
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        measuredAt = try c.decodeIfPresent(Date.self, forKey: .measuredAt)
        disk = try c.decodeIfPresent(DiskTotals.self, forKey: .disk) ?? DiskTotals()
        hub = try c.decodeIfPresent(HubDisk.self, forKey: .hub) ?? HubDisk()
        other = try c.decodeBytes(.other)
        modules = try c.decodeList([ModuleDisk].self, forKey: .modules)
        core = try c.decodeList([DiskItem].self, forKey: .core)
        reclaimable = try c.decodeIfPresent(Reclaimable.self, forKey: .reclaimable) ?? Reclaimable()
        families = try c.decodeIfPresent(DiskFamilies.self, forKey: .families) ?? DiskFamilies()
        clean = try c.decodeIfPresent(CleanStatus.self, forKey: .clean) ?? CleanStatus()
    }
}

/// The file system of the hub's stack folder: `reserved` is what only root may use.
public struct DiskTotals: Sendable, Hashable, Decodable {
    public var total: Int
    public var used: Int
    public var free: Int
    public var reserved: Int

    enum CodingKeys: String, CodingKey { case total, used, free, reserved }

    public init(total: Int = 0, used: Int = 0, free: Int = 0, reserved: Int = 0) {
        self.total = total
        self.used = used
        self.free = free
        self.reserved = reserved
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        total = try c.decodeBytes(.total)
        used = try c.decodeBytes(.used)
        free = try c.decodeBytes(.free)
        reserved = try c.decodeBytes(.reserved)
    }
}

/// The hub on disk by kind; the kinds add up to `total`.
public struct HubDisk: Sendable, Hashable, Decodable {
    public var total: Int
    public var buildCache: Int
    public var images: Int
    public var data: Int
    public var files: Int

    enum CodingKeys: String, CodingKey {
        case total, images, data, files
        case buildCache = "build_cache"
    }

    public init(total: Int = 0, buildCache: Int = 0, images: Int = 0, data: Int = 0, files: Int = 0) {
        self.total = total
        self.buildCache = buildCache
        self.images = images
        self.data = data
        self.files = files
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        total = try c.decodeBytes(.total)
        buildCache = try c.decodeBytes(.buildCache)
        images = try c.decodeBytes(.images)
        data = try c.decodeBytes(.data)
        files = try c.decodeBytes(.files)
    }
}

/// One module on disk: its images (`imageVersions` of them, shared layers once), its database's folder and its
/// files' folder.
public struct ModuleDisk: Sendable, Hashable, Decodable, Identifiable {
    /// The module's id; empty in a module's own resources (`ModuleResources.disk`).
    public var id: String
    public var total: Int
    public var image: Int
    public var imageVersions: Int
    public var db: Int
    public var files: Int

    enum CodingKeys: String, CodingKey {
        case id, total, image, db, files
        case imageVersions = "image_versions"
    }

    public init(id: String = "", total: Int, image: Int, imageVersions: Int, db: Int, files: Int) {
        self.id = id
        self.total = total
        self.image = image
        self.imageVersions = imageVersions
        self.db = db
        self.files = files
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        image = try c.decodeBytes(.image)
        imageVersions = try c.decodeIfPresent(Int.self, forKey: .imageVersions) ?? 0
        db = try c.decodeBytes(.db)
        files = try c.decodeBytes(.files)
        total = c.contains(.total) ? try c.decodeBytes(.total) : image + db + files
    }
}

/// An amount of one disk item (`ResourceItem`).
public struct DiskItem: Sendable, Hashable, Decodable {
    /// The deployer's `Item*` constant: `ResourceItem(wire:)` names it.
    public var item: String
    public var bytes: Int

    enum CodingKeys: String, CodingKey { case item, bytes }

    public init(item: String, bytes: Int) {
        self.item = item
        self.bytes = bytes
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        item = try c.decodeIfPresent(String.self, forKey: .item) ?? ""
        bytes = try c.decodeBytes(.bytes)
    }
}

/// The deployer's disk items (`internal/deployapi/resources.go`, `Item*`).
public enum ResourceItem: Sendable, Hashable {
    /// Docker's build cache of the hub's own images.
    case buildCache
    /// The module builder's state.
    case builderCache
    /// Untagged images no container uses.
    case imagesDangling
    /// The hub's compose services' images in use, and the newest unused one each (rollback).
    case imagesStack
    /// Older unused images of the hub's compose services.
    case imagesStackOld
    /// The managed databases' images.
    case imagesDB
    /// The module builder's image.
    case imagesBuilder
    /// Module images beyond the current and the previous one.
    case imagesModulesOld
    /// The hub's own data: its database, the deployer's state.
    case dataHub
    /// The stack folder's other files.
    case files
    /// An item of a newer deployer.
    case other(String)

    public init(wire: String) {
        switch wire {
        case "build_cache": self = .buildCache
        case "builder_cache": self = .builderCache
        case "images_dangling": self = .imagesDangling
        case "images_stack": self = .imagesStack
        case "images_stack_old": self = .imagesStackOld
        case "images_db": self = .imagesDB
        case "images_builder": self = .imagesBuilder
        case "images_modules_old": self = .imagesModulesOld
        case "data_hub": self = .dataHub
        case "files": self = .files
        default: self = .other(wire)
        }
    }

    /// The kind of the hub's disk the item counts in.
    public var kind: DiskKind {
        switch self {
        case .buildCache, .builderCache: .buildCache
        case .imagesDangling, .imagesStack, .imagesStackOld, .imagesDB, .imagesBuilder, .imagesModulesOld: .images
        case .dataHub: .data
        case .files, .other: .files
        }
    }
}

/// The kinds of the hub's disk (`HubDisk`).
public enum DiskKind: Sendable, Hashable, CaseIterable {
    case buildCache, images, data, files
}

/// What the clean job would remove now.
public struct Reclaimable: Sendable, Hashable, Decodable {
    public var total: Int
    public var items: [DiskItem]

    enum CodingKeys: String, CodingKey { case total, items }

    public init(total: Int = 0, items: [DiskItem] = []) {
        self.total = total
        self.items = items
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        total = try c.decodeBytes(.total)
        items = try c.decodeList([DiskItem].self, forKey: .items)
    }
}

/// The families on disk, from the modules' own usage reports.
public struct DiskFamilies: Sendable, Hashable, Decodable {
    public var items: [FamilyDisk]
    /// What belongs to no family: the modules' shared bytes and the database and file bytes no account claims.
    public var shared: Int
    /// The installed modules that do not report (no `usage`, or the last report failed), by id.
    public var notReporting: [String]

    enum CodingKeys: String, CodingKey {
        case items, shared
        case notReporting = "not_reporting"
    }

    public init(items: [FamilyDisk] = [], shared: Int = 0, notReporting: [String] = []) {
        self.items = items
        self.shared = shared
        self.notReporting = notReporting
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.decodeList([FamilyDisk].self, forKey: .items)
        shared = try c.decodeBytes(.shared)
        notReporting = try c.decodeList([String].self, forKey: .notReporting)
    }
}

/// One family on disk: the sum of the modules' reports for it.
public struct FamilyDisk: Sendable, Hashable, Decodable, Identifiable {
    public struct Module: Sendable, Hashable, Decodable {
        public var id: String
        public var bytes: Int

        enum CodingKeys: String, CodingKey { case id, bytes }

        public init(id: String, bytes: Int) {
            self.id = id
            self.bytes = bytes
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
            bytes = try c.decodeBytes(.bytes)
        }
    }

    public var familyID: String
    public var name: String
    public var bytes: Int
    public var modules: [Module]

    enum CodingKeys: String, CodingKey {
        case name, bytes, modules
        case familyID = "family_id"
    }

    public init(familyID: String, name: String, bytes: Int, modules: [Module]) {
        self.familyID = familyID
        self.name = name
        self.bytes = bytes
        self.modules = modules
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        familyID = try c.decodeIfPresent(String.self, forKey: .familyID) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        bytes = try c.decodeBytes(.bytes)
        modules = try c.decodeList([Module].self, forKey: .modules)
    }

    public var id: String { familyID }
}

/// The clean job: the one running, and the last that finished.
public struct CleanStatus: Sendable, Hashable, Decodable {
    public struct Last: Sendable, Hashable, Decodable {
        public var at: Date
        public var freed: Int

        enum CodingKeys: String, CodingKey { case at, freed }

        public init(at: Date, freed: Int) {
            self.at = at
            self.freed = freed
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            at = try c.decode(Date.self, forKey: .at)
            freed = try c.decodeBytes(.freed)
        }
    }

    public var running: Bool
    /// The running job's id.
    public var job: String?
    public var last: Last?

    enum CodingKeys: String, CodingKey { case running, job, last }

    public init(running: Bool = false, job: String? = nil, last: Last? = nil) {
        self.running = running
        self.job = job
        self.last = last
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        running = try c.decodeIfPresent(Bool.self, forKey: .running) ?? false
        job = try c.nonEmpty(.job)
        last = try c.decodeIfPresent(Last.self, forKey: .last)
    }
}

/// `POST /api/admin/resources/disk/clean`'s 202: the job to follow.
struct CleanStarted: Decodable {
    var job: String
}

/// `GET /api/admin/modules/{id}/resources`: one module's share, for the block on its admin page.
public struct ModuleResources: Sendable, Hashable, Decodable {
    public var id: String
    public var mem: Int
    public var cpu: Double
    /// Its containers' limits together.
    public var memLimit: Int
    public var disk: ModuleDisk?
    public var containers: [ResourceContainer]

    enum CodingKeys: String, CodingKey {
        case id, mem, cpu, disk, containers
        case memLimit = "mem_limit"
    }

    public init(id: String, mem: Int, cpu: Double, memLimit: Int, disk: ModuleDisk?, containers: [ResourceContainer]) {
        self.id = id
        self.mem = mem
        self.cpu = cpu
        self.memLimit = memLimit
        self.disk = disk
        self.containers = containers
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        mem = try c.decodeBytes(.mem)
        cpu = try c.decodeIfPresent(Double.self, forKey: .cpu) ?? 0
        memLimit = try c.decodeBytes(.memLimit)
        disk = try c.decodeIfPresent(ModuleDisk.self, forKey: .disk)
        containers = try c.decodeList([ResourceContainer].self, forKey: .containers)
    }
}

extension KeyedDecodingContainer {
    /// A byte count: an integer, or a number with a fraction (cut), or absent or null (zero).
    func decodeBytes(_ key: Key) throws -> Int {
        guard contains(key), try !decodeNil(forKey: key) else { return 0 }
        if let n = try? decode(Int.self, forKey: key) { return n }
        return Int(try decode(Double.self, forKey: key))
    }

    /// A string that is absent, null or empty reads as nil.
    func nonEmpty(_ key: Key) throws -> String? {
        guard let s = try decodeIfPresent(String.self, forKey: key), !s.isEmpty else { return nil }
        return s
    }
}
