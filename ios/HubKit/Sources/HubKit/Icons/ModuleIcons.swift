import Foundation

/// Module icons by content hash, in memory and on disk. The hash is the hub's (`PNGCheck.hash`): the bytes under a
/// hash never change, so an entry never goes stale, and since every entry is checked against its hash, hubs can
/// share the cache. Only icons that pass `PNGCheck` are kept or returned.
public actor IconCache {
    private let directory: URL?
    private let memoryLimit: Int
    private var memory: [String: Data] = [:]
    private var order: [String] = []

    /// - Parameters:
    ///   - directory: where the PNGs go (`<hash>.png`); nil keeps them in memory only. The app passes a folder in
    ///     its Caches directory (`IconCache.defaultDirectory()`).
    ///   - memoryLimit: how many icons to hold in memory.
    public init(directory: URL?, memoryLimit: Int = 64) {
        self.directory = directory
        self.memoryLimit = max(1, memoryLimit)
    }

    /// `<Caches>/HubKit/icons`.
    public static func defaultDirectory() -> URL? {
        FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first?
            .appendingPathComponent("HubKit/icons", isDirectory: true)
    }

    /// The app's one cache (every entry is checked by its hash, so the hubs share it).
    public static let shared = IconCache(directory: defaultDirectory())

    /// True for a hash the hub could have made: 16 lowercase hex characters.
    public static func isHash(_ s: String) -> Bool {
        s.utf8.count == 16 && s.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }

    /// The icon with this hash, from memory or disk; nil when not cached (or the file no longer checks out).
    public func icon(hash: String) -> Data? {
        guard Self.isHash(hash) else { return nil }
        if let d = memory[hash] { return d }
        guard let url = file(hash), let d = try? Data(contentsOf: url) else { return nil }
        guard PNGCheck.hash(d) == hash, PNGCheck.isValid(d) else {
            try? FileManager.default.removeItem(at: url)
            return nil
        }
        remember(hash, d)
        return d
    }

    /// Keeps `data` under its hash, if it is a valid icon; returns whether it was kept.
    @discardableResult
    public func store(_ data: Data) -> Bool {
        let hash = PNGCheck.hash(data)
        guard PNGCheck.isValid(data) else { return false }
        remember(hash, data)
        if let url = file(hash) {
            try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try? data.write(to: url, options: [.atomic])
        }
        return true
    }

    /// Empties the memory and the disk cache.
    public func clear() {
        memory = [:]
        order = []
        if let directory { try? FileManager.default.removeItem(at: directory) }
    }

    private func file(_ hash: String) -> URL? {
        directory?.appendingPathComponent("\(hash).png", isDirectory: false)
    }

    private func remember(_ hash: String, _ data: Data) {
        if memory[hash] == nil { order.append(hash) }
        memory[hash] = data
        while order.count > memoryLimit {
            memory[order.removeFirst()] = nil
        }
    }
}

/// The module icons of one hub, as the web's `ModuleTile` gets them: the list of hashes
/// (`GET /api/account/icons`), then each PNG by its versioned URL, checked and cached. A module without an icon, or
/// whose icon fails the check, gets nil: the app draws the tile in `TilePalette.color(for:)`.
public actor ModuleIcons {
    private let api: any HubAPI
    private let cache: IconCache
    private var refused: Set<String> = []

    public init(api: any HubAPI, cache: IconCache) {
        self.api = api
        self.cache = cache
    }

    /// Module id → icon hash, for the modules with an icon the viewer sees; malformed hashes are left out.
    public func hashes() async throws -> [String: String] {
        try await api.moduleIcons().filter { IconCache.isHash($0.value) }
    }

    /// The PNG of module `id` whose hash is `hash`: from the cache, else fetched, checked against the hash and
    /// `PNGCheck`, and cached. Nil when the icon is refused (the app shows the colour tile); a refused hash is not
    /// asked for again. Throws the fetch's `HubError` (offline, unreachable, not found), which the app also answers
    /// with the colour tile.
    public func icon(moduleID id: String, hash: String) async throws -> Data? {
        guard IconCache.isHash(hash), !refused.contains(hash) else { return nil }
        if let d = await cache.icon(hash: hash) { return d }
        let data = try await api.moduleIcon(id: id, hash: hash)
        guard PNGCheck.hash(data) == hash, await cache.store(data) else {
            refused.insert(hash)
            return nil
        }
        return data
    }
}
