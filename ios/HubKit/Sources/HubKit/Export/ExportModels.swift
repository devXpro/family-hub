import Foundation

// Export of a module's sealed logins to another app (docs/CONTRACT.md "Tabs", the action kind `export`): a tab action
// with `export` names one of the manifest's exports; the app asks the hub for the list (`ids` absent) or for the
// bundles of the ids the person ticked, opens them on this iPhone after one Face ID and hands the logins to the
// system's Credential Exchange. Only the app's session may ask (`device_required` otherwise). The mapping of a bundle's
// fields comes from the hub's copy of the manifest, never from the module's answer.

/// A manifest export (Go's `contract.Export`): which forms' bundles it takes and which of their fields are the
/// addresses, the username and the password.
public struct ExportMapping: Sendable, Hashable, Codable {
    /// `contract.ExportPassword`: the only kind there is.
    public static let password = "password"

    public var kind: String
    /// The forms whose bundles it takes (1 to 4).
    public var forms: [String]
    /// A text field: one or more addresses.
    public var url: String
    /// A text or device-sealed field; nil: no username.
    public var username: String?
    /// A device-sealed field.
    public var password: String

    public init(kind: String = ExportMapping.password, forms: [String], url: String, username: String? = nil,
                password: String) {
        self.kind = kind
        self.forms = forms
        self.url = url
        self.username = username
        self.password = password
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decode(String.self, forKey: .kind)
        forms = try c.decodeList([String].self, forKey: .forms)
        url = try c.decode(String.self, forKey: .url)
        username = try c.decodeIfPresent(String.self, forKey: .username).flatMap { $0.isEmpty ? nil : $0 }
        password = try c.decode(String.self, forKey: .password)
    }

    enum CodingKeys: String, CodingKey { case kind, forms, url, username, password }

    /// The app can run it: a kind it knows, keys of the key form, and `url`, `username` and `password` three
    /// different fields (a mapping that names the password as the username or the website would move it into a
    /// field that is not secret).
    public var isUsable: Bool {
        kind == Self.password && !forms.isEmpty && forms.allSatisfy(DeviceBundle.isKey)
            && DeviceBundle.isKey(url) && DeviceBundle.isKey(password) && (username.map(DeviceBundle.isKey) ?? true)
            && url != password && username != url && username != password
    }
}

/// The body of `POST /api/account/modules/{id}/tab/export`: the action that asks (a row's or a page's, or the
/// document's with `section` and `row` ""), the export it names, and the ids whose bundles it wants (nil: the list).
public struct TabExportRequest: Sendable, Hashable, Codable {
    /// `contract.TabMaxExportIDs`: the most ids of one bundles call.
    public static let maxIDs = 50

    public var section: String
    public var row: String
    public var action: String
    public var export: String
    public var ids: [String]?

    public init(section: String, row: String, action: String, export: String, ids: [String]? = nil) {
        self.section = section
        self.row = row
        self.action = action
        self.export = export
        self.ids = ids
    }

    /// The action `opener` names, asking for `ids` (nil: the list).
    public init(_ opener: TabActionRequest, export: String, ids: [String]? = nil) {
        self.init(section: opener.section, row: opener.row, action: opener.action, export: export, ids: ids)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(section, forKey: .section)
        try c.encode(row, forKey: .row)
        try c.encode(action, forKey: .action)
        try c.encode(export, forKey: .export)
        try c.encodeIfPresent(ids, forKey: .ids)
    }

    enum CodingKeys: String, CodingKey { case section, row, action, export, ids }
}

/// One entry of the list: what the checklist shows.
public struct TabExportListItem: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var title: String
    public var subtitle: String?

    public init(id: String, title: String, subtitle: String? = nil) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        subtitle = try c.decodeIfPresent(String.self, forKey: .subtitle).flatMap { $0.isEmpty ? nil : $0 }
    }

    enum CodingKeys: String, CodingKey { case id, title, subtitle }
}

/// The hub's answer to a list call: the manifest's export and the module's entries.
public struct TabExportList: Sendable, Hashable, Codable {
    public var export: ExportMapping
    public var items: [TabExportListItem]

    public init(export: ExportMapping, items: [TabExportListItem]) {
        self.export = export
        self.items = items
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        export = try c.decode(ExportMapping.self, forKey: .export)
        items = try c.decodeList([TabExportListItem].self, forKey: .items)
    }

    enum CodingKeys: String, CodingKey { case export, items }
}

/// One login of a bundles answer: its title and note for the other app, the bundle this iPhone sealed, and the bound
/// texts it must hold (`expect`, as a confirmation's).
public struct TabExportItem: Sendable, Hashable, Codable, Identifiable, CustomStringConvertible {
    public var id: String
    public var title: String
    public var note: String?
    public var bundle: FormBundle
    public var expect: [String: String]

    public init(id: String, title: String, note: String? = nil, bundle: FormBundle, expect: [String: String] = [:]) {
        self.id = id
        self.title = title
        self.note = note
        self.bundle = bundle
        self.expect = expect
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        note = try c.decodeIfPresent(String.self, forKey: .note).flatMap { $0.isEmpty ? nil : $0 }
        bundle = try c.decode(FormBundle.self, forKey: .bundle)
        expect = try c.decodeIfPresent([String: String].self, forKey: .expect) ?? [:]
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(title, forKey: .title)
        try c.encodeIfPresent(note, forKey: .note)
        try c.encode(bundle, forKey: .bundle)
        if !expect.isEmpty { try c.encode(expect, forKey: .expect) }
    }

    enum CodingKeys: String, CodingKey { case id, title, note, bundle, expect }

    /// Never prints the bundle.
    public var description: String { "TabExportItem(\(id), form \(bundle.form))" }
}

/// The hub's answer to a bundles call: the manifest's export, the logins, and how many the hub dropped (a bundle of
/// another form, malformed, or sealed to a key none of the person's iPhones holds).
public struct TabExportBundles: Sendable, Hashable, Codable {
    public var export: ExportMapping
    public var items: [TabExportItem]
    public var dropped: Int

    public init(export: ExportMapping, items: [TabExportItem], dropped: Int = 0) {
        self.export = export
        self.items = items
        self.dropped = dropped
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        export = try c.decode(ExportMapping.self, forKey: .export)
        items = try c.decodeList([TabExportItem].self, forKey: .items)
        dropped = max(0, try c.decodeIfPresent(Int.self, forKey: .dropped) ?? 0)
    }

    enum CodingKeys: String, CodingKey { case export, items, dropped }
}
