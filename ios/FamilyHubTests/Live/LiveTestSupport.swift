import Foundation
import HubKit
@testable import FamilyHub

/// A viewer connection the test drives by hand: it emits what the test says and records what the viewer sends.
final class ManualLiveConnection: LiveConnection, @unchecked Sendable {
    let events: AsyncStream<LiveEvent>
    private let continuation: AsyncStream<LiveEvent>.Continuation
    private let lock = NSLock()
    private var _sent: [LiveInput] = []
    private var _closed = false

    init() {
        (events, continuation) = AsyncStream.makeStream(of: LiveEvent.self)
    }

    var sent: [LiveInput] { lock.withLock { _sent } }
    /// The viewer closed it.
    var closed: Bool { lock.withLock { _closed } }

    func emit(_ event: LiveEvent) {
        continuation.yield(event)
        if case .closed = event { continuation.finish() }
    }

    /// The module's first words, `meta` and `state` (nil: `meta` alone).
    func emitMeta(title: String = "Sklep Przykład — logowanie", url: String = "https://shop.example.net/login",
                  size: LiveSize = LiveSize(width: 1280, height: 800), state: String? = "live") {
        emit(.message(.meta(LiveMeta(size: size, title: title, url: url))))
        if let state { emitState(state) }
    }

    func close(code: Int, reason: String = "") { emit(.closed(LiveClose(code: code, reason: reason))) }

    /// The module's `state`.
    func emitState(_ state: String, reason: String = "") {
        emit(.message(.state(LiveModuleState(state: state, reason: reason))))
    }

    func send(_ input: LiveInput) async throws {
        try lock.withLock {
            if _closed { throw HubError.unreachable("closed") }
            _sent.append(input)
        }
    }

    func close() {
        lock.withLock { _closed = true }
        continuation.finish()
    }
}

/// Opens the next scripted result for each upgrade: a connection, or an error; a fresh connection when none is left.
@MainActor
final class ManualLiveOpener: LiveOpener {
    var results: [Result<ManualLiveConnection, any Error>] = []
    private(set) var opened: [ManualLiveConnection] = []
    private(set) var attempts = 0

    func open(_ target: LiveTarget) async throws -> any LiveConnection {
        attempts += 1
        let next = results.isEmpty ? .success(ManualLiveConnection()) : results.removeFirst()
        let c = try next.get()
        opened.append(c)
        return c
    }

    var last: ManualLiveConnection? { opened.last }
}

enum LiveTests {
    static let session = "l-0123456789abcdef"
    static let target = LiveTarget(origin: TestOrigins.main, module: "browser", session: session,
                                   moduleName: "Browser")

    @MainActor
    static func model(_ opener: ManualLiveOpener, defaults: UserDefaults? = nil) -> LiveViewerModel {
        // No shape of another test's screen.
        let m = LiveViewerModel(target: target, opener: opener,
                                defaults: defaults ?? UserDefaults(suiteName: "live-\(UUID().uuidString)")!)
        m.delayScale = 0.01
        // Most tests send no picture: what the line said shows soon without one.
        m.pictureLimit = .milliseconds(30)
        m.doneGrace = .milliseconds(100)
        return m
    }
}
