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
        "plus": "plus",
        "school": "graduationcap",
        "star": "star",
        "wallet": "wallet.bifold",
        // Statuses (drawn bare, filled, in their tone: `statusNames`).
        "done": "checkmark.circle.fill",
        "failed": "xmark.circle.fill",
        "skipped": "minus.circle.fill",
        "attention": "exclamationmark.triangle.fill",
        "waiting": "hourglass.circle.fill",
        // Objects and verbs.
        "laptop": "laptopcomputer",
        "server": "server.rack",
        "link": "link",
        "key": "key",
        "faceid": "faceid",
        "pencil": "pencil",
        "trash": "trash",
        "eye": "eye",
        "checkmark": "checkmark",
        "pause": "pause",
        "play": "play",
        "pin": "pin",
        "qrcode": "qrcode.viewfinder",
        "reset": "arrow.counterclockwise",
        "disconnect": "xmark.circle",
        "globe": "globe",
        "screen": "display",
        "power": "power",
        "moon": "moon",
        "download": "arrow.down.circle",
        "share": "square.and.arrow.up",
        "copy": "doc.on.doc",
        // File types: drawn in their own tint as a lead (`tints`).
        "file": "doc",
        "file-pdf": "doc.text",
        "file-image": "photo",
        "file-archive": "archivebox",
        "file-sheet": "tablecells",
        "file-doc": "doc.text",
        "file-text": "doc.plaintext",
        "file-audio": "waveform",
        "file-video": "film",
    ]

    /// The names with a colour of their own (`contract.TabIcon.Tint`): as a lead, the symbol is drawn in its tint on
    /// the neutral tile, whatever the lead's tone; in menus and on buttons it takes their colour, as every icon does.
    public static let tints: [String: TabTint] = [
        "file": TabTint(light: 0x8E8E93, dark: 0x8E8E93),
        "file-pdf": TabTint(light: 0xFF3B30, dark: 0xFF453A),
        "file-image": TabTint(light: 0xBF5AF2, dark: 0xBF5AF2),
        "file-archive": TabTint(light: 0xA2845E, dark: 0xAC8E68),
        "file-sheet": TabTint(light: 0x30D158, dark: 0x30D158),
        "file-doc": TabTint(light: 0x0A84FF, dark: 0x0A84FF),
        "file-text": TabTint(light: 0x8E8E93, dark: 0x8E8E93),
        "file-audio": TabTint(light: 0xFF375F, dark: 0xFF375F),
        "file-video": TabTint(light: 0x5E5CE6, dark: 0x5E5CE6),
    ]

    /// The names marked `status: true` in the contract: a row's lead draws them bare (no tile), filled, in their tone.
    public static let statusNames: Set<String> = ["done", "failed", "skipped", "attention", "waiting"]

    /// Every name, sorted.
    public static var names: [String] { sfSymbols.keys.sorted() }

    /// The SF Symbol of a name, nil for one this app does not know (a newer hub's): draw a neutral symbol then.
    public static func sfSymbol(_ name: String) -> String? { sfSymbols[name] }

    /// The name is a status symbol (drawn bare in a row's lead).
    public static func isStatus(_ name: String) -> Bool { statusNames.contains(name) }

    /// The name's own colour, nil for one drawn in its tone.
    public static func tint(_ name: String) -> TabTint? { tints[name] }
}

/// A symbol's own colour in the light and the dark appearance (`contract.TabTint`, `"#RRGGBB"` on the wire).
public struct TabTint: Sendable, Hashable {
    /// 0xRRGGBB.
    public var light: UInt32
    public var dark: UInt32

    public init(light: UInt32, dark: UInt32) {
        self.light = light
        self.dark = dark
    }

    /// `#RRGGBB` → 0xRRGGBB; nil for anything else.
    public static func hex(_ text: String) -> UInt32? {
        guard text.count == 7, text.first == "#" else { return nil }
        return UInt32(text.dropFirst(), radix: 16)
    }
}

/// What a row's (and a page's) leading slot draws in place of an emoji (`contract.TabLead`): a `TabIcons` symbol in a
/// tone, or a monogram in a colour of the people palette. The hub allows exactly one of `symbol` and `monogram`.
public struct TabLead: Sendable, Hashable, Codable {
    /// A `TabIcons` name.
    public var symbol: String?
    /// The symbol's tone; `neutral` when empty or unknown.
    public var tone: TabTone
    /// One or two letters or digits; the apps upper-case them.
    public var monogram: String?
    /// The monogram's colour key: `PeoplePalette.index(for: key)`; nil: the row's id.
    public var key: String?

    enum CodingKeys: String, CodingKey { case symbol, tone, monogram, key }

    public init(symbol: String? = nil, tone: TabTone = .neutral, monogram: String? = nil, key: String? = nil) {
        self.symbol = symbol
        self.tone = tone
        self.monogram = monogram
        self.key = key
    }

    /// A symbol in a tone.
    public static func symbol(_ name: String, tone: TabTone = .neutral) -> TabLead { TabLead(symbol: name, tone: tone) }

    /// A monogram coloured by `key` (nil: the row's id).
    public static func monogram(_ text: String, key: String? = nil) -> TabLead { TabLead(monogram: text, key: key) }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ k: CodingKeys) -> String? {
            (try? c.decodeIfPresent(String.self, forKey: k))?.flatMap { $0.isEmpty ? nil : $0 }
        }
        symbol = text(.symbol)
        tone = (try? c.decodeIfPresent(TabTone.self, forKey: .tone)) ?? .neutral
        monogram = text(.monogram)
        key = text(.key)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(symbol, forKey: .symbol)
        if tone != .neutral { try c.encode(tone, forKey: .tone) }
        try c.encodeIfPresent(monogram, forKey: .monogram)
        try c.encodeIfPresent(key, forKey: .key)
    }

    /// What the app draws: a monogram (its first two characters, upper-cased) or a symbol this app knows; nil for a
    /// lead it cannot draw (neither, or a symbol of a newer hub), where the row's emoji, if any, is drawn instead.
    public var drawable: Drawable? {
        if let monogram {
            let text = String(monogram.prefix(2)).uppercased()
            return text.isEmpty ? nil : .monogram(text, key: key)
        }
        if let symbol, let sf = TabIcons.sfSymbol(symbol) {
            if let tint = TabIcons.tint(symbol) { return .tinted(sf, tint: tint) }
            return .symbol(sf, tone: tone, status: TabIcons.isStatus(symbol))
        }
        return nil
    }

    /// A lead as drawn.
    public enum Drawable: Sendable, Hashable {
        /// The letters, and the palette key (nil: the row's id).
        case monogram(String, key: String?)
        /// The SF Symbol, its tone, and whether it is a status (bare, no tile).
        case symbol(String, tone: TabTone, status: Bool)
        /// The SF Symbol in its own colour on the neutral tile (a file type), whatever the lead's tone.
        case tinted(String, tint: TabTint)
    }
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
    /// What waits for the person (at most one): a card above the sections, under the hub's own header «Ждёт вас»
    /// (UI0 §1.1). Nil: none, and from a hub that predates it.
    public var attention: TabAttention?

    /// The most document actions the contract allows (`contract.TabMaxDocActions`); the app draws no more.
    public static let maxActions = 2

    enum CodingKeys: String, CodingKey {
        case version, title, sections, empty, actions, attention
        case refreshAfter = "refresh_after"
    }

    public init(version: Int = TabDocument.currentVersion, title: String? = nil, sections: [TabSection],
                empty: TabEmpty? = nil, refreshAfter: Int = 0, actions: [TabAction] = [],
                attention: TabAttention? = nil) {
        self.version = version
        self.title = title
        self.sections = sections
        self.empty = empty
        self.refreshAfter = refreshAfter
        self.actions = actions
        self.attention = attention
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decode(Int.self, forKey: .version)
        title = try c.decodeIfPresent(String.self, forKey: .title).flatMap { $0.isEmpty ? nil : $0 }
        sections = try c.decodeList([TabSection].self, forKey: .sections)
        empty = try c.decodeIfPresent(TabEmpty.self, forKey: .empty)
        refreshAfter = try c.decodeIfPresent(Int.self, forKey: .refreshAfter) ?? 0
        actions = try c.decodeList([TabAction].self, forKey: .actions)
        // A card the app cannot read is left out, never the whole tab.
        attention = try? c.decodeIfPresent(TabAttention.self, forKey: .attention)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(version, forKey: .version)
        try c.encodeIfPresent(title, forKey: .title)
        try c.encode(sections, forKey: .sections)
        try c.encodeIfPresent(empty, forKey: .empty)
        if refreshAfter != 0 { try c.encode(refreshAfter, forKey: .refreshAfter) }
        if !actions.isEmpty { try c.encode(actions, forKey: .actions) }
        try c.encodeIfPresent(attention, forKey: .attention)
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
    /// Show only the first `preview` rows and a «Show all (N)» row that opens the section's own page, when the section
    /// has more than `preview + 1` rows; 0: every row.
    public var preview: Int
    /// A magnifier in the section's header opens its own page with the search focused (UI0 §1.3); nil: no search.
    public var search: TabSearch?
    /// What a phone shows instead (UI0 §1.4); the app is always a phone.
    public var phone: TabSectionPhone?

    enum CodingKeys: String, CodingKey { case id, title, footer, rows, preview, search, phone }

    public init(id: String, title: String? = nil, footer: String? = nil, rows: [TabRow], preview: Int = 0,
                search: TabSearch? = nil, phone: TabSectionPhone? = nil) {
        self.id = id
        self.title = title
        self.footer = footer
        self.rows = rows
        self.preview = preview
        self.search = search
        self.phone = phone
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decodeIfPresent(String.self, forKey: .title).flatMap { $0.isEmpty ? nil : $0 }
        footer = try c.decodeIfPresent(String.self, forKey: .footer).flatMap { $0.isEmpty ? nil : $0 }
        rows = try c.decodeList([TabRow].self, forKey: .rows)
        preview = max(0, (try? c.decodeIfPresent(Int.self, forKey: .preview)) ?? 0)
        search = (try? c.decodeIfPresent(TabSearch.self, forKey: .search)) ?? nil
        phone = try? c.decodeIfPresent(TabSectionPhone.self, forKey: .phone)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encodeIfPresent(title, forKey: .title)
        try c.encodeIfPresent(footer, forKey: .footer)
        try c.encode(rows, forKey: .rows)
        if preview > 0 { try c.encode(preview, forKey: .preview) }
        try c.encodeIfPresent(search, forKey: .search)
        try c.encodeIfPresent(phone, forKey: .phone)
    }

    /// The footer a phone shows: the phone variant's, else the section's own.
    public var phoneFooter: String? { phone?.footer ?? footer }

    /// The rows the tab shows when `preview` folds the section: the first `preview`, or nil when every row shows (no
    /// preview, or at most one row more than it).
    public var previewRows: [TabRow]? {
        guard preview > 0, rows.count > preview + 1 else { return nil }
        return Array(rows.prefix(preview))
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
    /// Who the row is for (at most `TabLimits.maxPeople`); drawn as chips at the end of the meta line.
    public var people: [TabPerson]
    /// The row has a page of its own (`GET …/tab/page`): a tap opens it. With a `url` too, the page wins.
    public var page: Bool
    /// A symbol or a monogram in the leading slot; an app that draws it ignores `emoji` (kept for older apps).
    public var lead: TabLead?
    /// The id of one of `actions` that a tap on the row runs (never with `page` or `url`).
    public var tap: String?
    /// The app's snapshot only: the row had a link, not kept on disk (`HubSnapshot.setTab`). It is drawn as a link
    /// and opens nothing until the fresh document brings the link back.
    public var linkHeld: Bool

    enum CodingKeys: String, CodingKey {
        case id, title, subtitle, detail, emoji, badge, url, actions, people, page, lead, tap
        case linkHeld = "link_held"
    }

    public init(id: String, title: String, subtitle: String? = nil, detail: String? = nil, emoji: String? = nil,
                badge: TabBadge? = nil, url: String? = nil, actions: [TabAction] = [], people: [TabPerson] = [],
                page: Bool = false, lead: TabLead? = nil, tap: String? = nil, linkHeld: Bool = false) {
        self.linkHeld = linkHeld
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.detail = detail
        self.emoji = emoji
        self.badge = badge
        self.url = url
        self.actions = actions
        self.people = people
        self.page = page
        self.lead = lead
        self.tap = tap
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
        people = try c.decodeList([TabPerson].self, forKey: .people)
        page = try c.decodeIfPresent(Bool.self, forKey: .page) ?? false
        lead = try? c.decodeIfPresent(TabLead.self, forKey: .lead)
        tap = try text(.tap)
        linkHeld = url == nil && ((try? c.decodeIfPresent(Bool.self, forKey: .linkHeld)) ?? nil) == true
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
    /// A name of `TabIcons`: a document action with one is a round icon button in the header (its title is the
    /// accessibility label).
    public var icon: String?
    /// The apps copy this text and say «Скопировано»; nothing is posted (UI0 §1.2).
    public var copy: String?
    /// The apps open this https link (R9); nothing is posted.
    public var url: String?
    /// The apps open this live session of the module (`l-` and 16 hex digits); nothing is posted.
    public var live: String?
    /// The id of a manifest export: the iPhone app moves the row's login, or the ticked ones of the document's list,
    /// to another app (the action kind `export`); nothing is posted.
    public var export: String?
    /// The app's snapshot only: an action the app runs itself (`copy`, `url`, `live`) whose payload is not kept on
    /// disk (`HubSnapshot.setTab`). It is drawn where it was and does nothing until the fresh document.
    public var held: Bool

    enum CodingKeys: String, CodingKey { case id, title, style, confirm, form, icon, copy, url, live, export, held }

    public init(id: String, title: String, style: TabActionStyle = .default, confirm: String? = nil,
                form: String? = nil, icon: String? = nil, copy: String? = nil, url: String? = nil,
                live: String? = nil, export: String? = nil, held: Bool = false) {
        self.held = held
        self.id = id
        self.title = title
        self.style = style
        self.confirm = confirm
        self.form = form
        self.icon = icon
        self.copy = copy
        self.url = url
        self.live = live
        self.export = export
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        icon = try c.decodeIfPresent(String.self, forKey: .icon).flatMap { $0.isEmpty ? nil : $0 }
        style = try c.decodeIfPresent(TabActionStyle.self, forKey: .style) ?? .default
        confirm = try c.decodeIfPresent(String.self, forKey: .confirm).flatMap { $0.isEmpty ? nil : $0 }
        form = try c.decodeIfPresent(String.self, forKey: .form).flatMap { $0.isEmpty ? nil : $0 }
        func text(_ k: CodingKeys) -> String? {
            (try? c.decodeIfPresent(String.self, forKey: k))?.flatMap { $0.isEmpty ? nil : $0 }
        }
        copy = text(.copy)
        url = text(.url)
        live = text(.live)
        export = text(.export)
        held = ((try? c.decodeIfPresent(Bool.self, forKey: .held)) ?? nil) == true && copy == nil && url == nil
            && live == nil
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(title, forKey: .title)
        if style != .default { try c.encode(style, forKey: .style) }
        try c.encodeIfPresent(confirm, forKey: .confirm)
        try c.encodeIfPresent(form, forKey: .form)
        try c.encodeIfPresent(icon, forKey: .icon)
        try c.encodeIfPresent(copy, forKey: .copy)
        try c.encodeIfPresent(url, forKey: .url)
        try c.encodeIfPresent(live, forKey: .live)
        try c.encodeIfPresent(export, forKey: .export)
        if held { try c.encode(held, forKey: .held) }
    }

    /// What a tap does that the app handles itself, with no request to the module (UI0 §1.2). The contract allows
    /// one of `form`, `copy`, `url`, `live` and `export`; should a document carry more, the first of `copy`, `url`,
    /// `live`, `export` wins (a form has no kind here). Nil: the action is posted, or opens its form.
    public var kind: Kind? {
        if form != nil { return nil }
        if let copy { return .copy(copy) }
        if let url { return TabAction.httpsURL(url).map { .url($0) } }
        if let live, TabAction.isLiveSession(live) { return .live(live) }
        if let export, DeviceBundle.isKey(export) { return .export(export) }
        return nil
    }

    /// The kinds of `kind`.
    public enum Kind: Sendable, Hashable {
        case copy(String)
        case url(URL)
        case live(String)
        /// The id of a manifest export.
        case export(String)
    }

    /// A live session id: `^l-[0-9a-f]{16}$` (`contract.LiveSessionPattern`).
    public static func isLiveSession(_ id: String) -> Bool {
        guard id.count == 18, id.hasPrefix("l-") else { return false }
        return id.dropFirst(2).allSatisfy { ("0"..."9").contains($0) || ("a"..."f").contains($0) }
    }

    /// `text` as an https URL whose host shows in ASCII (`LinkHost`), with no credentials; nil for anything else (the
    /// hub refuses those, so this is a guard).
    public static func httpsURL(_ text: String) -> URL? {
        guard text.utf8.count <= 2048, let u = URL(string: text), u.scheme?.lowercased() == "https",
              u.user == nil, u.password == nil, LinkHost.ascii(u) != nil else { return nil }
        return u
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
    /// The hub's id of the confirmation this action or form just asked for (`confirm`): the app opens it in place
    /// instead of showing the toast. Nil: none (and from a hub that predates it).
    public var confirm: String?
    /// A live session the action just made (UI0 §1.2): the app opens its viewer instead of the toast. Nil: none, a
    /// malformed id, and from a hub that predates it.
    public var live: String?
    /// The rev of `document` (hub `tab_etag`): a later read of the same bytes is a 304.
    public var documentRev: String?
    /// The row's page right after the action (asked for with `page=1`, hub `tab_action_page`).
    public var page: TabPage?
    public var pageRev: String?
    /// The row is gone after the action: its page goes back to the list.
    public var pageGone: Bool

    public init(document: TabDocument? = nil, toast: String? = nil, confirm: String? = nil, live: String? = nil,
                documentRev: String? = nil, page: TabPage? = nil, pageRev: String? = nil, pageGone: Bool = false) {
        self.document = document
        self.toast = toast
        self.confirm = confirm
        self.live = live
        self.documentRev = documentRev
        self.page = page
        self.pageRev = pageRev
        self.pageGone = pageGone
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        document = try c.decodeIfPresent(TabDocument.self, forKey: .document)
        toast = try c.decodeIfPresent(String.self, forKey: .toast).flatMap { $0.isEmpty ? nil : $0 }
        confirm = (try? c.decodeIfPresent(String.self, forKey: .confirm))?.flatMap { $0.isEmpty ? nil : $0 }
        live = (try? c.decodeIfPresent(String.self, forKey: .live))?.flatMap { TabAction.isLiveSession($0) ? $0 : nil }
        func rev(_ key: CodingKeys) -> String? {
            (try? c.decodeIfPresent(String.self, forKey: key))?.flatMap { $0.isEmpty ? nil : $0 }
        }
        documentRev = document == nil ? nil : rev(.documentRev)
        // A page that does not decode is as none: the app reads it itself.
        page = (try? c.decodeIfPresent(TabPage.self, forKey: .page)) ?? nil
        pageRev = page == nil ? nil : rev(.pageRev)
        pageGone = page == nil && ((try? c.decodeIfPresent(Bool.self, forKey: .pageGone)) ?? nil) == true
    }

    enum CodingKeys: String, CodingKey {
        case document, toast, confirm, live, page
        case documentRev = "document_rev"
        case pageRev = "page_rev"
        case pageGone = "page_gone"
    }
}

/// The limits of the tab redesign's contract that the app enforces when it draws.
public enum TabLimits {
    /// `contract.TabMaxPeople`: people on a row, in a people block, and options of a people field.
    public static let maxPeople = 8
    /// `contract.TabMaxBlocks`.
    public static let maxBlocks = 12
    /// `contract.TabMaxSteps`.
    public static let maxSteps = 10
}

/// `GET /api/account/modules/{id}/tab/page?section=&row=`: one row's own screen.
public struct TabPage: Sendable, Hashable, Codable {
    public var version: Int
    /// Shown on a 64 pt tile left of the title.
    public var emoji: String?
    public var title: String
    /// Under the title, e.g. "today, 21:15".
    public var subtitle: String?
    /// Before the subtitle.
    public var badge: TabBadge?
    /// Drawn in order, each a titled card (`TabLimits.maxBlocks`).
    public var blocks: [TabBlock]
    /// The first is a filled button, a destructive one a red text button under them.
    public var actions: [TabAction]
    /// "Edit" at the top right; has a `form`.
    public var edit: TabAction?
    /// A symbol or a monogram on the 64 pt tile, in place of `emoji`.
    public var lead: TabLead?

    enum CodingKeys: String, CodingKey { case version, emoji, title, subtitle, badge, blocks, actions, edit, lead }

    public init(version: Int = TabDocument.currentVersion, emoji: String? = nil, title: String,
                subtitle: String? = nil, badge: TabBadge? = nil, blocks: [TabBlock] = [], actions: [TabAction] = [],
                edit: TabAction? = nil, lead: TabLead? = nil) {
        self.version = version
        self.emoji = emoji
        self.title = title
        self.subtitle = subtitle
        self.badge = badge
        self.blocks = blocks
        self.actions = actions
        self.edit = edit
        self.lead = lead
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(Int.self, forKey: .version) ?? TabDocument.currentVersion
        emoji = try c.decodeIfPresent(String.self, forKey: .emoji).flatMap { $0.isEmpty ? nil : $0 }
        title = try c.decode(String.self, forKey: .title)
        subtitle = try c.decodeIfPresent(String.self, forKey: .subtitle).flatMap { $0.isEmpty ? nil : $0 }
        badge = try c.decodeIfPresent(TabBadge.self, forKey: .badge)
        blocks = try c.decodeList([TabBlock].self, forKey: .blocks)
        actions = try c.decodeList([TabAction].self, forKey: .actions)
        edit = try c.decodeIfPresent(TabAction.self, forKey: .edit)
        lead = try? c.decodeIfPresent(TabLead.self, forKey: .lead)
    }
}

/// One card of a page. A `type` this app does not know is kept as it is and not drawn (`kind` is nil).
public struct TabBlock: Sendable, Hashable, Codable {
    public enum Kind: String, Sendable, Hashable {
        case text
        case facts
        case people
        /// A code to read, copy or scan (UI0 §1.5): `text` is what the QR encodes, `caption` what a person reads.
        case qr
        /// Numbered steps.
        case steps
    }

    public var type: String
    /// The card's header.
    public var title: String?
    /// `text`: line breaks kept, selectable.
    public var text: String?
    /// `facts`.
    public var facts: [TabFact]
    /// `people`: larger chips.
    public var people: [TabPerson]
    /// `qr`: the code a person reads and types, drawn in mono; nil: `text` is drawn.
    public var caption: String?
    /// `steps`: the steps, in order.
    public var steps: [String]
    /// `steps`: what a phone shows instead.
    public var phone: TabBlockPhone?

    enum CodingKeys: String, CodingKey { case type, title, text, facts, people, caption, steps, phone }

    public init(type: String, title: String? = nil, text: String? = nil, facts: [TabFact] = [],
                people: [TabPerson] = [], caption: String? = nil, steps: [String] = [], phone: TabBlockPhone? = nil) {
        self.type = type
        self.title = title
        self.text = text
        self.facts = facts
        self.people = people
        self.caption = caption
        self.steps = steps
        self.phone = phone
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        type = try c.decode(String.self, forKey: .type)
        title = try c.decodeIfPresent(String.self, forKey: .title).flatMap { $0.isEmpty ? nil : $0 }
        text = try c.decodeIfPresent(String.self, forKey: .text)
        facts = try c.decodeList([TabFact].self, forKey: .facts)
        people = try c.decodeList([TabPerson].self, forKey: .people)
        caption = (try? c.decodeIfPresent(String.self, forKey: .caption))?.flatMap { $0.isEmpty ? nil : $0 }
        steps = ((try? c.decodeIfPresent([String].self, forKey: .steps)) ?? nil) ?? []
        phone = try? c.decodeIfPresent(TabBlockPhone.self, forKey: .phone)
    }

    /// The steps a phone shows: the phone variant's, else the block's own (`contract.TabMaxSteps` at most).
    public var phoneSteps: [String] {
        let shown = phone?.steps.isEmpty == false ? phone?.steps ?? steps : steps
        return Array(shown.prefix(TabLimits.maxSteps))
    }

    /// The block's kind; nil for a type of a newer contract (skipped).
    public var kind: Kind? { Kind(rawValue: type) }

    /// The card has what its kind draws.
    public var isDrawable: Bool {
        switch kind {
        case .text: !(text ?? "").isEmpty
        case .facts: !facts.isEmpty
        case .people: !people.isEmpty
        case .qr: !(text ?? "").isEmpty
        case .steps: !phoneSteps.isEmpty
        case nil: false
        }
    }
}

/// A label and its value, one line of a facts card.
public struct TabFact: Sendable, Hashable, Codable {
    public var label: String
    public var value: String
    /// The value in the monospaced face, selectable, under its label on a phone (UI0 §1.6).
    public var mono: Bool

    public init(label: String, value: String, mono: Bool = false) {
        self.label = label
        self.value = value
        self.mono = mono
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
        value = try c.decodeIfPresent(String.self, forKey: .value) ?? ""
        mono = (try? c.decodeIfPresent(Bool.self, forKey: .mono)) ?? false
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(label, forKey: .label)
        try c.encode(value, forKey: .value)
        if mono { try c.encode(mono, forKey: .mono) }
    }

    enum CodingKeys: String, CodingKey { case label, value, mono }
}

/// The attention card of a tab (`TabDocument.attention`, UI0 §1.1): the title (up to three lines), whose words the
/// subtitle names, the tone's status glyph and one action of any kind, its title the button's label.
public struct TabAttention: Sendable, Hashable, Codable {
    public var title: String
    public var subtitle: String?
    /// `warning` (also when empty or unknown) or `danger`.
    public var tone: TabTone
    public var action: TabAction
    /// The app's snapshot only (`placeholder`): the words are stand-ins, drawn as still bars.
    public var isPlaceholder: Bool

    enum CodingKeys: String, CodingKey { case title, subtitle, tone, action, isPlaceholder = "placeholder" }

    public init(title: String, subtitle: String? = nil, tone: TabTone = .warning, action: TabAction,
                isPlaceholder: Bool = false) {
        self.title = title
        self.subtitle = subtitle
        self.tone = tone == .danger ? .danger : .warning
        self.action = action
        self.isPlaceholder = isPlaceholder
    }

    /// The card as the snapshot may keep it: that one waited, its tone, and the room it took. Its words are a module's
    /// or an assistant's own and may hold a code, so each letter becomes a stand-in of about its width (the lines break
    /// where they did). Its action names no row, so a module could not tell a tap on yesterday's card from one on
    /// today's: it is held, whatever it does.
    public var placeholder: TabAttention {
        func masked(_ text: String) -> String {
            String(text.map { c in
                if c.isNewline { return "\n" }
                if c.isWhitespace { return " " }
                return c.unicodeScalars.first?.properties.isIdeographic == true ? "\u{4E00}" : "x"
            })
        }
        return TabAttention(title: masked(title), subtitle: subtitle.map(masked), tone: tone,
                            action: TabAction(id: "placeholder", title: masked(action.title), icon: action.icon, held: true),
                            isPlaceholder: true)
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = try c.decode(String.self, forKey: .title)
        subtitle = (try? c.decodeIfPresent(String.self, forKey: .subtitle))?.flatMap { $0.isEmpty ? nil : $0 }
        tone = (try? c.decodeIfPresent(TabTone.self, forKey: .tone)) == .danger ? .danger : .warning
        action = try c.decode(TabAction.self, forKey: .action)
        isPlaceholder = ((try? c.decodeIfPresent(Bool.self, forKey: .isPlaceholder)) ?? nil) == true
    }
}

/// A section's search (`TabSection.search`): `true`, or a placeholder of up to 40 characters. `false` and `""` are no
/// search (decoded as nil by the section).
public enum TabSearch: Sendable, Hashable, Codable {
    /// `true`: the hub's own placeholder.
    case on
    /// The module's placeholder.
    case placeholder(String)

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let on = try? c.decode(Bool.self), on {
            self = .on
        } else if let text = try? c.decode(String.self), !text.isEmpty {
            self = .placeholder(text)
        } else {
            throw DecodingError.dataCorruptedError(in: c, debugDescription: "no search")
        }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .on: try c.encode(true)
        case .placeholder(let text): try c.encode(text)
        }
    }

    /// The module's placeholder; nil: the hub's own.
    public var placeholder: String? {
        if case .placeholder(let text) = self { return text }
        return nil
    }
}

/// `TabSection.phone`: what a phone shows in place of the section's own words.
public struct TabSectionPhone: Sendable, Hashable, Codable {
    public var footer: String?

    public init(footer: String? = nil) { self.footer = footer }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        footer = (try? c.decodeIfPresent(String.self, forKey: .footer))?.flatMap { $0.isEmpty ? nil : $0 }
    }

    enum CodingKeys: String, CodingKey { case footer }
}

/// `TabBlock.phone` (a `steps` block): the steps a phone shows instead.
public struct TabBlockPhone: Sendable, Hashable, Codable {
    public var steps: [String]

    public init(steps: [String]) { self.steps = steps }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        steps = ((try? c.decodeIfPresent([String].self, forKey: .steps)) ?? nil) ?? []
    }

    enum CodingKeys: String, CodingKey { case steps }
}
