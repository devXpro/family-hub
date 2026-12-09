import Foundation

/// The host a person is shown before a module's link opens (a tab row's, a notification's), in ASCII as `HubOrigin`
/// shows an address: an internationalized name in its `xn--` form, so that a look-alike of another domain (a Cyrillic
/// "а" in a Latin name) shows as the gibberish it is, never as the letters it imitates.
///
/// The hub already refuses a tab link whose host is not ASCII; this is the app's second line.
public enum LinkHost {
    /// The host of `url` in lowercase ASCII, an internationalized name as punycode; nil when it cannot be shown that
    /// way: no host, a percent-escape (whose decoded letters would be what a browser visits), user info, or any
    /// character outside visible ASCII. A link whose host is nil is not offered at all.
    public static func ascii(_ url: URL) -> String? {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false), parts.user == nil,
              parts.password == nil, let host = parts.encodedHost, !host.isEmpty
        else { return nil }
        let bytes = Array(host.utf8)
        guard bytes.allSatisfy(LinkASCII.isVisible), !bytes.contains(UInt8(ascii: "%")), !bytes.contains(LinkASCII.at)
        else { return nil }
        return String(decoding: bytes.map(LinkASCII.lowercased), as: UTF8.self)
    }

    /// Whether `url` goes to `origin` itself: https, the same ASCII host and the same port. Such a link opens without
    /// the question, as the hub's own pages do.
    public static func isOrigin(_ url: URL, _ origin: HubOrigin) -> Bool {
        guard url.scheme?.lowercased() == "https", let host = ascii(url) else { return false }
        let port = url.port == 443 ? nil : url.port
        return host == origin.host && port == origin.port
    }
}
