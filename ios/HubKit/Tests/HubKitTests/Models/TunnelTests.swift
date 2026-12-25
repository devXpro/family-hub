import Foundation
@testable import HubKit
import Testing

/// The tunnel card's API (DESIGN.md §8.12, the per-module home network): the state's decoding, the requests, and the
/// fake hub's rules.
@Suite("Tunnels")
struct TunnelTests {
    /// DESIGN.md §8.12's sample after the per-module home network: no general `lan`, `lan` per row, only the kill
    /// switch in `effective` and `defaults`.
    static let hubJSON = #"""
    {
      "scope": "hub", "available": true, "reason": "",
      "profile": {"type": "wireguard", "address": "10.66.0.2/32", "endpoint_host": "vpn.example.net", "endpoint_port": 51820,
        "peer_fingerprint": "xTIBA5rb", "preshared_key": true, "keepalive": 25, "mtu": 0,
        "warnings": [{"code": "conf_ipv6_dropped", "line": 3, "message": "the IPv6 address is left out", "warning": true}],
        "uploaded_at": "2026-12-21T20:00:00.000Z"},
      "kill_switch": false,
      "modules": [
        {"id": "portal", "name": "Portal", "title": {"en": "Portal", "ru": "Портал", "pt-BR": "Portal BR"},
         "eligible": true, "on": true, "kill_switch": null, "lan": false,
         "effective": {"kill_switch": {"value": true, "source": "module"}},
         "defaults": {"kill_switch": {"value": true, "source": "module"}},
         "route": {"state": "tunnel", "since": "2026-12-21T20:10:00.000Z", "error": "", "error_code": ""},
         "sessions": []},
        {"id": "school", "name": "School", "eligible": true, "on": false, "kill_switch": null, "lan": true,
         "effective": {"kill_switch": {"value": false, "source": "tunnel"}},
         "defaults": {"kill_switch": {"value": false, "source": "tunnel"}},
         "route": null,
         "sessions": [{"person": "per_a", "name": "Alice", "color": 1, "route": null},
                      {"person": "per_m", "name": "Marek", "color": 0, "route": null}]}
      ],
      "check": {"ok": true, "exit_ip": "198.51.100.24", "country": "PL", "colo": "WAW", "error": "", "at": "2026-12-21T20:15:02.000Z"},
      "route_counts": {"tunnel": 1, "pending": 0, "blocked": 0, "direct": 0, "error": 0},
      "status": {"state": "up", "latest_handshake": "2026-12-21T20:15:02.000Z", "down_since": null, "rx_bytes": 123456,
        "tx_bytes": 65432, "error": "", "error_code": ""},
      "status_at": "2026-12-21T20:15:20.000Z",
      "applied": true,
      "incident": null,
      "events": [{"kind": "restored", "at": "2026-12-21T20:31:00.000Z"}, {"kind": "down_blocked", "at": "2026-12-21T20:12:00.000Z"},
        {"kind": "profile", "at": "2026-12-21T20:00:00.000Z"}, {"kind": "a_newer_kind", "at": "2026-12-21T19:00:00.000Z"}],
      "updated_at": "2026-12-21T20:10:00.000Z",
      "updated_by": "per_x",
      "broken": [{"account": "acc_7q2mxk", "error": "unreadable"}]
    }
    """#

    static let familyJSON = #"""
    {"scope": "family", "available": true, "reason": "", "profile": null, "kill_switch": true,
     "modules": [{"id": "browser", "name": "Browser", "title": {"en": "Browser", "ru": "Браузер"}, "eligible": true, "on": true, "kill_switch": false, "lan": false,
       "effective": {"kill_switch": {"value": false, "source": "override"}},
       "defaults": {"kill_switch": {"value": true, "source": "module"}}, "route": null,
       "sessions": [{"person": "per_alice", "name": "Alice", "color": 1,
                     "route": {"state": "direct", "since": "2026-12-22T11:12:00.000Z", "error": "", "error_code": ""}},
                    {"person": "per_gone", "name": "", "color": null, "route": null},
                    {"person": "per_odd", "name": "Odd", "color": 99, "route": {"state": "teleported"}}]}],
     "check": null, "route_counts": {"tunnel": 0, "pending": 2, "blocked": 0, "direct": 1, "error": 0},
     "status": null, "applied": true, "incident": null, "events": null}
    """#

    static func decode(_ json: String) throws -> TunnelState {
        try HubJSON.decoder().decode(TunnelState.self, from: Data(json.utf8))
    }

    // MARK: Decoding

    @Test func theHubsStateDecodesWithTheRowsOwnHomeNetwork() throws {
        let s = try Self.decode(Self.hubJSON)
        #expect(s.scope == .hub && s.available && s.phase == .up)
        #expect(s.profile?.shortAddress == "10.66.0.2" && s.profile?.endpoint == "vpn.example.net:51820")
        #expect(s.profile?.presharedKey == true && s.profile?.warnings.first?.code == "conf_ipv6_dropped")
        #expect(s.modules.map(\.lan) == [false, true])
        #expect(s.modules[0].effectiveKillSwitch == TunnelSetting(value: true, source: .module))
        #expect(s.modules[0].defaultKillSwitch == TunnelSetting(value: true, source: .module))
        #expect(s.modules[0].route?.state == .tunnel && s.modules[1].route == nil)
        #expect(!s.modules[0].hasOwnSettings && s.modules[1].hasOwnSettings)
        #expect(s.check?.exitIP == "198.51.100.24" && s.check?.country == "PL")
        #expect(s.routeCounts.tunnel == 1)
        #expect(s.events.map(\.kind) == [.restored, .downBlocked, .profile, nil])
        #expect(s.broken == [TunnelBroken(account: "acc_7q2mxk", error: .unreadable)])
        #expect(s.modules[0].sessions.isEmpty)
    }

    @Test func aFamilysSessionsDecodeWithGonePeopleAndUnknownStates() throws {
        let s = try Self.decode(Self.familyJSON)
        #expect(s.phase == .empty && s.killSwitch && s.events.isEmpty && s.broken.isEmpty)
        let m = s.modules[0]
        #expect(m.killSwitch == false && m.hasOwnSettings)
        #expect(m.effectiveKillSwitch.source == .override && m.defaultKillSwitch == TunnelSetting(value: true, source: .module))
        #expect(s.sessions.map(\.name) == ["Alice", "", "Odd"])
        #expect(s.sessions[0].route?.state == .direct && s.sessions[1].route == nil)
        #expect(s.sessions[1].color == nil, "a gone person has no colour")
        #expect(s.sessions[2].color == nil, "a colour outside the palette is dropped")
        #expect(s.sessions[2].route?.state == .pending, "an unknown route state reads as pending")
        #expect(!s.holds)
    }

    @Test func phasesFollowTheProfileTheErrorAndTheStatus() throws {
        var s = try Self.decode(Self.hubJSON)
        s.status?.state = .down
        #expect(s.phase == .down)
        s.status?.state = .error
        #expect(s.phase == .error)
        s.status = nil
        #expect(s.phase == .applying)
        s.profileError = .refused
        #expect(s.phase == .profileError)
        s.available = false
        #expect(s.phase == .unavailable)
        #expect(TunnelProfileError(wire: "too_many") == .tooMany)
        #expect(TunnelProfileError(wire: "later") == .other("later"))
    }

    /// A row is named by its tab's title in the person's language, else English, else the manifest's name.
    @Test func aRowIsNamedByItsTabTitle() throws {
        let s = try Self.decode(Self.hubJSON)
        #expect(s.modules[0].displayName("ru") == "Портал")
        #expect(s.modules[0].displayName("pt-BR") == "Portal BR")
        #expect(s.modules[0].displayName("de") == "Portal", "else English")
        #expect(s.modules[1].title.isEmpty && s.modules[1].displayName("ru") == "School", "no tab: the manifest's name")
    }

    /// Every row lists the sessions its tick would end: an off row the workers the tunnel would take. Only the rows
    /// that are on run through the tunnel (a removal or the kill switch ends theirs alone).
    @Test func anOffRowsSessionsEndOnlyByItsTick() throws {
        let s = try Self.decode(Self.hubJSON)
        let off = s.modules[1]
        #expect(!off.on && off.sessions.map(\.name) == ["Alice", "Marek"] && off.sessions.allSatisfy { $0.route == nil })
        #expect(s.sessions.isEmpty, "the sessions through the tunnel: the on rows' only")
        #expect(TunnelModuleUpdate(on: true, killSwitch: nil, lan: true).endsSessions(of: off), "a tick on moves them")
        #expect(!TunnelModuleUpdate(on: false, killSwitch: true, lan: true).endsSessions(of: off),
                "an off row's kill switch moves nothing")
        #expect(!TunnelModuleUpdate(on: false, killSwitch: nil, lan: false).endsSessions(of: off), "nor its home network")
        #expect(off.endedByGeneralKillSwitch(true).isEmpty)
    }

    @Test func theRowIsSentWholeWithAnExplicitDefault() throws {
        let data = try HubJSON.encoder().encode(TunnelModuleUpdate(on: true, killSwitch: nil, lan: true))
        #expect(String(decoding: data, as: UTF8.self) == #"{"kill_switch":null,"lan":true,"on":true}"#)
        let off = try HubJSON.encoder().encode(TunnelModuleUpdate(on: false, killSwitch: false, lan: false))
        #expect(String(decoding: off, as: UTF8.self) == #"{"kill_switch":false,"lan":false,"on":false}"#)
    }

    @Test func whatAChangeOpensAndWhatItEnds() throws {
        let s = try Self.decode(Self.familyJSON)
        let row = s.modules[0]
        #expect(TunnelModuleUpdate(on: true, killSwitch: false, lan: true).opensHome(from: row))
        #expect(!TunnelModuleUpdate(on: false, killSwitch: false, lan: true).opensHome(from: row),
                "a switched-off module reaches nothing")
        #expect(!TunnelModuleUpdate(on: true, killSwitch: false, lan: true).endsSessions(of: row),
                "the home network keeps the exit address: no session ends")
        #expect(TunnelModuleUpdate(on: true, killSwitch: nil, lan: false).endsSessions(of: row))
        #expect(TunnelModuleUpdate(on: false, killSwitch: false, lan: false).endsSessions(of: row))
        var open = row
        open.lan = true
        #expect(!TunnelModuleUpdate(on: true, killSwitch: false, lan: true).opensHome(from: open), "already open")
    }

    @Test func aRefusedUploadCarriesItsProblems() {
        let err = HubTransport.error(data: Data(#"""
            {"error": "invalid_profile", "message": "refused", "problems": [
              {"code": "conf_bad_address", "line": 3, "message": "x", "warning": false},
              {"code": "conf_missing_section", "message": "y"}]}
            """#.utf8), response: HTTPURLResponse(url: URL(string: "https://hub.example.org")!, statusCode: 400,
                                                  httpVersion: nil, headerFields: ["Content-Type": "application/json"])!)
        let problems = TunnelProblem.of(err)
        #expect(problems?.map(\.code) == ["conf_bad_address", "conf_missing_section"])
        #expect(problems?.map(\.line) == [3, 0])
        #expect(TunnelProblem.of(HubError(code: .invalid)) == nil)
    }

    // MARK: Requests

    func client(answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome) throws
        -> (HubClient, RequestLog) {
        try PushTabsClientTests().client(answer: answer)
    }

    @Test(arguments: TunnelScope.allCases)
    func theRoutesGoUnderTheScopesPrefix(scope: TunnelScope) async throws {
        let (c, log) = try client { _, _ in .answer(.json(200, Self.hubJSON)) }
        let p = scope.path
        _ = try await c.tunnel(scope)
        PushTabsClientTests().expectSigned(try #require(log.last).0, "GET", p, write: false)
        _ = try await c.uploadTunnelProfile(scope, conf: "[Interface]\n")
        var (r, body) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "PUT", p + "/profile", write: true)
        #expect(String(decoding: body, as: UTF8.self) == #"{"conf":"[Interface]\n"}"#)
        _ = try await c.setTunnelKillSwitch(scope, on: true)
        (r, body) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "PUT", p + "/settings", write: true)
        #expect(String(decoding: body, as: UTF8.self) == #"{"kill_switch":true}"#, "no general lan, ever")
        _ = try await c.setTunnelModule(scope, moduleID: "browser", TunnelModuleUpdate(on: true, killSwitch: nil, lan: false))
        (r, body) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "PUT", p + "/modules/browser", write: true)
        #expect(String(decoding: body, as: UTF8.self) == #"{"kill_switch":null,"lan":false,"on":true}"#)
    }

    @Test func theCheckRemovalsAndBrokenTunnels() async throws {
        let (c, log) = try client { r, _ in
            if r.httpMethod == "DELETE" { return .answer(.noContent) }
            return .answer(.json(200, #"{"ok": true, "exit_ip": "203.0.113.7", "country": "PL", "colo": "WAW", "error": "", "at": "2026-12-22T11:15:02.000Z"}"#))
        }
        let check = try await c.checkTunnel(.family)
        #expect(check.ok && check.exitIP == "203.0.113.7" && check.at != nil)
        PushTabsClientTests().expectSigned(try #require(log.last).0, "POST", "/api/account/tunnel/check", write: true)
        try await c.removeTunnel(.family)
        PushTabsClientTests().expectSigned(try #require(log.last).0, "DELETE", "/api/account/tunnel", write: true)
        try await c.removeBrokenTunnel(account: "acc_7q2mxk")
        PushTabsClientTests().expectSigned(try #require(log.last).0, "DELETE", "/api/admin/tunnel/families/acc_7q2mxk",
                                           write: true)
    }

    // MARK: The fake hub

    @Test func aHubThatOffersNoTunnelAnswers404() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let err = await #expect(throws: HubError.self) { _ = try await hub.tunnel(.family) }
        #expect(err?.code == .notFound)
    }

    @Test func aMemberIsRefusedTheFamilysTunnel() async throws {
        let hub = FakeHub(scenario: .member, stepUpFresh: true)
        await hub.offerTunnel(.up)
        let err = await #expect(throws: HubError.self) { _ = try await hub.tunnel(.family) }
        #expect(err?.code == .forbidden)
    }

    @Test func anUploadAsksForTheStepUpRefusesABadProfileAndComesUp() async throws {
        let clock = TunnelClock()
        let hub = FakeHub(now: clock.now)
        await hub.offerTunnel(.empty)
        let first = await #expect(throws: HubError.self) {
            _ = try await hub.uploadTunnelProfile(.family, conf: FakeHub.goodTunnelConf)
        }
        #expect(first?.code == .stepUpRequired)
        await hub.grantStepUp()
        let refused = await #expect(throws: HubError.self) {
            _ = try await hub.uploadTunnelProfile(.family, conf: FakeHub.badTunnelConf)
        }
        #expect(TunnelProblem.of(try #require(refused))?.map(\.line) == [3, 6, 11])
        let s = try await hub.uploadTunnelProfile(.family, conf: FakeHub.goodTunnelConf)
        #expect(s.phase == .applying && !s.applied && s.profile?.endpointHost == "vpn.example.net")
        #expect(s.events.first?.kind == .profile)
        clock.advance(FakeHub.tunnelApplySeconds + 0.5)
        #expect(try await hub.tunnel(.family).phase == .up)
    }

    @Test func theKillSwitchFollowsItsPrecedenceAndEndsMovedSessions() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerTunnel(.up)
        var s = try await hub.tunnel(.family)
        #expect(s.modules[0].effectiveKillSwitch == TunnelSetting(value: true, source: .module))
        #expect(s.sessions.count == 2)
        s = try await hub.setTunnelKillSwitch(.family, on: true)
        #expect(s.sessions.count == 2, "the module's own default wins over the general switch: nothing moved")
        s = try await hub.setTunnelModule(.family, moduleID: "browser",
                                          TunnelModuleUpdate(on: true, killSwitch: false, lan: false))
        #expect(s.modules[0].effectiveKillSwitch == TunnelSetting(value: false, source: .override))
        #expect(s.modules[0].defaultKillSwitch == TunnelSetting(value: true, source: .module))
        #expect(s.sessions.isEmpty, "a kill-switch change ends the module's sessions")
        #expect(await hub.tunnelWrites().last == "module browser on=true kill_switch=false lan=false")
    }

    @Test func openingTheHomeNetworkAsksForTheStepUpAndEndsNoSession() async throws {
        let hub = FakeHub()
        await hub.offerTunnel(.up)
        let row = try #require(try await hub.tunnel(.family).modules.first)
        let err = await #expect(throws: HubError.self) {
            _ = try await hub.setTunnelModule(.family, moduleID: "browser",
                                              TunnelModuleUpdate(on: true, killSwitch: nil, lan: true))
        }
        #expect(err?.code == .stepUpRequired)
        await hub.grantStepUp()
        var s = try await hub.setTunnelModule(.family, moduleID: "browser",
                                              TunnelModuleUpdate(on: true, killSwitch: row.killSwitch, lan: true))
        #expect(s.modules[0].lan && s.sessions.count == 2)
        await hub.expireStepUp()
        s = try await hub.setTunnelModule(.family, moduleID: "browser",
                                          TunnelModuleUpdate(on: true, killSwitch: nil, lan: false))
        #expect(!s.modules[0].lan, "closing it never asks")
    }

    @Test func theCheckIsRateLimitedAndNeedsAnAppliedProfile() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerTunnel(.connecting)
        let early = await #expect(throws: HubError.self) { _ = try await hub.checkTunnel(.family) }
        #expect(early?.code == .other("not_applied"))
        await hub.offerTunnel(.up)
        for _ in 0..<6 { #expect(try await hub.checkTunnel(.family).ok) }
        let late = await #expect(throws: HubError.self) { _ = try await hub.checkTunnel(.family) }
        #expect(late?.code == .rateLimited)
    }

    @Test func removingAndTheHubsBrokenTunnels() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerTunnel(.up)
        try await hub.removeTunnel(.family)
        let s = try await hub.tunnel(.family)
        #expect(s.phase == .empty && s.sessions.isEmpty && s.events.isEmpty && s.modules.count == 1)
        await hub.offerTunnel(.hub)
        let h = try await hub.tunnel(.hub)
        #expect(h.modules.count == 6 && h.broken.count == 1 && h.routeCounts.error == 1 && h.routeCounts.pending == 1)
        #expect(h.modules.first { $0.id == "vault" }?.lan == true)
        try await hub.removeBrokenTunnel(account: "acc_7q2mxk")
        #expect(try await hub.tunnel(.hub).broken.isEmpty)
        let again = await #expect(throws: HubError.self) { try await hub.removeBrokenTunnel(account: "acc_7q2mxk") }
        #expect(again?.code == .notFound)
    }

    @Test(arguments: FakeTunnelSample.allCases)
    func everySampleHasItsPhase(sample: FakeTunnelSample) async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerTunnel(sample)
        let s = try await hub.tunnel(sample.scope)
        let expected: [FakeTunnelSample: TunnelPhase] = [
            .empty: .empty, .connecting: .applying, .up: .up, .downBlocked: .down, .downDirect: .down, .error: .error,
            .unavailable: .unavailable, .profileError: .profileError, .hub: .up, .hubDown: .down, .hubEmpty: .empty,
        ]
        #expect(s.phase == expected[sample])
        if sample == .downBlocked { #expect(s.holds) }
        if sample == .downDirect { #expect(!s.holds && s.modules[0].hasOwnSettings) }
        if sample == .hubDown { #expect(s.routeCounts.blocked == 2 && s.routeCounts.direct == 1) }
    }
}

/// A clock a test moves by hand.
final class TunnelClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_766_402_400)

    var now: @Sendable () -> Date { { [self] in lock.withLock { t } } }

    func advance(_ s: TimeInterval) { lock.withLock { t = t.addingTimeInterval(s) } }
}
