import Foundation
import HubKit
import Observation
import Testing
@testable import FamilyHub

/// «Screen = one frame» for the confirmations: the banner is there with the launch's first frame, one whose time is up
/// goes by itself, and a request this iPhone refuses never looks like one that waits for a yes.
@MainActor
@Suite("Confirmations: one frame")
struct ConfirmOneFrameTests {
    /// Every phase the sheet was drawn in: one per turn of the main actor.
    @MainActor
    private final class Phases {
        private(set) var seen: [ConfirmSheetModel.Phase] = []

        func watch(_ sheet: ConfirmSheetModel) {
            seen.append(sheet.phase)
            arm(sheet)
        }

        private func arm(_ sheet: ConfirmSheetModel) {
            withObservationTracking { _ = sheet.phase } onChange: {
                Task { @MainActor in self.watch(sheet) }
            }
        }
    }

    @Test(arguments: [FakeHub.FakeConfirmKind.signupRules, .plain])
    func aRefusedRequestGoesFromLoadingToItsOutcome(kind: FakeHub.FakeConfirmKind) async throws {
        let app = try await ConfirmSheetModelTests.make()
        let id = try #require(await app.hub.askConfirm(kind, lifetime: 120))
        let push = try #require(await app.hub.sentPushes().last { $0.payload.id == id })
        await app.model.push.openNotification(push.dictionary)
        let sheet = try #require(app.center.sheet)
        let phases = Phases()
        phases.watch(sheet)
        if kind == .plain {
            #expect(await eventually { phases.seen.last == .ready })
            #expect(phases.seen == [.loading, .ready] || phases.seen == [.ready])
        } else {
            #expect(await eventually { phases.seen.last == .done(.failed(.rules)) })
            #expect(!phases.seen.contains(.ready) && !phases.seen.contains(.working))
        }
    }

    /// «Try Again» keeps the words on screen until there is an answer; the button spins.
    @Test func tryingAgainKeepsTheProblemUntilTheAnswer() async throws {
        let app = try await ConfirmSheetModelTests.make()
        let device = try #require(app.center.entry(for: app.active)?.deviceID)
        await app.center.open(PushConfirmRef(origin: app.hub.origin, id: "ntf_0000000000000000", device: device, cap: "nothing",
                                       module: "school"))
        let sheet = try #require(app.center.sheet)
        #expect(await eventually { sheet.phase == .problem(.loadFailed) })
        let phases = Phases()
        phases.watch(sheet)
        await sheet.load()
        await Task.yield()
        #expect(phases.seen.allSatisfy { $0 == .problem(.loadFailed) })
    }

    /// The trust step stays, with its pressed button spinning, while its answer is on its way.
    @Test func theTrustStepStaysWhileItWorks() async throws {
        let app = try await ConfirmSheetModelTests.make()
        let sheet = try await app.ask(.login)
        #expect(!sheet.onTrustStep)
        await sheet.approve()
        #expect(sheet.onTrustStep)
        app.verifier.whileAsking {
            await MainActor.run { #expect(sheet.phase == .working && sheet.onTrustStep) }
        }
        await sheet.trust()
        #expect(sheet.phase == .done(.sent("Mac (Paseo)")))
    }

    // MARK: The banner

    @Test func whatWaitsAtLaunchIsThereWithTheFirstFrame() async throws {
        let app = try await ConfirmSheetModelTests.make()
        _ = try #require(await app.hub.askConfirm(.plain, lifetime: 120))
        // A launch: a new model on the same saved hub.
        let model = AppModel(env: app.model.env)
        model.restartFromSavedHubs()
        let hub = try #require(model.active)
        await hub.connect()
        #expect(hub.state == .ready && !hub.isOpening)
        #expect(model.push.confirms.pending.count == 1 && model.push.confirms.pendingOrigin == hub.origin)
    }

    @Test func oneWhoseTimeIsUpIsNotDrawn() async throws {
        let app = try await ConfirmSheetModelTests.make()
        _ = try #require(await app.hub.askConfirm(.plain, lifetime: 1))
        await app.center.refreshPending(app.active)
        #expect(app.center.pending.count == 1)
        app.clock.advance(2)
        // No read: it goes when its time is up.
        #expect(await eventually { app.center.pending.isEmpty })
    }

    /// The poll asks each time whether the app is in front (bug 4 of the audit: it asked once, when it began).
    @Test func thePollGoesOnWhenTheAppComesToTheFront() async {
        var isFront = false
        var reads = 0
        let poll = Task { await pace(every: .milliseconds(10), isFront: { isFront }) { reads += 1 } }
        try? await Task.sleep(for: .milliseconds(80))
        #expect(reads == 0)
        isFront = true
        #expect(await eventually { reads > 0 })
        poll.cancel()
    }
}
