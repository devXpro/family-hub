import Foundation
import Security

/// SealingKey is a published SealKey that passed every check of Sealed.importKey, as a Security.framework key to
/// encrypt to.
struct SealingKey {
    let kid: String
    let secKey: SecKey
}

extension Sealed {
    /// The contents of the OID rsaEncryption, 1.2.840.113549.1.1.1 (RFC 8017 §A.1), the algorithm of the SPKI.
    static let rsaEncryptionOID: [UInt8] = [0x2A, 0x86, 0x48, 0x86, 0xF7, 0x0D, 0x01, 0x01, 0x01]

    /// importKey checks a published key as pkg/contract/sealed.CheckKey and the web's importSealKey do (the algorithm,
    /// the key id, an SPKI of RSA 3072 with e = 65537) and makes it a key to encrypt to. Anything else is `key`: the
    /// app must not encrypt to it.
    static func importKey(_ key: SealKey?) throws(SealError) -> SealingKey {
        guard let key, key.alg.utf8.elementsEqual(alg.utf8), isKID(key.kid),
              let der = spkiDER(key.spki), let rsaPublicKey = rsaPublicKey(fromSPKI: der)
        else { throw .key }
        let attributes = [
            kSecAttrKeyType as String: kSecAttrKeyTypeRSA,
            kSecAttrKeyClass as String: kSecAttrKeyClassPublic,
        ] as CFDictionary
        // Security must hold the key that was checked: its size, raw RSA, and the same RSAPublicKey written back.
        guard let secKey = SecKeyCreateWithData(Data(rsaPublicKey) as CFData, attributes, nil),
              SecKeyGetBlockSize(secKey) == modulusBytes,
              SecKeyIsAlgorithmSupported(secKey, .encrypt, .rsaEncryptionRaw),
              let written = SecKeyCopyExternalRepresentation(secKey, nil) as Data?,
              written.elementsEqual(rsaPublicKey)
        else { throw .key }
        return SealingKey(kid: key.kid, secKey: secKey)
    }

    /// isKID: 1-64 characters of [A-Za-z0-9_-], the hub's and the web's ^[A-Za-z0-9_-]{1,64}$, checked byte by byte.
    static func isKID(_ kid: String) -> Bool {
        (1 ... 64).contains(kid.utf8.count) && kid.utf8.allSatisfy { byte in
            switch byte {
            case UInt8(ascii: "A") ... UInt8(ascii: "Z"), UInt8(ascii: "a") ... UInt8(ascii: "z"),
                 UInt8(ascii: "0") ... UInt8(ascii: "9"), UInt8(ascii: "_"), UInt8(ascii: "-"):
                true
            default:
                false
            }
        }
    }

    /// spkiDER decodes SealKey.spki: standard base64 with padding. Line breaks (\r, \n) are skipped, as Go's
    /// base64.StdEncoding skips them (the hub checks every key with it); the rest must be the canonical encoding of the
    /// bytes it gives.
    static func spkiDER(_ spki: String) -> [UInt8]? {
        let text = String(decoding: spki.utf8.filter { $0 != 0x0D && $0 != 0x0A }, as: UTF8.self)
        guard let der = Data(base64Encoded: text), der.base64EncodedString() == text else { return nil }
        return [UInt8](der)
    }

    /// rsaPublicKey gives the PKCS #1 RSAPublicKey inside a SubjectPublicKeyInfo (RFC 5280 §4.1.2.7, RFC 3279 §2.3.1),
    /// the form SecKeyCreateWithData takes, if der is exactly
    ///
    ///     SEQUENCE { SEQUENCE { OID rsaEncryption, NULL }, BIT STRING { 0 unused bits, SEQUENCE { n, e } } }
    ///
    /// in DER, with n a modulus of exactly 3072 bits, odd, and e = 65537, both minimal positive INTEGERs, and nothing
    /// else anywhere. It gives nil for anything else.
    static func rsaPublicKey(fromSPKI der: [UInt8]) -> ArraySlice<UInt8>? {
        var whole = DERReader(der)
        guard let info = whole.read(DERTag.sequence), whole.isAtEnd else { return nil }

        var spki = DERReader(info)
        guard let algorithm = spki.read(DERTag.sequence), let bitString = spki.read(DERTag.bitString), spki.isAtEnd
        else { return nil }

        var algorithmIdentifier = DERReader(algorithm)
        guard let oid = algorithmIdentifier.read(DERTag.objectIdentifier), oid.elementsEqual(rsaEncryptionOID),
              let parameters = algorithmIdentifier.read(DERTag.null), parameters.isEmpty, algorithmIdentifier.isAtEnd
        else { return nil }

        // The first byte of a BIT STRING counts the unused bits of its last byte.
        guard bitString.first == 0 else { return nil }
        let rsaPublicKey = bitString.dropFirst()

        var key = DERReader(rsaPublicKey)
        guard let integers = key.read(DERTag.sequence), key.isAtEnd else { return nil }
        var fields = DERReader(integers)
        guard let n = fields.read(DERTag.integer), let e = fields.read(DERTag.integer), fields.isAtEnd
        else { return nil }

        // A positive 3072-bit n in minimal DER is 0x00 (as its top bit is set), then 384 bytes, the first with its top
        // bit set. It is odd, as every RSA modulus is (Go's rsa.EncryptOAEP refuses an even one too).
        guard n.count == modulusBytes + 1, n.first == 0x00, n[n.startIndex + 1] >= 0x80,
              let last = n.last, last & 1 == 1
        else { return nil }
        // e = 65537 in minimal DER.
        guard e.elementsEqual([0x01, 0x00, 0x01]) else { return nil }
        return rsaPublicKey
    }
}
