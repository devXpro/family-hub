import Foundation

/// One service on the bundle's card (`modules` of `GET /api/account/bundle`).
public struct BundleModule: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    /// The icon's hash (`GET /api/account/icons`), when the module has one.
    public var icon: String?
    /// The person ticked it in.
    public var selected: Bool
    /// It appeared after the person last saved the card: unticked until they tick it in.
    public var new: Bool
    /// It is ticked but the person's setup of it is not finished.
    public var needsSetup: Bool

    enum CodingKeys: String, CodingKey {
        case id, name, icon, selected, new
        case needsSetup = "needs_setup"
    }

    public init(id: String, name: String, icon: String? = nil, selected: Bool, new: Bool = false,
                needsSetup: Bool = false) {
        self.id = id
        self.name = name
        self.icon = icon
        self.selected = selected
        self.new = new
        self.needsSetup = needsSetup
    }
}

/// `GET /api/account/bundle` and the answer of `PUT /api/account/bundle`: the person's «all in one» connector, its
/// address, and the services they can tick into it. A hub without the route answers 404: the client draws no card.
public struct BundleCard: Sendable, Hashable, Codable {
    /// The id a connection to the bundle carries as its `resource`.
    public static let resourceID = "all"
    /// What the connector is called in the assistants, when the hub has not said (a connection list without the card).
    public static let fallbackName = "Family Hub"

    /// The connector's name in the assistants.
    public var name: String
    public var mcpURL: String
    /// The person saved their ticks at least once.
    public var saved: Bool
    public var modules: [BundleModule]

    enum CodingKeys: String, CodingKey {
        case name, saved, modules
        case mcpURL = "mcp_url"
    }

    public init(name: String, mcpURL: String, saved: Bool, modules: [BundleModule]) {
        self.name = name
        self.mcpURL = mcpURL
        self.saved = saved
        self.modules = modules
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        mcpURL = try c.decode(String.self, forKey: .mcpURL)
        saved = try c.decodeIfPresent(Bool.self, forKey: .saved) ?? false
        modules = try c.decodeIfPresent([BundleModule].self, forKey: .modules) ?? []
    }

    /// The ids ticked in.
    public var selectedIDs: [String] { modules.filter(\.selected).map(\.id) }
}

extension ResourceRef {
    /// The connection is to the bundle, not to one service.
    public var isBundle: Bool { id == BundleCard.resourceID }
}
