import Foundation

// What the phone checks of an export's logins (docs/CONTRACT.md "Tabs", the action kind `export`), with its own state
// only: before Face ID, that each bundle is of a form the export takes, parses, is sealed to this iPhone's key agreement
// key and is signed by this iPhone's bundle key for this hub, module, account, person and form (`ExportPreflight`);
// after the one Face ID, that each opened bundle holds its `expect` and has a password and a website, and what the other
// app gets of it (`ExportMap`). A login that fails is skipped with its reason; the rest move.

/// Why a login was not moved.
public enum ExportSkip: String, Sendable, Hashable, CaseIterable {
    /// Sealed to another of the person's iPhones.
    case otherPhone
    /// Sealed to another of the person's devices that is not an iPhone: another app's (an Android phone).
    case otherDevice
    /// Sealed to a key this iPhone does not hold, and no other iPhone of the person's is known to.
    case notHere
    /// Not of a form the export takes, malformed, or not signed by this iPhone for this hub, module, account, person
    /// and form (or the same bundle twice); or the export's mapping does not fit it (the same field named twice, or a
    /// website field that the bundle seals).
    case notMade
    /// Its bound texts are not the ones its entry expects.
    case mismatch
    /// The bundle holds no password.
    case noPassword
    /// No https address (or http on this device's loopback) among its addresses.
    case noWebsite
    /// It did not open.
    case failed
}

public enum ExportPreflight {
    /// The items of a bundles answer that the person asked for, in order, and how many others it held (an id not
    /// asked). Nil when an asked id comes more than once: one bundle per ticked id, so such an answer is refused
    /// whole rather than opened for more logins than were ticked.
    public static func asked(_ items: [TabExportItem], ids: [String]) -> (items: [TabExportItem], extra: Int)? {
        let asked = Set(ids)
        var seen = Set<String>()
        var kept: [TabExportItem] = []
        for item in items where asked.contains(item.id) {
            guard seen.insert(item.id).inserted else { return nil }
            kept.append(item)
        }
        return (kept, items.count - kept.count)
    }

    /// Before Face ID: nil when the item may be opened, else why it is skipped.
    /// - Parameters:
    ///   - own: this iPhone's key agreement key id (`DeviceKeyRecord.agreeKID`);
    ///   - others: the agree key fingerprints of the person's other iPhones (`PushDevice.keys?.agree`), which only
    ///     name the reason;
    ///   - otherDevices: the same of the person's devices of another app (an Android phone): only the reason, too;
    ///   - bundleKey: this iPhone's bundle key (65 bytes);
    ///   - binding: the hub, the module and the session's account and person.
    public static func check(_ item: TabExportItem, export: ExportMapping, own: String, others: [String],
                             otherDevices: [String] = [], bundleKey: Data,
                             binding: SealedPrefill.Binding) -> ExportSkip? {
        let form = item.bundle.form
        guard export.isUsable, DeviceBundle.isKey(form), export.forms.contains(form),
              let kid = try? DeviceBundle.parse(item.bundle.value).kid
        else { return .notMade }
        guard kid == own else {
            guard let print = ConfirmFormat.fingerprint(kid: kid) else { return .notHere }
            if others.contains(print) { return .otherPhone }
            return otherDevices.contains(print) ? .otherDevice : .notHere
        }
        do {
            try DeviceBundle.verify(item.bundle.value, bundleKey: bundleKey, hub: binding.hub, module: binding.module,
                                    account: binding.account, person: binding.person, form: form)
        } catch {
            return .notMade
        }
        return nil
    }

    /// `check` over a whole answer: the items that may be opened, in order (a bundle string a second time is
    /// skipped, as the batch opener opens each once), and the skipped ones with their reasons.
    public static func split(_ items: [TabExportItem], export: ExportMapping, own: String, others: [String],
                             otherDevices: [String] = [], bundleKey: Data, binding: SealedPrefill.Binding)
        -> (open: [TabExportItem], skipped: [(item: TabExportItem, reason: ExportSkip)]) {
        var open: [TabExportItem] = []
        var skipped: [(item: TabExportItem, reason: ExportSkip)] = []
        var seen = Set<String>()
        for item in items {
            if let reason = check(item, export: export, own: own, others: others, otherDevices: otherDevices,
                                  bundleKey: bundleKey, binding: binding) {
                skipped.append((item, reason))
            } else if !seen.insert(item.bundle.value).inserted {
                skipped.append((item, .notMade))
            } else {
                open.append(item)
            }
        }
        return (open, skipped)
    }
}

/// A login as the other app gets it. Its values are plaintext: kept only while the export runs, then dropped.
public struct ExportCredential: Sendable, Hashable, CustomStringConvertible {
    public var title: String
    public var note: String?
    public var username: String
    public var password: String
    /// 1 to `ExportMap.maxURLs` https addresses (or http on a loopback host).
    public var urls: [URL]

    public init(title: String, note: String? = nil, username: String, password: String, urls: [URL]) {
        self.title = title
        self.note = note
        self.username = username
        self.password = password
        self.urls = urls
    }

    /// Never prints the username or the password.
    public var description: String { "ExportCredential(\(title), \(urls.count) urls)" }
}

public enum ExportMap {
    /// The most addresses of one login.
    public static let maxURLs = 5

    /// After Face ID: what the other app gets of an opened bundle, or why it is skipped.
    public static func credential(_ item: TabExportItem, export: ExportMapping,
                                  opened: DeviceBundle) -> Result<ExportCredential, ExportSkipError> {
        guard export.isUsable else { return .failure(.init(.notMade)) }
        guard opened.holds(item.expect) else { return .failure(.init(.mismatch)) }
        guard let password = opened.values[export.password], !password.isEmpty else {
            return .failure(.init(.noPassword))
        }
        // The website is a text field the bundle binds in, never a sealed value: a sealed `url` field is a mapping
        // that does not fit the bundle.
        guard opened.values[export.url] == nil else { return .failure(.init(.notMade)) }
        let username = export.username.flatMap { opened.values[$0] ?? opened.bound[$0] } ?? ""
        let urls = Self.urls(opened.bound[export.url] ?? "")
        guard !urls.isEmpty else { return .failure(.init(.noWebsite)) }
        return .success(ExportCredential(title: item.title, note: item.note, username: username, password: password,
                                         urls: urls))
    }

    /// The addresses of a text: split on whitespace and commas, `https://` added to a part with no scheme, only https
    /// (or http on a loopback host) with a host and no credentials kept, without repeats, at most `maxURLs`.
    public static func urls(_ text: String) -> [URL] {
        var out: [URL] = []
        let parts = text.split { $0.isWhitespace || $0 == "," }
        for part in parts {
            let raw = part.contains("://") ? String(part) : "https://" + part
            guard let url = URL(string: raw), let scheme = url.scheme?.lowercased(),
                  let host = url.host(percentEncoded: false), !host.isEmpty,
                  url.user == nil, url.password == nil,
                  scheme == "https" || (scheme == "http" && isLoopback(host)),
                  !out.contains(url)
            else { continue }
            out.append(url)
            if out.count == maxURLs { break }
        }
        return out
    }

    /// `localhost`, 127.0.0.0/8 or ::1.
    static func isLoopback(_ host: String) -> Bool {
        let h = host.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
        if h == "localhost" || h == "::1" { return true }
        let octets = h.split(separator: ".", omittingEmptySubsequences: false)
        return octets.count == 4 && octets[0] == "127" && octets.allSatisfy { UInt8($0) != nil }
    }
}

/// A skip as an error (`ExportMap.credential`'s refusals).
public struct ExportSkipError: Error, Sendable, Hashable {
    public let reason: ExportSkip
    public init(_ reason: ExportSkip) { self.reason = reason }
}

extension ConfirmFormat {
    /// The fingerprint of the key whose key id is `kid`: both are prefixes of the key's SHA-256 (16 bytes in
    /// base64url, 10 in base32), so a device list's fingerprint names the device a bundle is sealed to. Nil for a
    /// string that is not a key id.
    public static func fingerprint(kid: String) -> String? {
        guard let bytes = decode(kid), bytes.count == 16 else { return nil }
        let c = Array(base32(Data(bytes.prefix(10))))
        return [0, 4, 8, 12].map { String(c[$0..<$0 + 4]) }.joined(separator: " ")
    }
}
