import CryptoKit
import Foundation

// The formats of confirmations (docs/CONTRACT.md "Formats", Go's pkg/contract/confirm), byte for byte: keys are P-256
// points in X9.63 (65 bytes), signatures ECDSA P-256 over SHA-256 as r ‖ s (64 bytes), both base64url without padding;
// every signed message and every HPKE info is a Tuple; encryption is HPKE base mode, DHKEM(P-256, HKDF-SHA256),
// HKDF-SHA256, AES-256-GCM, single-shot with an empty aad, the ciphertext being the encapsulated key and the AEAD
// output. `docs/snippets/confirm-vector.json` (Go's) and `pkg/contract/confirm/testdata/swift-vector.json` (this
// code's) prove that both sides agree.

/// Why a format did not hold.
public enum ConfirmFormatError: Error, Sendable, Hashable {
    /// Not an uncompressed P-256 public key.
    case key
    /// A signature that does not verify, or is not 64 bytes.
    case signature
    /// Not of the expected form (a prefix, a key id, base64url, a size, a JSON shape).
    case format
    /// Sealed to another key than the one at hand.
    case unknownKey
    /// Does not open with this key and binding.
    case open
    /// The plaintext is larger than the format allows (an envelope: the phone's `failed`/`too_large`).
    case tooLarge
}

/// The encodings and building blocks every confirmation format shares.
public enum ConfirmFormat {
    /// An uncompressed P-256 point.
    public static let keyLength = 65
    /// r ‖ s.
    public static let signatureLength = 64
    /// The ciphersuite: DHKEM(P-256, HKDF-SHA256) `0x0010`, HKDF-SHA256 `0x0001`, AES-256-GCM `0x0002`.
    public static let suite = HPKE.Ciphersuite.P256_SHA256_AES_GCM_256
    /// The encapsulated key of DHKEM(P-256).
    static let encLength = 65
    /// The AES-GCM tag.
    static let tagLength = 16
    /// How far in the future a receiver's short-lived key may expire when the phone uses it (Go's
    /// `MaxReceiverKeyLife`).
    public static let maxReceiverKeyLife: TimeInterval = 3600

    /// The labels of the tuples: the first field of each.
    public enum Label {
        public static let deviceKeys = "fh-device-keys/v1"
        public static let receiverKey = "fh-receiver-key/v1"
        public static let deviceSeal = "fh-dsealed/v1"
        public static let bundleSig = "fh-dsealed-sig/v1"
        public static let request = "fh-confirm/v1"
        public static let decision = "fh-confirm-decision/v1"
        /// The decision on an item with a mint: it also covers the bundle the phone made.
        public static let decisionV2 = "fh-confirm-decision/v2"
        public static let envelope = "fh-envelope/v1"
        public static let envelopeSig = "fh-envelope-sig/v1"
    }

    // MARK: Encodings

    /// base64url without padding: every key, signature, hash and ciphertext.
    public static func encode(_ data: Data) -> String { WebAuthnWire.base64URL(data) }

    /// Reverses `encode` strictly, as Go's `RawURLEncoding.Strict()`: no padding, no other characters, no stray bits.
    public static func decode(_ text: String) -> Data? {
        let n = text.utf8.count
        guard n % 4 != 1, text.utf8.allSatisfy(LinkASCII.isBase64URL) else { return nil }
        var standard = String(text.map { $0 == "-" ? "+" : $0 == "_" ? "/" : $0 })
        standard += String(repeating: "=", count: (4 - n % 4) % 4)
        guard let data = Data(base64Encoded: standard), encode(data) == text else { return nil }
        return data
    }

    /// A Tuple: each field as its length (4 bytes, big endian) and its bytes.
    public static func tuple(_ fields: [Data]) -> Data {
        var out = Data(capacity: fields.reduce(0) { $0 + 4 + $1.count })
        for f in fields {
            let n = UInt32(f.count)
            out.append(contentsOf: [UInt8(n >> 24), UInt8((n >> 16) & 0xff), UInt8((n >> 8) & 0xff), UInt8(n & 0xff)])
            out.append(f)
        }
        return out
    }

    /// A Tuple of strings, each as its UTF-8.
    public static func tuple(_ fields: [String]) -> Data { tuple(fields.map { Data($0.utf8) }) }

    /// A number as a field: decimal ASCII.
    static func number(_ n: Int64) -> String { String(n) }

    /// Keys in byte order, as Go's `slices.Sorted(maps.Keys(m))`.
    static func sortedKeys(_ map: [String: String]) -> [String] {
        map.keys.sorted { $0.utf8.lexicographicallyPrecedes($1.utf8) }
    }

    // MARK: Keys

    /// A public key of the wire: an uncompressed point on P-256.
    public static func decodeKey(_ text: String) throws(ConfirmFormatError) -> Data {
        guard let raw = decode(text), raw.count == keyLength, raw.first == 0x04,
              (try? P256.Signing.PublicKey(x963Representation: raw)) != nil
        else { throw .key }
        return raw
    }

    /// A key's id: base64url of the first 16 bytes of the SHA-256 of its 65 bytes (22 characters).
    public static func kid(_ key: Data) -> String {
        encode(Data(SHA256.hash(data: key).prefix(16)))
    }

    /// What a person compares: the first 10 bytes of the SHA-256 of the key in base32 (RFC 4648, A–Z and 2–7), four
    /// groups of four, e.g. `YWKM KTLR HZN7 PWC2`.
    public static func fingerprint(_ key: Data) -> String {
        let s = base32(Data(SHA256.hash(data: key).prefix(10)))
        let c = Array(s)
        return [0, 4, 8, 12].map { String(c[$0..<$0 + 4]) }.joined(separator: " ")
    }

    /// RFC 4648 base32 without padding.
    static func base32(_ data: Data) -> String {
        let alphabet = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567")
        var out = ""
        var buffer = 0
        var bits = 0
        for byte in data {
            buffer = (buffer << 8) | Int(byte)
            bits += 8
            while bits >= 5 {
                out.append(alphabet[(buffer >> (bits - 5)) & 31])
                bits -= 5
            }
        }
        if bits > 0 { out.append(alphabet[(buffer << (5 - bits)) & 31]) }
        return out
    }

    /// Checks `signature` (r ‖ s) over `message` with the ECDSA P-256 key `key` (65 bytes).
    public static func verify(key: Data, message: Data, signature: Data) throws(ConfirmFormatError) {
        guard let pub = try? P256.Signing.PublicKey(x963Representation: key) else { throw .key }
        guard signature.count == signatureLength,
              let sig = try? P256.Signing.ECDSASignature(rawRepresentation: signature),
              pub.isValidSignature(sig, for: message)
        else { throw .signature }
    }

    // MARK: Sealing

    /// Zero bytes up to the next multiple of `block` (none when it is one already; at least one block).
    static func pad(_ plain: Data, block: Int) -> Data {
        let n = max(block, (plain.count + block - 1) / block * block)
        return plain + Data(count: n - plain.count)
    }

    /// The bytes without the trailing zero bytes `pad` added.
    static func unpad(_ padded: Data) -> Data {
        var end = padded.endIndex
        while end > padded.startIndex, padded[padded.index(before: end)] == 0 { end = padded.index(before: end) }
        return Data(padded[padded.startIndex..<end])
    }

    /// Seals `plain` to the P-256 key agreement key `key` (65 bytes) with `info`: enc ‖ AEAD output.
    static func seal(to key: Data, info: Data, plain: Data) throws(ConfirmFormatError) -> Data {
        guard let pub = try? P256.KeyAgreement.PublicKey(x963Representation: key) else { throw .key }
        do {
            var sender = try HPKE.Sender(recipientKey: pub, ciphersuite: suite, info: info)
            let sealed = try sender.seal(plain)
            return sender.encapsulatedKey + sealed
        } catch {
            throw .format
        }
    }

    /// Opens `ciphertext` (enc ‖ AEAD output) with a key agreement private key and `info`; a Secure Enclave key
    /// works as a software one.
    static func open<K: HPKEDiffieHellmanPrivateKey>(_ ciphertext: Data, with key: K,
                                                     info: Data) throws(ConfirmFormatError) -> Data {
        guard ciphertext.count > encLength + tagLength else { throw .format }
        let enc = Data(ciphertext.prefix(encLength))
        do {
            var recipient = try HPKE.Recipient(privateKey: key, ciphersuite: suite, info: info, encapsulatedKey: enc)
            return try recipient.open(Data(ciphertext.dropFirst(encLength)))
        } catch {
            throw .open
        }
    }

    /// Splits `<prefix><kid>.<base64url>` into its key id and decoded payload; `maxLength` bounds the whole string.
    static func cut(_ value: String, prefix: String, maxLength: Int) throws(ConfirmFormatError) -> (kid: String, payload: Data) {
        guard value.hasPrefix(prefix), value.utf8.count <= maxLength else { throw .format }
        let rest = value.dropFirst(prefix.count)
        guard let dot = rest.firstIndex(of: ".") else { throw .format }
        let kid = String(rest[rest.startIndex..<dot])
        guard kid.utf8.count == 22, decode(kid)?.count == 16,
              let payload = decode(String(rest[rest.index(after: dot)...]))
        else { throw .format }
        return (kid, payload)
    }

    /// Overwrites a buffer that held a plaintext.
    static func wipe(_ data: inout Data) {
        data.resetBytes(in: data.startIndex..<data.endIndex)
        data = Data()
    }
}
