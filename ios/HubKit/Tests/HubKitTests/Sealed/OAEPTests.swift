import Foundation
@testable import HubKit
import Security
import Testing

// HubKit's EME-OAEP encoding against two other implementations: Go's crypto/rsa, byte for byte, and
// Security.framework's own RSA-OAEP, which takes no label (an empty one).
//
// The known answers (Fixtures/oaep-known-answers.json) come from Go, made once by a throwaway program in a `mktemp -d`
// folder (go.mod: `module kat`, `go 1.26`), run as `go run . <repository>/pkg/contract/sealed/testdata/test-key.json`.
// It reads the TEST-ONLY key's PKCS #8 with x509.ParsePKCS8PrivateKey, and for each answer does
//
//     label := "fh-sealed/v1|" + module + "|" + account + "|" + person + "|" + field + "|" + kid
//     ct, _ := rsa.EncryptOAEP(sha256.New(), bytes.NewReader(seed), &priv.PublicKey, []byte(message), []byte(label))
//     em := new(big.Int).Exp(new(big.Int).SetBytes(ct), priv.D, priv.N).FillBytes(make([]byte, 384)) // Go's EM
//     pt, _ := rsa.DecryptOAEP(sha256.New(), nil, priv, ct, []byte(label))                           // == message
//     value := "sealed.v1." + kid + "." + base64.RawURLEncoding.EncodeToString(ct)
//
// then writes them with json.MarshalIndent, the bytes in hex. bytes.NewReader holds exactly the seed, and EncryptOAEP
// reads hLen bytes of it and no more (crypto/internal/fips140/rsa in Go 1.26). The four answers:
// - "correct horse" for notes/acc_example/per_example/password, seed 0x00 0x01 … 0x1f;
// - "" for school/acc_1/per_1/code, seed 32 × 0xa5;
// - 159 × "я" (318 bytes) for photos/acc_2/per_2/token, seed sha256("fh-sealed KAT: the longest message");
// - "hunter2" for hello/acc_3/per_3/password, seed sha256(fmt.Sprintf("fh-sealed KAT: a leading zero %d", i)) for
//   the first i whose ciphertext starts with a zero byte (i = 136).

@Suite("Sealed: OAEP")
struct OAEPTests {
    struct KnownAnswer: Decodable {
        let name, module, account, person, field, kid, label, message, seed, em, ciphertext, value: String
    }

    static func knownAnswers() throws -> [KnownAnswer] {
        struct File: Decodable {
            let answers: [KnownAnswer]
        }
        let url = try #require(
            Bundle.module.url(forResource: "oaep-known-answers", withExtension: "json", subdirectory: "Fixtures")
        )
        return try JSONDecoder().decode(File.self, from: Data(contentsOf: url)).answers
    }

    @Test func encodesAndEncryptsByteForByteAsGoDoes() throws {
        let key = try TestKey.load()
        let answers = try Self.knownAnswers()
        #expect(answers.count == 4)
        #expect(answers.contains { $0.message.isEmpty })
        #expect(answers.contains { Sealed.sealedBytes($0.message) == Sealed.maxSealedBytes })
        #expect(answers.contains { $0.ciphertext.hasPrefix("00") }, "a ciphertext with a leading zero byte")
        for answer in answers {
            let target = SealTarget(
                module: answer.module, account: answer.account, person: answer.person, field: answer.field
            )
            let seed = try [UInt8](hex: answer.seed)
            #expect(answer.kid == key.kid)
            #expect(Sealed.label(for: target, kid: answer.kid) == answer.label, "\(answer.name): the label")

            let message = Array(answer.message.utf8)
            let em = OAEP.encode(message: message, label: Array(answer.label.utf8), seed: seed, k: 384)
            #expect(em.hex == answer.em, "\(answer.name): EM")

            let value = try Sealed.seal(answer.message, to: key.sealKey, for: target, seed: seed)
            #expect(value == answer.value, "\(answer.name): the sealed value")
            #expect(try SealedForm(value).ciphertext.hex == answer.ciphertext, "\(answer.name): the ciphertext")
            #expect(try key.open(value, label: answer.label) == answer.message, "\(answer.name): it opens")
        }
    }

    @Test(arguments: ["", "x", "пароль ✓ 🔑", String(repeating: "a", count: 318)])
    func securityFrameworksOwnOAEPOpensTheEncodingUnderAnEmptyLabel(message: String) throws {
        let key = try TestKey.load()
        let sealing = try Sealed.importKey(key.sealKey)
        let seed = (0 ..< 32).map { _ in UInt8.random(in: 0 ... 255) }
        let ciphertext = try Sealed.encrypt(Array(message.utf8), label: [], seed: seed, key: sealing.secKey)
        let plain = SecKeyCreateDecryptedData(key.privateKey, .rsaEncryptionOAEPSHA256, Data(ciphertext) as CFData, nil)
        #expect(plain as Data? == Data(message.utf8))
    }

    @Test(arguments: ["", "x", "пароль ✓ 🔑", String(repeating: "a", count: 318)])
    func theTestDecoderOpensSecurityFrameworksOwnOAEP(message: String) throws {
        let key = try TestKey.load()
        let publicKey = try #require(SecKeyCopyPublicKey(key.privateKey))
        let ciphertext = try #require(
            SecKeyCreateEncryptedData(publicKey, .rsaEncryptionOAEPSHA256, Data(message.utf8) as CFData, nil) as Data?
        )
        let em = try #require(
            SecKeyCreateDecryptedData(key.privateKey, .rsaEncryptionRaw, ciphertext as CFData, nil) as Data?
        )
        #expect(try OAEPDecoder.decode([UInt8](em), label: []) == Array(message.utf8))
        #expect(throws: Failure.self) { try OAEPDecoder.decode([UInt8](em), label: Array("fh-sealed/v1".utf8)) }
    }

    @Test func wipeOverwritesTheBufferWithZeros() {
        var bytes = Array("correct horse".utf8)
        wipe(&bytes)
        #expect(bytes == [UInt8](repeating: 0, count: 13))
        var empty: [UInt8] = []
        wipe(&empty)
        #expect(empty.isEmpty)
    }
}
