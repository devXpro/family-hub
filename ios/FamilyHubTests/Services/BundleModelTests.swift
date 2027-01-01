import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The «all in one» card on the Services model: what it reads, when it shows, how a switch writes (the row waits for
/// the hub, adding asks for Face ID, a cancel changes nothing), the duplicates notice and the bundle's connections.
@Suite("Services: the bundle")
@MainActor
struct BundleModelTests {
    private func ready(_ scenario: FakeHub.Scenario = .default, conditions: FakeHub.Conditions = .init(),
                       scripted: Bool = false) async throws -> (TestApp, ServicesModel, FakeHub, ScriptedHub?) {
        let fake = FakeHub(scenario: scenario, conditions: conditions, stepUpFresh: true, origin: TestOrigins.main)
        let script = scripted ? ScriptedHub(fake) : nil
        let app = await TestApp.make([fake], scripted: script.map { [$0] } ?? [])
        let hub = try #require(app.model.active)
        let model = ServicesModel(hub: hub, app: app.model)
        await model.load()
        return (app, model, fake, script)
    }

    @Test func theCardIsReadWithTheServicesAndShowsFromTwoServices() async throws {
        let (_, model, _, _) = try await ready()
        let bundle = try #require(model.bundle)
        #expect(bundle.mcpURL.hasSuffix("/mcp/all"))
        #expect(model.bundleCard != nil)
        // The rows follow the Services list's order.
        #expect(model.bundleModules.map(\.id) == model.cards.map(\.id).filter { id in bundle.modules.contains { $0.id == id } })
        let card = try #require(model.bundleServiceCard)
        #expect(card.isBundle && card.name == "Family Hub" && card.mcpURL == bundle.mcpURL)
    }

    @Test func aHubWithoutTheBundleShowsNoCardAndIsNotAskedAgain() async throws {
        let (_, model, _, script) = try await ready(conditions: .init(bundle: false), scripted: true)
        #expect(model.bundle == nil && model.bundleCard == nil)
        await model.load()
        await model.load()
        #expect(await script?.count("bundle") == 1)
        await model.load(force: true)
        #expect(await script?.count("bundle") == 2, "a pull asks for everything: the hub may have been updated")
    }

    @Test func aCardWithOneServiceIsNotShown() async throws {
        let (_, model, fake, _) = try await ready()
        try await fake.setModuleEnabled(id: "photos", enabled: false)
        await model.load(force: true)
        #expect(model.bundle?.modules.count == 1 && model.bundleCard == nil)
    }

    @Test func untickingWritesAtOnceAndAsksNothing() async throws {
        let (app, model, fake, _) = try await ready()
        await fake.expireStepUp()
        await model.setBundle("photos", on: false)
        #expect(model.bundle?.modules.first { $0.id == "photos" }?.selected == false)
        #expect(try await fake.bundle().selectedIDs == ["school"])
        #expect(app.ceremony.count == 0)
        #expect(model.error == nil && model.bundlePending.isEmpty)
    }

    @Test func tickingInAsksForFaceIDWithTheServicesNameThenWrites() async throws {
        let (app, model, fake, _) = try await ready()
        await model.setBundle("photos", on: false)
        await fake.expireStepUp()
        await model.setBundle("photos", on: true)
        #expect(model.bundle?.modules.first { $0.id == "photos" }?.selected == true)
        #expect(try await fake.bundle().selectedIDs == ["photos", "school"])
        #expect(app.ceremony.count == 1)
        let name = try #require(model.card("photos")).name
        #expect(app.ceremony.reasons.first?.contains(name) == true, "\(app.ceremony.reasons)")
    }

    @Test func aSwitchStartsFromWhatTheHubHasNow() async throws {
        let (_, model, fake, _) = try await ready()
        #expect(model.bundle?.selectedIDs == ["photos", "school"])
        // Taken out on the web; this iPhone still shows it.
        _ = try await fake.setBundle(modules: ["school"])
        model.hub.data.forget(.bundle)
        await model.setBundle("school", on: false)
        #expect(try await fake.bundle().selectedIDs.isEmpty, "the service taken out elsewhere stays out")
        #expect(model.bundle?.selectedIDs.isEmpty == true)
    }

    @Test func aSwitchThatCannotReadTheCardWritesNothing() async throws {
        let (_, model, fake, script) = try await ready(scripted: true)
        model.hub.data.forget(.bundle)
        await script?.fail("bundle", with: HubError(code: .other("busy"), status: 503))
        await model.setBundle("school", on: false)
        #expect(await script?.count("setBundle") == 0)
        #expect(try await fake.bundle().selectedIDs == ["photos", "school"])
        #expect(model.error != nil && model.bundlePending.isEmpty)
    }

    @Test func aCancelledFaceIDChangesNothingAndSaysNothing() async throws {
        let (app, model, fake, _) = try await ready()
        await model.setBundle("photos", on: false)
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        await model.setBundle("photos", on: true)
        #expect(model.bundle?.modules.first { $0.id == "photos" }?.selected == false)
        #expect(try await fake.bundle().selectedIDs == ["school"])
        #expect(model.error == nil && model.bundlePending.isEmpty)
    }

    @Test func theRowWaitsForTheHubAndKeepsItsOldValueMeanwhile() async throws {
        let (_, model, _, script) = try await ready(scripted: true)
        let script2 = try #require(script)
        await script2.hold("setBundle")
        let write = Task { await model.setBundle("photos", on: false) }
        for _ in 0..<100 where await script2.waitingAtGate("setBundle") == 0 { try await Task.sleep(for: .milliseconds(20)) }
        #expect(model.bundlePending == ["photos"])
        #expect(model.bundle?.modules.first { $0.id == "photos" }?.selected == true, "not changed before the hub answers")
        await script2.release("setBundle")
        await write.value
        #expect(model.bundlePending.isEmpty)
        #expect(model.bundle?.modules.first { $0.id == "photos" }?.selected == false)
    }

    @Test func twoQuickSwitchesWriteOneAfterTheOtherAndKeepBoth() async throws {
        let (_, model, fake, script) = try await ready(scripted: true)
        let held = try #require(script)
        await held.hold("setBundle")
        let first = Task { await model.setBundle("photos", on: false) }
        for _ in 0..<100 where await held.waitingAtGate("setBundle") == 0 { try await Task.sleep(for: .milliseconds(20)) }
        let second = Task { await model.setBundle("school", on: false) }
        try await Task.sleep(for: .milliseconds(100))
        #expect(model.bundlePending == ["photos", "school"])
        await held.release("setBundle")
        await first.value
        await second.value
        #expect(try await fake.bundle().selectedIDs.isEmpty)
        #expect(model.bundle?.selectedIDs.isEmpty == true)
        #expect(await held.count("setBundle") == 2)
    }

    @Test func aRefusedWriteShowsTheErrorAndReadsTheCardAgain() async throws {
        let (_, model, fake, script) = try await ready(scripted: true)
        let scripted = try #require(script)
        await scripted.fail("setBundle", with: HubError(code: .invalid, status: 400, message: "a service is not on the card"))
        try await fake.setModuleEnabled(id: "photos", enabled: false)
        await model.setBundle("school", on: false)
        #expect(model.error != nil)
        #expect(model.bundle?.modules.map(\.id) == ["school"], "the card was read again")
    }

    @Test func theDuplicatesAreTheTickedServicesTheViewerAlsoConnectedOnTheirOwn() async throws {
        let (_, model, fake, _) = try await ready()
        let school = try #require(model.card("school")).name
        let photos = try #require(model.card("photos")).name
        // Alice has her own connections to both; Bob's connection to the school does not count.
        #expect(model.bundleDuplicates == [photos, school].sorted { a, b in
            (model.cards.firstIndex { $0.name == a } ?? 0) < (model.cards.firstIndex { $0.name == b } ?? 0)
        }, "in the order of the list")
        await model.setBundle("school", on: false)
        #expect(model.bundleDuplicates == [photos], "unticked: nothing doubles")
        await fake.stageNoSeparateConnections()
        await model.load(force: true)
        #expect(model.bundleDuplicates.isEmpty, "no connection of their own: nothing doubles")
    }

    @Test func aConnectionToTheBundleIsTheBundlesAndNotAServices() async throws {
        let (_, model, fake, _) = try await ready()
        await fake.stageConnection(module: BundleCard.resourceID, assistant: "claude")
        await model.load(force: true)
        let card = try #require(model.bundleServiceCard)
        #expect(model.connections(of: card)?.count == 1)
        #expect(model.connectSummary(card) == .some(["Claude"]))
        #expect(model.cards.allSatisfy { model.connections(of: $0)?.allSatisfy { !$0.resource.isBundle } == true })
        #expect(model.bundleDuplicates.contains("Claude") == false)
    }

    @Test func aConnectionWithoutAnOwnerNameHasNoLeadingSeparator() {
        let when = Date(timeIntervalSince1970: 1_800_000_000)
        func connection(_ name: String) -> Connection {
            Connection(id: "grt_1", resource: ResourceRef(id: BundleCard.resourceID), assistant: "chatgpt",
                       clientName: "ChatGPT", person: PersonRef(id: "per_bob", name: name), createdAt: when,
                       lastUsedAt: when)
        }
        let anonymous = ConnectionRow.subtitle(connection(""), showsOwner: true)
        #expect(!anonymous.hasPrefix(" ·") && !anonymous.hasPrefix("·") && !anonymous.isEmpty)
        let named = ConnectionRow.subtitle(connection("Bob"), showsOwner: true)
        #expect(named.hasPrefix("Bob · "))
        #expect(ConnectionRow.subtitle(connection("Bob"), showsOwner: false) == anonymous)
    }
}
