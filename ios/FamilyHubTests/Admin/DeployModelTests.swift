import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// A5: where it comes from → the plan → deploy → the job.
@Suite("Deploy flow")
@MainActor
struct DeployModelTests {
    let clock = TestClock()
    let fake: FakeHub
    let app: TestApp
    let hub: ActiveHub
    let store = AdminStore()

    init() async throws {
        let clock = clock
        fake = FakeHub(stepUpFresh: true, origin: TestOrigins.builtIn, now: { clock.now })
        app = await TestApp.make([fake])
        hub = try #require(app.model.active)
        store.bind(hub)
        await store.refreshModules()
    }

    private func model(_ start: DeployStart = DeployStart()) -> DeployModel {
        DeployModel(start: start, hub: hub, store: store)
    }

    private func plan(_ model: DeployModel) throws -> PlanResponse {
        guard case .plan(let plan) = model.phase else { throw CancellationError() }
        return plan
    }

    @Test func aNewModuleStartsOnTheSourceForm() async throws {
        let model = model()
        await model.begin()
        guard case .source = model.phase else { Issue.record("expected the source form"); return }
        #expect(model.ref == "main")
    }

    @Test func theRepoIsJudgedOnlyWhenCheckIsPressed() async throws {
        let model = model()
        await model.begin()
        model.repo = "not a repo"
        #expect(!model.repoError)
        await model.submitSource()
        #expect(model.repoError)
        guard case .source = model.phase else { Issue.record("a bad repo must stay on the form"); return }
        model.repoEdited()
        #expect(!model.repoError)
    }

    @Test func anAllowedRepoIsPlannedAtItsRef() async throws {
        let model = model()
        await model.begin()
        model.repo = "https://github.com/example/hello.git"
        await model.submitSource()
        let plan = try plan(model)
        #expect(plan.allowed && plan.manifest.id == "hello")
        #expect(model.source == .init(repo: "github.com/example/hello", ref: "main"))
        #expect(!model.isBlocked(plan))
    }

    @Test func aRepoThatIsNotAllowedGetsTheNotAllowedPlan() async throws {
        let model = model()
        await model.begin()
        model.repo = "example/unknown-thing"
        await model.submitSource()
        #expect(try !plan(model).allowed)
        #expect(model.isBlocked(try plan(model)))
    }

    @Test func aFatalFindingBlocksTheInstallButAWarningDoesNot() async throws {
        let model = model()
        let manifest = Manifest(id: "x", name: "X", description: "", version: "1.0.0")
        func plan(_ problems: [Problem]) -> PlanResponse {
            PlanResponse(allowed: true, commit: String(repeating: "a", count: 40), manifest: manifest, problems: problems)
        }
        #expect(model.isBlocked(plan([Problem(code: "manifest.tools", message: "m", fatal: true)])))
        #expect(!model.isBlocked(plan([Problem(code: "egress.host", message: "m", fatal: false)])))
        #expect(!model.isBlocked(plan([])))
    }

    @Test func editingTheSourceComesBackToTheFormWithItsValues() async throws {
        let model = model(DeployStart(repo: "github.com/example/hello", ref: "main"))
        await model.begin()
        model.editSource()
        guard case .source = model.phase else { Issue.record("expected the form"); return }
        #expect(model.repo == "github.com/example/hello")
    }

    @Test func anUpdatePlansTheLatestReleaseAtOnce() async throws {
        let model = model(DeployStart(module: "school"))
        await model.begin()
        let plan = try plan(model)
        #expect(model.source?.ref == "v1.5.0")
        #expect(plan.tag == "v1.5.0")
        #expect(model.target(of: plan)?.id == "school")
        #expect(!model.isInstalled(plan))
        #expect(model.current?.id == "school")
    }

    @Test func aPlanOfTheRunningVersionOffersNothingToDeploy() async throws {
        let model = model(DeployStart(module: "photos"))
        await model.begin()
        let plan = try plan(model)
        #expect(model.isInstalled(plan))
        #expect(model.secretNames(plan).isEmpty)
    }

    @Test func aModuleThatIsNotInstalledStartsOnTheForm() async throws {
        let model = model(DeployStart(module: "weather"))
        await model.begin()
        guard case .source = model.phase else { Issue.record("expected the form"); return }
        #expect(model.current == nil)
    }

    @Test func installingSendsOnlyTheSecretsThatWereFilledAndFollowsTheJob() async throws {
        let model = model(DeployStart(repo: "github.com/example/weather-mcp", ref: "main"))
        await model.begin()
        let plan = try plan(model)
        #expect(model.secretNames(plan) == ["API_TOKEN"])
        model.secrets = ["API_TOKEN": "", "OTHER": "x"]
        await model.deploy(plan)
        guard case .job = model.phase else { Issue.record("expected the job"); return }
        let job = try #require(model.jobModel)
        #expect(job.job?.kind == "deploy")
        clock.advance(60)
        await job.run(on: hub)
        #expect(model.jobEnd == .succeeded)
        #expect(store.module("weather-mcp")?.state == .running)
    }

    @Test func deployAsksForFaceIDWithTheModulesNameAndStaysQuietWhenCancelled() async throws {
        let model = model(DeployStart(repo: "github.com/example/hello", ref: "main"))
        await model.begin()
        let plan = try plan(model)
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        await model.deploy(plan)
        guard case .plan = model.phase else { Issue.record("a cancelled Face ID stays on the plan"); return }
        #expect(model.error == nil)
        app.ceremony.failure = nil
        await model.deploy(plan)
        #expect(app.ceremony.reasons.last?.contains("update") == true)
    }

    @Test func aFailedJobCanBePlannedAgain() async throws {
        let model = model(DeployStart(repo: "github.com/example/broken-module", ref: "main"))
        await model.begin()
        let plan = try plan(model)
        await model.deploy(plan)
        let job = try #require(model.jobModel)
        clock.advance(60)
        await job.run(on: hub)
        #expect(model.jobEnd == .failed)
        #expect(job.job?.stepRows.contains { $0.look == .failed } == true)
        await model.retryAfterFailure()
        #expect(model.jobModel == nil)
        guard case .plan = model.phase else { Issue.record("expected the plan again"); return }
    }

    @Test func aPlanErrorOffersRetry() async throws {
        let scripted = ScriptedHub(fake)
        let other = FakeHub(stepUpFresh: true, origin: TestOrigins.second)
        let scriptedOther = ScriptedHub(other)
        let app = await TestApp.make([other], scripted: [scriptedOther])
        let store = AdminStore()
        let hub = try #require(app.model.active)
        store.bind(hub)
        _ = scripted
        await scriptedOther.fail("plan", with: HubError.unreachable())
        let model = DeployModel(start: DeployStart(repo: "github.com/example/hello", ref: "main"), hub: hub, store: store)
        await model.begin()
        guard case .planFailed = model.phase else { Issue.record("expected a failure"); return }
        await model.retryPlan()
        #expect(try plan(model).allowed)
    }
}
