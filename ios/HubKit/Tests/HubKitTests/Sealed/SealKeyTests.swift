import CryptoKit
import Foundation
@testable import HubKit
import Testing

// The checks of a published key: those of the web's importSealKey and Go's sealed.CheckKey (the algorithm, the key id,
// an SPKI of RSA 3072 with e = 65537), with the SPKI's DER read strictly. Every refused key is `key`, from importKey
// and from seal alike: the app sends nothing to it.

@Suite("Sealed: keys")
struct SealKeyTests {
    let to = SealTarget(module: "notes", account: "acc_1", person: "per_1", field: "password")

    @Test func takesTheTestKeyForEncryption() throws {
        let key = try TestKey.load()
        let sealing = try Sealed.importKey(key.sealKey)
        #expect(sealing.kid == "test-only-key-1")
        #expect(SecKeyGetBlockSize(sealing.secKey) == 384)
    }

    @Test(arguments: ["a", "Z", "0", "_", "-", "AZaz09_-", String(repeating: "k", count: 64)])
    func takesEveryKeyIdOfTheAlphabetUpTo64Characters(kid: String) throws {
        let key = try TestKey.load()
        let value = try Sealed.seal("x", to: SealKey(kid: kid, alg: Sealed.alg, spki: key.spki), for: to)
        #expect(value.hasPrefix("sealed.v1.\(kid)."))
    }

    @Test func takesAnSPKIBrokenIntoLinesAsGoAndTheHubDo() throws {
        let key = try TestKey.load()
        let spki = Array(key.spki)
        let lines64 = stride(from: 0, to: spki.count, by: 64).map { String(spki[$0 ..< min($0 + 64, spki.count)]) }
        let lines76 = stride(from: 0, to: spki.count, by: 76).map { String(spki[$0 ..< min($0 + 76, spki.count)]) }
        for wrapped in [lines64.joined(separator: "\n"), lines76.joined(separator: "\r\n") + "\r\n", key.spki + "\n"] {
            let sealing = try Sealed.importKey(SealKey(kid: key.kid, alg: Sealed.alg, spki: wrapped))
            #expect(sealing.kid == key.kid)
        }
    }

    @Test func refusesEveryOtherAlgorithmOrKeyId() throws {
        let good = try TestKey.load().sealKey
        var bad: [(String, SealKey?)] = [("no key", nil)]
        for alg in ["RSA-OAEP", "rsa-oaep-256", "RSA-OAEP-256 ", " RSA-OAEP-256", "RSA-OAEP-384", "RSA1_5", ""] {
            bad.append(("alg \(alg.debugDescription)", SealKey(kid: good.kid, alg: alg, spki: good.spki)))
        }
        let kids = [
            "", "k 1", "k|d", "k.1", "k/1", "k+1", "k=", "kid\n", "\tkid", String(repeating: "k", count: 65), "ключ",
            "\u{212A}id", // KELVIN SIGN, canonically equivalent to K
            "k\u{0301}", "k\u{0}",
        ]
        for kid in kids {
            bad.append(("kid \(kid.debugDescription)", SealKey(kid: kid, alg: good.alg, spki: good.spki)))
        }
        for (why, key) in bad {
            try expectRefused(key, why)
        }
    }

    @Test func refusesAnSPKIThatIsNotCanonicalStandardBase64() throws {
        let good = try TestKey.load().sealKey
        #expect(good.spki.hasSuffix("=") && !good.spki.hasSuffix("=="), "an SPKI of 422 bytes ends with one =")
        // The character before the padding carries 2 unused bits, which canonical base64 leaves at zero.
        let alphabet = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/")
        var chars = Array(good.spki)
        let last = chars.count - 2
        let index = try #require(alphabet.firstIndex(of: chars[last]))
        #expect(index & 0b11 == 0)
        chars[last] = alphabet[index | 1]
        let spkis = [
            ("not base64", "not base64!"),
            ("empty", ""),
            ("without its padding", String(good.spki.dropLast())),
            ("with more padding", good.spki + "=="),
            ("with nonzero unused bits", String(chars)),
            ("with a space", " " + good.spki),
            ("with a tab", good.spki + "\t"),
            ("in the URL alphabet", good.spki.replacing("+", with: "-").replacing("/", with: "_")),
            ("the base64 of text", Data("just text".utf8).base64EncodedString()),
        ]
        #expect(good.spki.contains("+") || good.spki.contains("/"), "the URL alphabet case changes something")
        for (why, spki) in spkis {
            try expectRefused(SealKey(kid: good.kid, alg: good.alg, spki: spki), "SPKI \(why)")
        }
    }

    @Test func refusesEveryDERButTheSPKIOfAnRSA3072KeyWithE65537() throws {
        let good = try TestKey.load().sealKey
        let der = try #require(Sealed.spkiDER(good.spki))
        let rsaPublicKey = try #require(Sealed.rsaPublicKey(fromSPKI: der))
        var key = DERReader(rsaPublicKey)
        let fieldsOfKey = key.read(DERTag.sequence)
        var integers = try DERReader(#require(fieldsOfKey))
        let modulusInteger = integers.read(DERTag.integer)
        let exponentInteger = integers.read(DERTag.integer)
        let n = try Array(#require(modulusInteger))
        let e = try Array(#require(exponentInteger))
        // The builder writes the test key back byte for byte, so each case below differs from it in one thing only.
        #expect(DERBuilder.spki(key: DERBuilder.rsaPublicKey(n: n, e: e)) == der)
        #expect(n.count == 385 && n[0] == 0 && n[1] >= 0x80 && e == [1, 0, 1])

        let oid = DERBuilder.element(DERTag.objectIdentifier, Sealed.rsaEncryptionOID)
        let null: [UInt8] = [0x05, 0x00]
        let algorithm = oid + null // the contents of the AlgorithmIdentifier
        let pss = DERBuilder.element(DERTag.objectIdentifier, [0x2A, 0x86, 0x48, 0x86, 0xF7, 0x0D, 0x01, 0x01, 0x0A])
        let modulus = Array(n.dropFirst())
        var even = n
        even[even.count - 1] &= 0xFE
        let p256 = P256.KeyAgreement.PrivateKey().publicKey.derRepresentation
        let rsa2048 = try #require(Sealed.spkiDER(freshKey(bits: 2048).sealKey.spki))

        func sequence(_ contents: [UInt8]) -> [UInt8] {
            DERBuilder.element(DERTag.sequence, contents)
        }
        func integer(_ contents: [UInt8]) -> [UInt8] {
            DERBuilder.element(DERTag.integer, contents)
        }
        /// spki is the test key's SPKI with the parts given instead of its own.
        func spki(algorithm: [UInt8] = DERBuilder.rsaEncryption, unusedBits: UInt8 = 0, n otherN: [UInt8]? = nil,
                  e otherE: [UInt8]? = nil) -> [UInt8]
        {
            let key = DERBuilder.rsaPublicKey(n: otherN ?? n, e: otherE ?? e)
            return DERBuilder.spki(algorithm: algorithm, unusedBits: unusedBits, key: key)
        }

        let cases: [(String, [UInt8])] = [
            ("a byte after the SPKI", der + [0x00]),
            ("the SPKI cut short", Array(der.dropLast())),
            ("nothing", []),
            ("a length in the long form under 128", spki(algorithm: [DERTag.sequence, 0x81, 0x0D] + algorithm)),
            ("a length with a leading zero byte", spki(algorithm: [DERTag.sequence, 0x82, 0x00, 0x0D] + algorithm)),
            ("an indefinite length", spki(algorithm: [DERTag.sequence, 0x80] + algorithm + [0x00, 0x00])),
            ("a length past the end", [DERTag.sequence, 0x82, 0x01, 0xA3] + der.dropFirst(4)),
            ("a 3-byte length", [DERTag.sequence, 0x83, 0x00, 0x01, 0xA2] + der.dropFirst(4)),
            ("unused bits in the BIT STRING", spki(unusedBits: 1)),
            ("the RSASSA-PSS algorithm", spki(algorithm: sequence(pss + null))),
            ("no parameters", spki(algorithm: sequence(oid))),
            ("parameters that are not NULL", spki(algorithm: sequence(oid + [0x04, 0x00]))),
            ("a NULL with contents", spki(algorithm: sequence(oid + [0x05, 0x01, 0x00]))),
            ("more after the parameters", spki(algorithm: sequence(algorithm + null))),
            ("more after the RSAPublicKey", DERBuilder.spki(key: DERBuilder.rsaPublicKey(n: n, e: e) + null)),
            ("a third INTEGER", DERBuilder.spki(key: sequence(integer(n) + integer(e) + integer([0x01])))),
            ("e before n", DERBuilder.spki(key: sequence(integer(e) + integer(n)))),
            ("the RSAPublicKey alone (PKCS #1)", DERBuilder.rsaPublicKey(n: n, e: e)),
            ("a negative modulus", spki(n: modulus)),
            ("a modulus with a second leading zero", spki(n: [0x00] + n)),
            ("a modulus of 3071 bits", spki(n: [modulus[0] & 0x7F] + modulus.dropFirst())),
            ("a modulus of 3073 bits", spki(n: [0x01] + modulus)),
            ("an even modulus", spki(n: even)),
            ("a modulus of 2048 bits", spki(n: [0x00, 0xC1] + Array(repeating: 0x5A, count: 254) + [0x01])),
            ("a modulus of 4096 bits", spki(n: [0x00, 0xC1] + Array(repeating: 0x5A, count: 510) + [0x01])),
            ("e = 3", spki(e: [0x03])),
            ("e = 65539", spki(e: [0x01, 0x00, 0x03])),
            ("e = 1", spki(e: [0x01])),
            ("e = 65537 with a leading zero", spki(e: [0x00, 0x01, 0x00, 0x01])),
            ("a negative e", spki(e: [0xFF, 0x00, 0x01])),
            ("an EC P-256 key", [UInt8](p256)),
            ("an RSA 2048 key made by Security", rsa2048),
        ]
        for (why, bytes) in cases {
            #expect(Sealed.rsaPublicKey(fromSPKI: bytes) == nil, "\(why)")
            try expectRefused(SealKey(kid: good.kid, alg: good.alg, spki: Data(bytes).base64EncodedString()), why)
        }
    }

    /// expectRefused: importKey and seal both refuse key with `key`.
    private func expectRefused(_ key: SealKey?, _ why: String) throws {
        #expect(throws: SealError.key, "\(why)") { try Sealed.importKey(key) }
        #expect(throws: SealError.key, "\(why)") { try Sealed.seal("hunter2", to: key, for: to) }
    }
}
