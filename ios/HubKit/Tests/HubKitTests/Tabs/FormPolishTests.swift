import Foundation
@testable import HubKit
import Testing

/// The forms' additions of the UX polish (SPEC §1.4, §1.5, §1.6, §2.4): a field's `help` line (forms and setup), a
/// people option's family `color`, an answer's `confirm`, the scan layout's rule, and FakeHub's answers that name the
/// confirmation they asked for. Every one is optional: what an older hub sends decodes as before.
@Suite("Forms: help, colour, confirm, scan layout")
struct FormPolishTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try HubJSON.decoder().decode(type, from: Data(json.utf8))
    }

    // MARK: help

    @Test func aFormFieldReadsItsHelpPerLanguage() throws {
        let field = try decode(FormField.self, """
        {"key":"alias","label":{"en":"Short name"},"type":"text",
         "help":{"en":"What assistants call this login.","ru":"Так ассистенты называют этот логин."}}
        """)
        #expect(field.help?.text("ru") == "Так ассистенты называют этот логин.")
        #expect(field.help?.text("de") == "What assistants call this login.", "English when the language has none")
        let again = try HubJSON.decoder().decode(FormField.self, from: HubJSON.encoder().encode(field))
        #expect(again == field)
    }

    @Test func aFieldWithoutHelpOrWithABrokenOneHasNone() throws {
        let plain = try decode(FormField.self, #"{"key":"site","label":{"en":"Site"},"type":"text"}"#)
        #expect(plain.help == nil, "an older hub")
        let broken = try decode(FormField.self, #"{"key":"site","label":{"en":"Site"},"type":"text","help":42}"#)
        #expect(broken.help == nil, "a help line that does not decode is dropped, the field is still drawn")
    }

    @Test func aSetupFieldReadsItsHelp() throws {
        let field = try decode(SetupField.self, """
        {"key":"login","label":{"en":"Login"},"type":"text","required":true,"set":false,
         "help":{"en":"The one you sign in to the portal with."}}
        """)
        #expect(field.help?.text("en") == "The one you sign in to the portal with.")
        let old = try decode(SetupField.self,
                             #"{"key":"login","label":{"en":"Login"},"type":"text","required":true,"set":true}"#)
        #expect(old.help == nil && old.set && old.required)
    }

    // MARK: colour

    @Test func aPeopleOptionTakesTheFamilysColourWhenItIsAPaletteIndex() throws {
        let option = try decode(FormOption.self, #"{"id":"per_bob","label":"Bob","color":4}"#)
        #expect(option.color == 4)
        #expect(try decode(FormOption.self, #"{"id":"per_bob","label":"Bob"}"#).color == nil)
        #expect(try decode(FormOption.self, #"{"id":"per_bob","label":"Bob","color":8}"#).color == nil,
                "outside the palette: the id's colour instead")
        #expect(try decode(FormOption.self, #"{"id":"per_bob","label":"Bob","color":"teal"}"#).color == nil)
    }

    // MARK: confirm

    @Test func anAnswerNamesTheConfirmationItAskedFor() throws {
        let result = try decode(TabActionResult.self, #"{"toast":"Confirm on your iPhone.","confirm":"ntf_abcdefghijklmnop"}"#)
        #expect(result.confirm == "ntf_abcdefghijklmnop" && result.toast == "Confirm on your iPhone.")
        #expect(try decode(TabActionResult.self, #"{"toast":"Saved"}"#).confirm == nil, "an older hub")
        #expect(try decode(TabActionResult.self, #"{"confirm":""}"#).confirm == nil)
        #expect(try decode(TabActionResult.self, #"{"confirm":7}"#).confirm == nil, "a confirm that is not text")
    }

    // MARK: The scan layout

    private func form(_ fields: [FormField]) -> ModuleForm {
        ModuleForm(id: "pair", title: LocalizedText(["en": "Connect a computer"]), fields: fields)
    }

    private func code(required: Bool = true, scan: String? = FormFieldScan.qr, type: SetupFieldType = .text,
                      pins: String? = FormFieldPins.receiver) -> FormField {
        FormField(key: "code", label: LocalizedText(["en": "Code"]), type: type, required: required, scan: scan,
                  pins: pins)
    }

    @Test func onlyAFormWhoseOnlyFieldIsARequiredQRTextFieldHasTheScanLayout() {
        #expect(form([code()]).scanLayoutField?.key == "code", "a pairing form")
        #expect(form([code(pins: nil)]).scanLayoutField?.key == "code", "any code to scan, not only a receiver's")
        #expect(form([code(required: false)]).scanLayoutField == nil, "an optional code")
        #expect(form([code(scan: nil)]).scanLayoutField == nil, "no camera asked for")
        #expect(form([code(scan: "barcode")]).scanLayoutField == nil, "a scan this app does not know")
        #expect(form([code(type: .secret)]).scanLayoutField == nil, "scan is for text fields only")
        let name = FormField(key: "name", label: LocalizedText(["en": "Name"]), type: .text)
        #expect(form([code(), name]).scanLayoutField == nil, "a second field: the plain form")
        #expect(form([]).scanLayoutField == nil)
    }

    // MARK: On the fake hub

    @Test func thePairingFormsAnswerNamesTheConfirmationTheHubHolds() async throws {
        let p = try await ConfirmFakeHubTests.phone()
        await p.hub.offerPairing()
        let opener = TabActionRequest.document("pair")
        let pair = try await p.hub.form(moduleID: "school", formID: "pair", language: "en", opener: opener)
        #expect(pair.scanLayoutField?.key == "code")
        let answer = try await p.hub.submitForm(moduleID: "school", formID: "pair", language: "en",
                                                FormRequest(values: ["code": FakeHub.pairingCode], opener: opener))
        let id = try #require(answer.confirm)
        #expect(answer.toast == "Confirm on your iPhone.", "the toast stays for apps that predate confirm")
        #expect(try await p.hub.pendingConfirms().map(\.id).contains(id), "the hub holds it, open, for this person")
        let document = try await p.hub.confirmDocument(id: id, device: p.entry.deviceID)
        #expect(document.isOpen && document.cap != nil && document.item?.trust?.name == FakeHub.pairingName)

        await p.hub.withholdConfirmIDs()
        let older = try await p.hub.submitForm(moduleID: "school", formID: "pair", language: "en",
                                               FormRequest(values: ["code": FakeHub.pairingCode], opener: opener))
        #expect(older.confirm == nil && older.toast == "Confirm on your iPhone.", "as an older hub answers")
        #expect(try await p.hub.pendingConfirms().count == 2, "the confirmation is asked all the same")
    }

    @Test func aSavedLoginsLogInAnswersWithItsConfirmation() async throws {
        let p = try await ConfirmFakeHubTests.phone()
        await p.hub.offerSavedLogins()
        let opener = TabActionRequest.document("save_login")
        let form = try await p.hub.form(moduleID: "school", formID: "add", language: "en", opener: opener)
        #expect(form.fields.first { $0.key == "alias" }?.help != nil, "the demo's form has a help line")
        let me = try await p.hub.me()
        let typed = ["site": "https://login.example.com", "password": "hunter2"]
        let parts = form.bundleParts(typed)
        let bundle = try p.keyring.sealBundle(values: parts.values, bound: parts.bound, entry: p.entry,
                                              hub: p.hub.origin.string, module: "school", account: me.account.id,
                                              person: me.person.id, form: "add")
        let saved = try await p.hub.submitForm(moduleID: "school", formID: "add", language: "en",
                                               FormRequest(values: ["site": "https://login.example.com"],
                                                           opener: opener, bundle: bundle))
        #expect(saved.confirm == nil, "saving asks nothing")
        let row = try #require(saved.document?.sections.first { $0.id == "logins" }?.rows.first)
        let answer = try await p.hub.tabAction(moduleID: "school", language: "en",
                                               TabActionRequest(section: "logins", row: row.id, action: "log_in"))
        let id = try #require(answer.confirm)
        #expect(try await p.hub.pendingConfirms().first?.id == id)
    }
}
