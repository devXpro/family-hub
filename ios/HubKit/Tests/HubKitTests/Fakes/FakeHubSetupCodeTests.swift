import Foundation
import Testing
@testable import HubKit

/// FakeHub's setup codes: the linked-device sample, the hub's refusal of a code's key, and `has_setup`.
@Suite("FakeHub: setup codes")
struct FakeHubSetupCodeTests {
    @Test func theAccountSaysWhichModulesHaveASetup() async throws {
        let hub = FakeHub(scenario: .personal)
        let modules = try await hub.account().modules
        #expect(modules.map(\.hasSetup) == modules.map { _ in true })
        await hub.offerSetupCode()
        let linked = try #require(try await hub.account().modules.first { $0.id == "linked" })
        #expect(linked.hasSetup == true && linked.isPersonal && linked.enabled)
    }

    @Test func thePhoneStepMovesOnToTheCodeAndOnlyAReadLinks() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerSetupCode(.never)
        let first = try await hub.setup(moduleID: "linked")
        #expect(first.step == "phone" && first.codes.isEmpty && !first.configured)
        let pair = try await hub.putSetup(moduleID: "linked", values: ["phone": "+48 600 000 000"])
        #expect(pair.step == "pair")
        #expect(pair.codes == ["pairing": FakeData.linkedCode])
        // Reads never link it with `.never`, and a PUT with no values is no read: it changes nothing.
        for _ in 0..<3 { #expect(try await hub.setup(moduleID: "linked").step == "pair") }
        let empty = try await hub.putSetup(moduleID: "linked", values: [:])
        #expect(empty.step == "pair" && !empty.configured)
        #expect(await hub.receivedSetupPuts() == ["linked:phone", "linked:"])
    }

    @Test func noCodeWhileTheModuleIsOffForTheViewer() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerSetupCode(.never)
        _ = try await hub.putSetup(moduleID: "linked", values: ["phone": "1"])
        try await hub.setModuleEnabled(id: "linked", enabled: false)
        let off = try await hub.setup(moduleID: "linked")
        #expect(off.step == "pair" && off.codes.isEmpty, "the sign-out read stays, without the code")
    }

    @Test func theWaitingStepsReadsCanFail() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerSetupCode(.afterReads(1))
        _ = try await hub.putSetup(moduleID: "linked", values: ["phone": "1"])
        await hub.failCodeStepReads(true)
        do {
            _ = try await hub.setup(moduleID: "linked")
            Issue.record("the read fails")
        } catch let e as HubError {
            #expect(e.status == 502 && e.code == .upstream)
        }
        await hub.failCodeStepReads(false)
        #expect(try await hub.setup(moduleID: "linked").configured, "a failed read does not count")
    }

    @Test func readsLinkItWithAfterReads() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerSetupCode(.afterReads(2))
        _ = try await hub.putSetup(moduleID: "linked", values: ["phone": "1"])
        #expect(try await hub.setup(moduleID: "linked").step == "pair")
        #expect(try await hub.setup(moduleID: "linked").configured)
    }

    @Test func aCodesKeyIsRefusedAndASignOutSendsTheOthers() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerSetupCode(.never)
        _ = try await hub.putSetup(moduleID: "linked", values: ["phone": "1"])
        #expect(await code { _ = try await hub.putSetup(moduleID: "linked", values: ["pairing": "K7QM-2X9P"]) } == .invalid)
        #expect(await code { _ = try await hub.putSetup(moduleID: "linked", values: ["phone": "", "pairing": ""]) } == .invalid)
        let state = try await hub.setup(moduleID: "linked")
        let cleared = try await hub.putSetup(moduleID: "linked", values: state.clearValues)
        #expect(cleared.step == "phone" && !cleared.configured)
    }

    @Test func theWaitingStepsReadsCanBeLimited() async throws {
        let hub = FakeHub(stepUpFresh: true)
        await hub.offerSetupCode(.never)
        _ = try await hub.putSetup(moduleID: "linked", values: ["phone": "1"])
        await hub.limitCodeStepReads(1, retryAfter: 7)
        #expect(try await hub.setup(moduleID: "linked").step == "pair")
        do {
            _ = try await hub.setup(moduleID: "linked")
            Issue.record("a second read is refused")
        } catch let e as HubError {
            #expect(e.code == .rateLimited && e.status == 429 && e.retryAfter == 7)
        }
        await hub.limitCodeStepReads(nil)
        #expect(try await hub.setup(moduleID: "linked").step == "pair")
    }
}
