import Foundation
import Testing
@testable import HubKit

/// "Delete my account" (`self_delete` on the account, `DELETE /api/me`): the wire, the client and FakeHub's rules.
@Suite("Self-deletion")
struct SelfDeleteTests {
    private func account(_ extra: String) throws -> Account {
        try HubJSON.decoder().decode(Account.self, from: Data("""
        {"id":"acc_a","name":"The Example Family","members":[],"invites":[],"leaving":[],"modules":[]\(extra)}
        """.utf8))
    }

    @Test func theThreeWordsDecodeAndAbsentMeansNotOffered() throws {
        #expect(try account("").selfDelete == nil)
        #expect(try account(#","self_delete":"allowed""#).selfDelete == .allowed)
        #expect(try account(#","self_delete":"last_owner""#).selfDelete == .lastOwner)
        #expect(try account(#","self_delete":"superadmin""#).selfDelete == .superadmin)
    }

    @Test func aWordThisAppDoesNotKnowIsNotOfferedAndNeverFailsTheAccount() throws {
        #expect(try account(#","self_delete":"later""#).selfDelete == nil)
        #expect(try account(#","self_delete":true"#).selfDelete == nil)
        #expect(try account(#","self_delete":null"#).selfDelete == nil)
    }

    @Test func theWordSurvivesTheSnapshotRoundTrip() throws {
        let a = Account(id: "a", name: "F", members: [], invites: [], modules: [], leaving: [], selfDelete: .lastOwner)
        let again = try HubJSON.decoder().decode(Account.self, from: HubJSON.encoder().encode(a))
        #expect(again == a)
        let plain = Account(id: "a", name: "F", members: [], invites: [], modules: [], leaving: [])
        #expect(String(decoding: try HubJSON.encoder().encode(plain), as: UTF8.self).contains("self_delete") == false)
    }

    // MARK: The client

    @Test func theRequestIsADeleteOfMeWithTheNameAndTheSessionIsForgotten() async throws {
        let store = InMemorySessionStore()
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return .answer(.noContent)
        }
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                          personID: "per_a", configuration: config)
        try await c.deleteMe(confirm: "Bella")
        let (r, body) = try #require(log.last)
        #expect(r.httpMethod == "DELETE")
        #expect(r.url?.path == "/api/me")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(r.value(forHTTPHeaderField: "Authorization") == "Session \(tokenA)")
        #expect(String(decoding: body, as: UTF8.self) == #"{"confirm":"Bella"}"#)
        #expect(await c.currentSession() == nil, "the hub ended it")
        #expect(try store.session(origin: origin, personID: "per_a") == nil, "and the stored token is gone")
    }

    @Test func theRefusalsAreTheirOwnCodes() async throws {
        for (wire, expected) in [("last_owner", HubErrorCode.lastOwner), ("superadmin", .superadmin)] {
            let store = InMemorySessionStore()
            let (origin, config) = StubURLProtocol.register { _, _ in
                .answer(.json(409, #"{"error":"\#(wire)","message":"no"}"#))
            }
            try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                         expiresAt: Date().addingTimeInterval(3600)))
            let c = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                              personID: "per_a", configuration: config)
            let err = await #expect(throws: HubError.self) { try await c.deleteMe(confirm: "Bella") }
            #expect(err?.code == expected)
            #expect(err?.status == 409)
            #expect(await c.currentSession() != nil, "a refusal keeps the session")
        }
    }

    @Test func theRefusalsHaveTheWebsWords() {
        #expect(HubError(code: .lastOwner).text.key == "error.last_owner")
        #expect(HubError(code: .lastOwner).text.english == "You're the family's last owner. Delete the family instead.")
        #expect(HubError(code: .superadmin).text.english == "The hub administrator's account can't be deleted here.")
        #expect(HubErrorCode(wire: "last_owner").wire == "last_owner")
    }

    // MARK: FakeHub

    @Test func theFakeHubFollowsTheGatekeepersRules() async throws {
        for (scenario, expected) in [(FakeHub.Scenario.leaveMember, SelfDelete.allowed), (.leaveOwner, .allowed),
                                     (.leaveLastOwner, .lastOwner), (.leaveSuperadmin, .superadmin),
                                     (.default, .superadmin), (.member, .allowed), (.demo, .allowed)] {
            let hub = FakeHub(scenario: scenario)
            #expect(try await hub.account().selfDelete == expected, "\(scenario)")
        }
        let older = FakeHub(scenario: .leaveMember, conditions: .init(selfDelete: false))
        #expect(try await older.account().selfDelete == nil)
        #expect(await code { try await older.deleteMe(confirm: "Bella") } == .notFound, "the route is not there")
    }

    @Test func aMemberLeavesAfterAStepUpAndIsGoneWithTheirThings() async throws {
        let hub = FakeHub(scenario: .leaveMember)
        #expect(await code { try await hub.deleteMe(confirm: "Bella") } == .stepUpRequired)
        await hub.grantStepUp()
        #expect(await code { try await hub.deleteMe(confirm: "Alice") } == .invalid, "only their own name")
        #expect(await code { try await hub.deleteMe(confirm: "Our Family") } == .invalid)
        try await hub.deleteMe(confirm: "Bella")
        #expect(await hub.currentSession() == nil)
        // The family stays: another person of it reads it.
        let bob = FakeHub(scenario: .leaveOwner, stepUpFresh: true)
        try await bob.deleteMe(confirm: "Bob")
        #expect(await code { _ = try await bob.account() } == .noSession)
    }

    @Test func theRefusalsComeBeforeTheStepUp() async throws {
        let last = FakeHub(scenario: .leaveLastOwner)
        #expect(await code { try await last.deleteMe(confirm: "Morgan") } == .lastOwner)
        let admin = FakeHub(scenario: .leaveSuperadmin)
        #expect(await code { try await admin.deleteMe(confirm: "Alice") } == .superadmin)
        let race = FakeHub(scenario: .leaveMember, conditions: .init(selfDeleteRefusal: .lastOwner))
        #expect(await code { try await race.deleteMe(confirm: "Bella") } == .lastOwner)
        #expect(try await race.account().members.contains { $0.name == "Bella" }, "nothing was deleted")
    }
}
