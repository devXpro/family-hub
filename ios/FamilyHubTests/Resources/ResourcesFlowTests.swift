import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// «Ресурсы» on a fake hub: the Admin row's numbers and its hiding on an older hub, the page's reads, and the clean
/// flow's states (Face ID, a cancelled Face ID, a busy deployer, the job to its end).
@Suite("Resources: store, page and clean flow")
@MainActor
struct ResourcesFlowTests {
    let clock = TestClock()
    let fake: FakeHub
    let app: TestApp
    let hub: ActiveHub

    init() async throws {
        let clock = clock
        fake = FakeHub(stepUpFresh: true, origin: TestOrigins.main, now: { clock.now })
        app = await TestApp.make([fake])
        hub = try #require(app.model.active)
    }

    // MARK: The Admin row

    @Test func anOlderHubHasNoRow() async {
        let store = AdminStore(hub: hub)
        await store.refresh()
        #expect(store.resources == nil && hub.data.isAnswered(.resourcesGlance))
    }

    @Test func theRowSaysTheHubsMemoryAndCPUAndCountsResourceAlerts() async throws {
        let (_, store) = try await offered(.alerts)
        await store.refresh()
        let expected = try await fake.resources(history: false).hub
        #expect(store.resources?.mem == expected.mem && store.resources?.cpu == expected.cpu)
        #expect(store.resourceAlerts.map(\.kind) == [.memory, .disk])
        #expect(store.alerts(of: "school").isEmpty, "a memory alert is no module alert")
    }

    @Test func aDownDeployerKeepsTheRowWithoutNumbers() async throws {
        let (_, store) = try await offered(.unavailable)
        await store.refresh()
        #expect(store.resources == ResourcesGlance(nil))
    }

    /// The tab on a hub that has the page; what was read before it had it is forgotten.
    private func offered(_ sample: FakeResourcesSample = .production) async throws -> (HubData, AdminStore) {
        await fake.offerResources(sample)
        hub.data.reset()
        return (hub.data, AdminStore(hub: hub))
    }

    // MARK: The page

    @Test func thePageKnowsAllFourSectionsBeforeItIsDrawn() async throws {
        let (data, _) = try await offered()
        #expect(!data.isWhole(.resources))
        await data.refresh(.resources)
        #expect(data.isWhole(.resources))
        #expect(data[.resources(history: true)]?.groups.flatMap(\.containers).allSatisfy { $0.history != nil } == true,
                "«Модули» has the history")
        #expect(data[.resources(history: false)]?.groups.first?.kind == .core)
        #expect(data[.disk]?.reclaimable.total ?? 0 > 0)
    }

    @Test func theDeployersOutageIsToldApart() async throws {
        let (data, _) = try await offered(.unavailable)
        await data.refresh(.resources)
        #expect(ResourcesView.isUnavailable(try #require(data.failure(.resources(history: false)))))
        #expect(!ResourcesView.isUnavailable(HubError.offline))
    }

    // MARK: The clean flow

    @Test func aCleanAsksForFaceIDRunsTheJobAndTheCardFollowsIt() async throws {
        let (data, _) = try await offered()
        await data.refresh(.resources)
        await fake.expireStepUp()
        let flow = CleanFlow(hub: hub)
        #expect(flow.job == nil)
        await flow.start(size: "≈ 18 GB")
        #expect(app.ceremony.count == 1)
        #expect(app.ceremony.reasons.first?.contains("free up ≈ 18 GB") == true)
        let job = try #require(flow.job)
        #expect(job.outcome == nil && !flow.busy)
        #expect(job.job?.stepRows.isEmpty == false, "the steps are there when the question goes")
        #expect(await fake.resourceCleans() == 1)
        clock.advance(10)
        await job.run(on: hub)
        #expect(job.outcome == .succeeded)
        // The disk was read before the end was shown.
        let disk = try #require(data[.disk])
        #expect(ResDisk.card(disk) == .cleaned(freed: 18_780_000_000, at: try #require(disk.clean.last?.at)))
    }

    @Test func aCancelledFaceIDGoesBackToTheQuestionAndCleansNothing() async throws {
        _ = try await offered()
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        let flow = CleanFlow(hub: hub)
        await flow.start(size: "≈ 18 GB")
        #expect(flow.job == nil && flow.problem == nil && !flow.busy)
        #expect(await fake.resourceCleans() == 0)
    }

    @Test func aBusyDeployerSaysSoAndKeepsTheQuestion() async throws {
        _ = try await offered()
        _ = try await fake.cleanDisk()
        let flow = CleanFlow(hub: hub)
        await flow.start(size: "≈ 18 GB")
        #expect(flow.job == nil)
        #expect(flow.problem == String(localized: L.Res.cleanBusy))
    }

    @Test func aRunningCleanOpensOnItsJob() {
        let flow = CleanFlow(hub: hub, job: "job_7")
        #expect(flow.job?.id == "job_7" && !flow.busy)
    }
}
