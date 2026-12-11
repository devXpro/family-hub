import Foundation
@testable import HubKit
import Testing

/// Sealed fields of a module's form (docs/CONTRACT.md "Sealed fields"; pkg/contract/sealed FormLabel): their own label,
/// checked against Go's vector `docs/snippets/sealed-form-vector.json`, sealed to the TEST-ONLY key.
@Suite("Sealed: the form label and Go's form vector")
struct SealedFormVectorTests {
    struct Binding: Decodable {
        let module, account, person, form, field: String
    }

    struct FormVector: Decodable {
        let kid, module, account, person, form, field, plaintext: String
        let form_label, setup_label, value, setup_value: String
        let must_not_open_as: [Binding]

        var target: SealTarget {
            SealTarget(module: module, account: account, person: person, field: field, form: form)
        }

        static func load() throws -> FormVector {
            try JSONDecoder().decode(FormVector.self, from: Data(contentsOf: Repo.url("docs/snippets/sealed-form-vector.json")))
        }
    }

    @Test func theLabelsAreGos() throws {
        let v = try FormVector.load()
        #expect(Sealed.label(for: v.target, kid: v.kid) == v.form_label)
        var setup = v.target
        setup.form = nil
        #expect(Sealed.label(for: setup, kid: v.kid) == v.setup_label, "the setup label is unchanged")
        #expect(v.form_label != v.setup_label)
    }

    @Test func goesFormValueOpensUnderTheFormLabelOnly() throws {
        let key = try TestKey.load()
        let v = try FormVector.load()
        #expect(v.kid == key.kid)
        #expect(try key.open(v.value, label: v.form_label) == v.plaintext)
        #expect(throws: (any Error).self, "a form value is not a setup value") {
            try key.open(v.value, label: v.setup_label)
        }
        #expect(try key.open(v.setup_value, label: v.setup_label) == v.plaintext)
        #expect(throws: (any Error).self, "a setup value never opens as the form field") {
            try key.open(v.setup_value, label: v.form_label)
        }
        for b in v.must_not_open_as {
            let other = SealTarget(module: b.module, account: b.account, person: b.person, field: b.field, form: b.form)
            #expect(throws: (any Error).self, "\(b)") {
                try key.open(v.value, label: Sealed.label(for: other, kid: v.kid))
            }
        }
    }

    @Test func whatTheAppSealsForAFormOpensForThatFormAndFieldOnly() throws {
        let key = try TestKey.load()
        let v = try FormVector.load()
        let value = try Sealed.seal(v.plaintext, to: key.sealKey, for: v.target)
        #expect(value.hasPrefix("sealed.v1.\(key.kid)."))
        #expect(try key.open(value, label: v.form_label) == v.plaintext)
        #expect(throws: (any Error).self) { try key.open(value, label: v.setup_label) }
        for b in v.must_not_open_as {
            let other = SealTarget(module: b.module, account: b.account, person: b.person, field: b.field, form: b.form)
            #expect(throws: (any Error).self, "\(b)") {
                try key.open(value, label: Sealed.label(for: other, kid: v.kid))
            }
        }
    }
}
