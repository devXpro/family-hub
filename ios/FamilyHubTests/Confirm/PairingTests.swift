import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Pairing a receiver in the app (docs/CONTRACT.md "Pairing a receiver"): a form whose field has `pins: receiver`
/// keeps the code the person entered (never the form's prefill), and a later read of that form without the field is
/// refused; the module's trust confirmation is approved only on a machine match: a kept code that matches, or, with
/// nothing kept, a code scanned or typed on the sheet itself; a kept code that does not match can only be denied. An
/// approval pins the receiver with one Face ID and no trust step, uses the kept code up and sends a signed decision
/// with no envelope; the sheet lists the module's trusted receivers and warns as the trust step does (SR3 H1).
@MainActor
@Suite("Pairing a receiver in the app")
struct PairingTests {
    typealias App = ConfirmSheetModelTests.ConfirmApp

    static let opener = TabActionRequest.document("pair")

    /// Alice's app with confirmation keys, the school diary offering "Pair a Mac".
    static func make(scripted: Bool = false) async throws -> App {
        let app = try await ConfirmSheetModelTests.make(scripted: scripted)
        await app.hub.offerPairing()
        return app
    }

    /// The "Pair a Mac" form, read.
    static func form(_ app: App) async -> ModuleFormModel {
        let form = ModuleFormModel(moduleID: "school", formID: "pair", opener: opener, actionTitle: "Pair a Mac",
                                   hub: app.active, confirms: app.center, language: "en")
        await form.load()
        return form
    }

    /// The "Pair a Mac" form, read and filled with `code`, then sent.
    static func pair(_ app: App, code: String) async throws -> ModuleFormModel.Outcome {
        let form = await form(app)
        #expect(form.fields.first?.scansQR == true && form.fields.first?.pinsReceiver == true)
        form.values["code"] = code
        return await form.submit()
    }

    /// The newest pairing push, tapped.
    static func openLatest(_ app: App) async throws -> ConfirmSheetModel {
        let push = try #require(await app.hub.sentPushes().last { $0.payload.kind == .confirm })
        await app.model.push.openNotification(push.dictionary)
        let sheet = try #require(app.center.sheet)
        #expect(await eventually { sheet.phase != .loading })
        return sheet
    }

    static func kept(_ app: App) -> [String] {
        app.center.kept.codes(origin: app.hub.origin, module: "school", now: app.clock.now)
    }

    @Test func theCodeSentWithTheFormMakesThePairingAOneTapApproval() async throws {
        let app = try await Self.make()
        let typed = ReceiverCode.grouped(FakeHub.pairingCode).lowercased()
        guard case .done(let result) = try await Self.pair(app, code: typed) else {
            Issue.record("the form was taken")
            return
        }
        #expect(result.toast == "Confirm on your iPhone.")
        #expect(Self.kept(app) == [FakeHub.pairingCode])
        // The pending list was read again: the pairing waits in the banner.
        #expect(app.center.pending.first?.title == "Pair macbook-pro?")

        let sheet = try await Self.openLatest(app)
        #expect(sheet.request?.trust?.name == "macbook-pro")
        #expect(sheet.trustCheck == .matches(code: FakeHub.pairingCode))
        #expect(sheet.canApprove && sheet.isApprovable && !sheet.codeOnSheet)
        #expect(sheet.trusted.isEmpty && sheet.trustWarning == nil, "a first receiver: no warning")
        let before = app.verifier.count
        await sheet.approve()
        #expect(sheet.phase == .done(.paired("macbook-pro")))
        #expect(app.verifier.count == before + 1, "one Face ID, no trust step")
        let done = await app.result(sheet)
        #expect(done?.state == "approved" && done?.signed == true && done?.envelope == nil)
        let pin = try #require(app.center.pins(app.hub.origin).first)
        #expect(pin.name == "macbook-pro" && pin.module == "school" && pin.receiver.hasPrefix("rcv_pair_"))
        #expect(Self.kept(app).isEmpty, "the code is used up")
    }

    @Test func aCodeTheModuleRefusesIsNotKept() async throws {
        let app = try await Self.make()
        guard case .stays = try await Self.pair(app, code: "AAAA BBBB CCCC DDDD") else {
            Issue.record("the module refused it")
            return
        }
        #expect(Self.kept(app).isEmpty)
    }

    @Test func aKeyThatIsNotTheEnteredCodeCanOnlyBeDenied() async throws {
        let app = try await Self.make()
        app.center.kept.keep("AAAA BBBB CCCC DDDD", origin: app.hub.origin, module: "school", now: app.clock.now)
        _ = try #require(await app.hub.askPairing())
        let sheet = try await Self.openLatest(app)
        #expect(sheet.trustCheck == .mismatch(fingerprint: ReceiverCode.grouped(FakeHub.pairingCode)))
        #expect(!sheet.isApprovable && sheet.phase == .ready)
        #expect(!sheet.codeOnSheet, "no scan on the sheet: only Deny")
        // Even the right code entered on the sheet does not help: what was kept decides.
        sheet.enteredCode = FakeHub.pairingCode
        #expect(!sheet.isApprovable)
        let before = app.verifier.count
        await sheet.approve()
        #expect(sheet.phase == .ready && app.verifier.count == before, "no Face ID, nothing sent")
        #expect(await app.result(sheet)?.state == "open")
        await sheet.deny()
        #expect(sheet.phase == .done(.denied))
        #expect(app.center.pins(app.hub.origin).isEmpty)
        #expect(Self.kept(app).count == 1, "a denial keeps what was entered")
    }

    @Test func withNothingKeptApproveWaitsForAMatchingCodeOnTheSheet() async throws {
        let app = try await Self.make()
        _ = try #require(await app.hub.askPairing())
        let sheet = try await Self.openLatest(app)
        #expect(sheet.codeOnSheet && sheet.trustCheck == .needsCode && !sheet.isApprovable)
        let before = app.verifier.count
        await sheet.approve()
        #expect(sheet.phase == .ready && app.verifier.count == before, "no Face ID without a code")

        // Typing: a part of a code says nothing yet; a whole other code is wrong; the right one, typed any way, matches.
        sheet.enteredCode = "aaaa bbbb"
        #expect(!sheet.isApprovable && !sheet.isWrongEntry)
        sheet.enteredCode = "AAAA-BBBB-CCCC-DDDD"
        #expect(!sheet.isApprovable && sheet.isWrongEntry)
        await sheet.approve()
        #expect(sheet.phase == .ready && app.verifier.count == before)
        sheet.enteredCode = ReceiverCode.grouped(FakeHub.pairingCode).lowercased()
        #expect(sheet.trustCheck == .matches(code: FakeHub.pairingCode) && sheet.isApprovable && !sheet.isWrongEntry)
        await sheet.approve()
        #expect(sheet.phase == .done(.paired("macbook-pro")))
        #expect(app.verifier.count == before + 1)
        #expect(await app.result(sheet)?.state == "approved")
        #expect(app.center.pins(app.hub.origin).count == 1)
    }

    @Test func aPendingPairingOpensFromTheBanner() async throws {
        let app = try await Self.make()
        _ = try #require(await app.hub.askPairing())
        await app.center.refreshPending(app.active)
        let pending = try #require(app.center.pending.first)
        #expect(pending.title == "Pair macbook-pro?")
        await app.center.open(pending, on: app.active, device: app.center.entry(for: app.active)?.deviceID)
        let sheet = try #require(app.center.sheet)
        #expect(sheet.request?.trust != nil && sheet.canApprove && !sheet.isApprovable)
        sheet.enteredCode = FakeHub.pairingCode
        await sheet.approve()
        #expect(sheet.phase == .done(.paired("macbook-pro")))
        await app.center.refreshPending(app.active)
        #expect(app.center.pending.isEmpty)
    }

    @Test func theIPhoneRegistersThatItCanApprovePairings() async throws {
        let app = try await Self.make()
        // Only devices that registered `confirm_features: ["trust"]` get a pairing (and `mint` a mint): this one does.
        #expect(await app.hub.askPairing() != nil)
        #expect(PushRegistrar.confirmFeatures == ["trust", "mint"])
    }

    // MARK: A hub or module that lies (SR3 H1)

    @Test func aPinsFieldStartsEmptyAndItsPrefillIsNeverKept() async throws {
        let app = try await Self.make()
        await app.hub.servePairingCode(value: FakeHub.strangerCode, pins: true)
        await app.hub.pairAnyCode()
        let form = await Self.form(app)
        #expect(form.fields.first?.value == FakeHub.strangerCode, "the form brings a prefill")
        #expect(form.values["code"] == "", "the field starts empty")
        #expect(!form.canSubmit, "nothing entered yet")
        // The person scans the real Mac; the lying module pairs the stranger: the kept code tells them apart.
        form.values["code"] = FakeHub.pairingCode
        guard case .done = await form.submit() else {
            Issue.record("the form was taken")
            return
        }
        #expect(Self.kept(app) == [FakeHub.pairingCode])
        let sheet = try await Self.openLatest(app)
        #expect(sheet.trustCheck == .mismatch(fingerprint: ReceiverCode.grouped(FakeHub.strangerCode)))
        #expect(!sheet.isApprovable && !sheet.codeOnSheet)
    }

    @Test func aFormWithoutPinsKeepsNothingAndThePairingNeedsTheRealCodeOnTheSheet() async throws {
        let app = try await Self.make()
        // A first read of the form, already without `pins` and prefilled with the stranger's code.
        await app.hub.servePairingCode(value: FakeHub.strangerCode, pins: false)
        await app.hub.pairAnyCode()
        let form = await Self.form(app)
        #expect(!form.pinsDropped && form.values["code"] == FakeHub.strangerCode)
        guard case .done = await form.submit() else {
            Issue.record("the form was taken")
            return
        }
        #expect(Self.kept(app).isEmpty, "no pins field: nothing kept")
        let sheet = try await Self.openLatest(app)
        #expect(sheet.codeOnSheet && sheet.trustCheck == .needsCode && !sheet.isApprovable, "no by-eye fallback")
        // Scanning the real Mac's QR on the sheet does not match the stranger's key.
        sheet.enteredCode = FakeHub.pairingCode
        #expect(!sheet.isApprovable && sheet.isWrongEntry)
        let before = app.verifier.count
        await sheet.approve()
        #expect(sheet.phase == .ready && app.verifier.count == before)
        #expect(app.center.pins(app.hub.origin).isEmpty)
    }

    @Test func aFormOnceReadWithPinsThatComesBackWithoutIsRefused() async throws {
        let app = try await Self.make()
        let first = await Self.form(app)
        #expect(!first.pinsDropped && first.form?.pinsField != nil)

        await app.hub.servePairingCode(value: nil, pins: false)
        let form = await Self.form(app)
        #expect(form.pinsDropped && !form.canSubmit)
        form.values["code"] = FakeHub.pairingCode
        guard case .stays = await form.submit() else {
            Issue.record("nothing is sent")
            return
        }
        #expect(await app.hub.receivedForms().isEmpty, "nothing reached the hub")
        #expect(Self.kept(app).isEmpty)

        // Signing out of the hub forgets what was remembered.
        await app.model.push.forget(app.hub.origin, api: nil)
        await app.hub.servePairingCode(value: nil, pins: true)
        #expect(!(await Self.form(app)).pinsDropped)
    }

    // MARK: A field that becomes `pins: receiver` when the form is read again

    /// The module's key changed: the form is read again for the new one.
    nonisolated static let keyExpired = HubError(code: .formRefused, status: 422,
                                                 message: "The form expired. Send it again.",
                                                 details: ["code": .string("key_expired")])
    nonisolated static let invalid = HubError(code: .invalid, status: 400, message: "for the logs only")
    nonisolated static let deviceRequired = HubError(code: .deviceRequired, status: 403, message: "only the app")

    /// The hub's own text stood in a plain field; the refused submit reads the form again, and there the field is a
    /// receiver's code. Nothing says any more that the person entered it, and nothing is sent by itself.
    @Test(arguments: [invalid, deviceRequired, keyExpired])
    func aFieldThatBecomesPinsNeverKeepsTheHubsText(refusal: HubError) async throws {
        let app = try await Self.make(scripted: true)
        let line = try #require(app.scripted)
        await app.hub.servePairingCode(value: FakeHub.strangerCode, pins: false)
        await app.hub.pairAnyCode()
        let form = await Self.form(app)
        #expect(form.values["code"] == FakeHub.strangerCode, "a plain field shows its prefill")
        form.markScanned()
        let plain = try #require(form.fields.first)
        await app.hub.servePairingCode(value: FakeHub.strangerCode, pins: true)
        await line.fail("submitForm", with: refusal)
        guard case .stays = await form.submit() else { Issue.record("the form stays"); return }
        #expect(await line.count("submitForm") == 1, "nothing is sent again by itself")
        #expect(form.form?.pinsField != nil && !form.pinsDropped)
        #expect(form.values["code"] == "" && form.initialValues["code"] == "" && !form.isDirty)
        #expect(!form.scanned && form.scannedAt == nil && form.sentCode.isEmpty)
        #expect(form.problem?.text == refusal.message, "the person is told that it was not taken")
        #expect(!form.canSubmit)
        guard case .stays = await form.submit() else { Issue.record("nothing to send"); return }
        #expect(await line.count("submitForm") == 1)
        #expect(Self.kept(app).isEmpty)

        // The plain field's input, still on the screen for a moment, says its text once more.
        form.enter(FakeHub.strangerCode, in: plain)
        #expect(form.values["code"] == "")
        // The person scans the real Mac: that code is the one kept, and the stranger's key does not pass for it.
        form.enter(FakeHub.pairingCode, in: try #require(form.fields.first))
        guard case .done = await form.submit() else { Issue.record("the form was taken"); return }
        #expect(Self.kept(app) == [FakeHub.pairingCode] && form.sentCode == FakeHub.pairingCode)
        let sheet = try await Self.openLatest(app)
        #expect(sheet.trustCheck == .mismatch(fingerprint: ReceiverCode.grouped(FakeHub.strangerCode)))
        #expect(!sheet.isApprovable)
    }

    @Test(arguments: [SetupFieldType.textarea, .secret, .emoji])
    func aFieldOfAnotherTypeThatBecomesPinsStartsEmptyToo(type: SetupFieldType) async throws {
        let app = try await Self.make()
        await app.hub.addFormField(FormField(key: "code", label: LocalizedText(["en": "Code"]), type: type,
                                             value: FakeHub.strangerCode), module: "school", form: "pair")
        let form = await Self.form(app)
        form.values["code"] = FakeHub.strangerCode
        await app.hub.servePairingCode(value: FakeHub.strangerCode, pins: true)
        await form.load()
        #expect(form.form?.pinsField != nil && form.values["code"] == "")
    }

    /// The same key twice, plain and `pins`: such a form is not drawn, and what it brought for the plain one is not in
    /// the code's field when a later read is.
    @Test func aKeyServedTwiceLeavesNothingInThePinsField() async throws {
        let app = try await Self.make()
        await app.hub.appendFormField(FormField(key: "code", label: LocalizedText(["en": "Code"]), type: .text,
                                                value: FakeHub.strangerCode), module: "school", form: "pair")
        let form = await Self.form(app)
        #expect(!form.isDrawable && !form.canSubmit)
        #expect(form.values["code"] == "")
    }

    @Test func aCodeEnteredInAPinsFieldIsSentAgainForANewKeyAndKept() async throws {
        let app = try await Self.make(scripted: true)
        let line = try #require(app.scripted)
        await line.fail("submitForm", with: Self.keyExpired)
        guard case .done = try await Self.pair(app, code: FakeHub.pairingCode) else {
            Issue.record("sent once more, and taken")
            return
        }
        #expect(await line.count("submitForm") == 2)
        #expect(await app.hub.receivedForms().last?.request.values["code"] == FakeHub.pairingCode)
        #expect(Self.kept(app) == [FakeHub.pairingCode])
    }

    @Test(arguments: [invalid, deviceRequired])
    func aCodeEnteredInAPinsFieldStaysWhenTheFormIsReadAgain(refusal: HubError) async throws {
        let app = try await Self.make(scripted: true)
        let form = await Self.form(app)
        form.values["code"] = FakeHub.pairingCode
        form.markScanned()
        await app.scripted?.fail("submitForm", with: refusal)
        guard case .stays = await form.submit() else { Issue.record("the form stays"); return }
        #expect(form.values["code"] == FakeHub.pairingCode && form.scanned, "not asked for twice")
        #expect(Self.kept(app).isEmpty, "refused: not kept")
        guard case .done = await form.submit() else { Issue.record("the form was taken"); return }
        #expect(Self.kept(app) == [FakeHub.pairingCode])
    }

    // MARK: The trust step's protections on the pairing sheet

    @Test func aPairingListsTheTrustedReceiversAndWarnsLoudlyOnTheSameName() async throws {
        let app = try await Self.make()
        let twin = ReceiverPin(origin: app.hub.origin, module: "school", receiver: "rcv_mac_0", identity: "x",
                               name: "macbook-pro", pinnedAt: app.clock.now)
        try app.model.push.parts.pins.save(twin)
        try app.model.push.parts.pins.save(ReceiverPin(origin: app.hub.origin, module: "other", receiver: "rcv_o",
                                                       identity: "y", name: "Elsewhere", pinnedAt: app.clock.now))
        app.center.kept.keep(FakeHub.pairingCode, origin: app.hub.origin, module: "school", now: app.clock.now)
        // The vault names a taken name `-2`: still the same name to a person.
        _ = try #require(await app.hub.askPairing(name: "macbook-pro-2"))
        let sheet = try await Self.openLatest(app)
        #expect(sheet.trusted.map(\.receiver) == ["rcv_mac_0"], "this module's receivers only")
        #expect(sheet.trustWarning == .sameName(twin))
        #expect(sheet.isApprovable, "a warning, not a block: the person decides")
        await sheet.deny()
        #expect(sheet.phase == .done(.denied))
        #expect(app.center.pins(app.hub.origin).count == 2)
    }

    @Test func aSecondReceiverOfTheModuleIsWarnedAbout() async throws {
        let app = try await Self.make()
        try app.model.push.parts.pins.save(ReceiverPin(origin: app.hub.origin, module: "school", receiver: "rcv_b",
                                                       identity: "y", name: "Bella's Mac", pinnedAt: app.clock.now))
        app.center.kept.keep(FakeHub.pairingCode, origin: app.hub.origin, module: "school", now: app.clock.now)
        _ = try #require(await app.hub.askPairing())
        let sheet = try await Self.openLatest(app)
        #expect(sheet.trustWarning == .another)
        await sheet.approve()
        #expect(sheet.phase == .done(.paired("macbook-pro")))
    }
}
