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

    private func ready(_ scenario: FakeHub.Scenario = .default, linking: SetupCodeLinking? = .never,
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

    private func form(_ linking: SetupCodeLinking = .never) async throws -> (SetupForm, FakeHub, StateBox) {
        let (app, model, fake) = try await ready(linking: linking)
        let hub = try #require(app.model.active)
        let card = try #require(model.card("linked"))
        let box = StateBox()
        let form = SetupForm(card: card, hub: hub) { box.states.append($0) }
        await form.load()
        return (form, fake, box)
    }

    /// The form past the phone step, on the code.
    private func waiting(_ linking: SetupCodeLinking = .never) async throws -> (SetupForm, FakeHub, StateBox) {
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

    /// The services are read again behind the sheet; the step that came does not wait for that, and nobody pressed its
    /// «Check».
    @Test func theStepThatComesIsReadyAtOnce() async throws {
        let (app, model, _) = try await ready()
        let hub = try #require(app.model.active)
        let card = try #require(model.card("linked"))
        var seen: [Bool] = []
        weak var shown: SetupForm?
        let form = SetupForm(card: card, hub: hub) { _ in
            guard let shown else { return }
            seen.append(shown.isWaiting && !shown.saving && !shown.checking && shown.canCheck)
        }
        shown = form
        await form.load()
        form.values = ["phone": "+48 600 000 000"]
        #expect(await form.submit() == .stays)
        #expect(seen == [true])
        await form.reread()
        #expect(!form.checking && !form.saving)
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

    @Test func checkIsAReadAndFinishesInPlace() async throws {
        let (form, fake, box) = try await waiting(.afterReads(1))
        await form.check()
        // The done card in place, as after the sheet's own re-read: no PUT, no step-up.
        #expect(form.state?.configured == true && form.isFinishedSteps && !form.isWaiting)
        #expect(await fake.receivedSetupPuts() == ["linked:phone"])
        #expect(box.states.last?.configured == true)
        #expect(form.error == nil)
    }

    @Test func checkThatFindsNothingNewKeepsWaiting() async throws {
        let (form, fake, box) = try await waiting()
        let told = box.states.count
        await form.check()
        #expect(form.isWaiting && box.states.count == told)
        #expect(await fake.receivedSetupPuts() == ["linked:phone"])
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
        // "Check" is off until then, and refused the same way it keeps waiting too.
        #expect(!form.canCheck)
        await form.check()
        #expect(form.isWaiting && box.states.last?.configured != true)
    }

    @Test func aRateLimitedCheckKeepsWaitingAndTurnsCheckOff() async throws {
        let (form, fake, _) = try await waiting()
        await fake.limitCodeStepReads(0, retryAfter: 30)
        #expect(form.canCheck)
        await form.check()
        #expect(form.error == nil && form.isWaiting, "a 429 is still waiting, never an error")
        #expect(!form.canCheck && form.pausedUntil != nil)
    }

    @Test func retryAfterIsHeldWithinThreeAndSixtySeconds() {
        #expect(SetupForm.pauseSeconds(nil) == 10)
        #expect(SetupForm.pauseSeconds(0) == 3 && SetupForm.pauseSeconds(1) == 3)
        #expect(SetupForm.pauseSeconds(30) == 30)
        #expect(SetupForm.pauseSeconds(61) == 60 && SetupForm.pauseSeconds(2_147_484) == 60 && SetupForm.pauseSeconds(.max) == 60)
    }

    @Test func fiveFailedReadsInARowStopTheReadsAndKeepTheCode() async throws {
        let (form, fake, box) = try await waiting(.afterReads(1))
        await fake.failCodeStepReads(true)
        for _ in 0..<(SetupForm.maxFailedReads - 1) { await form.reread() }
        #expect(!form.readsStopped, "a few failures say nothing")
        await form.reread()
        #expect(form.readsStopped && form.isWaiting)
        let field = try #require(form.fields.first)
        #expect(form.code(field) == "K7QM-2X9P", "the code stays: no answer said the step changed")
        #expect(form.error == nil)
        // Stopped: the step is not read again by itself, even once the module answers.
        await fake.failCodeStepReads(false)
        await form.reread()
        #expect(form.readsStopped && form.isWaiting)
        // «Retry» (Check) reads it, and the reads go on.
        #expect(form.canCheck)
        await form.check()
        #expect(!form.readsStopped && form.isFinishedSteps)
        #expect(box.states.last?.configured == true)
    }

    @Test func aGoodReadResetsTheFailures() async throws {
        let (form, fake, _) = try await waiting(.afterReads(10))
        await fake.failCodeStepReads(true)
        for _ in 0..<(SetupForm.maxFailedReads - 1) { await form.reread() }
        await fake.failCodeStepReads(false)
        await form.reread()
        #expect(form.failedReads == 0)
        await fake.failCodeStepReads(true)
        for _ in 0..<(SetupForm.maxFailedReads - 1) { await form.reread() }
        #expect(!form.readsStopped)
    }

    @Test func aRateLimitedReadIsNoFailure() async throws {
        let (form, fake, _) = try await waiting()
        await fake.limitCodeStepReads(0, retryAfter: 3)
        await form.reread()
        #expect(form.failedReads == 0 && !form.readsStopped)
    }

    @Test func aFreshlyReadStepIsNotDueAgainAtOnce() async throws {
        let (form, _, _) = try await waiting()
        #expect(!form.isReadDue, "the phone step's answer is the first read of the code step")
    }

    @Test func readsThatFindNothingNewTellNobody() async throws {
        let (form, _, box) = try await waiting(.never)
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
        await fake.offerSetupCode(.afterReads(1))
        await form.check()
        #expect(form.isFinishedSteps)
        #expect(await form.clear(.signOut))
        // Each clear is every key but the code's: FakeHub refuses a PUT that names one (400).
        #expect(await fake.receivedSetupPuts() == ["linked:phone", "linked:phone", "linked:phone", "linked:phone"])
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
        #expect(model.ownSetup("notes") == nil, "its own setup is not read")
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
