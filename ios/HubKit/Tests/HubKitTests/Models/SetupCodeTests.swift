import Foundation
import Testing
@testable import HubKit

/// Setup codes (docs/CONTRACT.md "Setup codes"): a step's `code` fields and their values in `codes`, and the
/// account's `has_setup`.
@Suite("Models: setup codes and has_setup")
struct SetupCodeTests {
    func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try HubJSON.decoder().decode(type, from: Data(json.utf8))
    }

    @Test func aWaitingStepWithItsCode() throws {
        let s = try decode(SetupState.self, """
        {"fields":[{"key":"phone","label":"Phone number","type":"text","required":true,"set":true,"step":"phone"},
                   {"key":"pairing","label":{"en":"Pairing code","ru":"Код привязки"},"type":"code","required":false,"set":false,"step":"pair"}],
         "configured":false,"step":"pair","codes":{"pairing":"K7QM-2X9P"},
         "note":{"en":"Type this code on your other device."}}
        """)
        #expect(s.fields.map(\.type) == [.text, .code])
        #expect(s.codes == ["pairing": "K7QM-2X9P"])
        #expect(SetupFieldType(wire: "code") == .code && SetupFieldType.code.wire == "code")
        // A clear never names a code's key.
        #expect(s.clearValues == ["phone": ""])
    }

    @Test func noCodesIsAnEmptyMap() throws {
        let s = try decode(SetupState.self, #"{"fields":null,"configured":false}"#)
        #expect(s.codes.isEmpty)
        let null = try decode(SetupState.self, #"{"fields":null,"configured":false,"codes":null}"#)
        #expect(null.codes.isEmpty)
    }

    @Test func codesThatAreNotCodesAreLeftOut() throws {
        let s = try decode(SetupState.self, """
        {"fields":null,"configured":false,
         "codes":{"a":"OK-1","b":"lower","c":"-AB","d":"AB-","e":"","f":"\(String(repeating: "A", count: 33))",
                  "g":"\(String(repeating: "9", count: 32))","h":"AB CD","i":"ÄB"}}
        """)
        #expect(s.codes == ["a": "OK-1", "g": String(repeating: "9", count: 32)])
        // Codes of another shape: none, and the state still reads.
        let odd = try decode(SetupState.self, #"{"fields":null,"configured":true,"codes":["K7QM"]}"#)
        #expect(odd.codes.isEmpty && odd.configured)
        // The memberwise initialiser keeps the same rule.
        #expect(SetupState(fields: [], configured: false, codes: ["a": "x", "b": "X1"]).codes == ["b": "X1"])
    }

    @Test func theCodeRuleIsTheContracts() {
        for ok in ["A", "0", "K7QM-2X9P", "A-B-C", "ABC--D", String(repeating: "Z", count: 32)] {
            #expect(SetupCode.isValid(ok), "\(ok)")
        }
        for bad in ["", "-", "-A", "A-", "a", "AB_C", "AB C", "Ａ", String(repeating: "Z", count: 33)] {
            #expect(!SetupCode.isValid(bad), "\(bad)")
        }
        #expect(SetupCode.maxLength == 32 && SetupCode.waitSeconds == 3)
    }

    @Test func aCodeIsASetupFieldOnly() {
        #expect(FieldRule.isDrawable(type: .code, seal: nil))
        #expect(!FieldRule.isDrawable(type: .code, seal: "module"), "a sealed code is a newer contract's")
        #expect(!FieldRule.isDrawableInForm(type: .code, seal: nil), "never a form's field")
        #expect(!SetupFieldType.code.isFormOnly)
        let form = ModuleForm(id: "f", title: LocalizedText(plain: "Form"),
                              fields: [FormField(key: "pairing", label: LocalizedText(plain: "Code"), type: .code)])
        #expect(!form.isDrawable)
    }

    @Test func hasSetupIsReadAndOptional() throws {
        let a = try decode(Account.self, """
        {"id":"acc_f","name":"F","members":[],"invites":[],
         "modules":[{"id":"vault","name":"Vault","enabled":true,"configured":false,"healthy":true,"has_setup":false},
                    {"id":"school","name":"School","enabled":true,"configured":false,"healthy":true,"has_setup":true},
                    {"id":"old","name":"Old","enabled":true,"configured":false,"healthy":true},
                    {"id":"odd","name":"Odd","enabled":true,"configured":false,"healthy":true,"has_setup":"no"}]}
        """)
        #expect(a.modules.map(\.hasSetup) == [false, true, nil, nil])
        #expect(a.modules.map(\.hasNoSetup) == [true, false, false, false])
        #expect(a.modules.map(\.isSetUp) == [true, false, false, false])
    }

    @Test func hasSetupSurvivesTheSnapshotsCoding() throws {
        let m = AccountModule(id: "vault", name: "Vault", description: "", enabled: true, configured: false,
                              healthy: true, mcpURL: "", hasSetup: false)
        let data = try JSONEncoder().encode(m)
        #expect(String(decoding: data, as: UTF8.self).contains(#""has_setup":false"#))
        #expect(try JSONDecoder().decode(AccountModule.self, from: data).hasSetup == false)
        let old = AccountModule(id: "x", name: "X", description: "", enabled: true, configured: true, healthy: true,
                                mcpURL: "")
        #expect(!String(decoding: try JSONEncoder().encode(old), as: UTF8.self).contains("has_setup"))
    }
}
