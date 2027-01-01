import Foundation
import Testing
@testable import HubKit

/// Every screen of the catalogue on a hub whose answers come at different times: it goes from nothing to whole in one
/// change, reading it again changes nothing, and what the snapshot keeps of it is enough for the first frame of the next
/// launch.
@MainActor
@Suite("Screens: each in one frame")
struct ScreensTests {
    /// The screens of a person, and those the next launch draws whole from the snapshot alone.
    static func screens(superadmin: Bool, owner: Bool) -> [(screen: Screen, kept: Bool)] {
        var all: [(Screen, Bool)] = [
            (.bar, true), (.services, true), (.family, true), (.passkeys, true), (.sessions, true), (.notify, true),
            (.audit(hub: false), false),
        ]
        if owner { all.append((.tunnel(.family), false)) }
        if superadmin {
            all += [(.admin, true), (.allowlist, true), (.alerts, false), (.audit(hub: true), false),
                    (.tunnel(.hub), false), (.adminModule("school"), false),
                    (.release("school"), false), (.afterJob(on: "school"), false), (.moduleNow("school"), false),
                    (.resources, false), (.resourcesNow(history: false), false), (.resourcesNow(history: true), false)]
        }
        return all
    }

    @MainActor
    final class Phone {
        let hub: FakeHub
        var document: DiscoveryDocument?
        var snapshot: HubSnapshot
        var start: HubSnapshot?
        var changes: [HubData.Change] = []
        private var calls = 0

        /// A phone of `hub`, which offers everything a hub can: resources, sessions, tunnels.
        init(_ hub: FakeHub, personID: String) async {
            self.hub = hub
            await hub.offerResources()
            await hub.offerWorkers(running: true)
            snapshot = HubSnapshot(origin: hub.origin, personID: personID)
            if case .document(let document)? = try? await hub.discovery() { self.document = document }
        }

        /// The changes so far of something `screen` draws; they are forgotten.
        func changes(of screen: Screen, in data: HubData) -> [HubData.Change] {
            defer { changes = [] }
            let drawn = data.keys(of: screen)
            return changes.filter { !$0.keys.isDisjoint(with: drawn) }
        }

        /// The app's data on this phone: every answer takes another time than the one before it.
        func launch() -> HubData {
            changes = []
            return HubData(host: HubData.Host(
                call: { [self] _, body in
                    calls += 1
                    try? await Task.sleep(for: .milliseconds([7, 1, 19, 4, 11, 0, 23, 2][calls % 8]))
                    return try await body(hub)
                },
                document: { self.document },
                snapshot: { self.start },
                keep: { $0(&self.snapshot) },
                show: { change, apply in
                    self.changes.append(change)
                    apply()
                }))
        }
    }

    @Test("nothing, then whole, in one change", arguments: [FakeHub.Scenario.default, .member, .personal, .trouble, .demo])
    func whole(_ scenario: FakeHub.Scenario) async throws {
        let hub = FakeHub(scenario: scenario)
        let me = try await hub.me()
        let phone = await Phone(hub, personID: me.person.id)
        for (screen, _) in Self.screens(superadmin: me.person.superadmin, owner: me.person.role == .owner) {
            let data = phone.launch()
            #expect(!data.isWhole(screen), "\(screen.name) starts unknown")
            await data.refresh(screen)
            #expect(data.isWhole(screen), "\(screen.name) is whole after its read")
            #expect(data.failure(of: screen) == nil, "\(screen.name): \(String(describing: data.failure(of: screen)))")
            #expect(phone.changes.count == 1, "\(screen.name) came in \(phone.changes.count) changes")
            #expect(phone.changes.first?.isFirst == true)
        }
    }

    @Test("reading it again changes nothing; the next launch draws it from the snapshot",
          arguments: [FakeHub.Scenario.default, .member, .personal, .trouble, .demo])
    func again(_ scenario: FakeHub.Scenario) async throws {
        let now = Date(timeIntervalSince1970: 1_796_000_000)
        let hub = FakeHub(scenario: scenario, now: { now })
        let me = try await hub.me()
        let phone = await Phone(hub, personID: me.person.id)
        let screens = Self.screens(superadmin: me.person.superadmin, owner: me.person.role == .owner)
        let data = phone.launch()
        for (screen, _) in screens { await data.refresh(screen) }
        phone.changes = []
        for (screen, _) in screens where !screen.name.hasPrefix("admin.resources") {
            await data.refresh(screen, maxAge: .zero)
            let seen = phone.changes(of: screen, in: data)
            #expect(seen.isEmpty, "\(screen.name) changed: \(seen)")
        }
        // The file as it is read back.
        let file = try HubJSON.encoder().encode(phone.snapshot)
        phone.start = try HubJSON.decoder().decode(HubSnapshot.self, from: file)
        let next = phone.launch()
        for (screen, kept) in screens {
            await next.prime(screen)
            // The icons' files are not on a test's disk: they are asked for.
            guard kept, !needsIcons(screen) else { continue }
            #expect(next.isWhole(screen), "\(screen.name) is whole in the first frame")
            await next.refresh(screen)
            let seen = phone.changes(of: screen, in: next)
            #expect(seen.isEmpty, "\(screen.name) changed after the first frame: \(seen)")
        }
    }

    private func needsIcons(_ screen: Screen) -> Bool { ["services", "notify", "admin"].contains(screen.name) }

    @Test("a snapshot of app 1.5.0 is read, and only what it lacks is waited for")
    func olderFile() throws {
        let origin = HubOrigin("https://hub.example.org")!
        var snapshot = HubSnapshot(origin: origin, personID: "per_alice")
        snapshot.serviceDetails = ["school": "down"]
        var file = try JSONSerialization.jsonObject(with: try HubJSON.encoder().encode(snapshot)) as? [String: Any] ?? [:]
        for added in ["bundle", "none", "tunnelPhases", "tabShapes", "pageShapes"] { file[added] = nil }
        let data = try JSONSerialization.data(withJSONObject: file)
        let read = try HubJSON.decoder().decode(HubSnapshot.self, from: data)
        #expect(read == snapshot)
    }
}
