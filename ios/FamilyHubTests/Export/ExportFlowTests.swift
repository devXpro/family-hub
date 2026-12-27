import CryptoKit
import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The export of saved logins to another app in the app (docs/CONTRACT.md "Tabs", the action kind `export`), on
/// FakeHub: logins this iPhone saved (sealed and signed by its software keys) move after one Face ID; the system's
/// Credential Exchange is a recording stand-in.
@MainActor
@Suite("Export in the app")
struct ExportFlowTests {
    typealias App = ConfirmSheetModelTests.ConfirmApp

    /// Records what it was handed instead of showing the system's sheet.
    @MainActor
    final class RecordingExporter: CredentialExporter {
        var cancels = false
        var fails = false
        private(set) var calls: [[ExportCredential]] = []
        func export(_ credentials: [ExportCredential], account: String) async throws {
            if cancels { throw CancellationError() }
            if fails { throw URLError(.cannotConnectToHost) }
            calls.append(credentials)
        }
    }

    /// Alice's app (with keys unless `keys` is false) and two logins this iPhone saved in the diary: `k1`, `k2`.
    private func setUp(keys: Bool = true) async throws -> (App, ModuleTabModel, RecordingExporter) {
        let app = try await ConfirmSheetModelTests.make(keys: keys)
        await app.hub.offerSavedLogins()
        if keys {
            for (n, site) in ["https://a.example.com", "b.example.com"].enumerated() {
                await app.hub.seedSavedLogin(site: site, text: ["site": site, "login": "alice\(n)"],
                                             bundle: try seal(app, password: "secret-\(n)", site: site, n: n))
            }
        }
        let model = ModuleTabModel(moduleID: "school", label: "School", hub: app.active, app: app.model,
                                   language: "en")
        let exporter = RecordingExporter()
        model.exporter = exporter
        return (app, model, exporter)
    }

    private func seal(_ app: App, password: String, site: String, n: Int) throws -> String {
        let entry = try #require(app.center.entry(for: app.active))
        let me = try #require(app.active.me)
        return try #require(try app.model.push.parts.keyring.sealBundle(
            values: ["password": password], bound: ["site": site, "login": "alice\(n)"], entry: entry,
            hub: app.hub.origin.string, module: "school", account: me.account.id, person: me.person.id, form: "add"))
    }

    @Test func theChecklistMovesTheTickedLoginsAfterOneFaceID() async throws {
        let (app, model, exporter) = try await setUp()
        model.startExport("login", title: "Move to 1Password…", opener: .document("export"))
        let list = try #require(model.exportList)
        #expect(await eventually { list.phase == .ready })
        #expect(list.items.map(\.id) == ["k1", "k2"] && list.items.map(\.title) == ["a.example.com", "b.example.com"])
        list.toggleAll()
        #expect(list.allTicked)
        let before = app.verifier.count
        await model.moveTicked(list.tickedIDs)
        #expect(app.verifier.count == before + 1, "one Face ID for both")
        let moved = try #require(exporter.calls.first)
        #expect(moved.map(\.password) == ["secret-0", "secret-1"])
        #expect(moved.map(\.username) == ["alice0", "alice1"])
        #expect(moved.map { $0.urls.map(\.absoluteString) } == [["https://a.example.com"], ["https://b.example.com"]])
        #expect(model.exportList == nil && model.exportNotice == nil)
        model.exportSheetClosed()
        #expect(app.model.toast?.text == "Moved 2 logins")
    }

    @Test func aRowsActionMovesItsOwnLoginAtOnce() async throws {
        let (app, model, exporter) = try await setUp()
        // The tab's model holds the app weakly: the test keeps it.
        defer { withExtendedLifetime(app) {} }
        model.run(.export("login"), title: "Move to 1Password",
                  opener: TabActionRequest(section: "logins", row: "k2", action: "export"))
        #expect(model.exportList == nil, "no checklist")
        #expect(await eventually { !exporter.calls.isEmpty })
        #expect(exporter.calls.first?.map(\.password) == ["secret-1"])
    }

    @Test func aCancelledFaceIDKeepsTheChecklistAndMovesNothing() async throws {
        let (app, model, exporter) = try await setUp()
        model.startExport("login", title: "Move", opener: .document("export"))
        let list = try #require(model.exportList)
        #expect(await eventually { list.phase == .ready })
        list.toggle("k1")
        app.verifier.cancel(true)
        await model.moveTicked(list.tickedIDs)
        #expect(exporter.calls.isEmpty)
        #expect(model.exportList === list && list.phase == .ready && model.exportNotice == nil)
    }

    @Test func aCancelledSystemSheetMovesNothingAndSaysNothing() async throws {
        let (app, model, exporter) = try await setUp()
        // The tab's model holds the app weakly: the test keeps it.
        defer { withExtendedLifetime(app) {} }
        exporter.cancels = true
        model.startExport("login", title: "Move", opener: .document("export"))
        let list = try #require(model.exportList)
        #expect(await eventually { list.phase == .ready })
        list.toggle("k1")
        await model.moveTicked(list.tickedIDs)
        #expect(model.exportList === list && list.phase == .ready && model.exportNotice == nil)
    }

    @Test func aFailedExportSaysSo() async throws {
        let (app, model, exporter) = try await setUp()
        // The tab's model holds the app weakly: the test keeps it.
        defer { withExtendedLifetime(app) {} }
        exporter.fails = true
        model.startExport("login", title: "Move", opener: TabActionRequest(section: "logins", row: "k1", action: "x"))
        #expect(await eventually { model.exportNotice != nil })
        #expect(model.exportNotice?.message == String(localized: L.Export.failed))
    }

    @Test func withoutKeysNothingIsAskedAndTheReasonShows() async throws {
        let (app, model, exporter) = try await setUp(keys: false)
        model.startExport("login", title: "Move", opener: TabActionRequest(section: "logins", row: "k1", action: "x"))
        #expect(await eventually { model.exportNotice != nil })
        #expect(model.exportNotice?.message == String(localized: L.Export.noKeys))
        #expect(exporter.calls.isEmpty && app.verifier.count == 0)
    }

    @Test func aLoginSealedElsewhereIsLeftOutAndTheRestMoves() async throws {
        let (app, model, exporter) = try await setUp()
        // A bundle sealed to a key none of Alice's iPhones holds: the hub drops it and counts it.
        let stranger = P256.KeyAgreement.PrivateKey()
        let signer = P256.Signing.PrivateKey()
        let foreign = try DeviceBundle(values: ["password": "x"], bound: ["site": "https://c.example.com"])
            .seal(to: stranger.publicKey.x963Representation, hub: app.hub.origin.string, module: "school",
                  account: "acc", person: "per", form: "add", sign: { try signer.signature(for: $0).rawRepresentation })
        await app.hub.seedSavedLogin(site: "https://c.example.com", text: ["site": "https://c.example.com"],
                                     bundle: foreign)
        model.startExport("login", title: "Move", opener: .document("export"))
        let list = try #require(model.exportList)
        #expect(await eventually { list.phase == .ready })
        list.toggleAll()
        #expect(list.ticked.count == 3)
        await model.moveTicked(list.tickedIDs)
        #expect(exporter.calls.first?.count == 2)
        model.exportSheetClosed()
        let notice = try #require(model.exportNotice)
        #expect(notice.title == "Moved 2 logins")
        #expect(notice.message?.contains("Left out by the hub: 1") == true)
    }

    @Test func theChecklistTicksAtMostFifty() {
        let list = ExportChecklistModel(title: "Move", opener: .document("export"), export: "login")
        list.loaded(TabExportList(export: FakeHub.exportMapping,
                                  items: (1...60).map { TabExportListItem(id: "r\($0)", title: "t\($0)") }))
        list.toggleAll()
        #expect(list.ticked.count == TabExportRequest.maxIDs && list.allTicked)
        list.toggle("r60")
        #expect(!list.isTicked("r60"), "no 51st")
        list.toggleAll()
        #expect(list.ticked.isEmpty)
    }

    @Test func theNoticeListsEachSkippedLoginWithItsReason() {
        var outcome = ExportOutcome(moved: 0, skipped: [.init(title: "a.example", reason: .otherPhone)], dropped: 0)
        #expect(outcome.notice.title == "Nothing to move")
        #expect(outcome.notice.message?.contains("a.example — On another iPhone") == true)
        outcome = ExportOutcome(moved: 1)
        #expect(outcome.notice == ExportNotice(title: "Moved 1 login", message: nil))
        // Nothing came back at all (the rows are gone): a message, never a checkmark toast.
        #expect(ExportOutcome().notice.message == "None of these logins can be moved from this iPhone.")
    }

    @Test func aLoginSavedOnAnAndroidPhoneIsOnAnotherDevice() {
        let outcome = ExportOutcome(moved: 0, skipped: [.init(title: "a.example", reason: .otherPhone),
                                                         .init(title: "b.example", reason: .otherDevice)], dropped: 0)
        #expect(outcome.notice.message?.contains("a.example — On another iPhone") == true)
        #expect(outcome.notice.message?.contains("b.example — On another device") == true)
    }
}
