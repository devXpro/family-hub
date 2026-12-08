import Foundation
import Testing
@testable import HubKit

/// A clock the test moves.
final class TestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_796_000_000)
    var now: Date { lock.withLock { t } }
    func advance(_ s: TimeInterval) { lock.withLock { t = t.addingTimeInterval(s) } }
    var fn: @Sendable () -> Date { { [self] in now } }
}

func code(_ body: () async throws -> Void) async -> HubErrorCode? {
    do {
        try await body()
        return nil
    } catch let e as HubError {
        return e.code
    } catch {
        return .other("\(error)")
    }
}

@Suite("FakeHub")
struct FakeHubTests {
    let cred = Data("{}".utf8)

    @Test func theDefaultScenarioIsTheWebMocksFamily() async throws {
        let hub = FakeHub()
        let me = try await hub.me()
        #expect(me.person.name == "Алиса" && me.person.superadmin && me.person.role == .owner)
        #expect(me.stepUpUntil == nil)
        let a = try await hub.account()
        #expect(a.name == "Наша семья")
        #expect(a.members.map(\.name) == ["Алиса", "Боб"])
        #expect(a.invites.map(\.name) == ["Бабушка"])
        #expect(a.modules.map(\.id) == ["school", "photos"])
        #expect(a.modules.allSatisfy { $0.enabled && $0.configured && $0.healthy })
        #expect(a.modules[0].mcpURL == "https://hub.example.org/mcp/school")
        #expect(try await hub.connections().count == 3)
        #expect(try await hub.adminAccounts().map(\.name) == ["Наша семья", "Ковальские", "Новаки"])
        #expect(try await hub.adminModules().map(\.state) == [.running, .running, .stopped])
        #expect(try await hub.keptModules() == [KeptModule(id: "weather", keptIn: 2)])
        #expect(try await hub.accountAudit().first?.action == "auth.login")
        #expect(try await hub.adminAudit().count == 4)
        #expect(await hub.currentSession()?.personID == "per_alice")
    }

    @Test func aMemberSeesLessAndIsRefusedTheRest() async throws {
        let hub = FakeHub(scenario: .member)
        #expect(try await hub.me().person.name == "Боб")
        #expect(try await hub.connections().map(\.person.id) == ["per_bob"])
        #expect(await code { _ = try await hub.adminModules() } == .forbidden)
        #expect(await code { _ = try await hub.createInvite(InviteRequest(name: "X")) } == .forbidden)
        #expect(await code { try await hub.revokeConnection(id: "grt_alice_school") } == .forbidden)
    }

    @Test func signedOutThenSignIn() async throws {
        let hub = FakeHub(scenario: .signedOut)
        #expect(await hub.currentSession() == nil)
        #expect(await code { _ = try await hub.me() } == .noSession)
        _ = try await hub.loginBegin()
        let s = try await hub.loginFinish(credential: cred)
        #expect(s.person.name == "Алиса")
        let token = try #require(s.session)
        #expect(SessionToken.isWellFormed(token.token))
        #expect(await hub.currentSession()?.token == token.token)
        // A sign-in counts as step-up.
        _ = try await hub.createDeviceLink()
        try await hub.logout()
        #expect(await code { _ = try await hub.me() } == .noSession)
    }

    @Test func stepUpIsRequiredUntilGiven() async throws {
        let clock = TestClock()
        let hub = FakeHub(now: clock.fn)
        #expect(await code { _ = try await hub.createInvite(InviteRequest(name: "Carlos")) } == .stepUpRequired)
        _ = try await hub.stepUpBegin()
        let up = try await hub.stepUpFinish(credential: cred)
        #expect(up.stepUpUntil == clock.now.addingTimeInterval(300))
        let link = try await hub.createInvite(InviteRequest(name: "Carlos"))
        #expect(link.url.hasPrefix("https://hub.example.org/join#t="))
        clock.advance(301)
        #expect(await code { try await hub.removeMember(id: "per_bob") } == .stepUpRequired)
        await hub.grantStepUp()
        try await hub.removeMember(id: "per_bob")
        #expect(try await hub.account().members.count == 1)
    }

    @Test func theGlobalStates() async throws {
        let hub = FakeHub()
        await hub.update { $0.offline = true }
        #expect(await code { _ = try await hub.me() } == .offline)
        await hub.setConditions(.init(unreachable: true))
        #expect(await code { _ = try await hub.me() } == .unreachable)
        await hub.setConditions(.init(noAccess: true))
        #expect(await code { _ = try await hub.adminAccounts() } == .forbidden)
        _ = try await hub.me()
        await hub.setConditions(.init(accessEnded: true))
        #expect(await code { _ = try await hub.loginFinish(credential: cred) } == .accessEnded)
        await hub.setConditions(.init())
        await hub.endSession()
        #expect(await code { _ = try await hub.me() } == .noSession)
    }

    @Test func discoveryModesGiveEveryVerdict() async throws {
        let origin = HubOrigin("https://hub.example.org")!
        func verdict(_ mode: FakeHub.DiscoveryMode) async throws -> DiscoveryVerdict {
            let hub = FakeHub(conditions: .init(discovery: mode))
            return Discovery.verdict(for: try await hub.discovery(), linkOrigin: origin)
        }
        guard case .ok(let d) = try await verdict(.current) else { Issue.record("not ok"); return }
        #expect(d.gatekeeper.csrfHeader == "X-Family-Hub")
        #expect(try await verdict(.missing) == .hubTooOld(nil))
        guard case .appTooOld = try await verdict(.apiLevel(2)) else { Issue.record("not app too old"); return }
        guard case .hubTooOld(.some) = try await verdict(.apiLevel(0)) else { Issue.record("not hub too old"); return }
        guard case .notAllowed = try await verdict(.nativeSessionsOff) else { Issue.record("not refused"); return }
    }

    @Test func sessionsAndRotation() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let list = try await hub.sessions()
        #expect(list.first?.current == true)
        #expect(list.first?.label == "Family Hub AI on iPhone")
        #expect(list.map(\.id).contains("ses_laptop2222222222"))
        try await hub.deleteSession(id: "ses_laptop2222222222")
        #expect(await code { try await hub.deleteSession(id: "ses_laptop2222222222") } == .notFound)
        let before = await hub.currentSession()
        try await hub.revokeOtherSessions()
        let after = await hub.currentSession()
        #expect(after?.sessionID != before?.sessionID && after?.token != before?.token)
        #expect(try await hub.sessions().count == 1)
        try await hub.deletePasskey(id: "pk_mac")
        #expect(try await hub.passkeys().map(\.id) == ["pk_iphone", "pk_app"])
        #expect(try await hub.passkeys().last?.app == "Family Hub AI")
        let current = try #require(await hub.currentSession()?.sessionID)
        try await hub.deleteSession(id: current)
        #expect(await code { _ = try await hub.me() } == .noSession)
    }

    @Test func aDeviceLinkAddsAPasskeyToTheSamePerson() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let link = try await hub.createDeviceLink()
        #expect(try await hub.deviceLinks().map(\.id) == [link.id])
        let token = String(link.url.split(separator: "=").last!)
        try await hub.logout()
        let info = try await hub.tokenInfo(token: token)
        #expect(info.kind == .device && info.name == "Алиса" && info.accountName == "Наша семья")
        _ = try await hub.registerBegin(token: token, name: nil, accountName: nil)
        let s = try await hub.registerFinish(credential: cred)
        #expect(s.person.id == "per_alice" && s.session != nil)
        #expect(try await hub.passkeys().count == 4)
        // Single use.
        #expect(await code { _ = try await hub.tokenInfo(token: token) } == .notFound)
        // At most five pending.
        await hub.grantStepUp()
        for _ in 0..<5 { _ = try await hub.createDeviceLink() }
        #expect(await code { _ = try await hub.createDeviceLink() } == .conflict)
        let first = try #require(try await hub.deviceLinks().first)
        try await hub.deleteDeviceLink(id: first.id)
        #expect(try await hub.deviceLinks().count == 4)
    }

    @Test func aRecoveryLinkReplacesTheKeysAndLeavesANotice() async throws {
        let hub = FakeHub(stepUpFresh: true)
        #expect(await code { _ = try await hub.createMemberRecovery(personID: "per_alice") } == .recoveryRefused)
        #expect(await code { _ = try await hub.createMemberRecovery(personID: "per_marek") } == .notFound)
        let link = try await hub.createMemberRecovery(personID: "per_bob")
        #expect(link.person.name == "Боб")
        #expect(try await hub.account().members.first { $0.id == "per_bob" }?.recovery.link?.id == link.id)
        let token = String(link.url.split(separator: "=").last!)
        try await hub.logout()
        let info = try await hub.tokenInfo(token: token)
        #expect(info.kind == .recovery && info.name == "Боб" && info.issuedBy == "Алиса")
        _ = try await hub.registerBegin(token: token, name: nil, accountName: nil)
        let s = try await hub.registerFinish(credential: cred)
        #expect(s.person.id == "per_bob")
        let me = try await hub.me()
        #expect(me.recoveryNotice?.by.name == "Алиса")
        #expect(try await hub.passkeys().map(\.name) == ["Family Hub AI"])
        try await hub.acknowledgeRecoveryNotice()
        #expect(try await hub.me().recoveryNotice == nil)
    }

    @Test func theSuperadminRecoversOwnersOfOtherFamilies() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let link = try await hub.createOwnerRecovery(personID: "per_marek")
        let row = try await hub.adminAccounts().first { $0.id == "acc_kowalscy" }
        #expect(row?.owners?.first?.recovery.link?.id == link.id)
        try await hub.deleteOwnerRecovery(personID: "per_marek")
        #expect(await code { try await hub.deleteOwnerRecovery(personID: "per_marek") } == .notFound)
        #expect(await code { _ = try await hub.createOwnerRecovery(personID: "per_ola") } == .notFound)
    }

    @Test func aFamilySetupAndItsTrouble() async throws {
        let hub = FakeHub(scenario: .trouble, stepUpFresh: true)
        let st = try await hub.setup(moduleID: "school")
        #expect(st.error == "invalid_credentials" && !st.configured)
        #expect(try await hub.moduleStatus(id: "school").detail == "The portal refused the saved login.")
        #expect(try await hub.alerts().first?.account == "acc_kowalscy")
        #expect(try await hub.release(moduleID: "school", refresh: true).state == .unknown)
        let wrong = try await hub.putSetup(moduleID: "school", values: ["login": "bella", "password": "wrong"])
        #expect(wrong.error == "invalid_credentials")
        let ok = try await hub.putSetup(moduleID: "school", values: ["login": "bella", "password": "right"])
        #expect(ok.configured && ok.error == nil)
        #expect(await code { _ = try await hub.putSetup(moduleID: "school", values: ["nope": "x"]) } == .invalid)
    }

    @Test func aPersonalSetupInTwoStepsWithASealedPassword() async throws {
        let hub = FakeHub(scenario: .personal, stepUpFresh: true)
        var st = try await hub.setup(moduleID: "notes")
        #expect(st.step == "login" && st.key == nil && st.note?.text("en") == "The notebook emails a sign-in code to this address.")
        st = try await hub.putSetup(moduleID: "notes", values: ["login": "alice@example.com"])
        #expect(st.step == "code" && st.key?.kid == "test-only-key-1" && st.key?.alg == "RSA-OAEP-256")
        st = try await hub.putSetup(moduleID: "notes", values: ["code": "000000"])
        #expect(st.error == "invalid_code" && st.errorText?.text("en") == "That code didn't work. Check the email and enter it again.")
        #expect(await code { _ = try await hub.putSetup(moduleID: "notes", values: ["code": "1", "password": "plain"]) } == .invalid)
        let sealed = "sealed.v1.test-only-key-1." + Data(repeating: 7, count: 384).base64EncodedString()
            .replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
        st = try await hub.putSetup(moduleID: "notes", values: ["code": "123456", "password": sealed])
        #expect(st.configured && st.error == nil)
        #expect(try await hub.moduleStatus(id: "notes").configured)
        // A member writes their own personal setup.
        let bob = FakeHub(scenario: .personalMember, stepUpFresh: true)
        #expect(try await bob.setup(moduleID: "notes").configured)
    }

    @Test func aSwitchedOffPersonalServiceTakesOnlyASignOut() async throws {
        let hub = FakeHub(scenario: .personalOff, stepUpFresh: true)
        let a = try await hub.account()
        #expect(a.leaving == [LeavingModule(id: "notes", name: "Блокнот", hidden: false)])
        #expect(await code { _ = try await hub.putSetup(moduleID: "notes", values: ["login": "x"]) } == .moduleOff)
        let out = try await hub.putSetup(moduleID: "notes", values: ["login": "", "code": "", "password": ""])
        #expect(!out.configured)
        #expect(try await hub.account().leaving.isEmpty)

        let hidden = FakeHub(scenario: .personalHidden)
        #expect(try await hidden.account().leaving.first?.hidden == true)
    }

    @Test func deleteEverythingFailsThenWorks() async throws {
        let hub = FakeHub(scenario: .deleteFails, stepUpFresh: true)
        #expect(await code { try await hub.deleteAccount(confirm: "wrong") } == .invalid)
        do {
            try await hub.deleteAccount(confirm: "Наша семья")
            Issue.record("expected upstream")
        } catch let e as HubError {
            #expect(e.code == .upstream && e.module == "school")
        }
        try await hub.deleteAccount(confirm: "Наша семья")
        #expect(await hub.currentSession() == nil)

        let kept = FakeHub(scenario: .deleteKept, stepUpFresh: true)
        do {
            try await kept.deleteAccount(confirm: "Наша семья")
            Issue.record("expected upstream")
        } catch let e as HubError {
            #expect(e.code == .upstream && e.module == "weather" && e.reason == "not_deployed")
        }
    }

    @Test func aDeployJobMovesStepByStepAndTakesEffect() async throws {
        let clock = TestClock()
        let hub = FakeHub(stepUpFresh: true, now: clock.fn)
        let rel = try await hub.release(moduleID: "school", refresh: false)
        #expect(rel.state == .update && rel.latest?.tag == "v1.5.0" && rel.installed.version == "1.4.0")
        #expect(try await hub.release(moduleID: "photos", refresh: false).state == .latest)
        #expect(try await hub.release(moduleID: "hello", refresh: false).state == .noReleases)

        let plan = try await hub.plan(PlanRequest(repo: "github.com/example/school-module", ref: "v1.5.0"))
        #expect(plan.allowed && plan.tag == "v1.5.0" && plan.manifest.version == "1.5.0")
        #expect(try await hub.plan(PlanRequest(repo: "github.com/evil/x", ref: "main")).allowed == false)

        let job = try await hub.deploy(moduleID: "school", DeployRequest(repo: plan.manifest.id.isEmpty ? "" :
            "github.com/example/school-module", commit: plan.commit, tag: plan.tag))
        #expect(job.state == .queued && job.steps.map(\.name) == ["fetch", "build", "sandbox", "swap"])
        #expect(await code { _ = try await hub.deploy(moduleID: "school", DeployRequest(repo: "github.com/example/school-module", commit: plan.commit)) } == .conflict)
        clock.advance(1.5)
        let mid = try await hub.job(id: job.id)
        #expect(mid.state == .running && mid.steps[0].state == .succeeded && mid.steps[1].state == .running)
        clock.advance(10)
        let done = try await hub.job(id: job.id)
        #expect(done.state == .succeeded && done.finishedAt != nil)
        let school = try #require(try await hub.adminModules().first { $0.id == "school" })
        #expect(school.version == "1.5.0" && school.tag == "v1.5.0")
        #expect(try await hub.release(moduleID: "school", refresh: false).state == .latest)

        let broken = try await hub.deploy(moduleID: "broken", DeployRequest(repo: "github.com/example/broken-module",
                                                                          commit: String(repeating: "a", count: 40)))
        clock.advance(10)
        let failed = try await hub.job(id: broken.id)
        #expect(failed.state == .failed && failed.steps[2].state == .failed && failed.steps[3].state == .queued)
        #expect(failed.logTail.contains("sandbox: the module failed its checks"))
    }

    @Test func removeAndWipeKeptData() async throws {
        let clock = TestClock()
        let hub = FakeHub(stepUpFresh: true, now: clock.fn)
        #expect(await code { _ = try await hub.removeModule(id: "weather", data: .keep, confirm: nil) } == .notFound)
        #expect(await code { _ = try await hub.removeModule(id: "weather", data: .wipe, confirm: "x") } == .invalid)
        let wipe = try #require(try await hub.removeModule(id: "weather", data: .wipe, confirm: "weather"))
        clock.advance(5)
        #expect(try await hub.job(id: wipe.id).state == .succeeded)
        #expect(try await hub.keptModules().isEmpty)
        #expect(try await hub.removeModule(id: "weather", data: .wipe, confirm: "weather") == nil)

        _ = try await hub.removeModule(id: "hello", data: .keep, confirm: nil)
        clock.advance(5)
        #expect(try await hub.adminModules().map(\.id) == ["school", "photos"])
    }

    @Test func visibilitySecretsAndTelegram() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let m = try await hub.setVisibility(moduleID: "hello", Visibility(all: false, accounts: ["acc_family"]))
        #expect(m.visibility.accounts == ["acc_family"])
        #expect(try await hub.account().modules.map(\.id).contains("hello"))
        try await hub.setSecrets(moduleID: "school", values: ["API_TOKEN": "x"])
        #expect(await code { try await hub.setSecrets(moduleID: "school", values: ["bad name": "x"]) } == .invalid)

        #expect(await code { try await hub.testTelegram() } == .invalid)
        let tg = try await hub.updateTelegramSettings(TelegramUpdate(chatID: "@family_alerts", token: "123:abc",
                                                                      watched: ["school", "school", "photos"]))
        #expect(tg.tokenSet && tg.watched == ["photos", "school"])
        try await hub.testTelegram()
        #expect(await code { _ = try await hub.updateTelegramSettings(TelegramUpdate(chatID: "nope nope")) } == .invalid)
        #expect(try await hub.allowlist().patterns.count == 5)
    }

    @Test func invitesAndTheirRedemption() async throws {
        let hub = FakeHub(scenario: .signedOut)
        let info = try await hub.tokenInfo(token: "member-ok")
        #expect(info.kind == .member && info.name == "Бабушка" && info.accountName == "Наша семья")
        #expect(await code { _ = try await hub.registerBegin(token: "member-ok", name: " ", accountName: nil) } == .invalid)
        _ = try await hub.registerBegin(token: "member-ok", name: "Бабушка", accountName: nil)
        let s = try await hub.registerFinish(credential: cred)
        #expect(s.person.role == .member && s.account.id == "acc_family")
        #expect(await code { _ = try await hub.tokenInfo(token: "member-ok") } == .notFound)
        let owner = try await hub.tokenInfo(token: "owner-ok")
        #expect(owner.kind == .owner && owner.accountName == "Новаки")
    }

    @Test func aLiveRecoveryLinkForTheViewerShowsAsPending() async throws {
        let hub = FakeHub(scenario: .pendingRecovery)
        let pending = try #require(try await hub.me().pendingRecovery)
        #expect(pending.createdBy == PersonRef(id: "per_alice", name: "Алиса"))
        #expect(try await FakeHub(scenario: .member).me().pendingRecovery == nil)
        #expect(try await FakeHub().me().pendingRecovery == nil)
    }

    @Test func everyScenarioSeeds() async throws {
        for s in FakeHub.Scenario.allCases {
            let hub = FakeHub(scenario: s)
            if await hub.currentSession() != nil {
                _ = try await hub.me()
                _ = try await hub.account()
            }
        }
    }

    @Test func latencyDelaysAnswers() async throws {
        let hub = FakeHub(latency: .milliseconds(30))
        let start = ContinuousClock.now
        _ = try await hub.me()
        #expect(ContinuousClock.now - start >= .milliseconds(30))
    }

    // MARK: Scenarios the app packages asked for

    @Test func recoveryIsOnlyOfferedForPeopleTheViewerMayRecover() async throws {
        let hub = FakeHub(scenario: .recoveryLive)
        let members = try await hub.account().members
        #expect(members.first { $0.id == "per_alice" }?.recovery == .notAllowed, "never oneself")
        #expect(members.first { $0.id == "per_bob" }?.recovery.link?.createdBy.name == "Алиса")
        let owners = try await hub.adminAccounts().first { $0.id == "acc_kowalscy" }?.owners
        #expect(owners?.first?.recovery.link?.id == "inv_recover_marek")

        let bob = FakeHub(scenario: .member)
        #expect(try await bob.account().members.allSatisfy { $0.recovery == .notAllowed })
        // Without a live link an owner's rows say "allowed", not "absent".
        let plain = try await FakeHub().account().members
        #expect(plain.first { $0.id == "per_bob" }?.recovery == .allowed(nil))
    }

    @Test func onlyOwnersSeeAndIssueInvites() async throws {
        let bob = FakeHub(scenario: .member, stepUpFresh: true)
        #expect(try await bob.account().invites.isEmpty)
        #expect(await code { _ = try await bob.createInvite(InviteRequest(name: "Dana")) } == .forbidden)
        let alice = FakeHub(stepUpFresh: true)
        #expect(try await alice.account().invites.map(\.name) == ["Бабушка"])
        _ = try await alice.createInvite(InviteRequest(name: "Dana"))
        #expect(try await alice.account().invites.count == 2)
    }

    @Test func aPersonWithOnlyTheAppsKeyHasNoBrowserPasskey() async throws {
        let hub = FakeHub(scenario: .appKeyOnly)
        let passkeys = try await hub.passkeys()
        #expect(passkeys.count == 1 && passkeys.allSatisfy { $0.app != nil })
        let sessions = try await hub.sessions()
        #expect(sessions.count == 1 && sessions.allSatisfy { $0.kind == .app })
        // Signing in again still works: the app's key is a passkey for the hub.
        try await hub.logout()
        #expect(try await hub.loginFinish(credential: cred).person.name == "Алиса")
    }

    @Test func revokingAConnectionCanNeedAFreshStepUp() async throws {
        let hub = FakeHub(conditions: .init(revokeNeedsStepUp: true))
        let id = try #require(try await hub.connections().first?.id)
        #expect(await code { try await hub.revokeConnection(id: id) } == .stepUpRequired)
        #expect(try await hub.connections().contains { $0.id == id }, "nothing was revoked")
        await hub.grantStepUp()
        try await hub.revokeConnection(id: id)
        #expect(try await hub.connections().contains { $0.id == id } == false)
        // Without the switch the revoke needs no step-up, as before.
        let plain = FakeHub()
        #expect(await code { try await plain.revokeConnection(id: id) } == nil)
    }

    @Test func aPlanCanComeBackWithFatalFindingsOrFail() async throws {
        let hub = FakeHub(scenario: .planProblems)
        let fatal = try await hub.plan(PlanRequest(repo: "github.com/example/fatal-module", ref: "main"))
        #expect(fatal.allowed && fatal.problems.filter(\.fatal).count == 2)
        #expect(!fatal.problems.contains { $0.code == "allowlist" }, "not the allowlist mismatch")

        var failure: HubError?
        do { _ = try await hub.plan(PlanRequest(repo: "github.com/example/unplannable-module", ref: "main")) } catch {
            failure = error as? HubError
        }
        #expect(failure?.code == .upstream && failure?.status == 502)

        // The default hub knows neither repo.
        #expect(try await FakeHub().plan(PlanRequest(repo: "github.com/example/fatal-module", ref: "main")).allowed
            == false)
    }
}
