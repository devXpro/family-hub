import Foundation
@testable import HubKit
import Testing

/// A field once seen sealed to the device stays so (SR1 M2): every way a later read of the form can weaken it, and the
/// store that remembers the fields per hub, module and form.
@Suite("Forms: fields sealed to the device stay sealed")
struct FormSealPinsTests {
    static func form(password type: SetupFieldType, seal: String?, key: String = "password") -> ModuleForm {
        ModuleForm(id: "add", title: LocalizedText(["en": "Add a login"]), fields: [
            FormField(key: "site", label: LocalizedText(["en": "Site"]), type: .text, required: true),
            FormField(key: key, label: LocalizedText(["en": "Password"]), type: type, required: true, seal: seal),
        ])
    }

    @Test func aFormThatKeepsItsDeviceFieldsIsNotWeakened() {
        let form = Self.form(password: .sealed, seal: "device")
        #expect(form.deviceFieldKeys == ["password"])
        #expect(form.weakened([]).isEmpty)
        #expect(form.weakened(["password"]).isEmpty)
    }

    @Test(arguments: [
        (SetupFieldType.secret, String?.none, "password"),
        (SetupFieldType.text, String?.none, "password"),
        (SetupFieldType.sealed, String?.none, "password"),
        (SetupFieldType.sealed, String?("module"), "password"),
        (SetupFieldType.sealed, String?("elsewhere"), "password"),
        (SetupFieldType.sealed, String?("device"), "pass"),
    ])
    func everyWeakeningOfAPinnedFieldIsCaught(type: SetupFieldType, seal: String?, key: String) {
        let form = Self.form(password: type, seal: seal, key: key)
        #expect(form.weakened(["password"]) == ["password"])
    }

    @Test func theStoreRemembersFieldsPerHubModuleAndForm() throws {
        let a = try #require(HubOrigin("https://hub.example.com"))
        let b = try #require(HubOrigin("https://other.example.com"))
        let store = InMemoryFormSealPinStore()
        try store.add(origin: a, module: "vault", form: "add", fields: ["password"])
        try store.add(origin: a, module: "vault", form: "add", fields: ["password", "pin"])
        try store.add(origin: a, module: "vault", form: "add2", fields: ["other"])
        try store.add(origin: b, module: "vault", form: "add", fields: ["elsewhere"])
        #expect(try store.fields(origin: a, module: "vault", form: "add") == ["password", "pin"])
        #expect(try store.fields(origin: a, module: "vault", form: "add2") == ["other"])
        #expect(try store.fields(origin: a, module: "notes", form: "add").isEmpty)
        store.deleteAll(origin: a)
        #expect(try store.fields(origin: a, module: "vault", form: "add").isEmpty)
        #expect(try store.fields(origin: b, module: "vault", form: "add") == ["elsewhere"])
    }
}
