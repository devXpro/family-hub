import Foundation
import Testing
@testable import HubKit

/// Who may use a module (per-person access): the owner's `access` on an account's modules, the `PUT` that changes it,
/// and FakeHub answering it as the hub does.
@Suite("Module access")
struct ModuleAccessTests {
    func module(_ extra: String) -> String {
        """
        {"id":"school","name":"School","description":"","enabled":true,"configured":true,"healthy":true\(extra)}
        """
    }

    func decode(_ extra: String) throws -> AccountModule {
        try HubJSON.decoder().decode(AccountModule.self, from: Data(module(extra).utf8))
    }

    // MARK: Decoding

    @Test func aModuleWithoutAccessHasNone() throws {
        #expect(try decode("").access == nil)
        #expect(try decode(#","access":null"#).access == nil)
    }

    @Test func theTwoModesDecode() throws {
        #expect(try decode(#","access":{"mode":"all"}"#).access == .all)
        let selected = try decode(#","access":{"mode":"selected","people":["per_bob","per_dana"]}"#).access
        #expect(selected == .selected(["per_bob", "per_dana"]))
        #expect(try decode(#","access":{"mode":"selected"}"#).access == .selected([]), "nobody but the owner")
        #expect(try decode(#","access":{"mode":"all","people":["per_bob"]}"#).access == .all, "people mean nothing for all")
    }

    @Test func anAccessThisAppCannotReadIsNoneAndNeverFailsTheAccount() throws {
        #expect(try decode(#","access":{"mode":"owner_only"}"#).access == nil, "an unknown mode")
        #expect(try decode(#","access":{"mode":"selected","people":"per_bob"}"#).access == nil, "a bad shape")
        #expect(try decode(#","access":"all""#).access == nil)
        let account = try HubJSON.decoder().decode(Account.self, from: Data("""
        {"id":"acc_a","name":"F","members":[],"invites":[],"leaving":[],
         "modules":[\(module(#","access":{"mode":"later"}"#)),\(module(#","access":{"mode":"all"}"#).replacingOccurrences(of: "school", with: "photos"))]}
        """.utf8))
        #expect(account.modules.map(\.access) == [nil, .all])
    }

    @Test func theMemberwiseInitHasNoAccessByDefault() {
        let m = AccountModule(id: "a", name: "A", description: "", enabled: true, configured: true, healthy: true,
                              mcpURL: "")
        #expect(m.access == nil)
    }

    // MARK: The request

    @Test func theRequestPutsTheModeAndOnlySelectedSendsPeople() async throws {
        let store = InMemorySessionStore()
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return .answer(.json(200, #"{"mode":"selected","people":["per_bob"]}"#))
        }
        try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                     expiresAt: Date().addingTimeInterval(3600)))
        let hub = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                            personID: "per_a", configuration: config)

        let stored = try await hub.setModuleAccess(id: "school", access: .selected(["per_bob"]))
        #expect(stored == .selected(["per_bob"]))
        let (r, body) = try #require(log.last)
        #expect(r.httpMethod == "PUT")
        #expect(r.url?.path == "/api/account/modules/school/access")
        #expect(r.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(r.value(forHTTPHeaderField: "Authorization") == "Session \(tokenA)")
        #expect(String(decoding: body, as: UTF8.self) == #"{"mode":"selected","people":["per_bob"]}"#)

        _ = try await hub.setModuleAccess(id: "a/b", access: .selected([]))
        let (empty, emptyBody) = try #require(log.last)
        #expect(empty.url?.absoluteString.hasSuffix("/api/account/modules/a%2Fb/access") == true)
        #expect(String(decoding: emptyBody, as: UTF8.self) == #"{"mode":"selected","people":[]}"#, "nobody is sent")

        // `all` carries no people, even when the value was built with some.
        _ = try await hub.setModuleAccess(id: "school", access: ModuleAccess(mode: .all, people: ["per_bob"]))
        let (_, allBody) = try #require(log.last)
        #expect(String(decoding: allBody, as: UTF8.self) == #"{"mode":"all"}"#)
    }

    @Test func theHubsRefusalsComeThroughAsTheirCodes() async throws {
        for (status, code, expected) in [(400, "invalid", HubErrorCode.invalid), (403, "forbidden", .forbidden),
                                         (404, "not_found", .notFound), (429, "rate_limited", .rateLimited)] {
            let store = InMemorySessionStore()
            let (origin, config) = StubURLProtocol.register { _, _ in
                .answer(.json(status, #"{"error":"\#(code)","message":"no"}"#))
            }
            try store.save(StoredSession(origin: origin, personID: "per_a", sessionID: "ses_a", token: tokenA,
                                         expiresAt: Date().addingTimeInterval(3600)))
            let hub = HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: store,
                                personID: "per_a", configuration: config)
            let err = await #expect(throws: HubError.self) { try await hub.setModuleAccess(id: "school", access: .all) }
            #expect(err?.code == expected, "\(code)")
        }
    }

    // MARK: FakeHub

    @Test func theOwnerReadsAccessAndAMemberDoesNot() async throws {
        let owner = try await FakeHub().account().modules
        #expect(owner.map(\.access) == [.all, .selected(["per_bob"])])
        let member = try await FakeHub(scenario: .member).account().modules
        #expect(member.allSatisfy { $0.access == nil })
    }

    @Test func thePutStoresAndAnswersLikeTheHub() async throws {
        let hub = FakeHub(stepUpFresh: true)
        // The owner's id is dropped, duplicates too, and the list is sorted.
        let stored = try await hub.setModuleAccess(id: "school", access: .selected(["per_bob", "per_alice", "per_bob"]))
        #expect(stored == .selected(["per_bob"]))
        #expect(try await hub.account().modules.first { $0.id == "school" }?.access == .selected(["per_bob"]))
        #expect(await hub.receivedAccessChanges() == ["school:selected:per_bob"])

        let everyone = try await hub.setModuleAccess(id: "school", access: .all)
        #expect(everyone == .all)
        #expect(try await hub.account().modules.first { $0.id == "school" }?.access == .all)
        #expect(await hub.receivedAccessChanges().last == "school:all:")
    }

    @Test func thePutRefusesWhatTheHubRefuses() async throws {
        let hub = FakeHub()
        #expect(await code { _ = try await hub.setModuleAccess(id: "school", access: .all) } == .stepUpRequired)
        await hub.grantStepUp()
        #expect(await code { _ = try await hub.setModuleAccess(id: "school", access: .selected(["per_marek"])) }
            == .invalid, "a person of another family")
        #expect(await code { _ = try await hub.setModuleAccess(id: "nope", access: .all) } == .notFound)
        #expect(await code { _ = try await hub.setModuleAccess(id: "hello", access: .all) } == .notFound, "not visible")
        #expect(await hub.receivedAccessChanges().isEmpty, "nothing was stored")
        let member = FakeHub(scenario: .member, stepUpFresh: true)
        #expect(await code { _ = try await member.setModuleAccess(id: "school", access: .all) } == .forbidden)
    }

    @Test func leavingSomeoneOutRevokesTheirConnectionsAndTheModuleLeavesTheirList() async throws {
        let owner = FakeHub(stepUpFresh: true)
        #expect(try await owner.connections().contains { $0.person.id == "per_bob" && $0.resource.id == "school" })
        _ = try await owner.setModuleAccess(id: "school", access: .selected([]))
        #expect(try await owner.connections().contains { $0.person.id == "per_bob" && $0.resource.id == "school" }
            == false)
        #expect(try await owner.connections().contains { $0.person.id == "per_alice" && $0.resource.id == "school" },
                "the owner's own stay")
        #expect(try await owner.accountAudit().first?.action == "module.access")
    }
}
