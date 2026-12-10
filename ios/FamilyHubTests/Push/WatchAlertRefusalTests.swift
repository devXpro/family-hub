import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// A hub that refuses the watch's alert token, and one that lost it (ios/README.md, "The watch"). The watch's calls keep
/// working on any hub: a request that carried the watch's alert token and got `400 invalid` goes once more without it,
/// and the hub is sent it again only after a fresh discovery says `watch_alerts`. A watch alert token the hub cleared
/// comes back with the iPhone's next launch.
@MainActor
@Suite("The watch's alert token refused or lost")
struct WatchAlertRefusalTests {
    /// A module's call to the viewer reaches the watch's device.
    static func ringsTheWatch(_ h: WatchHarness, _ deviceID: String) async -> Bool {
        _ = await h.hub.takePushes()
        guard case .delivered = await h.hub.notify(moduleID: "school", kind: .call, title: "Pick up Bella") else {
            return false
        }
        return await h.hub.takePushes().contains { $0.device == deviceID && $0.type == .voip }
    }

    // MARK: SR2-05: refused

    /// The hub says `watch_alerts` but refuses the token: the iPhone's put of the watch goes again without it, and the
    /// hub is marked as not taking it until its next discovery.
    @Test func aPutOfTheWatchThatIsRefusedGoesAgainWithoutItsAlertToken() async throws {
        let h = await WatchHarness.make(phonePasses: WatchAlertTests.withoutSecrets, alertToken: randomToken(),
                                        refusesWatchAlertToken: true)
        #expect(await eventually { (try? await h.hubWatches().count) == 1 })
        await h.settle()
        let watch = try #require(try await h.hubWatches().first)
        #expect(!watch.alerts)
        #expect(watch.ring)
        #expect(!h.model.push.registrar.takesWatchAlerts(h.hub.origin))
        #expect(await eventually { h.bridge.phoneReport().hubs.first?.watchAlerts == false })
        #expect(await Self.ringsTheWatch(h, watch.id))
        // No loop: more words put nothing more.
        let puts = await h.scripted.count("registerDevice")
        h.bridge.sync()
        h.model.push.registrar.tokensChanged()
        h.watch.tokensChanged()
        await h.settle()
        #expect(await h.scripted.count("registerDevice") == puts)
        // The next discovery says `watch_alerts` again: tried once more (refused again, and it still rings).
        h.model.push.registrar.register(try h.target(watchAlerts: true))
        await h.settle()
        #expect(await h.scripted.count("registerDevice") > puts)
        #expect(!h.model.push.registrar.takesWatchAlerts(h.hub.origin))
        #expect(try await h.hubWatches().map(\.id) == [watch.id])
        #expect(await Self.ringsTheWatch(h, watch.id))
    }

    /// The watch's own update with its alert token is refused: it goes again without it, the VoIP token reaches the hub,
    /// and the alert token waits for a fresh discovery that says `watch_alerts`.
    @Test func theWatchsOwnRefusedUpdateGoesAgainWithoutItsAlertToken() async throws {
        let h = await WatchHarness.make(alertToken: randomToken())
        #expect(await h.registered())
        await h.settle()
        let entry = try #require(h.watchEntry)
        #expect(try await h.hubWatches().first?.alerts == true)
        await h.setHub { $0.refusesWatchAlertToken = true }
        let newVoip = randomToken()
        let newAlert = randomToken()
        h.watchToken.token = newVoip
        h.watchAlertToken.token = newAlert
        h.watch.tokensChanged()
        let voip = PushToken.hex(newVoip)
        let alert = PushToken.hex(newAlert)
        #expect(await eventually { h.watchAPI.calls.contains { $0.voip == voip && $0.ok } })
        await h.settle()
        let tail = Array(h.watchAPI.calls.suffix(2))
        #expect(tail == [.init(method: "tokens", device: entry.deviceID, voip: voip, alert: alert, ok: false),
                         .init(method: "tokens", device: entry.deviceID, voip: voip, alert: nil, ok: true)])
        #expect(await h.hub.tokens(ofDevice: entry.deviceID)?.voip == voip)
        #expect(await Self.ringsTheWatch(h, entry.deviceID))
        // No loop: the same tokens, and the iPhone's unchanged word, send nothing more.
        let sent = h.watchAPI.calls.count
        h.watch.tokensChanged()
        h.watch.received(WatchLink.context(h.bridge.phoneReport()))
        await h.settle()
        #expect(h.watchAPI.calls.count == sent)
        // A discovery says the hub does not take it, then a fresh one says it does: the watch tries again.
        await h.setHub { $0.refusesWatchAlertToken = false }
        h.model.push.registrar.register(try h.target(watchAlerts: false))
        h.bridge.sync()
        await h.settle()
        #expect(h.watch.hubs.first?.state == .on)
        h.model.push.registrar.register(try h.target(watchAlerts: true))
        h.bridge.sync()
        #expect(await eventually { h.watchAPI.calls.last == .init(method: "tokens", device: entry.deviceID,
                                                                 voip: voip, alert: alert, ok: true) })
        #expect(await h.hub.tokens(ofDevice: entry.deviceID)?.alert == alert)
    }

    /// The hub went back to v1.8.0 while the iPhone still remembers `watch_alerts`: the watch's own update still
    /// brings its new VoIP token, and the watch still rings.
    @Test func aStaleWatchAlertsStillLetsTheWatchsUpdateThrough() async throws {
        let h = await WatchHarness.make(alertToken: randomToken())
        #expect(await h.registered())
        await h.settle()
        let entry = try #require(h.watchEntry)
        await h.setHub { $0.watchAlerts = false }
        #expect(h.model.push.registrar.takesWatchAlerts(h.hub.origin)) // stale: no discovery since
        let newVoip = randomToken()
        h.watchToken.token = newVoip
        h.watchAlertToken.token = randomToken()
        h.watch.tokensChanged()
        let voip = PushToken.hex(newVoip)
        #expect(await eventually { h.watchAPI.calls.contains { $0.voip == voip && $0.ok && $0.alert == nil } })
        await h.settle()
        #expect(await h.hub.tokens(ofDevice: entry.deviceID)?.voip == voip)
        #expect(await Self.ringsTheWatch(h, entry.deviceID))
    }

    /// The hub went back to v1.8.0 while the iPhone still remembers `watch_alerts`: a new watch entry is still
    /// registered, and the watch rings.
    @Test func aStaleWatchAlertsStillRegistersANewWatchEntry() async throws {
        let h = await WatchHarness.make(alertToken: randomToken())
        #expect(await h.registered())
        await h.settle()
        let first = try #require(h.watchEntry)
        await h.setHub { $0.watchAlerts = false }
        let active = try #require(h.model.active)
        let page = NotifySettingsModel(hub: active, push: h.model.push)
        await page.load()
        let device = try #require(page.devices.first { $0.platform == .watchos })
        try await page.remove(device)
        #expect(await eventually { h.watchEntry == nil })
        #expect(h.model.push.registrar.takesWatchAlerts(h.hub.origin)) // stale: no discovery since
        await page.turnOnWatch()
        #expect(await h.registered())
        let second = try #require(h.watchEntry)
        #expect(second.deviceID != first.deviceID)
        let watches = try await h.hubWatches()
        #expect(watches.map(\.id) == [second.deviceID])
        #expect(watches.first?.alerts == false)
        #expect(!h.model.push.registrar.takesWatchAlerts(h.hub.origin))
        #expect(await Self.ringsTheWatch(h, second.deviceID))
    }

    // MARK: SR2-03: lost

    /// The hub cleared the watch's alert token (a stranger's registration, a 410 race): the iPhone's next launch puts it
    /// again, once, and without the watch's VoIP token, which the watch keeps current itself.
    @Test func aWatchAlertTokenTheHubClearedComesBackAtTheNextLaunch() async throws {
        let h = await WatchHarness.make(alertToken: randomToken())
        #expect(await h.registered())
        await h.settle()
        let entry = try #require(h.watchEntry)
        let alert = try #require(h.watchAlertToken.token.map(PushToken.hex))
        // The watch's VoIP token changes while the iPhone does not hear it: the iPhone's copy is older.
        h.watchLine.connected = false
        let newVoip = randomToken()
        h.watchToken.token = newVoip
        h.watch.tokensChanged()
        let voip = PushToken.hex(newVoip)
        #expect(await eventually { h.watchAPI.calls.contains { $0.voip == voip && $0.ok } })
        await h.settle()
        #expect(h.bridge.watchDevice?.voipToken != voip)

        await h.hub.clearAlertToken(ofDevice: entry.deviceID)
        #expect(try await h.hubWatches().first?.alerts == false)

        // The next launch: it comes back, and the watch's newer VoIP token stays.
        let next = h.nextLaunch()
        next.register(try h.target(watchAlerts: true))
        await next.idle()
        #expect(await h.hub.tokens(ofDevice: entry.deviceID)?.alert == alert)
        #expect(await h.hub.tokens(ofDevice: entry.deviceID)?.voip == voip)
        #expect(await Self.ringsTheWatch(h, entry.deviceID))

        // Once per launch: cleared again, the same launch does not put it again.
        await h.hub.clearAlertToken(ofDevice: entry.deviceID)
        next.register(try h.target(watchAlerts: true))
        await next.idle()
        #expect(await h.hub.tokens(ofDevice: entry.deviceID)?.alert == nil)
    }

    /// On a hub without `watch_alerts` the next launch puts nothing for a watch that registers itself.
    @Test func theNextLaunchPutsNothingForTheWatchWhereTheHubDoesNotTakeItsAlerts() async throws {
        let h = await WatchHarness.make(watchAlerts: false, alertToken: randomToken())
        #expect(await h.registered())
        await h.settle()
        let puts = await h.scripted.count("registerDevice")
        let next = h.nextLaunch()
        next.register(try h.target(watchAlerts: false))
        await next.idle()
        #expect(await h.scripted.count("registerDevice") == puts + 1) // this iPhone's own only
    }
}
