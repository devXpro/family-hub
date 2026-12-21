import Foundation
@testable import HubKit
import Testing

@Suite("Tabs: people, row pages and the new form fields")
struct TabRedesignTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try HubJSON.decoder().decode(type, from: Data(json.utf8))
    }

    @Test(arguments: [
        ("alice", UInt32(0x8722_13e7), 7), ("bella", UInt32(0xac4d_2e1b), 3), ("carlos", UInt32(0x34c3_06e1), 1),
        ("dana", UInt32(0xdca9_02eb), 3), ("p_01HZX3", UInt32(0x909c_ed88), 0), ("Олег", UInt32(0x3311_8b34), 4),
    ])
    func theColourOfAPersonFollowsTheFNV1aVectors(id: String, hash: UInt32, index: Int) {
        #expect(PeoplePalette.fnv1a32(id) == hash)
        #expect(PeoplePalette.index(for: id) == index)
        #expect(TabPerson(id: id, name: "x").colorIndex == index)
    }

    /// docs/snippets/people-palette.json is written from contract.PeoplePalette: the same colours and vectors.
    @Test func thePaletteMatchesTheContractsSnippet() throws {
        struct Snippet: Decodable {
            struct Color: Decodable { let light: String; let dark: String }
            struct Vector: Decodable { let id: String; let fnv1a32: String; let index: Int }
            let palette: [Color]
            let vectors: [Vector]
        }
        let snippet = try JSONDecoder().decode(Snippet.self, from: Data(contentsOf: Repo.url("docs/snippets/people-palette.json")))
        #expect(snippet.palette.count == PeoplePalette.entries.count)
        for (entry, color) in zip(PeoplePalette.entries, snippet.palette) {
            let light: String = String(format: "#%06X", Int(entry.light))
            let dark: String = String(format: "#%06X", Int(entry.dark))
            #expect(light == color.light.uppercased())
            #expect(dark == color.dark.uppercased())
        }
        for v in snippet.vectors {
            let hash: UInt32? = UInt32(String(v.fnv1a32.dropFirst(2)), radix: 16)
            #expect(PeoplePalette.fnv1a32(v.id) == hash)
            #expect(PeoplePalette.index(for: v.id) == v.index)
        }
    }

    @Test func thePaletteIsTheContractsInItsOrder() {
        #expect(PeoplePalette.entries.map(\.name) == ["blue", "purple", "orange", "pink", "teal", "green", "indigo", "brown"])
        #expect(PeoplePalette.entries.map(\.light) == [0x007AFF, 0xAF52DE, 0xFF9500, 0xFF2D55, 0x30B0C7, 0x34C759, 0x5856D6, 0xA2845E])
        #expect(PeoplePalette.entries.map(\.dark) == [0x0A84FF, 0xBF5AF2, 0xFF9F0A, 0xFF375F, 0x40C8E0, 0x30D158, 0x5E5CE6, 0xAC8E68])
    }

    @Test func theInitialIsTheGivenOneElseTheNamesFirstGraphemeUpperCased() {
        #expect(TabPerson(id: "a", name: "олег").displayInitial == "О")
        #expect(TabPerson(id: "a", name: "Alice", initial: "Z").displayInitial == "Z")
        #expect(TabPerson(id: "a", name: "").displayInitial == "?")
    }

    @Test func aRowReadsItsPeopleAndPage() throws {
        let row = try decode(TabRow.self, """
        {"id":"r1","title":"T","page":true,"people":[{"id":"alice","name":"You","me":true},{"id":"bella","name":"Bella","initial":"B"}]}
        """)
        #expect(row.page)
        #expect(row.people == [TabPerson(id: "alice", name: "You", me: true), TabPerson(id: "bella", name: "Bella", initial: "B")])
        let plain = try decode(TabRow.self, #"{"id":"r1","title":"T"}"#)
        #expect(!plain.page && plain.people.isEmpty, "an older module sends neither")
    }

    @Test func anActionReadsItsIcon() throws {
        #expect(try decode(TabAction.self, #"{"id":"add","title":"New","icon":"plus"}"#).icon == "plus")
        #expect(try decode(TabAction.self, #"{"id":"add","title":"New"}"#).icon == nil)
        #expect(TabIcons.sfSymbol("plus") == "plus")
    }

    @Test func aPageReadsItsBlocksAndSkipsWhatItDoesNotKnow() throws {
        let page = try decode(TabPage.self, """
        {"version":1,"emoji":"👧","title":"Check","subtitle":"today, 21:15","badge":{"text":"call","tone":"accent"},
         "blocks":[{"type":"people","title":"For","people":[{"id":"alice","name":"You"}]},
                   {"type":"text","title":"Text","text":"a\\nb"},
                   {"type":"facts","facts":[{"label":"Next","value":"today"}]},
                   {"type":"chart","title":"?"},{"type":"text"}],
         "actions":[{"id":"done","title":"Done"},{"id":"del","title":"Delete","style":"destructive","confirm":"Sure?"}],
         "edit":{"id":"edit","title":"Edit","form":"task"}}
        """)
        #expect(page.title == "Check" && page.emoji == "👧" && page.badge?.tone == .accent)
        #expect(page.blocks.map(\.kind) == [.people, .text, .facts, nil, .text])
        #expect(page.blocks.map(\.isDrawable) == [true, true, true, false, false])
        #expect(page.blocks[1].text == "a\nb")
        #expect(page.actions.map(\.id) == ["done", "del"] && page.actions[1].style == .destructive)
        #expect(page.edit?.form == "task")
    }

    @Test func discoveryNamesPagesAndFormFields() throws {
        let old = try DiscoveryTests.doc()
        #expect(!old.tabPages && old.formFields.isEmpty)
        let new = try DiscoveryTests.doc(DiscoveryTests.native.replacingOccurrences(
            of: #""version": "1.5.0","#,
            with: #""version": "1.5.0", "tab_pages": true, "form_fields": ["textarea","emoji","choice","people"],"#))
        #expect(new.tabPages && new.formFields == ["textarea", "emoji", "choice", "people"])
    }

    @Test func aFormReadsTheOptionsOfItsFields() throws {
        let form = try decode(ModuleForm.self, """
        {"id":"f","title":"T","fields":[
          {"key":"emoji","type":"emoji"},{"key":"note","type":"textarea"},
          {"key":"alert","type":"choice","options":[{"id":"call","label":"Call","emoji":"📞"},{"id":"none","label":"List"}]},
          {"key":"who","type":"people","required":true,
           "options":[{"id":"alice","label":"You","me":true},{"id":"bella","label":"Bella","initial":"B"}]}]}
        """)
        #expect(form.isDrawable)
        #expect(form.fields.map(\.type) == [.emoji, .textarea, .choice, .people])
        #expect(form.options(for: form.fields[2]).map(\.label) == ["Call", "List"])
        #expect(form.options(for: form.fields[2]).first?.emoji == "📞")
        #expect(form.options(for: form.fields[3]).map(\.id) == ["alice", "bella"])
        #expect(form.options(for: form.fields[3])[1].displayInitial == "B")
        #expect(form.options(for: form.fields[0]).isEmpty)
    }

    @Test func theNewTypesAreFormOnly() {
        for type in [SetupFieldType.textarea, .emoji, .choice, .people] {
            #expect(FieldRule.isDrawableInForm(type: type, seal: nil))
            #expect(!FieldRule.isDrawable(type: type, seal: nil), "never a setup step")
            #expect(type.isFormOnly)
        }
        #expect(SetupFieldType(wire: "people").wire == "people")
        #expect(!FieldRule.isDrawableInForm(type: .other("map"), seal: nil))
    }
}

@Suite("FakeHub: the people-and-pages sample")
struct FakeHubPeopleTests {
    private func hub() async throws -> FakeHub {
        let hub = FakeHub()
        await hub.offerPeoplePages()
        return hub
    }

    @Test func discoveryAdvertisesPagesAndFormFields() async throws {
        guard case .document(let doc) = try await FakeHub().discovery() else { Issue.record("no document"); return }
        #expect(doc.tabPages && doc.formFields == ["textarea", "emoji", "choice", "people"])
        guard case .document(let old) = try await FakeHub(conditions: .init(tabPages: false)).discovery() else { return }
        #expect(!old.tabPages && old.formFields.isEmpty)
    }

    @Test func theListHasPeopleAndPagesAndAPlusAction() async throws {
        let hub = try await hub()
        let doc = try await hub.tab(moduleID: "school", language: "en")
        #expect(doc.sections.map(\.id) == ["today", "later"])
        let r1 = try #require(doc.sections[0].rows.first)
        #expect(r1.page && r1.people.map(\.id) == ["alice", "bella"] && r1.people[0].me)
        let plain = try #require(doc.sections[0].rows.first { $0.id == "t3" })
        #expect(!plain.page && !plain.actions.isEmpty)
        #expect(doc.sections[1].rows[0].people.count == 3)
        #expect(doc.actions.map(\.id) == ["add"] && doc.actions[0].icon == "plus")
    }

    @Test func aPageHasThePeopleTextAndFactsBlocksAndGoneIs404() async throws {
        let hub = try await hub()
        let page = try await hub.tabPage(moduleID: "school", language: "en", section: "today", row: "t1")
        #expect(page.blocks.map(\.type) == ["people", "text", "facts"])
        #expect(page.edit?.form == "task" && page.actions.last?.style == .destructive)
        do {
            _ = try await hub.tabPage(moduleID: "school", language: "en", section: "today", row: "nope")
            Issue.record("expected gone")
        } catch let error as HubError {
            #expect(error.isGone)
        }
        // A row with no page is gone as a page too.
        do {
            _ = try await hub.tabPage(moduleID: "school", language: "en", section: "today", row: "t3")
            Issue.record("expected gone")
        } catch let error as HubError {
            #expect(error.isGone)
        }
    }

    @Test func anActionChangesThePageAndDoneRemovesTheRow() async throws {
        let hub = try await hub()
        _ = try await hub.tabAction(moduleID: "school", language: "en",
                                    TabActionRequest(section: "today", row: "t1", action: "snooze"))
        let page = try await hub.tabPage(moduleID: "school", language: "en", section: "today", row: "t1")
        #expect(page.badge?.text == "snoozed")
        _ = try await hub.tabAction(moduleID: "school", language: "en",
                                    TabActionRequest(section: "today", row: "t1", action: "done"))
        do {
            _ = try await hub.tabPage(moduleID: "school", language: "en", section: "today", row: "t1")
            Issue.record("expected gone")
        } catch let error as HubError {
            #expect(error.isGone)
        }
    }

    @Test func theEditFormOffersTheFamilyPerOpeningAndPrefills() async throws {
        let hub = try await hub()
        let opener = TabActionRequest(section: "today", row: "t1", action: "edit")
        let form = try await hub.form(moduleID: "school", formID: "task", language: "en", opener: opener)
        #expect(form.fields.map(\.type) == [.emoji, .text, .textarea, .datetime, .people, .choice, .choice])
        #expect(form.fields.first { $0.key == "people" }?.options.map(\.id) == ["alice", "bella", "carlos", "dana"])
        #expect(form.fields.first { $0.key == "people" }?.value == "alice,bella")
        #expect(form.fields.first { $0.key == "emoji" }?.value == "👧")
        #expect(form.fields.first { $0.key == "alert" }?.value == "call")
        let new = try await hub.form(moduleID: "school", formID: "task", language: "en",
                                     opener: .document("add"))
        #expect(new.fields.first { $0.key == "people" }?.value == "alice")
    }

    @Test func savingSendsTheValuesAndChangesTheTask() async throws {
        let hub = try await hub()
        let opener = TabActionRequest(section: "today", row: "t1", action: "edit")
        let values = ["emoji": "🧒", "title": "Check Carlos", "text": "line 1\nline 2", "when": "2026-12-12T22:00:00+01:00",
                      "people": "alice,carlos", "alert": "none", "repeat": "daily"]
        let result = try await hub.submitForm(moduleID: "school", formID: "task", language: "en",
                                              FormRequest(values: values, opener: opener))
        #expect(result.toast == "Saved")
        let page = try await hub.tabPage(moduleID: "school", language: "en", section: "today", row: "t1")
        #expect(page.title == "Check Carlos" && page.emoji == "🧒" && page.badge == nil)
        #expect(page.blocks[1].text == "line 1\nline 2")
        let posts = await hub.receivedForms()
        #expect(posts.last?.valuesLine == "alert=none;emoji=🧒;people=alice,carlos;repeat=daily;text=line 1\\nline 2;title=Check Carlos;when=2026-12-12T22:00:00+01:00")
    }

    @Test func theHubRefusesWhatTheNewTypesDoNotAllow() async throws {
        let hub = try await hub()
        let opener = TabActionRequest(section: "today", row: "t1", action: "edit")
        func send(_ values: [String: String]) async -> HubErrorCode? {
            await code { _ = try await hub.submitForm(moduleID: "school", formID: "task", language: "en",
                                                      FormRequest(values: values, opener: opener)) }
        }
        #expect(await send(["emoji": "ab"]) == .invalid, "not an emoji")
        #expect(await send(["people": "alice,alice"]) == .invalid, "repeats")
        #expect(await send(["alert": "call,none"]) == .invalid, "a choice is one id")
        #expect(await send(["alert": "x"]) == .invalid, "not an option of the manifest")
        #expect(await send(["text": String(repeating: "a", count: 4001)]) == .invalid)
        #expect(await send(["title": "", "people": "alice"]) == .formRefused)
    }
}
