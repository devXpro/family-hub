import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The watch's own alerts (ios/README.md, "The watch"): the watch reports its alert token, and it reaches a hub only when
/// the hub's discovery says `watch_alerts` (v1.9.0), through the iPhone's put and through the watch's own updates. A hub
/// like v1.8.0 refuses a watch's alert token, so there the watch keeps registering and ringing exactly as before.
@MainActor
@Suite("The watch's alerts")
struct WatchAlertTests {
    /// The iPhone's reports without the watch's secret: the watch keeps none, so only the iPhone's put registers it.
    static let withoutSecrets: ([String: Any]) -> Bool = { context in
        WatchLink.phoneReport(from: context)?.hubs.allSatisfy { $0.secret == nil } ?? true
    }

    @Test func theWatchReportsItsAlertToken() async throws {
        let token = randomToken()
        let h = await WatchHarness.make(alertToken: token)
        #expect(h.watch.watchReport().device.alertToken == PushToken.hex(token))
        #expect(await eventually { h.bridge.watchDevice?.alertToken == PushToken.hex(token) })
        // A new one is reported too.
        let next = randomToken()
        h.watchAlertToken.token = next
        h.watch.tokensChanged()
        #expect(await eventually { h.bridge.watchDevice?.alertToken == PushToken.hex(next) })
    }

    @Test(arguments: [true, false])
    func theIPhonesPutCarriesItOnlyWhereTheHubTakesIt(watchAlerts: Bool) async throws {
        let h = await WatchHarness.make(phonePasses: Self.withoutSecrets, watchAlerts: watchAlerts,
                                        alertToken: randomToken())
        #expect(await eventually { (try? await h.hubWatches().count) == 1 })
        await h.settle()
        #expect(h.watchEntry?.isRegistered == false) // the iPhone's put, not the watch's own update
        #expect(h.watchAPI.calls.isEmpty)
        let watch = try #require(try await h.hubWatches().first)
        #expect(watch.alerts == watchAlerts)
        #expect(watch.ring)
        #expect(await h.scripted.count("registerDevice") >= 2) // the iPhone's own and the watch's, none refused
        #expect(h.bridge.phoneReport().hubs.first?.watchAlerts == watchAlerts)
    }

    @Test func aWatchTokenThatArrivesLaterIsPutWhereTheHubTakesIt() async throws {
        let h = await WatchHarness.make(phonePasses: Self.withoutSecrets)
        #expect(await eventually { (try? await h.hubWatches().count) == 1 })
        await h.settle()
        #expect(try await h.hubWatches().first?.alerts == false)
        h.watchAlertToken.token = randomToken()
        h.watch.tokensChanged()
        #expect(await eventually { (try? await h.hubWatches().first?.alerts) == true })
        #expect(h.watchAPI.calls.isEmpty)
    }

    @Test(arguments: [true, false])
    func theWatchsOwnUpdateCarriesItOnlyWhereTheHubTakesIt(watchAlerts: Bool) async throws {
        let h = await WatchHarness.make(watchAlerts: watchAlerts, alertToken: randomToken())
        #expect(await h.registered())
        #expect(await eventually { h.watch.alertsWanted == watchAlerts })
        await h.settle()
        let entry = try #require(h.watchEntry)
        #expect(h.watchAPI.calls.allSatisfy { $0.ok })
        // New tokens: the watch sends them itself, with its secret.
        let newVoip = randomToken()
        let newAlert = randomToken()
        h.watchToken.token = newVoip
        h.watchAlertToken.token = newAlert
        h.watch.tokensChanged()
        let voip = PushToken.hex(newVoip)
        let alert = PushToken.hex(newAlert)
        #expect(await eventually { h.watchAPI.calls.contains { $0.voip == voip } })
        await h.settle()
        #expect(h.watchAPI.calls.last == .init(method: "tokens", device: entry.deviceID, voip: voip,
                                               alert: watchAlerts ? alert : nil, ok: true))
        #expect(h.watchAPI.calls.allSatisfy { $0.ok })
        #expect(h.watchAPI.calls.allSatisfy { watchAlerts || $0.alert == nil })
        #expect(try await h.hubWatches().first?.alerts == watchAlerts)
        // Only the alert token changes: a hub that takes it gets it, another is not bothered.
        let before = h.watchAPI.calls.count
        let onlyAlert = randomToken()
        h.watchAlertToken.token = onlyAlert
        h.watch.tokensChanged()
        await h.settle()
        if watchAlerts {
            #expect(h.watchAPI.calls.last?.alert == PushToken.hex(onlyAlert))
        } else {
            #expect(h.watchAPI.calls.count == before)
        }
    }

    /// A hub like v1.8.0 (no `watch_alerts`, a watch's alert token refused with 400): the watch with an alert token
    /// registers, takes its secret, sends its own updates, and rings.
    @Test func aHubWithoutWatchAlertsStillRegistersAndRingsTheWatch() async throws {
        let h = await WatchHarness.make(watchAlerts: false, alertToken: randomToken())
        #expect(await h.registered())
        await h.settle()
        #expect(!h.watch.alertsWanted)
        let entry = try #require(h.watchEntry)
        let watches = try await h.hubWatches()
        #expect(watches.map(\.id) == [entry.deviceID])
        #expect(watches.first?.alerts == false)
        #expect(h.watchAPI.calls.allSatisfy { $0.ok && $0.alert == nil })
        // The watch's own token update still works.
        let newVoip = randomToken()
        h.watchToken.token = newVoip
        h.watch.tokensChanged()
        let hex = PushToken.hex(newVoip)
        #expect(await eventually { h.watchAPI.calls.contains { $0.voip == hex && $0.ok } })

        // A module's call rings on the watch.
        _ = await h.hub.takePushes()
        let outcome = await h.hub.notify(moduleID: "school", kind: .call, title: "Pick up Bella", ringFor: 45)
        #expect(outcome == .delivered(2))
        let push = try #require(await h.hub.takePushes().first { $0.device == entry.deviceID })
        #expect(push.type == .voip)
        let system = FakePushSystem()
        let store = h.watchStore
        let coordinator = CallCoordinator(
            system: system, open: { try PushOpener(store: store, bundle: PushConfig.watchBundle).open($0) },
            api: h.watchAPI, speaker: FakeSpeaker(), words: WatchCallTests.words, timing: WatchCalls.timing,
            retry: CallRetry(sleep: { _ in }))
        system.coordinator = coordinator
        var completed = false
        coordinator.pushReceived(push.dictionary) { completed = true }
        #expect(await eventually { completed })
        #expect(system.reported.map(\.caller) == [push.payload.moduleName])
        // And an alert does not go to it.
        #expect(await h.hub.notify(moduleID: "school", kind: .alert, title: "Trip") == .delivered(1))
        #expect(await h.hub.takePushes().allSatisfy { $0.device != entry.deviceID })
        coordinator.reset()
    }

    /// On a hub that takes it, an alert goes to the watch too, sealed for the watch app's bundle.
    @Test func anAlertReachesTheWatchItself() async throws {
        let h = await WatchHarness.make(alertToken: randomToken())
        #expect(await h.registered())
        await h.settle()
        let entry = try #require(h.watchEntry)
        _ = await h.hub.takePushes()
        #expect(await h.hub.notify(moduleID: "school", kind: .alert, title: "Trip tomorrow") == .delivered(2))
        let push = try #require(await h.hub.takePushes().first { $0.device == entry.deviceID })
        let opened = try PushOpener(store: h.watchStore, bundle: PushConfig.watchBundle).open(push.dictionary)
        #expect(opened.payload.title == "Trip tomorrow")
    }
}
