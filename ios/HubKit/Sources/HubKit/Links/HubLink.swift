import Foundation

/// A link that brings a hub into the app: the one parser of the gatekeeper's `docs/NATIVE.md` ("One parser in the
/// app"). Universal links, the app's own URL scheme, QR codes and pasted text all go through it.
///
/// Two forms are accepted:
///
/// - `https://<host>[:port]/join#…t=<token>`: an invite, a device link or a recovery link. `https` only, no userinfo,
///   the path exactly `/join`; the fragment's `&`-separated pairs hold `t`, exactly once, with 43 base64url
///   characters. A query is ignored. Gives the hub's origin and the token.
/// - `<scheme>://open?hub=<https origin>[&kind=invite|device|recovery]`, in the app's own scheme. Gives the hub's
///   origin and a hint of the link's kind, **never a token**: any app can claim a custom scheme, so a `t` (and any
///   other parameter, and the fragment) is ignored, never read. `hub` is `https://host[:port]` and nothing after it.
///
/// Everything else is refused, the setup link (`/setup#t=`, web only) included. The input must be visible ASCII, and
/// a host must be a plain DNS name (ASCII letters, digits and hyphens, the last label starting with a letter, no
/// `xn--` label): a look-alike written in another script or in punycode, an IP address or a userinfo trick never
/// parses as a hub. The origin given is always the host the link really points at, in canonical form (lowercase, no
/// port 443); the app shows it and asks before it saves a hub it does not know.
public enum HubLink: Hashable, Sendable {
    /// A one-time link (`/join#t=`): an invite, a device link or a recovery link. The kind comes from
    /// `POST /api/auth/token`.
    case join(hub: HubOrigin, token: Token)
    /// An app link (`<scheme>://open?hub=…`): opens the hub; `kind` only picks the app's words.
    case open(hub: HubOrigin, kind: Kind?)

    /// The hub the link points at.
    public var hub: HubOrigin {
        switch self {
        case .join(let hub, _), .open(let hub, _): hub
        }
    }

    /// The link's token: only a `/join` link has one.
    public var token: Token? {
        switch self {
        case .join(_, let token): token
        case .open: nil
        }
    }

    /// Parses a link the system handed to the app (a universal link or the app's own scheme).
    ///
    /// - Parameter appScheme: the app's custom URL scheme, without `://` (Family Hub's is `familyhub`).
    public init(url: URL, appScheme: String) throws(ParseError) {
        try self.init(parsing: url.absoluteString, appScheme: appScheme)
    }

    /// Parses a QR code's payload or pasted text. Surrounding white space is ignored.
    ///
    /// - Parameter appScheme: the app's custom URL scheme, without `://` (Family Hub's is `familyhub`).
    public init(parsing text: String, appScheme: String) throws(ParseError) {
        let bytes = Array(text.trimmingCharacters(in: .whitespacesAndNewlines).utf8)
        guard !bytes.isEmpty else { throw .unsupported }
        guard bytes.allSatisfy(LinkASCII.isVisible) else { throw .invalidCharacters }
        guard let colon = bytes.firstIndex(of: LinkASCII.colon) else { throw .unsupported }
        let scheme = LinkASCII.lowercased(bytes[..<colon])
        let afterScheme = bytes[(colon + 1)...]
        guard afterScheme.starts(with: [LinkASCII.slash, LinkASCII.slash]) else { throw .unsupported }
        let rest = afterScheme.dropFirst(2)
        if scheme == "https" {
            self = try Self.parseJoin(rest)
        } else if scheme == "http" {
            throw .notHTTPS
        } else if scheme == Self.normalizedAppScheme(appScheme) {
            self = try Self.parseOpen(rest)
        } else {
            throw .unsupported
        }
    }

    /// Parses an origin strictly: `https://host[:port]` and nothing more (no path, not even `/`, no query, fragment or
    /// userinfo), the host a plain DNS name. The scheme and host may be in any case; the result is canonical.
    public static func origin(_ text: String) throws(ParseError) -> HubOrigin {
        let bytes = Array(text.utf8)
        guard bytes.allSatisfy(LinkASCII.isVisible) else { throw .invalidCharacters }
        guard let separator = bytes.firstRange(of: "://".utf8) else { throw .notAnOrigin }
        switch LinkASCII.lowercased(bytes[..<separator.lowerBound]) {
        case "https": break
        case "http": throw .notHTTPS
        default: throw .notAnOrigin
        }
        let authority = bytes[separator.upperBound...]
        guard !authority.contains(where: LinkASCII.endsAuthority) else { throw .notAnOrigin }
        return try origin(authority: authority)
    }

    /// Whether `host` is a DNS name as links accept it: 1 to 253 characters of dot-separated labels, each 1 to 63
    /// ASCII letters, digits or hyphens, neither starting nor ending with a hyphen; the last label starts with a
    /// letter, so no IP address (dotted, hexadecimal or a bare number) passes, and no trailing dot. Lowercase only.
    /// No internationalized label (`xn--…`): Foundation shows such a host decoded, which is how a look-alike of
    /// another domain hides.
    static func isDNSName(_ host: String) -> Bool {
        dnsName(ArraySlice(host.utf8)) == host
    }

    // MARK: The forms

    /// The app's scheme in lowercase, or nil when it is not a valid custom scheme (RFC 3986's grammar; `http` and
    /// `https` are never an app's scheme).
    private static func normalizedAppScheme(_ scheme: String) -> String? {
        let bytes = Array(scheme.utf8)
        guard let first = bytes.first, LinkASCII.isLetter(first),
              bytes.allSatisfy({ LinkASCII.isLetter($0) || LinkASCII.isDigit($0) || "+-.".utf8.contains($0) })
        else { return nil }
        let lower = LinkASCII.lowercased(bytes[...])
        return lower == "http" || lower == "https" ? nil : lower
    }

    /// `host[:port]/join[?query]#fragment`, after `https://`.
    private static func parseJoin(_ rest: ArraySlice<UInt8>) throws(ParseError) -> HubLink {
        let authorityEnd = rest.firstIndex(where: LinkASCII.endsAuthority) ?? rest.endIndex
        let hub = try origin(authority: rest[..<authorityEnd])
        let afterAuthority = rest[authorityEnd...]
        let pathEnd = afterAuthority.firstIndex(where: LinkASCII.endsPath) ?? afterAuthority.endIndex
        guard afterAuthority[..<pathEnd].elementsEqual("/join".utf8) else { throw .wrongPath }
        guard let hash = afterAuthority[pathEnd...].firstIndex(of: LinkASCII.hash) else { throw .missingToken }
        let token = try token(inFragment: afterAuthority[(hash + 1)...])
        return .join(hub: hub, token: token)
    }

    /// The `t` of a fragment's `&`-separated pairs: exactly once, 43 base64url characters.
    private static func token(inFragment fragment: ArraySlice<UInt8>) throws(ParseError) -> Token {
        var found: Token?
        for pair in fragment.split(separator: LinkASCII.ampersand) {
            let equals = pair.firstIndex(of: LinkASCII.equals)
            guard pair[..<(equals ?? pair.endIndex)].elementsEqual("t".utf8) else { continue }
            guard found == nil else { throw .badToken }
            let value = equals.map { pair[($0 + 1)...] } ?? []
            guard value.count == Token.length, value.allSatisfy(LinkASCII.isBase64URL) else { throw .badToken }
            found = Token(value: String(decoding: value, as: UTF8.self))
        }
        guard let found else { throw .missingToken }
        return found
    }

    /// `open?query[#fragment]`, after `<scheme>://`. Only `hub` and `kind` are read.
    private static func parseOpen(_ rest: ArraySlice<UInt8>) throws(ParseError) -> HubLink {
        let authorityEnd = rest.firstIndex(where: LinkASCII.endsAuthority) ?? rest.endIndex
        guard LinkASCII.lowercased(rest[..<authorityEnd]) == "open" else { throw .badAppLink }
        guard authorityEnd < rest.endIndex, rest[authorityEnd] != LinkASCII.hash else { throw .missingHub }
        guard rest[authorityEnd] == LinkASCII.question else { throw .badAppLink }
        let query = rest[(authorityEnd + 1)...]
        let queryEnd = query.firstIndex(of: LinkASCII.hash) ?? query.endIndex

        var hub: HubOrigin?
        var kind: Kind?
        var sawKind = false
        for pair in query[..<queryEnd].split(separator: LinkASCII.ampersand) {
            let equals = pair.firstIndex(of: LinkASCII.equals)
            let name = String(decoding: pair[..<(equals ?? pair.endIndex)], as: UTF8.self)
            let raw = equals.map { String(decoding: pair[($0 + 1)...], as: UTF8.self) } ?? ""
            switch name {
            case "hub":
                guard hub == nil else { throw .badAppLink }
                guard let value = raw.removingPercentEncoding else { throw .notAnOrigin }
                hub = try origin(value)
            case "kind":
                guard !sawKind else { throw .badKind }
                sawKind = true
                guard let value = raw.removingPercentEncoding, let parsed = Kind(rawValue: value) else {
                    throw .badKind
                }
                kind = parsed
            default:
                continue // `t` and anything else: ignored, never read
            }
        }
        guard let hub else { throw .missingHub }
        return .open(hub: hub, kind: kind)
    }

    // MARK: Origins

    /// `host[:port]`, nothing else.
    private static func origin(authority: ArraySlice<UInt8>) throws(ParseError) -> HubOrigin {
        guard !authority.contains(LinkASCII.at) else { throw .userInfo }
        guard !authority.contains(where: { $0 == UInt8(ascii: "[") || $0 == UInt8(ascii: "]") }) else {
            throw .badHost // an IP literal
        }
        var hostBytes = authority
        var port: Int?
        if let colon = authority.lastIndex(of: LinkASCII.colon) {
            hostBytes = authority[..<colon]
            port = try self.port(authority[(colon + 1)...])
        }
        guard let host = dnsName(hostBytes),
              let origin = HubOrigin(port.map { "https://\(host):\($0)" } ?? "https://\(host)"),
              origin.host == host, origin.port == port
        else { throw .badHost }
        return origin
    }

    /// The host in lowercase if it is a DNS name as `isDNSName` describes, else nil.
    private static func dnsName(_ bytes: ArraySlice<UInt8>) -> String? {
        guard (1...253).contains(bytes.count) else { return nil }
        let lower = bytes.map(LinkASCII.lowercased)
        let labels = lower.split(separator: LinkASCII.dot, omittingEmptySubsequences: false)
        for label in labels {
            guard (1...63).contains(label.count),
                  label.allSatisfy({ LinkASCII.isLetter($0) || LinkASCII.isDigit($0) || $0 == LinkASCII.hyphen }),
                  label.first != LinkASCII.hyphen, label.last != LinkASCII.hyphen,
                  !label.starts(with: "xn--".utf8)
            else { return nil }
        }
        guard let last = labels.last?.first, LinkASCII.isLetter(last) else { return nil }
        return String(decoding: lower, as: UTF8.self)
    }

    /// 1 to 65535, written without a leading zero; nil for 443.
    private static func port(_ bytes: ArraySlice<UInt8>) throws(ParseError) -> Int? {
        guard (1...5).contains(bytes.count), bytes.allSatisfy(LinkASCII.isDigit), bytes.first != LinkASCII.zero,
              let value = Int(String(decoding: bytes, as: UTF8.self)), (1...65535).contains(value)
        else { throw .badPort }
        return value == 443 ? nil : value
    }
}

extension HubLink {
    /// The kind hint of an app link.
    public enum Kind: String, Sendable, CaseIterable {
        case invite, device, recovery
    }

    /// A one-time link's token: 43 base64url characters. A secret: its description is redacted, so printing a link
    /// never shows it; send `value` only to `POST /api/auth/token` and `register/begin`.
    public struct Token: Hashable, Sendable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
        static let length = 43

        /// The token as the link carried it.
        public let value: String

        public var description: String { "HubLink.Token(redacted)" }
        public var debugDescription: String { description }
        public var customMirror: Mirror { Mirror(self, children: [:]) }
    }

    /// Why a text is not a hub link.
    public enum ParseError: Error, Equatable, Sendable {
        /// Not a link of either form: another scheme, no `://`, empty.
        case unsupported
        /// A character outside visible ASCII: a look-alike letter, a space, a control character.
        case invalidCharacters
        /// `http`, or an origin that is not `https`.
        case notHTTPS
        /// `user[:password]@` before the host.
        case userInfo
        /// The host is not a plain DNS name (an IP address, an empty label, a trailing dot, a bad character).
        case badHost
        /// The port is empty, not a number from 1 to 65535, or has a leading zero.
        case badPort
        /// Something other than `https://host[:port]` where only an origin may be.
        case notAnOrigin
        /// An https link whose path is not exactly `/join`.
        case wrongPath
        /// A `/join` link without `t` in its fragment.
        case missingToken
        /// `t` is not 43 base64url characters, or appears twice.
        case badToken
        /// An app link that is not `<scheme>://open?…`, or names `hub` twice.
        case badAppLink
        /// An app link without `hub`.
        case missingHub
        /// An app link whose `kind` is not `invite`, `device` or `recovery`, or appears twice.
        case badKind
    }
}

/// Byte-level helpers for ASCII text.
enum LinkASCII {
    static let colon = UInt8(ascii: ":")
    static let slash = UInt8(ascii: "/")
    static let question = UInt8(ascii: "?")
    static let hash = UInt8(ascii: "#")
    static let ampersand = UInt8(ascii: "&")
    static let equals = UInt8(ascii: "=")
    static let at = UInt8(ascii: "@")
    static let dot = UInt8(ascii: ".")
    static let hyphen = UInt8(ascii: "-")
    static let zero = UInt8(ascii: "0")

    static func isVisible(_ byte: UInt8) -> Bool { (0x21...0x7E).contains(byte) }
    /// `/`, `?` or `#`: the end of a URL's authority.
    static func endsAuthority(_ byte: UInt8) -> Bool { byte == slash || byte == question || byte == hash }
    /// `?` or `#`: the end of a URL's path.
    static func endsPath(_ byte: UInt8) -> Bool { byte == question || byte == hash }
    static func isLetter(_ byte: UInt8) -> Bool { (0x41...0x5A).contains(byte) || (0x61...0x7A).contains(byte) }
    static func isDigit(_ byte: UInt8) -> Bool { (0x30...0x39).contains(byte) }
    static func isBase64URL(_ byte: UInt8) -> Bool {
        isLetter(byte) || isDigit(byte) || byte == hyphen || byte == UInt8(ascii: "_")
    }
    static func lowercased(_ byte: UInt8) -> UInt8 { (0x41...0x5A).contains(byte) ? byte + 0x20 : byte }
    static func lowercased(_ bytes: ArraySlice<UInt8>) -> String {
        String(decoding: bytes.map(lowercased), as: UTF8.self)
    }
}
