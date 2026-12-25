import Foundation
import Testing
@testable import HubKit

/// The watch mode of the live screen (docs/CONTRACT.md "Live"): the module's `state` `watching` (view-only), the
/// viewer's `take`, and `live` with the known reason `handoff`.
@Suite("Live: the watch mode")
struct LiveWatchTests {
    private func state(_ text: String) -> LiveModuleState? {
        if case .state(let s) = LiveMessage.decode(text: text) { s } else { nil }
    }

    @Test func watchingDecodesAsAState() throws {
        let s = try #require(state(#"{"t":"state","state":"watching"}"#))
        #expect(s == LiveModuleState(state: "watching"))
        #expect(s.isWatching)
        #expect(s.endReason == nil)
        #expect(s.controlReason == nil)
        for word in ["live", "waiting", "done", "ended", "Watching", "watching "] {
            #expect(!LiveModuleState(state: word).isWatching, "\(word)")
        }
    }

    /// `handoff` is a token like `ended`'s `idle`: only the exact word on `live` maps; the module's string is never
    /// shown.
    @Test func handoffIsTheOneKnownReasonOfLive() throws {
        #expect(state(#"{"t":"state","state":"live","reason":"handoff"}"#)?.controlReason == .handoff)
        for reason in ["", "Handoff", "handoff ", "idle", "Please help me"] {
            #expect(LiveModuleState(state: "live", reason: reason).controlReason == nil, "\(reason)")
        }
        for word in ["watching", "ended", "done", "waiting"] {
            #expect(LiveModuleState(state: word, reason: "handoff").controlReason == nil, "\(word)")
        }
        #expect(LiveModuleState(state: "ended", reason: "handoff").endReason == nil)
    }

    /// The program behind the screen restarted (`memory`, `crash`) and the screen goes on: tokens on `live`, `waiting`
    /// and `watching` only; the module's string is never shown.
    @Test func memoryAndCrashAreTheRestartReasons() throws {
        #expect(state(#"{"t":"state","state":"live","reason":"memory"}"#)?.restartReason == .memory)
        #expect(state(#"{"t":"state","state":"waiting","reason":"crash"}"#)?.restartReason == .crash)
        let watching = try #require(state(#"{"t":"state","state":"watching","reason":"memory"}"#))
        #expect(watching.restartReason == .memory)
        #expect(watching.isWatching)
        #expect(watching.controlReason == nil)
        #expect(LiveModuleState(state: "live", reason: "crash").controlReason == nil)
        for reason in ["", "Memory", "memory ", "oom", "handoff", "idle", "The browser crashed"] {
            #expect(LiveModuleState(state: "live", reason: reason).restartReason == nil, "\(reason)")
        }
        // `live` with `handoff` stays only a control reason.
        #expect(state(#"{"t":"state","state":"live","reason":"handoff"}"#)?.restartReason == nil)
        for word in ["done", "ended", "surprise", "Live"] {
            #expect(LiveModuleState(state: word, reason: "memory").restartReason == nil, "\(word)")
        }
        #expect(LiveModuleState(state: "ended", reason: "crash").endReason == nil)
    }

    @Test func takeIsTheContractsJSON() {
        #expect(LiveInput.take.json == #"{"t":"take"}"#)
    }

    // MARK: The fake module

    static func hub(_ script: FakeLiveScript) async -> FakeHub {
        let hub = FakeHub(scenario: .default)
        await hub.installLiveModule()
        await hub.setLiveTitle("")
        await hub.setLiveScript(script)
        return hub
    }

    /// The states a viewer gets, until `stop` says so; frames are skipped.
    static func states(_ c: any LiveConnection, until stop: ([LiveModuleState]) -> Bool) async -> [LiveModuleState] {
        var out: [LiveModuleState] = []
        for await e in c.events {
            if case .message(.state(let s)) = e { out.append(s) }
            if case .closed = e { break }
            if stop(out) { break }
        }
        return out
    }

    /// Watch → take → done → watch: the line stays open, `take` brings `live`, `done` brings `watching` again.
    @Test func aWatchScreenTakesAndHandsBackOnTheSameLine() async throws {
        let hub = await Self.hub(.watch(handoffAfter: nil))
        let c = try await hub.openLive(moduleID: "browser", session: FakeHubLiveTests.session)
        var first: [LiveEvent] = []
        for await e in c.events {
            first.append(e)
            if case .message(.state) = e { break }
        }
        #expect(first.first == .message(.session(title: "")))
        #expect(first.last == .message(.state(LiveModuleState(state: "watching"))))
        try await c.send(.take)
        #expect(await Self.states(c) { !$0.isEmpty } == [LiveModuleState(state: "live")])
        try await c.send(.done)
        #expect(await Self.states(c) { !$0.isEmpty } == [LiveModuleState(state: "watching")])
        try await c.send(.take)
        #expect(await Self.states(c) { !$0.isEmpty } == [LiveModuleState(state: "live")])
        #expect(await hub.liveInputs() == [.take, .done, .take])
        c.close()
    }

    /// A hand-off while watching: the same line switches to `live` with the reason `handoff`.
    @Test func aHandOffWhileWatchingIsLiveWithItsReason() async throws {
        let hub = await Self.hub(.watch(handoffAfter: .milliseconds(10)))
        let c = try await hub.openLive(moduleID: "browser", session: FakeHubLiveTests.session)
        let seen = await Self.states(c) { $0.count >= 2 }
        #expect(seen == [LiveModuleState(state: "watching"), LiveModuleState(state: "live", reason: "handoff")])
        try await c.send(.done)
        #expect(await Self.states(c) { !$0.isEmpty } == [LiveModuleState(state: "watching")])
        c.close()
    }
}
