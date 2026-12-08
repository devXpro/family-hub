import Foundation

/// A hub the app has signed in to, for the hub switcher. Nothing secret: the token is in the Keychain
/// (`SessionStore`), under the same origin and person id.
public struct SavedHub: Sendable, Hashable, Codable, Identifiable {
    public var origin: HubOrigin
    /// The hub's name from discovery ("Family Hub"), or the family's name, as the app chooses to show it.
    public var name: String
    /// The person signed in there (one person per hub on a device).
    public var personID: String
    public var personName: String
    public var lastUsedAt: Date

    public var id: HubOrigin { origin }

    enum CodingKeys: String, CodingKey {
        case origin, name
        case personID = "person_id"
        case personName = "person_name"
        case lastUsedAt = "last_used_at"
    }

    public init(origin: HubOrigin, name: String, personID: String, personName: String, lastUsedAt: Date) {
        self.origin = origin
        self.name = name
        self.personID = personID
        self.personName = personName
        self.lastUsedAt = lastUsedAt
    }
}

/// The saved hubs, as one JSON value in `UserDefaults` (key `fh.savedHubs`): a short list of non-secret records,
/// which UserDefaults suits. A record without a session in the `SessionStore` is a hub to sign in to again.
/// One record per origin; the most recently used first.
public final class SavedHubs: @unchecked Sendable {
    /// The defaults key.
    public static let key = "fh.savedHubs"

    private let defaults: UserDefaults
    private let lock = NSLock()

    /// - Parameter defaults: `.standard` in the app; tests pass their own suite.
    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    /// Every saved hub, the most recently used first.
    public func all() -> [SavedHub] {
        lock.withLock { read() }
    }

    /// The most recently used hub.
    public var current: SavedHub? { all().first }

    /// Saves `hub`, replacing the record of the same origin.
    public func save(_ hub: SavedHub) {
        lock.withLock {
            var list = read().filter { $0.origin != hub.origin }
            list.append(hub)
            write(list)
        }
    }

    /// Marks the hub at `origin` as used now (or at `date`).
    public func touch(_ origin: HubOrigin, at date: Date = Date()) {
        lock.withLock {
            var list = read()
            guard let i = list.firstIndex(where: { $0.origin == origin }) else { return }
            list[i].lastUsedAt = date
            write(list)
        }
    }

    /// Forgets the hub at `origin`. Its session token is the caller's to delete (`SessionStore.delete`).
    public func remove(_ origin: HubOrigin) {
        lock.withLock { write(read().filter { $0.origin != origin }) }
    }

    private func read() -> [SavedHub] {
        guard let data = defaults.data(forKey: Self.key),
              let list = try? HubJSON.decoder().decode([SavedHub].self, from: data)
        else { return [] }
        return list.sorted { $0.lastUsedAt > $1.lastUsedAt }
    }

    private func write(_ list: [SavedHub]) {
        let sorted = list.sorted { $0.lastUsedAt > $1.lastUsedAt }
        if let data = try? HubJSON.encoder().encode(sorted) {
            defaults.set(data, forKey: Self.key)
        }
    }
}
