import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The sign-in glue: begin → ceremony → finish, and the app key's pending state settled by the finish's outcome.
@Suite("Sign-in coordinator")
@MainActor
struct SignInCoordinatorTests {
    let fake: FakeHub
    let hub: ScriptedHub
    let store = InMemoryAppKeyStore()
    let document: DiscoveryDocument
    let authenticator: AppAuthenticator

    init() async throws {
        fake = FakeHub(stepUpFresh: true, origin: TestOrigins.other)
        hub = ScriptedHub(fake)
        guard case .document(let document) = try await fake.discovery() else { throw CancellationError() }
        self.document = document
        authenticator = AppAuthenticator(relyingParty: try .init(discovery: document), store: store,
                                         verifier: PassingVerifier())
    }

    private func ceremony(chooser: @escaping AccountChooser = { $0.first }) -> AppKeyCeremony {
        AppKeyCeremony(authenticator: authenticator, chooser: chooser)
    }

    private func inviteToken() async throws -> HubLink.Token {
        let url = try await fake.makeLink(.member)
        return try #require(HubLink(parsing: url, appScheme: "familyhub").token)
    }

    private var keys: [AppKey] { store.keys(rpID: TestOrigins.other.host) }

    // MARK: Registration

    @Test func aRegistrationTheHubTookIsCommitted() async throws {
        let signedIn = try await SignInCoordinator.register(api: hub, ceremony: ceremony(), token: try await inviteToken().value,
                                                            name: "Carlos", accountName: nil, reason: "r")
        #expect(signedIn.person.name == "Carlos")
        #expect(keys.count == 1)
        #expect(keys.first?.isPending == false)
        #expect(await fake.currentSession() != nil)
    }

    @Test func aRegistrationTheHubRefusedIsDiscarded() async throws {
        let token = try await inviteToken()
        await hub.fail("registerFinish", with: HubError(code: .invalid, status: 400))
        await #expect(throws: HubError.self) {
            _ = try await SignInCoordinator.register(api: hub, ceremony: ceremony(), token: token.value, name: "Carlos",
                                                     accountName: nil, reason: "r")
        }
        #expect(keys.isEmpty)
    }

    @Test(arguments: [HubError.unreachable(), HubError.offline, HubError(code: .internal, status: 500),
                      HubError.badAnswer(status: 200, "no session")])
    func aRegistrationWithoutAnAnswerStaysPending(error: HubError) async throws {
        let token = try await inviteToken()
        await hub.fail("registerFinish", with: error)
        await #expect(throws: HubError.self) {
            _ = try await SignInCoordinator.register(api: hub, ceremony: ceremony(), token: token.value, name: "Carlos",
                                                     accountName: nil, reason: "r")
        }
        #expect(keys.count == 1)
        #expect(keys.first?.isPending == true)
    }

    @Test func aRefusedCeremonySendsNothing() async throws {
        let token = try await inviteToken()
        let failing = FakeCeremony(failure: .cancelled)
        await #expect(throws: PasskeyError.cancelled) {
            _ = try await SignInCoordinator.register(api: hub, ceremony: failing, token: token.value, name: "Carlos",
                                                     accountName: nil, reason: "r")
        }
        #expect(await hub.count("registerFinish") == 0)
    }

    // MARK: Sign-in

    /// Two keys of one person: an older committed one, and a newer one whose registration answer was lost.
    private func committedAndPendingKeys() async throws {
        let options = TestOptions.creation(rpID: TestOrigins.other.host)
        let first = try await authenticator.register(options: options, reason: "r")
        try authenticator.commit(first.key)
        _ = try await authenticator.register(options: options, reason: "r")
        #expect(keys.filter(\.isPending).count == 1)
        #expect(keys.count == 2)
    }

    @Test func aSignInWithAPendingKeyTheHubTookCommitsIt() async throws {
        try await committedAndPendingKeys()
        _ = try await SignInCoordinator.signIn(api: hub, ceremony: ceremony(), reason: "r")
        #expect(keys.count == 1)
        #expect(keys.first?.isPending == false)
    }

    @Test func aPendingKeyTheHubRefusesIsDiscardedAndTheOlderOneSignsIn() async throws {
        try await committedAndPendingKeys()
        let older = try #require(keys.first { !$0.isPending })
        await hub.fail("loginFinish", with: HubError(code: .invalid, status: 400))
        _ = try await SignInCoordinator.signIn(api: hub, ceremony: ceremony(), reason: "r")
        #expect(await hub.count("loginBegin") == 2)
        #expect(keys.map(\.credentialID) == [older.credentialID])
    }

    @Test func aRefusedCommittedKeyIsKeptAndTheErrorPasses() async throws {
        let options = TestOptions.creation(rpID: TestOrigins.other.host)
        let registration = try await authenticator.register(options: options, reason: "r")
        try authenticator.commit(registration.key)
        await hub.fail("loginFinish", with: HubError(code: .invalid, status: 400))
        await #expect(throws: HubError.self) {
            _ = try await SignInCoordinator.signIn(api: hub, ceremony: ceremony(), reason: "r")
        }
        #expect(await hub.count("loginBegin") == 1)
        #expect(keys.count == 1)
    }

    @Test func noKeyForTheHubSignsNothing() async throws {
        await #expect(throws: PasskeyError.noKeyForThisServer) {
            _ = try await SignInCoordinator.signIn(api: hub, ceremony: ceremony(), reason: "r")
        }
        #expect(await hub.count("loginFinish") == 0)
    }

    @Test func severalPeopleAskWhichOne() async throws {
        for (id, name) in [("per_alice", "Alice"), ("per_bob", "Bella")] {
            let registration = try await authenticator.register(
                options: TestOptions.creation(rpID: TestOrigins.other.host, userID: Data(id.utf8), name: name),
                reason: "r")
            try authenticator.commit(registration.key)
        }
        var offered: [String] = []
        let choosing = ceremony { candidates in
            offered = candidates.map(\.userName)
            return candidates.last
        }
        _ = try await SignInCoordinator.signIn(api: hub, ceremony: choosing, reason: "r")
        #expect(offered == ["Alice", "Bella"])

        let cancelling = ceremony { _ in nil }
        await #expect(throws: PasskeyError.cancelled) {
            _ = try await SignInCoordinator.signIn(api: hub, ceremony: cancelling, reason: "r")
        }
    }

    // MARK: Refusals

    @Test func refusalsAreTheHubsFourHundreds() {
        #expect(SignInCoordinator.isRefusal(HubError(code: .invalid, status: 400)))
        #expect(SignInCoordinator.isRefusal(HubError(code: .notFound, status: 404)))
        #expect(SignInCoordinator.isRefusal(HubError(code: .conflict, status: 409)))
        #expect(!SignInCoordinator.isRefusal(HubError(code: .internal, status: 500)))
        #expect(!SignInCoordinator.isRefusal(.unreachable()))
        #expect(!SignInCoordinator.isRefusal(.offline))
    }
}
