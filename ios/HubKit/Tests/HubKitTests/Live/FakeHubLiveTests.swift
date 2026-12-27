import Foundation
import Testing
@testable import HubKit

@Suite("Live: the fake hub")
struct FakeHubLiveTests {
    static let session = "l-0123456789abcdef"

    static func hub() async -> FakeHub {
        let hub = FakeHub(scenario: .default)
        await hub.installLiveModule()
        return hub
    }

    static func events(_ c: any LiveConnection, until stop: (LiveEvent) -> Bool) async -> [LiveEvent] {
        var out: [LiveEvent] = []
        for await e in c.events {
            out.append(e)
            if stop(e) { break }
        }
        return out
    }

    @Test func discoverySaysLiveUnlessItIsAnOlderHub() async throws {
        guard case .document(let on) = try await FakeHub().discovery() else { throw HubError.offline }
        #expect(on.live)
        guard case .document(let off) = try await FakeHub(conditions: .init(live: false)).discovery() else {
            throw HubError.offline
        }
        #expect(!off.live)
    }

    @Test func aViewerGetsMetaStateAndFramesAndItsDoneEndsTheSession() async throws {
        let hub = await Self.hub()
        let c = try await hub.openLive(moduleID: "browser", session: Self.session)
        var seen: [LiveEvent] = []
        for await e in c.events {
            seen.append(e)
            if case .message(.frame) = e {
                try await c.send(.pointer(.down, x: 0.5, y: 0.5))
                try await c.send(.done)
            }
        }
        // The hub's session title first, then the module's meta.
        #expect(seen.first == .message(.session(title: "Ваш ассистент говорит: «Решите капчу на shop.example.net и нажмите „Готово“»")))
        guard seen.count > 1, case .message(.meta(let meta)) = seen[1] else {
            Issue.record("no meta second")
            return
        }
        #expect(meta.title == "Sklep Przykład — logowanie")
        #expect(seen.contains(.message(.state(LiveModuleState(state: "done")))))
        #expect(seen.last == .closed(LiveClose(code: LiveClose.ended, reason: "over")))
        #expect(await hub.liveInputs() == [.pointer(.down, x: 0.5, y: 0.5), .done])
    }

    /// The fake module watches the focus as the browser module does: a click into a field of its page sends `focus`, a
    /// click elsewhere a blur, Tab the next field; nothing goes when the focus stays.
    @Test func aClickIntoAFieldSendsFocus() async throws {
        let hub = await Self.hub()
        let c = try await hub.openLive(moduleID: "browser", session: Self.session)
        let email = FakeLiveConnection.fields[0]
        let rect = try #require(email.rect)
        var focus: [LiveFocus] = []
        var sent = false
        for await e in c.events {
            if case .message(.frame) = e, !sent {
                sent = true
                try await c.send(.pointer(.down, x: rect.midX, y: rect.midY))
                try await c.send(.pointer(.up, x: rect.midX, y: rect.midY))
                try await c.send(.pointer(.up, x: rect.midX + 0.01, y: rect.midY))
                try await c.send(.key(.down, .tab))
                try await c.send(.key(.up, .tab))
                try await c.send(.pointer(.up, x: 0.9, y: 0.9))
                try await c.send(.pointer(.up, x: 0.95, y: 0.9))
            }
            if case .message(.focus(let f)) = e {
                focus.append(f)
                if focus.count == 3 { break }
            }
        }
        #expect(focus == [email, FakeLiveConnection.fields[1], .blur])
        #expect(email.kind == .email && FakeLiveConnection.fields[1].kind == .password)
        c.close()
    }

    @Test func aScriptedEndCarriesItsCode() async throws {
        let hub = await Self.hub()
        await hub.setLiveScript(.ends(state: nil, code: LiveClose.replaced, reason: "", after: .milliseconds(10)))
        let c = try await hub.openLive(moduleID: "browser", session: Self.session)
        let seen = await Self.events(c) { if case .closed = $0 { true } else { false } }
        #expect(seen.last == .closed(LiveClose(code: LiveClose.replaced)))
    }

    @Test func aModuleThePersonDoesNotSeeIsClosedWithAccess() async throws {
        let hub = FakeHub(scenario: .default)
        let c = try await hub.openLive(moduleID: "browser", session: Self.session)
        let seen = await Self.events(c) { _ in false }
        #expect(seen == [.closed(LiveClose(code: LiveClose.access))])
    }

    @Test func refusalsAndDropsAreTheScripts() async throws {
        let hub = await Self.hub()
        await hub.setLiveScript(.refuses(HubError(code: .rateLimited, status: 429)))
        await #expect(throws: HubError.self) { try await hub.openLive(moduleID: "browser", session: Self.session) }
        await hub.setLiveScript(.drops(after: .zero))
        let c = try await hub.openLive(moduleID: "browser", session: Self.session)
        let seen = await Self.events(c) { if case .closed = $0 { true } else { false } }
        #expect(seen.last == .closed(LiveClose(code: LiveClose.abnormal)))
        await #expect(throws: HubError.offline) { try await hub.openLive(moduleID: "browser", session: Self.session) }
        await #expect(throws: HubError.self) { try await hub.openLive(moduleID: "browser", session: "l-x") }
    }

    @Test func theLiveModuleShowsWithItsIcon() async throws {
        let hub = await Self.hub()
        let account = try await hub.account()
        #expect(account.modules.contains { $0.id == "browser" && $0.name == "Браузер" && $0.enabled })
        let icons = try await hub.moduleIcons()
        let hash = try #require(icons["browser"])
        let png = try await hub.moduleIcon(id: "browser", hash: hash)
        #expect(PNGCheck.isValid(png))
        #expect(PNGCheck.hash(png) == hash)
    }
}
