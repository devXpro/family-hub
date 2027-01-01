import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The tunnel card's words worked out from the hub's state (FORKS Part T), and its model on the fake hub: the step-up
/// of an upload and of opening a module's home network, a refused upload's problems, the kill switch.
@MainActor
@Suite("Tunnel card")
struct TunnelCardTests {
    // MARK: Samples

    /// 2026-12-21 12:20 in Warsaw.
    static let now = ISO8601DateFormatter().date(from: "2026-12-21T11:20:00Z")!

    static func ago(_ s: TimeInterval) -> Date { now.addingTimeInterval(-s) }

    static let profile = TunnelProfile(address: "10.66.0.2/32", endpointHost: "vpn.example.net",
                                       peerFingerprint: "xTIBA5rb")

    static func row(on: Bool = true, killSwitch: Bool? = nil, lan: Bool = false,
                    effective: TunnelSetting = TunnelSetting(value: true, source: .module),
                    sessions: [TunnelSession] = []) -> TunnelModule {
        TunnelModule(id: "browser", name: "Browser", on: on, killSwitch: killSwitch, lan: lan,
                     effectiveKillSwitch: effective, sessions: sessions)
    }

    static let sessions = [
        TunnelSession(person: "per_alice", name: "Alice", color: 1),
        TunnelSession(person: "per_bob", name: "Bob", color: 4),
    ]

    static func s(_ resource: LocalizedStringResource) -> String { String(localized: resource) }

    // MARK: The status row (TB1)

    @Test func workingShowsTheExitAfterACheckAndTheRouterBeforeOne() {
        var state = TunnelState(scope: .family, profile: Self.profile, status: TunnelStatus(state: .up))
        var look = TunnelLook(state)
        #expect(look.title == Self.s(L.Tunnel.up))
        #expect(look.parts == [Self.s(L.Tunnel.upBeforeCheck)])
        #expect(look.tone == .success && look.checks && !look.busy && !look.replaces)
        state.check = TunnelCheck(ok: true, exitIP: "203.0.113.7", country: "PL", at: Self.ago(60))
        look = TunnelLook(state)
        #expect(look.parts == [Self.s(L.Tunnel.exitPoland), "203.0.113.7"])
        state.check = TunnelCheck(ok: false, error: "the check through the tunnel failed", at: Self.ago(60))
        #expect(TunnelLook(state).parts == [Self.s(L.Tunnel.upBeforeCheck)], "a failed check: the footnote says it")
    }

    @Test func downSaysWhetherTheServicesWaitOrGoDirect() {
        let since = Self.ago(480)
        var state = TunnelState(scope: .family, profile: Self.profile, modules: [Self.row()],
                                status: TunnelStatus(state: .down, downSince: since, error: "no handshake"))
        var look = TunnelLook(state)
        #expect(look.title == Self.s(L.Tunnel.down))
        #expect(look.parts == [Self.s(L.Tunnel.downSince(TunnelFormat.clock(since))), Self.s(L.Tunnel.downWait)])
        #expect(look.tone == .warning && look.checks)
        #expect(look.deployerWords == nil, "a family never sees the server's words")
        state.modules = [Self.row(killSwitch: false, effective: TunnelSetting(value: false, source: .override))]
        look = TunnelLook(state)
        #expect(look.parts.last == Self.s(L.Tunnel.downDirect))
    }

    @Test func theHubsDownLineCountsTheModulesAndShowsTheDeployersWords() {
        let state = TunnelState(scope: .hub, profile: Self.profile,
                                routeCounts: TunnelRouteCounts(blocked: 2, direct: 1),
                                status: TunnelStatus(state: .down, downSince: Self.ago(480), error: "no handshake for 3m"))
        let look = TunnelLook(state)
        #expect(look.parts.count == 2)
        #expect(look.parts[1] == Self.s(L.Tunnel.hubDownWait(2)) + ", " + Self.s(L.Tunnel.hubDownDirectAfter(1)))
        #expect(look.deployerWords == "no handshake for 3m")
        #expect(TunnelLook.hubDownParts(TunnelRouteCounts(direct: 3)) == [Self.s(L.Tunnel.hubDownDirect(3))])
        #expect(TunnelLook.hubDownParts(TunnelRouteCounts()) == [])
    }

    @Test func anErrorHasTheFixedTextTheExclamationAndReplace() {
        var state = TunnelState(scope: .family, profile: Self.profile,
                                status: TunnelStatus(state: .error, error: "the server could not set up this tunnel",
                                                     errorCode: "endpoint_unresolved"))
        let look = TunnelLook(state)
        #expect(look.title == Self.s(L.Tunnel.errorTitle))
        #expect(look.parts == [Self.s(L.Tunnel.errorEndpointUnresolved("vpn.example.net"))])
        #expect(look.symbol == TunnelLook.error && look.tone == .danger && look.replaces && !look.checks)
        #expect(look.deployerWords == nil)
        state.status?.errorCode = "address_refused"
        #expect(TunnelLook(state).parts == [Self.s(L.Tunnel.errorAddress("10.66.0.2"))])
        state.status?.errorCode = "something_new"
        #expect(TunnelLook(state).parts == [Self.s(L.Tunnel.errorTunnel)])
        state.scope = .hub
        #expect(TunnelLook(state).deployerWords == "the server could not set up this tunnel")
    }

    @Test func aLeftOutProfileAsksForANewOneAndApplyingSpins() {
        var state = TunnelState(scope: .family, profile: Self.profile, profileError: .refused)
        var look = TunnelLook(state)
        #expect(look.title == Self.s(L.Tunnel.profileRefused))
        #expect(look.parts == [Self.s(L.Tunnel.profileErrorText)] && look.replaces)
        state.profileError = nil
        state.status = TunnelStatus(state: .applying)
        look = TunnelLook(state)
        #expect(look.title == Self.s(L.Tunnel.connecting) && look.busy && !look.checks)
    }

    // MARK: The footnote and the entry row

    @Test func theFootnoteSaysWhenTheRouterAnsweredAndTheHubsWarnings() {
        var state = TunnelState(scope: .family, profile: Self.profile,
                                check: TunnelCheck(ok: true, exitIP: "203.0.113.7", country: "PL", at: Self.ago(300)),
                                status: TunnelStatus(state: .up, latestHandshake: Self.ago(20)))
        var note = TunnelFootnote(state, now: Self.now)
        #expect(note.lines == [[Self.s(L.Tunnel.answered(TunnelFormat.ago(Self.ago(20), now: Self.now))),
                                Self.s(L.Tunnel.checkedAt(TunnelFormat.clock(Self.ago(300))))]])
        #expect(note.warning.isEmpty)
        state.check = TunnelCheck(ok: false, at: Self.ago(10))
        note = TunnelFootnote(state, now: Self.now)
        #expect(note.lines.last == [Self.s(L.Tunnel.checkFailed)])

        state.status = TunnelStatus(state: .down, downSince: Self.ago(60))
        #expect(TunnelFootnote(state, now: Self.now).lines == [[Self.s(L.Tunnel.downFootnote)]])
        state.status = TunnelStatus(state: .applying)
        #expect(TunnelFootnote(state, now: Self.now).isEmpty, "a state without a footnote has no slot")

        let hub = TunnelState(scope: .hub, profile: Self.profile, routeCounts: TunnelRouteCounts(error: 1),
                              status: TunnelStatus(state: .up), broken: [TunnelBroken(account: "acc_1", error: .unreadable)])
        #expect(TunnelFootnote(hub, now: Self.now).warning == [Self.s(L.Tunnel.hubNotConnected(1)),
                                                                Self.s(L.Tunnel.hubBrokenFamilies(1))])
    }

    @Test func theEntryRowNamesEveryPhase() {
        func entry(_ s: TunnelState) -> TunnelEntry { TunnelEntry(s.phase) }
        #expect(entry(TunnelState(scope: .family, available: false)) == TunnelEntry(text: Self.s(L.Tunnel.entryUnavailable), tone: nil))
        #expect(entry(TunnelState(scope: .family)) == TunnelEntry(text: Self.s(L.Tunnel.entryNone), tone: nil))
        #expect(entry(TunnelState(scope: .family, profile: Self.profile)).tone == .neutral)
        #expect(entry(TunnelState(scope: .family, profile: Self.profile, status: TunnelStatus(state: .up)))
            == TunnelEntry(text: Self.s(L.Tunnel.entryUp), tone: .success))
        #expect(entry(TunnelState(scope: .family, profile: Self.profile, status: TunnelStatus(state: .down))).tone == .warning)
        #expect(entry(TunnelState(scope: .family, profile: Self.profile, profileError: .invalid))
            == TunnelEntry(text: Self.s(L.Tunnel.entryError), tone: .danger))
    }

    // MARK: Module rows

    @Test func aRowsSummarySaysTheKillSwitchItsSourceAndTheHomeNetwork() {
        #expect(TunnelRowWords.summary(Self.row(on: false)) == [], "off without settings of its own: the name only")
        #expect(TunnelRowWords.summary(Self.row()) == [Self.s(L.Tunnel.summaryBlock), Self.s(L.Tunnel.summaryByModule)])
        #expect(TunnelRowWords.badge(Self.row()) == nil)
        let own = Self.row(killSwitch: false, effective: TunnelSetting(value: false, source: .override))
        #expect(TunnelRowWords.summary(own) == [Self.s(L.Tunnel.summaryDirect)])
        #expect(TunnelRowWords.badge(own)?.text == Self.s(L.Tunnel.ownBadge))
        let home = Self.row(on: false, lan: true, effective: TunnelSetting(value: true, source: .tunnel))
        #expect(TunnelRowWords.summary(home) == [Self.s(L.Tunnel.summaryBlock), Self.s(L.Tunnel.summaryLAN)],
                "off with its own home network: the summary and the badge too")
        #expect(TunnelRowWords.badge(home) != nil)
    }

    @Test func routeBadgesHaveTheirTones() {
        let since = Self.ago(600)
        #expect(TunnelRowWords.route(TunnelRoute(state: .tunnel, since: since))
            == TabScreen.Badge(text: Self.s(L.Tunnel.routeTunnel(TunnelFormat.clock(since))), tone: .success))
        #expect(TunnelRowWords.route(nil) == TabScreen.Badge(text: Self.s(L.Tunnel.routePending), tone: .neutral))
        #expect(TunnelRowWords.route(TunnelRoute(state: .blocked)).tone == .neutral, "held reads as waiting")
        #expect(TunnelRowWords.route(TunnelRoute(state: .direct)).tone == .warning)
        #expect(TunnelRowWords.route(TunnelRoute(state: .error)).tone == .danger)
    }

    // MARK: Questions, problems, times, files

    @Test func theQuestionsNameTheSessionsThatEnd() {
        let state = TunnelState(scope: .family, profile: Self.profile, modules: [Self.row(sessions: Self.sessions)])
        #expect(TunnelQuestions.removeText(state) == Self.s(L.Tunnel.removeText) + " "
            + Self.s(L.Tunnel.removeSessions(2, TunnelFormat.names(["Alice", "Bob"]))))
        #expect(TunnelQuestions.removeText(TunnelState(scope: .family, profile: Self.profile)) == Self.s(L.Tunnel.removeText))
        let words = TunnelQuestions.endSessions(Self.row(sessions: Self.sessions))
        #expect(words.title == Self.s(L.Tunnel.confirmEndTitle(2)))
        #expect(words.text == Self.s(L.Tunnel.confirmEndMany(TunnelFormat.names(["Alice", "Bob"]))))
    }

    /// T17's rule: a tick on or off and a kill-switch change ask first when they would end running sessions; the home
    /// network never asks; without sessions nothing asks. Only opening the home network needs the step-up.
    @Test func whatAsksFirstAndWhatNeedsTheStepUp() {
        let running = Self.row(sessions: Self.sessions)
        let idle = Self.row()
        func asks(_ on: Bool, _ kill: Bool?, _ lan: Bool, _ row: TunnelModule) -> Bool {
            TunnelQuestions.asksFirst(TunnelModuleUpdate(on: on, killSwitch: kill, lan: lan), row)
        }
        #expect(asks(false, nil, false, running), "the tick off ends the sessions")
        #expect(asks(true, false, false, running), "the kill switch in effect changes: the traffic moves")
        #expect(!asks(true, true, false, running), "the value in effect stays: nothing moves")
        #expect(!asks(false, false, false, Self.row(on: false, sessions: Self.sessions)),
                "an off row's kill switch: only its tick counts")
        #expect(!asks(true, nil, true, running), "the home network keeps the address")
        #expect(!asks(true, nil, false, running), "no change")
        #expect(!asks(false, nil, false, idle), "no sessions, no question")
        #expect(!asks(true, false, false, idle))
        let offRunning = Self.row(on: false, sessions: Self.sessions)
        #expect(asks(true, nil, false, offRunning), "ticking on moves the running sessions into the tunnel")
        #expect(TunnelQuestions.endSessions(offRunning).title == Self.s(L.Tunnel.confirmEndTitle(2)))
        #expect(!asks(false, nil, true, offRunning), "the home network of an unticked module asks nothing")
        #expect(!asks(true, nil, false, Self.row(on: false)), "an unticked module without sessions: no question")
        #expect(TunnelModuleUpdate(on: true, killSwitch: nil, lan: true).opensHome(from: running))
        #expect(!TunnelModuleUpdate(on: true, killSwitch: nil, lan: false).opensHome(from: Self.row(lan: true)))
    }

    /// A kill switch or a removal ends only the sessions through the tunnel (the rows that are on); the general kill
    /// switch only those of the rows that follow it.
    @Test func killSwitchesAndRemovalCountOnlyTheRowsThatAreOn() {
        let follows = Self.row(effective: TunnelSetting(value: false, source: .tunnel), sessions: Self.sessions)
        let own = Self.row(killSwitch: false, effective: TunnelSetting(value: false, source: .override),
                           sessions: [TunnelSession(person: "per_c", name: "Carol", color: 2)])
        let off = Self.row(on: false, effective: TunnelSetting(value: false, source: .tunnel),
                           sessions: [TunnelSession(person: "per_d", name: "Dan", color: 3)])
        let state = TunnelState(scope: .family, profile: Self.profile, modules: [follows, own, off])
        #expect(TunnelQuestions.endedByGeneralKillSwitch(state, true).map(\.name) == ["Alice", "Bob"])
        #expect(TunnelQuestions.endedByGeneralKillSwitch(state, false).isEmpty, "no value in effect changes")
        #expect(state.sessionNames == ["Alice", "Bob", "Carol"], "a removal ends the on rows' sessions only")
        #expect(TunnelQuestions.removeText(state).contains(Self.s(L.Tunnel.removeSessions(3,
            TunnelFormat.names(["Alice", "Bob", "Carol"])))))
        #expect(!TunnelModuleUpdate(on: false, killSwitch: true, lan: false).endsSessions(of: off))
    }

    /// The card names a module by its tab title in the app's language, else English, else the manifest's name.
    @Test func aModuleIsNamedByItsTabTitle() {
        var row = Self.row()
        #expect(row.shownName == "Browser")
        row.title = ["en": "Web browser", "ru": "Браузер"]
        #expect(row.shownName == row.displayName(AppLanguage.tag))
        #expect(row.displayName("ru") == "Браузер" && row.displayName("de") == "Web browser")
    }

    @Test func problemsReadByLineAndCode() {
        #expect(TunnelProblemWords.line(TunnelProblem(code: "conf_unknown_key", line: 6))
            == Self.s(L.Tunnel.problemLine(6, Self.s(L.Tunnel.code_conf_unknown_key))))
        let whole = TunnelProblemWords.line(TunnelProblem(code: "conf_parse"))
        #expect(whole.first?.isUppercase == true, "the profile as a whole: the reason alone, capitalised")
        #expect(TunnelProblemWords.reason("conf_new") == Self.s(L.Tunnel.codeOther))
        #expect(TunnelProblemWords.warning("conf_dns_ignored") == Self.s(L.Tunnel.warn_conf_dns_ignored))
        #expect(TunnelProblemWords.warning("conf_new") == nil)
    }

    @Test func timesAreWarsawsAndEventsDayRelative() {
        #expect(TunnelFormat.clock(Self.now) == "12:20")
        #expect(TunnelFormat.eventTime(Self.ago(3600), now: Self.now) == Self.s(L.Tunnel.today("11:20")))
        #expect(TunnelFormat.eventTime(Self.ago(86400), now: Self.now) == Self.s(L.Tunnel.yesterday("12:20")))
        #expect(TunnelFormat.ago(Self.ago(20), now: Self.now) == Self.s(L.Tunnel.agoSeconds(20)))
        #expect(TunnelFormat.ago(Self.ago(180), now: Self.now) == Self.s(L.Tunnel.agoMinutes(3)))
        #expect(TunnelFormat.ago(Self.ago(3 * 86400), now: Self.now) == Self.s(L.Tunnel.agoDays(3)))
    }

    @Test func aProfileFileMustBeText() {
        #expect(TunnelFile.text(Data("[Interface]\nAddress = 10.66.0.2/32\n".utf8))?.hasPrefix("[Interface]") == true)
        #expect(TunnelFile.text(Data()) == nil)
        #expect(TunnelFile.text(Data([0x50, 0x4B, 0x03, 0x04, 0x00, 0x14])) == nil, "a binary file")
        #expect(TunnelFile.text(Data([0xFF, 0xFE, 0xFD])) == nil, "no UTF-8")
    }

    // MARK: The model on the fake hub

    @Test func aHubWithoutTunnelsDrawsNoEntry() async throws {
        let app = try await FamilyApp.make()
        let model = TunnelModel(scope: .family, hub: app.hub, app: nil)
        await model.load()
        await app.hub.data.refresh(.family, maxAge: .zero)
        #expect(model.state == nil && app.hub.data.isAnswered(.tunnel(.family)))
        #expect(app.hub.data[.tunnelPhase(.family)] == nil)
    }

    @Test func aRefusedUploadListsItsProblemsAndAGoodOneAsksForTheStepUp() async throws {
        let app = try await FamilyApp.make()
        await app.fake.offerTunnel(.empty)
        let model = TunnelModel(scope: .family, hub: app.hub, app: nil)
        await model.load()
        #expect(model.state?.phase == .empty)

        let asked = app.ceremony.count
        #expect(await model.upload(FakeHub.badTunnelConf) == false)
        #expect(app.ceremony.count == asked + 1, "an upload asks for the step-up")
        #expect(model.problems?.map(\.line) == [3, 6, 11])
        #expect(model.state?.profile == nil && model.error == nil)

        #expect(await model.upload(FakeHub.goodTunnelConf))
        #expect(model.problems == nil)
        #expect(model.state?.profile?.endpointHost == "vpn.example.net")
        #expect(await app.fake.tunnelWrites() == ["profile"])
    }

    @Test func openingAModulesHomeNetworkAsksAndEndsNoSession() async throws {
        let app = try await FamilyApp.make()
        await app.fake.offerTunnel(.up)
        let model = TunnelModel(scope: .family, hub: app.hub, app: nil)
        await model.load()
        let row = try #require(model.state?.modules.first)
        #expect(!row.lan && row.sessions.count == 2)

        let asked = app.ceremony.count
        await model.setModule(row, TunnelModuleUpdate(on: row.on, killSwitch: row.killSwitch, lan: true))
        #expect(app.ceremony.count == asked + 1, "opening asks for the step-up")
        #expect(app.ceremony.reasons.last?.contains(row.shownName) == true, "the step-up names the module")
        let open = try #require(model.state?.modules.first)
        #expect(open.lan && open.sessions.count == 2, "the home network ends no session")

        await model.setModule(open, TunnelModuleUpdate(on: open.on, killSwitch: open.killSwitch, lan: false))
        #expect(model.state?.modules.first?.lan == false)
        #expect(await app.fake.tunnelWrites() == ["module browser on=true kill_switch=null lan=true",
                                                  "module browser on=true kill_switch=null lan=false"])
        #expect(model.error == nil)
    }

    @Test func theGeneralSettingIsTheKillSwitchOnly() async throws {
        let app = try await FamilyApp.make()
        await app.fake.offerTunnel(.hub)
        let model = TunnelModel(scope: .hub, hub: app.hub, app: nil)
        await model.load()
        #expect(model.state?.killSwitch == true)
        await model.setKillSwitch(false)
        #expect(model.state?.killSwitch == false && model.error == nil)
        #expect(await app.fake.tunnelWrites() == ["settings kill_switch=false"])
    }

    @Test func thePageIsWholeFromTheRowThatOpensItAndBothFollowAWrite() async throws {
        let app = try await FamilyApp.make()
        await app.fake.offerTunnel(.up)
        let data = app.hub.data
        data.reset()
        // As the app reads its tabs ahead (the services name the icons).
        await data.refresh(.services)
        await data.refresh(.family, maxAge: .zero)
        let model = TunnelModel(scope: .family, hub: app.hub, app: nil)
        #expect(data.isWhole(.tunnel(.family)), "the row's answer is the page's")
        #expect(model.state?.phase == data[.tunnelPhase(.family)])

        // The profile's sheet closes before the profile is gone.
        var closed = false
        await model.remove {
            closed = true
            #expect(model.state?.profile != nil)
        }
        #expect(closed && model.state?.profile == nil && model.error == nil)
        #expect(data[.tunnelPhase(.family)] == .empty)
    }
}
