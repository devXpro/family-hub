import CryptoKit
import Foundation

/// The snapshots on disk: one file per (hub origin, person), in the app's own container.
///
/// - Every file is written atomically with `FileProtectionType.complete` (unreadable while the device is locked) and
///   excluded from backups, as is the folder. The folder is the app's own (Application Support): never an app group,
///   so the Notification Service Extensions cannot read it.
/// - A file carries a schema version; one of another version, one that does not decode (a damaged file, a schema
///   change), or one that names another hub or person is deleted and ignored. A file that cannot be read (the device is
///   locked, or there is none) is ignored and kept.
/// - Bounds: a snapshot over `maxBytes` loses tab documents (the largest first) until it fits, else it is not written
///   and the old file goes; at most `maxFiles` files are kept (the least recently written go first).
public actor SnapshotStore {
    /// The version of the file's layout. A change of `HubSnapshot` that an older file would not decode into bumps it.
    public static let schemaVersion = 1
    /// The largest file written: 4 MiB (a module's tab document is at most 256 KiB by the contract).
    public static let maxBytes = 4 << 20
    /// The most snapshots kept: one per saved hub is the norm.
    public static let maxFiles = 16

    /// The file: the schema version first, so a newer or older layout is recognised before the snapshot is decoded.
    private struct File: Codable {
        var schema: Int
        var snapshot: HubSnapshot
    }

    private struct Header: Decodable {
        var schema: Int
    }

    public nonisolated let directory: URL

    public init(directory: URL) {
        self.directory = directory
    }

    /// `<Application Support>/HubKit/snapshots`.
    public static func defaultDirectory() -> URL? {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?
            .appendingPathComponent("HubKit/snapshots", isDirectory: true)
    }

    /// The file of a hub and person: `<hash of the origin>-<hash of the person>.json`, so nothing about either shows in
    /// the name and every file of a hub shares its prefix.
    public nonisolated func fileURL(origin: HubOrigin, personID: String) -> URL {
        directory.appendingPathComponent("\(Self.prefix(origin))\(Self.digest(personID)).json", isDirectory: false)
    }

    // MARK: Reading

    /// The snapshot of a hub and person; nil when there is none, it cannot be read now, or it was refused (and deleted).
    public func read(origin: HubOrigin, personID: String) -> HubSnapshot? {
        let url = fileURL(origin: origin, personID: personID)
        guard let data = try? Data(contentsOf: url) else { return nil }
        let decoder = HubJSON.decoder()
        guard let header = try? decoder.decode(Header.self, from: data), header.schema == Self.schemaVersion,
              let file = try? decoder.decode(File.self, from: data),
              file.snapshot.origin == origin, file.snapshot.personID == personID
        else {
            try? FileManager.default.removeItem(at: url)
            return nil
        }
        return file.snapshot
    }

    // MARK: Writing

    /// Writes a snapshot over the one of its hub and person. False when it was not written (too large even without
    /// its tab documents, or the disk refused it: a locked device, no space).
    @discardableResult
    public func write(_ snapshot: HubSnapshot) -> Bool {
        let url = fileURL(origin: snapshot.origin, personID: snapshot.personID)
        let encoder = HubJSON.encoder()
        var bounded = snapshot
        var data: Data
        while true {
            guard let encoded = try? encoder.encode(File(schema: Self.schemaVersion, snapshot: bounded)) else {
                return false
            }
            data = encoded
            if data.count <= Self.maxBytes { break }
            guard bounded.dropLargestTab() else {
                try? FileManager.default.removeItem(at: url)
                return false
            }
        }
        guard prepareDirectory() else { return false }
        do {
            try data.write(to: url, options: Self.writeOptions)
        } catch {
            return false
        }
        Self.protect(url)
        prune(keeping: url)
        return true
    }

    // MARK: Deleting

    /// Deletes the snapshot of a hub and person.
    public func delete(origin: HubOrigin, personID: String) {
        try? FileManager.default.removeItem(at: fileURL(origin: origin, personID: personID))
    }

    /// Deletes every snapshot of a hub, whoever's.
    public func deleteAll(origin: HubOrigin) {
        let prefix = Self.prefix(origin)
        for url in files() where url.lastPathComponent.hasPrefix(prefix) {
            try? FileManager.default.removeItem(at: url)
        }
    }

    /// Deletes every snapshot.
    public func deleteAll() {
        for url in files() { try? FileManager.default.removeItem(at: url) }
    }

    /// The snapshot files there are now (for the tests too).
    public func files() -> [URL] {
        let urls = (try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: [.contentModificationDateKey],
                                                                 options: [.skipsHiddenFiles])) ?? []
        return urls.filter { $0.pathExtension == "json" }
    }

    // MARK: Private

    /// Makes the folder (protected, excluded from backups) when it is missing.
    private func prepareDirectory() -> Bool {
        let fm = FileManager.default
        var isDirectory: ObjCBool = false
        if fm.fileExists(atPath: directory.path, isDirectory: &isDirectory) { return isDirectory.boolValue }
        do {
            try fm.createDirectory(at: directory, withIntermediateDirectories: true, attributes: Self.protection)
        } catch {
            return false
        }
        Self.protect(directory)
        return true
    }

    /// Excluded from backups; the protection class once more, in case the system's default won.
    private static func protect(_ url: URL) {
        var target = url
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try? target.setResourceValues(values)
        if !protection.isEmpty { try? FileManager.default.setAttributes(protection, ofItemAtPath: url.path) }
    }

    // Data protection exists on iOS and watchOS (devices and simulators). macOS, where HubKit's tests run, refuses the
    // class on a plain folder, so there the files are written without one.
    #if os(iOS) || os(watchOS)
    private static let writeOptions: Data.WritingOptions = [.atomic, .completeFileProtection]
    private static var protection: [FileAttributeKey: Any] { [.protectionKey: FileProtectionType.complete] }
    #else
    private static let writeOptions: Data.WritingOptions = [.atomic]
    private static var protection: [FileAttributeKey: Any] { [:] }
    #endif

    /// Keeps at most `maxFiles` files, dropping the least recently written (never `kept`).
    private func prune(keeping kept: URL) {
        let all = files()
        guard all.count > Self.maxFiles else { return }
        let dated = all.filter { $0.lastPathComponent != kept.lastPathComponent }.map { url in
            (url, (try? url.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast)
        }.sorted { $0.1 < $1.1 }
        for (url, _) in dated.prefix(all.count - Self.maxFiles) {
            try? FileManager.default.removeItem(at: url)
        }
    }

    private static func prefix(_ origin: HubOrigin) -> String { digest(origin.string) + "-" }

    /// 16 hex characters of SHA-256.
    private static func digest(_ text: String) -> String {
        SHA256.hash(data: Data(text.utf8)).prefix(8).map { String(format: "%02x", $0) }.joined()
    }
}
