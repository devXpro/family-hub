import Foundation

// The sealed prefill (docs/CONTRACT.md "Sealed prefill"; Go's `confirm.Prefill`): a module may offer, with a form's
// state, the bundle it stores for the row being edited (`ModuleForm.bundle`). Only the phone that sealed it can open
// it. Before Face ID the phone checks, with its own state only, that the form takes a prefill (A2), that the bundle
// parses (A3), is sealed to its own key agreement key (A4: another of the person's iPhones, or a key no device holds)
// and is signed by its own bundle key for this hub, module, account, person and form (A5). After the one Face ID
// (`DeviceKeyring.openBundle`) it checks that every sealed value is for a field sealed to the device (C2), every bound
// key is a text field (C3), and every text field the module prefilled is, byte for byte, the text the bundle was sealed
// with (C4); only then are the fields filled. So a stored secret is only ever shown, and sealed again, next to the
// exact text it was sealed with. `docs/snippets/prefill-vector.json` is the shared vector.

public enum SealedPrefill {
    /// The phone's decision on an offered bundle (Go's `Prefill*` outcomes).
    public enum Outcome: String, Sendable, Hashable, CaseIterable {
        /// The form takes no prefill (A2): the bundle is ignored.
        case none
        /// Opened and checked: the fields sealed to the device are filled.
        case fill
        /// Sealed to another of the person's iPhones (A4): no Face ID.
        case other
        /// Sealed to a key no device of the person holds now (A4), or this phone's keys are gone (B): no Face ID.
        case gone
        /// Malformed, forged, foreign, or it does not open (A3, A5, C1, C2).
        case fail
        /// Its bound text differs from the form's (C3, C4).
        case mismatch
    }

    /// What binds a bundle, all of it from the phone's own state: its hub, the module whose form it read, and the
    /// session's account and person.
    public struct Binding: Sendable, Hashable {
        public let hub: String
        public let module: String
        public let account: String
        public let person: String

        public init(hub: String, module: String, account: String, person: String) {
            self.hub = hub
            self.module = module
            self.account = account
            self.person = person
        }
    }

    /// A2: every field key is unique and of the key form (`ModuleForm.hasValidKeys`; with a shared key an opened secret
    /// would be sent under the other field in the clear, SR2 H-1), the form has a field sealed to the device (`sealed`
    /// with `seal: device`), no field of another type names `seal: device`, and it has no `pins` field. Go's
    /// `takesPrefill`.
    public static func takesPrefill(_ form: ModuleForm) -> Bool {
        form.hasValidKeys && form.fields.contains(where: \.sealsToDevice)
            && !form.fields.contains { $0.seal == FieldRule.deviceSeal && !$0.sealsToDevice }
            && !form.fields.contains { $0.pins != nil }
    }

    /// A2 to A5, before Face ID. Nil: ask for Face ID and open it; otherwise the outcome, decided without Face ID.
    /// - Parameters:
    ///   - own: this phone's key agreement key id (`DeviceKeyRecord.agreeKID`);
    ///   - agree: the key ids of the person's iPhones the hub listed (`ModuleForm.device.agree`);
    ///   - bundleKey: this phone's bundle key (65 bytes).
    public static func preflight(form: ModuleForm, bundle: FormBundle, own: String, agree: [String], bundleKey: Data,
                                 binding: Binding) -> Outcome? {
        guard takesPrefill(form) else { return Outcome.none }
        guard DeviceBundle.isKey(bundle.form), let kid = try? DeviceBundle.parse(bundle.value).kid else {
            return .fail // A3
        }
        guard kid == own else { return agree.contains(kid) ? .other : .gone } // A4
        do {
            try DeviceBundle.verify(bundle.value, bundleKey: bundleKey, hub: binding.hub, module: binding.module,
                                    account: binding.account, person: binding.person, form: bundle.form)
        } catch {
            return .fail // A5: not signed by this phone for this binding
        }
        return nil
    }

    /// C2 to C4 on an opened bundle: the value of every field sealed to the device ("" for one the bundle does not
    /// hold), or the outcome that refuses it. `values` are the form's prefilled values as the module sent them. A form
    /// that takes no prefill (A2, its keys above all) is refused here too, whoever calls this.
    public static func fill(form: ModuleForm, values: [String: String], opened: DeviceBundle)
        -> Result<[String: String], OutcomeError> {
        guard takesPrefill(form) else { return .failure(.init(.fail)) }
        // The keys are unique (A2): a field is found by its key alone.
        let fields = Dictionary(uniqueKeysWithValues: form.fields.map { ($0.key, $0) })
        for key in opened.values.keys {
            guard let f = fields[key], f.sealsToDevice else { return .failure(.init(.fail)) } // C2
        }
        for key in opened.bound.keys {
            guard let f = fields[key], f.type == .text else { return .failure(.init(.mismatch)) } // C3
        }
        var out: [String: String] = [:]
        for f in form.fields {
            if f.type == .text {
                // C4: compared as bytes, never as canonically equivalent text.
                guard DeviceBundle.sameBytes(values[f.key] ?? "", opened.bound[f.key] ?? "") else {
                    return .failure(.init(.mismatch))
                }
            } else if f.sealsToDevice {
                out[f.key] = opened.values[f.key] ?? ""
            }
        }
        return .success(out)
    }

    /// An outcome as an error (`fill`'s refusals).
    public struct OutcomeError: Error, Sendable, Hashable {
        public let outcome: Outcome
        public init(_ outcome: Outcome) { self.outcome = outcome }
    }

    /// The schema a filled form is frozen to (SR1 P-M4): every field's key, type, `seal`, `autocomplete`, `pins` and
    /// `scan`, in order. A later read of the form that differs drops the opened values.
    public static func schema(_ form: ModuleForm) -> [String] {
        form.fields.map { f in
            [f.key, f.type.wire, f.seal ?? "", f.autocomplete ?? "", f.pins ?? "", f.scan ?? ""].joined(separator: "\u{1F}")
        }
    }
}
