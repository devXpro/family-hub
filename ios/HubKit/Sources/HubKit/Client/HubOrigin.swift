import Foundation

/// A hub's origin, as NATIVE.md writes `public_url`: `https`, a lowercase host, a port only when it is not 443, and
/// nothing after it (no path but `/`, no query, fragment or user info). Two origins are equal when these are.
public struct HubOrigin: Sendable, Hashable, Codable, CustomStringConvertible {
    /// The lowercase host.
    public let host: String
    /// The port, nil for 443.
    public let port: Int?

    /// Reads an origin from a string such as `https://hub.example.org` or `https://Hub.Example.org:8443/`.
    /// Nil for any other scheme, a missing host, user info, a path other than `/`, a query or a fragment.
    public init?(_ string: String) {
        guard let c = URLComponents(string: string) else { return nil }
        self.init(components: c)
    }

    /// Reads the origin of `url` under the same rules as `init?(_:)`.
    public init?(url: URL) {
        guard let c = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
        self.init(components: c)
    }

    private init?(components c: URLComponents) {
        guard c.scheme?.lowercased() == "https", let host = c.host, !host.isEmpty, c.user == nil, c.password == nil,
              c.query == nil, c.fragment == nil, c.path.isEmpty || c.path == "/"
        else { return nil }
        let lower = host.lowercased()
        guard !lower.contains("/"), !lower.contains("@") else { return nil }
        if let p = c.port {
            guard (1...65535).contains(p) else { return nil }
            self.port = p == 443 ? nil : p
        } else {
            self.port = nil
        }
        self.host = lower
    }

    /// `https://host[:port]`, without a trailing slash.
    public var string: String { port.map { "https://\(host):\($0)" } ?? "https://\(host)" }

    /// The origin as a URL.
    public var url: URL { URL(string: string)! }

    public var description: String { string }

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        let s = try c.decode(String.self)
        guard let o = HubOrigin(s) else {
            throw DecodingError.dataCorruptedError(in: c, debugDescription: "not an https origin: \(s)")
        }
        self = o
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(string)
    }
}
