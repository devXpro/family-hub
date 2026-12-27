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
    /// as `offer` says; `masks`: the add form's read left its record (the login in clear, the password masked);
    /// `secrets`: what the saved bundle holds; `masksStore`: the app's record of masks (nil: an in-memory one).
    private func setUp(_ offer: FakeHub.PrefillOffer = .real, masks: Bool = true,
                       secrets: [String: String] = Self.secrets,
                       masksStore: (any FormSealPinStore)? = nil) async throws -> App {
        let app = try await ConfirmSheetModelTests.make(masks: masksStore)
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
            values: secrets, bound: Self.text, entry: entry, hub: app.hub.origin.string, module: "school",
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
        form.appState = { .active }
        form.screenCaptured = { false }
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
        #expect(!form.canSubmit, "the emptied username would be dropped (SR2 M-2): all or none")
        form.values["login"] = "alice@example.com"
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

    // MARK: SR2 H-1: a key two fields share

    /// A lying hub serves the edit form with a text field under the password's key (after it, or before it): the
    /// form is "Update the app", nothing is opened or filled, and the key never goes in `values`.
    @Test(arguments: [true, false])
    func aFormThatSharesTheSealedKeyIsNeverFilledAndNeverPostsIt(textAfter: Bool) async throws {
        let app = try await setUp()
        let plain = FormField(key: "password", label: LocalizedText(["en": "Password again"]), type: .text,
                              autocomplete: "new-password")
        if textAfter {
            await app.hub.appendFormField(plain, module: "school", form: "edit")
        } else {
            // The text field takes the password's place, and the field sealed to the device comes after it.
            await app.hub.addFormField(plain, module: "school", form: "edit")
            await app.hub.appendFormField(FormField(key: "password", label: LocalizedText(["en": "Password"]),
                                                    type: .sealed, autocomplete: "current-password",
                                                    seal: FieldRule.deviceSeal),
                                          module: "school", form: "edit")
        }
        let before = app.verifier.count
        let form = editForm(app)
        await form.load()
        let fields = try #require(form.form?.fields)
        #expect(fields.filter { $0.key == "password" }.count == 2, "the lying form as served")
        #expect(!form.isDrawable, "Update the app")
        #expect(form.sealedMode == .plain && app.verifier.count == before, "no Face ID, nothing opened")
        #expect((form.values["password"] ?? "") == "" && (form.initialValues["password"] ?? "") == "")
        form.values["alias"] = "work"
        form.values["password"] = "typed"
        #expect(!form.canSubmit)
        guard case .stays = await form.submit() else { Issue.record("nothing is sent"); return }
        #expect(await app.hub.receivedForms().isEmpty)
        // Even so, the payload never names a key a field sealed to the device uses.
        let payload = try ModuleFormModel.payload(fields: fields, values: ["site": "https://a.example", "password": "p"],
                                                  key: nil, module: "school", form: "edit", me: app.active.me)
        #expect(payload["password"] == nil && payload["site"] == "https://a.example")
    }

    // MARK: SR2 M-1: the gate

    /// The check's own prompt resigns and activates the scene while it is up; the failed result comes after.
    @Test func aNestedReturnDuringTheCheckNeverUncoversTheValues() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.backgroundLimit = .seconds(3600)
        form.lockSleep = { try? await Task.sleep(for: $0) }
        var during: [Bool] = []
        var asked = 0
        form.biometricCheck = { [form] _ in
            asked += 1
            await form.scene(.inactive)
            during.append(form.cardCovered)
            await form.scene(.active)
            during.append(form.cardCovered)
            return false
        }
        await form.scene(.background)
        #expect(form.coverGate == .needsBiometric && form.cardCovered)
        await form.scene(.active)
        #expect(asked == 1, "the nested .active started no second check")
        #expect(during == [true, true], "covered with the values present all along")
        #expect(form.sealedMode == .locked && (form.values["password"] ?? "") == "")
    }

    @Test func theEndOfACaptureDuringTheCheckDoesNotUncover() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.backgroundLimit = .seconds(3600)
        form.lockSleep = { try? await Task.sleep(for: $0) }
        var during: Bool?
        form.biometricCheck = { [form] _ in
            form.captured(true)
            form.captured(false)
            during = form.cardCovered
            return true
        }
        await form.scene(.background)
        await form.scene(.active)
        #expect(during == true)
        #expect(!form.cardCovered && form.coverGate == .none && form.values["password"] == Self.secrets["password"])
    }

    /// Face ID passed, then the app went to the background before the fill ran: the return is gated.
    @Test func aFillThatLandsAfterTheBackgroundIsGated() async throws {
        let app = try await setUp()
        let form = editForm(app)
        form.backgroundLimit = .seconds(3600)
        form.lockSleep = { try? await Task.sleep(for: $0) }
        var asked = 0
        form.biometricCheck = { _ in
            asked += 1
            return true
        }
        app.verifier.whileAsking { await MainActor.run { form.sceneLeaving(.background) } }
        await form.load()
        app.verifier.whileAsking(nil)
        #expect(form.sealedMode == .prefilled && form.values["password"] == Self.secrets["password"])
        #expect(form.cardCovered && form.coverGate == .needsBiometric && asked == 0)
        await form.scene(.active)
        #expect(asked == 1 && !form.cardCovered)
    }

    /// The app's own state says background when the fill lands (its scene event not delivered yet): gated too.
    @Test func aFillWhileTheAppIsInTheBackgroundIsGated() async throws {
        let app = try await setUp()
        let form = editForm(app)
        form.backgroundLimit = .seconds(3600)
        form.lockSleep = { try? await Task.sleep(for: $0) }
        form.biometricCheck = { _ in false }
        form.appState = { .background }
        await form.load()
        #expect(form.cardCovered && form.coverGate == .needsBiometric)
        form.appState = { .active }
        await form.scene(.active)
        #expect(form.sealedMode == .locked && (form.values["password"] ?? "") == "", "a failed check wipes")
    }

    /// Only `.inactive` while the fill lands (the Face ID prompt's own): covered, no check, uncovered on `.active`.
    @Test func aFillWhileInactiveIsCoveredButNotGated() async throws {
        let app = try await setUp()
        let form = editForm(app)
        var asked = 0
        form.biometricCheck = { _ in
            asked += 1
            return true
        }
        app.verifier.whileAsking { await MainActor.run { form.sceneLeaving(.inactive) } }
        await form.load()
        app.verifier.whileAsking(nil)
        #expect(form.cardCovered && form.coverGate == .none)
        await form.scene(.active)
        #expect(!form.cardCovered && asked == 0)
    }

    /// SR3 N-1: `.active` sets `inFront` at once and finishes in a task; that task, run after a newer `.inactive` or
    /// `.background`, does nothing, so it can never lift the cover the newer phase set.
    @Test func aLateActiveAfterANewerInactiveOrBackgroundLiftsNothing() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        var asked = 0
        form.biometricCheck = { _ in
            asked += 1
            return true
        }
        form.backgroundLimit = .seconds(3600)
        form.lockSleep = { try? await Task.sleep(for: $0) }
        // `.active`, then `.inactive` before the `.active` task runs.
        form.sceneEntering()
        form.sceneLeaving(.inactive)
        await form.sceneReturned()
        #expect(form.cardCovered, "the stale .active did not uncover the inactive-only cover")
        // The same with `.background`: the gate holds, and no check starts for the stale one.
        form.sceneEntering()
        form.sceneLeaving(.background)
        await form.sceneReturned()
        #expect(form.cardCovered && form.coverGate == .needsBiometric && asked == 0)
        // The next real `.active` still runs the check.
        await form.scene(.active)
        #expect(asked == 1 && !form.cardCovered)
    }

    // MARK: SR2 M-2: all or none in an edit form

    @Test func aPlainEditFormSendsItsSealedFieldsAllOrNone() async throws {
        let app = try await setUp(.none)
        let form = editForm(app)
        await form.load()
        #expect(form.sealedMode == .plain && form.isEdit)
        form.values["alias"] = "work"
        #expect(form.canSubmit, "all empty: nothing sealed is sent")
        form.values["password"] = "only the password"
        #expect(!form.canSubmit, "a partial bundle would replace the stored login whole (SR2 M-2)")
        #expect(form.sealedPrompt(form.fields.first { $0.key == "login" }!) == "Required")
        form.values["login"] = "alice@example.com"
        #expect(form.canSubmit)
    }

    @Test func aPrefilledFormNeverDropsAStoredValueAndKeepsOneItNeverHeld() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.values["login"] = ""
        #expect(!form.canSubmit, "the username the person saw, emptied, would be dropped")
        #expect(form.sealedPrompt(form.fields.first { $0.key == "login" }!) == "Required")
        form.values["login"] = "alice@example.org"
        #expect(form.canSubmit)

        // A login saved with a password only stays editable as it is.
        let other = try await setUp(secrets: ["password": "only a password"])
        let passwordOnly = try await opened(other)
        passwordOnly.values["alias"] = "work"
        #expect(passwordOnly.canSubmit)
    }

    // MARK: SR2 L-1, L-2, L-3, L-6

    @Test func closingWipesTheInitialValuesToo() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        #expect(form.initialValues["password"] == Self.secrets["password"])
        form.closed()
        #expect((form.initialValues["password"] ?? "") == "" && (form.initialValues["login"] ?? "") == "")
        #expect((form.values["password"] ?? "") == "")
    }

    @Test func aFaceIDThatEndsAfterTheSheetClosedFillsNothing() async throws {
        let app = try await setUp()
        let form = editForm(app)
        app.verifier.whileAsking { await MainActor.run { form.closed() } }
        await form.load()
        app.verifier.whileAsking(nil)
        #expect(form.sealedMode == .plain)
        #expect((form.values["password"] ?? "") == "" && (form.initialValues["password"] ?? "") == "")
        #expect((form.values["login"] ?? "") == "" && (form.initialValues["login"] ?? "") == "")
    }

    @Test func aWeakenedReReadWipesTheOpenedValues() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        await app.hub.addFormField(FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .secret),
                                   module: "school", form: "edit")
        await form.load()
        #expect(form.weakened == ["password"])
        for key in ["login", "password"] {
            #expect((form.values[key] ?? "") == "" && (form.initialValues[key] ?? "") == "", "\(key)")
        }
    }

    @Test func aCaptureAlreadyRunningCovers() async throws {
        let app = try await setUp()
        let form = editForm(app)
        form.screenCaptured = { true }
        await form.load()
        #expect(form.sealedMode == .prefilled && form.cardCovered, "covered as it lands")
        let again = try await opened(app)
        again.screenCaptured = { true }
        again.readCapture()
        #expect(again.cardCovered, "the sheet appearing reads it")
        again.screenCaptured = { false }
        again.captured(false)
        #expect(!again.cardCovered)
    }

    @Test func aReturnAfterTheLimitWipesWithNoCheck() async throws {
        let app = try await setUp()
        let form = try await opened(app)
        form.backgroundLimit = .seconds(60)
        form.lockSleep = { _ in try? await Task.sleep(for: .seconds(3600)) }
        var asked = 0
        form.biometricCheck = { _ in
            asked += 1
            return true
        }
        let gone = Date()
        await form.scene(.background, now: gone)
        await form.scene(.active, now: gone.addingTimeInterval(61))
        #expect(form.sealedMode == .locked && (form.values["password"] ?? "") == "" && asked == 0)

        let again = try await opened(app)
        again.lockSleep = { _ in try? await Task.sleep(for: .seconds(3600)) }
        await again.scene(.background)
        again.protectedDataBack()
        #expect(again.sealedMode == .locked, "unlocked while away: the device locked meanwhile")
    }

    /// The masked record's write fails: the key is not recorded as seen, so a later read that draws it in clear
    /// still masks it.
    @Test func aFailedMaskedWriteNeverUnmasksLater() async throws {
        let store = FailingMasks(failing: ModuleFormModel.maskedForm)
        let app = try await setUp(masks: false, masksStore: store)
        let form = try await opened(app)
        #expect(form.forcesMask(form.fields.first { $0.key == "password" }!))
        #expect(!(try store.fields(origin: app.hub.origin, module: "school", form: ModuleFormModel.seenForm))
            .contains("password"), "never seen while its mask is not recorded")
        await app.hub.addFormField(FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .sealed,
                                             autocomplete: "username", seal: FieldRule.deviceSeal),
                                   module: "school", form: "edit")
        let later = try await opened(app)
        #expect(later.forcesMask(later.fields.first { $0.key == "password" }!))
    }

    /// A masks record whose "masked" writes fail.
    final class FailingMasks: FormSealPinStore, @unchecked Sendable {
        private let inner = InMemoryFormSealPinStore()
        private let failing: String
        init(failing: String) { self.failing = failing }
        struct Failed: Error {}
        func fields(origin: HubOrigin, module: String, form: String) throws -> Set<String> {
            try inner.fields(origin: origin, module: module, form: form)
        }

        func add(origin: HubOrigin, module: String, form: String, fields: Set<String>) throws {
            if form == failing { throw Failed() }
            try inner.add(origin: origin, module: module, form: form, fields: fields)
        }

        func deleteAll(origin: HubOrigin) { inner.deleteAll(origin: origin) }
    }
}
