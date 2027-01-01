import Foundation
@testable import HubKit
import Testing

/// The uneven hub of the film (`FakePace`, `stageFilm`).
struct FakeHubUnevenTests {
    @Test func everyCallHasItsOwnDelayAndKeepsIt() {
        let pace = FakePace()
        let family = ["account", "me", "tunnel", "passkeys", "sessions", "discovery"].map(pace.delay)
        #expect(Set(family).count == family.count, "no two parts of the Family screen arrive together")
        #expect(pace.delay("bundle") == FakePace().delay("bundle"))
        #expect(FakePace(scale: 2).delay("bundle") == pace.delay("bundle") * 2)
        for call in ["bundle", "moduleStatus:school", "moduleIcon:hello", "anythingElse"] {
            #expect(pace.delay(call) >= .milliseconds(80) && pace.delay(call) <= .milliseconds(1100), "\(call)")
        }
    }

    @Test func theTraceHearsEveryCallAndItsAnswer() async throws {
        let heard = Heard()
        let hub = FakeHub()
        await hub.setTrace { call, starts in heard.add("\(starts ? "call" : "answer") \(call)") }
        _ = try await hub.me()
        _ = try? await hub.moduleStatus(id: "school")
        #expect(heard.all == ["call me", "answer me", "call moduleStatus:school", "answer moduleStatus:school"])
    }

    @Test func theChangedFamilyHasOtherTasksAnotherCardAndOneMoreService() async throws {
        let before = FakeHub(), after = FakeHub()
        for (hub, changed) in [(before, false), (after, true)] {
            await hub.offerPeoplePages()
            await hub.stageFilm(changed: changed)
        }
        let old = try await before.tab(moduleID: "school", language: "en")
        let new = try await after.tab(moduleID: "school", language: "en")
        #expect(old.attention != nil && new.attention != nil && old.attention != new.attention)
        #expect(old.sections != new.sections)
        #expect(try await after.account().modules.count == before.account().modules.count + 1)
    }

    @Test func aRowOfTheLongSectionOpensItsForm() async throws {
        let hub = FakeHub()
        await hub.offerSectionForms()
        let wall = try #require(try await hub.tab(moduleID: "school", language: "en").sections.first)
        #expect(wall.id == "wall" && wall.rows.count > (wall.preview ?? 0))
        let form = try await hub.form(moduleID: "school", formID: "note", language: "en",
                                      opener: TabActionRequest(section: "wall", row: "w3", action: "edit"))
        #expect(form.fields.first { $0.key == "text" }?.value == "Photo day")
    }

    private final class Heard: @unchecked Sendable {
        private let lock = NSLock()
        private var lines: [String] = []
        func add(_ line: String) { lock.withLock { lines.append(line) } }
        var all: [String] { lock.withLock { lines } }
    }
}
