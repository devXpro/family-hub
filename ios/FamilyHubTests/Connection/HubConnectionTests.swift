import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Waits (briefly) until `condition` holds.
@MainActor
func eventually(_ condition: @MainActor () -> Bool) async -> Bool {
    for _ in 0..<200 {
        if condition() { return true }
        try? await Task.sleep(for: .milliseconds(10))
    }
    return condition()
}

/// Counts probes and answers from a script.
@MainActor
final class Probe {
    private(set) var count = 0
    var answers: [Bool]

    init(_ answers: [Bool]) { self.answers = answers }

    func run() -> Bool {
        count += 1
        return answers.isEmpty ? true : answers.removeFirst()
    }
}

@MainActor
@Suite("Hub connection (G2, G3)")
struct HubConnectionTests {
    func connection(_ probe: Probe) -> HubConnection {
        let connection = HubConnection(delays: [.milliseconds(5), .milliseconds(5)], steady: .milliseconds(5))
        connection.probe = { probe.run() }
        return connection
    }

    @Test func theScheduleIsTwoFiveTenThenThirty() {
        let seconds = (0..<6).map { RetrySchedule.delay(attempt: $0) }
        #expect(seconds == [.seconds(2), .seconds(5), .seconds(10), .seconds(30), .seconds(30), .seconds(30)])
    }

    @Test func aHubThatDoesNotAnswerIsRetriedUntilItDoes() async {
        let probe = Probe([false, false, true])
        let connection = connection(probe)
        var recoveries = 0
        connection.onRecovery = { recoveries += 1 }
        connection.failed(.unreachable())
        #expect(connection.problem == .hubUnreachable)
        #expect(await eventually { connection.problem == nil })
        #expect(probe.count == 3)
        #expect(connection.recoveries == 1 && recoveries == 1)
    }

    @Test func noNetworkIsTheDeviceNotTheHub() {
        let connection = connection(Probe([]))
        connection.failed(.offline)
        #expect(connection.problem == .deviceOffline)
    }

    @Test func otherErrorsAreNotAConnectionProblem() {
        let connection = connection(Probe([]))
        connection.failed(HubError(code: .internal, status: 500))
        connection.failed(HubError(code: .forbidden, status: 403))
        #expect(connection.problem == nil)
    }

    @Test func withoutNetworkNothingIsProbedUntilTheNetworkReturns() async {
        let probe = Probe([])
        let connection = connection(probe)
        connection.networkChanged(online: false)
        #expect(connection.problem == .deviceOffline)
        try? await Task.sleep(for: .milliseconds(60))
        #expect(probe.count == 0)
        connection.networkChanged(online: true)
        #expect(await eventually { connection.problem == nil })
        #expect(probe.count == 1, "at once, not after a delay")
    }

    @Test func anAnswerFromAnyCallEndsTheProblem() {
        let connection = connection(Probe([false, false, false, false, false, false, false, false]))
        connection.failed(.unreachable())
        connection.succeeded()
        #expect(connection.problem == nil)
        #expect(connection.recoveries == 1)
    }

    @Test func aRetryAtOnceDoesNotWaitForTheSchedule() async {
        let probe = Probe([])
        let connection = HubConnection(delays: [.seconds(60)], steady: .seconds(60))
        connection.probe = { probe.run() }
        connection.failed(.unreachable())
        connection.retryNow()
        #expect(await eventually { connection.problem == nil })
        #expect(probe.count == 1)
    }

    @Test func theNetworkMonitorFlagFollowsWhatItIsTold() {
        let network = NetworkMonitor()
        #expect(network.isOnline)
        network.set(online: false)
        #expect(!network.isOnline)
    }
}

@MainActor
@Suite("The active hub and its connection")
struct ActiveHubConnectionTests {
    @Test func aFailedCallRaisesTheBannerAndAnAnswerClearsIt() async throws {
        let app = try await FamilyApp.make()
        #expect(app.hub.connection.problem == nil)
        await app.fake.setConditions(.init(unreachable: true))
        await #expect(throws: HubError.self) { try await app.hub.call { try await $0.account() } }
        #expect(app.hub.connection.problem == .hubUnreachable)
        await app.fake.setConditions(.init())
        let epoch = app.hub.refreshEpoch
        app.hub.connection.retryNow()
        #expect(await eventually { app.hub.connection.problem == nil })
        #expect(app.hub.refreshEpoch > epoch, "the screens read again")
    }

    @Test func noNetworkRaisesTheDeviceBanner() async throws {
        let app = try await FamilyApp.make()
        await app.fake.setConditions(.init(offline: true))
        _ = try? await app.hub.call { try await $0.account() }
        #expect(app.hub.connection.problem == .deviceOffline)
    }

    @Test func comingBackToTheForegroundReadsEverythingAgain() async throws {
        let app = try await FamilyApp.make()
        let epoch = app.hub.refreshEpoch
        await app.hub.sceneBecameActive()
        #expect(app.hub.refreshEpoch == epoch + 1)
    }

    @Test func aLongTimeAwayReadsDiscoveryAgain() async throws {
        let app = try await FamilyApp.make()
        await app.fake.setConditions(.init(discovery: .missing))
        await app.hub.sceneBecameActive(awayFor: .seconds(60))
        #expect(app.hub.state == .ready, "a short time away does not ask")
        await app.hub.sceneBecameActive(awayFor: ActiveHub.revalidateAfter)
        guard case .blocked(.hubTooOld) = app.hub.state else {
            Issue.record("expected hub too old, got \(app.hub.state)")
            return
        }
    }

    @Test func aQuietRetryKeepsTheOfflineScreenUntilThereIsAnAnswer() async throws {
        let app = try await FamilyApp.make()
        await app.fake.setConditions(.init(unreachable: true))
        await app.hub.connect()
        guard case .unreachable = app.hub.state else {
            Issue.record("expected unreachable, got \(app.hub.state)")
            return
        }
        await app.hub.connect(quiet: true)
        guard case .unreachable = app.hub.state else {
            Issue.record("a quiet retry must not flash the spinner, got \(app.hub.state)")
            return
        }
        await app.fake.setConditions(.init())
        await app.hub.connect(quiet: true)
        #expect(app.hub.state == .ready)
    }

    @Test func callsBeforeTheTabsShowLeaveTheBannerAlone() async throws {
        let app = try await FamilyApp.make()
        await app.fake.setConditions(.init(unreachable: true))
        await app.hub.connect()
        #expect(app.hub.connection.problem == nil, "the full screen says it")
    }
}
