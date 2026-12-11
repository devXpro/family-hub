import Foundation
import HubKit
import Observation

// A module's form (docs/CONTRACT.md "Forms", DESIGN.md §8.9), opened by an action of its tab: read from the hub with
// the action that opened it (the module's key, prefill and notice), drawn natively with the setup form's fields, and
// sent back; the module answers like a tab action. The same rules as the web's FormSheet: every field is sent (a
// datetime as RFC 3339 with the offset, a sealed one only sealed, with the form's own label), the submit waits for the
// required fields, a refusal shows at the field it names, and `key_expired` reads the form again for the new key and
// sends once more.

@Observable
@MainActor
final class ModuleFormModel: Identifiable {
    /// A problem the form shows: the module's sentence at a field, or above the fields.
    struct Problem: Equatable {
        /// A field of the form; nil: above the fields.
        var field: String?
        var text: String
    }

    /// How a submit ended.
    enum Outcome {
        /// The module took it: its answer (the new document, a toast). The sheet closes.
        case done(TabActionResult)
        /// The module, its tab or the form went away, or was switched off: the sheet closes, the tab reads again.
        case gone(any Error)
        /// The sheet stays: a problem, an error, or nothing could be sent.
        case stays
    }

    let id = UUID()
    let moduleID: String
    let formID: String
    /// The action that opened the form (`section` and `row` "" for a document action).
    let opener: TabActionRequest
    let hub: ActiveHub
    private let language: String
    /// The action's own title, until the form's arrives.
    private let actionTitle: String

    /// The hub's form; nil while it loads.
    private(set) var form: ModuleForm?
    private(set) var loadError: (any Error)?
    /// What is in the fields, by key: a datetime as RFC 3339 (the module's prefill, or what was picked).
    var values: [String: String] = [:]
    /// Sealed fields too long to seal, after a submit.
    private(set) var tooLong: Set<String> = []
    private(set) var problem: Problem?
    private(set) var saving = false
    /// An error of the hub's, for `errorAlert`.
    var error: (any Error)?

    init(moduleID: String, formID: String, opener: TabActionRequest, actionTitle: String, hub: ActiveHub,
         language: String = AppLanguage.tag) {
        self.moduleID = moduleID
        self.formID = formID
        self.opener = opener
        self.actionTitle = actionTitle
        self.hub = hub
        self.language = language
    }

    var fields: [FormField] { form?.fields ?? [] }

    /// Every field is one the app draws (`FieldRule`): otherwise "Update the app", and nothing is sent.
    var isDrawable: Bool { form?.isDrawable ?? true }

    var title: String {
        let text = Self.text(form?.title, language)
        return text.isEmpty ? actionTitle : text
    }

    var formDescription: String? { Self.text(form?.description, language).nilIfEmpty }

    /// The module's label of the submit button; nil: the app's "Save".
    var submitTitle: String? { Self.text(form?.submit, language).nilIfEmpty }

    var notice: String? { form?.notice }

    /// The label of a field in the app's language, else its key.
    func label(_ field: FormField) -> String {
        let text = Self.text(field.label, language)
        return text.isEmpty ? field.key : text
    }

    /// Every required field has a value: the submit button waits for it.
    var isComplete: Bool { fields.allSatisfy { !$0.required || Self.filled(values[$0.key] ?? "") } }

    var canSubmit: Bool { form != nil && isDrawable && isComplete && !saving }

    /// A manifest text in the app's language (`pt-BR`, else `pt`, else English, else any).
    static func text(_ text: LocalizedText?, _ language: String) -> String {
        guard let text else { return "" }
        let primary = language.split(separator: "-").first.map(String.init) ?? language
        return text.values[language] ?? text.values[primary] ?? text.text(primary)
    }

    private static func filled(_ value: String) -> Bool {
        !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    // MARK: Reading

    /// Reads the form. The first answer fills the fields with the module's prefill; a later one (a new key) keeps
    /// what is in them.
    func load() async {
        do {
            let fresh = try await read()
            if form == nil {
                for f in fresh.fields {
                    switch f.type {
                    case .text: values[f.key] = f.value ?? ""
                    case .datetime: values[f.key] = f.value.flatMap { FormDatetime.parse($0) != nil ? $0 : nil } ?? ""
                    default: break
                    }
                }
            }
            form = fresh
            loadError = nil
        } catch is CancellationError {
        } catch {
            if form == nil { loadError = error } else { self.error = error }
        }
    }

    private func read() async throws -> ModuleForm {
        try await hub.call { [moduleID, formID, language, opener] in
            try await $0.form(moduleID: moduleID, formID: formID, language: language, opener: opener)
        }
    }

    // MARK: Sending

    /// The values to send: every field, a datetime as it is (RFC 3339) and a sealed one sealed to `key` for this form
    /// and field (an empty one is ""). Throws `SealError` (nothing is sent then).
    static func payload(fields: [FormField], values: [String: String], key: SealKey?, module: String, form: String,
                        me: Me?) throws(SealError) -> [String: String] {
        var out: [String: String] = [:]
        for f in fields {
            let value = values[f.key] ?? ""
            if f.type == .sealed && !value.isEmpty {
                guard let me else { throw .key }
                let target = SealTarget(module: module, account: me.account.id, person: me.person.id, field: f.key,
                                        form: form)
                out[f.key] = try Sealed.seal(value, to: key, for: target)
            } else {
                out[f.key] = value
            }
        }
        return out
    }

    /// The submit button.
    func submit() async -> Outcome {
        guard let form, canSubmit else { return .stays }
        let fields = form.fields
        tooLong = Set(fields.filter { $0.type == .sealed && Sealed.sealedBytes(values[$0.key] ?? "") > Sealed.maxSealedBytes }
            .map(\.key))
        guard tooLong.isEmpty else { return .stays }
        problem = nil
        saving = true
        defer { saving = false }
        // A sealed value's plaintext leaves the fields here, whatever happens next. It lives on in this call only, so
        // that a key the module replaced meanwhile (key_expired) is answered once with the new key without typing again.
        let typed = values
        for f in fields where f.type == .sealed { values[f.key] = "" }
        var key = form.key
        var resent = false
        while true {
            let payload: [String: String]
            do {
                payload = try Self.payload(fields: fields, values: typed, key: key, module: moduleID, form: formID,
                                           me: hub.me)
            } catch {
                // No key, or one the app must not encrypt to: nothing was sent. A fresh form may bring a good one.
                problem = Problem(text: String(localized: L.Services.sealedBadKey))
                await load()
                return .stays
            }
            do {
                let request = FormRequest(values: payload, opener: opener)
                let result = try await hub.call { [moduleID, formID, language] in
                    try await $0.submitForm(moduleID: moduleID, formID: formID, language: language, request)
                }
                return .done(result)
            } catch is CancellationError {
                return .stays
            } catch let refusal as HubError where refusal.code == .formRefused {
                if refusal.refusalCode == FormRefusalCode.keyExpired, !resent {
                    // The module's key changed: read the form again for the new one, and send once more.
                    resent = true
                    do {
                        let fresh = try await read()
                        self.form = fresh
                        key = fresh.key
                        continue
                    } catch is CancellationError {
                        return .stays
                    } catch {
                        self.error = error
                        return .stays
                    }
                }
                let field = refusal.refusalField.flatMap { name in fields.contains { $0.key == name } ? name : nil }
                problem = Problem(field: field, text: refusal.refusal ?? String(localized: L.Services.errorGeneric))
                return .stays
            } catch let error as HubError where error.status == 403 || error.status == 404 {
                return .gone(error)
            } catch {
                self.error = error
                return .stays
            }
        }
    }
}

/// The module's codes of a refused form the app acts on.
enum FormRefusalCode {
    /// The module's key changed under a sealed value: read the form again for the new one.
    static let keyExpired = "key_expired"
}

extension String {
    /// nil for "".
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
