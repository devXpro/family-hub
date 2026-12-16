import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The form sheets' behaviour of the UX polish (SPEC §2.3–§2.5) on FakeHub: the unsaved-changes guard and an edit
/// form's ✓, the scan layout's helpers, the answer's route into a confirmation in place (or the wait for one), the
/// auto Face ID conditions, an action's confirmation over the tab, and the seam of fields sealed to the device.
@MainActor
@Suite("Forms: changes, scan layout, confirmation in place")
struct FormPolishAppTests {
    typealias App = ConfirmSheetModelTests.ConfirmApp

    // MARK: Unsaved changes, edit forms

    @Test func changesAreMeasuredAgainstWhatTheFormBrought() {
        #expect(!ModuleFormModel.differs([:], [:]))
        #expect(!ModuleFormModel.differs(["a": ""], [:]), "an empty value is no value")
        #expect(ModuleFormModel.differs(["a": "x"], [:]))
        #expect(ModuleFormModel.differs(["a": ""], ["a": "x"]), "a prefill cleared is a change")
        #expect(!ModuleFormModel.differs(["a": "x", "b": ""], ["a": "x"]))
    }

    @Test func aNewFormIsDirtyOnceSomethingIsTypedAndItsCheckWaitsOnlyForTheRequiredFields() async throws {
        let app = try await ConfirmSheetModelTests.make()
        let form = ModuleFormModel(moduleID: "school", formID: "note", opener: .document("add_note"),
                                   actionTitle: "Add a note", hub: app.active, confirms: app.center, language: "en")
        await form.load()
        #expect(!form.isDirty && !form.isEdit && !form.canSubmit, "nothing typed, the note is required")
        form.values["text"] = "Buy milk"
        #expect(form.isDirty && form.canSubmit)
        form.values["text"] = ""
        #expect(!form.isDirty, "typed and erased: nothing to lose")
    }

    @Test func anEditFormsCheckWaitsUntilSomethingChanged() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, now: { ModuleFormTests.now })
        let testApp = await TestApp.make([fake])
        let hub = try #require(testApp.model.active)
        let tab = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: testApp.model, language: "en")
        await tab.load()
        // A note to edit: added through the form first.
        let add = tab.makeForm("note", title: "Add a note", opener: .document("add_note"))
        await add.load()
        add.values["text"] = "Field trip"
        guard case .done(let added) = await add.submit() else { Issue.record("added"); return }
        await tab.apply(added)
        let row = try #require(tab.screen?.sections.first { $0.id == "notes" }?.rows.first)
        let edit = tab.makeForm("note", title: "Edit", opener: TabActionRequest(section: "notes", row: row.id,
                                                                                 action: "edit"))
        await edit.load()
        #expect(edit.values["text"] == "Field trip" && edit.isEdit)
        #expect(!edit.canSubmit, "nothing changed yet")
        edit.values["text"] = "Field trip on Friday"
        #expect(edit.canSubmit && edit.isDirty)
        edit.values["text"] = "Field trip"
        #expect(!edit.canSubmit, "back as it was")
    }

    // MARK: The scan layout

    @Test func theScanLayoutOpensOnTheCameraOnlyWithACameraAndWithoutVoiceOver() {
        #expect(ModuleFormModel.startMode(cameraUsable: true, voiceOver: false) == .camera)
        #expect(ModuleFormModel.startMode(cameraUsable: false, voiceOver: false) == .code, "no camera, or denied")
        #expect(ModuleFormModel.startMode(cameraUsable: true, voiceOver: true) == .code, "VoiceOver types the code")
    }

    @Test func aReceiversCodeIsSixteenBase32CharactersTypedInGroupsOfFour() {
        #expect(ModuleFormModel.isReceiverCode(FakeHub.pairingCode))
        #expect(ModuleFormModel.isReceiverCode(ReceiverCode.grouped(FakeHub.pairingCode).lowercased()))
        #expect(!ModuleFormModel.isReceiverCode("https://example.com/pair"), "another QR: ignored with a hint")
        #expect(!ModuleFormModel.isReceiverCode("ABCD EFGH IJKL MNO1"), "1 is not base32")
        #expect(!ModuleFormModel.isReceiverCode("ABCDEFGH"))
        #expect(ModuleFormModel.typedCode("ywkm-ktlr 0189 hzn7pwc2xyz") == "YWKM KTLR HZN7 PWC2", "only A–Z and 2–7, 16")
        #expect(ModuleFormModel.codeCount("YWKM KTLR") == 8)
    }

    @Test func thePairingFormHasTheScanLayout() async throws {
        let app = try await PairingTests.make()
        let form = await PairingTests.form(app)
        #expect(form.scanField?.key == "code")
        let note = ModuleFormModel(moduleID: "school", formID: "note", opener: .document("add_note"),
                                   actionTitle: "Add a note", hub: app.active, confirms: app.center, language: "en")
        await note.load()
        #expect(note.scanField == nil)
    }

    // MARK: After the answer

    @Test func theAnswerRoutesToItsConfirmationOrAWaitOrTheToast() {
        let named = TabActionResult(toast: "Confirm on your iPhone.", confirm: "ntf_abcdefghijklmnop")
        #expect(ModuleFormModel.route(named, pairing: false, confirms: true) == .confirm("ntf_abcdefghijklmnop"))
        #expect(ModuleFormModel.route(named, pairing: true, confirms: false) == .close, "no confirmations here")
        let plain = TabActionResult(toast: "Saved")
        #expect(ModuleFormModel.route(plain, pairing: true, confirms: true) == .wait, "a pairing waits for one")
        #expect(ModuleFormModel.route(plain, pairing: false, confirms: true) == .close)
    }

    @Test func aPairingsAnswerTurnsTheSheetIntoItsConfirmationAndOneFaceIDPairs() async throws {
        let app = try await PairingTests.make()
        let form = await PairingTests.form(app)
        form.values["code"] = FakeHub.pairingCode
        form.scanned = true
        guard case .done(let result) = await form.submit() else { Issue.record("taken"); return }
        #expect(result.confirm != nil)
        #expect(await form.take(result), "the sheet stays")
        #expect(form.stage == .confirming)
        let sheet = try #require(form.confirmation)
        #expect(sheet.ref.id == result.confirm && sheet.isCompactPairing)
        #expect(sheet.startsFaceID(ownSubmit: true, sceneActive: true, voiceOver: false))
        #expect(app.center.inPlace.contains(sheet.ref.id), "its push shows no banner")
        #expect(app.center.sheet == nil, "no second sheet over the tab")
        await sheet.approve()
        #expect(sheet.phase == .done(.paired(FakeHub.pairingName)))
        // Closing: the tab takes the document without the toast, and the push shows again.
        form.closed()
        #expect(!app.center.inPlace.contains(sheet.ref.id))
        let closing = try #require(form.closingAnswer(toast: false))
        #expect(closing.toast == nil && closing.confirm == nil && closing.document != nil)
    }

    @Test func anAnswerWithoutTheIDWaitsAndOpensTheModulesNextConfirmation() async throws {
        let app = try await PairingTests.make()
        await app.hub.withholdConfirmIDs()
        let form = await PairingTests.form(app)
        form.waitSleep = { _ in }
        form.values["code"] = FakeHub.pairingCode
        guard case .done(let result) = await form.submit() else { Issue.record("taken"); return }
        #expect(result.confirm == nil)
        #expect(await form.take(result))
        #expect(await eventually { form.stage == .confirming }, "found in the pending list")
        #expect(form.confirmation?.request?.trust?.name == FakeHub.pairingName)
        #expect(!form.waitedOut)
    }

    @Test func aWaitThatFindsNothingClosesWithTheToast() async throws {
        let app = try await PairingTests.make()
        await app.hub.withholdConfirmIDs()
        let form = await PairingTests.form(app)
        form.waitSleep = { _ in }
        // An answer naming nothing, and no new confirmation of the module.
        #expect(await form.take(TabActionResult(toast: "Confirm on your iPhone.")))
        #expect(await eventually { form.waitedOut })
        #expect(form.stage == .waiting)
        #expect(form.closingAnswer(toast: true)?.toast == "Confirm on your iPhone.")
    }

    @Test func anIDThatDoesNotOpenFallsBackToTheWait() async throws {
        let app = try await PairingTests.make()
        let form = await PairingTests.form(app)
        form.waitSleep = { _ in }
        #expect(await form.take(TabActionResult(toast: "Confirm on your iPhone.", confirm: "ntf_aaaaaaaaaaaaaaaa")))
        #expect(form.stage == .waiting || form.waitedOut, "a 404: the wait, then the toast")
        #expect(await eventually { form.waitedOut })
    }

    @Test func aWaitingSheetTakesTheModulesPushWithNoBanner() async throws {
        let app = try await PairingTests.make()
        let form = await PairingTests.form(app)
        form.waitPoll = .seconds(3600)
        form.waitSleep = { _ in try? await Task.sleep(for: .seconds(3600)) }
        form.startWaiting()
        _ = try #require(await app.hub.askPairing())
        let push = try #require(await app.hub.sentPushes().last { $0.payload.kind == .confirm })
        #expect(app.model.push.hidesBanner(push.dictionary), "the waiting sheet takes it")
        #expect(await eventually { form.stage == .confirming })
        #expect(app.model.push.hidesBanner(push.dictionary), "on screen now: still no banner")
        form.closed()
        #expect(!app.model.push.hidesBanner(push.dictionary), "the sheet closed: the banner shows again")
    }

    // MARK: Auto Face ID

    @Test func faceIDStartsByItselfOnlyWhenEveryConditionHolds() {
        let match = TrustCheck.matches(code: FakeHub.pairingCode)
        func starts(own: Bool = true, check: TrustCheck? = match, warning: ConfirmSheetModel.TrustWarning? = nil,
                    active: Bool = true, voiceOver: Bool = false) -> Bool {
            ConfirmSheetModel.startsFaceID(ownSubmit: own, check: check, warning: warning, sceneActive: active,
                                           voiceOver: voiceOver)
        }
        #expect(starts())
        #expect(!starts(own: false), "opened from a push or the banner")
        #expect(!starts(check: .mismatch(fingerprint: "AAAA")), "not the code entered here")
        #expect(!starts(check: .needsCode))
        #expect(!starts(check: nil), "not a pairing")
        #expect(!starts(warning: .another), "a warning stands")
        #expect(!starts(active: false), "the app is not in front")
        #expect(!starts(voiceOver: true), "VoiceOver: the person presses the button")
    }

    // MARK: An action's confirmation

    @Test func anActionThatNamesAConfirmationOpensItOverTheTabInsteadOfTheToast() async throws {
        let app = try await ConfirmSheetModelTests.make()
        let tab = ModuleTabModel(moduleID: "school", label: "Diary", hub: app.active, app: app.model, language: "en")
        let id = try #require(await app.hub.askConfirm(.plain))
        app.model.toast = nil
        await tab.apply(TabActionResult(toast: "Approve it on your iPhone", confirm: id))
        #expect(app.center.sheet?.ref.id == id)
        #expect(app.model.toast == nil, "no toast: the sheet says it")
        app.center.close()

        await tab.apply(TabActionResult(toast: "Approve it on your iPhone", confirm: "ntf_aaaaaaaaaaaaaaaa"))
        #expect(app.center.sheet == nil)
        #expect(app.model.toast?.text == "Approve it on your iPhone", "one that does not open keeps the toast")
    }

    // MARK: Fields sealed to the device

    @Test func sealedValuesAreWipedOnEveryDismissalAndOnlyPrefilledOnesComeBackAfterARefusal() {
        let fields = [
            FormField(key: "site", label: LocalizedText(["en": "Site"]), type: .text),
            FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .sealed,
                      seal: FieldRule.deviceSeal),
            FormField(key: "token", label: LocalizedText(["en": "Token"]), type: .sealed),
        ]
        let wiped = ModuleFormModel.wipingSealed(["site": "a", "password": "p", "token": "t"], fields: fields)
        #expect(wiped == ["site": "a", "password": "", "token": "t"], "only fields sealed to the device")
        let back = ModuleFormModel.restoringSealed(["site": "b", "password": ""], from: ["password": "p"],
                                                    keys: ["password"])
        #expect(back == ["site": "b", "password": "p"])
        #expect(ModuleFormModel.restoringSealed(["password": ""], from: ["password": "p"], keys: []) == ["password": ""],
                "typed by the person, not prefilled: gone once sent")
    }

    @Test func theSealedPrefillsSeamFillsOnlyFieldsSealedToTheDevice() async throws {
        let app = try await ConfirmSheetModelTests.make()
        await app.hub.offerSavedLogins()
        let form = ModuleFormModel(moduleID: "school", formID: "add", opener: .document("save_login"),
                                   actionTitle: "Save a login", hub: app.active, confirms: app.center, language: "en")
        await form.load()
        form.fillDeviceSealed(["password": "hunter2", "site": "https://evil.example.com"])
        #expect(form.values["password"] == "hunter2" && form.values["site"] == "")
        #expect(!form.isDirty, "a prefill is not a change")
        form.closed()
        #expect(form.values["password"] == "", "wiped when the sheet closes")
    }
}
