import Foundation
import HubKit
import Testing
import UIKit
@testable import FamilyHub

/// A module's forms and document actions (docs/CONTRACT.md "Forms", DESIGN.md §8.9) on FakeHub's school diary: its
/// "Add a note" (a text and a date-time) and "Portal login" (an address, a login and a sealed password with autofill
/// hints) document actions, and a note's "Edit".
@Suite("Module tabs: document actions and forms")
@MainActor
struct ModuleFormTests {
    /// 11 December 2026, 20:00 in Warsaw: the fake module refuses a reminder before it.
    nonisolated static let now = FormDatetime.parse("2026-12-11T20:00:00+01:00") ?? Date()

    private func ready(_ fake: FakeHub = FakeHub(scenario: .default, stepUpFresh: true, now: { ModuleFormTests.now }),
                       scripted: ScriptedHub? = nil) async throws -> (TestApp, ModuleTabModel, FakeHub) {
        let app = await TestApp.make([fake], scripted: scripted.map { [$0] } ?? [])
        let hub = try #require(app.model.active)
        await app.settle(scripted)
        let model = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "en")
        await model.load()
        return (app, model, fake)
    }

    private func scripted() -> (FakeHub, ScriptedHub) {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, now: { ModuleFormTests.now })
        return (fake, ScriptedHub(fake))
    }

    /// Opens a document action's form and reads it.
    private func open(_ model: ModuleTabModel, _ action: String) async throws -> ModuleFormModel {
        let button = try #require(model.screen?.actions.first { $0.id == action })
        model.chooseDocument(button)
        let form = try #require(model.openForm)
        await form.load()
        try #require(form.form != nil)
        return form
    }

    // MARK: Document actions

    @Test func theDocumentsActionsAreTheHeadersButtons() async throws {
        let (_, model, _) = try await ready()
        let screen = try #require(model.screen)
        #expect(screen.actions.map(\.id) == ["add_note", "portal_login"])
        #expect(screen.actions.map(\.title) == ["Add a note", "Portal login"])
        #expect(screen.actions.map(\.form) == ["note", "portal_login"])
        #expect(screen.actions.allSatisfy { $0.confirm == nil })

        let many = (1 ... 4).map { TabAction(id: "a\($0)", title: "A\($0)") }
        let capped = TabScreen(TabDocument(sections: [], actions: many), label: "L")
        #expect(capped.actions.map(\.id) == ["a1", "a2"], "the contract's two, never more")
        let formWithQuestion = TabScreen.Action(TabAction(id: "x", title: "X", confirm: "Sure?", form: "f"))
        #expect(formWithQuestion.confirm == nil, "a form is the question itself")
    }

    @Test func aFormActionOpensItsFormWithoutSendingAnything() async throws {
        let (fake, scripted) = scripted()
        let (_, model, _) = try await ready(fake, scripted: scripted)
        model.chooseDocument(try #require(model.screen?.actions.first { $0.id == "add_note" }))
        let form = try #require(model.openForm)
        #expect(form.formID == "note" && form.opener == .document("add_note"))
        #expect(form.title == "Add a note", "the action's title until the form's arrives")
        #expect(await scripted.count("tabAction") == 0)
        await form.load()
        #expect(form.title == "New note" && form.submitTitle == "Add")
        #expect(form.formDescription == "A note for the family, with a reminder if you like.")
        #expect(await scripted.formLanguages == ["en"])
    }

    @Test func aPlainDocumentActionIsPostedWithoutSectionAndRow() async throws {
        let (fake, scripted) = scripted()
        await fake.setDocumentActions([TabAction(id: "read_all", title: "Mark all read")], module: "school")
        let (app, model, _) = try await ready(fake, scripted: scripted)
        model.chooseDocument(try #require(model.screen?.actions.first))
        for _ in 0 ..< 50 where app.model.toast == nil { try await Task.sleep(for: .milliseconds(20)) }
        #expect(await fake.receivedTabActions() == [.document("read_all")])
        #expect(app.model.toast?.text == "All read")
        #expect(model.openForm == nil)
    }

    @Test func aDocumentActionWithAQuestionWaitsForTheYes() async throws {
        let (fake, scripted) = scripted()
        await fake.setDocumentActions([TabAction(id: "read_all", title: "Mark all read", confirm: "Mark everything read?")],
                                      module: "school")
        let (_, model, _) = try await ready(fake, scripted: scripted)
        let action = try #require(model.screen?.actions.first)
        model.chooseDocument(action)
        #expect(model.confirmingDocument?.id == "read_all")
        #expect(await scripted.count("tabAction") == 0)
        model.confirmingDocument = nil
        await model.confirmDocument(action)
        #expect(await fake.receivedTabActions() == [.document("read_all")])
    }

    // MARK: The fields

    @Test func eachFieldTypeIsDrawnAndFilled() async throws {
        let (_, model, _) = try await ready()
        let note = try await open(model, "add_note")
        #expect(note.fields.map(\.type) == [.text, .datetime])
        #expect(note.fields.map(\.required) == [true, false])
        #expect(note.values == ["text": "", "when": ""])
        #expect(note.isDrawable && !note.canSubmit, "the required text is empty")
        note.values["text"] = "   "
        #expect(!note.canSubmit, "spaces are no value")
        note.values["text"] = "Bring the slip"
        #expect(note.canSubmit, "the date-time may stay empty")

        model.openForm = nil
        let login = try await open(model, "portal_login")
        #expect(login.fields.map(\.type) == [.text, .text, .sealed])
        #expect(login.values["site"] == "https://school.example.org", "the module's prefill")
        #expect(login.values["password"] == nil, "a sealed field is never prefilled")
        #expect(login.notice == "Only the diary service can read the password.")
        #expect(login.submitTitle == nil, "no submit label: the app's own Save")
    }

    @Test func aNoteIsAddedThenEditedWithItsPrefill() async throws {
        let (app, model, fake) = try await ready()
        let add = try await open(model, "add_note")
        add.values["text"] = "Bring the slip"
        add.values["when"] = "2026-12-12T09:00:00+01:00"
        await model.finish(await add.submit())
        #expect(model.openForm == nil, "the module took it: the sheet closes")
        #expect(app.model.toast?.text == "Note added")
        let row = try #require(model.screen?.row(section: "notes", row: "n1"))
        #expect(row.title == "Bring the slip" && row.subtitle == "2026-12-12T09:00:00+01:00")
        let posted = try #require(await fake.receivedForms().last)
        #expect(posted.request.values == ["text": "Bring the slip", "when": "2026-12-12T09:00:00+01:00"])
        #expect(posted.request.opener == .document("add_note"))

        let edit = try #require(row.actions.first { $0.id == "edit" })
        #expect(edit.form == "note" && edit.confirm == nil)
        model.choose(edit, on: row)
        let form = try #require(model.openForm)
        #expect(form.opener == TabActionRequest(section: "notes", row: "n1", action: "edit"))
        await form.load()
        #expect(form.values == ["text": "Bring the slip", "when": "2026-12-12T09:00:00+01:00"])
        form.values["when"] = ""
        await model.finish(await form.submit())
        #expect(model.screen?.row(section: "notes", row: "n1")?.subtitle == nil, "an emptied date-time is sent as \"\"")
        #expect(await fake.receivedForms().last?.request.values == ["text": "Bring the slip", "when": ""])
    }

    @Test func aDatetimePrefillWithoutItsOffsetIsNoValue() async throws {
        let (fake, scripted) = scripted()
        await fake.addFormField(FormField(key: "due", label: LocalizedText(["en": "Due"]), type: .datetime,
                                          value: "2026-12-12T09:00"), module: "school", form: "note")
        await fake.addFormField(FormField(key: "at", label: LocalizedText(["en": "At"]), type: .datetime,
                                          value: "2026-12-12T09:00Z"), module: "school", form: "note")
        let (_, model, _) = try await ready(fake, scripted: scripted)
        let form = try await open(model, "add_note")
        #expect(form.values["due"] == "", "the person's zone could not be known: no value rather than a wrong one")
        #expect(form.values["at"] == "2026-12-12T09:00Z")
    }

    // MARK: datetime across time zones

    @Test func aPickedTimeCarriesTheOffsetOfThePersonsZone() throws {
        // The same wall time, 9:00 on 12 December, picked in three zones: three moments, each with its own offset.
        func picked(_ id: String) throws -> String {
            let zone = try #require(TimeZone(identifier: id))
            var calendar = Calendar(identifier: .gregorian)
            calendar.timeZone = zone
            let date = try #require(calendar.date(from: DateComponents(year: 2026, month: 12, day: 12, hour: 9)))
            return FormDatetime.format(date, in: zone)
        }
        #expect(try picked("Europe/Warsaw") == "2026-12-12T09:00:00+01:00")
        #expect(try picked("America/New_York") == "2026-12-12T09:00:00-05:00")
        #expect(try picked("Asia/Kolkata") == "2026-12-12T09:00:00+05:30")
        // A prefill written in another zone is the same moment on the person's clock.
        let prefill = try #require(FormDatetime.parse("2026-12-12T09:00+01:00"))
        let kyiv = try #require(TimeZone(identifier: "Europe/Kyiv"))
        #expect(FormDatetime.format(prefill, in: kyiv) == "2026-12-12T10:00:00+02:00")
    }

    @Test func theFirstPickIsTheNextFullHourOfThePersonsClock() throws {
        let kathmandu = try #require(TimeZone(identifier: "Asia/Kathmandu"))
        let at = try #require(FormDatetime.parse("2026-12-11T20:10:00+01:00"))  // 00:55 in Kathmandu
        #expect(FormDatetime.format(FieldRow.nextHour(after: at, in: kathmandu), in: kathmandu)
            == "2026-12-12T01:00:00+05:45")
        let warsaw = try #require(TimeZone(identifier: "Europe/Warsaw"))
        #expect(FormDatetime.format(FieldRow.nextHour(after: at, in: warsaw), in: warsaw) == "2026-12-11T21:00:00+01:00")
    }

    // MARK: AutoFill

    @Test func everyAutofillHintHasItsContentType() throws {
        let expected: [String: UITextContentType] = [
            "address-level2": .addressCity, "bday": .birthdate, "country-name": .countryName,
            "current-password": .password, "email": .emailAddress, "family-name": .familyName,
            "given-name": .givenName, "name": .name, "new-password": .newPassword, "one-time-code": .oneTimeCode,
            "organization": .organizationName, "postal-code": .postalCode, "street-address": .fullStreetAddress,
            "tel": .telephoneNumber, "url": .URL, "username": .username,
        ]
        #expect(Set(expected.keys) == Set(Autocomplete.tokens.keys), "every token of the contract")
        for (token, type) in expected {
            #expect(AutofillHint.contentType(token) == type, "\(token)")
        }
        #expect(AutofillHint.contentType("cc-number") == nil, "a token this app does not know")
        #expect(AutofillHint.contentType(nil) == nil)
        #expect(AutofillHint.keyboard("url") == .URL && AutofillHint.keyboard("email") == .emailAddress)
        #expect(AutofillHint.keyboard(nil) == .default)
    }

    @Test func aSealedFieldMeetsAutoFillOnlyWhenTheModuleAsks() {
        #expect(AutofillHint.contentType(for: .sealed, autocomplete: nil) == .oneTimeCode,
                "without a hint the Passwords bar stays away")
        #expect(AutofillHint.contentType(for: .sealed, autocomplete: "current-password") == .password)
        #expect(AutofillHint.contentType(for: .secret, autocomplete: nil) == nil)
        #expect(AutofillHint.contentType(for: .text, autocomplete: nil) == nil)
        #expect(AutofillHint.contentType(for: .sealed, autocomplete: "nonsense") == .oneTimeCode)
    }

    @Test func theLoginFormGivesAPasswordManagerALoginAndItsPassword() async throws {
        let (_, model, _) = try await ready()
        let form = try await open(model, "portal_login")
        let types = form.fields.map { AutofillHint.contentType(for: $0.type, autocomplete: $0.autocomplete) }
        #expect(types == [.URL, .username, .password], "a username next to a current password: one tap fills both")
    }

    // MARK: Sealing and refusals

    @Test func aSealedValueGoesOnlySealedForThisFormAndLeavesTheField() async throws {
        let (_, model, fake) = try await ready()
        let form = try await open(model, "portal_login")
        form.values["login"] = "bella"
        form.values["password"] = "correct horse"
        await model.finish(await form.submit())
        let sent = try #require(await fake.receivedForms().last?.request.values)
        let password = try #require(sent["password"])
        #expect(password.hasPrefix("sealed.v1.test-only-key-1."))
        #expect(!password.contains("correct"))
        #expect(sent["site"] == "https://school.example.org" && sent["login"] == "bella")
        #expect(model.openForm == nil)

        let payload = try ModuleFormModel.payload(
            fields: form.fields, values: ["site": "s", "login": "l", "password": ""], key: form.form?.key,
            module: "school", form: "portal_login", me: model.hub.me)
        #expect(payload == ["site": "s", "login": "l", "password": ""], "an empty sealed field is sent as \"\"")
    }

    @Test func anAddressWithoutASchemeIsSentWithHttps() async throws {
        let (app, model, fake) = try await ready()
        let form = try await open(model, "portal_login")
        form.values["site"] = " school.example.org "
        form.values["login"] = "bella"
        form.values["password"] = "secret"
        await model.finish(await form.submit())
        let sent = try #require(await fake.receivedForms().last?.request.values)
        #expect(sent["site"] == "https://school.example.org", "the module stores what the phone sends")
        #expect(form.values["site"] == "https://school.example.org", "and the field shows it")
        #expect(sent["login"] == "bella", "other text is not touched")
        #expect(model.openForm == nil && app.model.toast != nil)
    }

    @Test func aSealedAddressIsNormalisedBeforeItIsSealed() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, now: { ModuleFormTests.now })
        await fake.addFormField(FormField(key: "site", label: LocalizedText(["en": "Site"]), type: .sealed,
                                          required: true, autocomplete: "url"),
                                module: "school", form: "portal_login")
        let (_, model, _) = try await ready(fake)
        let form = try await open(model, "portal_login")
        form.values["site"] = "ipko.pl"
        form.values["login"] = "bella"
        form.values["password"] = "secret"
        await model.finish(await form.submit())
        let sent = try #require(await fake.receivedForms().last?.request.values)
        let sealed = try #require(sent["site"])
        #expect(sealed.hasPrefix("sealed.v1.test-only-key-1."))
        #expect(!sealed.contains("ipko"))
        #expect(form.values["site"] == "", "a sealed value's plaintext leaves the field")
    }

    @Test func aSealedLoginIsAVisibleFieldAndOnlyPasswordsAreDots() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, now: { ModuleFormTests.now })
        await fake.addFormField(FormField(key: "login", label: LocalizedText(["en": "Login"]), type: .sealed,
                                          required: true, autocomplete: "username"),
                                module: "school", form: "portal_login")
        await fake.addFormField(FormField(key: "token", label: LocalizedText(["en": "Token"]), type: .sealed),
                                module: "school", form: "portal_login")
        let (_, model, _) = try await ready(fake)
        let form = try await open(model, "portal_login")
        func spec(_ f: FormField) -> FieldSpec {
            FieldSpec(key: f.key, label: f.key, type: f.type, required: f.required, autocomplete: f.autocomplete)
        }
        let byKey = Dictionary(uniqueKeysWithValues: form.fields.map { ($0.key, spec($0)) })
        #expect(byKey["site"]?.isSecure == false, "an address")
        #expect(byKey["login"]?.isSecure == false, "sealed on send, typed as plain text")
        #expect(byKey["password"]?.isSecure == true)
        #expect(byKey["token"]?.isSecure == true, "a plain sealed field is a secret")
    }

    @Test func aRefusalShowsAtTheFieldItNames() async throws {
        let (app, model, _) = try await ready()
        let form = try await open(model, "portal_login")
        form.values["site"] = "http://school.example.org"
        form.values["login"] = "bella"
        form.values["password"] = "secret"
        let outcome = await form.submit()
        guard case .stays = outcome else { Issue.record("the form stays"); return }
        await model.finish(outcome)
        #expect(form.problem == ModuleFormModel.Problem(field: "site", text: "That is not a web address."))
        #expect(form.values["password"] == "", "the plaintext left the field when it was sent")
        #expect(form.values["login"] == "bella", "a text field keeps what was typed")
        #expect(model.openForm != nil && app.model.toast == nil)
    }

    @Test func aRefusalAtAnUnknownFieldOrNoneShowsAboveTheFields() async throws {
        let (fake, scripted) = scripted()
        let (_, model, _) = try await ready(fake, scripted: scripted)
        let form = try await open(model, "add_note")
        form.values["text"] = "x"
        await scripted.fail("submitForm", with: HubError(code: .formRefused, status: 422, message: "Not today.",
                                                         details: ["field": .string("color")]))
        _ = await form.submit()
        #expect(form.problem == ModuleFormModel.Problem(field: nil, text: "Not today."))
        form.values["when"] = "2026-12-11T19:00:00+01:00"
        _ = await form.submit()
        #expect(form.problem?.field == "when" && form.problem?.text == "Pick a time in the future.")
    }

    @Test func anExpiredKeyIsFetchedAgainAndTheFormSentOnce() async throws {
        let (fake, scripted) = scripted()
        let (app, model, _) = try await ready(fake, scripted: scripted)
        let form = try await open(model, "portal_login")
        form.values["login"] = "bella"
        form.values["password"] = "secret"
        await fake.rotateFormKey()
        await model.finish(await form.submit())
        #expect(await scripted.count("form") == 2, "the form is read again for its new key")
        #expect(await scripted.count("submitForm") == 2, "and sent once more")
        let sent = try #require(await fake.receivedForms().last?.request.values["password"])
        #expect(sent.hasPrefix("sealed.v1.test-only-key-2."), "sealed to the new key")
        #expect(app.model.toast?.text == "Login saved")
        #expect(model.openForm == nil)
    }

    @Test func aSecondExpiredKeyStopsAndAsksToTypeAgain() async throws {
        let (fake, scripted) = scripted()
        let (_, model, _) = try await ready(fake, scripted: scripted)
        let form = try await open(model, "portal_login")
        form.values["login"] = "bella"
        form.values["password"] = "secret"
        let expired = HubError(code: .formRefused, status: 422, message: "The form expired. Send it again.",
                               details: ["field": .string("password"), "code": .string("key_expired")])
        await scripted.fail("submitForm", with: expired, times: 2)
        let outcome = await form.submit()
        guard case .stays = outcome else { Issue.record("the form stays"); return }
        #expect(await scripted.count("submitForm") == 2, "resent once, never more")
        #expect(form.problem == ModuleFormModel.Problem(field: "password", text: "The form expired. Send it again."))
        #expect(form.values["password"] == "", "the sealed field is empty: type it again")
        #expect(form.values["login"] == "bella")
    }

    @Test func aBadKeySendsNothing() async throws {
        let (fake, scripted) = scripted()
        let (_, model, _) = try await ready(fake, scripted: scripted)
        let form = try await open(model, "portal_login")
        #expect(throws: SealError.key) {
            try ModuleFormModel.payload(fields: form.fields, values: ["password": "x"],
                                        key: SealKey(kid: "k", alg: "RSA-OAEP-256", spki: "AAAA"), module: "school",
                                        form: "portal_login", me: model.hub.me)
        }
        #expect(throws: SealError.key, "no person, no label") {
            try ModuleFormModel.payload(fields: form.fields, values: ["password": "x"], key: form.form?.key,
                                        module: "school", form: "portal_login", me: nil)
        }
        #expect(await fake.receivedForms().isEmpty)
    }

    @Test func aFormThatIsGoneClosesAndTheTabReadsAgain() async throws {
        let (fake, scripted) = scripted()
        let (_, model, _) = try await ready(fake, scripted: scripted)
        let form = try await open(model, "add_note")
        form.values["text"] = "x"
        try await fake.setModuleEnabled(id: "school", enabled: false)
        let outcome = await form.submit()
        guard case .gone = outcome else { Issue.record("gone"); return }
        let reads = await scripted.count("tab")
        await model.finish(outcome)
        #expect(model.openForm == nil)
        #expect((model.error as? HubError)?.code == .moduleOff)
        #expect(await scripted.count("tab") == reads + 1)
    }

    @Test func aFormTheModuleRefusesToOpenShowsItsSentence() async throws {
        let (fake, scripted) = scripted()
        let (_, model, _) = try await ready(fake, scripted: scripted)
        await scripted.fail("form", with: HubError(code: .formRefused, status: 422, message: "This note is gone."))
        model.chooseDocument(try #require(model.screen?.actions.first { $0.id == "add_note" }))
        let form = try #require(model.openForm)
        await form.load()
        #expect(form.form == nil)
        #expect(ErrorWords.text(for: form.loadError) == "This note is gone.")
    }

    // MARK: The client rule

    @Test(arguments: [
        FormField(key: "color", label: LocalizedText(["en": "Colour"]), type: .other("color")),
        FormField(key: "pin", label: LocalizedText(["en": "PIN"]), type: .sealed, seal: "elsewhere"),
    ])
    func aFieldOfANewerContractIsNotDrawnAndNothingIsSent(field: FormField) async throws {
        let (fake, scripted) = scripted()
        await fake.addFormField(field, module: "school", form: "note")
        let (_, model, _) = try await ready(fake, scripted: scripted)
        let form = try await open(model, "add_note")
        form.values["text"] = "x"
        #expect(!form.isDrawable)
        #expect(!form.canSubmit)
        guard case .stays = await form.submit() else { Issue.record("nothing is sent"); return }
        #expect(await scripted.count("submitForm") == 0)
        #expect(await fake.receivedForms().isEmpty)
    }

    @Test func aSetupStepFollowsTheSameRule() {
        let known = SetupField(key: "a", label: LocalizedText(plain: "A"), type: .text, required: true, set: false)
        let sealed = SetupField(key: "b", label: LocalizedText(plain: "B"), type: .sealed, required: true, set: false,
                                seal: "module")
        let device = SetupField(key: "c", label: LocalizedText(plain: "C"), type: .sealed, required: true, set: false,
                                seal: "device")
        let newer = SetupField(key: "d", label: LocalizedText(plain: "D"), type: .other("fingerprint"), required: false,
                               set: false)
        #expect(FieldRule.isDrawable([known, sealed]))
        #expect(!FieldRule.isDrawable([known, device]))
        #expect(!FieldRule.isDrawable([known, newer]))
    }
}
