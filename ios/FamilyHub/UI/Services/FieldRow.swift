import HubKit
import SwiftUI
import UIKit

// One field of a module's own form, drawn the same way in a service's setup sheet and in a module form's sheet
// (docs/CONTRACT.md "Field types"): its label and the "optional" badge, the input by type, its autofill hint as the
// field's `UITextContentType`, and its problem or hint under it; a field sealed to the device has a small lock beside its label.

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
    /// A form's `sealed` field with `seal: device`: a small lock sits beside its label, which no other field ever
    /// shows (a weakened field is never drawn at all).
    var sealedToDevice = false
    /// A form's `text` field with `scan: qr`: a camera button in its box fills it from a QR code (`FieldScan`).
    var scansQR = false

    var id: String { key }

    /// Dots and a show button (`Autocomplete.isSecureEntry`).
    var isSecure: Bool { Autocomplete.isSecureEntry(type: type, autocomplete: autocomplete) }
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

/// One field: its label and the "optional" badge, the input by type in a visible box with a prompt (text; a password
/// in dots with a show button; a date and time in the person's time zone), its autofill hint, and its problem. The
/// whole box taps into the input.
struct FieldRow: View {
    let field: FieldSpec
    @Binding var value: String
    /// The field's problem; nil shows its hint, if any.
    let error: Text?
    var focus: FocusState<String?>.Binding
    @State private var shows = false
    @Environment(\.timeZone) private var timeZone

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text(verbatim: field.label)
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.secondary)
                if field.type == .sealed && field.sealedToDevice {
                    Image(systemName: "lock.iphone")
                        .font(.footnote)
                        .foregroundStyle(Color.successText)
                        .accessibilityLabel(Text(L.Tabs.sealedDeviceLabel))
                        .accessibilityIdentifier("field.\(field.key).device")
                }
                if !field.required {
                    Text(L.Services.optional)
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Capsule().fill(Color(.tertiarySystemFill)))
                }
            }
            if field.type == .datetime {
                datetime
            } else {
                HStack {
                    input
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(AutofillHint.keyboard(field.autocomplete))
                        .focused(focus, equals: field.key)
                        .accessibilityLabel(Text(verbatim: field.label))
                        .accessibilityIdentifier("field.\(field.key)")
                    if field.isSecure {
                        Button { shows.toggle() } label: {
                            Image(systemName: shows ? "eye.slash" : "eye")
                        }
                        .buttonStyle(.borderless)
                        .foregroundStyle(.secondary)
                        .accessibilityLabel(Text(shows ? L.Services.hide : L.Services.show))
                    }
                    if field.scansQR && FieldScan.isOffered {
                        FieldScanButton(key: field.key, value: $value)
                    }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(Color(.tertiarySystemFill)))
            }
            if let error {
                error.font(.footnote).foregroundStyle(Color.dangerText)
            } else if field.type == .sealed && !field.sealedToDevice {
                Label { Text(L.Services.sealedHint) } icon: { Image(systemName: "lock.fill") }
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(.vertical, 4)
        // The whole row is the tap area (its label, its box, the space around them), not only the text in the box.
        .contentShape(Rectangle())
        .onTapGesture { if field.type != .datetime { focus.wrappedValue = field.key } }
    }

    /// The input's prompt: that a value is kept (setup), else by the field's autofill hint, else none.
    private var placeholder: Text {
        if field.isSet { return Text(L.Services.placeholderSet) }
        switch Autocomplete.prompt(for: field.autocomplete) {
        case .passwords: return Text(L.Tabs.fieldPromptPasswords)
        case .url: return Text(verbatim: "https://example.com")
        case nil: return Text(verbatim: "")
        }
    }

    private var contentType: UITextContentType? {
        AutofillHint.contentType(for: field.type, autocomplete: field.autocomplete)
    }

    @ViewBuilder private var input: some View {
        if !field.isSecure || shows {
            TextField(text: $value, prompt: placeholder) { Text(verbatim: field.label) }
                .textContentType(contentType)
        } else {
            SecureField(text: $value, prompt: placeholder) { Text(verbatim: field.label) }
                .textContentType(contentType)
        }
    }

    /// A date-time: a picker in the person's time zone once there is a value (the module's prefill, or the next full
    /// hour after "Choose"), and a way back to no value when the field may stay empty. The value is RFC 3339 with the
    /// zone's offset at the moment picked (`FormDatetime`).
    @ViewBuilder private var datetime: some View {
        if let date = FormDatetime.parse(value) {
            HStack {
                DatePicker(selection: Binding(get: { date }, set: { value = FormDatetime.format($0, in: timeZone) }),
                           displayedComponents: [.date, .hourAndMinute]) { Text(verbatim: field.label) }
                    .labelsHidden()
                    .accessibilityIdentifier("field.\(field.key)")
                Spacer(minLength: 0)
                if !field.required {
                    Button { value = "" } label: { Image(systemName: "xmark.circle.fill") }
                        .buttonStyle(.borderless)
                        .foregroundStyle(.secondary)
                        .accessibilityLabel(Text(L.Tabs.formDatetimeClear))
                }
            }
        } else {
            Button { value = FormDatetime.format(Self.nextHour(in: timeZone), in: timeZone) } label: {
                Label { Text(L.Tabs.formDatetimeChoose) } icon: { Image(systemName: "calendar.badge.plus") }
            }
            .buttonStyle(.borderless)
            .accessibilityIdentifier("field.\(field.key)")
        }
    }

    /// The start of the next hour in `zone`, the picker's first value.
    static func nextHour(after now: Date = Date(), in zone: TimeZone) -> Date {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let hour = calendar.dateInterval(of: .hour, for: now)?.start ?? now
        return calendar.date(byAdding: .hour, value: 1, to: hour) ?? now
    }
}
