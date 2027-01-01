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
        #expect(!ModuleFormModel.isReceiverCode("ABCD EFGH IJKL MNO9"), "9 is not base32")
        #expect(ModuleFormModel.isReceiverCode("ABCD EFGH 1JKL MN0P"), "a 1 or a 0 reads as I or O (R6 #27)")
        #expect(!ModuleFormModel.isReceiverCode("ABCDEFGH"))
        #expect(ModuleFormModel.typedCode("ywkm-ktlr 89 hzn7pwc2xyz") == "YWKM KTLR HZN7 PWC2", "only A–Z and 2–7, 16")
        #expect(ModuleFormModel.typedCode("y0km 1tlr") == "YOKM ITLR", "a typed 0 or 1 is the O or the I (R6 #27)")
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

    // MARK: After the answer (docs/CONTRACT.md "Confirmations opened by an answer", R1–R9)

    @Test func onlyAPairingFormKeepsItsSheetForTheAnswer() {
        let named = TabActionResult(toast: "Confirm on your iPhone.", confirm: "ntf_abcdefghijklmnop")
        #expect(ModuleFormModel.route(named, pairing: true, confirms: true) == .confirm("ntf_abcdefghijklmnop"))
        #expect(ModuleFormModel.route(named, pairing: false, confirms: true) == .close,
                "any other form closes first; the tab may open it (R5, R7)")
        #expect(ModuleFormModel.route(named, pairing: true, confirms: false) == .close, "no confirmations here")
        let plain = TabActionResult(toast: "Saved")
        #expect(ModuleFormModel.route(plain, pairing: true, confirms: true) == .wait, "a pairing waits for one")
        #expect(ModuleFormModel.route(plain, pairing: false, confirms: true) == .close)
    }

    /// A document as the session route answers it, for the rules' own checks.
    private func document(id: String = "ntf_abcdefghijklmnop", module: String = "vault", account: String = "acc_1",
                          person: String = "per_1", created: Date, cap: String? = "cap", state: String = "open")
        -> ConfirmDocument {
        let item = ConfirmItem(id: "\(module):c_1", account: account, person: person, title: "Pair x?", code: "1234",
                               requires: "device", createdAt: HubJSON.formatTime(created),
                               expiresAt: HubJSON.formatTime(created.addingTimeInterval(300)))
        return ConfirmDocument(state: state, hub: "https://hub.example.org", id: id, module: module,
                               moduleName: "Vault", item: item, cap: cap)
    }

    @Test func aNamedConfirmationOpensOnlyForTheModuleThatAnsweredThisPersonThisDeviceAndOnlyAFreshOne() {
        let tap = Date(timeIntervalSince1970: 1_800_000_000)
        let context = ConfirmCenter.AnswerContext(module: "vault", prior: ["ntf_oldoldoldoldoldo"], at: tap)
        func passes(_ d: ConfirmDocument, id: String = "ntf_abcdefghijklmnop") -> Bool {
            ConfirmCenter.passesAnswerRules(d, id: id, context: context, account: "acc_1", person: "per_1")
        }
        #expect(passes(document(created: tap.addingTimeInterval(1))))
        #expect(!passes(document(module: "school", created: tap)), "R1: another module's")
        #expect(!passes(document(account: "acc_2", created: tap)), "R2: another account")
        #expect(!passes(document(person: "per_2", created: tap)), "R2: another person")
        #expect(!passes(document(created: tap, cap: nil)), "R3: not sent to this device")
        #expect(!passes(document(created: tap, state: "approved")), "R3: decided")
        #expect(!passes(document(id: "ntf_oldoldoldoldoldo", created: tap), id: "ntf_oldoldoldoldoldo"),
                "R4: it waited before the tap")
        #expect(!passes(document(created: tap.addingTimeInterval(-61))), "R4: written over a minute before the tap")
        #expect(passes(document(created: tap.addingTimeInterval(-59))), "within the clock skew")
        #expect(!passes(document(created: tap), id: "ntf_bbbbbbbbbbbbbbbb"), "the document of another id")
    }

    /// The "Pair a Mac" form of `app`, filled with the waiting Mac's code (scanned or typed) and sent.
    private func paired(_ app: App, scanned: Bool = true) async throws -> (ModuleFormModel, TabActionResult) {
        let form = await PairingTests.form(app)
        form.waitSleep = { _ in }
        form.values["code"] = FakeHub.pairingCode
        if scanned { form.markScanned(at: app.clock.now) }
        guard case .done(let result) = await form.submit() else { throw FormTestError.notTaken }
        return (form, result)
    }

    enum FormTestError: Error { case notTaken }

    @Test func aPairingsAnswerTurnsTheSheetIntoItsConfirmationAndOneFaceIDPairs() async throws {
        let app = try await PairingTests.make()
        let (form, result) = try await paired(app)
        #expect(result.confirm != nil)
        #expect(await form.take(result), "the sheet stays")
        #expect(form.stage == .confirming && form.showsCompactPairing)
        let sheet = try #require(form.confirmation)
        #expect(sheet.ref.id == result.confirm && sheet.ref.module == "school", "R1: the module is the form's")
        #expect(form.startsFaceID(now: app.clock.now, sceneActive: true, voiceOver: false, switchControl: false))
        #expect(app.center.shownInPlace == sheet.ref.id, "R9: its push shows no banner")
        #expect(app.center.sheet == nil, "no second sheet over the tab")
        await sheet.approve()
        #expect(sheet.phase == .done(.paired(FakeHub.pairingName)))
        form.closed()
        #expect(app.center.shownInPlace == nil)
        let closing = try #require(form.closingAnswer(toast: false))
        #expect(closing.toast == nil && closing.confirm == nil && closing.document != nil)
    }

    @Test func aPairingOfAnotherKeyIsNeverShownInThisSheet() async throws {
        let app = try await PairingTests.make()
        // A lying hub: whatever code is sent, it asks to pin a stranger's key, and names it.
        await app.hub.pairAnyCode()
        let (form, result) = try await paired(app)
        #expect(result.confirm != nil)
        #expect(!(await form.take(result)), "R5: not this sheet's pairing: the sheet closes")
        #expect(form.stage == .fields && form.confirmation == nil)
        #expect(form.closingAnswer(toast: true)?.confirm == result.confirm, "the tab decides on it with R1–R4")
    }

    @Test func aConfirmationThatIsNotAPairingIsNeverShownInThePairingsSheet() async throws {
        let app = try await PairingTests.make()
        await app.hub.withholdConfirmIDs()
        let (form, _) = try await paired(app)
        // The module names a plain confirmation it wrote just now instead.
        let plain = try #require(await app.hub.askConfirm(.plain))
        #expect(!(await form.take(TabActionResult(toast: "Confirm on your iPhone.", confirm: plain))), "R5")
        #expect(form.confirmation == nil)
    }

    @Test func anAnswerWithoutTheIDWaitsAndOpensOnlyThisSheetsPairing() async throws {
        let app = try await PairingTests.make()
        await app.hub.withholdConfirmIDs()
        let (form, result) = try await paired(app)
        #expect(result.confirm == nil)
        // Another confirmation of the module lands during the wait: never taken (R6).
        let plain = try #require(await app.hub.askConfirm(.plain))
        #expect(await form.take(result))
        #expect(await eventually { form.stage == .confirming }, "found in the pending list")
        #expect(form.confirmation?.request?.trust?.name == FakeHub.pairingName)
        #expect(form.confirmation?.ref.id != plain)
        #expect(!app.center.arrivedInFront(PushConfirmRef(origin: app.hub.origin, id: plain, device: "d", cap: "c",
                                                          module: "school")), "R9: its banner shows")
        #expect(!form.waitedOut)
    }

    @Test func aWaitThatFindsOnlyAnotherKeysPairingTakesNothingAndClosesWithTheToast() async throws {
        let app = try await PairingTests.make()
        await app.hub.withholdConfirmIDs()
        await app.hub.pairAnyCode()
        let (form, result) = try await paired(app)
        #expect(await form.take(result))
        #expect(await eventually { form.waitedOut })
        #expect(form.confirmation == nil, "R6: the stranger's pairing is never taken")
        #expect(app.center.shownInPlace == nil)
        #expect(form.closingAnswer(toast: true)?.toast == "Confirm on your iPhone.")
    }

    /// The sheet may take the confirmation itself: no banner for it, from the submit until the sheet is gone.
    @Test func noBannerComesForWhatTheSheetTakes() async throws {
        let app = try await PairingTests.make()
        let form = await PairingTests.form(app)
        form.waitSleep = { _ in }
        form.values["code"] = FakeHub.pairingCode
        app.center.formAsks(form.id, module: form.moduleID)
        guard case .done(let result) = await form.submit() else { throw FormTestError.notTaken }
        #expect(app.center.pending.map(\.id) == [result.confirm], "the hub lists it before the sheet has it")
        #expect(app.center.banner.isEmpty)
        #expect(await form.take(result) && form.stage == .confirming)
        #expect(app.center.banner.isEmpty)
        // Closed undecided: it waits in the banner once the sheet is gone.
        form.closed()
        #expect(app.center.banner.isEmpty, "the sheet still goes down")
        app.center.formGone(form.id)
        #expect(app.center.banner.map(\.id) == [result.confirm])
    }

    /// The wait ends with nothing of the sheet's own: what the module did ask comes to the banner then. What the banner
    /// said before stays all along, and a push keeps its own rule.
    @Test func theBannerComesAfterAWaitThatFoundNothing() async throws {
        let app = try await PairingTests.make()
        let earlier = try #require(await app.hub.askConfirm(.plain))
        await app.center.refreshPending(app.active)
        #expect(app.center.banner.map(\.id) == [earlier])
        await app.hub.withholdConfirmIDs()
        await app.hub.pairAnyCode()
        let form = await PairingTests.form(app)
        form.waitSleep = { _ in }
        form.values["code"] = FakeHub.pairingCode
        app.center.formAsks(form.id, module: form.moduleID)
        guard case .done(let result) = await form.submit() else { throw FormTestError.notTaken }
        #expect(await form.take(result))
        #expect(await eventually { form.waitedOut })
        #expect(app.center.pending.count == 2 && app.center.banner.map(\.id) == [earlier])
        let stranger = try #require(app.center.pending.first { $0.id != earlier })
        #expect(!app.center.arrivedInFront(PushConfirmRef(origin: app.hub.origin, id: stranger.id, device: "d", cap: "c",
                                                          module: stranger.module)), "R9: its push shows")
        form.closed()
        app.center.formGone(form.id)
        #expect(Set(app.center.banner.map(\.id)) == [earlier, stranger.id])
    }

    @Test func aNamedIDThatDoesNotOpenFallsBackToTheWaitForThisSheetsPairing() async throws {
        let app = try await PairingTests.make()
        await app.hub.withholdConfirmIDs()
        let (form, _) = try await paired(app)
        #expect(await form.take(TabActionResult(toast: "Confirm on your iPhone.", confirm: "ntf_aaaaaaaaaaaaaaaa")))
        #expect(await eventually { form.stage == .confirming }, "a 404: the wait finds the pairing")
    }

    @Test func aConfirmationThatWaitedBeforeTheSubmitIsNotOpened() async throws {
        let app = try await PairingTests.make()
        // A pairing of the same Mac already waits (an earlier, abandoned sheet).
        let earlier = try #require(await app.hub.askPairing())
        await app.center.refreshPending(app.active)
        await app.hub.withholdConfirmIDs()
        let (form, _) = try await paired(app)
        #expect(!(await form.take(TabActionResult(toast: "x", confirm: earlier))) || form.stage == .waiting)
        #expect(form.confirmation?.ref.id != earlier, "R4: it waited before the submit")
    }

    // MARK: Auto Face ID (R8)

    private func start(_ change: (inout ConfirmSheetModel.AutoStart) -> Void = { _ in }) -> Bool {
        var a = ConfirmSheetModel.AutoStart(ready: true, purePairing: true, keyCode: "YWKMKTLRHZN7PWC2",
                                            sentCode: "YWKMKTLRHZN7PWC2", scanned: true, sinceScan: 2,
                                            sceneStayedActive: true, status: .new(fingerprint: "YWKM KTLR HZN7 PWC2"),
                                            warned: false, voiceOver: false, switchControl: false, used: false)
        change(&a)
        return ConfirmSheetModel.startsFaceID(a)
    }

    @Test func faceIDStartsByItselfOnlyWhenEveryConditionHolds() {
        #expect(start())
        #expect(start { $0.status = .pinned(fingerprint: "YWKM KTLR HZN7 PWC2", since: Date()) }, "pinned, same key")
        #expect(!start { $0.ready = false })
        #expect(!start { $0.purePairing = false }, "a bundle or not a pairing")
        #expect(!start { $0.keyCode = "AAAABBBBCCCCDDDD" }, "another kept code, not this sheet's")
        #expect(!start { $0.sentCode = "" })
        #expect(!start { $0.scanned = false }, "typed or pasted")
        #expect(!start { $0.sinceScan = 10.5 }, "more than 10 s after the scan")
        #expect(!start { $0.sinceScan = nil })
        #expect(!start { $0.sceneStayedActive = false }, "the app left the front since the scan")
        #expect(!start { $0.status = .changed(pinned: "A", offered: "B") })
        #expect(!start { $0.status = .unknown })
        #expect(!start { $0.warned = true }, "a trust warning")
        #expect(!start { $0.voiceOver = true })
        #expect(!start { $0.switchControl = true })
        #expect(!start { $0.used = true }, "once per sheet, never after a cancel")
    }

    @Test func theSheetsOwnConditionsForFaceIDByItself() async throws {
        let app = try await PairingTests.make()
        let (form, result) = try await paired(app)
        #expect(await form.take(result))
        let now = app.clock.now
        #expect(form.startsFaceID(now: now, sceneActive: true, voiceOver: false, switchControl: false))
        #expect(!form.startsFaceID(now: now.addingTimeInterval(11), sceneActive: true, voiceOver: false,
                                   switchControl: false), "too long after the scan")
        #expect(!form.startsFaceID(now: now, sceneActive: false, voiceOver: false, switchControl: false))
        form.sceneLeft()
        #expect(!form.startsFaceID(now: now, sceneActive: true, voiceOver: false, switchControl: false),
                "it left the front once since the scan")
        form.markScanned(at: now)
        #expect(form.startsFaceID(now: now, sceneActive: true, voiceOver: false, switchControl: false))
        form.autoFaceIDStarted()
        #expect(!form.startsFaceID(now: now, sceneActive: true, voiceOver: false, switchControl: false), "once")

        let typedApp = try await PairingTests.make()
        let (typed, typedResult) = try await paired(typedApp, scanned: false)
        #expect(await typed.take(typedResult))
        #expect(typed.showsCompactPairing, "typed: still this sheet's pairing")
        #expect(!typed.startsFaceID(now: typedApp.clock.now, sceneActive: true, voiceOver: false, switchControl: false),
                "never with a typed code")
    }

    // MARK: An action's confirmation (R7)

    @Test func anActionThatNamesAFreshConfirmationOpensItOverTheTabInsteadOfTheToast() async throws {
        let app = try await ConfirmSheetModelTests.make()
        let tab = ModuleTabModel(moduleID: "school", label: "Diary", hub: app.active, app: app.model, language: "en")
        await app.center.refreshPending(app.active)
        let context = app.center.answerContext(module: "school")
        let id = try #require(await app.hub.askConfirm(.plain))
        app.model.toast = nil
        await tab.apply(TabActionResult(toast: "Approve it on your iPhone", confirm: id), context: context)
        #expect(app.center.sheet?.ref.id == id && app.center.sheet?.ref.module == "school")
        #expect(app.model.toast == nil, "no toast: the sheet says it")
        app.center.close()

        await tab.apply(TabActionResult(toast: "Approve it on your iPhone", confirm: "ntf_aaaaaaaaaaaaaaaa"),
                        context: context)
        #expect(app.center.sheet == nil)
        #expect(app.model.toast?.text == "Approve it on your iPhone", "one that does not open keeps the toast")
    }

    @Test func anActionNamingAConfirmationThatWaitedBeforeTheTapOrAnotherModulesDoesNotOpen() async throws {
        let app = try await ConfirmSheetModelTests.make()
        let tab = ModuleTabModel(moduleID: "school", label: "Diary", hub: app.active, app: app.model, language: "en")
        let earlier = try #require(await app.hub.askConfirm(.plain))
        await app.center.refreshPending(app.active)
        await tab.apply(TabActionResult(toast: "t", confirm: earlier),
                        context: app.center.answerContext(module: "school"))
        #expect(app.center.sheet == nil, "R4: it waited before the tap")
        let other = ModuleTabModel(moduleID: "photos", label: "Photos", hub: app.active, app: app.model, language: "en")
        let context = app.center.answerContext(module: "photos")
        let fresh = try #require(await app.hub.askConfirm(.plain))
        await other.apply(TabActionResult(toast: "t", confirm: fresh), context: context)
        #expect(app.center.sheet == nil, "R1: a confirmation of the school module named by photos")
        await tab.apply(TabActionResult(toast: "t", confirm: fresh), context: nil)
        #expect(app.center.sheet == nil, "no context (an older path): the banner and the toast")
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

    @Test func aModulesRefusalRestoresThePrefilledSealedValuesWithoutReadingTheFormAgain() async throws {
        let app = try await ConfirmSheetModelTests.make()
        await app.hub.offerSavedLogins()
        let form = ModuleFormModel(moduleID: "school", formID: "add", opener: .document("save_login"),
                                   actionTitle: "Save a login", hub: app.active, confirms: app.center, language: "en")
        await form.load()
        form.fillDeviceSealed(["password": "hunter2"])
        form.values["site"] = "ftp://login.example.com"
        let reads = await app.hub.receivedForms().count
        guard case .stays = await form.submit() else { Issue.record("the module refuses the address"); return }
        #expect(form.problem?.field == "site", "422 form_refused at the site")
        #expect(form.values["password"] == "hunter2", "the prefilled value is back for the next try")
        #expect(await app.hub.receivedForms().count == reads + 1, "sent once")

        let typed = ModuleFormModel(moduleID: "school", formID: "add", opener: .document("save_login"),
                                    actionTitle: "Save a login", hub: app.active, confirms: app.center, language: "en")
        await typed.load()
        typed.values["password"] = "typed by hand"
        typed.values["site"] = "ftp://login.example.com"
        _ = await typed.submit()
        #expect(typed.values["password"] == "", "typed, not prefilled: gone once sent")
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
