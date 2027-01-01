import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// C3: the module's own setup form, as the web's `SetupSheet` builds it, on FakeHub's family setup (the school diary)
/// and its stepped personal one with a sealed field (the notebook).
@Suite("Services: the setup form")
@MainActor
struct SetupFormTests {
    private func makeForm(_ scenario: FakeHub.Scenario, module: String)
        async throws -> (TestApp, SetupForm, FakeHub, StateBox) {
        let fake = FakeHub(scenario: scenario, stepUpFresh: true, origin: TestOrigins.main)
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        let services = ServicesModel(hub: hub, app: app.model)
        await services.load()
        let card = try #require(services.card(module))
        let box = StateBox()
        let form = SetupForm(card: card, hub: hub) { box.states.append($0) }
        await form.load()
        return (app, form, fake, box)
    }

    @MainActor final class StateBox {
        var states: [SetupState] = []
    }

    // MARK: The family's setup

    @Test func aFamilySetupShowsAllItsFieldsAtOnce() async throws {
        let (_, form, _, _) = try await makeForm(.trouble, module: "school")
        #expect(form.at == nil)
        #expect(form.fields.map(\.key) == ["login", "password"])
        #expect(form.fields.map(\.type) == [.text, .secret])
        #expect(SetupForm.label(form.fields[0], language: "en") == "Diary login")
        #expect(SetupForm.label(form.fields[0], language: "ru") == "Логин дневника")
        #expect(SetupForm.label(form.fields[0], language: "de") == "Diary login")
        // The module's error, without words of its own in the manifest: the hub's words for the code.
        #expect(form.problem == String(localized: L.Services.errorInvalidCredentials))
        #expect(!form.offersReset)
    }

    @Test func requiredFieldsMustBeFilled() async throws {
        let (_, form, _, _) = try await makeForm(.trouble, module: "school")
        #expect(await form.submit() == .stays)
        #expect(form.missing == ["login", "password"])
        form.values = ["login": "carlos"]
        #expect(await form.submit() == .stays)
        #expect(form.missing == ["password"])
    }

    @Test func savingSendsTheFieldsAndTheServiceAccepts() async throws {
        let (_, form, fake, _) = try await makeForm(.trouble, module: "school")
        form.values = ["login": "carlos", "password": "secret-1"]
        #expect(await form.submit() == .saved)
        #expect(form.values.isEmpty)
        #expect(try await fake.setup(moduleID: "school").configured)
    }

    @Test func aRefusedLoginStaysWithTheModulesProblem() async throws {
        let (_, form, _, _) = try await makeForm(.trouble, module: "school")
        form.values = ["login": "carlos", "password": "wrong"]
        #expect(await form.submit() == .stays)
        #expect(form.state?.error == "invalid_credentials")
        #expect(form.problem != nil)
    }

    @Test func nothingTypedOnAKeptSetupClosesWithoutSending() async throws {
        let (_, form, _, _) = try await makeForm(.default, module: "school")
        #expect(form.fields.allSatisfy { $0.set })
        #expect(await form.submit() == .nothingToSend)
    }

    @Test func aCancelledStepUpKeepsWhatWasTyped() async throws {
        let (app, form, fake, _) = try await makeForm(.trouble, module: "school")
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        form.values = ["login": "carlos", "password": "secret-1"]
        #expect(await form.submit() == .stays)
        #expect(form.values == ["login": "carlos", "password": "secret-1"])
        #expect(form.error == nil)
    }

    @Test func resetClearsTheFamilysSetup() async throws {
        let (_, form, fake, _) = try await makeForm(.default, module: "school")
        #expect(form.offersReset)
        #expect(await form.clear(.reset))
        #expect(form.state?.configured == false)
        #expect(try await fake.setup(moduleID: "school").fields.allSatisfy { !$0.set })
        #expect(form.clearedWords(.reset) != nil)
    }

    // MARK: A stepped personal setup with a sealed field

    @Test func aSteppedSetupGoesStepByStepAndSealsOnThePhone() async throws {
        let (_, form, fake, _) = try await makeForm(.personal, module: "notes")
        #expect(form.at?.index == 0 && form.at?.total == 2)
        #expect(form.fields.map(\.key) == ["login"])
        #expect(form.note != nil)
        form.values = ["login": "alice@example.com"]
        #expect(await form.submit() == .stays)
        // The next step is a fresh form.
        #expect(form.at?.index == 1)
        #expect(form.fields.map(\.key) == ["code", "password"])
        #expect(form.fields.last?.type == .sealed)
        #expect(form.values == ["login": "alice@example.com"], "the step before leaves as it was sent")
        #expect(!form.isDirty)
        #expect(await eventually { form.values.isEmpty }, "then what was typed in it is forgotten")
        #expect(form.offersStartOver)
        form.values = ["code": "123456", "password": "notebook password"]
        #expect(await form.submit() == .saved)
        #expect(form.values["password"] == nil)
        // FakeHub takes a sealed field only in its sealed form: it was sealed on the phone.
        #expect(try await fake.setup(moduleID: "notes").configured)
    }

    @Test func aModulesErrorUsesTheManifestsWords() async throws {
        let (_, form, _, _) = try await makeForm(.personal, module: "notes")
        form.values = ["login": "alice@example.com"]
        _ = await form.submit()
        form.values = ["code": "000000"]
        #expect(await form.submit() == .stays)
        #expect(form.state?.error == "invalid_code")
        #expect(form.problem == "That code didn't work. Check the email and enter it again.")
    }

    @Test func aSealedValueLeavesTheFormEvenWhenTheStepUpIsCancelled() async throws {
        let (app, form, fake, _) = try await makeForm(.personal, module: "notes")
        form.values = ["login": "alice@example.com"]
        _ = await form.submit()
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        form.values = ["code": "123456", "password": "notebook password"]
        #expect(await form.submit() == .stays)
        #expect(form.values == ["code": "123456"])
    }

    @Test func aSealedValueTooLongIsRefusedBeforeAnythingIsSent() async throws {
        let (_, form, _, box) = try await makeForm(.personal, module: "notes")
        form.values = ["login": "alice@example.com"]
        _ = await form.submit()
        form.values = ["code": "123456", "password": String(repeating: "ж", count: 200)]
        #expect(await form.submit() == .stays)
        #expect(form.tooLong == ["password"])
        #expect(form.values["password"] != nil)
        #expect(box.states.count == 1)
    }

    @Test func startOverGoesBackToTheFirstStep() async throws {
        let (_, form, _, _) = try await makeForm(.personal, module: "notes")
        form.values = ["login": "alice@example.com"]
        _ = await form.submit()
        #expect(form.at?.index == 1)
        #expect(await form.clear(.startOver))
        #expect(form.at?.index == 0)
        #expect(form.clearedWords(.startOver) == nil)
    }

    @Test func aFinishedSteppedSetupShowsNoFormOnlyTheSignOut() async throws {
        let (_, form, fake, _) = try await makeForm(.personalMember, module: "notes")
        #expect(form.isFinishedSteps)
        #expect(form.offersReset)
        #expect(await form.clear(.signOut))
        #expect(try await fake.setup(moduleID: "notes").configured == false)
    }

    // MARK: The payload

    @Test func thePayloadSealsSealedFieldsAndSkipsEmptyOnes() async throws {
        let key = try #require(await FakeHubKey.key())
        let me = Me(person: MePerson(id: "per_alice", name: "Alice", role: .owner, superadmin: false),
                    account: AccountRef(id: "acc_family", name: "Rivera"))
        let fields = [
            SetupField(key: "code", label: LocalizedText(plain: "Code"), type: .text, required: true, set: false),
            SetupField(key: "password", label: LocalizedText(plain: "Password"), type: .sealed, required: false,
                       set: false),
            SetupField(key: "note", label: LocalizedText(plain: "Note"), type: .text, required: false, set: false),
        ]
        let payload = try SetupForm.payload(fields: fields, values: ["code": "123456", "password": "s3cret", "note": "  "],
                                            key: key, module: "notes", me: me)
        #expect(payload.keys.sorted() == ["code", "password"])
        #expect(payload["code"] == "123456")
        let sealed = try #require(payload["password"])
        #expect(sealed.hasPrefix("sealed.v1.test-only-key-1."))
        #expect(!sealed.contains("s3cret"))
        // No key, or no person to seal for: nothing at all.
        #expect(throws: SealError.key) {
            _ = try SetupForm.payload(fields: fields, values: ["password": "s3cret"], key: nil, module: "notes", me: me)
        }
        #expect(throws: SealError.key) {
            _ = try SetupForm.payload(fields: fields, values: ["password": "s3cret"], key: key,
                                      module: "notes", me: nil)
        }
    }

    @Test func theStepIsTheOneTheModuleNames() {
        let steps = [SetupStep(id: "login"), SetupStep(id: "code")]
        #expect(SetupStepAt(steps: [], current: "login") == nil)
        #expect(SetupStepAt(steps: steps, current: nil)?.index == 0)
        #expect(SetupStepAt(steps: steps, current: "code")?.index == 1)
        #expect(SetupStepAt(steps: steps, current: "code")?.isLast == true)
        #expect(SetupStepAt(steps: steps, current: "gone")?.index == 0)
    }
}

/// The notebook's sealing key, as FakeHub's personal scenario publishes it on the step with the sealed field.
enum FakeHubKey {
    static func key() async -> SealKey? {
        let fake = FakeHub(scenario: .personal, stepUpFresh: true)
        _ = try? await fake.putSetup(moduleID: "notes", values: ["login": "alice@example.com"])
        return try? await fake.setup(moduleID: "notes").key
    }
}
