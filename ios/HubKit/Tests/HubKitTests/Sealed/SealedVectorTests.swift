import Foundation
@testable import HubKit
import Testing

// The cross-implementation vectors of pkg/contract/sealed/testdata, sealed to the TEST-ONLY key there: the WebCrypto
// one (webcrypto-seal.mjs, the browser's calls) opens here, and the Swift one, made by HubKit's own seal, is what Go's
// TestSwiftVector opens. To make the Swift vector again, from the repository's root:
//
//     FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftVector

@Suite("Sealed: the cross-implementation vectors")
struct SealedVectorTests {
    static let swiftTarget = SealTarget(module: "school", account: "acc_swift", person: "per_swift", field: "pin")
    static let swiftPlaintext = "sealed in Swift: zażółć gęślą jaźń ✓ 🔑"

    @Test func opensTheWebCryptoVector() throws {
        let key = try TestKey.load()
        let vector = try Vector.load("webcrypto-vector.json")
        #expect(vector.kid == key.kid)
        #expect(try key.open(vector.value, label: contractLabel(vector.target, kid: vector.kid)) == vector.plaintext)

        var otherField = vector.target
        otherField.field = "code"
        var otherPerson = vector.target
        otherPerson.person = "per_other"
        #expect(throws: (any Error).self, "the label binds the field") {
            try key.open(vector.value, label: contractLabel(otherField, kid: vector.kid))
        }
        #expect(throws: (any Error).self, "and the person") {
            try key.open(vector.value, label: contractLabel(otherPerson, kid: vector.kid))
        }
    }

    @Test func sealsToTheTestKeyForTheWebCryptoVectorsBinding() throws {
        let key = try TestKey.load()
        let vector = try Vector.load("webcrypto-vector.json")
        let value = try Sealed.seal(vector.plaintext, to: key.sealKey, for: vector.target)
        #expect(value.hasPrefix("sealed.v1.\(key.kid)."))
        #expect(try key.open(value, label: contractLabel(vector.target, kid: key.kid)) == vector.plaintext)
    }

    @Test func opensTheCommittedSwiftVector() throws {
        let key = try TestKey.load()
        let vector = try Vector.load("swift-vector.json")
        #expect(vector.kid == key.kid)
        #expect(vector.target == Self.swiftTarget)
        #expect(vector.plaintext == Self.swiftPlaintext)
        #expect(try key.open(vector.value, label: contractLabel(vector.target, kid: vector.kid)) == vector.plaintext)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["FH_WRITE_SWIFT_VECTOR"] == "1"))
    func writeTheSwiftVector() throws {
        let key = try TestKey.load()
        let value = try Sealed.seal(Self.swiftPlaintext, to: key.sealKey, for: Self.swiftTarget)
        #expect(try key.open(value, label: contractLabel(Self.swiftTarget, kid: key.kid)) == Self.swiftPlaintext)
        let target = Self.swiftTarget
        let vector = Vector(
            module: target.module, account: target.account, person: target.person, field: target.field,
            kid: key.kid, plaintext: Self.swiftPlaintext, value: value
        )
        let url = Repo.url("pkg/contract/sealed/testdata/swift-vector.json")
        try vector.json().write(to: url, atomically: true, encoding: .utf8)
    }
}

extension Vector {
    /// json writes the vector as webcrypto-seal.mjs writes its own: JSON.stringify(vector, null, 2) and a newline.
    func json() throws -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .withoutEscapingSlashes
        let fields = [
            ("module", module), ("account", account), ("person", person), ("field", field), ("kid", kid),
            ("plaintext", plaintext), ("value", value),
        ]
        let lines = try fields.map { name, text in
            try "  \"\(name)\": " + String(decoding: encoder.encode(text), as: UTF8.self)
        }
        return "{\n" + lines.joined(separator: ",\n") + "\n}\n"
    }
}
