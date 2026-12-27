import Foundation

/// A text a module's manifest gives per language (`{"ru": …, "en": …}`), or one plain string.
public struct LocalizedText: Sendable, Hashable, Codable {
    /// Language code → text; a plain string is stored under "".
    public var values: [String: String]

    public init(_ values: [String: String]) { self.values = values }

    /// A plain string, the same in every language.
    public init(plain: String) { self.values = ["": plain] }

    /// The text in `language`, as the web's `label()` picks it: that language, else English, else Russian, else any
    /// (the first by key, so the pick is stable). A plain string is used as is. "" when there is none.
    public func text(_ language: String) -> String {
        if let plain = values[""] { return plain }
        return values[language] ?? values["en"] ?? values["ru"] ?? values.keys.sorted().first.flatMap { values[$0] } ?? ""
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let s = try? c.decode(String.self) {
            values = ["": s]
        } else {
            values = try c.decode([String: String].self)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        if values.count == 1, let plain = values[""] {
            try c.encode(plain)
        } else {
            try c.encode(values)
        }
    }
}

/// Whose setup a module keeps: the family's (`account`, the default) or each person's own (`person`).
public enum SetupScope: String, Sendable, Hashable, Codable {
    case account
    case person
}

/// A step of a stepped setup form, with the static note above its fields.
public struct SetupStep: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var note: LocalizedText?

    public init(id: String, note: LocalizedText? = nil) {
        self.id = id
        self.note = note
    }
}

/// Who of the family may use a module (`access` of the owner's modules in `GET /api/account`, and the body and the
/// answer of `PUT /api/account/modules/{id}/access`): everyone, or the owner and the people listed. The owner is never
/// in the list: the hub always lets them in.
public struct ModuleAccess: Sendable, Hashable, Codable {
    public enum Mode: String, Sendable, Hashable, Codable {
        case all
        case selected
    }

    public var mode: Mode
    /// Person ids, empty for `all`.
    public var people: [String]

    enum CodingKeys: String, CodingKey { case mode, people }

    public init(mode: Mode, people: [String] = []) {
        self.mode = mode
        self.people = mode == .selected ? people : []
    }

    /// The whole family.
    public static let all = ModuleAccess(mode: .all)

    /// The owner and these people.
    public static func selected(_ people: [String]) -> ModuleAccess { ModuleAccess(mode: .selected, people: people) }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let mode = try c.decode(Mode.self, forKey: .mode)
        self.init(mode: mode, people: try c.decodeIfPresent([String].self, forKey: .people) ?? [])
    }

    /// `people` only for `selected`, as the hub's route takes it.
    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(mode, forKey: .mode)
        if mode == .selected { try c.encode(people, forKey: .people) }
    }
}

/// A module of the family (`modules` of `GET /api/account`).
public struct AccountModule: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    public var description: String
    /// Switched on for the family.
    public var enabled: Bool
    /// The family's setup is complete; meaningless for a personal setup, whose state is each person's own.
    public var configured: Bool
    /// The module runs (the deployer's view; the status route asks the module).
    public var healthy: Bool
    /// The address an assistant connects to.
    public var mcpURL: String
    public var setupScope: SetupScope
    public var setupSteps: [SetupStep]
    /// The manifest's texts for its setup error codes: code → language → text.
    public var setupErrors: [String: LocalizedText]
    /// The module's own tab (label and icon), when its manifest declares one and the viewer sees it.
    public var tab: ModuleTab?
    /// Who may use it: only in the owner's account (a member's has none), and only on a hub that has per-person
    /// access. Anything this app cannot read is nil.
    public var access: ModuleAccess?

    enum CodingKeys: String, CodingKey {
        case id, name, description, enabled, configured, healthy, tab, access
        case mcpURL = "mcp_url"
        case setupScope = "setup_scope"
        case setupSteps = "setup_steps"
        case setupErrors = "setup_errors"
    }

    public init(id: String, name: String, description: String, enabled: Bool, configured: Bool, healthy: Bool,
                mcpURL: String, setupScope: SetupScope = .account, setupSteps: [SetupStep] = [],
                setupErrors: [String: LocalizedText] = [:], tab: ModuleTab? = nil, access: ModuleAccess? = nil) {
        self.id = id
        self.name = name
        self.description = description
        self.enabled = enabled
        self.configured = configured
        self.healthy = healthy
        self.mcpURL = mcpURL
        self.setupScope = setupScope
        self.setupSteps = setupSteps
        self.setupErrors = setupErrors
        self.tab = tab
        self.access = access
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        enabled = try c.decode(Bool.self, forKey: .enabled)
        configured = try c.decode(Bool.self, forKey: .configured)
        healthy = try c.decode(Bool.self, forKey: .healthy)
        mcpURL = try c.decodeIfPresent(String.self, forKey: .mcpURL) ?? ""
        setupScope = try c.decodeIfPresent(SetupScope.self, forKey: .setupScope) ?? .account
        setupSteps = try c.decodeList([SetupStep].self, forKey: .setupSteps)
        setupErrors = try c.decodeIfPresent([String: LocalizedText].self, forKey: .setupErrors) ?? [:]
        // A tab this app cannot read is no tab: the module's tile and services stay.
        tab = (try? c.decodeIfPresent(ModuleTab.self, forKey: .tab)) ?? nil
        // Likewise an access of a newer contract (an unknown mode, a bad shape) is none: the account still reads.
        access = (try? c.decodeIfPresent(ModuleAccess.self, forKey: .access)) ?? nil
    }

    /// Its name as its tab shows it in `language` (ModuleTab.label), else the manifest's name.
    public func displayName(_ language: String) -> String {
        let label = tab?.label(language) ?? ""
        return label.isEmpty ? name : label
    }

    /// Every person of the family has their own setup of it.
    public var isPersonal: Bool { setupScope == .person }
}

/// A person-scoped module switched off for the family, or hidden from it, that the viewer is still signed in to:
/// they may only sign out of it.
public struct LeavingModule: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    /// Hidden from the family by the superadmin, rather than switched off by the owner.
    public var hidden: Bool

    public init(id: String, name: String, hidden: Bool) {
        self.id = id
        self.name = name
        self.hidden = hidden
    }
}

/// A setup or form field's type (docs/CONTRACT.md, "Field types"); a sealed one is encrypted on the device to the
/// module's key (`SetupState.key`, `ModuleForm.key`). A type of a newer contract decodes as `other`: a client draws no
/// form or setup step that has one (`FieldRule`).
public enum SetupFieldType: Sendable, Hashable, Codable {
    case text
    case secret
    case sealed
    /// A date and time, sent as RFC 3339 with the UTC offset (`FormDatetime`); form fields only.
    case datetime
    /// Multi-line text (≤ 4000 characters, line breaks kept); form fields only.
    case textarea
    /// One emoji; form fields only.
    case emoji
    /// One option id (`FormField.options`); form fields only.
    case choice
    /// Option ids joined by ",", in the options' order; form fields only.
    case people
    /// A type this app does not know, as the hub wrote it.
    case other(String)

    /// A type only a module's form takes (never a setup step), as `datetime` is.
    public var isFormOnly: Bool {
        switch self {
        case .datetime, .textarea, .emoji, .choice, .people: true
        default: false
        }
    }

    public init(wire: String) {
        switch wire {
        case "text": self = .text
        case "secret": self = .secret
        case "sealed": self = .sealed
        case "datetime": self = .datetime
        case "textarea": self = .textarea
        case "emoji": self = .emoji
        case "choice": self = .choice
        case "people": self = .people
        default: self = .other(wire)
        }
    }

    /// The type as the contract writes it.
    public var wire: String {
        switch self {
        case .text: "text"
        case .secret: "secret"
        case .sealed: "sealed"
        case .datetime: "datetime"
        case .textarea: "textarea"
        case .emoji: "emoji"
        case .choice: "choice"
        case .people: "people"
        case .other(let s): s
        }
    }

    public init(from decoder: Decoder) throws {
        self.init(wire: try decoder.singleValueContainer().decode(String.self))
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(wire)
    }
}

/// A field of a module's setup form, and whether it holds a value (never the value).
public struct SetupField: Sendable, Hashable, Codable, Identifiable {
    public var key: String
    public var label: LocalizedText
    public var type: SetupFieldType
    public var required: Bool
    public var set: Bool
    /// The step the field belongs to, when the module declares steps.
    public var step: String?
    /// An autofill hint, one of `Autocomplete.tokens` (e.g. "username"); nil: none.
    public var autocomplete: String?
    /// Where a sealed value is sealed to: nil or "module" (the module's key); any other value is a newer contract's,
    /// and the step is not drawn (`FieldRule`).
    public var seal: String?
    /// One line of plain text under the input, per language (`help`); nil: none.
    public var help: LocalizedText?

    public var id: String { key }

    enum CodingKeys: String, CodingKey { case key, label, type, required, set, step, autocomplete, seal, help }

    public init(key: String, label: LocalizedText, type: SetupFieldType, required: Bool, set: Bool,
                step: String? = nil, autocomplete: String? = nil, seal: String? = nil, help: LocalizedText? = nil) {
        self.key = key
        self.label = label
        self.type = type
        self.required = required
        self.set = set
        self.step = step
        self.autocomplete = autocomplete
        self.seal = seal
        self.help = help
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        label = try c.decode(LocalizedText.self, forKey: .label)
        type = try c.decode(SetupFieldType.self, forKey: .type)
        required = try c.decode(Bool.self, forKey: .required)
        set = try c.decode(Bool.self, forKey: .set)
        step = try c.decodeIfPresent(String.self, forKey: .step)
        autocomplete = try c.decodeIfPresent(String.self, forKey: .autocomplete)
        seal = try c.decodeIfPresent(String.self, forKey: .seal)
        // A help line that does not decode is no help line: the field is drawn without it.
        help = try? c.decodeIfPresent(LocalizedText.self, forKey: .help)
    }
}

/// `GET` and `PUT /api/account/modules/{id}/setup`.
public struct SetupState: Sendable, Hashable, Codable {
    public var fields: [SetupField]
    public var configured: Bool
    /// The module's error code after a failed check, e.g. "invalid_credentials".
    public var error: String?
    /// The step to show.
    public var step: String?
    /// The key to seal the current step's sealed fields to.
    public var key: SealKey?
    /// The manifest's note of `step`.
    public var note: LocalizedText?
    /// The manifest's text of `error`.
    public var errorText: LocalizedText?

    enum CodingKeys: String, CodingKey {
        case fields, configured, error, step, key, note
        case errorText = "error_text"
    }

    public init(fields: [SetupField], configured: Bool, error: String? = nil, step: String? = nil, key: SealKey? = nil,
                note: LocalizedText? = nil, errorText: LocalizedText? = nil) {
        self.fields = fields
        self.configured = configured
        self.error = error
        self.step = step
        self.key = key
        self.note = note
        self.errorText = errorText
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        fields = try c.decodeList([SetupField].self, forKey: .fields)
        configured = try c.decode(Bool.self, forKey: .configured)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        step = try c.decodeIfPresent(String.self, forKey: .step)
        key = try c.decodeIfPresent(SealKey.self, forKey: .key)
        note = try c.decodeIfPresent(LocalizedText.self, forKey: .note)
        errorText = try c.decodeIfPresent(LocalizedText.self, forKey: .errorText)
    }
}

/// `GET /api/account/modules/{id}/status`: the module's own view of the family's (or, personal, the viewer's) setup.
public struct ModuleStatus: Sendable, Hashable, Codable {
    public var configured: Bool
    public var healthy: Bool
    /// The module's short words for what is wrong (at most 200 bytes).
    public var detail: String?

    public init(configured: Bool, healthy: Bool, detail: String? = nil) {
        self.configured = configured
        self.healthy = healthy
        self.detail = detail
    }
}
