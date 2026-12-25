import Foundation
@testable import HubKit
import Testing

/// The «Ресурсы» page's API (RES-API): the answers decode exactly as the hub writes them (the examples of RES-API.md),
/// the calls go to their routes, the resource alerts read beside the module alerts, and the fake hub keeps the rules.
@Suite("Resources")
struct ResourcesTests {
    // MARK: RES-API.md's examples, verbatim

    static let resourcesJSON = #"""
    {
      "sampled_at": "2026-12-25T05:30:12Z",
      "interval_s": 2,
      "host": {"cpus": 4, "mem_total": 8326922240, "mem_used": 3650722201, "mem_free": 4676200039, "cpu": 14.3},
      "hub": {"mem": 2883584000, "cpu": 12.8, "containers": 20},
      "other": {"mem": 767138201, "cpu": 1.5},
      "groups": [
        {"kind": "core", "mem": 347078656, "cpu": 1.0, "containers": [
          {"name": "fh-hub", "role": "service", "service": "hub", "mem": 28311552, "mem_cache": 0, "mem_limit": 268435456,
           "cpu": 0.35, "started_at": "2026-12-25T00:30:00Z", "peak_mem_1h": 30000000, "peak_cpu_1h": 2.1},
          {"name": "fh-modules", "role": "builder", "mem": 167772160, "mem_cache": 1535115264, "mem_limit": 2147483648, "cpu": 0}
        ]},
        {"kind": "module", "id": "browser", "mem": 1640000000, "cpu": 10.53, "containers": [
          {"name": "fh-mod-browser", "role": "main", "mem": 9437184, "mem_cache": 0, "mem_limit": 402653184, "cpu": 0.03},
          {"name": "fh-mod-browser.w-7f3a", "role": "worker", "worker": "w-7f3a",
           "person": {"name": "Роман", "color": 1}, "mem": 1631584256, "mem_cache": 12582912, "mem_limit": 2147483648,
           "cpu": 10.5, "started_at": "2026-12-25T05:18:00Z", "peak_mem_1h": 1793000000, "peak_cpu_1h": 34.6,
           "history": {"step_s": 10, "mem": [0, 120000000], "cpu": [0, 22.5]}}
        ]}
      ]
    }
    """#

    static let diskJSON = #"""
    {
      "measured_at": "2026-12-25T05:25:00Z",
      "disk": {"total": 78112698368, "used": 47590903808, "free": 26532405248, "reserved": 3989389312},
      "hub": {"total": 43990000000, "build_cache": 20990000000, "images": 19740000000, "data": 2780000000, "files": 480000000},
      "other": 3600903808,
      "modules": [
        {"id": "kindergarten", "total": 4233000000, "image": 4233000000, "image_versions": 2, "db": 0, "files": 1809},
        {"id": "librus", "total": 3003000000, "image": 2506000000, "image_versions": 2, "db": 497497949, "files": 0}
      ],
      "core": [{"item": "build_cache", "bytes": 13310000000}, {"item": "builder_cache", "bytes": 7682000000}],
      "reclaimable": {"total": 18900000000, "items": [{"item": "build_cache", "bytes": 11800000000},
        {"item": "images_dangling", "bytes": 5590000000}, {"item": "images_stack_old", "bytes": 1390000000}]},
      "families": {
        "items": [{"family_id": "a1b2…", "name": "Our family", "bytes": 39845888,
                   "modules": [{"id": "reminders", "bytes": 1200000}]}],
        "shared": 2210000000,
        "not_reporting": ["kindergarten", "browser"]
      },
      "clean": {"running": false, "job": null, "last": {"at": "2026-12-25T07:10:00Z", "freed": 18200000000}}
    }
    """#

    /// RES-API.md's module answer, its `containers` filled with the main example's own (the doc elides them).
    static let moduleJSON = #"""
    {"id": "librus", "mem": 310378496, "cpu": 0.24, "mem_limit": 3456106496,
     "disk": {"total": 3003000000, "image": 2506000000, "image_versions": 2, "db": 497497949, "files": 0},
     "containers": [{"name": "fh-mod-librus", "role": "main", "mem": 9437184, "mem_cache": 0, "mem_limit": 402653184, "cpu": 0.03},
                    {"name": "fh-mod-librus.db", "role": "db", "mem": 104857600, "mem_cache": 0, "mem_limit": 1073741824, "cpu": 0.1},
                    {"name": "fh-mod-librus.fetch", "role": "process", "process": "fetch", "mem": 1048576, "mem_limit": 0, "cpu": 0}]}
    """#

    static let alertsJSON = #"""
    [{"kind":"module","module":"school","account":"acc_kowalscy","since":"2026-12-08T16:00:00.000Z"},
     {"module":"hello","since":"2026-12-08T16:00:00.000Z"},
     {"kind":"memory","module":"browser","role":"worker","container":"fh-mod-browser.w-7f3a","percent":94,"since":"2026-12-25T05:20:00Z"},
     {"kind":"disk","free_percent":8,"since":"2026-12-25T05:00:00Z"},
     {"kind":"a_newer_kind","since":"2026-12-25T05:00:00Z"}]
    """#

    static func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try HubJSON.decoder().decode(type, from: Data(json.utf8))
    }

    // MARK: Decoding

    @Test func theResourcesDecodeAsTheHubWritesThem() throws {
        let r = try Self.decode(ServerResources.self, Self.resourcesJSON)
        #expect(r.sampledAt == HubJSON.parseTime("2026-12-25T05:30:12Z") && r.intervalS == 2)
        #expect(r.host == HostResources(cpus: 4, memTotal: 8_326_922_240, memUsed: 3_650_722_201, memFree: 4_676_200_039, cpu: 14.3))
        #expect(r.hub == HubResources(mem: 2_883_584_000, cpu: 12.8, containers: 20))
        #expect(r.other == OtherResources(mem: 767_138_201, cpu: 1.5))
        #expect(r.groups.map(\.id) == ["core", "browser"])
        #expect(r.core?.kind == .core && r.core?.moduleID == "")
        #expect(r.modules.map(\.moduleID) == ["browser"])

        let hub = try #require(r.core?.containers.first)
        #expect(hub.role == .service && hub.service == "hub" && hub.memLimit == 268_435_456)
        #expect(hub.startedAt == HubJSON.parseTime("2026-12-25T00:30:00Z"))
        #expect(hub.peakMem1h == 30_000_000 && hub.peakCPU1h == 2.1 && hub.history == nil)
        let builder = try #require(r.core?.containers.last)
        #expect(builder.role == .builder && builder.memCache == 1_535_115_264 && builder.startedAt == nil && builder.peakMem1h == nil)

        let worker = try #require(r.modules.first?.containers.last)
        #expect(worker.role == .worker && worker.worker == "w-7f3a")
        #expect(worker.person == ContainerPerson(name: "Роман", color: 1))
        #expect(worker.history == ResourceHistory(stepS: 10, mem: [0, 120_000_000], cpu: [0, 22.5]))
        #expect(worker.limitShare.map { ($0 * 100).rounded() } == 76)
    }

    @Test func aContainerOfANewerHubStaysReadable() throws {
        let c = try Self.decode(ResourceContainer.self, #"""
        {"name":"x","role":"sidecar","mem":1.5,"mem_limit":null,"cpu":0.2,"service":"","person":{"name":"Bob","color":null}}
        """#)
        #expect(c.role == .other("sidecar") && c.mem == 1 && c.memLimit == 0 && c.limitShare == nil)
        #expect(c.service == nil, "an empty service reads as none")
        #expect(c.person == ContainerPerson(name: "Bob", color: nil))
        let bare = try Self.decode(ServerResources.self, #"{"groups":null}"#)
        #expect(bare.groups.isEmpty && bare.host.cpus == 0 && bare.core == nil)
    }

    @Test func theDiskDecodesAsTheHubWritesIt() throws {
        let d = try Self.decode(DiskUsage.self, Self.diskJSON)
        #expect(d.measuredAt == HubJSON.parseTime("2026-12-25T05:25:00Z"))
        #expect(d.disk == DiskTotals(total: 78_112_698_368, used: 47_590_903_808, free: 26_532_405_248, reserved: 3_989_389_312))
        #expect(d.hub == HubDisk(total: 43_990_000_000, buildCache: 20_990_000_000, images: 19_740_000_000,
                                 data: 2_780_000_000, files: 480_000_000))
        #expect(d.other == 3_600_903_808)
        #expect(d.modules.map(\.id) == ["kindergarten", "librus"])
        #expect(d.modules[1] == ModuleDisk(id: "librus", total: 3_003_000_000, image: 2_506_000_000, imageVersions: 2,
                                           db: 497_497_949, files: 0))
        #expect(d.core.map { ResourceItem(wire: $0.item) } == [.buildCache, .builderCache])
        #expect(d.reclaimable.total == 18_900_000_000)
        #expect(d.reclaimable.items.map { ResourceItem(wire: $0.item) } == [.buildCache, .imagesDangling, .imagesStackOld])
        #expect(d.families.items == [FamilyDisk(familyID: "a1b2…", name: "Our family", bytes: 39_845_888,
                                                modules: [FamilyDisk.Module(id: "reminders", bytes: 1_200_000)])])
        #expect(d.families.shared == 2_210_000_000 && d.families.notReporting == ["kindergarten", "browser"])
        #expect(d.clean == CleanStatus(running: false, job: nil,
                                       last: CleanStatus.Last(at: try #require(HubJSON.parseTime("2026-12-25T07:10:00Z")),
                                                              freed: 18_200_000_000)))
    }

    @Test func everyItemHasItsKindAndANewerOneIsKept() {
        let kinds = ["build_cache", "builder_cache", "images_dangling", "images_stack", "images_stack_old", "images_db",
                     "images_builder", "images_modules_old", "data_hub", "files"].map { ResourceItem(wire: $0).kind }
        #expect(kinds == [.buildCache, .buildCache, .images, .images, .images, .images, .images, .images, .data, .files])
        #expect(ResourceItem(wire: "logs") == .other("logs"))
    }

    @Test func aModulesShareDecodes() throws {
        let m = try Self.decode(ModuleResources.self, Self.moduleJSON)
        #expect(m.id == "librus" && m.mem == 310_378_496 && m.cpu == 0.24 && m.memLimit == 3_456_106_496)
        #expect(m.disk == ModuleDisk(total: 3_003_000_000, image: 2_506_000_000, imageVersions: 2, db: 497_497_949, files: 0))
        #expect(m.containers.map(\.role) == [.main, .db, .process])
        #expect(m.containers.last?.process == "fetch")
        let noTotal = try Self.decode(ModuleDisk.self, #"{"image":10,"db":5,"files":1,"image_versions":1}"#)
        #expect(noTotal.total == 16, "a total left out is the parts' sum")
    }

    @Test func resourceAlertsReadBesideTheModuleAlerts() throws {
        let alerts = try Self.decode([ModuleAlert].self, Self.alertsJSON)
        #expect(alerts.map(\.kind) == [.module, .module, .memory, .disk, .other("a_newer_kind")])
        #expect(alerts[1].module == "hello" && alerts[1].account == nil)
        #expect(alerts[2].module == "browser" && alerts[2].role == "worker" && alerts[2].percent == 94)
        #expect(alerts[2].container == "fh-mod-browser.w-7f3a" && alerts[2].account == nil)
        #expect(alerts[3].module == "" && alerts[3].freePercent == 8)
        #expect(alerts.filter(\.kind.isResource).count == 2)
        // Kept in the snapshot and read back.
        let again = try HubJSON.decoder().decode([ModuleAlert].self, from: HubJSON.encoder().encode(alerts))
        #expect(again == alerts)
    }

    // MARK: The calls

    func client(answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome) -> (HubClient, RequestLog) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        return (HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: InMemorySessionStore(),
                          personID: nil, configuration: config), log)
    }

    @Test func theCallsGoToTheirRoutes() async throws {
        let (c, log) = client { r, _ in
            switch r.url?.path {
            case "/api/admin/resources": .answer(.json(200, Self.resourcesJSON))
            case "/api/admin/resources/disk": .answer(.json(200, Self.diskJSON))
            case "/api/admin/resources/disk/clean": .answer(.json(202, #"{"job":"job_42"}"#))
            default: .answer(.json(200, Self.moduleJSON))
            }
        }
        _ = try await c.resources(history: false)
        var (r, _) = try #require(log.last)
        #expect(r.httpMethod == "GET" && r.url?.query == nil)
        _ = try await c.resources(history: true)
        (r, _) = try #require(log.last)
        #expect(r.url?.path == "/api/admin/resources" && r.url?.query == "history=1")
        #expect(try await c.resourcesDisk().reclaimable.total == 18_900_000_000)
        #expect(try await c.cleanDisk() == "job_42")
        (r, _) = try #require(log.last)
        #expect(r.httpMethod == "POST" && r.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(try await c.moduleResources(moduleID: "lib rus").id == "librus")
        (r, _) = try #require(log.last)
        #expect(r.url?.absoluteString.hasSuffix("/api/admin/modules/lib%20rus/resources") == true)
    }

    @Test func theAlertsAreAskedWithEveryKind() async throws {
        let (c, log) = client { _, _ in .answer(.json(200, Self.alertsJSON)) }
        let alerts = try await c.alerts()
        #expect(alerts.map(\.kind) == [.module, .module, .memory, .disk, .other("a_newer_kind")])
        let (r, _) = try #require(log.last)
        #expect(r.url?.path == "/api/admin/alerts" && r.url?.query == "kinds=all")
    }

    @Test func aHubWithoutTheDeployerAnswers503AndABusyCleanIs409() async throws {
        let (c, _) = client { r, _ in
            r.url?.path == "/api/admin/resources/disk/clean"
                ? .answer(.json(409, #"{"error":"busy","message":"a clean job runs"}"#))
                : .answer(.json(503, #"{"error":"deployer_unavailable","message":"no deployer"}"#))
        }
        await #expect { try await c.resources(history: false) } throws: { ($0 as? HubError)?.status == 503 }
        await #expect { try await c.cleanDisk() } throws: { ($0 as? HubError)?.status == 409 }
    }

    // MARK: The fake hub

    @Test func anOlderHubAnswers404() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await #expect { try await hub.resources(history: false) } throws: { ($0 as? HubError)?.code == .notFound }
        await #expect { try await hub.resourcesDisk() } throws: { ($0 as? HubError)?.code == .notFound }
    }

    @Test func theFakeGroupsItsModulesAndSumsTheHub() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerResources()
        let r = try await hub.resources(history: false)
        #expect(r.groups.first?.kind == .core)
        let modules = r.modules
        #expect(Set(modules.map(\.moduleID)) == ["school", "photos", "hello"])
        #expect(modules.map(\.mem) == modules.map(\.mem).sorted(by: >), "modules by memory")
        #expect(r.hub.mem == r.groups.reduce(0) { $0 + $1.mem })
        #expect(r.hub.containers == r.groups.reduce(0) { $0 + $1.containers.count })
        #expect(r.host.memUsed == r.hub.mem + r.other.mem && r.host.memFree == r.host.memTotal - r.host.memUsed)
        #expect(r.groups.allSatisfy { $0.containers.allSatisfy { $0.history == nil } })
        #expect(try await hub.resources(history: true).groups.allSatisfy { $0.containers.allSatisfy { $0.history != nil } })
        let school = try await hub.moduleResources(moduleID: "school")
        #expect(school.containers.contains { $0.role == .worker } && school.disk != nil)
        await #expect { try await hub.moduleResources(moduleID: "nope") } throws: { ($0 as? HubError)?.code == .notFound }
    }

    @Test func theCleanAsksForTheStepUpRunsOnceAndFreesTheSpace() async throws {
        let clock = TestNow()
        let hub = FakeHub(now: { clock.now })
        await hub.offerResources()
        await #expect { try await hub.cleanDisk() } throws: { ($0 as? HubError)?.code == .stepUpRequired }
        await hub.grantStepUp()
        let before = try await hub.resourcesDisk()
        #expect(before.reclaimable.total > 0 && before.clean.last == nil)
        let id = try await hub.cleanDisk()
        #expect(try await hub.resourcesDisk().clean == CleanStatus(running: true, job: id, last: nil))
        await #expect { try await hub.cleanDisk() } throws: { ($0 as? HubError)?.status == 409 }
        clock.advance(10)
        #expect(try await hub.job(id: id).state == .succeeded)
        let after = try await hub.resourcesDisk()
        #expect(after.reclaimable.total == 0 && !after.clean.running)
        #expect(after.clean.last?.freed == before.reclaimable.total)
        #expect(after.disk.free == before.disk.free + before.reclaimable.total)
        #expect(await hub.resourceCleans() == 1)
        #expect(try await hub.adminAudit().first?.action == "resources.clean")
    }

    @Test func theAlertsSampleRaisesBothResourceAlertsAndTheDeployerCanBeDown() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerResources(.alerts)
        let alerts = try await hub.alerts()
        #expect(alerts.map(\.kind) == [.memory, .disk])
        #expect(alerts.allSatisfy { $0.account == nil }, "a resource alert names no family")
        let worker = try await hub.resources(history: false).groups.flatMap(\.containers).first { $0.role == .worker }
        #expect(worker?.limitShare.map { ($0 * 100).rounded() } == 94)
        await hub.offerResources(.unavailable)
        await #expect { try await hub.resources(history: false) } throws: { ($0 as? HubError)?.status == 503 }
    }

    @Test func aMemberIsRefused() async throws {
        let hub = FakeHub(scenario: .member, stepUpFresh: true)
        await hub.offerResources()
        await #expect { try await hub.resources(history: false) } throws: { ($0 as? HubError)?.code == .forbidden }
    }
}

/// A clock a test moves by hand.
final class TestNow: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_798_000_000)
    var now: Date { lock.withLock { t } }
    func advance(_ s: TimeInterval) { lock.withLock { t = t.addingTimeInterval(s) } }
}
