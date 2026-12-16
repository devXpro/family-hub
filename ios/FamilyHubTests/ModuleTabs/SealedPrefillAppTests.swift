import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The sealed prefill in the app (docs/CONTRACT.md "Sealed prefill"; SEALED-PREFILL §2.4–§2.7; SR1 §2.2 and §5.3), on
/// FakeHub: a login this iPhone saved (its bundle sealed and signed by its software keys) and its "Edit" form, which
/// offers the bundle. One Face ID fills it; every fallback is visible and asks no Face ID where none can help; the
/// filled values are masked by the phone's own record, covered and wiped by the background rule, wiped on every
/// dismissal, frozen to the form's schema, and restored only after a module's refusal.
@MainActor
@Suite("Sealed prefill in the app")
struct SealedPrefillAppTests {
    typealias App = ConfirmSheetModelTests.ConfirmApp

    static let text = ["site": "https://login.example.com", "alias": "example"]
    static let secrets = ["login": "alice@example.com", "password": "correct horse battery staple"]

    /// Alice's app with keys, the diary's saved login `k1` (sealed by this iPhone for `add`), its "Edit" form offered
    /// as `offer` says; `masks`: the add form's read left its record (the login in clear, the password masked).
    private func setUp(_ offer: FakeHub.PrefillOffer = .real, masks: Bool = true) async throws -> App {
        let app = try await ConfirmSheetModelTests.make()
        await app.hub.offerSavedLogins()
        await app.hub.offerPrefill(offer)
        for form in ["add", "edit"] {
            await app.hub.addFormField(FormField(key: "login", label: LocalizedText(["en": "Username"]), type: .sealed,
                                                 autocomplete: "username", seal: FieldRule.deviceSeal),
                                       module: "school", form: form)
            await app.hub.addFormField(FormField(key: "password", label: LocalizedText(["en": "Password"]),
                                                 type: .sealed, autocomplete: "current-password",
                                                 seal: FieldRule.deviceSeal),
                                       module: "school", form: form)
        }
        let entry = try #require(app.center.entry(for: app.active))
        let me = try #require(app.active.me)
        let bundle = try #require(try app.model.push.parts.keyring.sealBundle(
            values: Self.secrets, bound: Self.text, entry: entry, hub: app.hub.origin.string, module: "school",
            account: me.account.id, person: me.person.id, form: "add"))
        await app.hub.seedSavedLogin(site: Self.text["site"]!, text: Self.text, bundle: bundle)
        if masks {
            let store = app.model.push.parts.formMasks
            try store.add(origin: app.hub.origin, module: "school", form: ModuleFormModel.seenForm,
                          fields: ["login", "password"])
            try store.add(origin: app.hub.origin, module: "school", form: ModuleFormModel.maskedForm,
                          fields: ["password"])
        }
        return app
    }

    private func editForm(_ app: App) -> ModuleFormModel {
        let form = ModuleFormModel(moduleID: "school", formID: "edit",
                                   opener: TabActionRequest(section: "logins", row: "k1", action: "edit"),
                                   actionTitle: "Edit", hub: app.active, confirms: app.center, language: "en")
        form.biometricCheck = { _ in true }
        form.lockSleep = { _ in }
        return form
    }

    private func opened(_ app: App) async throws -> ModuleFormModel {
        let form = editForm(app)
        await form.load()
        try #require(form.sealedMode == .prefilled, "filled: \(form.sealedMode)")
        return form
    }

    // MARK: Filling

    @Test func oneFaceIDFillsTheFieldsNextToTheTextTheyWereSealedWith() async throws {
        let app = try await setUp()
        let before = app.verifier.count
        let form = try await opened(app)
        #expect(app.verifier.count == before + 1, "one Face ID")
        #expect(form.values["login"] == Self.secrets["login"] && form.values["password"] == Self.secrets["password"])
        #expect(form.values["site"] == Self.text["site"] && form.values["alias"] == Self.text["alias"])
        #expect(!form.canSubmit, "nothing changed yet")
        #expect(form.prefillReason.hasPrefix("Open saved data · "), "the reason names the hub's label")
        #expect(app.center.record(for: app.active) != nil)
    }

    @Test func everySaveInPrefilledModeSealsAFreshBundleForTheFormOpened() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.values["alias"] = "work"
        #expect(form.canSubmit)
        guard case .done = await form.submit() else { Issue.record("saved"); return }
        let posted = try #require(await app.hub.receivedForms().last)
        let bundle = try #require(posted.request.bundle, "a fresh bundle, though only the alias changed")
        #expect(posted.request.values["login"] == nil && posted.request.values["password"] == nil)
        let me = try #require(app.active.me)
        let record = try #require(app.center.record(for: app.active))
        let reopened = try await app.model.push.parts.keyring.openBundle(
            bundle, record: record, hub: app.hub.origin.string, module: "school", account: me.account.id,
            person: me.person.id, form: "edit", reason: "test")
        #expect(reopened.values == Self.secrets)
        #expect(reopened.bound == ["site": Self.text["site"]!, "alias": "work"])
    }

    @Test func checkWaitsWhileEverySealedFieldIsEmpty() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.values["alias"] = "work"
        form.values["login"] = ""
        form.values["password"] = ""
        #expect(!form.canSubmit, "no bundle would mean keep: a sheet that looks emptied must not keep")
        form.values["password"] = "new one"
        #expect(form.canSubmit)
    }

    // MARK: Fallbacks

    @Test(arguments: [(FakeHub.PrefillOffer.other, PrefillFallback.other), (.gone, .gone), (.forged, .fail)])
    func aBundleThisIPhoneCannotUseFallsBackWithNoFaceID(offer: FakeHub.PrefillOffer, reason: PrefillFallback)
        async throws {
        let app = try await setUp(offer)
        let before = app.verifier.count
        let form = editForm(app)
        await form.load()
        #expect(form.sealedMode == .fallback(reason))
        #expect(app.verifier.count == before, "no Face ID: nothing it could open")
        #expect((form.values["login"] ?? "") == "" && (form.values["password"] ?? "") == "")
        #expect(form.sealedPrompt(form.fields.first { $0.key == "password" }!) == "No changes")
        #expect(app.center.record(for: app.active) != nil, "F-gone never deletes the keys (SR1 P-L4)")
    }

    @Test func aBundleWhoseTextDiffersFallsBackAfterItsFaceID() async throws {
        let app = try await setUp(.mismatch)
        let before = app.verifier.count
        let form = editForm(app)
        await form.load()
        #expect(form.sealedMode == .fallback(.mismatch))
        #expect(app.verifier.count == before + 1)
        #expect((form.values["password"] ?? "") == "")
    }

    @Test func aCancelledFaceIDFallsBackAndOpenWithFaceIDTriesTheFirstBundleAgain() async throws {
        let app = try await setUp()
        app.verifier.cancel(true)
        let form = editForm(app)
        await form.load()
        #expect(form.sealedMode == .fallback(.cancel))
        #expect((form.values["password"] ?? "") == "")
        app.verifier.cancel(false)
        await form.retryPrefill()
        #expect(form.sealedMode == .prefilled)
        #expect(form.values["password"] == Self.secrets["password"])
    }

    @Test func inAFallbackTheSealedFieldsAreAllOrNone() async throws {
        let app = try await setUp(.other)
        let form = editForm(app)
        await form.load()
        form.values["alias"] = "work"
        #expect(form.canSubmit, "all empty: the module keeps them")
        form.values["password"] = "only the password"
        #expect(!form.canSubmit, "one alone would replace the stored login whole (SR1 P-M3)")
        #expect(form.sealedPrompt(form.fields.first { $0.key == "login" }!) == "Required")
        form.values["login"] = "alice@example.com"
        #expect(form.canSubmit)
    }

    // MARK: Re-reads (A1, SR1 P-M4)

    @Test func aLaterReadNeverFillsAndAChangedSchemaWipesAndFallsBack() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        let asked = app.verifier.count
        await form.load()
        #expect(form.sealedMode == .prefilled && app.verifier.count == asked, "the same schema: no second Face ID")
        await app.hub.addFormField(FormField(key: "target", label: LocalizedText(["en": "Target"]), type: .text),
                                   module: "school", form: "edit")
        await form.load()
        #expect(form.sealedMode == .fallback(.fail), "a schema that differs")
        #expect((form.values["login"] ?? "") == "" && (form.values["password"] ?? "") == "", "the opened values are wiped")
        #expect(app.verifier.count == asked)
    }

    @Test func aModulesRefusalRestoresTheOpenedValuesWithNoReRead() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.values["alias"] = "taken"
        guard case .stays = await form.submit() else { Issue.record("refused"); return }
        #expect(form.problem?.field == "alias")
        #expect(form.values["password"] == Self.secrets["password"], "back for the next try")
        #expect(form.sealedMode == .prefilled)
    }

    // MARK: Masking (SR1 P-H1)

    @Test func theRecordDecidesMaskingNotTheForm() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        let field = { (key: String) in form.fields.first { $0.key == key }! }
        #expect(form.forcesMask(field("password")))
        #expect(!form.forcesMask(field("login")), "drawn in clear on every read here")

        // A later hub serves the password with a username hint: the record keeps it masked.
        let lying = try await setUp()
        await lying.hub.addFormField(FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .sealed,
                                               autocomplete: "username", seal: FieldRule.deviceSeal),
                                     module: "school", form: "edit")
        let unmasked = try await opened(lying)
        #expect(unmasked.forcesMask(unmasked.fields.first { $0.key == "password" }!), "once masked, masked")
    }

    @Test func withNoRecordEveryFilledValueIsMasked() async throws {
        let app = try await setUp(masks: false)
        let form = try await opened(app)
        #expect(form.forcesMask(form.fields.first { $0.key == "login" }!))
        #expect(form.forcesMask(form.fields.first { $0.key == "password" }!))
    }

    // MARK: Lifetime (SR1 P-M1, P-L3)

    @Test func inactiveCoversAndTheReturnFromTheBackgroundAsksFaceID() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        var asked = 0
        form.biometricCheck = { _ in
            asked += 1
            return true
        }
        form.backgroundLimit = .seconds(3600)
        form.lockSleep = { try? await Task.sleep(for: $0) }
        await form.scene(.inactive)
        #expect(form.cardCovered)
        await form.scene(.active)
        #expect(!form.cardCovered && asked == 0, "only inactive: no check")
        await form.scene(.background)
        await form.scene(.active)
        #expect(asked == 1 && !form.cardCovered && form.values["password"] == Self.secrets["password"])
    }

    @Test func aFailedCheckAfterTheBackgroundWipesAndLocksAndKeepsTextEdits() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.biometricCheck = { _ in false }
        form.backgroundLimit = .seconds(3600)
        form.lockSleep = { try? await Task.sleep(for: $0) }
        form.values["alias"] = "work"
        await form.scene(.background)
        await form.scene(.active)
        #expect(form.sealedMode == .locked)
        #expect((form.values["password"] ?? "") == "" && form.values["alias"] == "work")
        #expect(!form.canSubmit, "✓ is off while the card is locked")
        let asked = app.verifier.count
        await form.retryPrefill()
        #expect(app.verifier.count == asked + 1 && form.sealedMode == .prefilled, "«Open with Face ID»")
        #expect(form.values["alias"] == "work", "the text edit stays")
    }

    @Test func sixtySecondsInTheBackgroundOrTheDeviceLockingWipes() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        await form.scene(.background)
        #expect(await eventually { form.sealedMode == .locked }, "the background limit")
        #expect((form.values["password"] ?? "") == "")

        let again = try await opened(app)
        again.protectedDataGone()
        #expect(again.sealedMode == .locked && (again.values["login"] ?? "") == "")
    }

    @Test func everyDismissalWipesAndACaptureCovers() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.captured(true)
        #expect(form.cardCovered)
        form.captured(false)
        #expect(!form.cardCovered)
        form.closed()
        #expect((form.values["login"] ?? "") == "" && (form.values["password"] ?? "") == "")
    }

    @Test func changingTheAddressSaysTheLoginGoesWithIt() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        let site = try #require(form.fields.first { $0.key == "site" })
        #expect(!form.urlChanged(site))
        form.values["site"] = "https://login.example.net"
        #expect(form.urlChanged(site), "SR1 P-L2")
    }
}
