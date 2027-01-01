import Foundation
import HubKit

// What the tunnel card says, worked out from the hub's state with no view involved (FORKS Part T, D2's colours, iD10's
// dates), so the unit tests read every word the screens draw. Times are the hub's: Europe/Warsaw, 24-hour.

enum TunnelFormat {
    static let zone = TimeZone(identifier: "Europe/Warsaw")!

    /// «12:10»: a clock time in Europe/Warsaw, whatever the iPhone's settings.
    static func clock(_ date: Date) -> String { clockFormat.string(from: date) }

    private static let clockFormat: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = zone
        f.dateFormat = "HH:mm"
        return f
    }()

    /// iD10: «сегодня, 09:41», «вчера, 21:00», «19 декабря, 08:55» (the day in the app's language, the clock in Warsaw).
    static func eventTime(_ date: Date, now: Date = .now, locale: Locale = .current) -> String {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = zone
        let time = clock(date)
        if cal.isDate(date, inSameDayAs: now) { return String(localized: L.Tunnel.today(time)) }
        if let yesterday = cal.date(byAdding: .day, value: -1, to: now), cal.isDate(date, inSameDayAs: yesterday) {
            return String(localized: L.Tunnel.yesterday(time))
        }
        let f = DateFormatter()
        f.locale = locale
        f.timeZone = zone
        f.setLocalizedDateFormatFromTemplate(cal.isDate(date, equalTo: now, toGranularity: .year) ? "dMMMM" : "dMMMMy")
        return "\(f.string(from: date)), \(time)"
    }

    /// «20 с назад», «2 мин назад», «2 ч назад», «3 дня назад»: no dots, days in full words.
    static func ago(_ date: Date, now: Date = .now) -> String {
        let s = max(0, Int(now.timeIntervalSince(date)))
        if s < 60 { return String(localized: L.Tunnel.agoSeconds(s)) }
        if s < 3600 { return String(localized: L.Tunnel.agoMinutes(s / 60)) }
        if s < 86400 { return String(localized: L.Tunnel.agoHours(s / 3600)) }
        return String(localized: L.Tunnel.agoDays(s / 86400))
    }

    /// «Alice и Bob», «Alice, Bob и Carol» in the app's language.
    static func names(_ names: [String]) -> String {
        ListFormatter.localizedString(byJoining: names)
    }
}

/// How the status row looks (TB1): the tile's glyph and colour, the title, the subtitle's parts (a meta line: it wraps
/// before a «·», never ellipsizes), the hub's deployer words, and what sits at its end.
struct TunnelLook: Equatable {
    var title: String
    var parts: [String]
    var tone: TabTone
    /// The router, or «!» for an error that needs action.
    var symbol: String
    /// The superadmin's card: the deployer's own words, in mono on their own line.
    var deployerWords: String?
    /// A spinner at the end (connecting).
    var busy = false
    /// «Проверить» at the end (working and down).
    var checks = false
    /// «Заменить профиль» under the status (error states).
    var replaces = false

    static let router = "wifi.router.fill"
    static let error = "exclamationmark"

    init(title: String, parts: [String], tone: TabTone, symbol: String = Self.router, deployerWords: String? = nil,
         busy: Bool = false, checks: Bool = false, replaces: Bool = false) {
        self.title = title
        self.parts = parts
        self.tone = tone
        self.symbol = symbol
        self.deployerWords = deployerWords
        self.busy = busy
        self.checks = checks
        self.replaces = replaces
    }

    init(_ s: TunnelState) {
        let hub = s.scope == .hub
        let words = { (w: String) -> String? in hub && !w.isEmpty ? w : nil }
        switch s.phase {
        case .up:
            self.init(title: String(localized: L.Tunnel.up), parts: Self.exitParts(s.check), tone: .success,
                      checks: true)
        case .down:
            let since = s.status?.downSince ?? s.incident?.since
            var parts = [since.map { String(localized: L.Tunnel.downSince(TunnelFormat.clock($0))) }
                ?? String(localized: L.Tunnel.downNoTime)]
            if hub {
                parts += Self.hubDownParts(s.routeCounts)
            } else {
                parts.append(String(localized: s.holds ? L.Tunnel.downWait : L.Tunnel.downDirect))
            }
            self.init(title: String(localized: L.Tunnel.down), parts: parts, tone: .warning,
                      deployerWords: words(s.status?.error ?? ""), checks: true)
        case .error:
            let p = s.profile
            self.init(title: String(localized: L.Tunnel.errorTitle),
                      parts: [Self.errorText(s.status?.errorCode ?? "", host: p?.endpointHost ?? "",
                                             address: p?.shortAddress ?? "")],
                      tone: .danger, symbol: Self.error, deployerWords: words(s.status?.error ?? ""), replaces: true)
        case .profileError:
            self.init(title: Self.profileErrorText(s.profileError ?? .other("")),
                      parts: [String(localized: L.Tunnel.profileErrorText)], tone: .danger, symbol: Self.error,
                      replaces: true)
        default:
            self.init(title: String(localized: L.Tunnel.connecting), parts: [String(localized: L.Tunnel.connectingText)],
                      tone: .neutral, busy: true)
        }
    }

    /// «Выход через Польшу · 203.0.113.7», or «Роутер отвечает» before a check (or after a failed one: the footnote
    /// says it failed).
    static func exitParts(_ check: TunnelCheck?) -> [String] {
        guard let check, check.ok, !check.exitIP.isEmpty else { return [String(localized: L.Tunnel.upBeforeCheck)] }
        let country = check.country.uppercased()
        if country == "PL" { return [String(localized: L.Tunnel.exitPoland), check.exitIP] }
        guard !country.isEmpty, let name = Locale.current.localizedString(forRegionCode: country) else {
            return [check.exitIP]
        }
        return [String(localized: L.Tunnel.exitCountry(name)), check.exitIP]
    }

    /// The hub's down line after the time: «2 модуля ждут, 1 идёт напрямую», or one of them alone.
    static func hubDownParts(_ c: TunnelRouteCounts) -> [String] {
        switch (c.blocked, c.direct) {
        case (0, 0): return []
        case (let b, 0): return [String(localized: L.Tunnel.hubDownWait(b))]
        case (0, let d): return [String(localized: L.Tunnel.hubDownDirect(d))]
        case (let b, let d):
            return [String(localized: L.Tunnel.hubDownWait(b)) + ", " + String(localized: L.Tunnel.hubDownDirectAfter(d))]
        }
    }

    /// The family's fixed words of the server's error codes.
    static func errorText(_ code: String, host: String, address: String) -> String {
        switch code {
        case "address_refused": String(localized: L.Tunnel.errorAddress(address))
        case "endpoint_refused": String(localized: L.Tunnel.errorEndpointRefused)
        case "endpoint_unresolved": String(localized: L.Tunnel.errorEndpointUnresolved(host))
        default: String(localized: L.Tunnel.errorTunnel)
        }
    }

    static func profileErrorText(_ e: TunnelProfileError) -> String {
        switch e {
        case .unreadable: String(localized: L.Tunnel.profileUnreadable)
        case .invalid: String(localized: L.Tunnel.profileInvalid)
        case .refused: String(localized: L.Tunnel.profileRefused)
        case .tooMany, .other: String(localized: L.Tunnel.profileTooMany)
        }
    }
}

/// The footnote under the status card: when the router answered and the check (working), what to check (down), and
/// the hub's warnings (with a ⚠, in the warning colour). Other states have no footnote at all.
struct TunnelFootnote: Equatable {
    /// The plain lines; each is a meta line of «·» parts.
    var lines: [[String]]
    /// The hub's warning parts («1 модуль не подключился · 1 туннель семьи с ошибкой»); empty: none.
    var warning: [String]

    var isEmpty: Bool { lines.isEmpty && warning.isEmpty }

    init(lines: [[String]], warning: [String]) {
        self.lines = lines
        self.warning = warning
    }

    init(_ s: TunnelState, now: Date = .now) {
        var lines: [[String]] = []
        var warning: [String] = []
        switch s.phase {
        case .up:
            var parts: [String] = []
            if let shake = s.status?.latestHandshake {
                parts.append(String(localized: L.Tunnel.answered(TunnelFormat.ago(shake, now: now))))
            }
            if let check = s.check {
                if check.ok, let at = check.at {
                    parts.append(String(localized: L.Tunnel.checkedAt(TunnelFormat.clock(at))))
                } else if !check.ok {
                    if !parts.isEmpty { lines.append(parts) }
                    parts = [String(localized: L.Tunnel.checkFailed)]
                }
            }
            if !parts.isEmpty { lines.append(parts) }
            if s.scope == .hub {
                if s.routeCounts.error > 0 { warning.append(String(localized: L.Tunnel.hubNotConnected(s.routeCounts.error))) }
            }
        case .down:
            lines.append([String(localized: s.scope == .hub ? L.Tunnel.downFootnoteHub : L.Tunnel.downFootnote)])
        default:
            break
        }
        if s.scope == .hub, !s.broken.isEmpty, [.up, .down].contains(s.phase) {
            warning.append(String(localized: L.Tunnel.hubBrokenFamilies(s.broken.count)))
        }
        self.init(lines: lines, warning: warning)
    }
}

/// The value at the end of «Интернет семьи» (FORKS «entry values»): the words and their dot's tone (nil: no dot).
struct TunnelEntry: Equatable {
    var text: String
    var tone: TabTone?

    init(text: String, tone: TabTone?) {
        self.text = text
        self.tone = tone
    }

    init(_ phase: TunnelPhase) {
        switch phase {
        case .unavailable: self.init(text: String(localized: L.Tunnel.entryUnavailable), tone: nil)
        case .empty: self.init(text: String(localized: L.Tunnel.entryNone), tone: nil)
        case .applying: self.init(text: String(localized: L.Tunnel.connecting), tone: .neutral)
        case .up: self.init(text: String(localized: L.Tunnel.entryUp), tone: .success)
        case .down: self.init(text: String(localized: L.Tunnel.entryDown), tone: .warning)
        case .error, .profileError: self.init(text: String(localized: L.Tunnel.entryError), tone: .danger)
        }
    }
}

/// A module row's words: the summary as a meta line («Блокировать при обрыве · так задал модуль · домашняя сеть»), the
/// «свой режим» badge, and the hub's route badge with the deployer's words.
enum TunnelRowWords {
    /// The summary's parts; empty for a switched-off module without settings of its own (only its name shows).
    static func summary(_ row: TunnelModule) -> [String] {
        guard row.on || row.hasOwnSettings else { return [] }
        var parts = [String(localized: row.effectiveKillSwitch.value ? L.Tunnel.summaryBlock : L.Tunnel.summaryDirect)]
        if row.effectiveKillSwitch.source == .module { parts.append(String(localized: L.Tunnel.summaryByModule)) }
        if row.lan { parts.append(String(localized: L.Tunnel.summaryLAN)) }
        return parts
    }

    /// «свой режим» after the summary on a row with settings of its own.
    static func badge(_ row: TunnelModule) -> TabScreen.Badge? {
        row.hasOwnSettings ? TabScreen.Badge(text: String(localized: L.Tunnel.ownBadge), tone: .accent) : nil
    }

    /// A route's tinted badge (P2): green through the tunnel, grey waiting or held, orange direct, red an error. A
    /// route the deployer has not reported is waiting.
    static func route(_ route: TunnelRoute?) -> TabScreen.Badge {
        switch route?.state ?? .pending {
        case .tunnel:
            let since = route?.since.map(TunnelFormat.clock)
            return since.map { TabScreen.Badge(text: String(localized: L.Tunnel.routeTunnel($0)), tone: .success) }
                ?? TabScreen.Badge(text: String(localized: L.Tunnel.routePending), tone: .success)
        case .direct: return TabScreen.Badge(text: String(localized: L.Tunnel.routeDirect), tone: .warning)
        case .error: return TabScreen.Badge(text: String(localized: L.Tunnel.routeError), tone: .danger)
        case .pending, .blocked: return TabScreen.Badge(text: String(localized: L.Tunnel.routePending), tone: .neutral)
        }
    }
}

/// The words of a refused upload and of a profile's notes, by code.
enum TunnelProblemWords {
    static func reason(_ code: String) -> String {
        switch code {
        case "conf_parse": String(localized: L.Tunnel.code_conf_parse)
        case "conf_unknown_key": String(localized: L.Tunnel.code_conf_unknown_key)
        case "conf_duplicate_key": String(localized: L.Tunnel.code_conf_duplicate_key)
        case "conf_missing_section": String(localized: L.Tunnel.code_conf_missing_section)
        case "conf_missing_key": String(localized: L.Tunnel.code_conf_missing_key)
        case "conf_multiple_interfaces": String(localized: L.Tunnel.code_conf_multiple_interfaces)
        case "conf_multiple_peers": String(localized: L.Tunnel.code_conf_multiple_peers)
        case "conf_not_full_tunnel": String(localized: L.Tunnel.code_conf_not_full_tunnel)
        case "conf_bad_endpoint": String(localized: L.Tunnel.code_conf_bad_endpoint)
        case "conf_bad_address": String(localized: L.Tunnel.code_conf_bad_address)
        case "conf_address_taken": String(localized: L.Tunnel.code_conf_address_taken)
        case "conf_bad_key": String(localized: L.Tunnel.code_conf_bad_key)
        case "conf_bad_value": String(localized: L.Tunnel.code_conf_bad_value)
        default: String(localized: L.Tunnel.codeOther)
        }
    }

    /// «Строка 3: …», or the reason alone (capitalised) for the profile as a whole.
    static func line(_ p: TunnelProblem) -> String {
        let reason = reason(p.code)
        guard p.line > 0 else { return reason.prefix(1).uppercased() + reason.dropFirst() }
        return String(localized: L.Tunnel.problemLine(p.line, reason))
    }

    /// A profile's note; nil for a code this app does not know (not drawn).
    static func warning(_ code: String) -> String? {
        switch code {
        case "conf_ipv6_dropped": String(localized: L.Tunnel.warn_conf_ipv6_dropped)
        case "conf_dns_ignored": String(localized: L.Tunnel.warn_conf_dns_ignored)
        case "conf_listen_port_ignored": String(localized: L.Tunnel.warn_conf_listen_port_ignored)
        default: nil
        }
    }

    /// The hub's broken family tunnel's error.
    static func broken(_ e: TunnelProfileError) -> String {
        switch e {
        case .unreadable: String(localized: L.Tunnel.brokenUnreadable)
        case .invalid: String(localized: L.Tunnel.brokenInvalid)
        case .refused: String(localized: L.Tunnel.brokenRefused)
        case .tooMany, .other: String(localized: L.Tunnel.brokenTooMany)
        }
    }
}

extension TunnelEvent {
    /// The event's words; nil for a kind of a newer hub.
    var words: String? {
        switch kind {
        case .profile: String(localized: L.Tunnel.eventProfile)
        case .downBlocked: String(localized: L.Tunnel.eventDownBlocked)
        case .downDirect: String(localized: L.Tunnel.eventDownDirect)
        case .restored: String(localized: L.Tunnel.eventRestored)
        case nil: nil
        }
    }
}

extension TunnelModule {
    /// The module as the person reads it: its tab's title in the app's language, else English, else its name.
    var shownName: String { displayName(AppLanguage.tag) }
}

extension TunnelState {
    /// The people whose sessions run through the family's tunnel, in order, gone people left out.
    var sessionNames: [String] { sessions.map(\.name).filter { !$0.isEmpty } }

    /// The events this app can name.
    var shownEvents: [TunnelEvent] { events.filter { $0.kind != nil } }
}

/// The questions that end sessions (T12, T17): the count and the people.
enum TunnelQuestions {
    /// A row's change asks «Закончить N сессий?» first when it would end the module's running sessions: a tick on or
    /// off, or the kill switch. The home network ends none, so it never asks; without sessions nothing asks.
    static func asksFirst(_ update: TunnelModuleUpdate, _ row: TunnelModule) -> Bool {
        update.endsSessions(of: row)
    }

    /// T12's text: «Сервисы снова пойдут напрямую с сервера. Закончатся 2 сессии: Alice и Bob.»
    static func removeText(_ s: TunnelState) -> String {
        let base = String(localized: L.Tunnel.removeText)
        let count = s.sessions.count
        guard count > 0 else { return base }
        return base + " " + String(localized: L.Tunnel.removeSessions(count, TunnelFormat.names(s.sessionNames)))
    }

    /// T17's title and text for a module's sessions: the ones its tick would end (an off row's too).
    static func endSessions(_ row: TunnelModule) -> (title: String, text: String) { endSessions(row.sessions) }

    /// T17's title and text for these sessions.
    static func endSessions(_ sessions: [TunnelSession]) -> (title: String, text: String) {
        let names = sessions.map(\.name).filter { !$0.isEmpty }
        let joined = TunnelFormat.names(names)
        let text = names.isEmpty ? "" : String(localized: names.count == 1 ? L.Tunnel.confirmEndOne(joined)
            : L.Tunnel.confirmEndMany(joined))
        return (String(localized: L.Tunnel.confirmEndTitle(sessions.count)), text)
    }

    /// The sessions the general kill switch set to `on` ends: of the rows that are on and follow it.
    static func endedByGeneralKillSwitch(_ s: TunnelState, _ on: Bool) -> [TunnelSession] {
        s.modules.flatMap { $0.endedByGeneralKillSwitch(on) }
    }
}
