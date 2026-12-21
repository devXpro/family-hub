import Foundation
@testable import HubKit
import Testing

/// Module forms and document actions (docs/CONTRACT.md "Forms", DESIGN.md §8.9): the wire shapes, the client rule, the
/// autofill table against the contract's snippet, and the `datetime` value.
@Suite("Forms: the wire shapes, the client rule, autofill and datetime")
struct FormModelsTests {
    // MARK: Document actions

    @Test func aDocumentReadsItsOwnActionsAndAFormAction() throws {
        let json = """
        {"version":1,"title":"Reminders",
         "actions":[{"id":"add","title":"Add","form":"new_reminder"},{"id":"clear","title":"Clear","confirm":"Clear all?"}],
         "sections":[{"id":"today","rows":[{"id":"r1","title":"Call the school",
           "actions":[{"id":"edit","title":"Edit","form":"new_reminder"},
                      {"id":"delete","title":"Delete","style":"destructive","confirm":"Delete it?"}]}]}]}
        """
        let doc = try HubJSON.decoder().decode(TabDocument.self, from: Data(json.utf8))
        #expect(doc.actions == [TabAction(id: "add", title: "Add", form: "new_reminder"),
                                TabAction(id: "clear", title: "Clear", confirm: "Clear all?")])
        #expect(doc.sections[0].rows[0].actions[0].form == "new_reminder")
        #expect(doc.sections[0].rows[0].actions[1].form == nil)
        let again = try HubJSON.decoder().decode(TabDocument.self, from: HubJSON.encoder().encode(doc))
        #expect(again == doc)
    }

    @Test func aDocumentWithoutActionsEncodesWithoutThem() throws {
        let doc = try HubJSON.decoder().decode(TabDocument.self, from: Data(#"{"version":1,"sections":[],"actions":null}"#.utf8))
        #expect(doc.actions.isEmpty)
        let text = String(decoding: try HubJSON.encoder().encode(doc), as: UTF8.self)
        #expect(!text.contains("actions"), "an older reader of the snapshot sees what it saw before")
        let empty = TabAction(id: "a", title: "A")
        #expect(!String(decoding: try HubJSON.encoder().encode(empty), as: UTF8.self).contains("form"))
        let blank = try HubJSON.decoder().decode(TabAction.self, from: Data(#"{"id":"a","title":"A","form":""}"#.utf8))
        #expect(blank.form == nil, "an empty form is no form")
    }

    @Test func aDocumentActionIsPostedWithoutSectionAndRow() throws {
        let r = TabActionRequest.document("clear")
        #expect(r == TabActionRequest(section: "", row: "", action: "clear"))
        #expect(String(decoding: try HubJSON.encoder().encode(r), as: UTF8.self)
            == #"{"action":"clear","row":"","section":""}"#)
    }

    // MARK: The form

    /// DESIGN.md §8.9's answer of the hub, with one field of a newer contract's kind.
    static let formJSON = """
    {"id":"site_login","title":{"en":"Add a login","pl":"Dodaj login"},"description":{"en":"For the portal."},
     "submit":{"en":"Add"},
     "fields":[{"key":"site","label":{"en":"Site"},"type":"text","required":true,"autocomplete":"url","value":"https://example.com"},
               {"key":"login","label":{"en":"Login"},"type":"text","required":false,"autocomplete":"username"},
               {"key":"password","label":{"en":"Password"},"type":"sealed","required":true,"autocomplete":"current-password"},
               {"key":"when","label":{"en":"When"},"type":"datetime","value":"2026-12-12T09:00+01:00"}],
     "key":{"kid":"k1","alg":"RSA-OAEP-256","spki":"AAAA"},"notice":"Changes reach every device.","future":1}
    """

    @Test func aTextFieldMayScanAndPinAReceiver() throws {
        let json = """
        {"id":"pair","title":{"en":"Pair"},"fields":[
          {"key":"code","label":{"en":"Code from the Mac"},"type":"text","required":true,"scan":"qr","pins":"receiver"},
          {"key":"note","label":{"en":"Note"},"type":"text","scan":"barcode","pins":"other"},
          {"key":"secret","label":{"en":"Secret"},"type":"secret","scan":"qr","pins":"receiver"}]}
        """
        let form = try HubJSON.decoder().decode(ModuleForm.self, from: Data(json.utf8))
        #expect(form.isDrawable, "scan and pins never make a form undrawable")
        #expect(form.fields.map(\.scansQR) == [true, false, false])
        #expect(form.fields.map(\.pinsReceiver) == [true, false, false])
        #expect(form.pinsField?.key == "code")
        #expect(try HubJSON.decoder().decode(ModuleForm.self, from: HubJSON.encoder().encode(form)) == form)
        let plain = FormField(key: "a", label: LocalizedText(["en": "A"]), type: .text)
        let text = String(decoding: try HubJSON.encoder().encode(plain), as: UTF8.self)
        #expect(!text.contains("scan") && !text.contains("pins"))
    }

    @Test func theHubsFormDecodes() throws {
        let form = try HubJSON.decoder().decode(ModuleForm.self, from: Data(Self.formJSON.utf8))
        #expect(form.id == "site_login")
        #expect(form.title.text("pl") == "Dodaj login" && form.title.text("de") == "Add a login")
        #expect(form.description?.text("en") == "For the portal.")
        #expect(form.submit?.text("en") == "Add")
        #expect(form.fields.map(\.key) == ["site", "login", "password", "when"])
        #expect(form.fields.map(\.type) == [.text, .text, .sealed, .datetime])
        #expect(form.fields.map(\.required) == [true, false, true, false])
        #expect(form.fields.map(\.autocomplete) == ["url", "username", "current-password", nil])
        #expect(form.fields.map(\.value) == ["https://example.com", nil, nil, "2026-12-12T09:00+01:00"])
        #expect(form.key == SealKey(kid: "k1", alg: "RSA-OAEP-256", spki: "AAAA"))
        #expect(form.notice == "Changes reach every device.")
        #expect(form.isDrawable)

        let bare = try HubJSON.decoder().decode(ModuleForm.self, from: Data(
            #"{"id":"f","title":{"en":"F"},"fields":[{"key":"a","label":{"en":"A"},"type":"text"}]}"#.utf8))
        #expect(bare.description == nil && bare.submit == nil && bare.key == nil && bare.notice == nil)
        #expect(bare.fields[0].required == false && bare.fields[0].autocomplete == nil && bare.fields[0].value == nil)
    }

    @Test func theRequestCarriesTheValuesAndTheOpener() throws {
        let r = FormRequest(values: ["site": "https://example.com", "password": "sealed.v1.k1.x"],
                            opener: TabActionRequest(section: "today", row: "r1", action: "edit"))
        #expect(r.opener == TabActionRequest(section: "today", row: "r1", action: "edit"))
        let object = jsonObject(try HubJSON.encoder().encode(r))
        #expect(object as NSDictionary == [
            "values": ["site": "https://example.com", "password": "sealed.v1.k1.x"],
            "section": "today", "row": "r1", "action": "edit",
        ] as NSDictionary)
    }

    // MARK: The client rule

    @Test func anUnknownTypeOrSealIsNotDrawn() throws {
        func field(_ type: String, seal: String? = nil) throws -> FormField {
            var json = #"{"key":"x","label":{"en":"X"},"type":"\#(type)""#
            if let seal { json += #","seal":"\#(seal)""# }
            return try HubJSON.decoder().decode(FormField.self, from: Data((json + "}").utf8))
        }
        for type in ["text", "secret", "sealed", "datetime"] {
            let f = try field(type)
            #expect(f.type.wire == type)
            #expect(FieldRule.isDrawable(type: f.type, seal: f.seal), "\(type)")
        }
        let color = try field("color")
        #expect(color.type == .other("color"))
        #expect(!FieldRule.isDrawable(type: color.type, seal: nil))
        #expect(FieldRule.isDrawable(type: .sealed, seal: "module"), "module is today's sealing")
        for seal in ["device", "", "Module", "module "] {
            #expect(!FieldRule.isDrawable(type: (try field("sealed", seal: seal)).type, seal: seal), "\(seal)")
        }
        let form = ModuleForm(id: "f", title: LocalizedText(["en": "F"]), fields: [
            FormField(key: "a", label: LocalizedText(["en": "A"]), type: .text),
            FormField(key: "b", label: LocalizedText(["en": "B"]), type: .sealed, seal: "elsewhere"),
        ])
        #expect(!form.isDrawable)
        var device = form
        device.fields = form.fields.map { f in
            var f = f
            if f.seal != nil { f.seal = "device" }
            return f
        }
        #expect(device.isDrawable, "a form draws a field sealed to the device (DeviceFormTests)")

        // A setup step follows the same rule, and a setup field of an unknown type no longer breaks the whole state.
        let state = try HubJSON.decoder().decode(SetupState.self, from: Data("""
        {"configured":false,"fields":[{"key":"a","label":"A","type":"text","required":true,"set":false,"autocomplete":"username"},
                                     {"key":"b","label":"B","type":"fingerprint","required":false,"set":false}]}
        """.utf8))
        #expect(state.fields[0].autocomplete == "username")
        #expect(state.fields[1].type == .other("fingerprint"))
        #expect(!FieldRule.isDrawable(state.fields))
        #expect(FieldRule.isDrawable(Array(state.fields.prefix(1))))
        // It encodes the type back as the hub wrote it.
        let again = try HubJSON.decoder().decode(SetupState.self, from: HubJSON.encoder().encode(state))
        #expect(again == state)
    }

    @Test func formRefusalsCarryTheirFieldAndCode() {
        let e = HubError(code: .formRefused, status: 422, message: "The form expired. Send it again.",
                         details: ["field": .string("password"), "code": .string("key_expired")])
        #expect(e.refusal == "The form expired. Send it again.")
        #expect(e.refusalField == "password")
        #expect(e.refusalCode == "key_expired")
        let plain = HubError(code: .formRefused, status: 422, message: "No.")
        #expect(plain.refusalField == nil && plain.refusalCode == nil)
        let other = HubError(code: .invalid, status: 400, message: "x", details: ["field": .string("a")])
        #expect(other.refusal == nil && other.refusalField == nil, "only a module's refusal is its words")
        #expect(HubErrorCode(wire: "form_refused") == .formRefused && HubErrorCode.formRefused.wire == "form_refused")
    }

    // MARK: Autofill

    @Test func theAutofillTableEqualsTheContracts() throws {
        struct Snippet: Decodable { let tokens: [String: String] }
        let data = try Data(contentsOf: Repo.url("docs/snippets/autocomplete.json"))
        let snippet = try JSONDecoder().decode(Snippet.self, from: data)
        #expect(snippet.tokens == Autocomplete.tokens)
        #expect(Autocomplete.tokens["username"] == "username")
        #expect(Autocomplete.tokens["current-password"] == "password")
    }

    // MARK: datetime

    /// The values `contract.ParseDatetime` takes (pkg/contract/form_datetime_test.go), with the moment each names.
    static let goodDatetimes: [(String, String)] = [
        ("2026-12-12T09:00:00+01:00", "2026-12-12T08:00:00Z"),
        ("2026-12-12T09:00+01:00", "2026-12-12T08:00:00Z"),
        ("2026-12-12T08:00:30Z", "2026-12-12T08:00:30Z"),
        ("2026-12-12T08:00Z", "2026-12-12T08:00:00Z"),
        ("2026-03-29T01:59:59-09:30", "2026-03-29T11:29:59Z"),
        ("2028-02-29T23:59+14:00", "2028-02-29T09:59:00Z"),
    ]

    @Test func aDatetimeParsesAsTheContractDoes() throws {
        let utc = ISO8601DateFormatter()
        for (raw, moment) in Self.goodDatetimes {
            let date = try #require(FormDatetime.parse(raw), "\(raw)")
            #expect(date == utc.date(from: moment), "\(raw)")
        }
        for raw in [
            "", " ", "2026-12-12", "09:00", "2026-12-12T09:00", "2026-12-12T09:00:00", "2026-12-12 09:00:00+01:00",
            "2026-12-12t09:00:00+01:00", "2026-12-12T09:00:00z", "2026-12-12T09:00:00.5+01:00",
            "2026-12-12T09:00:00+0100", "2026-12-12T09:00:00+01", "2026-12-12T9:00:00+01:00",
            "2026-13-12T09:00:00+01:00", "2026-02-30T09:00:00+01:00", "2027-02-29T09:00:00+01:00",
            "2026-12-12T24:00:00+01:00", "2026-12-12T09:60:00+01:00", "2026-12-12T09:00:60+01:00",
            "2026-12-12T09:00:00+25:00", "2026-12-12T09:00:00+01:00\n", "+2026-12-12T09:00:00+01:00",
            "２０２６-12-12T09:00:00+01:00", "2026-12-12T09:00:00+01:00[CET]", "2026-00-12T09:00Z",
        ] {
            #expect(FormDatetime.parse(raw) == nil, "\(raw)")
        }
    }

    @Test func aPickedMomentIsWrittenWithItsZonesOffsetThatDay() throws {
        let warsaw = try #require(TimeZone(identifier: "Europe/Warsaw"))
        let winter = try #require(FormDatetime.parse("2026-12-12T08:00:00Z"))
        #expect(FormDatetime.format(winter, in: warsaw) == "2026-12-12T09:00:00+01:00")
        let summer = try #require(FormDatetime.parse("2026-07-01T07:30:00Z"))
        #expect(FormDatetime.format(summer, in: warsaw) == "2026-07-01T09:30:00+02:00", "summer time")

        let newYork = try #require(TimeZone(identifier: "America/New_York"))
        #expect(FormDatetime.format(winter, in: newYork) == "2026-12-12T03:00:00-05:00")
        let kathmandu = try #require(TimeZone(identifier: "Asia/Kathmandu"))
        #expect(FormDatetime.format(winter, in: kathmandu) == "2026-12-12T13:45:00+05:45")
        let utc = try #require(TimeZone(identifier: "UTC"))
        #expect(FormDatetime.format(winter, in: utc) == "2026-12-12T08:00:00+00:00")
        // A day across the date line, and a moment with a fraction of a second.
        let kiritimati = try #require(TimeZone(identifier: "Pacific/Kiritimati"))
        #expect(FormDatetime.format(winter, in: kiritimati) == "2026-12-12T22:00:00+14:00")
        #expect(FormDatetime.format(winter.addingTimeInterval(0.75), in: warsaw) == "2026-12-12T09:00:00+01:00")
    }

    @Test func whatIsWrittenParsesBackToTheSameMomentInEveryZone() throws {
        let moment = try #require(FormDatetime.parse("2026-10-25T00:30:00Z"))  // the night Europe leaves summer time
        for id in ["Europe/Warsaw", "Europe/Kyiv", "America/Los_Angeles", "Asia/Kolkata", "Australia/Lord_Howe", "UTC"] {
            let zone = try #require(TimeZone(identifier: id))
            for step in 0 ..< 6 {
                let date = moment.addingTimeInterval(Double(step) * 1800)
                let text = FormDatetime.format(date, in: zone)
                #expect(FormDatetime.parse(text) == date, "\(id) \(text)")
            }
        }
    }
}
