@testable import HubKit
import Testing

// DERReader, the strict DER behind the key checks: each rule of a length on its own.

@Suite("Sealed: DER")
struct DERReaderTests {
    /// element is an OCTET STRING (tag 0x04) of count bytes with its length written as header says.
    private func element(_ header: [UInt8], count: Int) -> [UInt8] {
        [0x04] + header + [UInt8](repeating: 0xAB, count: count)
    }

    @Test func readsTheShortAndTheShortestLongForms() {
        for (header, count) in [([UInt8(0x00)], 0), ([0x7F], 127), ([0x81, 0x80], 128), ([0x81, 0xFF], 255),
                                ([0x82, 0x01, 0x00], 256), ([0x82, 0x01, 0xA2], 418)] {
            var reader = DERReader(element(header, count: count))
            #expect(reader.read(0x04)?.count == count, "\(header)")
            #expect(reader.isAtEnd)
        }
    }

    @Test func refusesEveryOtherLength() {
        let refused: [(String, [UInt8])] = [
            ("the long form for a length under 128", element([0x81, 0x7F], count: 127)),
            ("a leading zero byte in a long form", element([0x82, 0x00, 0x90], count: 144)),
            ("a leading zero byte for a length under 128", element([0x82, 0x00, 0x05], count: 5)),
            ("the indefinite length", element([0x80], count: 3) + [0x00, 0x00]),
            ("three length bytes", element([0x83, 0x01, 0x00, 0x00], count: 65536)),
            ("a length past the end", element([0x05], count: 4)),
            ("a long form cut short", [0x04, 0x82, 0x01]),
            ("no length", [0x04]),
            ("nothing", []),
        ]
        for (why, bytes) in refused {
            var reader = DERReader(bytes)
            #expect(reader.read(0x04) == nil, "\(why)")
        }
    }

    @Test func movesOnOnlyPastAnElementItRead() {
        var reader = DERReader([0x05, 0x00, 0x04, 0x01, 0x2A])
        #expect(reader.read(0x04) == nil, "another tag")
        #expect(reader.read(0x05)?.isEmpty == true)
        #expect(!reader.isAtEnd)
        #expect(reader.read(0x04).map(Array.init) == [0x2A])
        #expect(reader.isAtEnd)
        #expect(reader.read(0x04) == nil)
    }

    @Test func readsAPartOfALargerBuffer() {
        let bytes: [UInt8] = [0xFF, 0x30, 0x03, 0x02, 0x01, 0x07, 0xFF]
        var outer = DERReader(bytes[1 ..< 6])
        let contents = outer.read(0x30)
        #expect(outer.isAtEnd)
        var inner = DERReader(contents ?? [])
        #expect(inner.read(0x02).map(Array.init) == [0x07])
        #expect(inner.isAtEnd)
    }
}
