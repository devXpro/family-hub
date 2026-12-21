import Foundation
@testable import HubKit
import Testing

/// What a module cannot do to the person with confirmations (SR1 L3, L5): pose under another module's name, or break
/// through Focus without end. The module's label carries its id; the person's switch silences its pushes; only the
/// first few of an hour are time-sensitive.
@Suite("Confirm: the module's label and the person's switch")
struct ConfirmQuietTests {
    @Test func theLabelEndsWithTheModulesIdOnce() {
        #expect(ConfirmRequest.moduleLabel("Vault", module: "vault") == "Vault · vault")
        #expect(ConfirmRequest.moduleLabel("Vault · vault", module: "vault") == "Vault · vault", "a hub that adds it")
        #expect(ConfirmRequest.moduleLabel("Vault · vault", module: "evil") == "Vault · vault · evil")
        #expect(ConfirmRequest.moduleLabel(nil, module: "vault") == "vault")
        #expect(ConfirmRequest.moduleLabel("  ", module: "vault") == "vault")
        #expect(ConfirmRequest.moduleLabel("vault", module: "vault") == "vault")
    }

    /// The pairing's compact view, in the sheet of the module's own form, names it by its name alone.
    @Test func theDisplayNameIsTheNameWithoutTheId() {
        #expect(ConfirmRequest.moduleDisplayName("Passwords", module: "passwords") == "Passwords")
        #expect(ConfirmRequest.moduleDisplayName("Passwords · passwords", module: "passwords") == "Passwords")
        #expect(ConfirmRequest.moduleDisplayName("Vault · vault", module: "evil") == "Vault · vault", "another id stays")
        #expect(ConfirmRequest.moduleDisplayName(" Vault ", module: "vault") == "Vault")
        #expect(ConfirmRequest.moduleDisplayName(nil, module: "vault") == "vault")
        #expect(ConfirmRequest.moduleDisplayName("  ", module: "vault") == "vault")
    }

    @Test func aConfirmSwitchDecodesAndIsOnUntilSet() throws {
        let s = try HubJSON.decoder().decode(NotifySettings.self, from: Data("""
            {"push":true,"modules":[{"id":"vault","name":"Vault · vault","kinds":["confirm"],"confirm":false},
             {"id":"notes","name":"Notes","kinds":["alert","confirm"]}]}
            """.utf8))
        #expect(s.modules[0].declares(.confirm) && !s.modules[0].confirm)
        #expect(s.modules[1].declares(.confirm) && s.modules[1].confirm, "a switch never set is on")
    }

    @Test func switchedOffAConfirmationStillWaitsButIsNotPushed() async throws {
        let p = try await ConfirmFakeHubTests.phone()
        let school = try #require(try await p.hub.notifySettings().modules.first { $0.id == "school" })
        #expect(school.kinds == [.alert, .call, .confirm] && school.confirm)

        try await p.hub.setNotify(moduleID: "school", alert: nil, call: nil, confirm: false)
        #expect(try await p.hub.notifySettings().modules.first { $0.id == "school" }?.confirm == false)
        let quiet = try #require(await p.hub.askConfirm(.plain))
        #expect(await p.hub.sentPushes().isEmpty, "no push")
        #expect(try await p.hub.pendingConfirms().map(\.id) == [quiet], "still in the list")

        try await p.hub.setNotify(moduleID: "school", alert: nil, call: nil, confirm: true)
        let loud = try #require(await p.hub.askConfirm(.plain))
        #expect(await p.hub.sentPushes().map(\.payload.id) == [loud])
        #expect(await code { try await p.hub.setNotify(moduleID: "photos", alert: nil, call: nil, confirm: false) }
                == .invalid, "photos sends no confirmations")
    }

    @Test func onlyTheFirstThreeOfAnHourBreakThroughFocus() async throws {
        let p = try await ConfirmFakeHubTests.phone()
        var urgent: [Bool] = []
        for _ in 0..<4 {
            let id = try #require(await p.hub.askConfirm(.plain))
            try await p.hub.denyConfirm(id: id)
            urgent.append(try #require(await p.hub.sentPushes().last { $0.payload.id == id }).payload.urgent)
        }
        #expect(urgent == [true, true, true, false])
        p.clock.advance(3601)
        let later = try #require(await p.hub.askConfirm(.plain))
        #expect(try #require(await p.hub.sentPushes().last { $0.payload.id == later }).payload.urgent)
    }

    private func code(_ body: () async throws -> Void) async -> HubErrorCode? {
        do {
            try await body()
            return nil
        } catch let e as HubError {
            return e.code
        } catch {
            return nil
        }
    }
}
