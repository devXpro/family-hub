import Foundation

// A module's forms (docs/CONTRACT.md "Forms", DESIGN.md §8.9): an action of its tab names one (`TabAction.form`), the
// app reads it from the hub (`GET /api/account/modules/{id}/forms/{form}`, the manifest's form with the module's key,
// prefill and notice) and draws it natively; the values go back with `POST` and the module answers like an action.

/// `GET /api/account/modules/{id}/forms/{form}`: the manifest's form, every text per language, merged with the
/// module's state for the action that opened it.
public struct ModuleForm: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var title: LocalizedText
    public var description: LocalizedText?
    /// The submit button's label; nil: the app's own "Save".
    public var submit: LocalizedText?
    public var fields: [FormField]
    /// The module's key for the form's sealed fields, while it has one.
    public var key: SealKey?
    /// The module's plain text above the fields, already in the language asked for.
    public var notice: String?
    /// For a form with fields sealed to the device, read through the app's session: the key ids the hub takes a
    /// bundle for. Nil from a hub that predates such forms (it refuses every bundle).
    public var device: FormDevice?
    /// The bundle the module stores for the row being edited (docs/CONTRACT.md "Sealed prefill"): this iPhone may open
    /// it to fill the fields sealed to the device (`SealedPrefill`). Read only, never sent anywhere.
    public var bundle: FormBundle?

    enum CodingKeys: String, CodingKey { case id, title, description, submit, fields, key, notice, device, bundle }

    public init(id: String, title: LocalizedText, description: LocalizedText? = nil, submit: LocalizedText? = nil,
                fields: [FormField], key: SealKey? = nil, notice: String? = nil, device: FormDevice? = nil,
                bundle: FormBundle? = nil) {
        self.bundle = bundle
        self.id = id
        self.title = title
        self.description = description
        self.submit = submit
        self.fields = fields
        self.key = key
        self.notice = notice
        self.device = device
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decodeIfPresent(LocalizedText.self, forKey: .title) ?? LocalizedText([:])
        description = try c.decodeIfPresent(LocalizedText.self, forKey: .description)
        submit = try c.decodeIfPresent(LocalizedText.self, forKey: .submit)
        fields = try c.decodeList([FormField].self, forKey: .fields)
        key = try c.decodeIfPresent(SealKey.self, forKey: .key)
        notice = try c.decodeIfPresent(String.self, forKey: .notice).flatMap { $0.isEmpty ? nil : $0 }
        device = try c.decodeIfPresent(FormDevice.self, forKey: .device)
        // A bundle that does not decode is no bundle: the form is drawn as without one.
        bundle = try? c.decodeIfPresent(FormBundle.self, forKey: .bundle)
    }

    /// Every field is one this app draws (`FieldRule`), and the field keys are unique and of the key form
    /// (`hasValidKeys`): otherwise the form says "Update the app" and sends nothing.
    public var isDrawable: Bool {
        hasValidKeys && fields.allSatisfy { FieldRule.isDrawableInForm(type: $0.type, seal: $0.seal) }
    }

    /// Every field key is of the key form and no two fields share one (`FieldRule.validKeys`). With a key two fields
    /// share, a value typed or opened into one would be sent under the other: a secret sealed to the device in the
    /// clear (SR2 H-1).
    public var hasValidKeys: Bool { FieldRule.validKeys(fields.map(\.key)) }

    /// The options a `choice` or `people` field offers for this opening: the hub sends them with the field, plain
    /// strings in the language asked for (the module's per-opening ones replace the manifest's).
    public func options(for field: FormField) -> [FormOption] { field.options }

    /// The form has a field sealed to the device: only this iPhone's own key may take its values.
    public var sealsToDevice: Bool { fields.contains(where: \.sealsToDevice) }

    /// The keys of the fields sealed to the device: a value under one of them never goes in `values`, nor is it bound
    /// as text, whatever other field shares the key.
    public var deviceSealedKeys: Set<String> { Set(fields.filter(\.sealsToDevice).map(\.key)) }

    /// The parts of a bundle (docs/CONTRACT.md, "Sealed to the device") from what is in the fields: the values of the
    /// fields sealed to the device that have one, and every text field that has one (bound in). Neither ever goes in
    /// the request's `values`. A key that any field sealed to the device uses is never bound as text.
    public func bundleParts(_ values: [String: String]) -> (values: [String: String], bound: [String: String]) {
        var sealed: [String: String] = [:]
        var bound: [String: String] = [:]
        let device = deviceSealedKeys
        for f in fields {
            guard let value = values[f.key], !value.isEmpty else { continue }
            if f.sealsToDevice {
                sealed[f.key] = value
            } else if f.type == .text && !device.contains(f.key) {
                bound[f.key] = value
            }
        }
        return (sealed, bound)
    }
}

/// `bundle` of a form read through the app's session (Go's `contract.FormBundle`): a stored bundle and the form whose
/// submission it is.
public struct FormBundle: Sendable, Hashable, Codable {
    public var form: String
    public var value: String

    public init(form: String, value: String) {
        self.form = form
        self.value = value
    }
}

/// `device` of a form read through the app's session: the key ids of the key agreement keys of the person's
/// iPhones on this hub, which a bundle may be sealed to (`[]` while none has keys).
public struct FormDevice: Sendable, Hashable, Codable {
    public var agree: [String]

    public init(agree: [String]) { self.agree = agree }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agree = try c.decodeList([String].self, forKey: .agree)
    }

    enum CodingKeys: String, CodingKey { case agree }
}

/// A field of a module's form: a setup field without `step` and `set`, with the module's prefill.
public struct FormField: Sendable, Hashable, Codable, Identifiable {
    public var key: String
    public var label: LocalizedText
    public var type: SetupFieldType
    public var required: Bool
    /// An autofill hint, one of `Autocomplete.tokens`; nil: none.
    public var autocomplete: String?
    /// The module's prefill, for `text` and `datetime` fields only (a `datetime` one as RFC 3339).
    public var value: String?
    /// See `SetupField.seal`.
    public var seal: String?
    /// `qr` (`FormFieldScan.qr`) on a `text` field: the app offers its camera next to the field and puts a scanned QR
    /// code's text into it unchanged. Any other value is ignored (a plain field).
    public var scan: String?
    /// `receiver` (`FormFieldPins.receiver`) on a `text` field: the value is the fingerprint of a receiver the person
    /// is pairing; after the form is sent the phone keeps it (`KeptReceiverCodes`) and checks the module's next trust
    /// confirmation against it. Any other value is ignored.
    public var pins: String?
    /// The options of a `choice` or `people` field for this opening, labels already in the language asked for.
    public var options: [FormOption]
    /// One line of plain text under the input, per language (`help`, docs/CONTRACT.md "Forms"); also the field's
    /// VoiceOver hint. Nil: none (and from a hub that predates it).
    public var help: LocalizedText?

    public var id: String { key }

    enum CodingKeys: String, CodingKey {
        case key, label, type, required, autocomplete, value, seal, scan, pins, options, help
    }

    public init(key: String, label: LocalizedText, type: SetupFieldType, required: Bool = false,
                autocomplete: String? = nil, value: String? = nil, seal: String? = nil, scan: String? = nil,
                pins: String? = nil, options: [FormOption] = [], help: LocalizedText? = nil) {
        self.key = key
        self.label = label
        self.type = type
        self.required = required
        self.autocomplete = autocomplete
        self.value = value
        self.seal = seal
        self.scan = scan
        self.pins = pins
        self.options = options
        self.help = help
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        label = try c.decodeIfPresent(LocalizedText.self, forKey: .label) ?? LocalizedText([:])
        type = try c.decode(SetupFieldType.self, forKey: .type)
        required = try c.decodeIfPresent(Bool.self, forKey: .required) ?? false
        autocomplete = try c.decodeIfPresent(String.self, forKey: .autocomplete).flatMap { $0.isEmpty ? nil : $0 }
        value = try c.decodeIfPresent(String.self, forKey: .value)
        seal = try c.decodeIfPresent(String.self, forKey: .seal)
        scan = try c.decodeIfPresent(String.self, forKey: .scan).flatMap { $0.isEmpty ? nil : $0 }
        pins = try c.decodeIfPresent(String.self, forKey: .pins).flatMap { $0.isEmpty ? nil : $0 }
        options = try c.decodeList([FormOption].self, forKey: .options)
        help = try? c.decodeIfPresent(LocalizedText.self, forKey: .help)
    }

    /// A `text` field with `scan: qr`: the app offers its camera next to it.
    public var scansQR: Bool { type == .text && scan == FormFieldScan.qr }

    /// A `text` field with `pins: receiver`: its value, once sent, is kept to check the next trust confirmation.
    public var pinsReceiver: Bool { type == .text && pins == FormFieldPins.receiver }

    /// A `sealed` field with `seal: device`: its value goes only into the submission's bundle, sealed to this
    /// iPhone's own key (docs/CONTRACT.md, "Sealed to the device").
    public var sealsToDevice: Bool { type == .sealed && seal == FieldRule.deviceSeal }
}

/// An option of a `choice` or `people` field, already in the request's language. For a `people` field it is a person:
/// `initial` and `me` as on `TabPerson`.
public struct FormOption: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var label: String
    public var emoji: String?
    public var initial: String?
    public var me: Bool
    /// A person's place in the family's colours (a `PeoplePalette` index, set by the hub); nil: the colour of the
    /// person's id, as before.
    public var color: Int?

    public init(id: String, label: String, emoji: String? = nil, initial: String? = nil, me: Bool = false,
                color: Int? = nil) {
        self.id = id
        self.label = label
        self.emoji = emoji
        self.initial = initial
        self.me = me
        self.color = color
    }

    enum CodingKeys: String, CodingKey { case id, label, emoji, initial, me, color }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
        emoji = try c.decodeIfPresent(String.self, forKey: .emoji).flatMap { $0.isEmpty ? nil : $0 }
        initial = try c.decodeIfPresent(String.self, forKey: .initial).flatMap { $0.isEmpty ? nil : $0 }
        me = try c.decodeIfPresent(Bool.self, forKey: .me) ?? false
        // An index outside the palette is no colour: the id's colour is used instead.
        color = (try? c.decodeIfPresent(Int.self, forKey: .color)).flatMap {
            PeoplePalette.entries.indices.contains($0) ? $0 : nil
        }
    }

    /// The letter in a person's circle.
    public var displayInitial: String { PeoplePalette.initial(initial: initial, name: label) }
}

/// The values of `FormField.scan` (Go's `contract.ScanQR`).
public enum FormFieldScan {
    public static let qr = "qr"
}

/// The values of `FormField.pins` (Go's `contract.PinsReceiver`, `contract.PinsKeepSeconds`).
public enum FormFieldPins {
    public static let receiver = "receiver"
    /// How long the phone keeps a sent value: ten minutes.
    public static let keepSeconds: TimeInterval = 600
}

extension ModuleForm {
    /// The form's field with `pins: receiver` (at most one is allowed; the first is taken).
    public var pinsField: FormField? { fields.first(where: \.pinsReceiver) }

    /// The scan layout (DESIGN.md §8.9, a generic rule with no flag): a form whose only field is a required `text`
    /// field with `scan: qr` opens on the camera, and a recognised code submits by itself. Nil for any other form.
    public var scanLayoutField: FormField? {
        guard fields.count == 1, let field = fields.first, field.required, field.scansQR else { return nil }
        return field
    }
}

/// The body of `POST /api/account/modules/{id}/forms/{form}`: the values (sealed ones only sealed), the action that
/// opened the form (`section` and `row` "" for a document action) and, for a form with fields sealed to the device,
/// the bundle that holds their values (`values` never names those fields).
public struct FormRequest: Sendable, Hashable, Codable {
    public var values: [String: String]
    public var section: String
    public var row: String
    public var action: String
    /// `dsealed.v2.<kid>.<…>.<signature>` (`DeviceBundle`); nil when no field sealed to the device has a value
    /// (nothing is sent).
    public var bundle: String?

    public init(values: [String: String], opener: TabActionRequest, bundle: String? = nil) {
        self.values = values
        section = opener.section
        row = opener.row
        action = opener.action
        self.bundle = bundle?.isEmpty == true ? nil : bundle
    }

    /// The action that opened the form.
    public var opener: TabActionRequest { TabActionRequest(section: section, row: row, action: action) }
}

/// The client rule of the contract ("What a client does not know, it does not draw"): a form, or a setup step, is drawn
/// only when this app knows every field's `type` and every `seal` given. Otherwise it says "Update the app" and sends
/// nothing, so a value meant for somewhere else (the person's own device, say) is never sealed to the module or sent in
/// the clear.
public enum FieldRule {
    /// The `seal` values this app knows for a setup field: absent, or "module" (the module's key, as `Sealed` does).
    public static let knownSeals: Set<String> = ["module"]
    /// `seal: device`: a form's sealed field sealed to the person's own iPhone (never a setup field's).
    public static let deviceSeal = "device"

    public static func isDrawable(type: SetupFieldType, seal: String?) -> Bool {
        // The types of the tab redesign are for a module's forms only, never a setup step.
        switch type {
        case .textarea, .emoji, .choice, .people, .other: return false
        // A code is shown, never sealed: one with a `seal` is a newer contract's.
        case .code: return seal == nil
        default:
            guard let seal else { return true }
            return knownSeals.contains(seal)
        }
    }

    /// A field of a module's form: as a setup field (but a `code`), and also a `sealed` one with `seal: device` (forms
    /// only), a `textarea`, an `emoji`, a `choice` and a `people` field.
    public static func isDrawableInForm(type: SetupFieldType, seal: String?) -> Bool {
        // A code is a setup step's only, never a form's.
        if case .other = type { return false }
        if type == .code { return false }
        if type == .sealed && seal == deviceSeal { return true }
        guard let seal else { return true }
        return knownSeals.contains(seal)
    }

    /// Every field of a setup step is one this app draws, and their keys are unique and of the key form.
    public static func isDrawable(_ fields: [SetupField]) -> Bool {
        validKeys(fields.map(\.key)) && fields.allSatisfy { isDrawable(type: $0.type, seal: $0.seal) }
    }

    /// Every key is of the key form `^[a-z][a-z0-9_]{0,31}$` (the manifest's) and no two are the same. The form is
    /// ASCII only, so Swift's `String` equality (canonical equivalence) and byte equality agree on these keys.
    public static func validKeys(_ keys: [String]) -> Bool {
        keys.allSatisfy(DeviceBundle.isKey) && Set(keys).count == keys.count
    }
}

/// The autofill hints a field may carry (`contract.AutocompleteTokens`, `docs/snippets/autocomplete.json`; a test keeps
/// them equal): token → the name of the `UITextContentType` member the app sets. A token this app does not know gets
/// no content type.
public enum Autocomplete {
    public static let tokens: [String: String] = [
        "address-level2": "addressCity",
        "bday": "birthdate",
        "country-name": "countryName",
        "current-password": "password",
        "email": "emailAddress",
        "family-name": "familyName",
        "given-name": "givenName",
        "name": "name",
        "new-password": "newPassword",
        "one-time-code": "oneTimeCode",
        "organization": "organizationName",
        "postal-code": "postalCode",
        "street-address": "fullStreetAddress",
        "tel": "telephoneNumber",
        "url": "URL",
        "username": "username",
    ]

    /// The tokens of a password: such a field is drawn as dots whatever its type.
    public static let passwordTokens: Set<String> = ["current-password", "new-password", "one-time-code"]

    /// Whether a field is entered as dots, with a show button: a field with a password token, and a `secret` or
    /// `sealed` field without a token of another kind (`username`, `email`, `tel`, `url`, `name`...). A sealed login
    /// is still sealed on send, but it is typed as plain visible text.
    public static func isSecureEntry(type: SetupFieldType, autocomplete: String?) -> Bool {
        if let autocomplete, passwordTokens.contains(autocomplete) { return true }
        guard type == .secret || type == .sealed else { return false }
        guard let autocomplete else { return true }
        return tokens[autocomplete] == nil
    }

    /// What an empty text-like field shows inside its input, by its token.
    public enum Prompt: Equatable, Sendable {
        /// A login or a password: it may be typed or picked from the person's saved passwords.
        case passwords
        /// An address: the shape of one.
        case url
    }

    /// The prompt of a field with this token; nil for any other (or none).
    public static func prompt(for autocomplete: String?) -> Prompt? {
        switch autocomplete {
        case "username", "email", "tel", "current-password", "new-password": .passwords
        case "url": .url
        default: nil
        }
    }

    /// The text a `url` field sends: trimmed, and with `https://` in front when it names no scheme (`ipko.pl` becomes
    /// `https://ipko.pl`; a value with `://` is left as it is, the module judges it). Any other field, and an empty
    /// value, come back unchanged. Applied before sealing or binding, so that what the phone binds and what the
    /// module stores are the same text.
    public static func normalized(_ value: String, type: SetupFieldType, autocomplete: String?) -> String {
        guard autocomplete == "url", type != .datetime else { return value }
        let text = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return value }
        return hasScheme(text) ? text : "https://" + text
    }

    /// `scheme://` at the start (RFC 3986's scheme syntax).
    private static func hasScheme(_ text: String) -> Bool {
        guard let range = text.range(of: "://"), let first = text.first, first.isASCII, first.isLetter else { return false }
        return text[..<range.lowerBound].allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || "+-.".contains($0)) }
    }
}

/// The value of a `datetime` field (`contract.ParseDatetime`): an RFC 3339 date-time with its UTC offset, the seconds
/// optional, no fraction of a second, e.g. "2026-12-12T09:00:00+01:00", "2026-12-12T09:00+01:00" or
/// "2026-12-12T08:00Z". The app shows it in the person's time zone and writes what they pick with that zone's offset
/// at that moment.
public enum FormDatetime {
    /// The moment a value names, nil for anything that is not such a date-time (or out of range: February 30, hour
    /// 24, an offset past ±23:59).
    public static func parse(_ value: String) -> Date? {
        let b = Array(value.utf8)
        func digits(_ at: Int, _ count: Int) -> Int? {
            guard at + count <= b.count else { return nil }
            var n = 0
            for byte in b[at ..< at + count] {
                guard (UInt8(ascii: "0") ... UInt8(ascii: "9")).contains(byte) else { return nil }
                n = n * 10 + Int(byte - UInt8(ascii: "0"))
            }
            return n
        }
        func at(_ i: Int, _ c: Character) -> Bool { i < b.count && b[i] == c.asciiValue }
        guard let year = digits(0, 4), at(4, "-"), let month = digits(5, 2), at(7, "-"), let day = digits(8, 2),
              at(10, "T"), let hour = digits(11, 2), at(13, ":"), let minute = digits(14, 2)
        else { return nil }
        var i = 16
        var second = 0
        if at(i, ":") {
            guard let s = digits(i + 1, 2) else { return nil }
            second = s
            i += 3
        }
        var offset = 0
        if at(i, "Z"), i + 1 == b.count {
            offset = 0
        } else if at(i, "+") || at(i, "-"), i + 6 == b.count, let oh = digits(i + 1, 2), at(i + 3, ":"),
                  let om = digits(i + 4, 2), oh <= 23, om <= 59 {
            offset = (oh * 3600 + om * 60) * (at(i, "-") ? -1 : 1)
        } else {
            return nil
        }
        guard (1 ... 12).contains(month), hour <= 23, minute <= 59, second <= 59, let zone = TimeZone(secondsFromGMT: offset)
        else { return nil }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let parts = DateComponents(year: year, month: month, day: day, hour: hour, minute: minute, second: second)
        guard let date = calendar.date(from: parts) else { return nil }
        // The calendar rolls February 30 over to March: a day that does not exist comes back as another one.
        let back = calendar.dateComponents([.year, .month, .day, .hour, .minute, .second], from: date)
        guard back.year == year, back.month == month, back.day == day, back.hour == hour, back.minute == minute,
              back.second == second
        else { return nil }
        return date
    }

    /// `date` as the value of a `datetime` field in `zone`: "2026-12-12T09:00:00+01:00", the offset the zone has at
    /// that moment ("+00:00" for UTC, as the web writes it). Fractions of a second are dropped.
    public static func format(_ date: Date, in zone: TimeZone = .current) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let p = calendar.dateComponents([.year, .month, .day, .hour, .minute, .second], from: date)
        let offset = zone.secondsFromGMT(for: date)
        let abs = Swift.abs(offset)
        func pad(_ n: Int?, _ width: Int = 2) -> String {
            let s = String(n ?? 0)
            return String(repeating: "0", count: max(0, width - s.count)) + s
        }
        return "\(pad(p.year, 4))-\(pad(p.month))-\(pad(p.day))T\(pad(p.hour)):\(pad(p.minute)):\(pad(p.second))"
            + "\(offset < 0 ? "-" : "+")\(pad(abs / 3600)):\(pad(abs % 3600 / 60))"
    }
}
