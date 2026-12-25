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
        let store = AdminStore()
        store.bind(hub)
        await store.refreshAll()
        #expect(store.resourcesOffered == false && store.resources == nil)
    }

    @Test func theRowSaysTheHubsMemoryAndCPUAndCountsResourceAlerts() async throws {
        await fake.offerResources(.alerts)
        let store = AdminStore()
        store.bind(hub)
        await store.refreshAll()
        #expect(store.resourcesOffered == true)
        let expected = try await fake.resources(history: false).hub
        #expect(store.resources == expected)
        #expect(store.resourceAlerts.map(\.kind) == [.memory, .disk])
        #expect(store.alerts(of: "school").isEmpty, "a memory alert is no module alert")
    }

    @Test func aDownDeployerKeepsTheRowWithoutNumbers() async {
        await fake.offerResources(.unavailable)
        let store = AdminStore()
        store.bind(hub)
        await store.refreshResources()
        #expect(store.resourcesOffered == true && store.resources == nil)
    }

    // MARK: The page

    @Test func thePageReadsTheLiveNumbersAndTheDiskAndTellsTheRow() async throws {
        await fake.offerResources()
        let model = ResourcesModel(tab: .modules)
        model.bind(hub)
        var told: ServerResources?
        model.onResources = { told = $0 }
        await model.refreshResources()
        #expect(model.resources?.groups.first?.kind == .core && told == model.resources)
        #expect(model.resources?.groups.flatMap(\.containers).allSatisfy { $0.history != nil } == true,
                "«Модули» asks for the history")
        model.tab = .overview
        await model.refreshResources()
        #expect(model.resources?.groups.flatMap(\.containers).allSatisfy { $0.history == nil } == true)
        await model.refreshDisk()
        #expect(model.disk?.reclaimable.total ?? 0 > 0)
    }

    @Test func theDeployersOutageIsToldApart() async {
        await fake.offerResources(.unavailable)
        let model = ResourcesModel()
        model.bind(hub)
        await model.refreshResources()
        #expect(model.resources == nil && ResourcesModel.isUnavailable(model.resourcesError))
        #expect(!ResourcesModel.isUnavailable(HubError.offline))
    }

    // MARK: The clean flow

    @Test func aCleanAsksForFaceIDRunsTheJobAndEnds() async throws {
        await fake.offerResources()
        await fake.expireStepUp()
        let flow = CleanFlow()
        #expect(flow.phase == .confirm)
        await flow.start(on: hub, size: "≈ 18 GB")
        #expect(app.ceremony.count == 1)
        #expect(app.ceremony.reasons.first?.contains("free up ≈ 18 GB") == true)
        guard case .running(let id) = flow.phase else {
            Issue.record("expected the job, got \(flow.phase)")
            return
        }
        #expect(await fake.resourceCleans() == 1)
        clock.advance(10)
        let job = try await fake.job(id: id)
        flow.ended(job)
        #expect(flow.phase == .done)
        let disk = try await fake.resourcesDisk()
        #expect(ResDisk.card(disk) == .cleaned(freed: 18_780_000_000, at: try #require(disk.clean.last?.at)))
    }

    @Test func aCancelledFaceIDGoesBackToTheQuestionAndCleansNothing() async {
        await fake.offerResources()
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        let flow = CleanFlow()
        await flow.start(on: hub, size: "≈ 18 GB")
        #expect(flow.phase == .confirm && flow.problem == nil)
        #expect(await fake.resourceCleans() == 0)
    }

    @Test func aBusyDeployerSaysSoAndKeepsTheQuestion() async throws {
        await fake.offerResources()
        _ = try await fake.cleanDisk()
        let flow = CleanFlow()
        await flow.start(on: hub, size: "≈ 18 GB")
        #expect(flow.phase == .confirm)
        #expect(flow.problem == String(localized: L.Res.cleanBusy))
    }

    @Test func aRunningCleanOpensOnItsJobAndAFailedJobSaysSo() {
        let flow = CleanFlow(job: "job_7")
        #expect(flow.phase == .running("job_7") && !flow.busy)
        flow.ended(Job(id: "job_7", module: "", kind: "clean", state: .failed, steps: [], startedAt: .now))
        #expect(flow.phase == .failed)
    }
}
