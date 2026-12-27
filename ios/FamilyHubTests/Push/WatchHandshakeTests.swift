import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The watch's registration through the iPhone (ios/README.md, "The watch"): the watch's entry per hub, the iPhone's
/// put with its session, the secret handed back, the watch's own token updates, the fall-back to the iPhone, signing
/// out, a secret the hub refused, the watch removed on the settings page, and stale reports.
@MainActor
@Suite("The watch's registration")
struct WatchHandshakeTests {
    @Test func theIPhoneRegistersTheWatchAndHandsItsSecretBack() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        let entry = try #require(h.watchEntry)
        #expect(entry.platform == .watchos)
        #expect(entry.origin == h.hub.origin)
        let watches = try await h.hubWatches()
        #expect(watches.map(\.id) == [entry.deviceID])
        #expect(watches[0].name == "Apple Watch")
        #expect(watches[0].ring)
        #expect(!watches[0].alerts)
        // The watch registered nothing itself: no session, and the iPhone's put carried its token.
        #expect(h.watchAPI.calls.allSatisfy { $0.method == "tokens" && $0.ok })
        // The iPhone keeps the watch's entry, with the same secret, and tells the watch it no more.
        let kept = try #require(try h.model.push.parts.store.entry(deviceID: entry.deviceID))
        #expect(kept.secret == entry.secret)
        #expect(await eventually { h.bridge.phoneReport().hubs.first?.secret == nil })
        #expect(h.bridge.phoneReport().hubs.first?.state == .on)
        #expect(h.watch.hubs.map(\.name) == [h.model.hubs[0].name])
    }

    @Test func aNewWatchTokenGoesFromTheWatchWithItsSecret() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        await h.settle()
        let puts = await h.scripted.count("registerDevice")
        let entry = try #require(h.watchEntry)
        h.watchToken.token = randomToken()
        h.watch.tokensChanged()
        let hex = PushToken.hex(h.watchToken.token!)
        #expect(await eventually { h.watchAPI.calls.contains { $0.voip == hex && $0.ok } })
        #expect(h.watchAPI.calls.last == .init(method: "tokens", device: entry.deviceID, voip: hex, alert: nil, ok: true))
        await h.settle()
        #expect(await h.scripted.count("registerDevice") == puts) // the iPhone put nothing
    }

    @Test func withoutItsSecretTheWatchsTokenGoesThroughTheIPhone() async throws {
        // The iPhone's reports reach the watch, but not one with the watch's secret: the watch keeps none.
        let h = await WatchHarness.make(phonePasses: { context in
            WatchLink.phoneReport(from: context)?.hubs.allSatisfy { $0.secret == nil } ?? true
        })
        #expect(await eventually { (try? await h.hubWatches().count) == 1 })
        await h.settle()
        #expect(h.watchEntry?.isRegistered == false)
        let firstPuts = await h.scripted.count("registerDevice")
        h.watchToken.token = randomToken()
        h.watch.tokensChanged()
        #expect(await eventually { await h.scripted.count("registerDevice") > firstPuts })
        await h.settle()
        #expect(h.watchEntry?.isRegistered == false)
        #expect(h.watchAPI.calls.isEmpty)
        #expect(try await h.hubWatches().count == 1)
        // Once the secret gets through, the watch takes it.
        h.phoneLine.passes = nil
        #expect(await h.registered())
    }

    @Test func signingOutDeletesTheWatchAndTheWatchForgetsIt() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        let entry = try #require(h.watchEntry)
        let active = try #require(h.model.active)
        await active.signOut()
        #expect(await h.scripted.count("deleteDevice") == 2) // the iPhone's and the watch's
        #expect(await !h.hubKnows(entry))
        #expect(await eventually { h.watchEntry == nil })
        #expect(h.watch.hubs.first?.state == .phoneOff)
    }

    @Test func removingTheHubDeletesTheWatchThere() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        let entry = try #require(h.watchEntry)
        let saved = try #require(h.model.hubs.first)
        await h.model.remove(saved)
        #expect(await !h.hubKnows(entry))
        #expect(await eventually { h.watchEntry == nil })
        #expect(await eventually { h.watch.hubs.isEmpty })
    }

    /// The hub dropped the watch (removed on the web): its next token update is refused, the iPhone registers it
    /// again, and the watch takes the new secret.
    @Test func aWatchTheHubDroppedIsRegisteredAgain() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        await h.settle()
        let first = try #require(h.watchEntry)
        try await h.hub.deleteDevice(id: first.deviceID)
        h.watchToken.token = randomToken()
        h.watch.tokensChanged()
        #expect(await eventually { h.watchAPI.calls.contains { !$0.ok } })
        #expect(await eventually {
            guard let entry = h.watchEntry else { return false }
            return entry.isRegistered && entry.secret != first.secret
        })
        #expect(h.watchEntry?.deviceID == first.deviceID)
        #expect(try await h.hubWatches().map(\.id) == [first.deviceID])
        #expect(h.watch.hubs.first?.state == .on)
    }

    @Test func aWatchRemovedOnTheSettingsPageStaysOffUntilTurnedOn() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        await h.settle()
        let first = try #require(h.watchEntry)
        let stale = WatchLink.context(h.watch.watchReport()) // the watch's report as it stands
        let active = try #require(h.model.active)
        let page = NotifySettingsModel(hub: active, push: h.model.push)
        await page.load()
        let device = try #require(page.devices.first { $0.platform == .watchos })
        #expect(page.isMyWatch(device))
        #expect(page.offersTestCall(device))
        #expect(page.testKinds(device) == [.call] && page.showsRing(device))
        try await page.remove(device)
        #expect(await eventually { h.watchEntry == nil })
        #expect(h.watch.hubs.first?.state == .watchOff)
        // A report the watch sent before still lists the old entry: it is not registered again.
        h.watchLine.deliverToPeer(stale)
        await h.settle()
        #expect(try await h.hubWatches().isEmpty)
        await page.load()
        #expect(page.offersWatch)
        // «Получать звонки на Apple Watch»: a new entry, registered.
        await page.turnOnWatch()
        #expect(await h.registered())
        let second = try #require(h.watchEntry)
        #expect(second.deviceID != first.deviceID)
        #expect(try await h.hubWatches().map(\.id) == [second.deviceID])
        await page.load()
        #expect(!page.offersWatch)
    }

    @Test func theWatchsTestCallGoesToTheWatch() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        await h.settle()
        let active = try #require(h.model.active)
        let page = NotifySettingsModel(hub: active, push: h.model.push)
        await page.load()
        let device = try #require(page.devices.first { $0.platform == .watchos })
        _ = await h.hub.takePushes()
        try await page.test(.call, on: device)
        let pushes = await h.hub.takePushes()
        #expect(pushes.map(\.device) == [device.id])
        #expect(pushes.first?.type == .voip)
    }

    @Test func withoutTheDecisionTheWatchWaitsForTheIPhone() async throws {
        let h = await WatchHarness.make(decision: .notNow)
        await h.settle()
        #expect(h.watchEntry == nil)
        #expect(h.watch.hubs.first?.state == .phoneOff)
        #expect(try await h.hubWatches().isEmpty)
    }

    /// A reinstalled watch app makes a new entry: its predecessor is deleted at the hub, the new one registered.
    @Test func aNewWatchEntryReplacesItsPredecessor() async throws {
        let h = await WatchHarness.make()
        #expect(await h.registered())
        await h.settle()
        let first = try #require(h.watchEntry)
        h.phoneLine.connected = false // the old app is gone with the reinstall
        // The reinstalled app's own report: another entry for the same hub and person.
        let fresh = PushDeviceEntry.make(origin: first.origin, personID: first.personID, platform: .watchos)
        let report = WatchReport(device: h.watch.watchReport().device, entries: [.init(fresh, state: .new)])
        h.watchLine.deliverToPeer(WatchLink.context(report))
        #expect(await eventually { (try? await h.hubWatches().map(\.id)) == [fresh.deviceID] })
        #expect(h.bridge.dropped.contains(first.deviceID))
    }
}
