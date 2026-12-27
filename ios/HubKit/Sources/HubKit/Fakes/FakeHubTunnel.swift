import Foundation

// The fake hub's tunnels (DESIGN.md §8.12) with the hub's rules where the app can see them: the owner or the
// superadmin, step-up for an upload, a removal and opening the home network, `400 invalid_profile` with problems, the
// kill switch's precedence (the row's own, the module's default, the general switch), a change that moves a session's
// traffic ends it, the check's rate limit. A scope never offered answers 404, as a hub without tunnels. The samples are
// the mock-ups' data (mockups/FORKS.md "Mock data"), with times relative to the fake hub's clock.

/// A tunnel the fake hub keeps.
struct FakeTunnel: Sendable {
    var state: TunnelState
    /// The modules' own kill-switch defaults (the manifest's `tunnel.kill_switch`), by module id.
    var declared: [String: Bool] = [:]
    /// When the profile was uploaded: an `applying` tunnel comes up `FakeHub.tunnelApplySeconds` later.
    var appliesAt: Date?
    /// The times of the exit checks (6 a minute).
    var checks: [Date] = []
}

/// The states of the mock-ups a debug launch or a test asks for.
public enum FakeTunnelSample: String, Sendable, Hashable, CaseIterable {
    /// T01: no profile (the family's).
    case empty
    /// T03: a profile, `applying`; it comes up a moment later.
    case connecting
    /// T04: working, checked, two sessions through the tunnel.
    case up
    /// T05: down, the services wait.
    case downBlocked = "down-blocked"
    /// T06: down, the browser's own «Напрямую при обрыве»: it goes direct.
    case downDirect = "down-direct"
    /// T07: `endpoint_unresolved`.
    case error
    /// T08: the server runs no tunnels.
    case unavailable
    /// The stored profile is refused by the server (`profile_error: refused`).
    case profileError = "profile-error"
    /// T13: the hub's tunnel, working, six modules, one broken family tunnel.
    case hub
    /// T14: the hub's tunnel down.
    case hubDown = "hub-down"
    /// The hub's tunnel with no profile.
    case hubEmpty = "hub-empty"

    /// Whose tunnel the sample is.
    public var scope: TunnelScope {
        switch self {
        case .hub, .hubDown, .hubEmpty: .hub
        default: .family
        }
    }
}

extension FakeHub {
    /// How long an uploaded profile stays `applying`.
    public static let tunnelApplySeconds: TimeInterval = 2

    /// A profile the fake hub takes (the family's router of the mock-ups).
    public static let goodTunnelConf = """
        [Interface]
        PrivateKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGVyPQ==
        Address = 10.66.0.2/32
        DNS = 192.0.2.53

        [Peer]
        PublicKey = eFRJQkE1cmJwbGFjZWhvbGRlcnBsYWNlaG9sZGVyMTI=
        PresharedKey = cHNrcGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG8=
        Endpoint = vpn.example.net:51820
        AllowedIPs = 0.0.0.0/0
        """

    /// A profile the fake hub refuses with three problems (lines 3, 6 and 11), as T02 shows.
    public static let badTunnelConf = """
        [Interface]
        PrivateKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGVyPQ==
        Address = 203.0.113.9/32

        [Peer]
        PostUp = iptables -A FORWARD -j ACCEPT
        PublicKey = eFRJQkE1cmJwbGFjZWhvbGRlcnBsYWNlaG9sZGVyMTI=
        Endpoint = vpn.example.net:51820


        AllowedIPs = 10.0.0.0/8
        """

    /// Seeds a tunnel in one of the mock-ups' states; its scope answers from now on.
    public func offerTunnel(_ sample: FakeTunnelSample) {
        db.tunnels[sample.scope] = Self.tunnelSample(sample, now: now())
    }

    /// The tunnel writes the fake hub took, oldest first (`profile`, `remove`, `settings kill_switch=…`,
    /// `module <id> on=… kill_switch=… lan=…`, `check`, `broken <account>`).
    public func tunnelWrites() -> [String] { db.tunnelWrites }

    /// The tunnel of a scope as the fake hub keeps it (tests).
    public func tunnelState(_ scope: TunnelScope) -> TunnelState? { db.tunnels[scope]?.state }

    // MARK: HubAPI

    public func tunnel(_ scope: TunnelScope) async throws -> TunnelState {
        try await gate()
        try tunnelViewer(scope)
        return try current(scope)
    }

    public func uploadTunnelProfile(_ scope: TunnelScope, conf: String) async throws -> TunnelState {
        try await gate()
        try tunnelViewer(scope, stepUp: true)
        var t = try kept(scope)
        guard t.state.available else { throw fail(503, "unavailable", "this server cannot run tunnels") }
        let (profile, problems) = Self.parseConf(conf, now: now())
        guard let profile else {
            var details: [String: JSONValue] = [:]
            details["problems"] = .array(problems.map { p in
                .object(["code": .string(p.code), "line": .number(Double(p.line)), "message": .string(p.message),
                         "warning": .bool(false)])
            })
            throw HubError(code: .other("invalid_profile"), status: 400, message: "the profile is refused",
                           details: details)
        }
        t.state.profile = profile
        t.state.profileError = nil
        t.state.status = TunnelStatus(state: .applying)
        t.state.applied = false
        t.state.check = nil
        t.state.incident = nil
        t.appliesAt = now().addingTimeInterval(Self.tunnelApplySeconds)
        t.state.events.insert(TunnelEvent(kind: .profile, at: now()), at: 0)
        // A new profile moves the traffic of every session through the tunnel: they end.
        for i in t.state.modules.indices where t.state.modules[i].on { t.state.modules[i].sessions = [] }
        recount(&t)
        db.tunnels[scope] = t
        db.tunnelWrites.append("profile")
        audit("tunnel.profile")
        return t.state
    }

    public func removeTunnel(_ scope: TunnelScope) async throws {
        try await gate()
        try tunnelViewer(scope, stepUp: true)
        var t = try kept(scope)
        let available = t.state.available
        t = FakeTunnel(state: TunnelState(scope: scope, available: available, modules: t.state.modules.map {
            TunnelModule(id: $0.id, name: $0.name, title: $0.title, eligible: $0.eligible,
                         effectiveKillSwitch: TunnelSetting(value: false, source: .tunnel))
        }, broken: t.state.broken), declared: t.declared)
        Self.reapply(&t)
        recount(&t)
        db.tunnels[scope] = t
        db.tunnelWrites.append("remove")
        audit("tunnel.remove")
    }

    public func setTunnelKillSwitch(_ scope: TunnelScope, on: Bool) async throws -> TunnelState {
        try await gate()
        try tunnelViewer(scope)
        var t = try kept(scope)
        let before = t.state.modules
        t.state.killSwitch = on
        Self.reapply(&t)
        // A module that is on and whose effective kill switch moved ends its sessions.
        for i in t.state.modules.indices where t.state.modules[i].on
            && t.state.modules[i].effectiveKillSwitch != before[i].effectiveKillSwitch {
            t.state.modules[i].sessions = []
        }
        recount(&t)
        db.tunnels[scope] = t
        db.tunnelWrites.append("settings kill_switch=\(on)")
        return t.state
    }

    public func setTunnelModule(_ scope: TunnelScope, moduleID: String, _ update: TunnelModuleUpdate) async throws
        -> TunnelState {
        try await gate()
        try tunnelViewer(scope)
        var t = try kept(scope)
        guard let i = t.state.modules.firstIndex(where: { $0.id == moduleID }) else {
            throw fail(404, "not_found", "the tunnel may not route this module")
        }
        let row = t.state.modules[i]
        if update.on, !row.on, !row.eligible { throw fail(400, "invalid", "this row can only be turned off") }
        if update.opensHome(from: row) { try tunnelViewer(scope, stepUp: true) }
        let ends = update.endsSessions(of: row)
        t.state.modules[i].on = update.on
        t.state.modules[i].killSwitch = update.killSwitch
        t.state.modules[i].lan = update.lan
        if ends { t.state.modules[i].sessions = [] }
        if scope == .hub {
            t.state.modules[i].route = update.on ? (row.on ? row.route : TunnelRoute(state: .pending)) : nil
        }
        Self.reapply(&t)
        recount(&t)
        db.tunnels[scope] = t
        let kill = update.killSwitch.map { "\($0)" } ?? "null"
        db.tunnelWrites.append("module \(moduleID) on=\(update.on) kill_switch=\(kill) lan=\(update.lan)")
        return t.state
    }

    public func checkTunnel(_ scope: TunnelScope) async throws -> TunnelCheck {
        try await gate()
        try tunnelViewer(scope)
        var t = try kept(scope)
        settle(&t)
        guard t.state.available else { throw fail(503, "unavailable", "this server cannot run tunnels") }
        guard t.state.profile != nil else { throw fail(409, "no_profile", "no profile") }
        guard t.state.applied else { throw fail(409, "not_applied", "not applied yet") }
        let t0 = now()
        t.checks = t.checks.filter { t0.timeIntervalSince($0) < 60 }
        guard t.checks.count < 6 else {
            db.tunnels[scope] = t
            throw fail(429, "rate_limited", "6 checks a minute")
        }
        t.checks.append(t0)
        let check: TunnelCheck = t.state.status?.state == .up
            ? TunnelCheck(ok: true, exitIP: scope == .hub ? "198.51.100.24" : "203.0.113.7", country: "PL",
                          colo: "WAW", at: t0)
            : TunnelCheck(ok: false, error: scope == .hub ? "no answer through the tunnel"
                : "the check through the tunnel failed", at: t0)
        t.state.check = check
        db.tunnels[scope] = t
        db.tunnelWrites.append("check")
        return check
    }

    public func removeBrokenTunnel(account: String) async throws {
        try await gate()
        try tunnelViewer(.hub, stepUp: true)
        var t = try kept(.hub)
        guard t.state.broken.contains(where: { $0.account == account }) else {
            throw fail(404, "not_found", "no broken tunnel of this account")
        }
        t.state.broken.removeAll { $0.account == account }
        db.tunnels[.hub] = t
        db.tunnelWrites.append("broken \(account)")
        audit("tunnel.broken.remove", target: account)
    }

    // MARK: Rules

    @discardableResult
    private func tunnelViewer(_ scope: TunnelScope, stepUp: Bool = false) throws -> MPerson {
        switch scope {
        case .family: try viewer(owner: true, stepUp: stepUp)
        case .hub: try viewer(superadmin: true, stepUp: stepUp)
        }
    }

    private func kept(_ scope: TunnelScope) throws -> FakeTunnel {
        guard let t = db.tunnels[scope] else { throw fail(404, "not_found", "this hub has no tunnels") }
        return t
    }

    /// The state as a read answers it: an applying tunnel comes up once its time has come.
    private func current(_ scope: TunnelScope) throws -> TunnelState {
        var t = try kept(scope)
        settle(&t)
        db.tunnels[scope] = t
        return t.state
    }

    private func settle(_ t: inout FakeTunnel) {
        guard let at = t.appliesAt, now() >= at else { return }
        t.appliesAt = nil
        t.state.applied = true
        t.state.status = TunnelStatus(state: .up, latestHandshake: now())
        t.state.statusAt = now()
        if t.state.scope == .hub {
            for i in t.state.modules.indices where t.state.modules[i].on {
                t.state.modules[i].route = TunnelRoute(state: .tunnel, since: now())
            }
        }
        recount(&t)
    }

    /// Each row's kill switch from the precedence: its own, the module's default, the general switch.
    static func reapply(_ t: inout FakeTunnel) {
        for i in t.state.modules.indices {
            let id = t.state.modules[i].id
            let fallback = t.declared[id].map { TunnelSetting(value: $0, source: .module) }
                ?? TunnelSetting(value: t.state.killSwitch, source: .tunnel)
            t.state.modules[i].defaultKillSwitch = fallback
            t.state.modules[i].effectiveKillSwitch = t.state.modules[i].killSwitch
                .map { TunnelSetting(value: $0, source: .override) } ?? fallback
        }
    }

    private func recount(_ t: inout FakeTunnel) {
        let routes: [TunnelRoute?] = t.state.scope == .hub
            ? t.state.modules.filter(\.on).map(\.route)
            : t.state.sessions.map(\.route)
        var c = TunnelRouteCounts()
        for r in routes {
            switch r?.state ?? .pending {
            case .pending: c.pending += 1
            case .tunnel: c.tunnel += 1
            case .blocked: c.blocked += 1
            case .direct: c.direct += 1
            case .error: c.error += 1
            }
        }
        t.state.routeCounts = c
    }

    // MARK: The profile's parser (the few rules the app's screens show)

    /// The profile of a .conf, or the problems that refuse it.
    static func parseConf(_ conf: String, now: Date) -> (TunnelProfile?, [TunnelProblem]) {
        var problems: [TunnelProblem] = []
        var warnings: [TunnelProblem] = []
        var section = ""
        var sections: Set<String> = []
        var address = "", host = "", port = 0, psk = false, full = false
        for (n, raw) in conf.components(separatedBy: .newlines).enumerated() {
            let line = raw.trimmingCharacters(in: .whitespaces)
            if line.isEmpty || line.hasPrefix("#") { continue }
            if line.hasPrefix("[") {
                section = line
                sections.insert(line)
                continue
            }
            let pair = line.split(separator: "=", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespaces) }
            guard pair.count == 2 else {
                problems.append(TunnelProblem(code: "conf_parse", line: n + 1, message: "not a WireGuard profile line"))
                continue
            }
            switch (section, pair[0]) {
            case ("[Interface]", "Address"):
                address = pair[1]
                if !(address.hasPrefix("10.") || address.hasPrefix("192.168.") || address.hasPrefix("100.64.")) {
                    problems.append(TunnelProblem(code: "conf_bad_address", line: n + 1,
                                                  message: "the address must be a private one"))
                }
            case ("[Interface]", "DNS"):
                warnings.append(TunnelProblem(code: "conf_dns_ignored", line: n + 1, message: "DNS is not used",
                                              warning: true))
            case ("[Interface]", "PrivateKey"), ("[Peer]", "PublicKey"):
                break
            case ("[Peer]", "PresharedKey"):
                psk = true
            case ("[Peer]", "Endpoint"):
                let parts = pair[1].split(separator: ":")
                host = parts.first.map(String.init) ?? ""
                port = parts.count > 1 ? Int(parts[1]) ?? 0 : 0
            case ("[Peer]", "AllowedIPs"):
                full = pair[1].contains("0.0.0.0/0")
                if !full {
                    problems.append(TunnelProblem(code: "conf_not_full_tunnel", line: n + 1,
                                                  message: "AllowedIPs must route all traffic"))
                }
            default:
                problems.append(TunnelProblem(code: "conf_unknown_key", line: n + 1,
                                              message: "\(pair[0]) is not supported"))
            }
        }
        if !sections.contains("[Interface]") || !sections.contains("[Peer]") {
            problems.append(TunnelProblem(code: "conf_missing_section", message: "no [Interface] or [Peer]"))
        }
        problems.sort { $0.line < $1.line }
        guard problems.isEmpty, !address.isEmpty, !host.isEmpty, full else {
            return (nil, problems.isEmpty ? [TunnelProblem(code: "conf_missing_key", message: "a key is missing")]
                : problems)
        }
        return (TunnelProfile(address: address, endpointHost: host, endpointPort: port, peerFingerprint: "xTIBA5rb",
                              presharedKey: psk, warnings: warnings, uploadedAt: now), [])
    }

    // MARK: The mock-ups' samples

    static func tunnelSample(_ sample: FakeTunnelSample, now t: Date) -> FakeTunnel {
        sample.scope == .hub ? hubSample(sample, now: t) : familySample(sample, now: t)
    }

    private static func familySample(_ sample: FakeTunnelSample, now t: Date) -> FakeTunnel {
        func ago(_ s: TimeInterval) -> Date { t.addingTimeInterval(-s) }
        let profile = TunnelProfile(address: "10.66.0.2/32", endpointHost: "vpn.example.net", endpointPort: 51820,
                                    peerFingerprint: "xTIBA5rb", presharedKey: true, warnings: [
                                        TunnelProblem(code: "conf_ipv6_dropped", line: 3, warning: true),
                                        TunnelProblem(code: "conf_dns_ignored", line: 4, warning: true),
                                    ], uploadedAt: ago(15 * 3600 + 1200))
        let through = { (s: TimeInterval) in TunnelRoute(state: .tunnel, since: ago(s)) }
        var browser = TunnelModule(id: "browser", name: "Browser", title: ["en": "Browser", "ru": "Браузер"],
                                   eligible: true, on: true, sessions: [
            TunnelSession(person: "per_alice", name: "Alice", color: 1, route: through(600)),
            TunnelSession(person: "per_bob", name: "Bob", color: 4, route: through(360)),
        ])
        var state = TunnelState(scope: .family, profile: profile, killSwitch: false, modules: [],
                                check: TunnelCheck(ok: true, exitIP: "203.0.113.7", country: "PL", colo: "WAW",
                                                   at: ago(300)),
                                status: TunnelStatus(state: .up, latestHandshake: ago(20)), statusAt: ago(5),
                                events: [
                                    TunnelEvent(kind: .restored, at: ago(2 * 3600 + 39 * 60)),
                                    TunnelEvent(kind: .downBlocked, at: ago(3 * 3600 + 2 * 60)),
                                    TunnelEvent(kind: .profile, at: ago(15 * 3600 + 1200)),
                                    TunnelEvent(kind: .restored, at: ago(42 * 3600 + 18 * 60)),
                                    TunnelEvent(kind: .downBlocked, at: ago(42 * 3600 + 40 * 60)),
                                ])
        var appliesAt: Date?
        switch sample {
        case .empty:
            state.profile = nil
            state.check = nil
            state.status = nil
            state.events = []
            browser.sessions = []
        case .connecting:
            state.status = TunnelStatus(state: .applying)
            state.applied = false
            state.check = nil
            state.profile?.uploadedAt = ago(60)
            state.events = [TunnelEvent(kind: .profile, at: ago(60))]
            browser.sessions = []
            appliesAt = t.addingTimeInterval(tunnelApplySeconds)
        case .downBlocked, .downDirect:
            let direct = sample == .downDirect
            state.status = TunnelStatus(state: .down, latestHandshake: ago(660), downSince: ago(480))
            state.incident = TunnelIncident(since: ago(480), blocked: !direct)
            if direct { browser.killSwitch = false }
            browser.sessions = [TunnelSession(person: "per_alice", name: "Alice", color: 1,
                                              route: TunnelRoute(state: direct ? .direct : .blocked, since: ago(480)))]
            state.events.insert(TunnelEvent(kind: direct ? .downDirect : .downBlocked, at: ago(480)), at: 0)
        case .error:
            state.status = TunnelStatus(state: .error, error: "the server could not set up this tunnel",
                                        errorCode: "endpoint_unresolved")
            state.check = nil
            browser.sessions = []
        case .unavailable:
            state = TunnelState(scope: .family, available: false, reason: "")
            browser.sessions = []
        case .profileError:
            state.profileError = .refused
            state.status = nil
            state.check = nil
            browser.sessions = []
        default:
            break
        }
        if state.available { state.modules = [browser] }
        var tunnel = FakeTunnel(state: state, declared: ["browser": true], appliesAt: appliesAt)
        reapply(&tunnel)
        tunnel.state.routeCounts = TunnelRouteCounts(tunnel: tunnel.state.sessions.filter { $0.route?.state == .tunnel }.count,
                                                     blocked: tunnel.state.sessions.filter { $0.route?.state == .blocked }.count,
                                                     direct: tunnel.state.sessions.filter { $0.route?.state == .direct }.count)
        return tunnel
    }

    private static func hubSample(_ sample: FakeTunnelSample, now t: Date) -> FakeTunnel {
        func ago(_ s: TimeInterval) -> Date { t.addingTimeInterval(-s) }
        let down = sample == .hubDown
        var modules = [
            TunnelModule(id: "school", name: "School", title: ["en": "School diary", "ru": "Школьный дневник"], on: true,
                         route: TunnelRoute(state: down ? .blocked : .tunnel, since: ago(3 * 3600 + 18 * 60))),
            TunnelModule(id: "photos", name: "Photos", title: ["en": "Photo album", "ru": "Фотоальбом"], on: true,
                         killSwitch: false,
                         route: down ? TunnelRoute(state: .direct, since: ago(480))
                             : TunnelRoute(state: .error, error: "route_refused: 10.77.0.0/24 overlaps fh-net-photos "
                                 + "(10.77.0.0/24); give the tunnel another address", errorCode: "route_refused")),
            TunnelModule(id: "browser", name: "Browser", title: ["en": "Browser", "ru": "Браузер"], on: true,
                         route: TunnelRoute(state: down ? .blocked : .pending)),
            TunnelModule(id: "notes", name: "Notes", title: ["en": "Notes", "ru": "Заметки"]),
            // An off row lists the direct workers a tick on would move.
            TunnelModule(id: "reminders", name: "Reminders", title: ["en": "Reminders", "ru": "Напоминания"],
                         sessions: down ? [] : [TunnelSession(person: "per_marek", name: "Marek", color: 0),
                                                TunnelSession(person: "per_alice", name: "Alice", color: 1)]),
            TunnelModule(id: "vault", name: "Vault", title: ["en": "Vault", "ru": "Сейф"], lan: true),
        ]
        var state = TunnelState(scope: .hub, profile: TunnelProfile(
            address: "10.77.0.2/32", endpointHost: "pl-exit.example.net", endpointPort: 51820,
            peerFingerprint: "Qm7cZ2vd", presharedKey: false, uploadedAt: ago(5 * 86400 + 3 * 3600 + 25 * 60)),
            killSwitch: true, modules: [],
            check: TunnelCheck(ok: true, exitIP: "198.51.100.24", country: "PL", colo: "WAW", at: ago(22 * 60)),
            status: TunnelStatus(state: .up, latestHandshake: ago(35)), statusAt: ago(5),
            events: [
                TunnelEvent(kind: .restored, at: ago(5 * 3600)),
                TunnelEvent(kind: .downBlocked, at: ago(5 * 3600 + 22 * 60)),
                TunnelEvent(kind: .profile, at: ago(5 * 86400 + 3 * 3600 + 25 * 60)),
            ],
            broken: [TunnelBroken(account: "acc_7q2mxk", error: .unreadable)])
        if down {
            state.status = TunnelStatus(state: .down, latestHandshake: ago(660), downSince: ago(480),
                                        error: "no handshake for 3m (last 2026-12-22 11:09:12 UTC)")
            state.incident = TunnelIncident(since: ago(480), blocked: true)
            state.events = [TunnelEvent(kind: .downBlocked, at: ago(480)), state.events[2]]
        }
        if sample == .hubEmpty {
            state.profile = nil
            state.status = nil
            state.check = nil
            state.events = []
            state.broken = []
            for i in modules.indices {
                modules[i].on = false
                modules[i].route = nil
            }
        }
        state.modules = modules
        var tunnel = FakeTunnel(state: state, declared: ["browser": true])
        reapply(&tunnel)
        var c = TunnelRouteCounts()
        for m in tunnel.state.modules where m.on {
            switch m.route?.state ?? .pending {
            case .pending: c.pending += 1
            case .tunnel: c.tunnel += 1
            case .blocked: c.blocked += 1
            case .direct: c.direct += 1
            case .error: c.error += 1
            }
        }
        tunnel.state.routeCounts = c
        return tunnel
    }
}
