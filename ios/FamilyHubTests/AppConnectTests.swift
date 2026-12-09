import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// O1a: what the address field takes.
@Suite("Hub address")
@MainActor
struct HubAddressTests {
    private func read(_ text: String) -> HubAddress.Outcome {
        HubAddress.read(text, appScheme: "familyhub")
    }

    private func origin(_ text: String) -> HubAddress.Outcome {
        .origin(HubOrigin(text)!)
    }

    @Test(arguments: [
        ("family.example.com", "https://family.example.com"), // a bare host
        ("https://family.example.com", "https://family.example.com"),
        ("HTTPS://Family.Example.COM", "https://family.example.com"), // upper case
        ("  family.example.com \n", "https://family.example.com"), // spaces and newlines around
        ("https://family.example.com/connect", "https://family.example.com"), // a path
        ("family.example.com/", "https://family.example.com"), // a trailing slash
        ("https://family.example.com/a?b=1#c", "https://family.example.com"), // a query and a fragment
        ("https://family.example.com:443", "https://family.example.com"), // :443 dropped
        ("family.example.com:8443", "https://family.example.com:8443"), // another port kept
        ("münchen.example.com", "https://xn--mnchen-3ya.example.com"), // Foundation's punycode
    ])
    func anAddressGivesTheOrigin(text: String, expected: String) {
        #expect(read(text) == origin(expected))
    }

    @Test(arguments: [
        "", "   \n", // blank
        "http://family.example.com", // not https
        "familyhub://open?hub=https%3A%2F%2Ffamily.example.com", // the app's own scheme
        "ftp://family.example.com",
        "192.168.1.10", "https://[::1]", // an IP
        "localhost", "https://family", // a single label
        "https://alice@family.example.com", "alice:secret@family.example.com", // user info
        "family example.com", // a space inside
    ])
    func anythingElseIsRefused(text: String) {
        #expect(read(text) == .refused)
    }

    @Test func aJoinLinkIsALink() {
        let link = "https://family.example.com/join#t=\(String(repeating: "A", count: 43))"
        #expect(read(" \(link) ") == .link(link))
    }
}

/// A device owner check that counts its prompts.
final class CountingVerifier: UserVerifier, @unchecked Sendable {
    private(set) var count = 0
    func verifyUser(reason: String) async throws(PasskeyError) { count += 1 }
}

/// App connect (APPCONNECT.md §4) with the fake sheet: the flow, its failures, and the entry points.
@Suite("App connect")
@MainActor
struct AppConnectTests {
    let fake = FakeHub(conditions: FakeHub.Conditions(appConnect: true), stepUpFresh: true,
                       origin: TestOrigins.other)

    /// An app whose ceremony is the real app authenticator (keys in memory, the prompts counted).
    private struct Rig {
        let app: TestApp
        let sheet: FakeWebSheet
        let scripted: ScriptedHub
        let store: InMemoryAppKeyStore
        let verifier: CountingVerifier
    }

    /// A second hub, the person's real one, for the tests where the sheet is bounced to it.
    let real = FakeHub(conditions: FakeHub.Conditions(appConnect: true), stepUpFresh: true, origin: TestOrigins.main)

    private func rig(_ behavior: FakeWebSheet.Behavior = .approve, sheetHubs: [FakeHub]? = nil) async throws -> Rig {
        guard case .document(let document) = try await fake.discovery() else { throw CancellationError() }
        let store = InMemoryAppKeyStore()
        let verifier = CountingVerifier()
        let authenticator = AppAuthenticator(relyingParty: try .init(discovery: document), store: store,
                                             verifier: verifier)
        let sheet = FakeWebSheet(hubs: sheetHubs ?? [fake], behavior: behavior)
        let scripted = ScriptedHub(fake)
        let app = await TestApp.make([fake], scripted: [scripted], seeded: false,
                                     ceremony: AppKeyCeremony(authenticator: authenticator, chooser: { $0.first }),
                                     webSheet: sheet)
        return Rig(app: app, sheet: sheet, scripted: scripted, store: store, verifier: verifier)
    }

    /// O1 → O1a → O7 for the fake hub, discovery done.
    private func signInStep(_ app: TestApp) async throws -> SignInFlow {
        let onboarding = try #require(app.model.rootOnboarding)
        onboarding.signIn(to: fake.origin)
        guard case .signIn(let flow)? = onboarding.path.last else { throw CancellationError() }
        await flow.start()
        return flow
    }

    nonisolated private static let code = String(repeating: "A", count: 43)
    nonisolated private static let otherState = String(repeating: "B", count: 22)
    nonisolated private static let issuer = "https%3A%2F%2Ffamily.example.com"

    // MARK: The flow

    @Test func anApprovalConnectsWithoutAPromptAndCommitsTheKey() async throws {
        let rig = try await rig()
        let flow = try await signInStep(rig.app)
        #expect(flow.usesSite)
        await flow.connectThroughSite()

        let opened = try #require(rig.sheet.opened.first)
        #expect(opened.path() == "/connect-app")
        #expect(opened.host() == "family.example.com")
        let fragment = opened.fragment ?? ""
        #expect(fragment.wholeMatch(of: /c=[A-Za-z0-9_-]{43}&s=[A-Za-z0-9_-]{22}/) != nil, "\(fragment)")
        #expect(await rig.scripted.calls.filter { ["exchangeAppConnect", "tokenInfo", "registerBegin", "registerFinish"].contains($0) }
            == ["exchangeAppConnect", "tokenInfo", "registerBegin", "registerFinish"])
        #expect(rig.verifier.count == 0, "the app's key is made without a prompt of its own")
        let keys = rig.store.keys(rpID: fake.origin.host)
        #expect(keys.count == 1)
        #expect(keys.first?.isPending == false, "committed after the finish")
        #expect(rig.app.model.hubs.map(\.origin) == [fake.origin])
        #expect(rig.app.model.active?.state == .ready)
        #expect(rig.app.model.rootOnboarding == nil)
    }

    @Test func aRegistrationTheHubRefusesIsDiscarded() async throws {
        let rig = try await rig()
        await rig.scripted.fail("registerFinish", with: HubError(code: .invalid, status: 400))
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(rig.store.keys(rpID: fake.origin.host).isEmpty)
        #expect(rig.app.model.hubs.isEmpty)
        #expect(flow.footnote == .error(HubError(code: .invalid, status: 400)))
    }

    @Test(arguments: [FakeWebSheet.Behavior.cancel, .close])
    func cancellingOrClosingGoesBackQuietly(behavior: FakeWebSheet.Behavior) async throws {
        let rig = try await rig(behavior)
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(flow.footnote == .normal)
        #expect(flow.phase == .ready)
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
        #expect(rig.app.model.hubs.isEmpty)
        #expect(rig.app.presenter.shown.isEmpty)
    }

    @Test(arguments: [
        "familyhub://connect?code=\(code)&state=\(otherState)&iss=\(issuer)", // another attempt's state
        "familyhub://connect?code=short&state=\(otherState)&iss=\(issuer)", // a malformed code
        "familyhub://connect?state=\(otherState)&iss=\(issuer)", // no code
        "https://family.example.com/connect?code=\(code)&state=\(otherState)&iss=\(issuer)", // not the app's scheme
    ])
    func aForeignOrMalformedCallbackIsNeverUsed(callback: String) async throws {
        let rig = try await rig(.answer(try #require(URL(string: callback))))
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(flow.footnote == .startAgain)
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
        #expect(rig.app.model.hubs.isEmpty)
    }

    // MARK: The issuer (R3-01)

    /// The sheet is opened on a hostile hub and bounced to the person's real one, which approves there: the real
    /// hub's code arrives with the real hub as the issuer. Nothing may reach the exchange, at any hub.
    @Test func aCodeFromAnotherHubIsNeverExchanged() async throws {
        let rig = try await rig(.bounce(to: real.origin), sheetHubs: [fake, real])
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(flow.footnote == .startAgain)
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
        #expect(await rig.scripted.calls.contains("registerBegin") == false)
        #expect(rig.store.keys(rpID: fake.origin.host).isEmpty)
        #expect(rig.app.model.hubs.isEmpty)
        #expect(rig.app.ceremony.grants.isEmpty)
    }

    @Test(arguments: [
        nil, // no issuer at all
        "", // an empty one
        "https%3A%2F%2Ffamily.example.com&iss=https%3A%2F%2Ffamily.example.com", // the right one twice
        "https%3A%2F%2Fhub.example.net", // another hub's
        "https%3A%2F%2Ffamily.example.com%2Fconnect-app", // a path
        "family.example.com", // not an origin
        "http%3A%2F%2Ffamily.example.com", // not https
    ] as [String?])
    func aCallbackWithoutTheRightIssuerIsNeverUsed(issuer: String?) async throws {
        let rig = try await rig(.approveWithIssuer(issuer))
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(flow.footnote == .startAgain)
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
        #expect(rig.app.model.hubs.isEmpty)
    }

    @Test func theRightIssuerWorksAsAnyCaseOfTheOrigin() async throws {
        let rig = try await rig(.approveWithIssuer("HTTPS%3A%2F%2FFamily.Example.COM"))
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(await rig.scripted.count("exchangeAppConnect") == 1)
        #expect(rig.app.model.active?.state == .ready)
    }

    @Test func aScannedLinkOfAnotherHubIsNeverExchangedEither() async throws {
        let hostile = FakeHub(conditions: FakeHub.Conditions(appConnect: true), stepUpFresh: true, origin: TestOrigins.second)
        let url = try await hostile.makeLink(.member)
        let sheet = FakeWebSheet(hubs: [hostile, real], behavior: .bounce(to: real.origin))
        let scripted = ScriptedHub(hostile)
        let app = await TestApp.make([hostile], scripted: [scripted], seeded: false, webSheet: sheet)
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let flow = try #require(app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
        await flow.confirmHub()
        #expect(sheet.opened.count == 1)
        #expect(flow.phase == .problem(.startAgain))
        #expect(await scripted.count("exchangeAppConnect") == 0)
        #expect(app.model.hubs.isEmpty)
    }

    @Test func anExpiredOrUsedCodeSaysStartAgain() async throws {
        let rig = try await rig()
        await rig.scripted.fail("exchangeAppConnect", with: HubError(code: .notFound, status: 404))
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(flow.footnote == .startAgain)
        #expect(await rig.scripted.count("registerBegin") == 0)
        #expect(rig.store.keys(rpID: fake.origin.host).isEmpty)
    }

    @Test func aRateLimitedExchangeWaits() async throws {
        let rig = try await rig()
        await rig.scripted.fail("exchangeAppConnect", with: HubError(code: .rateLimited, status: 429, retryAfter: 30))
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(flow.footnote == .rateLimited)
        #expect(flow.blockedUntil != nil)
    }

    @Test func anOfflineExchangeShowsTheOfflineState() async throws {
        let rig = try await rig()
        await rig.scripted.fail("exchangeAppConnect", with: .offline)
        let flow = try await signInStep(rig.app)
        await flow.connectThroughSite()
        #expect(flow.phase == .problem(.offline(.offline)))
    }

    @Test func theFakeCeremonyIsAskedForTheGrantsRegistration() async throws {
        let app = await TestApp.make([fake], seeded: false, webSheet: FakeWebSheet(hubs: [fake]))
        let flow = try await signInStep(app)
        await flow.connectThroughSite()
        #expect(app.ceremony.grants.count == 1)
        #expect(app.ceremony.reasons.isEmpty, "no prompt of its own for the grant's registration")
        #expect(app.model.active?.state == .ready)
    }

    // MARK: Entry points

    @Test func o1SignInPushesTheAddressAndTheAddressPushesO7() async throws {
        let app = await TestApp.make([fake], seeded: false)
        let onboarding = try #require(app.model.rootOnboarding)
        onboarding.enterAddress()
        guard case .address(let address)? = onboarding.path.last else { Issue.record("no O1a"); return }
        #expect(!address.canGoOn)
        address.text = "  Family.Example.com/connect "
        address.goOn()
        guard case .signIn(let flow)? = onboarding.path.last else { Issue.record("no O7"); return }
        #expect(flow.origin == fake.origin)
        #expect(app.model.hubs.isEmpty, "nothing is saved before a sign-in")
    }

    @Test func aRefusedAddressSaysSoAndStays() async throws {
        let app = await TestApp.make([fake], seeded: false)
        let onboarding = try #require(app.model.rootOnboarding)
        onboarding.enterAddress("http://family.example.com")
        guard case .address(let address)? = onboarding.path.last else { Issue.record("no O1a"); return }
        address.goOn()
        #expect(onboarding.path.count == 1)
        #expect(address.problem.map { String(localized: $0) } == String(localized: L.addressRefused))
    }

    @Test func aJoinLinkInTheAddressFieldOpensAsAPaste() async throws {
        let plain = FakeHub(stepUpFresh: true, origin: TestOrigins.main)
        let url = try await plain.makeLink(.member)
        let app = await TestApp.make([plain], seeded: false)
        let onboarding = try #require(app.model.rootOnboarding)
        onboarding.enterAddress(url)
        guard case .address(let address)? = onboarding.path.last else { Issue.record("no O1a"); return }
        address.goOn()
        await app.model.linkTask?.value
        #expect(onboarding.path.last?.linkFlow?.origin == TestOrigins.main)
    }

    @Test func o7OffersTheSiteOnlyWithAppConnectAndNoKey() async throws {
        let noKey = try await signInStep(await TestApp.make([fake], seeded: false))
        #expect(noKey.usesSite)

        let withKey = try await signInStep(await TestApp.make([fake], seeded: false, knownHubs: [fake.origin]))
        #expect(!withKey.usesSite, "a key on this iPhone: «Войти» with Face ID")

        await fake.setConditions(FakeHub.Conditions())
        let older = try await signInStep(await TestApp.make([fake], seeded: false))
        #expect(!older.usesSite, "a hub without app connect keeps «Войти»")
    }

    @Test func theSignedOutActiveHubUsesTheSameRule() async throws {
        let app = await TestApp.make([fake], webSheet: FakeWebSheet(hubs: [fake]))
        let hub = try #require(app.model.active)
        await hub.signOut()
        let flow = SignInFlow(origin: hub.origin, hub: hub, model: app.model)
        #expect(flow.usesSite)
        await flow.connectThroughSite()
        #expect(app.model.active?.state == .ready)
    }

    @Test func aScannedLinkOfAnAppConnectHubOpensTheSheetOnJoinAfterTheAddressIsConfirmed() async throws {
        let url = try await fake.makeLink(.member)
        let sheet = FakeWebSheet(hubs: [fake])
        let app = await TestApp.make([fake], seeded: false, webSheet: sheet)
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let flow = try #require(app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
        #expect(flow.phase == .confirmHub, "a hub not saved here: its address is confirmed first")
        #expect(flow.document?.name == "Family Hub")
        #expect(flow.origin == fake.origin)
        #expect(sheet.opened.isEmpty, "nothing opens before the person says «Продолжить»")
        await flow.confirmHub()
        let opened = try #require(sheet.opened.first)
        #expect(opened.path() == "/join")
        let token = try #require(HubLink(parsing: url, appScheme: "familyhub").token?.value)
        #expect((opened.fragment ?? "").hasPrefix("t=\(token)&c="))
        #expect(app.ceremony.grants.count == 1)
        #expect(app.model.active?.state == .ready)
        #expect(app.model.rootOnboarding == nil)
    }

    @Test func aScannedLinkClosedInTheSheetGoesBack() async throws {
        let url = try await fake.makeLink(.device)
        let app = await TestApp.make([fake], seeded: false, webSheet: FakeWebSheet(hubs: [fake], behavior: .close))
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let flow = try #require(app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
        await flow.confirmHub()
        #expect(app.model.rootOnboarding?.path.isEmpty == true, "back to O1")
        #expect(app.model.hubs.isEmpty)
    }

    @Test func cancellingTheAddressCheckOpensNothing() async throws {
        let url = try await fake.makeLink(.member)
        let sheet = FakeWebSheet(hubs: [fake])
        let app = await TestApp.make([fake], seeded: false, webSheet: sheet)
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let onboarding = try #require(app.model.rootOnboarding)
        let flow = try #require(onboarding.steps.compactMap(\.linkFlow).last)
        #expect(flow.phase == .confirmHub)
        onboarding.drop(.link(flow))
        #expect(onboarding.path.isEmpty, "back to O1")
        #expect(sheet.opened.isEmpty)
        #expect(app.model.hubs.isEmpty)
    }

    @Test func aRetryAfterTheCheckDoesNotAskAgain() async throws {
        let url = try await fake.makeLink(.member)
        let sheet = FakeWebSheet(hubs: [fake], behavior: .approveWithIssuer(nil))
        let app = await TestApp.make([fake], seeded: false, webSheet: sheet)
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let flow = try #require(app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
        await flow.confirmHub()
        #expect(flow.phase == .problem(.startAgain))
        sheet.behavior = .approve
        await flow.start(quiet: true)
        #expect(sheet.opened.count == 2, "the second run opens the sheet at once")
    }

    @Test func aLinkOfASavedHubSkipsTheAddressCheck() async throws {
        let sheet = FakeWebSheet(hubs: [fake])
        let app = await TestApp.make([fake], webSheet: sheet) // seeded: the hub is saved here
        let url = try await fake.makeLink(.member)
        #expect(app.model.hubs.map(\.origin) == [fake.origin])
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        #expect(sheet.opened.count == 1, "no confirmation for a hub this iPhone already has")
        #expect(sheet.opened.first?.path() == "/join")
    }

    @Test func aPastedLinkInTheAddressFieldAsksToo() async throws {
        let url = try await fake.makeLink(.device)
        let sheet = FakeWebSheet(hubs: [fake])
        let app = await TestApp.make([fake], seeded: false, webSheet: sheet)
        let onboarding = try #require(app.model.rootOnboarding)
        onboarding.enterAddress()
        guard case .address(let address)? = onboarding.path.last else { Issue.record("no O1a"); return }
        address.text = url
        address.goOn()
        await app.model.linkTask?.value
        #expect(onboarding.path.last?.linkFlow?.phase == .confirmHub)
        #expect(sheet.opened.isEmpty)
    }

    @Test func aTypedAddressOpensNothingUntilTheButtonIsTapped() async throws {
        let sheet = FakeWebSheet(hubs: [fake])
        let app = await TestApp.make([fake], seeded: false, webSheet: sheet)
        let flow = try await signInStep(app)
        #expect(flow.usesSite)
        #expect(flow.title == "Family Hub", "O7 shows the hub's name and address before «Войти через сайт хаба»")
        #expect(sheet.opened.isEmpty, "typing the address is the confirmation; the sheet waits for the button")
    }

    @Test func aLinkOfAHubWithoutAppConnectKeepsTheNativeScreens() async throws {
        let plain = FakeHub(stepUpFresh: true, origin: TestOrigins.main)
        let url = try await plain.makeLink(.member)
        let sheet = FakeWebSheet(hubs: [plain])
        let app = await TestApp.make([plain], seeded: false, webSheet: sheet)
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let flow = try #require(app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
        #expect(flow.phase == .redeem)
        #expect(sheet.opened.isEmpty)
    }

    @Test func aConnectAppLinkOpensTheAddressPrefilled() async throws {
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(url: try #require(URL(string: "familyhub://open?hub=https%3A%2F%2Ffamily.example.com&kind=connect")))
        guard case .address(let address)? = app.model.rootOnboarding?.path.last else { Issue.record("no O1a"); return }
        #expect(address.text == "https://family.example.com")
        #expect(address.asksToConfirmLink, "the prefilled address screen is the confirmation")
        #expect(app.model.rootOnboarding?.path.count == 1)
        address.text = "family.example.org"
        #expect(!address.asksToConfirmLink, "an address the person typed is their own")
    }

    @Test func aTypedAddressIsNotAConfirmationRequest() async throws {
        let app = await TestApp.make([fake], seeded: false)
        let onboarding = try #require(app.model.rootOnboarding)
        onboarding.enterAddress()
        guard case .address(let address)? = onboarding.path.last else { Issue.record("no O1a"); return }
        address.text = "family.example.com"
        #expect(!address.asksToConfirmLink)
    }

    @Test func aConnectAppLinkOverTheTabsOpensO1WithTheAddress() async throws {
        let app = await TestApp.make([fake])
        #expect(app.model.rootOnboarding == nil)
        app.model.open(url: try #require(URL(string: "familyhub://open?hub=https%3A%2F%2Ffamily.example.com&kind=connect")))
        let onboarding = try #require(app.model.onboarding)
        #expect(onboarding.root == nil, "O1 in a sheet, O1a on top")
        guard case .address(let address)? = onboarding.path.last else { Issue.record("no O1a"); return }
        #expect(address.text == "https://family.example.com")
    }
}
