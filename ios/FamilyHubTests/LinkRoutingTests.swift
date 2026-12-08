import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Links from every entry point (IA §3.1) and the flows they start (O2b–O7), on FakeHub.
@Suite("Links and onboarding")
@MainActor
struct LinkRoutingTests {
    let fake = FakeHub(stepUpFresh: true, origin: TestOrigins.builtIn)

    /// The link flow on screen, after the link's work finished.
    private func openFlow(_ app: TestApp) async throws -> LinkFlow {
        await app.model.linkTask?.value
        return try #require(app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
    }

    private func link(_ url: String) throws -> HubLink {
        try HubLink(parsing: url, appScheme: "familyhub")
    }

    // MARK: Entry points

    @Test func aUniversalLinkOfABuiltInDomainOpensItsFlow() async throws {
        let url = try await fake.makeLink(.member)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(url: try #require(URL(string: url)))
        let flow = try await openFlow(app)
        #expect(flow.origin == TestOrigins.builtIn)
        #expect(flow.phase == .redeem)
    }

    @Test func aTokenLinkOfAnyOtherHostHandedToTheAppIsRefused() async throws {
        let other = FakeHub(stepUpFresh: true, origin: TestOrigins.other)
        let url = try await other.makeLink(.member)
        let app = await TestApp.make([other], seeded: false)
        app.model.open(url: try #require(URL(string: url)))
        #expect(app.model.linkTask == nil)
        #expect(app.model.currentOnboarding?.path.isEmpty == true)
    }

    @Test func anAppLinkNeverCarriesAToken() async throws {
        let app = await TestApp.make([fake], seeded: false)
        let url = try #require(URL(string: "familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=invite&t=\(String(repeating: "A", count: 43))"))
        app.model.open(url: url)
        #expect(app.model.currentOnboarding?.path == [.paste(hub: TestOrigins.builtIn, kind: .invite)])
    }

    @Test func anAppLinkWithoutKindSwitchesToASavedHub() async throws {
        let second = FakeHub(scenario: .member, origin: TestOrigins.second)
        let app = await TestApp.make([fake, second])
        #expect(app.model.active?.origin == TestOrigins.builtIn)
        app.model.open(url: try #require(URL(string: "familyhub://open?hub=https://demo.example.net")))
        await app.model.linkTask?.value
        #expect(app.model.active?.origin == TestOrigins.second)
        #expect(app.model.onboarding == nil)
    }

    @Test func anAppLinkOfAnUnknownHubAsksForThePaste() async throws {
        let app = await TestApp.make([fake])
        app.model.open(url: try #require(URL(string: "familyhub://open?hub=https://family.example.com")))
        #expect(app.model.onboarding?.root == .paste(hub: TestOrigins.other, kind: nil))
    }

    // MARK: Paste (O1, O2b)

    @Test func aPasteOfTheNamedHubOpensItsFlowAndClearsTheClipboardOnceUsed() async throws {
        let url = try await fake.makeLink(.member)
        let app = await TestApp.make([fake], seeded: false)
        #expect(app.model.paste(url, expected: TestOrigins.builtIn) == nil)
        let flow = try await openFlow(app)
        #expect(app.pasteboard.cleared == 0)
        flow.name = "Carlos"
        await flow.createPasskey()
        #expect(app.pasteboard.cleared == 1)
    }

    @Test func aPasteOfAnotherHubIsRefused() async throws {
        let url = try await fake.makeLink(.member)
        let app = await TestApp.make([fake], seeded: false)
        let words = app.model.paste(url, expected: TestOrigins.other)
        #expect(words.map { String(localized: $0) } == String(localized: L.pasteOtherHub(TestOrigins.builtIn.string)))
        #expect(app.model.linkTask == nil)
    }

    @Test(arguments: ["hello", "familyhub://open?hub=https://hub.example.org&kind=invite",
                      "http://hub.example.org/join#t=\(String(repeating: "A", count: 43))",
                      "https://hub.example.org/setup#t=\(String(repeating: "A", count: 43))"])
    func aPasteThatIsNotAJoinLinkIsRefused(text: String) async throws {
        let app = await TestApp.make([fake], seeded: false)
        #expect(app.model.paste(text, expected: nil).map { String(localized: $0) } == String(localized: L.pasteNotLink))
    }

    @Test func aScannedSetupLinkGoesToSafariUnparsed() {
        let text = "https://hub.example.org/setup#t=\(String(repeating: "B", count: 43))"
        #expect(LinkInput.read(text, appScheme: "familyhub", expected: nil) == .setup(URL(string: text)!))
        #expect(LinkInput.read("nonsense", appScheme: "familyhub", expected: nil) == .notLink)
    }

    // MARK: O3–O6

    @Test func anInviteJoinsSavesTheHubAndMakesItActive() async throws {
        let url = try await fake.makeLink(.member)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        #expect(flow.steps == [.welcome, .name, .passkey, .done])
        #expect(flow.name == "Carlos")
        flow.goOn()
        flow.name = "  "
        #expect(!flow.canGoOn)
        flow.name = "Carlos R."
        flow.goOn()
        #expect(flow.step == .passkey)
        await flow.createPasskey()
        #expect(flow.step == .done)
        #expect(app.model.hubs.map(\.personName) == ["Carlos R."])
        #expect(app.model.active?.state == .ready)
        #expect(app.model.rootOnboarding != nil, "the done step stays until «Открыть сервисы»")
        await flow.finish()
        #expect(app.model.rootOnboarding == nil)
        #expect(app.model.tab == .services)
    }

    @Test func anOwnerInviteAsksForTheFamilysName() async throws {
        let url = try await fake.makeLink(.owner)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        #expect(flow.steps == [.welcome, .name, .family, .passkey, .done])
        #expect(flow.familyName == "Rivera")
        flow.familyName = "The Riveras"
        await flow.createPasskey()
        #expect(app.model.hubs.first?.name == "The Riveras")
    }

    @Test func aDeviceLinkSignsInAsItsPerson() async throws {
        let url = try await fake.makeLink(.device)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        #expect(flow.steps == [.welcome, .passkey, .done])
        await flow.createPasskey()
        #expect(app.model.hubs.first?.personID == "per_alice")
    }

    @Test func aDeviceLinkForThePersonAlreadyHereSaysSo() async throws {
        let url = try await fake.makeLink(.device)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        app.ceremony.failure = .alreadyRegistered
        await flow.createPasskey()
        #expect(app.presenter.shown == [String(localized: L.samePerson("Алиса"))])
        #expect(app.model.currentOnboarding?.path.isEmpty == true)
    }

    @Test func aRecoveryShowsTheNoticeOnceAfterDone() async throws {
        let url = try await fake.makeLink(.recovery)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        #expect(flow.info?.issuedBy == "Алиса")
        await flow.createPasskey()
        #expect(app.presenter.shown.isEmpty, "not over the done step")
        await flow.finish()
        #expect(app.presenter.shown == [String(localized: L.recoveryNoticeTitle)])
        #expect(app.model.active?.me?.recoveryNotice == nil)
        #expect(try await fake.me().recoveryNotice == nil, "acknowledged on the hub")
    }

    @Test func aDeadLinkSaysSo() async throws {
        let url = try await fake.makeLink(.setup)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        #expect(flow.phase == .problem(.dead(nil)))
    }

    @Test func aCancelledPasskeyStaysOnTheStep() async throws {
        let url = try await fake.makeLink(.member)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        app.ceremony.failure = .cancelled
        await flow.createPasskey()
        #expect(flow.note == .cancelled)
        #expect(app.model.hubs.isEmpty)
    }

    @Test(arguments: [
        (FakeHub.Conditions(discovery: .missing), "too old"),
        (FakeHub.Conditions(discovery: .apiLevel(2)), "app too old"),
        (FakeHub.Conditions(discovery: .nativeSessionsOff), "not allowed"),
        (FakeHub.Conditions(offline: true), "offline"),
    ])
    func discoveryStopsTheLinkBeforeTheToken(conditions: FakeHub.Conditions, name: String) async throws {
        let url = try await fake.makeLink(.member)
        await fake.setConditions(conditions)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try link(url), pastedChangeCount: nil)
        let flow = try await openFlow(app)
        guard case .problem(let problem) = flow.phase else {
            Issue.record("\(name): \(flow.phase)")
            return
        }
        switch problem {
        case .verdict, .offline: break
        default: Issue.record("\(name): \(problem)")
        }
        #expect(flow.info == nil)
    }

    @Test func aLinkOfAHubSignedInHereAsksFirst() async throws {
        let app = await TestApp.make([fake])
        let url = try await fake.makeLink(.member)
        // makeLink signed the fake hub out; sign in again so this iPhone is signed in there.
        _ = try await fake.loginFinish(credential: Data())
        app.presenter.confirms = false
        app.model.open(try link(url), pastedChangeCount: nil)
        await app.model.linkTask?.value
        #expect(app.presenter.shown == [String(localized: L.replaceTitle(TestOrigins.builtIn.string, "Алиса"))])
        #expect(app.model.onboarding == nil, "no: the flow closes")
        #expect(await fake.currentSession() != nil, "and nobody was signed out")
    }

    // MARK: Hubs (S1, S3, F1)

    @Test func switchingAndRemovingHubs() async throws {
        let second = FakeHub(scenario: .member, origin: TestOrigins.second)
        let app = await TestApp.make([fake, second])
        let model = app.model
        #expect(model.hubs.map(\.origin) == [TestOrigins.builtIn, TestOrigins.second])
        await model.activate(model.hubs[1])
        #expect(model.active?.origin == TestOrigins.second)
        #expect(model.active?.state == .ready)
        await model.remove(try #require(model.hubs.first { $0.origin == TestOrigins.second }))
        #expect(model.active?.origin == TestOrigins.builtIn)
        #expect(await second.currentSession() == nil, "signed out there")
        await model.remove(try #require(model.hubs.first))
        #expect(model.hubs.isEmpty)
        #expect(model.active == nil)
        #expect(model.rootOnboarding != nil, "back to O1")
    }

    @Test func signingOutKeepsTheHubForTheNextSignIn() async throws {
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        await hub.signOut()
        #expect(hub.state == .signedOut(expired: false))
        #expect(app.model.hubs.count == 1)
        #expect(await app.model.hasSession(app.model.hubs[0]) == false)

        let flow = SignInFlow(origin: hub.origin, hub: hub, model: app.model)
        await flow.signIn()
        #expect(hub.state == .ready)
        #expect(await app.model.hasSession(app.model.hubs[0]))
    }

    @Test(arguments: [(PasskeyError.cancelled, SignInFlow.Footnote.cancelled),
                      (PasskeyError.noKeyForThisServer, .noKey),
                      (PasskeyError.userVerificationFailed, .failed)])
    func signInFootnotes(error: PasskeyError, footnote: SignInFlow.Footnote) async throws {
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        await hub.signOut()
        app.ceremony.failure = error
        let flow = SignInFlow(origin: hub.origin, hub: hub, model: app.model)
        await flow.signIn()
        #expect(flow.footnote == footnote)
    }

    @Test func aHubTooOldStopsTheSavedHub() async throws {
        let app = await TestApp.make([fake])
        await fake.setConditions(FakeHub.Conditions(discovery: .missing))
        let hub = try #require(app.model.active)
        await hub.connect()
        #expect(hub.state == .blocked(.hubTooOld(nil)))
    }

    @Test func signInFromWelcomeSavesTheHub() async throws {
        let app = await TestApp.make([fake], seeded: false)
        let onboarding = try #require(app.model.rootOnboarding)
        onboarding.signIn(to: TestOrigins.builtIn)
        guard case .signIn(let flow)? = onboarding.path.last else {
            Issue.record("no sign-in step")
            return
        }
        await flow.start()
        await flow.signIn()
        #expect(app.model.hubs.count == 1)
        #expect(app.model.rootOnboarding == nil)
        #expect(app.model.active?.state == .ready)
    }
}
