import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// A mint on the fake hub: it reaches only a phone that registered `mint`; the phone's approval carries the bundle it
/// made and the envelope, which the hub checks (sealed to the approving phone, signed v2) and the receiver opens.
@Suite("Confirm: a mint on the fake hub")
struct ConfirmMintFakeHubTests {
    @Test func aMintGoesOnlyToAPhoneThatListsMint() async throws {
        let old = try await ConfirmFakeHubTests.phone(features: [ConfirmTrust.feature])
        #expect(await old.hub.askConfirm(.signup) == nil, "no device lists mint: no_devices")
        #expect(await old.hub.askConfirm(.plain) != nil, "plain confirmations still reach it")
    }

    @Test func anApprovalReturnsTheBundleAndTheReceiverGetsTheSameValues() async throws {
        let p = try await ConfirmFakeHubTests.phone(features: [ConfirmTrust.feature, ConfirmMint.feature])
        let id = try #require(await p.hub.askConfirm(.signup))
        let r = try await p.request()
        #expect(r.mint?.values == ["login": "alice@example.com"] && r.receiver?.id == "rcv_mac_1")
        #expect(p.engine.mintFacts(r)?.made == [.init(key: "password", length: 20)])
        let pending = try #require(try await p.hub.pendingConfirms().first)
        #expect(pending.receiver?.name == r.receiver?.name)
        guard case .new = p.engine.status(r) else { Issue.record("a new receiver"); return }

        let record = try #require(p.keyring.record(for: p.entry))
        let provider = p.keyring.provider
        let approval = try p.engine.approve(r, keys: try await p.unlock(), trust: true,
                                            signBundle: { try provider.signBundle(record, $0) })
        #expect(try await p.send(approval.answer, r) == .taken)
        let result = try #require(await p.hub.confirmResult(id: id))
        #expect(result.state == "approved" && result.signed)
        let bundle = try #require(result.bundle)
        let saved = try await p.keyring.openBundle(bundle, record: record, hub: p.hub.origin.string, module: "school",
                                                   account: r.item.account, person: r.item.person, form: "add",
                                                   reason: "test")
        #expect(saved.values["login"] == "alice@example.com" && saved.values["password"]?.utf8.count == 20)
        #expect(saved.bound == ["site": "https://example.com", "alias": "example.com"])
        #expect(result.envelope?.values == saved.values && result.envelope?.bound == saved.bound)
    }

    @Test func theHubRefusesABundleWhereNoneBelongsOrSealedToAnotherPhone() async throws {
        let p = try await ConfirmFakeHubTests.phone(features: [ConfirmTrust.feature, ConfirmMint.feature])
        _ = try #require(await p.hub.askConfirm(.signup))
        let r = try await p.request()
        let record = try #require(p.keyring.record(for: p.entry))
        let provider = p.keyring.provider
        var answer = try p.engine.approve(r, keys: try await p.unlock(), trust: true,
                                          signBundle: { try provider.signBundle(record, $0) }).answer
        let bundle = answer.bundle
        answer.bundle = nil
        await #expect(throws: HubError.self) { try await p.hub.answerConfirmation(r.ref, answer) }
        // A bundle sealed to another key.
        let other = try DeviceBundle(values: ["password": "x"]).seal(
            to: P256.KeyAgreement.PrivateKey().publicKey.x963Representation,
            hub: p.hub.origin.string, module: "school", account: r.item.account, person: r.item.person, form: "add",
            sign: { try provider.signBundle(record, $0) })
        answer.bundle = other
        await #expect(throws: HubError.self) { try await p.hub.answerConfirmation(r.ref, answer) }
        // A denial carries none.
        var deny = p.engine.unsigned(r, .denied)
        deny.bundle = bundle
        await #expect(throws: HubError.self) { try await p.hub.answerConfirmation(r.ref, deny) }
    }

    @Test func aRuleNoValueFitsIsRefusedBeforeFaceID() async throws {
        let p = try await ConfirmFakeHubTests.phone(features: [ConfirmTrust.feature, ConfirmMint.feature])
        let id = try #require(await p.hub.askConfirm(.signupRules))
        let r = try await p.request()
        #expect(p.engine.mintFacts(r) == nil)
        #expect(try await p.send(p.engine.unsigned(r, .failed, reason: .rules), r) == .taken)
        let result = try #require(await p.hub.confirmResult(id: id))
        #expect(result.state == "failed" && result.reason == "rules" && !result.signed && result.bundle == nil)
    }
}
