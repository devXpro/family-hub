import HubKit
import SwiftUI
import UIKit

// One field of a module's own form, drawn the same way in a service's setup sheet and in a module form's sheet
// (docs/CONTRACT.md "Field types", DESIGN.md §8.9): stacked, with no box of its own inside the card: the label (15 pt,
// secondary), 2 pt, then the input (17 pt, the label colour); under it the field's problem and its help line. A
// date-time is a Settings row (the label leading, the picker trailing). The input is a `UITextField`, so that iOS
// remembers each field's keyboard layout (`textInputContextIdentifier`), the eye keeps focus while it shows a password,
// and the return key moves on in the form's order.

/// What a field row needs to know of a setup field or a form field.
struct FieldSpec: Equatable, Identifiable {
    let key: String
    /// The label in the app's language (the key when the manifest gives none).
    let label: String
    let type: SetupFieldType
    let required: Bool
    /// An autofill hint of `Autocomplete.tokens`.
    let autocomplete: String?
    /// The service keeps a value for it (setup only): the placeholder says so.
    var isSet = false
    /// A form's `sealed` field with `seal: device`: drawn in a card of its own, whose footer says where it stays.
    var sealedToDevice = false
    /// A form's `text` field with `scan: qr`: a camera button in its row fills it from a QR code (`FieldScan`).
    var scansQR = false
    /// A form's `text` field with `pins: receiver`: a receiver's code (ASCII, upper case, no AutoFill).
    var pins = false
    /// The module's help line, in the app's language: under the input, and the field's VoiceOver hint.
    var help: String?
    /// The keyboard's memory of this field (`form.<module>.<form>.<key>`, `setup.<module>.<key>`): iOS brings back
    /// the layout the person last used in it (a Latin one for an address, say).
    var context: String?
    /// Drawn masked whatever its hint says (a value opened from a bundle: the phone decides, SR1 P-H1).
    var forcedMask = false
    /// The prompt instead of the usual one («No changes» of a saved value that was not opened).
    var prompt: String?

    var id: String { key }

    /// Dots and a show button (`Autocomplete.isSecureEntry`, or a mask the phone forces).
    var isSecure: Bool { forcedMask || Autocomplete.isSecureEntry(type: type, autocomplete: autocomplete) }

    /// A field typed into: text, secret and sealed (a date-time is picked).
    var isTyped: Bool { type != .datetime }
}

/// The autofill hints as the iPhone's text content types (`docs/snippets/autocomplete.json`): iOS offers the matching
/// saved values, and with a `username` field and a `current-password` one in a form, a password manager fills both
/// with one tap.
enum AutofillHint {
    /// The content type of an autofill token; nil for none, or for a token this app does not know.
    static func contentType(_ token: String?) -> UITextContentType? {
        guard let token, let member = Autocomplete.tokens[token] else { return nil }
        return switch member {
        case "addressCity": .addressCity
        case "birthdate": .birthdate
        case "countryName": .countryName
        case "password": .password
        case "emailAddress": .emailAddress
        case "familyName": .familyName
        case "givenName": .givenName
        case "name": .name
        case "newPassword": .newPassword
        case "oneTimeCode": .oneTimeCode
        case "organizationName": .organizationName
        case "postalCode": .postalCode
        case "fullStreetAddress": .fullStreetAddress
        case "telephoneNumber": .telephoneNumber
        case "URL": .URL
        case "username": .username
        default: nil
        }
    }

    /// The content type a field gets: its hint's, else none, and for a sealed field without a hint `.oneTimeCode`, which
    /// keeps the Passwords bar away from a secure field (it would offer the hub's own sign-in, or save the value under
    /// the hub's address). A hint is the module asking for AutoFill: then the person's password manager may fill it.
    static func contentType(for type: SetupFieldType, autocomplete: String?) -> UITextContentType? {
        if let hinted = contentType(autocomplete) { return hinted }
        return type == .sealed ? .oneTimeCode : nil
    }

    /// The keyboard a text field with this hint shows.
    static func keyboard(_ token: String?) -> UIKeyboardType {
        switch token {
        case "url": .URL
        case "email": .emailAddress
        case "tel": .phonePad
        default: .default
        }
    }
}

/// What the return key of a field does: moves to the next field, or ends typing.
enum FieldReturn {
    case next, done
}

/// One field: its label, the input by type with its prompt (a password in dots with a show button that keeps the
/// keyboard up; a date and time in the person's time zone as a Settings row), its autofill hint, then its problem and
/// its help line. The whole row taps into the input.
struct FieldRow: View {
    let field: FieldSpec
    @Binding var value: String
    /// The field's problem; nil shows nothing.
    let error: Text?
    /// The key of the field that has the keyboard.
    @Binding var focus: String?
    var returnKey: FieldReturn = .done
    /// The return key was pressed: the next field, or the end of typing.
    var onReturn: () -> Void = {}
    /// The card is covered: the eye goes back to hidden.
    var covered = false
    @State private var shows = false
    @Environment(\.timeZone) private var timeZone

    var body: some View {
        Group {
            if field.type == .datetime {
                VStack(alignment: .leading, spacing: 0) {
                    datetime
                    FieldNotes(error: error, help: field.help)
                }
            } else {
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: field.label)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    HStack(spacing: 0) {
                        FormTextInput(text: $value, focus: $focus, key: field.key, placeholder: placeholder,
                                      style: style, onReturn: onReturn)
                            .accessibilityLabel(Text(verbatim: field.label))
                            .accessibilityHint(Text(verbatim: field.help ?? ""))
                            .accessibilityIdentifier("field.\(field.key)")
                            // The accessory's 44 pt are the text's no-go: the button hangs 11 pt into the row's
                            // margin, so the input gives those 11 pt back and the text never runs under the eye.
                            .padding(.trailing, hasAccessory ? 11 : 0)
                        accessory
                    }
                    // A field that became a receiver's code is a new input: the undo history of the old one holds the
                    // module's text. (The row itself keeps its identity, which the form scrolls to.)
                    .id(field.pins)
                    FieldNotes(error: error, help: help, helpSymbol: sealedHint ? "lock.fill" : nil)
                }
            }
        }
        // The whole row is the tap area (its label, its input, the space around them), not only the text.
        .contentShape(Rectangle())
        .onTapGesture { if field.isTyped { focus = field.key } }
        .onChange(of: covered) { _, now in if now { shows = false } }
    }

    /// The module's help line; under a field sealed to the module without one, the app's sentence on where it goes.
    private var help: String? {
        if let help = field.help { return help }
        return sealedHint ? String(localized: L.Services.sealedHint) : nil
    }

    private var sealedHint: Bool { field.help == nil && field.type == .sealed && !field.sealedToDevice }

    /// A secure field has the eye, a field that scans the camera (`accessory`).
    private var hasAccessory: Bool { field.isSecure || (field.scansQR && FieldScan.isOffered) }

    /// The trailing accessory, 44 pt wide in the input's line: the eye of a password, or the camera of a field that
    /// scans.
    @ViewBuilder private var accessory: some View {
        if field.isSecure {
            Button { shows.toggle() } label: {
                Image(systemName: shows ? "eye.slash" : "eye")
                    .font(.system(size: 19, weight: .light))
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
            .foregroundStyle(.secondary)
            .padding(.vertical, -11)
            .padding(.trailing, -11)
            .accessibilityLabel(Text(shows ? L.Services.hide : L.Services.show))
            .accessibilityIdentifier("field.\(field.key).show")
        } else if field.scansQR && FieldScan.isOffered {
            FieldScanButton(key: field.key, value: $value)
                .padding(.vertical, -11)
                .padding(.trailing, -11)
        }
    }

    /// The input's prompt: that a value is kept (setup), the shape of an address, else whether it is needed.
    private var placeholder: String {
        if let prompt = field.prompt { return prompt }
        if field.isSet { return String(localized: L.Services.placeholderSet) }
        if field.autocomplete == "url" { return "example.com" }
        return String(localized: field.required ? L.Forms.required : L.Forms.optional)
    }

    private var style: FormTextInput.Style {
        FormTextInput.Style(
            secure: field.isSecure && !shows,
            contentType: field.pins ? nil : AutofillHint.contentType(for: field.type, autocomplete: field.autocomplete),
            keyboard: field.pins ? .asciiCapable : AutofillHint.keyboard(field.autocomplete),
            capitals: field.pins ? .allCharacters : .none,
            returnKey: returnKey == .next ? .next : .done,
            context: field.context,
            noWritingTools: field.sealedToDevice)
    }

    /// A date-time: a Settings row with a picker in the person's time zone once there is a value (the module's
    /// prefill, or the next full hour after "Choose"), and a way back to no value when the field may stay empty. The
    /// value is RFC 3339 with the zone's offset at the moment picked (`FormDatetime`).
    @ViewBuilder private var datetime: some View {
        AdaptiveHStack(spacing: 8) {
            Text(verbatim: field.label)
                .font(.body)
                .frame(maxWidth: .infinity, alignment: .leading)
            if let date = FormDatetime.parse(value) {
                HStack(spacing: 0) {
                    DatePicker(selection: Binding(get: { date }, set: { value = FormDatetime.format($0, in: timeZone) }),
                               displayedComponents: [.date, .hourAndMinute]) { Text(verbatim: field.label) }
                        .labelsHidden()
                        .accessibilityIdentifier("field.\(field.key)")
                    if !field.required {
                        Button { value = "" } label: {
                            Image(systemName: "xmark.circle.fill")
                                .frame(width: 44, height: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.borderless)
                        .foregroundStyle(.secondary)
                        .padding(.vertical, -6)
                        .padding(.trailing, -12)
                        .accessibilityLabel(Text(L.Tabs.formDatetimeClear))
                    }
                }
            } else {
                Button { value = FormDatetime.format(Self.nextHour(in: timeZone), in: timeZone) } label: {
                    Text(L.Tabs.formDatetimeChoose)
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(Text(verbatim: field.label))
                .accessibilityValue(Text(L.Tabs.formDatetimeChoose))
                .accessibilityIdentifier("field.\(field.key)")
            }
        }
        .frame(minHeight: 34)
    }

    /// The start of the next hour in `zone`, the picker's first value.
    static func nextHour(after now: Date = Date(), in zone: TimeZone) -> Date {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let hour = calendar.dateInterval(of: .hour, for: now)?.start ?? now
        return calendar.date(byAdding: .hour, value: 1, to: hour) ?? now
    }
}

/// Under a field's control, 4 pt apart: its problem (a danger label), then its help line (13 pt, tertiary).
struct FieldNotes: View {
    let error: Text?
    let help: String?
    var helpSymbol: String?

    var body: some View {
        if let error {
            Label { error } icon: { Image(systemName: "exclamationmark.circle.fill") }
                .font(.footnote)
                .foregroundStyle(Color.dangerText)
                .padding(.top, 4)
                .accessibilityIdentifier("field.error")
        }
        if let help {
            Group {
                if let helpSymbol {
                    Label { Text(verbatim: help) } icon: { Image(systemName: helpSymbol) }
                } else {
                    Text(verbatim: help)
                }
            }
            .font(.footnote)
            .foregroundStyle(.tertiary)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.top, 4)
            .accessibilityHidden(true)
        }
    }
}

/// A form's text input: a `UITextField` in the body style, with no box of its own. It keeps its own keyboard memory
/// (`Style.context`), toggles dots without losing the keyboard, and reports focus to the form's `focus` key (a field
/// with that key takes the keyboard; the return key calls `onReturn`). `transform` rewrites what was typed (a code
/// grouped in fours, say) before it is shown and kept.
struct FormTextInput: UIViewRepresentable {
    struct Style: Equatable {
        var secure = false
        var contentType: UITextContentType?
        var keyboard: UIKeyboardType = .default
        var capitals: UITextAutocapitalizationType = .none
        var returnKey: UIReturnKeyType = .done
        var context: String?
        var font: UIFont.TextStyle = .body
        var monospaced = false
        var centred = false
        /// Writing Tools off (a field sealed to the device: its value never goes to them).
        var noWritingTools = false
    }

    @Binding var text: String
    @Binding var focus: String?
    let key: String
    let placeholder: String
    var style = Style()
    var transform: ((String) -> String)?
    var onReturn: () -> Void = {}

    func makeUIView(context: Context) -> ContextTextField {
        let field = ContextTextField()
        field.delegate = context.coordinator
        field.adjustsFontForContentSizeCategory = true
        field.autocorrectionType = .no
        field.spellCheckingType = .no
        field.smartQuotesType = .no
        field.smartDashesType = .no
        field.textColor = .label
        field.setContentHuggingPriority(.defaultLow, for: .horizontal)
        field.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        field.addTarget(context.coordinator, action: #selector(Coordinator.changed(_:)), for: .editingChanged)
        apply(field)
        field.text = text
        return field
    }

    func updateUIView(_ field: ContextTextField, context: Context) {
        context.coordinator.parent = self
        apply(field)
        if field.text != text { field.text = text }
        let wanted = focus == key
        if wanted && !field.isFirstResponder {
            field.wantsFocus = true
            DispatchQueue.main.async { if field.window != nil { field.becomeFirstResponder() } }
        } else if !wanted {
            field.wantsFocus = false
            if field.isFirstResponder { DispatchQueue.main.async { _ = field.resignFirstResponder() } }
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: ContextTextField, context: Context) -> CGSize? {
        let font = uiView.font ?? UIFont.preferredFont(forTextStyle: style.font)
        return CGSize(width: proposal.width ?? 120, height: ceil(font.lineHeight))
    }

    private func apply(_ field: ContextTextField) {
        let font = Self.font(style, traits: field.traitCollection)
        if field.font != font { field.font = font }
        field.textAlignment = style.centred ? .center : .natural
        if style.noWritingTools, field.writingToolsBehavior != UIWritingToolsBehavior.none {
            field.writingToolsBehavior = .none
        }
        if field.contextID != style.context { field.contextID = style.context }
        if field.keyboardType != style.keyboard { field.keyboardType = style.keyboard }
        if field.autocapitalizationType != style.capitals { field.autocapitalizationType = style.capitals }
        if field.returnKeyType != style.returnKey { field.returnKeyType = style.returnKey }
        if field.textContentType != style.contentType { field.textContentType = style.contentType }
        if field.isSecureTextEntry != style.secure {
            // Switching dots on and off keeps the keyboard and what was typed: the field stays first responder, and
            // the text is set again so the caret sits at its end.
            field.isSecureTextEntry = style.secure
            let kept = field.text
            field.text = nil
            field.text = kept
        }
        if field.shownPrompt != placeholder || field.promptFont != font {
            field.shownPrompt = placeholder
            field.promptFont = font
            field.attributedPlaceholder = placeholder.isEmpty ? nil : NSAttributedString(
                string: placeholder, attributes: [.foregroundColor: UIColor.placeholderText, .font: font])
        }
    }

    /// The style's font at the field's text size: the system font, or a monospaced one that scales the same way.
    static func font(_ style: Style, traits: UITraitCollection) -> UIFont {
        guard style.monospaced else { return UIFont.preferredFont(forTextStyle: style.font, compatibleWith: traits) }
        let base = UIFont.preferredFont(forTextStyle: style.font,
                                        compatibleWith: UITraitCollection(preferredContentSizeCategory: .large))
        return UIFontMetrics(forTextStyle: style.font)
            .scaledFont(for: .monospacedSystemFont(ofSize: base.pointSize, weight: .medium), compatibleWith: traits)
    }

    func makeCoordinator() -> Coordinator { Coordinator(parent: self) }

    @MainActor
    final class Coordinator: NSObject, UITextFieldDelegate {
        var parent: FormTextInput

        init(parent: FormTextInput) { self.parent = parent }

        @objc func changed(_ field: UITextField) {
            let typed = field.text ?? ""
            let shown = parent.transform?(typed) ?? typed
            if shown != typed { field.text = shown }
            if parent.text != shown { parent.text = shown }
        }

        func textFieldDidBeginEditing(_ textField: UITextField) {
            let key = parent.key
            if parent.focus != key {
                let focus = parent.$focus
                DispatchQueue.main.async { focus.wrappedValue = key }
            }
        }

        func textFieldDidEndEditing(_ textField: UITextField) {
            let key = parent.key
            let focus = parent.$focus
            DispatchQueue.main.async { if focus.wrappedValue == key { focus.wrappedValue = nil } }
        }

        func textFieldShouldReturn(_ textField: UITextField) -> Bool {
            parent.onReturn()
            return false
        }

        func textField(_ textField: UITextField, shouldChangeCharactersIn range: NSRange,
                       replacementString string: String) -> Bool {
            // A field in dots clears itself when typing resumes after the dots were switched back on: the edit is made
            // here instead, so what was typed stays.
            guard textField.isSecureTextEntry, let current = textField.text,
                  let swiftRange = Range(range, in: current) else { return true }
            textField.text = current.replacingCharacters(in: swiftRange, with: string)
            changed(textField)
            return false
        }
    }
}

/// A `UITextField` with a keyboard memory of its own, which takes focus as soon as it is in a window when the form
/// asked for it before.
final class ContextTextField: UITextField {
    var contextID: String?
    var wantsFocus = false
    /// The prompt last drawn, and its font.
    var shownPrompt: String?
    var promptFont: UIFont?

    override var textInputContextIdentifier: String? { contextID ?? super.textInputContextIdentifier }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil, wantsFocus, !isFirstResponder {
            DispatchQueue.main.async { [weak self] in _ = self?.becomeFirstResponder() }
        }
    }
}

extension View {
    /// Ties a SwiftUI control's own focus to a form's `focus` key (the forms keep one key for every kind of field).
    func formFocus(_ focus: Binding<String?>, key: String) -> some View {
        modifier(FormFocus(focus: focus, key: key))
    }
}

private struct FormFocus: ViewModifier {
    @Binding var focus: String?
    let key: String
    @FocusState private var focused: Bool

    func body(content: Content) -> some View {
        content
            .focused($focused)
            .onAppear { if focus == key { focused = true } }
            .onChange(of: focus) { _, now in
                if (now == key) != focused { focused = now == key }
            }
            .onChange(of: focused) { _, now in
                if now { focus = key } else if focus == key { focus = nil }
            }
    }
}
