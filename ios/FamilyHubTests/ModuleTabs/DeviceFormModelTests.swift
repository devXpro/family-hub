import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// A module's form with a field sealed to the device (docs/CONTRACT.md, "Sealed to the device") in the app, on FakeHub's
/// school diary with "Save a login": drawn only when this iPhone's confirmation keys are among the ones the hub lists
/// with the form (otherwise "Turn on Confirmations on this iPhone first", or a hub that cannot take it), sent with a
/// bundle sealed to this iPhone's own key and without the password in `values`, and the saved login then opened by
/// this iPhone in a confirmation for the receiver.
@MainActor
@Suite("Module forms sealed to the device")
struct DeviceFormModelTests {
    @MainActor
    struct Setup {
        let app: ConfirmSheetModelTests.ConfirmApp
        let tab: ModuleTabModel
        let scripted: ScriptedHub
        var hub: FakeHub { app.hub }
        var active: ActiveHub { app.active }
        var record: DeviceKeyRecord? { app.center.record(for: active) }
    }

    /// Alice's app with pushes registered, on a hub that says `confirm` and whose diary offers "Save a login"; this
    /// iPhone's confirmation keys turned on unless `keys` is false. Every hub call goes through a `ScriptedHub`.
    static func make(keys: Bool = true, confirm: Bool = true) async throws -> Setup {
        let clock = PushClock(Date(timeIntervalSince1970: 1_800_000_000))
        let hub = FakeHub(conditions: .init(confirm: confirm), stepUpFresh: true, origin: TestOrigins.main,
                          now: { clock.now })
        await hub.offerSavedLogins()
        let scripted = ScriptedHub(hub)
        let verifier = ConfirmSheetModelTests.SwitchVerifier()
        var env = AppEnvironment.fake(hubs: [hub], suite: "familyhub.tests.\(UUID().uuidString)",
                                      presenter: RecordingPresenter(), pushSystem: FakePushSystem())
        env.connector = TestConnector(fakes: [hub.origin: hub], scripted: [hub.origin: scripted])
        env.push.defaults.set(PushCenter.Decision.allowed.rawValue, forKey: PushCenter.decisionKey)
        env.push.keyring = DeviceKeyring(store: InMemoryDeviceKeyStore(),
                                         provider: SoftwareDeviceKeyProvider(verifier: verifier))
        env.push.now = { clock.now }
        let model = AppModel(env: env)
        model.push.confirms.retry = CallRetry(now: { clock.now }, sleep: { _ in })
        model.push.confirms.showSleep = { _ in }
        await model.seedFake(hub, at: Date())
        model.restartFromSavedHubs()
        await model.start()
        await model.push.registrar.idle()
        let active = try #require(model.active)
        if keys {
            let target = try #require(model.push.target(active))
            try await model.push.confirms.enable(active, registrar: model.push.registrar, target: target)
        }
        let tab = ModuleTabModel(moduleID: "school", label: "Diary", hub: active, app: model, language: "en")
        await tab.load()
        let app = ConfirmSheetModelTests.ConfirmApp(model: model, hub: hub, clock: clock, verifier: verifier)
        return Setup(app: app, tab: tab, scripted: scripted)
    }

    /// Opens "Save a login" and reads the form.
    private func open(_ s: Setup) async throws -> ModuleFormModel {
        let action = try #require(s.tab.screen?.actions.first { $0.id == "save_login" })
        s.tab.chooseDocument(action)
        let form = try #require(s.tab.openForm)
        await form.load()
        try #require(form.form != nil)
        return form
    }

    private func fill(_ form: ModuleFormModel) {
        form.values["site"] = "https://login.example.com"
        form.values["login"] = "alice@example.com"
        form.values["password"] = "correct horse battery staple"
    }

    // MARK: Keys present

    @Test func withThisIPhonesKeysTheFormIsDrawnAndSentAsABundle() async throws {
        let s = try await Self.make()
        let record = try #require(s.record)
        let form = try await open(s)
        #expect(form.form?.device?.agree == [record.agreeKID])
        #expect(form.deviceGate == .ready && form.isDrawable)
        #expect(form.fields.map(\.sealsToDevice) == [false, false, true, false])
        #expect(form.fields.map(\.autocomplete) == ["url", "username", "current-password", nil], "AutoFill as for A1b")
        #expect(!form.canSubmit, "the required fields are empty")
        fill(form)
        #expect(form.canSubmit)

        await s.tab.finish(await form.submit())
        #expect(s.tab.openForm == nil, "the module took it: the sheet closes")
        #expect(s.app.model.toast?.text == "Login saved")
        #expect(form.values["password"] == "", "the plaintext left the field")
        let posted = try #require(await s.hub.receivedForms().last)
        #expect(posted.request.values == ["site": "https://login.example.com", "login": "alice@example.com",
                                          "alias": ""],
                "the password never in values")
        let bundle = try #require(posted.request.bundle)
        #expect(bundle.hasPrefix(DeviceBundle.prefix) && DeviceBundle.kid(of: bundle) == record.agreeKID)
        #expect(!bundle.contains("correct"), "sealed")
        #expect(s.app.verifier.count == 1, "sealing to this iPhone's own key needs no Face ID")

        // The saved login's "Log in": the module names the bundle in a confirmation, this iPhone opens it after Face
        // ID, checks `expect` and hands the values to the receiver.
        let row = try #require(s.tab.screen?.row(section: "logins", row: "k1"))
        #expect(row.title == "login.example.com" && row.subtitle == "alice@example.com")
        s.tab.choose(try #require(row.actions.first { $0.id == "log_in" }), on: row)
        // The answer names the confirmation: its sheet opens over the tab, with no toast.
        #expect(await eventually { s.app.center.sheet != nil })
        #expect(s.app.model.toast?.text != "Approve it on your iPhone")
        s.app.center.close()
        await s.app.center.refreshPending(s.active)
        let pending = try #require(s.app.center.pending.first)
        #expect(pending.title == "Log in to login.example.com?")
        await s.app.center.open(pending, on: s.active, device: s.app.center.entry(for: s.active)?.deviceID)
        let sheet = try #require(s.app.center.sheet)
        #expect(sheet.phase == .ready && sheet.canApprove)
        await sheet.approve()
        await sheet.trust()
        #expect(sheet.phase == .done(.sent("Mac (Paseo)")))
        let result = await s.hub.confirmResult(id: pending.id)
        #expect(result?.state == "approved" && result?.signed == true)
        #expect(result?.envelope?.values == ["password": "correct horse battery staple"])
        #expect(result?.envelope?.bound == ["site": "https://login.example.com", "login": "alice@example.com"])
    }

    @Test func theAddressBoundInTheBundleIsTheOneTheModuleStores() async throws {
        let s = try await Self.make()
        let form = try await open(s)
        form.values["site"] = "login.example.com"
        form.values["login"] = "alice@example.com"
        form.values["password"] = "correct horse battery staple"
        await s.tab.finish(await form.submit())
        let posted = try #require(await s.hub.receivedForms().last)
        #expect(posted.request.values["site"] == "https://login.example.com")
        let row = try #require(s.tab.screen?.row(section: "logins", row: "k1"))
        s.tab.choose(try #require(row.actions.first { $0.id == "log_in" }), on: row)
        // The answer names the confirmation: its sheet opens over the tab, with no toast.
        #expect(await eventually { s.app.center.sheet != nil })
        #expect(s.app.model.toast?.text != "Approve it on your iPhone")
        s.app.center.close()
        await s.app.center.refreshPending(s.active)
        let pending = try #require(s.app.center.pending.first)
        await s.app.center.open(pending, on: s.active, device: s.app.center.entry(for: s.active)?.deviceID)
        let sheet = try #require(s.app.center.sheet)
        await sheet.approve()
        await sheet.trust()
        let result = await s.hub.confirmResult(id: pending.id)
        #expect(result?.envelope?.bound["site"] == "https://login.example.com", "bound with its scheme")
    }

    @Test func aBundleTooLargeIsMarkedAtTheFieldAndNothingIsSent() async throws {
        let s = try await Self.make()
        let form = try await open(s)
        fill(form)
        form.values["password"] = String(repeating: "x", count: 2100)
        guard case .stays = await form.submit() else { Issue.record("stays"); return }
        #expect(form.tooLong == ["password"])
        #expect(await s.scripted.count("submitForm") == 0)
    }

    // MARK: Keys absent or not the hub's

    @Test func withoutKeysTheFormAsksForConfirmationsFirstAndSendsNothing() async throws {
        let s = try await Self.make(keys: false)
        let form = try await open(s)
        #expect(form.form?.device == FormDevice(agree: []))
        #expect(form.deviceGate == .needsKeys)
        fill(form)
        #expect(!form.canSubmit)
        guard case .stays = await form.submit() else { Issue.record("stays"); return }
        #expect(await s.scripted.count("submitForm") == 0)

        // Turned on in Notifications and calls; back in the form, it reads again and is drawn.
        let target = try #require(s.app.model.push.target(s.active))
        try await s.app.center.enable(s.active, registrar: s.app.model.push.registrar, target: target)
        await form.load()
        #expect(form.deviceGate == .ready)
        #expect(form.values["site"] == "https://login.example.com", "what was typed stays")
        #expect(form.canSubmit)
    }

    @Test func keysTheHubDoesNotListAreNotUsed() async throws {
        let s = try await Self.make()
        // New keys made on this iPhone but never registered: the hub still lists the old key id.
        let entry = try #require(s.app.center.entry(for: s.active))
        let old = try #require(s.record)
        let fresh = try await s.app.model.push.parts.keyring.enable(entry, hub: s.active.origin.string, reason: "test")
        #expect(fresh.agreeKID != old.agreeKID)
        let form = try await open(s)
        #expect(form.form?.device?.agree == [old.agreeKID])
        #expect(form.deviceGate == .needsKeys)
        fill(form)
        #expect(!form.canSubmit)
        guard case .stays = await form.submit() else { Issue.record("stays"); return }
        #expect(await s.scripted.count("submitForm") == 0)
    }

    @Test func aHubWithoutConfirmationsCannotTakeTheForm() async throws {
        let s = try await Self.make(keys: false, confirm: false)
        let form = try await open(s)
        #expect(s.active.document?.confirm == false)
        #expect(form.deviceGate == .hubCannot)
        fill(form)
        #expect(!form.canSubmit)
    }

    @Test func theGateFollowsTheHubAndTheKeys() async throws {
        let s = try await Self.make()
        let record = try #require(s.record)
        let fields = [FormField(key: "site", label: LocalizedText(["en": "Site"]), type: .text),
                      FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .sealed,
                                seal: "device")]
        func form(_ agree: [String]?) -> ModuleForm {
            ModuleForm(id: "add", title: LocalizedText(["en": "Add"]), fields: fields,
                       device: agree.map(FormDevice.init(agree:)))
        }
        #expect(ModuleFormModel.gate(form([record.agreeKID, "other"]), confirm: true, record: record) == .ready)
        #expect(ModuleFormModel.gate(form(["other"]), confirm: true, record: record) == .needsKeys, "kid mismatch")
        #expect(ModuleFormModel.gate(form([]), confirm: true, record: record) == .needsKeys)
        #expect(ModuleFormModel.gate(form([record.agreeKID]), confirm: true, record: nil) == .needsKeys)
        #expect(ModuleFormModel.gate(form(nil), confirm: true, record: record) == .hubCannot, "a hub before FB1")
        #expect(ModuleFormModel.gate(form([record.agreeKID]), confirm: false, record: record) == .hubCannot)
        let plain = ModuleForm(id: "n", title: LocalizedText(["en": "N"]), fields: Array(fields.prefix(1)))
        #expect(ModuleFormModel.gate(plain, confirm: false, record: nil) == nil, "no field sealed to the device")
    }

    // MARK: The hub's refusals

    @Test func aHubThatDroppedThisIPhoneRefusesWithItsSentenceAndTheFormAsksAgain() async throws {
        let s = try await Self.make()
        let form = try await open(s)
        fill(form)
        let entry = try #require(s.app.center.entry(for: s.active))
        try await s.hub.deleteDevice(id: entry.deviceID)
        guard case .stays = await form.submit() else { Issue.record("stays"); return }
        #expect(form.problem == ModuleFormModel.Problem(text: "the bundle must be sealed to the key of one of your iPhones"))
        #expect(form.deviceGate == .needsKeys, "read again: the hub lists no key of this iPhone now")
        #expect(form.values["password"] == "", "typed again after the refusal")
        #expect(s.tab.openForm != nil, "the sheet stays")
    }

    @Test func deviceRequiredShowsTheHubsSentenceAndTheSheetStays() async throws {
        let s = try await Self.make()
        let form = try await open(s)
        fill(form)
        await s.scripted.fail("submitForm", with: HubError(code: .deviceRequired, status: 403,
                                                          message: "only the Family Hub app on an iPhone fills this form in"))
        let outcome = await form.submit()
        guard case .stays = outcome else { Issue.record("stays"); return }
        await s.tab.finish(outcome)
        #expect(form.problem?.text == "only the Family Hub app on an iPhone fills this form in")
        #expect(form.problem?.field == nil)
        #expect(s.tab.openForm != nil)
        #expect(await s.hub.receivedForms().isEmpty)
    }

    @Test func keyExpiredOnAFormWithBothSealsReadsAgainAndSealsBothOnceMore() async throws {
        let s = try await Self.make()
        await s.hub.addFormField(FormField(key: "pin", label: LocalizedText(["en": "PIN"]), type: .sealed),
                                 module: "school", form: "add")
        let form = try await open(s)
        #expect(form.form?.key != nil, "a module key for the field sealed to it")
        fill(form)
        form.values["pin"] = "1234"
        await s.scripted.fail("submitForm", with: HubError(code: .formRefused, status: 422, message: "Expired.",
                                                          details: ["code": .string("key_expired"),
                                                                    "field": .string("pin")]))
        await s.tab.finish(await form.submit())
        #expect(s.tab.openForm == nil, "sent once more with the new key, and taken")
        let posted = try #require(await s.hub.receivedForms().last)
        #expect(posted.request.values["password"] == nil)
        #expect(posted.request.values["pin"]?.hasPrefix("sealed.v1.") == true)
        #expect(posted.request.bundle.flatMap(DeviceBundle.kid(of:)) == s.record?.agreeKID)
    }

    // MARK: A form that changed (SR1 M2)

    @Test(arguments: [(SetupFieldType.secret, String?.none), (.sealed, "module"), (.text, nil)])
    func aFieldOnceSealedToTheDeviceThatComesBackWeakenedIsRefused(type: SetupFieldType, seal: String?) async throws {
        let s = try await Self.make()
        let first = try await open(s)
        #expect(first.weakened == nil && first.deviceGate == .ready)

        // The hub (or a module release) serves the same form with the password no longer sealed to this iPhone.
        await s.hub.addFormField(FormField(key: "password", label: LocalizedText(["en": "Password"]), type: type,
                                           required: true, autocomplete: "current-password", seal: seal),
                                 module: "school", form: "add")
        let form = try await open(s)
        #expect(form.weakened == ["password"])
        fill(form)
        #expect(!form.canSubmit)
        guard case .stays = await form.submit() else { Issue.record("stays"); return }
        #expect(await s.scripted.count("submitForm") == 0, "nothing was sent")
        #expect(form.values["password"] == "correct horse battery staple", "the typed value went nowhere")
    }

    @Test func theFormIsRememberedPerHubAndForgottenWithIt() async throws {
        let s = try await Self.make()
        _ = try await open(s)
        let seals = s.app.model.push.parts.formSeals
        #expect(try seals.fields(origin: s.active.origin, module: "school", form: "add") == ["password"])
        await s.app.model.push.forget(s.active.origin, api: nil)
        #expect(try seals.fields(origin: s.active.origin, module: "school", form: "add").isEmpty)
    }

    @Test func aFormNeverSeenSealedIsNotRefused() async throws {
        let s = try await Self.make()
        await s.hub.addFormField(FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .secret,
                                           required: true), module: "school", form: "add")
        let form = try await open(s)
        #expect(form.weakened == nil && form.deviceGate == nil)
    }

    // MARK: New keys and the device's passkey (FX-H, L2)

    @Test func newKeysTheHubTakesOnlyAfterAStepUpAreRegisteredAfterOne() async throws {
        let s = try await Self.make()
        let old = try #require(s.record)
        await s.scripted.fail("registerDevice", with: HubError(code: .stepUpRequired, status: 403,
                                                                message: "confirm with your passkey"))
        let target = try #require(s.app.model.push.target(s.active))
        try await s.app.center.enable(s.active, registrar: s.app.model.push.registrar, target: target)
        let fresh = try #require(s.record)
        #expect(fresh.signKID != old.signKID)
        #expect(await s.scripted.count("stepUpBegin") == 1, "one step-up")
        #expect(s.app.model.push.registrar.refusals.isEmpty)
        let mine = try #require(try await s.hub.devices().first { $0.id == fresh.deviceID })
        #expect(mine.keys?.sign == fresh.signFingerprint, "the hub took the new keys")
    }
}
