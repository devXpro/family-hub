import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Setup codes (docs/CONTRACT.md "Setup codes") on FakeHub's linked-device sample: a phone number, then a step that
/// only shows a pairing code and waits; and a module with nothing to set up (`has_setup: false`): no Setup row, never
/// "Needs setup".
@Suite("Services: setup codes and modules without a setup")
@MainActor
struct SetupCodeTests {
    @MainActor final class StateBox {
        var states: [SetupState] = []
    }

    private func ready(_ scenario: FakeHub.Scenario = .default, linking: SetupCodeLinking? = .onCheck,
                       stage: (FakeHub) async -> Void = { _ in })
        async throws -> (TestApp, ServicesModel, FakeHub) {
        let fake = FakeHub(scenario: scenario, stepUpFresh: true, origin: TestOrigins.main)
        if let linking { await fake.offerSetupCode(linking) }
        await stage(fake)
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        let model = ServicesModel(hub: hub, app: app.model)
        await model.load()
        return (app, model, fake)
    }

    private func form(_ linking: SetupCodeLinking = .onCheck) async throws -> (SetupForm, FakeHub, StateBox) {
        let (app, model, fake) = try await ready(linking: linking)
        let hub = try #require(app.model.active)
        let card = try #require(model.card("linked"))
        let box = StateBox()
        let form = SetupForm(card: card, hub: hub) { box.states.append($0) }
        await form.load()
        return (form, fake, box)
    }

    /// The form past the phone step, on the code.
    private func waiting(_ linking: SetupCodeLinking = .onCheck) async throws -> (SetupForm, FakeHub, StateBox) {
        let (form, fake, box) = try await form(linking)
        form.values = ["phone": "+48 600 000 000"]
        #expect(await form.submit() == .stays)
        return (form, fake, box)
    }

    // MARK: The code step

    @Test func thePhoneStepIsAnOrdinaryStep() async throws {
        let (form, _, _) = try await form()
        #expect(form.at?.index == 0 && !form.isWaiting)
        #expect(form.typedFields.map(\.key) == ["phone"])
        #expect(!form.canSubmit)
        form.values = ["phone": "1"]
        #expect(form.canSubmit)
    }

    @Test func theCodeStepShowsTheCodeAndWaits() async throws {
        let (form, _, _) = try await waiting()
        #expect(form.at?.index == 1)
        #expect(form.isWaiting && form.isDrawable)
        let field = try #require(form.fields.first)
        #expect(field.type == .code && form.code(field) == "K7QM-2X9P")
        #expect(form.typedFields.isEmpty)
        // No ✓: the step has nothing to send; "Check" is its button.
        #expect(!form.canSubmit && !form.isDirty)
        #expect(form.note == "Type this code on your other device: Settings → Linked devices.")
        #expect(form.offersStartOver)
    }

    @Test func checkSendsNoValuesAndFinishes() async throws {
        let (form, fake, box) = try await waiting()
        #expect(await form.check() == .saved)
        #expect(form.state?.configured == true && form.isFinishedSteps && !form.isWaiting)
        #expect(await fake.receivedSetupPuts() == ["linked:phone", "linked:"])
        #expect(box.states.last?.configured == true)
    }

    @Test func aReadAgainThatFindsItLinkedFinishes() async throws {
        let (form, fake, box) = try await waiting(.afterReads(2))
        let told = box.states.count
        await form.reread()
        #expect(form.isWaiting, "the first read: still waiting")
        #expect(box.states.count == told, "nothing changed: the services are not told")
        await form.reread()
        #expect(form.isFinishedSteps)
        #expect(box.states.count == told + 1 && box.states.last?.configured == true)
        // Reads are GETs: the hub got the phone step's PUT only.
        #expect(await fake.receivedSetupPuts() == ["linked:phone"])
        // A finished setup is not read again.
        await form.reread()
        #expect(box.states.count == told + 1)
    }

    @Test func aRateLimitedReadKeepsWaitingAndWaitsAsTheHubSays() async throws {
        let (form, fake, box) = try await waiting(.afterReads(2))
        await fake.limitCodeStepReads(0, retryAfter: 30)
        await form.reread()
        #expect(form.isWaiting && form.error == nil, "a 429 is still waiting, never an error")
        let until = try #require(form.pausedUntil)
        #expect(until.timeIntervalSinceNow > 25)
        // Until then no read goes out: lifting the limit changes nothing yet.
        await fake.limitCodeStepReads(nil)
        await form.reread()
        await form.reread()
        #expect(form.isWaiting && box.states.last?.configured != true)
        // "Check" refused the same way keeps waiting too.
        await fake.limitCodeStepReads(0, retryAfter: 30)
        #expect(await form.check() == .stays)
        #expect(form.error == nil && form.isWaiting)
    }

    @Test func readsNeverLinkWhenOnlyCheckDoes() async throws {
        let (form, _, box) = try await waiting(.onCheck)
        let told = box.states.count
        for _ in 0..<3 { await form.reread() }
        #expect(form.isWaiting && box.states.count == told)
    }

    @Test func startOverAndSignOutNeverSendACodesKey() async throws {
        let (form, fake, _) = try await waiting()
        #expect(await form.clear(.startOver))
        #expect(form.at?.index == 0)
        form.values = ["phone": "1"]
        _ = await form.submit()
        #expect(await form.check() == .saved)
        #expect(await form.clear(.signOut))
        // Each clear is every key but the code's: FakeHub refuses a PUT that names one (400).
        #expect(await fake.receivedSetupPuts() == ["linked:phone", "linked:phone", "linked:phone", "linked:", "linked:phone"])
        #expect(form.error == nil)
    }

    @Test func thePayloadLeavesACodeOut() throws {
        let fields = [
            SetupField(key: "phone", label: LocalizedText(plain: "Phone"), type: .text, required: true, set: false),
            SetupField(key: "pairing", label: LocalizedText(plain: "Code"), type: .code, required: false, set: false),
        ]
        let out = try SetupForm.payload(fields: fields, values: ["phone": "1", "pairing": "K7QM"], key: nil,
                                        module: "linked", me: nil)
        #expect(out == ["phone": "1"])
    }

    @Test func leavingSendsEveryKeyButTheCodes() async throws {
        let (_, model, fake) = try await ready()
        let card = try #require(model.card("linked"))
        #expect(await model.leave(card))
        #expect(await fake.receivedSetupPuts() == ["linked:phone"])
    }

    // MARK: has_setup

    @Test func aFamilysModuleWithNothingToSetUpHasNoSetupRow() async throws {
        let (_, model, _) = try await ready(linking: nil) { await $0.dropSetup(module: "school") }
        let school = try #require(model.card("school"))
        let photos = try #require(model.card("photos"))
        #expect(school.module?.hasSetup == false && photos.module?.hasSetup == true)
        #expect(!model.hasSetupRow(school))
        #expect(model.hasSetupRow(photos))
        #expect(model.look(school) == .ok)
    }

    @Test func aPersonalModuleWithNothingToSetUpIsNeverNeedsSetup() async throws {
        let (_, model, _) = try await ready(.personal, linking: nil) { await $0.dropSetup(module: "notes") }
        let notes = try #require(model.card("notes"))
        #expect(!model.hasSetupRow(notes))
        #expect(model.look(notes) == .ok)
        #expect(model.ownSetup["notes"] == nil, "its own setup is not read")
    }

    @Test func aHubThatDoesNotSayKeepsTheRow() async throws {
        let (_, model, _) = try await ready(.personal, linking: nil)
        let notes = try #require(model.card("notes"))
        #expect(model.hasSetupRow(notes))
        #expect(model.look(notes) == .setup)
        // A module of an older hub (no has_setup) that is not configured still needs setup.
        let old = AccountModule(id: "x", name: "X", description: "", enabled: true, configured: false, healthy: true,
                                mcpURL: "")
        #expect(ActiveHub.Badges.services([old], owner: true) == 1)
    }

    @Test func theBadgeNeverCountsAModuleWithNothingToSetUp() {
        func module(_ id: String, configured: Bool, healthy: Bool, personal: Bool = false) -> AccountModule {
            AccountModule(id: id, name: id, description: "", enabled: true, configured: configured, healthy: healthy,
                          mcpURL: "", setupScope: personal ? .person : .account, hasSetup: false)
        }
        let modules = [
            module("vault", configured: false, healthy: true),
            module("reminders", configured: false, healthy: true, personal: true),
            module("down", configured: false, healthy: false),
        ]
        #expect(ActiveHub.Badges.services(modules, owner: true) == 1)
        #expect(ActiveHub.Badges.services(modules, owner: false) == 1)
    }
}
