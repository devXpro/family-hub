import Foundation

// Pairing a receiver (docs/CONTRACT.md "Pairing a receiver"): a module form's field with `pins: receiver` carries the
// fingerprint of a receiver the person is pairing, scanned from its QR code or typed. Once the form is sent from this
// iPhone, the value is kept here for ten minutes, per hub and module, and the module's next confirmation with `trust`
// is checked against it: the phone compares the key it is asked to pin with what the person scanned or typed, so
// nobody compares fingerprints by eye. A fingerprint is public: it is kept in UserDefaults, not the Keychain.

/// A receiver's code as people type or scan it, made comparable (Go's `wire.NormCode` in the vault module): spaces,
/// tabs, dashes and line breaks dropped, upper case, and a typed `0` read as `O` and `1` as `I`, as Vault reads them
/// (the code is base32, A–Z and 2–7: neither digit is in it, so nothing is lost).
public enum ReceiverCode {
    public static func normalized(_ text: String) -> String {
        let dropped: Set<Unicode.Scalar> = [" ", "-", "\t", "\n", "\r"]
        var out = String.UnicodeScalarView()
        out.append(contentsOf: text.unicodeScalars.filter { !dropped.contains($0) })
        return lookalikes(String(out).uppercased())
    }

    /// `0` → `O` and `1` → `I`.
    public static func lookalikes(_ text: String) -> String {
        String(text.map { $0 == "0" ? "O" : $0 == "1" ? "I" : $0 })
    }

    /// The code of an identity key (base64url of 65 bytes): its fingerprint, normalised. Nil for a key that does not
    /// decode.
    public static func of(identity: String) -> String? {
        guard let key = try? ConfirmFormat.decodeKey(identity) else { return nil }
        return normalized(ConfirmFormat.fingerprint(key))
    }

    /// A code in groups of four, as a fingerprint is shown: `YWKM KTLR HZN7 PWC2`.
    public static func grouped(_ code: String) -> String {
        var out = ""
        for (i, c) in code.enumerated() {
            if i > 0 && i % 4 == 0 { out.append(" ") }
            out.append(c)
        }
        return out
    }
}

/// The receiver codes this iPhone sent with a form, per hub and module, each until it expires.
public struct KeptReceiverCodes: @unchecked Sendable {
    /// The defaults key: one JSON list of every kept code.
    public static let key = "confirm.keptReceiverCodes"
    /// At most this many codes are kept per hub and module (the newest).
    public static let maxPerModule = 8

    struct Entry: Codable, Hashable {
        var origin: String
        var module: String
        var code: String
        /// Unix seconds.
        var until: Double
    }

    private let defaults: UserDefaults
    private let lock = NSLock()

    public init(defaults: UserDefaults) {
        self.defaults = defaults
    }

    /// Keeps `value` (normalised) for the module on the hub, until `now` + `FormFieldPins.keepSeconds`. An empty
    /// value is not kept.
    public func keep(_ value: String, origin: HubOrigin, module: String, now: Date) {
        let code = ReceiverCode.normalized(value)
        guard !code.isEmpty else { return }
        update(now: now) { all in
            all.removeAll { $0.origin == origin.string && $0.module == module && $0.code == code }
            all.append(Entry(origin: origin.string, module: module, code: code,
                             until: now.addingTimeInterval(FormFieldPins.keepSeconds).timeIntervalSince1970))
            let mine = all.filter { $0.origin == origin.string && $0.module == module }
            if mine.count > Self.maxPerModule {
                let drop = Set(mine.prefix(mine.count - Self.maxPerModule))
                all.removeAll { drop.contains($0) }
            }
        }
    }

    /// The codes kept for the module on the hub that have not expired at `now`.
    public func codes(origin: HubOrigin, module: String, now: Date) -> [String] {
        read(now: now).filter { $0.origin == origin.string && $0.module == module }.map(\.code)
    }

    /// Drops a code once it paired its receiver.
    public func consume(_ code: String, origin: HubOrigin, module: String, now: Date) {
        update(now: now) { all in
            all.removeAll { $0.origin == origin.string && $0.module == module && $0.code == code }
        }
    }

    /// Forgets every code of a hub (signing out of it, removing it).
    public func deleteAll(origin: HubOrigin) {
        update(now: Date()) { all in all.removeAll { $0.origin == origin.string } }
    }

    private func read(now: Date) -> [Entry] {
        lock.withLock { load(now: now) }
    }

    private func update(now: Date, _ change: (inout [Entry]) -> Void) {
        lock.withLock {
            var all = load(now: now)
            change(&all)
            if all.isEmpty {
                defaults.removeObject(forKey: Self.key)
            } else if let data = try? JSONEncoder().encode(all) {
                defaults.set(data, forKey: Self.key)
            }
        }
    }

    /// The unexpired entries; anything that does not decode counts as nothing kept.
    private func load(now: Date) -> [Entry] {
        guard let data = defaults.data(forKey: Self.key),
              let all = try? JSONDecoder().decode([Entry].self, from: data)
        else { return [] }
        let at = now.timeIntervalSince1970
        return all.filter { $0.until > at }
    }
}
