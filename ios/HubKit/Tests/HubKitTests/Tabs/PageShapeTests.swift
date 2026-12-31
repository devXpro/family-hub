import Foundation
@testable import HubKit
import Testing

/// «Screen = one frame»: the skeleton's shape and the signature that tells words from structure.
@Suite("Tabs: page shape and structure")
struct PageShapeTests {
    private let page = TabPage(title: "example.com", subtitle: "www.example.com",
                               blocks: [TabBlock(type: "facts", title: "Login", facts: [TabFact(label: "User", value: "a"),
                                                                                        TabFact(label: "Host", value: "h")]),
                                        TabBlock(type: "text", text: "note")],
                               actions: [TabAction(id: "show", title: "Show"), TabAction(id: "next", title: "Use next"),
                                         TabAction(id: "delete", title: "Delete", style: .destructive)],
                               edit: TabAction(id: "edit", title: "Edit", form: "edit"))

    @Test func theShapeCountsButtonsCardsAndLines() {
        let shape = PageShape(page)
        #expect(shape.hasSubtitle && shape.plainButtons == 2 && shape.destructive == 1 && shape.editTitle == "Edit")
        #expect(shape.blocks == [.init(kind: "facts", titled: true, lines: 2), .init(kind: "text", titled: false, lines: 2)])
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
        badge.badge = TabBadge(text: "new", tone: .accent)
        #expect(badge.structure != page.structure)
    }
}
