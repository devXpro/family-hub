import Foundation

/// What the app says about itself in its User-Agent, which the hub turns into a session's label
/// ("Family Hub AI on iPhone"). NATIVE.md's grammar: `<Product>/<version> (<model>; <system> <system version>)`.
/// HubKit reads nothing from the app's bundle or the device: the app passes the values in.
public struct ClientIdentity: Sendable, Hashable {
    /// The product name the hub knows the app by (`auth.App.Product`), "FamilyHub".
    public let product: String
    /// The app's version, e.g. "1.0.0".
    public let version: String
    /// The device model, e.g. "iPhone".
    public let model: String
    /// The system's name, e.g. "iOS".
    public let system: String
    /// The system's version, e.g. "26.1".
    public let systemVersion: String

    /// The product name of the Family Hub app.
    public static let familyHubProduct = "FamilyHub"

    /// Makes an identity, cleaning every part to the grammar: characters outside it become `-` (`_` for the
    /// product) and each part is cut to its length limit, so the header always parses on the server.
    public init(product: String = ClientIdentity.familyHubProduct, version: String, model: String,
                system: String = "iOS", systemVersion: String) {
        self.product = Self.clean(product, limit: 40, allowed: Self.productChars, fallback: "App", replacement: "_",
                                  firstMustBeAlnum: true)
        self.version = Self.clean(version, limit: 20, allowed: Self.versionChars, fallback: "0", replacement: "-",
                                  firstMustBeAlnum: false)
        self.model = Self.cleanFree(model, fallback: "iPhone")
        self.system = Self.cleanFree(system, fallback: "iOS")
        self.systemVersion = Self.cleanFree(systemVersion, fallback: "0")
    }

    /// The header's value, e.g. `FamilyHub/1.0.0 (iPhone; iOS 26.1)`.
    public var userAgent: String {
        let tail = String("\(system) \(systemVersion)".prefix(40))
        return "\(product)/\(version) (\(model); \(tail))"
    }

    /// The server's pattern (NATIVE.md "Kind and label"), for tests and checks.
    public static let serverPattern =
        #"^([A-Za-z0-9][A-Za-z0-9._-]{0,39})/([0-9A-Za-z.+-]{1,20}) \(([A-Za-z0-9 .,_-]{1,40}); ([A-Za-z0-9 .,_-]{1,40})\)"#

    private static let alnum = Set("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
    private static let productChars = alnum.union("._-")
    private static let versionChars = alnum.union(".+-")
    /// What the server accepts in `<model>`, `<system>` and `<system version>`.
    private static let freeChars = alnum.union(" .,_-")

    private static func clean(_ s: String, limit: Int, allowed: Set<Character>, fallback: String,
                              replacement: Character, firstMustBeAlnum: Bool) -> String {
        var out = String(s.map { allowed.contains($0) ? $0 : replacement }.prefix(limit))
        if firstMustBeAlnum, let f = out.first, !alnum.contains(f) { out = String(("A" + out).prefix(limit)) }
        return out.isEmpty ? fallback : out
    }

    /// A free part (model, system, its version): ASCII letters, digits, space, `.`, `,`, `_` and `-` only (any other
    /// character becomes `-`), trimmed, 1 to 40 characters.
    private static func cleanFree(_ s: String, fallback: String) -> String {
        let mapped = s.unicodeScalars.map { u -> Character in
            let c = Character(u)
            return freeChars.contains(c) ? c : "-"
        }
        let out = String(String(mapped).trimmingCharacters(in: .whitespaces).prefix(40))
        return out.isEmpty ? fallback : out
    }
}
