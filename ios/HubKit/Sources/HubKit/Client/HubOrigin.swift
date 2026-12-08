import Foundation

/// A hub's origin, as NATIVE.md writes `public_url`: `https`, a lowercase ASCII host, a port only when it is not 443,
/// and nothing after it (no path but `/`, no query, fragment or user info). Two origins are equal when these are.
///
/// This is the app's one rule for what a hub's address is; `HubLink` and discovery both go through it. The text is read
/// byte by byte and **nothing is ever decoded**: no percent-escape, no punycode, no Unicode normalization. An
/// internationalized host stays in its `xn--` form (so a look-alike of another domain shows as the gibberish it is,
/// never as the letters it imitates), and `string` is the only form the app compares and shows.
///
/// The rule:
/// - the text is visible ASCII only (no space, control or non-ASCII character), and starts `https://` in any case;
/// - the host is 2 or more dot-separated labels of ASCII letters, digits and hyphens, each 1 to 63 long and neither
///   starting nor ending with a hyphen, 253 bytes at most, lowercased; the last label starts with a letter, so no IP
///   address (dotted, hexadecimal, a bare number or a `[…]` literal) passes; no trailing dot; no `%`;
/// - an optional `:port`, 1 to 65535 without a leading zero; `:443` is dropped;
/// - no user info; after the authority nothing, or a single `/`.
public struct HubOrigin: Sendable, Hashable, Codable, CustomStringConvertible {
    /// The lowercase host: ASCII, internationalized names in their `xn--` form.
    public let host: String
    /// The port, nil for 443.
    public let port: Int?
    /// The origin as a URL. Construction guarantees it exists: `host` and `port` are checked ASCII.
    public let url: URL

    /// Reads an origin from a string such as `https://hub.example.org` or `https://Hub.Example.org:8443/`.
    /// Nil for any other scheme, a host that is not a plain ASCII DNS name (an IP address, an escape, a Unicode
    /// letter), user info, a bad port, anything after the authority but a single `/`, or any character outside
    /// visible ASCII (white space included).
    public init?(_ string: String) {
        let bytes = Array(string.utf8)
        guard bytes.allSatisfy(LinkASCII.isVisible), let separator = bytes.firstRange(of: "://".utf8),
              LinkASCII.lowercased(bytes[..<separator.lowerBound]) == "https"
        else { return nil }
        let rest = bytes[separator.upperBound...]
        let authorityEnd = rest.firstIndex(where: LinkASCII.endsAuthority) ?? rest.endIndex
        let after = rest[authorityEnd...]
        guard after.isEmpty || after.elementsEqual([LinkASCII.slash]) else { return nil }
        do { try self.init(authority: rest[..<authorityEnd]) } catch { return nil }
    }

    /// Reads the origin of `url` under the same rules as `init?(_:)`.
    public init?(url: URL) {
        self.init(url.absoluteString)
    }

    /// Why an authority is not a hub's `host[:port]`.
    enum Failure: Error, Equatable, Sendable {
        case userInfo, badHost, badPort
    }

    /// `host[:port]`, after `https://` and before any `/`, `?` or `#`. The one place the rule is written.
    init(authority: ArraySlice<UInt8>) throws(Failure) {
        guard !authority.contains(LinkASCII.at) else { throw .userInfo }
        guard !authority.contains(where: { $0 == UInt8(ascii: "[") || $0 == UInt8(ascii: "]") }) else {
            throw .badHost // an IP literal
        }
        var hostBytes = authority
        var port: Int?
        if let colon = authority.lastIndex(of: LinkASCII.colon) {
            hostBytes = authority[..<colon]
            port = try Self.port(authority[(colon + 1)...])
        }
        guard let host = Self.dnsName(hostBytes) else { throw .badHost }
        let string = port.map { "https://\(host):\($0)" } ?? "https://\(host)"
        guard let url = URL(string: string) else { throw .badHost } // unreachable for a checked host; never a crash
        self.host = host
        self.port = port
        self.url = url
    }

    /// The host in lowercase if it is a plain ASCII DNS name as the type's rule describes, else nil.
    static func dnsName(_ bytes: ArraySlice<UInt8>) -> String? {
        guard (1...253).contains(bytes.count) else { return nil }
        let lower = bytes.map(LinkASCII.lowercased)
        let labels = lower.split(separator: LinkASCII.dot, omittingEmptySubsequences: false)
        guard labels.count >= 2 else { return nil }
        for label in labels {
            guard (1...63).contains(label.count),
                  label.allSatisfy({ LinkASCII.isLetter($0) || LinkASCII.isDigit($0) || $0 == LinkASCII.hyphen }),
                  label.first != LinkASCII.hyphen, label.last != LinkASCII.hyphen
            else { return nil }
        }
        guard let last = labels.last?.first, LinkASCII.isLetter(last) else { return nil }
        return String(decoding: lower, as: UTF8.self)
    }

    /// 1 to 65535, written without a leading zero; nil for 443.
    private static func port(_ bytes: ArraySlice<UInt8>) throws(Failure) -> Int? {
        guard (1...5).contains(bytes.count), bytes.allSatisfy(LinkASCII.isDigit), bytes.first != LinkASCII.zero,
              let value = Int(String(decoding: bytes, as: UTF8.self)), (1...65535).contains(value)
        else { throw .badPort }
        return value == 443 ? nil : value
    }

    /// Whether `rpID` may be the WebAuthn RP ID of a hub at this origin: a canonical lowercase ASCII DNS name (two or
    /// more labels, never an IP address) that is this origin's host or a parent domain of it at a label boundary
    /// (`example.org` for `hub.example.org`; not `ample.org`, not `evil.net`, not a single label like `org`).
    public func allows(rpID: String) -> Bool {
        HubLink.isDNSName(rpID) && (host == rpID || host.hasSuffix("." + rpID))
    }

    /// `https://host[:port]`, without a trailing slash.
    public var string: String { port.map { "https://\(host):\($0)" } ?? "https://\(host)" }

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
