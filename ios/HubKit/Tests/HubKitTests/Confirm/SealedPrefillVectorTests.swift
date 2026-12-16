import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// docs/snippets/prefill-vector.json, which Go's `confirm.TestPrefillVector` writes and checks: every case of the
/// sealed prefill gives the same outcome here (A2–A5 before Face ID, then `DeviceBundle.open` and C2–C4), whether the
/// phone would ask for Face ID, and the values it fills. Text is compared as bytes.
@Suite("Sealed prefill: the shared vector")
struct SealedPrefillVectorTests {
    struct Vector: Decodable {
        struct Phone: Decodable {
            struct Agree: Decodable {
                let `private`: String
                let `public`: String
                let kid: String
            }

            let agree: Agree
            let bundle_public: String
        }

        struct Form: Decodable {
            let fields: [FormField]
        }

        struct Case: Decodable {
            let name: String
            let form: Form
            let values: [String: String]?
            let bundle: FormBundle
            let agree: [String]?
            let face_id: Bool
            let outcome: String
            let fill: [String: String]?
        }

        let hub: String
        let module: String
        let account: String
        let person: String
        let phone: Phone
        let cases: [Case]
    }

    static let vector: Vector = {
        // The file is the repository's; a missing one fails every case below, never silently passes.
        (try? JSONDecoder().decode(Vector.self,
                                   from: Data(contentsOf: Repo.url("docs/snippets/prefill-vector.json"))))
            ?? Vector(hub: "", module: "", account: "", person: "",
                      phone: .init(agree: .init(private: "", public: "", kid: ""), bundle_public: ""), cases: [])
    }()

    @Test func theVectorHasEveryCase() {
        #expect(Self.vector.cases.count == 32, "Go writes 32 cases")
    }

    @Test(arguments: vector.cases.map(\.name))
    func everyCaseHasGosOutcome(name: String) throws {
        let v = Self.vector
        let c = try #require(v.cases.first { $0.name == name })
        let priv = try #require(ConfirmFormat.decode(v.phone.agree.private))
        let agreeKey = try P256.KeyAgreement.PrivateKey(rawRepresentation: priv)
        let agreePublic = try #require(ConfirmFormat.decode(v.phone.agree.public))
        #expect(agreeKey.publicKey.x963Representation == agreePublic)
        #expect(ConfirmFormat.kid(agreePublic) == v.phone.agree.kid)
        let bundleKey = try #require(ConfirmFormat.decode(v.phone.bundle_public))
        let binding = SealedPrefill.Binding(hub: v.hub, module: v.module, account: v.account, person: v.person)
        let form = ModuleForm(id: "edit", title: LocalizedText(["en": "Edit"]), fields: c.form.fields)
        let values = c.values ?? [:]

        let pre = SealedPrefill.preflight(form: form, bundle: c.bundle, own: v.phone.agree.kid, agree: c.agree ?? [],
                                          bundleKey: bundleKey, binding: binding)
        #expect((pre == nil) == c.face_id, "whether Face ID is asked")
        let outcome: SealedPrefill.Outcome
        var filled: [String: String]?
        if let pre {
            outcome = pre
        } else {
            do {
                let opened = try DeviceBundle.open(c.bundle.value, agree: agreePublic, bundleKey: bundleKey,
                                                   hub: v.hub, module: v.module, account: v.account,
                                                   person: v.person, form: c.bundle.form) { ct, info in
                    try ConfirmFormat.open(ct, with: agreeKey, info: info)
                }
                switch SealedPrefill.fill(form: form, values: values, opened: opened) {
                case .success(let fill):
                    outcome = .fill
                    filled = fill
                case .failure(let refused):
                    outcome = refused.outcome
                }
            } catch {
                outcome = .fail // C1
            }
        }
        #expect(outcome.rawValue == c.outcome)
        if let expected = c.fill {
            let got = try #require(filled)
            #expect(got.keys.sorted() == expected.keys.sorted())
            for (key, value) in expected {
                #expect(DeviceBundle.sameBytes(got[key] ?? "", value), "\(key) byte for byte")
            }
        }
    }

    @Test func holdsComparesBytesNotCanonicalEquivalence() {
        let nfc = "caf\u{E9}"
        let nfd = "cafe\u{301}"
        #expect(nfc == nfd, "Swift's == says equal")
        let b = DeviceBundle(values: ["password": "x"], bound: ["alias": nfc])
        #expect(b.holds(["alias": nfc]))
        #expect(!b.holds(["alias": nfd]), "the bytes differ")
        #expect(!b.holds(["site": ""]), "an expected key the bundle does not bind")
    }
}
