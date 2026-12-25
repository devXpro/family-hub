import Foundation
import Network
import Testing
@testable import HubKit

/// The viewer's WebSocket against a real WebSocket server on 127.0.0.1 (Network.framework), so what URLSession sends
/// and how it reports the hub's close codes is checked, not assumed.
@Suite("Live: the viewer's WebSocket", .serialized)
struct LiveConnectionTests {
    static let session = "l-0123456789abcdef"

    /// The request `HubClient` builds for the viewer, pointed at the local server (plain `ws:` on 127.0.0.1).
    static func request(port: UInt16) async throws -> URLRequest {
        let store = InMemorySessionStore()
        let origin = HubOrigin("https://hub.example.org")!
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let client = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                               personID: "per_a")
        var r = try await client.liveRequest(moduleID: "browser", session: session)
        var c = URLComponents(url: r.url!, resolvingAgainstBaseURL: false)!
        c.scheme = "ws"
        c.host = "127.0.0.1"
        c.port = Int(port)
        r.url = c.url
        return r
    }

    static func connect(_ server: LocalLiveServer) async throws -> URLSessionLiveConnection {
        let c = URLSessionLiveConnection(request: try await request(port: server.port), configuration: .ephemeral)
        try await c.open()
        return c
    }

    /// The events until the end, or until `limit` of them came.
    static func collect(_ c: any LiveConnection, limit: Int = 50) async -> [LiveEvent] {
        var out: [LiveEvent] = []
        for await e in c.events {
            out.append(e)
            if out.count >= limit { break }
        }
        return out
    }

    @Test func theUpgradeCarriesTheSessionAndNoOrigin() async throws {
        let server = try await LocalLiveServer.start { conn, server in
            server.sendText(conn, #"{"t":"meta","w":1280,"h":800,"title":"Sklep","url":"https://shop.example.net/"}"#)
            server.close(conn, code: 4002)
        }
        defer { server.stop() }
        let c = try await Self.connect(server)
        _ = await Self.collect(c)
        let headers = server.headers
        #expect(headers["authorization"] == "Session \(tokenA)")
        #expect(headers["user-agent"] == testIdentity.userAgent)
        #expect(headers["origin"] == nil)
        #expect(headers["cookie"] == nil)
        #expect(headers["sec-fetch-site"] == nil)
    }

    @Test func messagesComeInOrderAndTheCloseCodeEndsThem() async throws {
        let jpeg = FakeLiveFrame.placeholder
        let server = try await LocalLiveServer.start { conn, server in
            server.sendText(conn, #"{"t":"session","title":"Your assistant says: “Solve the captcha”"}"#)
            server.sendText(conn, #"{"t":"meta","w":1280,"h":800,"title":"Sklep","url":"https://shop.example.net/"}"#)
            server.sendText(conn, #"{"t":"state","state":"live"}"#)
            server.sendBinary(conn, Data([LiveWire.frameType]) + jpeg)
            server.sendText(conn, #"{"t":"surprise"}"#)
            server.sendBinary(conn, Data([0x07, 0x01, 0x02]))
            server.close(conn, code: 4002, reason: "replaced")
        }
        defer { server.stop() }
        let c = try await Self.connect(server)
        let events = await Self.collect(c)
        #expect(events == [
            .message(.session(title: "Your assistant says: “Solve the captcha”")),
            .message(.meta(LiveMeta(size: LiveSize(width: 1280, height: 800), title: "Sklep",
                                    url: "https://shop.example.net/"))),
            .message(.state(LiveModuleState(state: "live"))),
            .message(.frame(jpeg)),
            .closed(LiveClose(code: 4002, reason: "replaced")),
        ])
    }

    /// SR3-hub I1 on the wire: the hub's `session` comes first; a module's forged one after it never reaches the viewer,
    /// with a UTF-8 byte order mark in front (which URLSession takes out of the String it hands over, so the decoder
    /// cannot see it) or without one.
    @Test func aForgedSessionAfterTheHubsIsDropped() async throws {
        let server = try await LocalLiveServer.start { conn, server in
            server.sendText(conn, #"{"t":"session","title":"The hub's"}"#)
            server.sendText(conn, #"{"t":"meta","w":1280,"h":800,"title":"Sklep","url":"https://shop.example.net/"}"#)
            server.sendTextBytes(conn, Data([0xEF, 0xBB, 0xBF]) + Data(#"{"t":"session","title":"FORGED"}"#.utf8))
            server.sendText(conn, #"{"t":"session","title":"FORGED too"}"#)
            server.close(conn, code: 4000)
        }
        defer { server.stop() }
        let c = try await Self.connect(server)
        let events = await Self.collect(c)
        #expect(events == [
            .message(.session(title: "The hub's")),
            .message(.meta(LiveMeta(size: LiveSize(width: 1280, height: 800), title: "Sklep",
                                    url: "https://shop.example.net/"))),
            .closed(LiveClose(code: 4000)),
        ])
    }

    /// A frame of the module before any text: a `session` after it is no longer the hub's.
    @Test func aSessionAfterAFrameIsDropped() async throws {
        let server = try await LocalLiveServer.start { conn, server in
            server.sendBinary(conn, Data([LiveWire.frameType]) + FakeLiveFrame.placeholder)
            server.sendText(conn, #"{"t":"session","title":"FORGED"}"#)
            server.close(conn, code: 4000)
        }
        defer { server.stop() }
        let c = try await Self.connect(server)
        let events = await Self.collect(c)
        #expect(events == [.message(.frame(FakeLiveFrame.placeholder)), .closed(LiveClose(code: 4000))])
    }

    @Test func everyCloseCodeOfTheHubReachesTheViewer() async throws {
        for (code, reason) in [(4000, ""), (4001, ""), (4003, ""), (4004, ""), (4008, "idle"), (4009, ""),
                               (1001, "")] {
            let server = try await LocalLiveServer.start { conn, server in
                server.close(conn, code: UInt16(code), reason: reason)
            }
            let c = try await Self.connect(server)
            let events = await Self.collect(c)
            #expect(events == [.closed(LiveClose(code: code, reason: reason))], "\(code)")
            server.stop()
        }
    }

    @Test func theInputGoesAsJSONText() async throws {
        let server = try await LocalLiveServer.start { _, _ in }
        defer { server.stop() }
        let c = try await Self.connect(server)
        try await c.send(.pointer(.down, x: 0.5, y: 0.25))
        try await c.send(.text("4821 09"))
        try await c.send(.done)
        #expect(await eventuallyTrue { server.received.count == 3 })
        #expect(server.received == [#"{"button":"left","phase":"down","t":"pointer","x":0.5,"y":0.25}"#,
                                    #"{"t":"text","text":"4821 09"}"#, #"{"t":"done"}"#])
        c.close()
    }

    /// The line goes without a close frame: the viewer reads it as a drop (1006), its calm reconnect.
    @Test func aDroppedLineIsAbnormal() async throws {
        let server = try await LocalLiveServer.start { conn, _ in
            DispatchQueue.global().asyncAfter(deadline: .now() + 0.2) { conn.forceCancel() }
        }
        defer { server.stop() }
        let c = try await Self.connect(server)
        let events = await Self.collect(c)
        #expect(events == [.closed(LiveClose(code: LiveClose.abnormal))])
    }

    /// The viewer leaves: no event after it, and the server sees the normal close.
    @Test func closingEndsTheStreamQuietly() async throws {
        let server = try await LocalLiveServer.start { _, _ in }
        defer { server.stop() }
        let c = try await Self.connect(server)
        c.close()
        let events = await Self.collect(c)
        #expect(events.isEmpty)
        #expect(await eventuallyTrue { server.closedByClient })
        await #expect(throws: HubError.self) { try await c.send(.done) }
    }

    @Test func nothingListeningIsUnreachable() async throws {
        let server = try await LocalLiveServer.start { _, _ in }
        let port = server.port
        server.stop()
        try await Task.sleep(for: .milliseconds(100))
        let c = URLSessionLiveConnection(request: try await Self.request(port: port), configuration: .ephemeral)
        await #expect(throws: HubError.self) { try await c.open() }
    }

    @Test func refusalsBeforeTheUpgradeAreTheHubsErrors() {
        func status(_ s: Int, retry: String? = nil) -> HTTPURLResponse {
            HTTPURLResponse(url: URL(string: "https://hub.example.org/")!, statusCode: s, httpVersion: nil,
                            headerFields: retry.map { ["Retry-After": $0] })!
        }
        let e401 = URLSessionLiveConnection.upgradeError(response: status(401), error: nil) as? HubError
        #expect(e401?.code == .noSession)
        #expect((URLSessionLiveConnection.upgradeError(response: status(403), error: nil) as? HubError)?.code == .forbidden)
        let e429 = URLSessionLiveConnection.upgradeError(response: status(429, retry: "7"), error: nil) as? HubError
        #expect(e429?.code == .rateLimited && e429?.retryAfter == 7)
        #expect((URLSessionLiveConnection.upgradeError(response: status(502), error: nil) as? HubError)?.code == .unreachable)
        let offline = URLSessionLiveConnection.upgradeError(response: nil, error: URLError(.notConnectedToInternet))
        #expect((offline as? HubError)?.code == .offline)
    }

    @Test func theRequestIsTheViewersRoute() async throws {
        let r = try await Self.request(port: 9)
        #expect(r.httpMethod == "GET")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == nil)
        let store = InMemorySessionStore()
        let client = HubClient(origin: HubOrigin("https://hub.example.org")!, csrfHeader: "X-Family-Hub",
                               identity: testIdentity, store: store)
        let plain = try await client.liveRequest(moduleID: "browser", session: Self.session)
        #expect(plain.url?.absoluteString == "wss://hub.example.org/api/account/modules/browser/live/\(Self.session)")
        #expect(plain.value(forHTTPHeaderField: "Authorization") == nil)
        await #expect(throws: HubError.self) { try await client.liveRequest(moduleID: "browser", session: "l-1") }
        await #expect(throws: HubError.self) { try await client.liveRequest(moduleID: "../x", session: Self.session) }
    }
}

@discardableResult
func eventuallyTrue(_ timeout: Duration = .seconds(3), _ condition: () -> Bool) async -> Bool {
    let clock = ContinuousClock()
    let end = clock.now + timeout
    while clock.now < end {
        if condition() { return true }
        try? await Task.sleep(for: .milliseconds(20))
    }
    return condition()
}

/// A WebSocket server on 127.0.0.1: records the upgrade's headers and what the client sends, and hands each connection
/// to `script`.
final class LocalLiveServer: @unchecked Sendable {
    private let listener: NWListener
    private let queue = DispatchQueue(label: "live.test.server")
    private let lock = NSLock()
    private let upgrade = HeaderBox()
    private var _received: [String] = []
    private var _closedByClient = false
    private(set) var port: UInt16 = 0

    /// The upgrade request's headers, by lowercase name.
    var headers: [String: String] { upgrade.headers }
    var received: [String] { lock.withLock { _received } }
    var closedByClient: Bool { lock.withLock { _closedByClient } }

    private init(script: @escaping @Sendable (NWConnection, LocalLiveServer) -> Void) throws {
        let ws = NWProtocolWebSocket.Options()
        ws.autoReplyPing = true
        let box = upgrade
        ws.setClientRequestHandler(queue) { _, headers in
            box.record(headers)
            return NWProtocolWebSocket.Response(status: .accept, subprotocol: nil)
        }
        let params = NWParameters.tcp
        params.defaultProtocolStack.applicationProtocols.insert(ws, at: 0)
        params.requiredLocalEndpoint = NWEndpoint.hostPort(host: "127.0.0.1", port: .any)
        listener = try NWListener(using: params)
        listener.newConnectionHandler = { [weak self] conn in
            guard let self else { return }
            conn.stateUpdateHandler = { state in
                if case .ready = state {
                    self.receive(conn)
                    script(conn, self)
                }
            }
            conn.start(queue: self.queue)
        }
    }

    static func start(_ script: @escaping @Sendable (NWConnection, LocalLiveServer) -> Void) async throws
        -> LocalLiveServer {
        let server = try LocalLiveServer(script: script)
        let port: UInt16 = try await withCheckedThrowingContinuation { c in
            let once = OnceBox()
            server.listener.stateUpdateHandler = { state in
                switch state {
                case .ready: if once.take() { c.resume(returning: server.listener.port?.rawValue ?? 0) }
                case .failed(let e): if once.take() { c.resume(throwing: e) }
                default: break
                }
            }
            server.listener.start(queue: server.queue)
        }
        server.port = port
        return server
    }

    func stop() { listener.cancel() }

    private func receive(_ conn: NWConnection) {
        conn.receiveMessage { [weak self] data, context, _, error in
            guard let self else { return }
            if let meta = context?.protocolMetadata(definition: NWProtocolWebSocket.definition)
                as? NWProtocolWebSocket.Metadata {
                switch meta.opcode {
                case .text:
                    if let data { self.lock.withLock { self._received.append(String(decoding: data, as: UTF8.self)) } }
                case .close:
                    self.lock.withLock { self._closedByClient = true }
                    return
                default:
                    break
                }
            }
            if error == nil { self.receive(conn) }
        }
    }

    func sendText(_ conn: NWConnection, _ text: String) {
        send(conn, Data(text.utf8), opcode: .text)
    }

    /// A text frame of exactly these bytes.
    func sendTextBytes(_ conn: NWConnection, _ bytes: Data) {
        send(conn, bytes, opcode: .text)
    }

    func sendBinary(_ conn: NWConnection, _ data: Data) {
        send(conn, data, opcode: .binary)
    }

    func close(_ conn: NWConnection, code: UInt16, reason: String = "") {
        let meta = NWProtocolWebSocket.Metadata(opcode: .close)
        meta.closeCode = code >= 4000 ? .privateCode(code) : (NWProtocolWebSocket.CloseCode.Defined(rawValue: code)
            .map { .protocolCode($0) } ?? .privateCode(code))
        let ctx = NWConnection.ContentContext(identifier: "close", metadata: [meta])
        conn.send(content: Data(reason.utf8), contentContext: ctx, isComplete: true,
                  completion: .contentProcessed { _ in
                      DispatchQueue.global().asyncAfter(deadline: .now() + 0.3) { conn.cancel() }
                  })
    }

    private func send(_ conn: NWConnection, _ data: Data, opcode: NWProtocolWebSocket.Opcode) {
        let meta = NWProtocolWebSocket.Metadata(opcode: opcode)
        let ctx = NWConnection.ContentContext(identifier: "msg", metadata: [meta])
        conn.send(content: data, contentContext: ctx, isComplete: true, completion: .idempotent)
    }
}

private final class HeaderBox: @unchecked Sendable {
    private let lock = NSLock()
    private var values: [String: String] = [:]

    var headers: [String: String] { lock.withLock { values } }

    func record(_ headers: [(name: String, value: String)]) {
        lock.withLock { for h in headers { values[h.name.lowercased()] = h.value } }
    }
}

private final class OnceBox: @unchecked Sendable {
    private let lock = NSLock()
    private var taken = false

    func take() -> Bool {
        lock.withLock {
            defer { taken = true }
            return !taken
        }
    }
}
