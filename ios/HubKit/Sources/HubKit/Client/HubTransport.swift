import Foundation

/// The HTTP layer under `HubClient` and `Discovery`: a URLSession that keeps no cookies and no cache and never
/// follows a redirect (a redirect would carry the session header to wherever it points), and the mapping of answers
/// to `HubError`.
enum HubTransport {
    /// A session on a copy of `base`, with cookies and caching off whatever `base` says.
    static func makeSession(_ base: URLSessionConfiguration) -> URLSession {
        URLSession(configuration: hardened(base), delegate: NoRedirects(), delegateQueue: nil)
    }

    /// `base` with no cookies (`httpShouldSetCookies` false, no cookie storage, accept none) and no cache.
    static func hardened(_ base: URLSessionConfiguration) -> URLSessionConfiguration {
        // swiftlint:disable:next force_cast
        let c = base.copy() as! URLSessionConfiguration
        c.httpShouldSetCookies = false
        c.httpCookieAcceptPolicy = .never
        c.httpCookieStorage = nil
        c.urlCache = nil
        c.requestCachePolicy = .reloadIgnoringLocalAndRemoteCacheData
        c.urlCredentialStorage = nil
        return c
    }

    /// Sends `request`; a transport failure becomes `HubError` (`offline`, `unreachable`) or `CancellationError`.
    static func send(_ request: URLRequest, session: URLSession) async throws -> (Data, HTTPURLResponse) {
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            throw HubError.from(transport: error)
        }
        guard let http = response as? HTTPURLResponse else {
            throw HubError.unreachable("not an HTTP answer")
        }
        return (data, http)
    }

    /// True when the answer says it is JSON.
    static func isJSON(_ r: HTTPURLResponse) -> Bool {
        (r.value(forHTTPHeaderField: "Content-Type") ?? "").lowercased().contains("application/json")
    }

    /// The error of a non-2xx answer. JSON: the hub's `{"error","message",…}` (a JSON answer without a usable code
    /// is `internal`); anything else, a proxy's page included, is `unreachable`.
    static func error(data: Data, response: HTTPURLResponse) -> HubError {
        let status = response.statusCode
        guard isJSON(response) else {
            return .unreachable(status: status, "the hub answered \(status) without JSON")
        }
        let body = (try? HubJSON.decoder().decode([String: JSONValue].self, from: data)) ?? [:]
        let wire = body["error"]?.stringValue ?? ""
        var details = body
        details["error"] = nil
        details["message"] = nil
        let retry = response.value(forHTTPHeaderField: "Retry-After").flatMap { Int($0.trimmingCharacters(in: .whitespaces)) }
        return HubError(code: wire.isEmpty ? .internal : HubErrorCode(wire: wire), status: status,
                        message: body["message"]?.stringValue ?? HTTPURLResponse.localizedString(forStatusCode: status),
                        module: body["module"]?.stringValue, reason: body["reason"]?.stringValue,
                        retryAfter: retry.flatMap { $0 > 0 ? $0 : nil }, details: details)
    }
}

/// Refuses every redirect: the 3xx itself is answered, and HubKit treats it as an unreachable hub.
private final class NoRedirects: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest) async -> URLRequest? {
        nil
    }
}
