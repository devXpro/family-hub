import Foundation
@testable import HubKit
import Testing

/// «Screen = one frame»: blocks, facts and steps keep their identity across reads.
@Suite("Tabs: stable keys")
struct StableKeysTests {
    @Test func keysUseTheBaseAndAnOrdinal() {
        let keys = StableKeys.keyed(["a", "b", "a"]) { $0 }.map(\.id)
        #expect(keys == ["a#0", "b#0", "a#1"])
    }

    @Test func anInsertedFactKeepsTheOthersKeys() {
        let before = TabBlock(type: "facts", facts: [TabFact(label: "User", value: "a"), TabFact(label: "Host", value: "h")])
        let after = TabBlock(type: "facts", facts: [TabFact(label: "Next", value: "yes"), TabFact(label: "User", value: "b"),
                                                    TabFact(label: "Host", value: "h")])
        let old = Dictionary(uniqueKeysWithValues: before.keyedFacts.map { ($0.id, $0.item.label) })
        for fact in after.keyedFacts where fact.item.label != "Next" {
            #expect(old[fact.id] == fact.item.label)
        }
    }

    @Test func blocksAreKeyedByKindAndTitle() {
        let blocks = [TabBlock(type: "text", text: "x"), TabBlock(type: "facts", title: "Login"),
                      TabBlock(type: "text", text: "y")]
        #expect(TabBlock.keyed(blocks).map(\.id) == ["text##0", "facts#Login#0", "text##1"])
        #expect(TabBlock.keyed(blocks).map(\.index) == [0, 1, 2])
    }
}
