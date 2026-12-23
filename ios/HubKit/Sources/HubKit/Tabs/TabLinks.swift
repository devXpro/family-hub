import Foundation

/// How a link of a tab opens (UI0 R9): a link to the hub's own origin under `/api/<this module's id>/public/` (the
/// module's public sub-path, whose risky types the hub serves as downloads) opens at once; any other link shows its
/// host first.
public enum TabLinks {
    /// `url` is under this module's public sub-path on `origin`: the scheme, host and port are the hub's exactly, no
    /// user info, and the raw path starts with `/api/<module>/public/` with no dot segment and no escaped dot or slash
    /// after it (the path is compared as sent, never decoded).
    public static func opensAtOnce(_ url: URL, origin: HubOrigin, module: String) -> Bool {
        guard !module.isEmpty, url.scheme?.lowercased() == "https", url.user == nil, url.password == nil,
              url.host(percentEncoded: true)?.lowercased() == origin.host
        else { return false }
        let port = url.port == 443 ? nil : url.port
        guard port == origin.port else { return false }
        let path = url.path(percentEncoded: true)
        let prefix = "/api/\(module)/public/"
        guard path.hasPrefix(prefix) else { return false }
        let rest = path.dropFirst(prefix.count).lowercased()
        let segments = rest.split(separator: "/", omittingEmptySubsequences: false)
        guard !segments.contains(where: { $0 == "." || $0 == ".." }), !rest.contains("%2e"), !rest.contains("%2f"),
              !rest.contains("%5c"), !rest.contains("\\")
        else { return false }
        return true
    }
}
