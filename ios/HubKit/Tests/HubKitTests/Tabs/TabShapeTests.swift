import Foundation
@testable import HubKit
import Testing

/// «Screen = one frame»: the shapes that still bars are drawn in, and the signature that tells words from structure.
@Suite("Tabs: shapes without words, and structure")
struct TabShapeTests {
    /// A page with everything a page can have.
    static let page = TabPage(
        emoji: "🔑", title: "example.com", subtitle: "www.example.com", badge: TabBadge(text: "saved", tone: .success),
        blocks: [TabBlock(type: "facts", title: "Login", facts: [TabFact(label: "User", value: "alice"),
                                                                 TabFact(label: "Key", value: "FAKE-1234", mono: true)]),
                 TabBlock(type: "text", text: "First line\nsecond"),
                 TabBlock(type: "people", people: [TabPerson(id: "per_bob", name: "Bob", me: true, color: 3)]),
                 TabBlock(type: "qr", text: "https://hub.example.net/FAKE", caption: "FAKE 1234"),
                 TabBlock(type: "steps", steps: ["a long way for a desktop"], phone: TabBlockPhone(steps: ["Open it", "Scan"])),
                 TabBlock(type: "hologram")],
        actions: [TabAction(id: "show", title: "Show", confirm: "Show Bob's password?"),
                  TabAction(id: "delete", title: "Delete", style: .destructive)],
        edit: TabAction(id: "edit", title: "Edit", form: "edit"))
    private var page: TabPage { Self.page }

    /// A tab with everything a tab can have.
    static let tab = TabDocument(title: "Alice's things", sections: [
        TabSection(id: "today", title: "Today", footer: "On a desktop", rows: [
            TabRow(id: "pills", title: "Дать коту таблетку", subtitle: "every day · until Friday", detail: "21:05", emoji: "💊",
                   badge: TabBadge(text: "late", tone: .danger), people: [TabPerson(id: "per_bob", name: "Bob")], page: true),
            TabRow(id: "file", title: "Invoice 4417", url: "https://files.example.com/FAKE"),
            TabRow(id: "pc", title: "Alice's laptop", actions: [TabAction(id: "wake", title: "Wake it up"),
                                                                 TabAction(id: "off", title: "Switch it off")]),
        ], phone: TabSectionPhone(footer: "On a phone")),
        TabSection(id: "logins", title: "Logins", rows: (0..<9).map { TabRow(id: "l\($0)", title: "Login \($0)") }, preview: 3,
                   search: .placeholder("Find a login")),
        TabSection(id: "log", title: "Log", footer: "Kept for a day", rows: (0..<40).map {
            TabRow(id: "e\($0)", title: "Event", lead: .symbol("done", tone: .success))
        }),
        TabSection(id: "below", title: "Below the screen", rows: [TabRow(id: "b", title: "Nobody sees it")]),
    ], actions: [TabAction(id: "add", title: "Add a thing", form: "add", icon: "plus"),
                 TabAction(id: "more", title: "More of it", icon: "of_a_newer_hub")],
       attention: TabAttention(title: "Type FAKE-1234", subtitle: "Bob asks", tone: .danger,
                               action: TabAction(id: "allow", title: "Allow Bob")))

    /// Every text of an encoded value.
    private static func strings(_ value: Any) -> [String] {
        if let object = value as? [String: Any] { return object.values.flatMap(strings) }
        if let list = value as? [Any] { return list.flatMap(strings) }
        return (value as? String).map { [$0] } ?? []
    }

    @Test func aShapeHoldsNoWords() throws {
        var s = HubSnapshot(origin: HubOrigin("https://hub.example.org")!, personID: "per_alice")
        s.setTab("x", language: "en", Self.tab)
        s.setTab("x", language: "en", nil)
        s.setPageShape("x", section: "logins", page.shape)
        #expect(s.tab("x", language: "en") == nil && s.tabShape("x") != nil, "the shape outlives the document")
        #expect(s.pageShapes?["x"]?.keys.contains("logins") == false, "a section's id is the module's word: only its hash")
        let file = try #require(try JSONSerialization.jsonObject(with: HubJSON.encoder().encode(s)) as? [String: Any])
        // The contract's own names of kinds and icons, and the numbers that are the ids.
        let names: Set<String> = ["facts", "text", "people", "qr", "steps", "destructive", "warning", "danger", "neutral",
                                  "list", "done", "plus", "more.0", "more.1"]
        for key in ["tabShapes", "pageShapes"] {
            let texts = Self.strings(try #require(file[key]))
            #expect(texts.count > 10)
            for text in texts where !names.contains(text) && Int(text) == nil {
                let rest = text.filter { !"xн \u{4E00}·\n".contains($0) }
                #expect(rest.isEmpty, "«\(text)» in \(key)")
                // Nor how long its words were.
                #expect(text.split(whereSeparator: { " ·\n".contains($0) }).allSatisfy { $0.count <= 6 }, "«\(text)» in \(key)")
            }
        }
        #expect(try HubJSON.decoder().decode(HubSnapshot.self, from: HubJSON.encoder().encode(s)) == s)
    }

    @Test func whoMayNotSeeATabKeepsNoShapeOfIt() {
        var s = HubSnapshot(origin: HubOrigin("https://hub.example.org")!, personID: "per_alice")
        for module in ["x", "y"] {
            s.setTab(module, language: "en", Self.tab)
            s.setPageShape(module, section: "logins", page.shape)
        }
        s.forgetTabs("x")
        #expect(s.tabShape("x") == nil && s.pageShapes?["x"] == nil)
        #expect(s.tabShape("y") != nil && s.pageShapes?["y"] != nil)
    }

    @Test func theTabsShapeTakesItsRoom() throws {
        let shape = Self.tab.shape
        #expect(shape.title == nil, "the title in the bars is the tab's label")
        #expect(shape.sections.count == 3, "nothing below the screen's end")
        #expect(shape.sections.map(\.rows.count) == [3, 3 + 2, 6], "twelve rows, and two for «Show all» to hide")
        #expect(shape.sections.map { $0.previewRows?.count } == [nil, 3, nil])
        let today = shape.sections[0].rows
        #expect(shape.sections[0].footer?.count == "On a phone".count, "the phone's footer")
        #expect(today[0].title.count == "Дать коту таблетку".count)
        #expect(today[0].subtitle == "xxxxx xxx · xxxxx xxxxxx", "it breaks at the same dots")
        #expect(today[0].emoji != nil && today[0].detail?.count == 5 && today[0].people.count == 1)
        #expect(today[1].linkHeld && today[1].url == nil, "the room of the link's glyph")
        #expect(today[2].actions.count == 1 && today[2].actions[0].held, "the room of the «⋯»")
        #expect(shape.sections[1].search == .on)
        #expect(shape.sections[2].footer == nil, "cut by the screen's end")
        #expect(shape.sections[2].rows[0].lead?.drawable != nil)
        #expect(shape.actions.map { $0.icon != nil } == [true, false] && shape.actions.allSatisfy(\.held))
        #expect(shape.attention?.isPlaceholder == true && shape.attention?.tone == .danger)
        #expect(TabDocument(sections: [TabSection(id: "s", rows: [])], empty: TabEmpty(title: "Nothing")).shape.isEmpty)
    }

    @Test func thePagesShapeHasItsButtonsCardsAndLines() {
        let shape = page.shape
        #expect(shape.emoji != nil && shape.subtitle?.count == page.subtitle?.count && shape.badge != nil && shape.edit != nil)
        #expect(shape.blocks.map(\.type) == ["facts", "text", "people", "qr", "steps"], "what the app does not draw has no bars")
        #expect(shape.blocks[0].facts.map(\.mono) == [false, true])
        #expect(shape.blocks[0].facts[1].value == StandIn.code && shape.blocks[3].text == StandIn.code
            && shape.blocks[3].caption == StandIn.code, "not even how long a key or a code is")
        #expect(shape.blocks[1].text == "xxxxx xxxx\nxxxxxx")
        #expect(shape.blocks[4].steps.count == 2, "the phone's steps")
        #expect(shape.actions.map(\.style) == [.default, .destructive] && shape.actions.allSatisfy { $0.held && $0.confirm == nil })
    }

    @Test func aDocumentLooksTheSameWhenOnlyItsLinksAreNew() {
        var fresh = Self.tab
        fresh.sections[0].rows[1].url = "https://files.example.com/another"
        fresh.refreshAfter = 60
        #expect(fresh.looksLike(Self.tab))
        fresh.sections[0].rows[1].title = "Invoice 4418"
        #expect(!fresh.looksLike(Self.tab))
        var card = Self.tab
        card.attention?.title = "Type FAKE-5678"
        #expect(!card.looksLike(Self.tab), "the card's words are seen")
    }

    @Test func wordsKeepTheSignatureAndStructureChangesIt() {
        var words = page
        words.subtitle = "other.example.com"
        words.blocks[0].facts[0].value = "b"
        words.title = "changed"
        #expect(words.structure == page.structure)
        var fact = page
        fact.blocks[0].facts.insert(TabFact(label: "Next", value: "yes"), at: 0)
        #expect(fact.structure != page.structure)
        var button = page
        button.actions.remove(at: 1)
        #expect(button.structure != page.structure)
        var badge = page
        badge.badge = nil
        #expect(badge.structure != page.structure)
    }
}
