import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Pairing a receiver in the app (docs/CONTRACT.md "Pairing a receiver"): a form whose field has `pins: receiver`
/// keeps the code it sent; the module's trust confirmation is checked against it (a match, a mismatch that cannot be
/// approved, nothing kept: compare by eye); an approval pins the receiver with one Face ID and no trust step, uses the
/// kept code up and sends a signed decision with no envelope; the pending banner lists the pairing like any other.
@MainActor
@Suite("Pairing a receiver in the app")
struct PairingTests {
    typealias App = ConfirmSheetModelTests.ConfirmApp

    static let opener = TabActionRequest.document("pair")

    /// Alice's app with confirmation keys, the school diary offering "Pair a Mac".
    static func make() async throws -> App {
        let app = try await ConfirmSheetModelTests.make()
        await app.hub.offerPairing()
        return app
    }

    /// The "Pair a Mac" form, read and filled with `code`, then sent.
    static func pair(_ app: App, code: String) async throws -> ModuleFormModel.Outcome {
        let form = ModuleFormModel(moduleID: "school", formID: "pair", opener: opener, actionTitle: "Pair a Mac",
                                   hub: app.active, confirms: app.center, language: "en")
        await form.load()
        #expect(form.fields.first?.scansQR == true && form.fields.first?.pinsReceiver == true)
        form.values["code"] = code
        return await form.submit()
    }

    /// The newest pairing push, tapped.
    static func openLatest(_ app: App) async throws -> ConfirmSheetModel {
        let push = try #require(await app.hub.sentPushes().last { $0.payload.kind == .confirm })
        await app.model.push.openNotification(push.dictionary)
        let sheet = try #require(app.center.sheet)
        #expect(await eventually { sheet.phase != .loading })
        return sheet
    }

    @Test func theCodeSentWithTheFormMakesThePairingAOneTapApproval() async throws {
        let app = try await Self.make()
        let typed = ReceiverCode.grouped(FakeHub.pairingCode).lowercased()
        guard case .done(let result) = try await Self.pair(app, code: typed) else {
            Issue.record("the form was taken")
            return
        }
        #expect(result.toast == "Confirm on your iPhone.")
        #expect(app.center.kept.codes(origin: app.hub.origin, module: "school", now: app.clock.now)
                == [FakeHub.pairingCode])
        // The pending list was read again: the pairing waits in the banner.
        #expect(app.center.pending.first?.title == "Pair macbook-pro?")

        let sheet = try await Self.openLatest(app)
        #expect(sheet.request?.trust?.name == "macbook-pro")
        #expect(sheet.trustCheck == .matches(code: FakeHub.pairingCode))
        #expect(sheet.canApprove && !sheet.isMismatch)
        let before = app.verifier.count
        await sheet.approve()
        #expect(sheet.phase == .done(.paired("macbook-pro")))
        #expect(app.verifier.count == before + 1, "one Face ID, no trust step")
        let done = await app.result(sheet)
        #expect(done?.state == "approved" && done?.signed == true && done?.envelope == nil)
        let pin = try #require(app.center.pins(app.hub.origin).first)
        #expect(pin.name == "macbook-pro" && pin.module == "school" && pin.receiver.hasPrefix("rcv_pair_"))
        #expect(app.center.kept.codes(origin: app.hub.origin, module: "school", now: app.clock.now).isEmpty,
                "the code is used up")
    }

    @Test func aCodeTheModuleRefusesIsNotKept() async throws {
        let app = try await Self.make()
        guard case .stays = try await Self.pair(app, code: "AAAA BBBB CCCC DDDD") else {
            Issue.record("the module refused it")
            return
        }
        #expect(app.center.kept.codes(origin: app.hub.origin, module: "school", now: app.clock.now).isEmpty)
    }

    @Test func aKeyThatIsNotTheEnteredCodeCannotBeApproved() async throws {
        let app = try await Self.make()
        app.center.kept.keep("AAAA BBBB CCCC DDDD", origin: app.hub.origin, module: "school", now: app.clock.now)
        _ = try #require(await app.hub.askPairing())
        let sheet = try await Self.openLatest(app)
        #expect(sheet.isMismatch && sheet.phase == .ready)
        let before = app.verifier.count
        await sheet.approve()
        #expect(sheet.phase == .ready && app.verifier.count == before, "no Face ID, nothing sent")
        #expect(await app.result(sheet)?.state == "open")
        await sheet.deny()
        #expect(sheet.phase == .done(.denied))
        #expect(app.center.pins(app.hub.origin).isEmpty)
        #expect(app.center.kept.codes(origin: app.hub.origin, module: "school", now: app.clock.now).count == 1,
                "a denial keeps what was entered")
    }

    @Test func withNothingKeptThePersonComparesAndMayApprove() async throws {
        let app = try await Self.make()
        _ = try #require(await app.hub.askPairing())
        let sheet = try await Self.openLatest(app)
        #expect(sheet.trustCheck == .compare(fingerprint: ReceiverCode.grouped(FakeHub.pairingCode)))
        await sheet.approve()
        #expect(sheet.phase == .done(.paired("macbook-pro")))
        #expect(app.center.pins(app.hub.origin).count == 1)
    }

    @Test func aPendingPairingOpensFromTheBanner() async throws {
        let app = try await Self.make()
        _ = try #require(await app.hub.askPairing())
        await app.center.refreshPending(app.active)
        let pending = try #require(app.center.pending.first)
        #expect(pending.title == "Pair macbook-pro?")
        await app.center.open(pending, on: app.active, device: app.center.entry(for: app.active)?.deviceID)
        let sheet = try #require(app.center.sheet)
        #expect(sheet.request?.trust != nil && sheet.canApprove)
        await sheet.approve()
        #expect(sheet.phase == .done(.paired("macbook-pro")))
        await app.center.refreshPending(app.active)
        #expect(app.center.pending.isEmpty)
    }

    @Test func theIPhoneRegistersThatItCanApprovePairings() async throws {
        let app = try await Self.make()
        // Only devices that registered `confirm_features: ["trust"]` get a pairing: this one does.
        #expect(await app.hub.askPairing() != nil)
        #expect(PushRegistrar.confirmFeatures == ["trust"])
    }
}
