import Foundation
@testable import HubKit
import Testing

// Sealed.seal against the module's side (SealedTestSupport.swift): what seal gives must open with the private key under
// the label of docs/CONTRACT.md, written out by hand, and under no other.

@Suite("Sealed: seal")
struct SealTests {
    let to = SealTarget(module: "notes", account: "acc_1", person: "per_1", field: "password")

    @Test func givesSealedV1KidAndTheBase64URLOfA384ByteCiphertext() throws {
        let key = try TestKey.load()
        let value = try Sealed.seal("hunter2", to: key.sealKey, for: to)
        #expect(value.hasPrefix("sealed.v1.test-only-key-1."))
        #expect(!value.contains("="))
        #expect(!value.contains("hunter2"))
        let form = try SealedForm(value)
        #expect(form.kid == key.kid)
        #expect(form.ciphertext.count == 384)
        #expect(try key.open(value, label: "fh-sealed/v1|notes|acc_1|per_1|password|test-only-key-1") == "hunter2")
    }

    @Test func bindsTheValueToItsModuleAccountPersonFieldAndKey() throws {
        let key = try TestKey.load()
        let value = try Sealed.seal("hunter2", to: key.sealKey, for: to)
        let targets = [
            SealTarget(module: "diary", account: "acc_1", person: "per_1", field: "password"),
            SealTarget(module: "notes", account: "acc_2", person: "per_1", field: "password"),
            SealTarget(module: "notes", account: "acc_1", person: "per_2", field: "password"),
            SealTarget(module: "notes", account: "acc_1", person: "per_1", field: "code"),
        ]
        let others = targets.map { contractLabel($0, kid: key.kid) }
            + [contractLabel(to, kid: "another-key"), contractLabel(to, kid: key.kid) + " ", ""]
        for label in others {
            #expect(throws: (any Error).self, "opened under \(label)") { try key.open(value, label: label) }
        }
        #expect(try key.open(value, label: contractLabel(to, kid: key.kid)) == "hunter2")
    }

    @Test func doesNotOpenWithAnotherKey() throws {
        let key = try TestKey.load()
        let other = try freshKey(bits: 3072, kid: key.kid)
        let value = try Sealed.seal("hunter2", to: key.sealKey, for: to)
        #expect(throws: (any Error).self) {
            try openSealed(value, label: contractLabel(to, kid: key.kid), kid: key.kid, privateKey: other.privateKey)
        }
    }

    @Test func isRandomisedSoTheSameValueSealsDifferentlyEveryTime() throws {
        let key = try TestKey.load()
        let first = try Sealed.seal("hunter2", to: key.sealKey, for: to)
        let second = try Sealed.seal("hunter2", to: key.sealKey, for: to)
        #expect(first != second)
        #expect(try key.open(first, label: contractLabel(to, kid: key.kid)) == "hunter2")
        #expect(try key.open(second, label: contractLabel(to, kid: key.kid)) == "hunter2")
    }

    @Test(arguments: [0, 1, 2, 31, 32, 33, 63, 64, 65, 255, 256, 285, 286, 287, 316, 317, 318])
    func keepsAValueOfEveryLengthUpTo318Bytes(length: Int) throws {
        let key = try TestKey.load()
        let text = String((0 ..< length).map { i in Character(UnicodeScalar(UInt8(0x21 + i % 94))) })
        let value = try Sealed.seal(text, to: key.sealKey, for: to)
        #expect(try key.open(value, label: contractLabel(to, kid: key.kid)) == text)
    }

    @Test(arguments: [
        "пароль ✓ 🔑 correct horse",
        "zażółć gęślą jaźń",
        "密码",
        "كلمة السر",
        String(repeating: "я", count: 159),
        String(repeating: "🔑", count: 79) + "ab",
        "line one\nline two\ttab \u{0}nul",
    ])
    func keepsAnyTextCountedInUTF8Bytes(text: String) throws {
        let key = try TestKey.load()
        #expect(Sealed.sealedBytes(text) <= Sealed.maxSealedBytes)
        let value = try Sealed.seal(text, to: key.sealKey, for: to)
        #expect(try key.open(value, label: contractLabel(to, kid: key.kid)) == text)
    }

    @Test func refusesAValueOver318BytesOfUTF8() throws {
        let key = try TestKey.load()
        #expect(Sealed.maxSealedBytes == 318)
        #expect(Sealed.sealedBytes("я") == 2)
        #expect(Sealed.sealedBytes("🔑") == 4)
        let long = [
            String(repeating: "a", count: 319),
            String(repeating: "я", count: 160),
            String(repeating: "a", count: 317) + "я",
            String(repeating: "🔑", count: 80),
        ]
        for text in long {
            #expect(Sealed.sealedBytes(text) > 318)
            #expect(throws: SealError.tooLong) { try Sealed.seal(text, to: key.sealKey, for: to) }
        }
        // As on the web, the length is told before the key is looked at.
        #expect(throws: SealError.tooLong) { try Sealed.seal(String(repeating: "a", count: 319), to: nil, for: to) }
    }

    @Test func namesTheLabelAsPkgContractSealedDoes() {
        #expect(Sealed.label(for: to, kid: "k1") == "fh-sealed/v1|notes|acc_1|per_1|password|k1")
        #expect(Sealed.alg == "RSA-OAEP-256")
        #expect(SealError.key.rawValue == "key")
        #expect(SealError.tooLong.rawValue == "too_long")
    }

    @Test func sealsToAnyRSA3072KeyNotJustTheTestKey() throws {
        let fresh = try freshKey(bits: 3072)
        let value = try Sealed.seal("hunter2", to: fresh.sealKey, for: to)
        #expect(value.hasPrefix("sealed.v1.fresh."))
        let label = contractLabel(to, kid: "fresh")
        #expect(try openSealed(value, label: label, kid: "fresh", privateKey: fresh.privateKey) == "hunter2")
    }
}
