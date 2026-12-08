/// DERReader reads the elements of a DER (X.690) encoding one after another, strictly: one-byte tags, definite lengths
/// in their shortest form, and nothing read past the end. It is just enough for a sealing key's SPKI.
struct DERReader {
    private let bytes: ArraySlice<UInt8>
    private var position: Int

    init(_ bytes: ArraySlice<UInt8>) {
        self.bytes = bytes
        position = bytes.startIndex
    }

    init(_ bytes: [UInt8]) {
        self.init(bytes[...])
    }

    /// isAtEnd: every byte was read. A structure that ends with bytes left over is not the one expected.
    var isAtEnd: Bool {
        position == bytes.endIndex
    }

    /// read takes the next element, which must carry tag, and gives its contents. It gives nil, and moves on by
    /// nothing, if the element is not there, has another tag or is not DER.
    mutating func read(_ tag: UInt8) -> ArraySlice<UInt8>? {
        var at = position
        guard at < bytes.endIndex, bytes[at] == tag else { return nil }
        at += 1
        guard at < bytes.endIndex else { return nil }
        var length = Int(bytes[at])
        at += 1
        if length >= 0x80 {
            // The long form: 0x80 + the count of the length's bytes. 0x80 alone is BER's indefinite length, and more
            // than two bytes (64 KiB) is far more than any key here. DER writes no leading zero byte.
            let count = length & 0x7F
            guard (1 ... 2).contains(count), bytes.endIndex - at >= count, bytes[at] != 0 else { return nil }
            length = 0
            for _ in 0 ..< count {
                length = length << 8 | Int(bytes[at])
                at += 1
            }
            guard length >= 0x80 else { return nil } // DER writes a length under 128 in the short form
        }
        guard bytes.endIndex - at >= length else { return nil }
        position = at + length
        return bytes[at ..< at + length]
    }
}

/// DER tags of the universal class used here.
enum DERTag {
    static let integer: UInt8 = 0x02
    static let bitString: UInt8 = 0x03
    static let null: UInt8 = 0x05
    static let objectIdentifier: UInt8 = 0x06
    static let sequence: UInt8 = 0x30
}
