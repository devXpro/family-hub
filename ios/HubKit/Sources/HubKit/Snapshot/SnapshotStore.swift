import CryptoKit
import Foundation

/// The snapshots on disk: one file per (hub origin, person), in the app's own container.
///
/// - Every file is written atomically with `FileProtectionType.complete` (unreadable while the device is locked;
///   `defaultProtection`) and excluded from backups, as is the folder, both marked again on every write. The folder is
///   the app's own (Application Support): never an app group, so the Notification Service Extensions cannot read it.
/// - A file's name is keyed with the install's own random salt (an HMAC of the origin and of the person), so a listing
///   of the folder can't confirm a guessed hub.
/// - A file carries a schema version. Of one of another version only the tabs' shapes are taken over (`TabDocument.shape`,
///   no words): it is replaced by a file of them, so the first launch of an update has its still bars in their places. One
///   that does not decode (a damaged file), or one that names another hub or person, is deleted and ignored. A file that cannot be read (the device is
///   locked, or there is none) is ignored and kept. `sweep` does the same with the files of other versions, and deletes those of no saved hub.
/// - Bounds: a snapshot over `maxBytes` loses tab documents (the largest first), then the shapes, until it fits, else it is not written
///   and the old file goes; at most `maxFiles` files are kept (the least recently written go first).
public actor SnapshotStore {
    /// The version of the file's layout. A change of `HubSnapshot` that an older file would not decode into bumps it, and
    /// so does one an older app would misread (2: held actions and links, the attention card's place; an app of 1 would
    /// post a held action).
    public static let schemaVersion = 2
    /// The largest file written: 4 MiB (a module's tab document is at most 256 KiB by the contract).
    public static let maxBytes = 4 << 20
    /// The most snapshots kept: one per saved hub is the norm.
    public static let maxFiles = 16
    /// The size of an install's salt.
    public static let saltBytes = 32

    /// The file: the schema version first, so a newer or older layout is recognised before the snapshot is decoded.
    private struct File: Codable {
        var schema: Int
        var snapshot: HubSnapshot
    }

    private struct Header: Decodable {
        var schema: Int
    }

    public nonisolated let directory: URL
    /// The data protection class of the folder and the files; nil writes them without one.
    public nonisolated let protection: FileProtectionType?
    private nonisolated let key: SymmetricKey

    /// - Parameters:
    ///   - directory: the folder of the files (`defaultDirectory()` in the app).
    ///   - salt: the install's own random bytes (`saltBytes`), which key the files' names; the app keeps it.
    ///   - protection: the protection class (`defaultProtection`: `.complete` except on the simulator and macOS).
    public init(directory: URL, salt: Data, protection: FileProtectionType? = SnapshotStore.defaultProtection) {
        self.directory = directory
        self.protection = protection
        key = SymmetricKey(data: salt)
    }

    /// A new random salt.
    public static func makeSalt() -> Data {
        var generator = SystemRandomNumberGenerator()
        return Data((0..<saltBytes).map { _ in UInt8.random(in: .min ... .max, using: &generator) })
    }

    /// `.complete`, except on the simulator and on macOS: both keep the files on the Mac's own file system, which
    /// refuses to replace or delete a file of that class (and HubKit's tests run there). Any other platform is
    /// protected.
    public static var defaultProtection: FileProtectionType? {
        #if targetEnvironment(simulator) || os(macOS)
        nil
        #else
        .complete
        #endif
    }

    /// The options of a file's write: atomic, with the protection class's own option.
    public static func writeOptions(_ protection: FileProtectionType?) -> Data.WritingOptions {
        switch protection {
        case .complete?: [.atomic, .completeFileProtection]
        case .completeUnlessOpen?: [.atomic, .completeFileProtectionUnlessOpen]
        case .completeUntilFirstUserAuthentication?: [.atomic, .completeFileProtectionUntilFirstUserAuthentication]
        case FileProtectionType.none?: [.atomic, .noFileProtection]
        default: [.atomic]
        }
    }

    /// `<Application Support>/HubKit/snapshots`.
    public static func defaultDirectory() -> URL? {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?
            .appendingPathComponent("HubKit/snapshots", isDirectory: true)
    }

    /// The file of a hub and person: `<keyed hash of the origin>-<keyed hash of the person>.json`, so nothing about
    /// either shows in the name and every file of a hub shares its prefix.
    public nonisolated func fileURL(origin: HubOrigin, personID: String) -> URL {
        directory.appendingPathComponent("\(prefix(origin))\(digest("person\n" + personID)).json", isDirectory: false)
    }

    // MARK: Reading

    /// The snapshot of a hub and person; nil when there is none, it cannot be read now, or it was refused (and deleted).
    public func read(origin: HubOrigin, personID: String) -> HubSnapshot? {
        let url = fileURL(origin: origin, personID: personID)
        guard let data = try? Data(contentsOf: url) else { return nil }
        let decoder = HubJSON.decoder()
        if let header = try? decoder.decode(Header.self, from: data) {
            if header.schema != Self.schemaVersion { return takeShapes(of: data, at: url) }
            if let file = try? decoder.decode(File.self, from: data),
               file.snapshot.origin == origin, file.snapshot.personID == personID { return file.snapshot }
        }
        try? FileManager.default.removeItem(at: url)
        return nil
    }

    /// Another version's file goes; the shapes of its tabs, if it has any, are written in its place.
    @discardableResult
    private func takeShapes(of data: Data, at url: URL) -> HubSnapshot? {
        struct Old: Decodable { var snapshot: HubSnapshot.ShapesOnly }
        try? FileManager.default.removeItem(at: url)
        guard let old = try? HubJSON.decoder().decode(Old.self, from: data),
              fileURL(origin: old.snapshot.origin, personID: old.snapshot.personID).lastPathComponent
                == url.lastPathComponent,
              let shapes = HubSnapshot(shapesOf: old.snapshot) else { return nil }
        write(shapes)
        return shapes
    }

    /// A file of this hub and person is there, readable now or not (a locked device can list it, not read it).
    public func exists(origin: HubOrigin, personID: String) -> Bool {
        FileManager.default.fileExists(atPath: fileURL(origin: origin, personID: personID).path)
    }

    // MARK: Writing

    /// Writes a snapshot over the one of its hub and person. False when it was not written (too large even without
    /// its tabs, or the disk refused it: a locked device, no space).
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
            guard bounded.dropTabs(atLeast: data.count - Self.maxBytes) else {
                try? FileManager.default.removeItem(at: url)
                return false
            }
        }
        guard prepareDirectory() else { return false }
        do {
            try data.write(to: url, options: Self.writeOptions(protection))
        } catch {
            return false
        }
        protect(url)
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
        let prefix = prefix(origin)
        for url in files() where url.lastPathComponent.hasPrefix(prefix) {
            try? FileManager.default.removeItem(at: url)
        }
    }

    /// Deletes every snapshot.
    public func deleteAll() {
        for url in files() { try? FileManager.default.removeItem(at: url) }
    }

    /// Deletes every file that belongs to none of `kept` (the saved hubs and their people), and of every readable file of
    /// another schema version all but the shapes. A file that can't be read now (a locked device) stays.
    public func sweep(keeping kept: [(origin: HubOrigin, personID: String)]) {
        let names = Set(kept.map { fileURL(origin: $0.origin, personID: $0.personID).lastPathComponent })
        let decoder = HubJSON.decoder()
        for url in files() {
            guard names.contains(url.lastPathComponent) else {
                try? FileManager.default.removeItem(at: url)
                continue
            }
            guard let data = try? Data(contentsOf: url) else { continue }
            if (try? decoder.decode(Header.self, from: data))?.schema != Self.schemaVersion {
                takeShapes(of: data, at: url)
            }
        }
    }

    /// The snapshot files there are now (for the tests too).
    public func files() -> [URL] {
        let urls = (try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: [.contentModificationDateKey],
                                                                 options: [.skipsHiddenFiles])) ?? []
        return urls.filter { $0.pathExtension == "json" }
    }

    // MARK: Private

    /// Makes the folder (protected) when it is missing, and marks it again (excluded from backups) on every write.
    private func prepareDirectory() -> Bool {
        let fm = FileManager.default
        var isDirectory: ObjCBool = false
        if fm.fileExists(atPath: directory.path, isDirectory: &isDirectory) {
            guard isDirectory.boolValue else { return false }
        } else {
            do {
                try fm.createDirectory(at: directory, withIntermediateDirectories: true, attributes: attributes)
            } catch {
                return false
            }
        }
        protect(directory)
        return true
    }

    /// Excluded from backups; the protection class once more, in case the system's default won.
    private func protect(_ url: URL) {
        var target = url
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try? target.setResourceValues(values)
        if let attributes { try? FileManager.default.setAttributes(attributes, ofItemAtPath: url.path) }
    }

    private var attributes: [FileAttributeKey: Any]? {
        protection.map { [.protectionKey: $0] }
    }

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

    private nonisolated func prefix(_ origin: HubOrigin) -> String { digest("origin\n" + origin.string) + "-" }

    /// 16 hex characters of HMAC-SHA256 under the install's salt.
    private nonisolated func digest(_ text: String) -> String {
        HMAC<SHA256>.authenticationCode(for: Data(text.utf8), using: key).prefix(8)
            .map { String(format: "%02x", $0) }.joined()
    }
}
