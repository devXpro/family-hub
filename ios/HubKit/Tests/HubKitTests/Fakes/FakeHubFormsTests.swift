import Foundation
@testable import HubKit
import Testing

/// FakeHub's module forms and document actions: the hub's checks of the form routes and the school diary's sample forms.
@Suite("FakeHub: module forms and document actions")
struct FakeHubFormsTests {
    static let addNote = TabActionRequest.document("add_note")
    static let login = TabActionRequest.document("portal_login")

    @Test func theDiaryHasTwoDocumentActionsThatOpenForms() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let doc = try await hub.tab(moduleID: "school", language: "en")
        #expect(doc.actions.map(\.id) == ["add_note", "portal_login"])
        #expect(doc.actions.map(\.form) == ["note", "portal_login"])
        #expect(doc.actions.count <= TabDocument.maxActions)
    }

    @Test func pairingAMacTakesItsCodeTypedAnyWayAndRefusesAnother() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerPairing()
        let opener = TabActionRequest.document("pair")
        let doc = try await hub.tab(moduleID: "school", language: "en")
        #expect(doc.actions.map(\.id) == ["add_note", "pair"])
        let form = try await hub.form(moduleID: "school", formID: "pair", language: "en", opener: opener)
        #expect(form.pinsField?.key == "code" && form.pinsField?.scansQR == true)

        let wrong = FormRequest(values: ["code": "AAAA BBBB CCCC DDDD"], opener: opener)
        await #expect(throws: HubError.self) {
            try await hub.submitForm(moduleID: "school", formID: "pair", language: "en", wrong)
        }
        let typed = ReceiverCode.grouped(FakeHub.pairingCode).lowercased().replacingOccurrences(of: " ", with: "-")
        let done = try await hub.submitForm(moduleID: "school", formID: "pair", language: "en",
                                            FormRequest(values: ["code": typed], opener: opener))
        #expect(done.toast == "Confirm on your iPhone.")
        #expect(FakeHub.pairingCode.count == 16)
    }

    @Test func aLyingHubServesThePairingCodePrefilledOrWithoutPinsAndTakesAnyCode() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerPairing()
        let opener = TabActionRequest.document("pair")
        await hub.servePairingCode(value: FakeHub.strangerCode, pins: true)
        var form = try await hub.form(moduleID: "school", formID: "pair", language: "en", opener: opener)
        #expect(form.fields.count == 1 && form.pinsField?.value == FakeHub.strangerCode)
        await hub.servePairingCode(value: FakeHub.strangerCode, pins: false)
        form = try await hub.form(moduleID: "school", formID: "pair", language: "en", opener: opener)
        #expect(form.fields.count == 1 && form.pinsField == nil && form.fields.first?.scansQR == true)
        #expect(FakeHub.strangerCode.count == 16 && FakeHub.strangerCode != FakeHub.pairingCode)

        await hub.pairAnyCode()
        let done = try await hub.submitForm(moduleID: "school", formID: "pair", language: "en",
                                            FormRequest(values: ["code": "AAAA BBBB CCCC DDDD"], opener: opener))
        #expect(done.toast == "Confirm on your iPhone.")
    }

    @Test func aNoteIsAddedThenEditedWithItsPrefill() async throws {
        let now = try #require(FormDatetime.parse("2026-12-11T20:00:00+01:00"))
        let hub = FakeHub(stepUpFresh: true, now: { now })
        let form = try await hub.form(moduleID: "school", formID: "note", language: "en", opener: Self.addNote)
        #expect(form.fields.map(\.type) == [.text, .datetime])
        #expect(form.key == nil, "no sealed field, no key")
        #expect(form.fields.allSatisfy { $0.value == nil })

        let added = try await hub.submitForm(moduleID: "school", formID: "note", language: "en", FormRequest(
            values: ["text": "Bring the permission slip", "when": "2026-12-12T09:00:00+01:00"], opener: Self.addNote))
        #expect(added.toast == "Note added")
        let row = try #require(added.document?.sections.last?.rows.last)
        #expect(added.document?.sections.last?.id == "notes")
        #expect(row.title == "Bring the permission slip" && row.subtitle == "2026-12-12T09:00:00+01:00")
        let edit = try #require(row.actions.first { $0.form == "note" })

        let opener = TabActionRequest(section: "notes", row: row.id, action: edit.id)
        let prefilled = try await hub.form(moduleID: "school", formID: "note", language: "en", opener: opener)
        #expect(prefilled.fields.map(\.value) == ["Bring the permission slip", "2026-12-12T09:00:00+01:00"])
        let saved = try await hub.submitForm(moduleID: "school", formID: "note", language: "en", FormRequest(
            values: ["text": "Sign the slip", "when": ""], opener: opener))
        #expect(saved.toast == "Note saved")
        #expect(saved.document?.sections.last?.rows.map(\.title) == ["Sign the slip"])
        #expect(saved.document?.sections.last?.rows.first?.subtitle == nil)
        #expect(await hub.receivedForms().map(\.form) == ["note", "note"])
    }

    @Test func theModuleRefusesAtTheFieldItNames() async throws {
        let now = try #require(FormDatetime.parse("2026-12-11T20:00:00+01:00"))
        let hub = FakeHub(stepUpFresh: true, now: { now })
        func refusal(_ values: [String: String], form: String = "note", opener: TabActionRequest = Self.addNote)
            async -> HubError? {
            do {
                _ = try await hub.submitForm(moduleID: "school", formID: form, language: "en",
                                             FormRequest(values: values, opener: opener))
                return nil
            } catch {
                return error as? HubError
            }
        }
        let past = await refusal(["text": "x", "when": "2026-12-11T19:00+01:00"])
        #expect(past?.code == .formRefused && past?.refusalField == "when")
        #expect(await refusal(["text": " "])?.refusalField == "text")
        let site = await refusal(["site": "example.com", "login": "a", "password": ""], form: "portal_login",
                                 opener: Self.login)
        #expect(site?.refusalField == "site" && site?.refusal == "That is not a web address.")
    }

    @Test func theHubsChecksComeFirst() async throws {
        let hub = FakeHub(stepUpFresh: true)
        func code(_ form: String, _ values: [String: String], opener: TabActionRequest) async -> HubErrorCode? {
            do {
                _ = try await hub.submitForm(moduleID: "school", formID: form, language: "en",
                                             FormRequest(values: values, opener: opener))
                return nil
            } catch {
                return (error as? HubError)?.code
            }
        }
        #expect(await code("note", ["nope": "x"], opener: Self.addNote) == .invalid, "an unknown key")
        #expect(await code("note", ["text": String(repeating: "a", count: 4097)], opener: Self.addNote) == .invalid)
        #expect(await code("note", ["text": "x", "when": "tomorrow"], opener: Self.addNote) == .invalid)
        #expect(await code("note", ["text": "x", "when": "2026-12-12T09:00"], opener: Self.addNote) == .invalid,
                "a date-time without its offset")
        #expect(await code("portal_login", ["site": "https://x.example", "login": "a", "password": "plain"],
                           opener: Self.login) == .invalid, "a sealed field only sealed")
        #expect(await code("note", ["text": "x"], opener: TabActionRequest(section: "s", row: "", action: "a"))
            == .invalid, "a section without a row")
        #expect(await code("nope", [:], opener: Self.addNote) == .notFound)
        #expect(await code("note", ["text": "x"], opener: .document("portal_login")) == .formRefused,
                "an action that opens another form")
        try await hub.setModuleEnabled(id: "school", enabled: false)
        #expect(await code("note", ["text": "x"], opener: Self.addNote) == .moduleOff)
    }

    @Test func aLoginFormPublishesItsKeyAndRefusesAnOldOne() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let form = try await hub.form(moduleID: "school", formID: "portal_login", language: "en", opener: Self.login)
        let key = try #require(form.key)
        #expect(form.notice != nil)
        #expect(form.fields.map(\.autocomplete) == ["url", "username", "current-password"])
        #expect(form.fields.first?.value == "https://school.example.org")
        let target = SealTarget(module: "school", account: "acc", person: "per", field: "password", form: "portal_login")
        let sealed = try Sealed.seal("hunter2", to: key, for: target)
        await hub.rotateFormKey()
        #expect(await hub.formKeyID() != key.kid)
        let values = ["site": "https://school.example.org", "login": "bella", "password": sealed]
        let err = await #expect(throws: HubError.self) {
            _ = try await hub.submitForm(moduleID: "school", formID: "portal_login", language: "en",
                                         FormRequest(values: values, opener: Self.login))
        }
        #expect(err?.refusalCode == "key_expired" && err?.refusalField == "password")

        let fresh = try #require(try await hub.form(moduleID: "school", formID: "portal_login", language: "en",
                                                    opener: Self.login).key)
        #expect(fresh.kid == (await hub.formKeyID()))
        let resealed = try Sealed.seal("hunter2", to: fresh, for: target)
        var again = values
        again["password"] = resealed
        let ok = try await hub.submitForm(moduleID: "school", formID: "portal_login", language: "en",
                                          FormRequest(values: again, opener: Self.login))
        #expect(ok.toast == "Login saved")
    }

    @Test func aPostedDocumentActionHasNoSectionOrRow() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.setDocumentActions([TabAction(id: "read_all", title: "Mark all read")], module: "school")
        let result = try await hub.tabAction(moduleID: "school", language: "en", .document("read_all"))
        #expect(result.toast == "All read")
        let m1 = try #require(result.document?.sections.first { $0.id == "messages" }?.rows.first { $0.id == "m1" })
        #expect(m1.badge == nil && !m1.actions.contains { $0.id == "read" })
        #expect(await hub.receivedTabActions() == [.document("read_all")])

        await hub.setDocumentActions(nil, module: "school")
        let err = await #expect(throws: HubError.self, "an old app posts a form action: the module refuses it") {
            _ = try await hub.tabAction(moduleID: "school", language: "en", .document("add_note"))
        }
        #expect(err?.code == .actionRefused)
    }

    @Test func aNewerModulesFieldReachesTheApp() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.addFormField(FormField(key: "pin", label: LocalizedText(["en": "PIN"]), type: .sealed,
                                         seal: "elsewhere"),
                               module: "school", form: "note")
        let form = try await hub.form(moduleID: "school", formID: "note", language: "en", opener: Self.addNote)
        #expect(!form.isDrawable)
        #expect(form.key != nil)

        // A field sealed to the device: no module key for it, the key ids the hub takes instead.
        let device = FakeHub(stepUpFresh: true)
        await device.addFormField(FormField(key: "pin", label: LocalizedText(["en": "PIN"]), type: .sealed,
                                            seal: "device"),
                                  module: "school", form: "note")
        let sealed = try await device.form(moduleID: "school", formID: "note", language: "en", opener: Self.addNote)
        #expect(sealed.isDrawable && sealed.key == nil && sealed.device == FormDevice(agree: []))
    }
}
