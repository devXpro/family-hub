import CryptoKit
import Foundation
@testable import HubKit
import Security

// The module's side of sealed values, for the tests only: HubKit never decrypts. A value is opened with raw RSA and an
// EME-OAEP decoder written here apart from HubKit's encoder, so a mistake in one is not repeated in the other.

/// Failure is the error of a test helper.
struct Failure: Error, CustomStringConvertible {
    let description: String

    init(_ description: String) {
        self.description = description
    }
}

/// Repo finds the repository's files from the place of this file, ios/HubKit/Tests/HubKitTests/Sealed/.
enum Repo {
    static func url(_ path: String) -> URL {
        var root = URL(fileURLWithPath: #filePath)
        for _ in 0 ..< 6 {
            root.deleteLastPathComponent()
        }
        return root.appending(path: path)
    }
}

/// contractLabel writes the label of docs/CONTRACT.md out by hand, apart from Sealed.label.
func contractLabel(_ target: SealTarget, kid: String) -> String {
    ["fh-sealed/v1", target.module, target.account, target.person, target.field, kid].joined(separator: "|")
}

/// TestKey is the TEST-ONLY RSA 3072 key pair of pkg/contract/sealed/testdata/test-key.json, the one the Go and
/// WebCrypto vectors use.
struct TestKey {
    let kid: String
    let spki: String
    let privateKey: SecKey

    /// sealKey is the key as a module publishes it.
    var sealKey: SealKey {
        SealKey(kid: kid, alg: Sealed.alg, spki: spki)
    }

    static func load() throws -> TestKey {
        struct File: Decodable {
            let kid, spki, pkcs8: String
        }
        let url = Repo.url("pkg/contract/sealed/testdata/test-key.json")
        let file = try JSONDecoder().decode(File.self, from: Data(contentsOf: url))
        guard let pkcs8 = Data(base64Encoded: file.pkcs8) else { throw Failure("test-key.json: pkcs8 is not base64") }
        return try TestKey(kid: file.kid, spki: file.spki, privateKey: rsaPrivateKey(fromPKCS8: [UInt8](pkcs8)))
    }

    /// open opens a value sealed to this key under label, as Go's sealed.Open does.
    func open(_ value: String, label: String) throws -> String {
        try openSealed(value, label: label, kid: kid, privateKey: privateKey)
    }
}

/// openSealed is Go's sealed.Open for the tests: the sealed form with kid, raw RSA decryption with privateKey, then
/// EME-OAEP decoding under label and UTF-8. It throws when anything does not match.
func openSealed(_ value: String, label: String, kid: String, privateKey: SecKey) throws -> String {
    let form = try SealedForm(value)
    guard form.kid == kid else { throw Failure("sealed to another key: \(form.kid)") }
    guard let em = SecKeyCreateDecryptedData(privateKey, .rsaEncryptionRaw, Data(form.ciphertext) as CFData, nil)
        as Data?
    else { throw Failure("raw RSA decryption failed") }
    let message = try OAEPDecoder.decode([UInt8](em), label: Array(label.utf8))
    guard let text = String(validating: message, as: UTF8.self) else { throw Failure("the plaintext is not UTF-8") }
    return text
}

/// SealedForm takes a sealed value apart: sealed.v1.<kid>.<base64url without padding of a 384-byte ciphertext>.
struct SealedForm {
    let kid: String
    let ciphertext: [UInt8]

    init(_ value: String) throws {
        let prefix = "sealed.v1."
        guard value.hasPrefix(prefix) else { throw Failure("no sealed.v1. prefix") }
        let parts = value.dropFirst(prefix.count).split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 2, Sealed.isKID(String(parts[0])) else { throw Failure("not <kid>.<ciphertext>") }
        let encoded = String(parts[1])
        let alphabet = Set("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_".utf8)
        guard !encoded.isEmpty, encoded.utf8.allSatisfy(alphabet.contains) else {
            throw Failure("the ciphertext is not base64url without padding")
        }
        var standard = encoded.replacing("-", with: "+").replacing("_", with: "/")
        standard += String(repeating: "=", count: (4 - standard.count % 4) % 4)
        guard let bytes = Data(base64Encoded: standard), bytes.count == 384 else {
            throw Failure("the ciphertext is not 384 bytes")
        }
        kid = String(parts[0])
        ciphertext = [UInt8](bytes)
    }
}

/// OAEPDecoder is EME-OAEP decoding (RFC 8017 §7.1.2, step 3) with SHA-256 and MGF1-SHA-256. Not constant-time: for
/// the tests only.
enum OAEPDecoder {
    static func decode(_ em: [UInt8], label: [UInt8]) throws -> [UInt8] {
        let hLen = 32
        guard em.count == 384 else { throw Failure("OAEP: EM is not 384 bytes") }
        guard em[0] == 0 else { throw Failure("OAEP: EM does not start with 0x00") }
        let maskedSeed = Array(em[1 ... hLen])
        let maskedDB = Array(em[(hLen + 1)...])
        let seed = zip(maskedSeed, mgf1(maskedDB, count: hLen)).map { $0 ^ $1 }
        let db = zip(maskedDB, mgf1(seed, count: maskedDB.count)).map { $0 ^ $1 }
        guard db[..<hLen].elementsEqual(SHA256.hash(data: label)) else { throw Failure("OAEP: another label") }
        guard let one = db[hLen...].firstIndex(where: { $0 != 0 }), db[one] == 0x01 else {
            throw Failure("OAEP: no 0x01 after the zeros")
        }
        return Array(db[(one + 1)...])
    }

    /// mgf1 is MGF1 with SHA-256: SHA-256(seed || counter) for the counters 0, 1, 2, …, cut to count bytes.
    static func mgf1(_ seed: [UInt8], count: Int) -> [UInt8] {
        var mask: [UInt8] = []
        var counter: UInt32 = 0
        while mask.count < count {
            mask += SHA256.hash(data: seed + withUnsafeBytes(of: counter.bigEndian) { Array($0) })
            counter += 1
        }
        return Array(mask.prefix(count))
    }
}

/// rsaPrivateKey takes the PKCS #1 RSAPrivateKey out of an unencrypted PKCS #8 PrivateKeyInfo (RFC 5208), as
/// SecKeyCreateWithData takes PKCS #1 only.
func rsaPrivateKey(fromPKCS8 der: [UInt8]) throws -> SecKey {
    var whole = DERReader(der)
    guard let info = whole.read(DERTag.sequence), whole.isAtEnd else { throw Failure("PKCS #8: not one SEQUENCE") }
    var fields = DERReader(info)
    guard let version = fields.read(DERTag.integer), version.elementsEqual([0]),
          let algorithm = fields.read(DERTag.sequence),
          algorithm.elementsEqual(DERBuilder.element(DERTag.objectIdentifier, Sealed.rsaEncryptionOID) + [0x05, 0x00]),
          let rsaPrivateKey = fields.read(0x04 /* OCTET STRING */), fields.isAtEnd
    else { throw Failure("PKCS #8: not an RSA PrivateKeyInfo") }
    let attributes = [
        kSecAttrKeyType as String: kSecAttrKeyTypeRSA,
        kSecAttrKeyClass as String: kSecAttrKeyClassPrivate,
    ] as CFDictionary
    guard let key = SecKeyCreateWithData(Data(rsaPrivateKey) as CFData, attributes, nil) else {
        throw Failure("Security does not take the RSAPrivateKey")
    }
    return key
}

/// freshKey makes a new RSA key pair with Security.framework and gives its private key and its SealKey.
func freshKey(bits: Int, kid: String = "fresh") throws -> (privateKey: SecKey, sealKey: SealKey) {
    let attributes = [
        kSecAttrKeyType as String: kSecAttrKeyTypeRSA,
        kSecAttrKeySizeInBits as String: bits,
    ] as CFDictionary
    guard let privateKey = SecKeyCreateRandomKey(attributes, nil),
          let publicKey = SecKeyCopyPublicKey(privateKey),
          let rsaPublicKey = SecKeyCopyExternalRepresentation(publicKey, nil) as Data?
    else { throw Failure("Security made no RSA \(bits) key") }
    let spki = DERBuilder.spki(key: [UInt8](rsaPublicKey))
    return (privateKey, SealKey(kid: kid, alg: Sealed.alg, spki: Data(spki).base64EncodedString()))
}

/// DERBuilder writes the DER of an RSA SPKI, also with something wrong on purpose.
enum DERBuilder {
    static func element(_ tag: UInt8, _ contents: [UInt8]) -> [UInt8] {
        [tag] + length(contents.count) + contents
    }

    static func length(_ count: Int) -> [UInt8] {
        switch count {
        case ..<0x80: [UInt8(count)]
        case ..<0x100: [0x81, UInt8(count)]
        default: [0x82, UInt8(count >> 8), UInt8(count & 0xFF)]
        }
    }

    /// The AlgorithmIdentifier of an RSA key: rsaEncryption with NULL parameters.
    static let rsaEncryption = element(
        DERTag.sequence, element(DERTag.objectIdentifier, Sealed.rsaEncryptionOID) + [0x05, 0x00]
    )

    /// rsaPublicKey is SEQUENCE { INTEGER n, INTEGER e } with the INTEGERs' contents as given.
    static func rsaPublicKey(n: [UInt8], e: [UInt8]) -> [UInt8] {
        element(DERTag.sequence, element(DERTag.integer, n) + element(DERTag.integer, e))
    }

    static func spki(algorithm: [UInt8] = rsaEncryption, unusedBits: UInt8 = 0, key: [UInt8]) -> [UInt8] {
        element(DERTag.sequence, algorithm + element(DERTag.bitString, [unusedBits] + key))
    }
}

/// Vector is a sealed value made by one implementation for another to open (pkg/contract/sealed/testdata).
struct Vector: Codable {
    let module, account, person, field, kid, plaintext, value: String

    var target: SealTarget {
        SealTarget(module: module, account: account, person: person, field: field)
    }

    static func load(_ name: String) throws -> Vector {
        try JSONDecoder().decode(Vector.self, from: Data(contentsOf: Repo.url("pkg/contract/sealed/testdata/" + name)))
    }
}

extension [UInt8] {
    init(hex: String) throws {
        let digits = Array(hex.utf8)
        guard digits.count.isMultiple(of: 2) else { throw Failure("odd hex") }
        self = try stride(from: 0, to: digits.count, by: 2).map { i in
            guard let byte = UInt8(String(decoding: digits[i ..< i + 2], as: UTF8.self), radix: 16) else {
                throw Failure("not hex")
            }
            return byte
        }
    }

    var hex: String {
        map { String(format: "%02x", $0) }.joined()
    }
}
