import Testing
@testable import FamilyHub

/// What the compact pairing shows beyond the app's own question (FX-D 1): the module's title only when it says
/// something else.
@Suite("Compact pairing: the module's title")
struct CompactPairingTests {
    @Test func aTitleThatRepeatsTheQuestionIsLeftOut() {
        #expect(!CompactPairing.showsTitle("Connect macbook-pro?", question: "Connect “macbook-pro”?"))
        #expect(!CompactPairing.showsTitle("Подключить macbook-pro?", question: "Подключить «macbook-pro»?"))
        #expect(!CompactPairing.showsTitle("  CONNECT 'Macbook-Pro'?  ", question: "Connect “macbook-pro”?"))
        #expect(!CompactPairing.showsTitle("Connect \"macbook-pro\"?", question: "Connect “macbook-pro”?"))
        #expect(!CompactPairing.showsTitle("", question: "Connect “macbook-pro”?"))
    }

    @Test func aTitleThatSaysSomethingElseShows() {
        #expect(CompactPairing.showsTitle("Pair a Mac", question: "Connect “macbook-pro”?"))
        #expect(CompactPairing.showsTitle("Connect macbook-pro to Passwords?", question: "Connect “macbook-pro”?"))
    }
}
