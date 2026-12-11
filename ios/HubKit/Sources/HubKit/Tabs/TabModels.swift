import Foundation

// A module's tab (docs/CONTRACT.md, "Tabs"; pkg/contract/tab.go): its label and icon in `GET /api/account`, and the
// document the module writes for the person who opens it, which the app draws with its own components. Every text is
// plain text: never interpret markup in it. The hub has checked the document's rules; decoding here is lenient where
// the contract lets a newer module say more (unknown fields, tones and styles).

/// The manifest's tab of a module (`AccountModule.tab`): its label per language and its icon's name.
public struct ModuleTab: Sendable, Hashable, Codable {
    /// Language code ("en", "ru", "pt-BR") → the tab's label; "en" is always there.
    public var title: [String: String]
    /// One of `TabIcons.names`.
    public var icon: String
    /// The viewer's own pin: the tab shows in their tab bar. Nil when the hub does not say (an older hub, which has no
    /// pins: every tab is in the bar).
    public var pinned: Bool?

    enum CodingKeys: String, CodingKey { case title, icon, pinned }

    public init(title: [String: String], icon: String, pinned: Bool? = nil) {
        self.title = title
        self.icon = icon
        self.pinned = pinned
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = try c.decodeIfPresent([String: String].self, forKey: .title) ?? [:]
        icon = try c.decodeIfPresent(String.self, forKey: .icon) ?? ""
        pinned = try? c.decodeIfPresent(Bool.self, forKey: .pinned)
    }

    /// The label in `language`: that language, else its primary language ("pt" for "pt-BR"), else English, else any
    /// (the first by key). "" when there is none.
    public func label(_ language: String) -> String {
        if let s = title[language] { return s }
        let primary = language.split(separator: "-").first.map(String.init) ?? language
        if let s = title[primary] { return s }
        if let s = title.first(where: { $0.key.split(separator: "-").first.map(String.init) == primary })?.value {
            return s
        }
        return title["en"] ?? title.keys.sorted().first.flatMap { title[$0] } ?? ""
    }

    /// The SF Symbol of `icon`, nil for a name this app does not know.
    public var sfSymbol: String? { TabIcons.sfSymbol(icon) }
}

/// One module in the viewer's tab pins (`GET /api/me/tabs`): a module of the family that declares a tab, with whether it
/// is in this person's tab bar.
public struct TabPin: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    public var pinned: Bool

    public init(id: String, name: String, pinned: Bool) {
        self.id = id
        self.name = name
        self.pinned = pinned
    }

    enum CodingKeys: String, CodingKey { case id, name, pinned }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        pinned = try c.decodeIfPresent(Bool.self, forKey: .pinned) ?? false
    }
}

/// The icons a tab may name, and the SF Symbol the app draws for each: `contract.TabIcons`
/// (`docs/snippets/tab-icons.json`; a test keeps them equal).
public enum TabIcons {
    /// Name → SF Symbol.
    public static let sfSymbols: [String: String] = [
        "airplane": "airplane",
        "alarm": "alarm",
        "banknote": "banknote",
        "bell": "bell",
        "bolt": "bolt",
        "book": "book",
        "calendar": "calendar",
        "car": "car",
        "cart": "cart",
        "chart": "chart.bar",
        "checklist": "checklist",
        "clock": "clock",
        "creditcard": "creditcard",
        "doc": "doc.text",
        "dumbbell": "dumbbell",
        "folder": "folder",
        "fork": "fork.knife",
        "gear": "gearshape",
        "heart": "heart",
        "house": "house",
        "leaf": "leaf",
        "list": "list.bullet",
        "mail": "envelope",
        "map": "map",
        "message": "message",
        "pawprint": "pawprint",
        "people": "person.2",
        "person": "person",
        "phone": "phone",
        "photo": "photo",
        "pill": "pills",
        "school": "graduationcap",
        "star": "star",
        "wallet": "wallet.bifold",
    ]

    /// Every name, sorted.
    public static var names: [String] { sfSymbols.keys.sorted() }

    /// The SF Symbol of a name, nil for one this app does not know (a newer hub's): draw a neutral symbol then.
    public static func sfSymbol(_ name: String) -> String? { sfSymbols[name] }
}

/// `GET /api/account/modules/{id}/tab`: what the tab shows to the viewer, in the language asked for.
public struct TabDocument: Sendable, Hashable, Codable {
    /// The only version this app knows.
    public static let currentVersion = 1

    public var version: Int
    /// The page's large title; nil: the tab's label.
    public var title: String?
    public var sections: [TabSection]
    /// Shown when no section has a row; nil: the app's own empty state.
    public var empty: TabEmpty?
    /// Load the tab again after this many seconds while it is on screen (15...3600); 0: only on open and pull.
    public var refreshAfter: Int
    /// The document's own actions (at most `maxActions`), buttons in the screen's header. One is posted with an empty
    /// `section` and `row`; one with `form` opens that form instead.
    public var actions: [TabAction]

    /// The most document actions the contract allows (`contract.TabMaxDocActions`); the app draws no more.
    public static let maxActions = 2

    enum CodingKeys: String, CodingKey {
        case version, title, sections, empty, actions
        case refreshAfter = "refresh_after"
    }

    public init(version: Int = TabDocument.currentVersion, title: String? = nil, sections: [TabSection],
                empty: TabEmpty? = nil, refreshAfter: Int = 0, actions: [TabAction] = []) {
        self.version = version
        self.title = title
        self.sections = sections
        self.empty = empty
        self.refreshAfter = refreshAfter
        self.actions = actions
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decode(Int.self, forKey: .version)
        title = try c.decodeIfPresent(String.self, forKey: .title).flatMap { $0.isEmpty ? nil : $0 }
        sections = try c.decodeList([TabSection].self, forKey: .sections)
        empty = try c.decodeIfPresent(TabEmpty.self, forKey: .empty)
        refreshAfter = try c.decodeIfPresent(Int.self, forKey: .refreshAfter) ?? 0
        actions = try c.decodeList([TabAction].self, forKey: .actions)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(version, forKey: .version)
        try c.encodeIfPresent(title, forKey: .title)
        try c.encode(sections, forKey: .sections)
        try c.encodeIfPresent(empty, forKey: .empty)
        if refreshAfter != 0 { try c.encode(refreshAfter, forKey: .refreshAfter) }
        if !actions.isEmpty { try c.encode(actions, forKey: .actions) }
    }

    /// No section has a row: show `empty`, else the app's own empty state.
    public var isEmpty: Bool { sections.allSatisfy { $0.rows.isEmpty } }
}

/// A group of rows: a card of a grouped list.
public struct TabSection: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var title: String?
    public var footer: String?
    public var rows: [TabRow]

    enum CodingKeys: String, CodingKey { case id, title, footer, rows }

    public init(id: String, title: String? = nil, footer: String? = nil, rows: [TabRow]) {
        self.id = id
        self.title = title
        self.footer = footer
        self.rows = rows
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decodeIfPresent(String.self, forKey: .title).flatMap { $0.isEmpty ? nil : $0 }
        footer = try c.decodeIfPresent(String.self, forKey: .footer).flatMap { $0.isEmpty ? nil : $0 }
        rows = try c.decodeList([TabRow].self, forKey: .rows)
    }
}

/// One row of a section.
public struct TabRow: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var title: String
    /// A second line.
    public var subtitle: String?
    /// Short trailing text ("in 2 h").
    public var detail: String?
    /// One emoji before the title.
    public var emoji: String?
    public var badge: TabBadge?
    /// https only: a tap shows its host and opens it once the person confirms.
    public var url: String?
    /// What the person can do with the row: swipe actions and a menu.
    public var actions: [TabAction]

    enum CodingKeys: String, CodingKey { case id, title, subtitle, detail, emoji, badge, url, actions }

    public init(id: String, title: String, subtitle: String? = nil, detail: String? = nil, emoji: String? = nil,
                badge: TabBadge? = nil, url: String? = nil, actions: [TabAction] = []) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.detail = detail
        self.emoji = emoji
        self.badge = badge
        self.url = url
        self.actions = actions
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ k: CodingKeys) throws -> String? {
            try c.decodeIfPresent(String.self, forKey: k).flatMap { $0.isEmpty ? nil : $0 }
        }
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        subtitle = try text(.subtitle)
        detail = try text(.detail)
        emoji = try text(.emoji)
        badge = try c.decodeIfPresent(TabBadge.self, forKey: .badge)
        url = try text(.url)
        actions = try c.decodeList([TabAction].self, forKey: .actions)
    }

    /// `url` when it is an https URL whose host shows in ASCII (`LinkHost`); nil for anything else (the hub refuses
    /// those, so this is a guard).
    public var httpsURL: URL? {
        guard let url, let u = URL(string: url), u.scheme?.lowercased() == "https", LinkHost.ascii(u) != nil else {
            return nil
        }
        return u
    }
}

/// The tone of a badge.
public enum TabTone: String, Sendable, Hashable, Codable, CaseIterable {
    case neutral
    case accent
    case success
    case warning
    case danger

    /// An unknown or empty tone is `neutral`.
    public init(from decoder: Decoder) throws {
        self = TabTone(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .neutral
    }
}

/// A short label in a tone, after the row's title.
public struct TabBadge: Sendable, Hashable, Codable {
    public var text: String
    public var tone: TabTone

    enum CodingKeys: String, CodingKey { case text, tone }

    public init(text: String, tone: TabTone = .neutral) {
        self.text = text
        self.tone = tone
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        text = try c.decode(String.self, forKey: .text)
        tone = try c.decodeIfPresent(TabTone.self, forKey: .tone) ?? .neutral
    }
}

/// The style of an action's button.
public enum TabActionStyle: String, Sendable, Hashable, Codable, CaseIterable {
    case `default`
    case destructive

    /// An unknown or empty style is `default`.
    public init(from decoder: Decoder) throws {
        self = TabActionStyle(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .default
    }
}

/// An action of a row or of the whole document. When `confirm` is set, ask it first (an action sheet with a button in
/// `style`). When `form` is set, the action opens that form of the module's manifest (`ModuleForm`) instead of being
/// posted; such an action has no `confirm`.
public struct TabAction: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var title: String
    public var style: TabActionStyle
    public var confirm: String?
    /// The id of the form the action opens.
    public var form: String?

    enum CodingKeys: String, CodingKey { case id, title, style, confirm, form }

    public init(id: String, title: String, style: TabActionStyle = .default, confirm: String? = nil,
                form: String? = nil) {
        self.id = id
        self.title = title
        self.style = style
        self.confirm = confirm
        self.form = form
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        style = try c.decodeIfPresent(TabActionStyle.self, forKey: .style) ?? .default
        confirm = try c.decodeIfPresent(String.self, forKey: .confirm).flatMap { $0.isEmpty ? nil : $0 }
        form = try c.decodeIfPresent(String.self, forKey: .form).flatMap { $0.isEmpty ? nil : $0 }
    }
}

/// The tab's empty state.
public struct TabEmpty: Sendable, Hashable, Codable {
    public var title: String
    public var text: String?

    public init(title: String, text: String? = nil) {
        self.title = title
        self.text = text
    }
}

/// The body of `POST /api/account/modules/{id}/tab/action`: an action of a row of the document the viewer was shown,
/// or of the document itself (`section` and `row` both ""). It also names the action that opened a form.
public struct TabActionRequest: Sendable, Hashable, Codable {
    public var section: String
    public var row: String
    public var action: String

    public init(section: String, row: String, action: String) {
        self.section = section
        self.row = row
        self.action = action
    }

    /// A document action: no section, no row.
    public static func document(_ action: String) -> TabActionRequest {
        TabActionRequest(section: "", row: "", action: action)
    }
}

/// The answer of a tab action: the tab as it is now (nil: load it again) and an optional short confirmation.
public struct TabActionResult: Sendable, Hashable, Codable {
    public var document: TabDocument?
    public var toast: String?

    public init(document: TabDocument? = nil, toast: String? = nil) {
        self.document = document
        self.toast = toast
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        document = try c.decodeIfPresent(TabDocument.self, forKey: .document)
        toast = try c.decodeIfPresent(String.self, forKey: .toast).flatMap { $0.isEmpty ? nil : $0 }
    }

    enum CodingKeys: String, CodingKey { case document, toast }
}
