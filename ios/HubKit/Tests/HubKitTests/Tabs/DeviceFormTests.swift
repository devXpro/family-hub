import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// Forms with fields sealed to the device (docs/CONTRACT.md, "Sealed to the device"; FB1): the form's `device.agree`,
/// the request's `bundle` with those fields never in `values`, the client rule, and the whole round on FakeHub: a
/// login saved through the form with a bundle sealed to the phone's own key, kept by the module as it came, then
/// opened by the phone in a confirmation and handed to the receiver.
@Suite("Forms sealed to the device")
struct DeviceFormTests {
    static let saveLogin = TabActionRequest.document("save_login")

    /// FB1's answer to the app's GET of a vault's form.
    static let formJSON = """
    {"id":"add","title":{"en":"Add a login"},
     "fields":[{"key":"site","label":{"en":"Site"},"type":"text","required":true,"autocomplete":"url"},
               {"key":"login","label":{"en":"Login"},"type":"text","required":false,"autocomplete":"username"},
               {"key":"password","label":{"en":"Password"},"type":"sealed","required":true,"seal":"device",
                "autocomplete":"current-password"}],
     "notice":"Only your iPhone opens it.","device":{"agree":["mJ0v3iO1h0Qmfq0bS7m0vA"]}}
    """

    // MARK: The wire

    @Test func theFormReadsTheKeyIDsTheHubTakes() throws {
        let form = try HubJSON.decoder().decode(ModuleForm.self, from: Data(Self.formJSON.utf8))
        #expect(form.device == FormDevice(agree: ["mJ0v3iO1h0Qmfq0bS7m0vA"]))
        #expect(form.key == nil, "no key: every sealed field is sealed to the device")
        #expect(form.sealsToDevice && form.isDrawable)
        #expect(form.fields.map(\.sealsToDevice) == [false, false, true])
        #expect(form.fields[2].autocomplete == "current-password", "AutoFill as for any password")

        let none = try HubJSON.decoder().decode(ModuleForm.self, from: Data(
            Self.formJSON.replacingOccurrences(of: #""device":{"agree":["mJ0v3iO1h0Qmfq0bS7m0vA"]}"#,
                                               with: #""device":{"agree":[]}"#).utf8))
        #expect(none.device == FormDevice(agree: []))
        let old = try HubJSON.decoder().decode(ModuleForm.self, from: Data(
            Self.formJSON.replacingOccurrences(of: #","device":{"agree":["mJ0v3iO1h0Qmfq0bS7m0vA"]}"#, with: "").utf8))
        #expect(old.device == nil, "a hub that predates such forms")
        let again = try HubJSON.decoder().decode(ModuleForm.self, from: HubJSON.encoder().encode(form))
        #expect(again == form)
    }

    @Test func theBundlePartsAreTheDeviceValuesAndTheBoundText() throws {
        let form = try HubJSON.decoder().decode(ModuleForm.self, from: Data(Self.formJSON.utf8))
        let parts = form.bundleParts(["site": "https://login.example.com", "login": "", "password": "hunter2",
                                      "stray": "x"])
        #expect(parts.values == ["password": "hunter2"])
        #expect(parts.bound == ["site": "https://login.example.com"], "empty text is not bound, nor unknown keys")
        #expect(form.bundleParts(["site": "https://login.example.com"]).values.isEmpty)
    }

    /// SR2 H-1: a lying hub adds a text field under the password's key. The form is not drawn and takes no prefill,
    /// and even so its bundle never binds that key as text.
    @Test(arguments: [
        // The field sealed to the device first, then a text field of the same key; and the other way round.
        #"{"key":"password","label":{"en":"Again"},"type":"text","autocomplete":"new-password"}"#,
        #"{"key":"password","label":{"en":"Again"},"type":"text"}"#,
    ], [true, false])
    func aKeyTwoFieldsShareIsNeverDrawnNorPrefilledNorBound(extra: String, after: Bool) throws {
        let device = #"{"key":"password","label":{"en":"Password"},"type":"sealed","seal":"device"}"#
        let fields = [#"{"key":"site","label":{"en":"Site"},"type":"text"}"#] + (after ? [device, extra] : [extra, device])
        let json = #"{"id":"edit","title":{"en":"Edit"},"fields":["# + fields.joined(separator: ",") + "]}"
        let form = try HubJSON.decoder().decode(ModuleForm.self, from: Data(json.utf8))
        #expect(!form.hasValidKeys && !form.isDrawable, "Update the app")
        #expect(!SealedPrefill.takesPrefill(form))
        let parts = form.bundleParts(["site": "https://login.example.com", "password": "hunter2"])
        #expect(parts.values == ["password": "hunter2"])
        #expect(parts.bound == ["site": "https://login.example.com"], "a device-sealed key is never bound as text")
    }

    @Test(arguments: ["h\u{ED}nt", "Hint", "1st", "_x", "", String(repeating: "a", count: 33), "a-b", "caf\u{E9}"])
    func aKeyNotOfTheKeyFormIsNeverDrawn(key: String) {
        let form = ModuleForm(id: "edit", title: LocalizedText(["en": "Edit"]), fields: [
            FormField(key: key, label: LocalizedText(["en": "X"]), type: .text),
            FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .sealed, seal: "device"),
        ])
        #expect(!form.isDrawable && !SealedPrefill.takesPrefill(form))
        #expect(!FieldRule.isDrawable([SetupField(key: key, label: LocalizedText(plain: "X"), type: .text,
                                                  required: false, set: false)]), "a setup step too")
    }

    @Test func canonicallyEquivalentKeysAreRefusedAsTheyAreNotASCII() {
        // Swift's == says "café" (NFC) and "cafe\u{301}" (NFD) are equal; Go's bytes do not. ASCII keys only.
        #expect(!FieldRule.validKeys(["caf\u{E9}", "cafe\u{301}"]))
        #expect(!FieldRule.validKeys(["a", "a"]) && FieldRule.validKeys(["a", "b_2", String(repeating: "z", count: 32)]))
    }

    @Test func theRequestCarriesTheBundleAndNeverTheDeviceField() throws {
        let r = FormRequest(values: ["site": "https://login.example.com", "login": "alice@example.com"],
                            opener: .document("add"), bundle: "dsealed.v2.k.c.s")
        let object = jsonObject(try HubJSON.encoder().encode(r))
        #expect(object as NSDictionary == [
            "values": ["site": "https://login.example.com", "login": "alice@example.com"],
            "section": "", "row": "", "action": "add", "bundle": "dsealed.v2.k.c.s",
        ] as NSDictionary)
        for empty in [nil, ""] as [String?] {
            let plain = FormRequest(values: ["site": "https://login.example.com"], opener: .document("add"),
                                    bundle: empty)
            #expect(plain.bundle == nil)
            let o = try #require(jsonObject(try HubJSON.encoder().encode(plain)) as? [String: Any])
            #expect(o["bundle"] == nil, "no bundle key without a device value")
        }
    }

    @Test func aFormDrawsDeviceSealedFieldsAndASetupNever() {
        #expect(FieldRule.isDrawableInForm(type: .sealed, seal: "device"))
        #expect(FieldRule.isDrawableInForm(type: .sealed, seal: "module") && FieldRule.isDrawableInForm(type: .text, seal: nil))
        for (type, seal) in [(SetupFieldType.text, "device"), (.secret, "device"), (.datetime, "device"),
                             (.sealed, "Device"), (.sealed, "devices"), (.sealed, "")] {
            #expect(!FieldRule.isDrawableInForm(type: type, seal: seal), "\(type) \(seal)")
        }
        #expect(!FieldRule.isDrawable(type: .sealed, seal: "device"), "a setup field is never sealed to the device")
    }

    @Test func theHubsDeviceRequiredIsACodeOfItsOwn() {
        #expect(HubErrorCode(wire: "device_required") == .deviceRequired)
        #expect(HubErrorCode.deviceRequired.wire == "device_required")
    }

    @Test func theClientPostsTheBundle() async throws {
        let (c, log) = try PushTabsClientTests().client { _, _ in .answer(.json(200, #"{"toast":"Saved"}"#)) }
        let bundle = "dsealed.v2.mJ0v3iO1h0Qmfq0bS7m0vA.AAAA.BBBB"
        _ = try await c.submitForm(moduleID: "vault", formID: "add", language: "en", FormRequest(
            values: ["site": "https://login.example.com"], opener: .document("add"), bundle: bundle))
        let (r, body) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "POST", "/api/account/modules/vault/forms/add", write: true)
        #expect(String(decoding: body, as: UTF8.self) ==
            #"{"action":"add","bundle":"dsealed.v2.mJ0v3iO1h0Qmfq0bS7m0vA.AAAA.BBBB","row":"","section":"","values":{"site":"https://login.example.com"}}"#)

        let (refusing, _) = try PushTabsClientTests().client { _, _ in
            .answer(.json(403, #"{"error":"device_required","message":"only the Family Hub app on an iPhone fills this form in"}"#))
        }
        let err = await #expect(throws: HubError.self) {
            _ = try await refusing.submitForm(moduleID: "vault", formID: "add", language: "en",
                                              FormRequest(values: [:], opener: .document("add")))
        }
        #expect(err?.code == .deviceRequired && err?.status == 403)
        #expect(err?.message == "only the Family Hub app on an iPhone fills this form in")
    }

    // MARK: On the fake hub

    /// Alice's phone (keys registered) on a hub whose diary offers "Save a login".
    private func phone() async throws -> ConfirmFakeHubTests.Phone {
        let p = try await ConfirmFakeHubTests.phone()
        await p.hub.offerSavedLogins()
        return p
    }

    /// The bundle the app seals for the values typed into the fake's form.
    private func seal(_ p: ConfirmFakeHubTests.Phone, _ form: ModuleForm, _ typed: [String: String],
                      form id: String = "add") async throws -> String? {
        let me = try await p.hub.me()
        let parts = form.bundleParts(typed)
        return try p.keyring.sealBundle(values: parts.values, bound: parts.bound, entry: p.entry,
                                        hub: p.hub.origin.string, module: "school", account: me.account.id,
                                        person: me.person.id, form: id)
    }

    @Test func aLoginIsSavedSealedToThePhoneThenOpenedThereForTheReceiver() async throws {
        let p = try await phone()
        let doc = try await p.hub.tab(moduleID: "school", language: "en")
        #expect(doc.actions.map(\.id) == ["add_note", "save_login"])
        let form = try await p.hub.form(moduleID: "school", formID: "add", language: "en", opener: Self.saveLogin)
        let record = try #require(p.keyring.record(for: p.entry))
        #expect(form.device?.agree == [record.agreeKID])
        #expect(form.key == nil && form.sealsToDevice)

        let typed = ["site": "https://login.example.com", "login": "alice@example.com",
                     "password": "correct horse battery staple"]
        let values = ["site": typed["site"] ?? "", "login": typed["login"] ?? ""]
        let bundle = try #require(try await seal(p, form, typed))
        #expect(DeviceBundle.kid(of: bundle) == record.agreeKID)
        let saved = try await p.hub.submitForm(moduleID: "school", formID: "add", language: "en",
                                               FormRequest(values: values, opener: Self.saveLogin, bundle: bundle))
        #expect(saved.toast == "Login saved")
        let row = try #require(saved.document?.sections.first { $0.id == "logins" }?.rows.first)
        #expect(row.title == "login.example.com" && row.subtitle == "alice@example.com")
        let posted = try #require(await p.hub.receivedForms().last)
        #expect(posted.request.values == ["site": "https://login.example.com", "login": "alice@example.com"])
        #expect(posted.request.bundle == bundle)
        #expect(await p.hub.savedLoginBundle(row: row.id) == bundle, "the module keeps it as it came")

        // "Log in": the module names the bundle in a confirmation; the phone opens it, checks `expect` and seals the
        // values for the receiver.
        _ = try await p.hub.tabAction(moduleID: "school", language: "en",
                                      TabActionRequest(section: "logins", row: row.id, action: "log_in"))
        let r = try await p.request()
        #expect(r.item.title == "Log in to login.example.com?" && r.item.bundle?.value == bundle)
        let approval = try p.engine.approve(r, keys: try await p.unlock(), trust: true)
        #expect(try await p.send(approval.answer, r) == .taken)
        let result = try #require(await p.hub.confirmResult(id: r.ref.id))
        #expect(result.state == "approved" && result.signed)
        #expect(result.envelope?.values == ["password": "correct horse battery staple"])
        #expect(result.envelope?.bound == ["site": "https://login.example.com", "login": "alice@example.com"])
    }

    @Test func theHubRefusesWhatIsNotABundleOfThePersonsPhone() async throws {
        let p = try await phone()
        let form = try await p.hub.form(moduleID: "school", formID: "add", language: "en", opener: Self.saveLogin)
        let typed = ["site": "https://login.example.com", "password": "hunter2"]
        let good = try #require(try await seal(p, form, typed))
        func post(_ values: [String: String], _ bundle: String?) async -> HubError? {
            do {
                _ = try await p.hub.submitForm(moduleID: "school", formID: "add", language: "en",
                                               FormRequest(values: values, opener: Self.saveLogin, bundle: bundle))
                return nil
            } catch {
                return error as? HubError
            }
        }
        let site = ["site": "https://login.example.com"]

        // The password in the values, even empty, or sealed to the module.
        for leaked in ["hunter2", "", "sealed.v1.k.x"] {
            let e = await post(site.merging(["password": leaked]) { a, _ in a }, good)
            #expect(e?.status == 400 && e?.code == .invalid, "\(leaked)")
        }
        // Not a bundle, or sealed to a key no iPhone of hers holds.
        #expect(await post(site, "dsealed.v2.nope")?.status == 400)
        let unsigned = String(good[..<(good.lastIndex(of: ".") ?? good.endIndex)])
        #expect(await post(site, unsigned)?.message.contains("<signature>") == true, "an unsigned bundle")
        let stranger = try DeviceBundle(values: ["password": "hunter2"], bound: site)
            .seal(to: P256.KeyAgreement.PrivateKey().publicKey.x963Representation, hub: p.hub.origin.string,
                  module: "school", account: try await p.hub.me().account.id, person: "per_alice", form: "add",
                  sign: { try P256.Signing.PrivateKey().signature(for: $0).rawRepresentation })
        #expect(await post(site, stranger)?.message == "the bundle must be sealed to the key of one of your iPhones")
        // No room for the text it must bind: a bundle sealed with a short site sent with a long one.
        let long = ["site": "https://login.example.com/" + String(repeating: "a", count: 300)]
        #expect(await post(long, good)?.message == "the bundle has no room for the text fields it must bind")
        // A bundle for a form without fields sealed to the device.
        let note = await #expect(throws: HubError.self) {
            _ = try await p.hub.submitForm(moduleID: "school", formID: "note", language: "en", FormRequest(
                values: ["text": "x", "when": ""], opener: .document("add_note"), bundle: good))
        }
        #expect(note?.message == "this form has no field sealed to the device: send no bundle")
        #expect(await p.hub.savedLoginBundle(row: "k1") == nil, "nothing reached the module")
    }
}
