import Foundation
@testable import HubKit
import Testing

@Suite("Push: the watch's reports")
struct WatchLinkTests {
    static let hub = HubOrigin("https://hub.example.com")!

    static func registered() -> PushDeviceEntry {
        var entry = PushDeviceEntry.make(origin: hub, personID: "per_alice", platform: .watchos)
        entry.secret = String(repeating: "s", count: 43)
        return entry
    }

    @Test func theWatchsReportTravelsWithoutSecrets() throws {
        let entry = Self.registered()
        let device = WatchDevice(voipToken: "ab12", env: .production, bundle: "com.example.watch")
        let report = WatchReport(device: device, entries: [.init(entry, state: .registered)])
        let context = WatchLink.context(report)
        let data = try #require(context[WatchLink.watchKey] as? Data)
        let text = String(decoding: data, as: UTF8.self)
        #expect(!text.contains(entry.secret!))
        #expect(text.contains("\"voip_token\":\"ab12\""))
        #expect(text.contains("\"seal_key\""))
        let back = try #require(WatchLink.watchReport(from: context))
        #expect(back == report)
        #expect(back.entries[0].entry.secret == nil)
        #expect(back.entries[0].entry.platform == .watchos)
        #expect(back.entries[0].entry.sealKey == entry.sealKey)
        #expect(!report.description.contains(entry.sealKey.base64EncodedString()))
    }

    /// The watch's alert token (app 0.4.0) travels as `alert_token`; a report without it (an older watch app) still
    /// decodes, and one without a token leaves the key out.
    @Test func theWatchsAlertTokenIsOptionalBothWays() throws {
        let with = WatchDevice(voipToken: "ab12", alertToken: "cd34", env: .production, bundle: "com.example.watch")
        let encoded = String(decoding: WatchLink.encode(with), as: UTF8.self)
        #expect(encoded.contains("\"alert_token\":\"cd34\""))
        #expect(try JSONDecoder().decode(WatchDevice.self, from: Data(encoded.utf8)) == with)
        let without = WatchDevice(voipToken: "ab12", env: .production, bundle: "com.example.watch")
        #expect(without.alertToken == nil)
        #expect(!String(decoding: WatchLink.encode(without), as: UTF8.self).contains("alert_token"))
        let old = Data(#"{"voip_token":"ab12","env":"sandbox","bundle":"com.example.watch"}"#.utf8)
        let decoded = try JSONDecoder().decode(WatchDevice.self, from: old)
        #expect(decoded.voipToken == "ab12" && decoded.alertToken == nil && decoded.env == .sandbox)
        // A whole report of an older watch app.
        let report = Data(#"{"device":{"voip_token":"ab12","env":"production","bundle":"b"},"entries":[]}"#.utf8)
        #expect(WatchLink.watchReport(from: [WatchLink.watchKey: report])?.device.alertToken == nil)
        #expect(WatchLink.watchReport(from: WatchLink.context(WatchReport(device: with, entries: [])))?.device == with)
    }

    /// The iPhone says, per hub, whether the hub takes the watch's alert token; an older iPhone app's report says
    /// nothing, which is false.
    @Test func theIPhoneSaysWhichHubsTakeTheWatchsAlertToken() throws {
        let report = PhoneReport(hubs: [
            .init(origin: Self.hub, personID: "per_alice", name: "Alice's family", state: .on, watchAlerts: true),
            .init(origin: HubOrigin("https://other.example.org")!, personID: "per_bella", name: "Other", state: .on),
        ])
        let context = WatchLink.context(report)
        let text = String(decoding: try #require(context[WatchLink.phoneKey] as? Data), as: UTF8.self)
        #expect(text.contains("\"watch_alerts\":true") && text.contains("\"watch_alerts\":false"))
        let back = try #require(WatchLink.phoneReport(from: context))
        #expect(back.hubs.map(\.watchAlerts) == [true, false])
        let old = Data(#"{"hubs":[{"origin":"https://hub.example.com","person_id":"per_alice","name":"A","state":"on"}],"dropped":[]}"#.utf8)
        let decoded = try #require(WatchLink.phoneReport(from: [WatchLink.phoneKey: old]))
        #expect(decoded.hubs.map(\.watchAlerts) == [false])
    }

    @Test func aRejectedEntryCarriesTheTagOfTheRefusedSecret() throws {
        let entry = Self.registered()
        let tag = WatchLink.tag(entry.secret!)
        #expect(tag.count == 16)
        #expect(!entry.secret!.contains(tag))
        #expect(tag == WatchLink.tag(entry.secret!))
        #expect(tag != WatchLink.tag(entry.secret! + "x"))
        let report = WatchReport(device: .init(voipToken: nil, env: .sandbox, bundle: "b"),
                                 entries: [.init(entry, state: .rejected, rejected: tag),
                                           .init(entry, state: .new, rejected: tag)])
        let back = try #require(WatchLink.watchReport(from: WatchLink.context(report)))
        #expect(back.entries[0].rejected == tag)
        #expect(back.entries[1].rejected == nil) // only a rejected entry names a secret
    }

    @Test func theIPhonesReportCarriesTheHubsAndTheDropped() throws {
        let report = PhoneReport(hubs: [
            .init(origin: Self.hub, personID: "per_alice", name: "Alice's family", state: .on, deviceID: "dWatch-000000000001",
                  secret: "secret-of-the-watch-device-0000000000000000"),
            .init(origin: HubOrigin("https://other.example.org")!, personID: "per_bella", name: "Other", state: .phoneOff),
        ], dropped: ["dOld-0000000000000001"])
        let back = try #require(WatchLink.phoneReport(from: WatchLink.context(report)))
        #expect(back == report)
        #expect(back.hubs.map(\.state.wantsEntry) == [true, false])
        #expect(!report.description.contains("secret-of-the-watch"))
        let data = try #require(WatchLink.context(report)[WatchLink.phoneKey] as? Data)
        #expect(String(decoding: data, as: UTF8.self).contains("\"phone_off\""))
    }

    @Test func aMalformedReportIsNoReport() throws {
        #expect(WatchLink.phoneReport(from: [:]) == nil)
        #expect(WatchLink.watchReport(from: [WatchLink.watchKey: Data("{}".utf8)]) == nil)
        // A watch entry with a bad id or key is refused, so the iPhone never puts it.
        let bad = #"{"device":{"env":"sandbox","bundle":"b"},"entries":[{"device_id":"short","origin":"https://hub.example.com","person_id":"p","seal_key":"AAAA","state":"new"}]}"#
        #expect(WatchLink.watchReport(from: [WatchLink.watchKey: Data(bad.utf8)]) == nil)
        // The two contexts never mix.
        let phone = WatchLink.context(PhoneReport(hubs: []))
        #expect(WatchLink.watchReport(from: phone) == nil)
    }
}
