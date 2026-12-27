import Foundation
import Testing
@testable import HubKit

/// The «all in one» card: decoding, the two calls, and FakeHub answering as the hub does (a step-up only for a change
/// that adds a service, ids that are not on the card refused, a hub without the routes).
@Suite("The bundle")
struct BundleTests {
    let card = """
    {"name":"Family Hub","mcp_url":"https://hub.example.com/mcp/all","saved":true,"modules":[
      {"id":"notes","name":"Notes","icon":"3f9a1c2b7d4e5f60","selected":true,"new":false,"needs_setup":false},
      {"id":"photos","name":"Photos","selected":false,"new":true,"needs_setup":false},
      {"id":"calendar","name":"Calendar","selected":true,"new":false,"needs_setup":true}]}
    """

    func client(answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome) -> (HubClient, RequestLog) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        return (HubClient(origin: origin, csrfHeader: "X-Family-Hub", identity: testIdentity, store: InMemorySessionStore(),
                          personID: nil, configuration: config), log)
    }

    func code(_ body: () async throws -> Void) async -> HubErrorCode? {
        do {
            try await body()
            return nil
        } catch let error as HubError {
            return error.code
        } catch {
            return nil
        }
    }

    // MARK: Decoding

    @Test func theCardDecodes() throws {
        let decoded = try HubJSON.decoder().decode(BundleCard.self, from: Data(card.utf8))
        #expect(decoded.name == "Family Hub")
        #expect(decoded.mcpURL == "https://hub.example.com/mcp/all")
        #expect(decoded.saved)
        #expect(decoded.modules.map(\.id) == ["notes", "photos", "calendar"])
        #expect(decoded.modules[0].icon == "3f9a1c2b7d4e5f60" && decoded.modules[1].icon == nil)
        #expect(decoded.modules[1].new && !decoded.modules[1].selected)
        #expect(decoded.modules[2].needsSetup)
        #expect(decoded.selectedIDs == ["notes", "calendar"])
    }

    @Test func anEmptyCardHasNoModulesAndAMissingListIsEmptyToo() throws {
        let empty = #"{"name":"Family Hub","mcp_url":"https://hub.example.com/mcp/all","saved":false,"modules":[]}"#
        #expect(try HubJSON.decoder().decode(BundleCard.self, from: Data(empty.utf8)).modules.isEmpty)
        let bare = #"{"name":"Family Hub","mcp_url":"https://hub.example.com/mcp/all"}"#
        let decoded = try HubJSON.decoder().decode(BundleCard.self, from: Data(bare.utf8))
        #expect(decoded.modules.isEmpty && !decoded.saved)
    }

    @Test func aConnectionToTheBundleIsRecognised() {
        #expect(ResourceRef(id: "all").isBundle)
        #expect(!ResourceRef(id: "notes").isBundle)
        #expect(BundleCard.resourceID == "all")
    }

    // MARK: The calls

    @Test func theCardIsReadAndWrittenThroughTheAccountRoutes() async throws {
        let (c, log) = client { _, _ in .answer(.json(200, card)) }
        let read = try await c.bundle()
        #expect(read.modules.count == 3)
        let (get, _) = try #require(log.last)
        #expect(get.httpMethod == "GET")
        #expect(get.url?.path == "/api/account/bundle")

        let written = try await c.setBundle(modules: ["notes", "photos"])
        #expect(written == read)
        let (put, body) = try #require(log.last)
        #expect(put.httpMethod == "PUT")
        #expect(put.url?.path == "/api/account/bundle")
        #expect(put.value(forHTTPHeaderField: "X-Family-Hub") == "1")
        #expect(String(decoding: body, as: UTF8.self) == #"{"modules":["notes","photos"]}"#)
        _ = try await c.setBundle(modules: [])
        #expect(String(decoding: try #require(log.last).1, as: UTF8.self) == #"{"modules":[]}"#, "empty unticks all")
    }

    @Test func aHubWithoutTheRoutesAnswersNotFoundAndAStepUpIsItsOwnCode() async {
        let (older, _) = client { _, _ in .answer(.json(404, #"{"error":"not_found","message":"no such route"}"#)) }
        #expect(await code { _ = try await older.bundle() } == .notFound)
        let (strict, _) = client { _, _ in
            .answer(.json(403, #"{"error":"step_up_required","message":"confirm with your passkey first"}"#))
        }
        #expect(await code { _ = try await strict.setBundle(modules: ["notes"]) } == .stepUpRequired)
    }

    // MARK: FakeHub

    @Test func aNeverSavedCardTicksEverythingThatIsSetUp() async throws {
        let hub = FakeHub()
        let card = try await hub.bundle()
        #expect(!card.saved)
        #expect(card.mcpURL.hasSuffix("/mcp/all"))
        #expect(!card.modules.isEmpty)
        #expect(card.modules.allSatisfy { $0.selected && !$0.new })
        #expect(card.modules.map(\.id) == card.modules.map(\.id).sorted())
    }

    @Test func untickingNeedsNoStepUpAndAddingDoes() async throws {
        let hub = FakeHub()
        let start = try await hub.bundle()
        let first = try #require(start.modules.first)
        let without = start.selectedIDs.filter { $0 != first.id }
        let removed = try await hub.setBundle(modules: without)
        #expect(removed.saved)
        #expect(removed.modules.first { $0.id == first.id }?.selected == false)
        // Adding it back is a step-up.
        #expect(await code { _ = try await hub.setBundle(modules: start.selectedIDs) } == .stepUpRequired)
        #expect(try await hub.bundle() == removed, "nothing was saved by the refused write")
        await hub.grantStepUp()
        let added = try await hub.setBundle(modules: start.selectedIDs)
        #expect(added.selectedIDs == start.selectedIDs)
    }

    @Test func savingTheSameTicksChangesNothingAndAsksNothing() async throws {
        let hub = FakeHub()
        let start = try await hub.bundle()
        let again = try await hub.setBundle(modules: start.selectedIDs)
        #expect(again.selectedIDs == start.selectedIDs && again.saved)
    }

    @Test func anIdThatIsNotOnTheCardIsInvalidEvenWithAStepUp() async throws {
        let hub = FakeHub(stepUpFresh: true)
        #expect(await code { _ = try await hub.setBundle(modules: ["ghost"]) } == .invalid)
        #expect(!(try await hub.bundle().saved), "nothing was saved")
    }

    @Test func aServiceThatAppearsLaterIsNewAndUntickedUntilTheyTickItIn() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let all = try await hub.bundle().modules.map(\.id)
        let later = try #require(all.last)
        await hub.stageBundle(ticked: all.filter { $0 != later }, new: [later])
        let card = try await hub.bundle()
        let row = try #require(card.modules.first { $0.id == later })
        #expect(row.new && !row.selected)
        let ticked = try await hub.setBundle(modules: all)
        let after = try #require(ticked.modules.first { $0.id == later })
        #expect(after.selected && !after.new)
    }

    @Test func aHubWithoutTheBundleAnswersNotFound() async throws {
        let hub = FakeHub(conditions: .init(bundle: false))
        #expect(await code { _ = try await hub.bundle() } == .notFound)
        #expect(await code { _ = try await hub.setBundle(modules: []) } == .notFound)
    }

    @Test func aSavedChangeIsAuditedWithWhatWasAddedAndRemoved() async throws {
        let hub = FakeHub(stepUpFresh: true)
        let start = try await hub.bundle()
        let first = try #require(start.modules.first)
        _ = try await hub.setBundle(modules: start.selectedIDs.filter { $0 != first.id })
        _ = try await hub.setBundle(modules: start.selectedIDs.filter { $0 != first.id })
        _ = try await hub.setBundle(modules: start.selectedIDs)
        let entries = try await hub.accountAudit().filter { $0.action == "bundle.update" }
        #expect(entries.count == 2, "a save that changes nothing is not audited")
        #expect(entries.first?.detail["added"] == first.id)
        #expect(entries.last?.detail["removed"] == first.id)
    }

    @Test func theDemoCardHasANewServiceANeedsSetupAndTheBundleConnectionNamesNothing() async throws {
        let hub = FakeHub(scenario: .demo)
        let card = try await hub.bundle()
        #expect(card.saved && card.modules.count >= 10)
        #expect(card.modules.first { $0.id == "weather" }?.new == true)
        #expect(card.modules.first { $0.id == "notes" }?.needsSetup == true)
        await hub.stageConnection(module: BundleCard.resourceID, assistant: "claude")
        let bundleConnections = try await hub.connections().filter { $0.resource.isBundle }
        #expect(bundleConnections.count == 1 && bundleConnections[0].resource.name == nil)
    }
}
