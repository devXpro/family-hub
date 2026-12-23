import Foundation
import HubKit

/// The labels of a module's form fields as this iPhone last read the form, so a confirmation's checked values (a
/// bundle names only its form and the fields' keys) show the field's label, not its key («Сайт», not `site`). Kept per
/// hub, module and form in the app's defaults: labels only, never a value. Without one, the key is shown.
enum FormLabels {
    private static func key(origin: String, module: String, form: String) -> String {
        "formLabels.\(origin)|\(module)|\(form)"
    }

    /// Keeps the labels of a form just read (field key → label in the app's language).
    static func keep(_ labels: [String: String], origin: String, module: String, form: String,
                     defaults: UserDefaults = .standard) {
        let kept = labels.filter { !$0.value.isEmpty }
        defaults.set(kept.isEmpty ? nil : kept, forKey: key(origin: origin, module: module, form: form))
    }

    /// The label of a field, nil when this iPhone has not read the form.
    static func label(_ field: String, origin: String, module: String, form: String,
                      defaults: UserDefaults = .standard) -> String? {
        (defaults.dictionary(forKey: key(origin: origin, module: module, form: form)) as? [String: String])?[field]
    }
}
