import Foundation
@testable import HubKit

/// A URLProtocol that answers from a handler registered per host, so that tests running in parallel each own a
/// host (`<unique>.example.org`) and never touch the network.
final class StubURLProtocol: URLProtocol, @unchecked Sendable {
    struct Answer: Sendable {
        var status: Int
        var headers: [String: String]
        var body: Data

        static func json(_ status: Int, _ body: String, headers: [String: String] = [:]) -> Answer {
            Answer(status: status, headers: ["Content-Type": "application/json"].merging(headers) { _, b in b },
                   body: Data(body.utf8))
        }

        static func html(_ status: Int, _ body: String = "<html><body>Bad gateway</body></html>") -> Answer {
            Answer(status: status, headers: ["Content-Type": "text/html"], body: Data(body.utf8))
        }

        static let noContent = Answer(status: 204, headers: [:], body: Data())
    }

    enum Outcome: Sendable {
        case answer(Answer)
        case failure(URLError.Code)
    }

    typealias Handler = @Sendable (URLRequest, Data) -> Outcome

    private static let lock = NSLock()
    nonisolated(unsafe) private static var handlers: [String: Handler] = [:]

    /// Registers `handler` for a fresh host and returns that host's origin and a configuration that uses the stub.
    static func register(_ handler: @escaping Handler) -> (HubOrigin, URLSessionConfiguration) {
        let host = "h\(UUID().uuidString.lowercased().prefix(12)).example.org"
        lock.withLock { handlers[host] = handler }
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StubURLProtocol.self]
        return (HubOrigin("https://\(host)")!, config)
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let host = request.url?.host ?? ""
        guard let handler = Self.lock.withLock({ Self.handlers[host] }) else {
            client?.urlProtocol(self, didFailWithError: URLError(.cannotFindHost))
            return
        }
        switch handler(request, Self.body(of: request)) {
        case .failure(let code):
            client?.urlProtocol(self, didFailWithError: URLError(code))
        case .answer(let a):
            let r = HTTPURLResponse(url: request.url!, statusCode: a.status, httpVersion: "HTTP/1.1", headerFields: a.headers)!
            if (300..<400).contains(a.status), let loc = a.headers["Location"], let url = URL(string: loc) {
                var next = request
                next.url = url
                client?.urlProtocol(self, wasRedirectedTo: next, redirectResponse: r)
            }
            client?.urlProtocol(self, didReceive: r, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: a.body)
            client?.urlProtocolDidFinishLoading(self)
        }
    }

    override func stopLoading() {}

    private static func body(of r: URLRequest) -> Data {
        if let b = r.httpBody { return b }
        guard let s = r.httpBodyStream else { return Data() }
        s.open()
        defer { s.close() }
        var out = Data()
        var buf = [UInt8](repeating: 0, count: 4096)
        while s.hasBytesAvailable {
            let n = s.read(&buf, maxLength: buf.count)
            if n <= 0 { break }
            out.append(buf, count: n)
        }
        return out
    }
}

/// Records the requests a stub saw.
final class RequestLog: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [(URLRequest, Data)] = []

    func add(_ r: URLRequest, _ body: Data) { lock.withLock { items.append((r, body)) } }
    var all: [(URLRequest, Data)] { lock.withLock { items } }
    var last: (URLRequest, Data)? { all.last }
}

/// A made-up but well-formed session token.
let tokenA = String(repeating: "A", count: 42) + "a"
let tokenB = String(repeating: "B", count: 42) + "b"

let testIdentity = ClientIdentity(version: "1.0.0", model: "iPhone", systemVersion: "26.1")

func signedInJSON(token: String, session: String = "ses_phone22222222222") -> String {
    """
    {"person":{"id":"per_alice22222222222","name":"Alice","role":"owner","superadmin":true},
     "account":{"id":"acc_family2222222222","name":"The Example Family"},
     "session":{"id":"\(session)","token":"\(token)","kind":"app","expires_at":"2026-12-15T16:40:00.000Z",
       "idle_timeout_seconds":43200}}
    """
}

func jsonObject(_ data: Data) -> [String: Any] {
    (try? JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
}
