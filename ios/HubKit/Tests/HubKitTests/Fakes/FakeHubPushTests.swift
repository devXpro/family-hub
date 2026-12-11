import Foundation
@testable import HubKit
import Testing

@Suite("FakeHub: devices, switches, calls and tabs")
struct FakeHubPushTests {
    static let bundle = "com.devxpro.familyhub"
    static let watchBundle = "com.devxpro.familyhub.watchkitapp"
    /// The device the default scenario seeds for Alice: an old iPhone that takes no pushes.
    static let seeded = "seedOldIphone000000000"

    /// Registers a new entry for the viewer (Alice unless the hub acts as another) and keeps its secret.
    func register(_ hub: FakeHub, store: InMemoryPushKeyStore, platform: PushPlatform = .ios,
                  person: String = "per_alice", voip: Data? = PushDeviceEntry.randomBytes(32),
                  alert: Data? = PushDeviceEntry.randomBytes(32)) async throws -> PushDeviceEntry {
        var entry = PushDeviceEntry.make(origin: hub.origin, personID: person, platform: platform)
        let answer = try await hub.registerDevice(id: entry.deviceID, DeviceRegistration(
            entry: entry, bundle: platform == .ios ? Self.bundle : Self.watchBundle, env: .production,
            voipToken: voip, alertToken: platform == .ios ? alert : nil))
        let secret: String = try #require(answer.secret)
        entry.secret = secret
        try store.save(entry)
        return entry
    }

    func registration(_ e: PushDeviceEntry, bundle: String = bundle, voip: String? = nil, alert: String? = nil,
                      sealKey: String? = nil, name: String? = nil) -> DeviceRegistration {
        DeviceRegistration(platform: e.platform, bundle: bundle, env: .production, voipToken: voip, alertToken: alert,
                           sealKey: sealKey ?? e.sealKey.base64EncodedString(), name: name ?? e.platform.deviceName)
    }

    // MARK: Discovery and devices

    @Test func discoverySaysPushUnlessItIsOff() async throws {
        guard case .document(let on) = try await FakeHub().discovery() else { Issue.record("no document"); return }
        #expect(on.push)
        guard case .document(let off) = try await FakeHub(conditions: .init(pushOff: true)).discovery() else {
            Issue.record("no document")
            return
        }
        #expect(!off.push)
    }

    @Test func aNewDeviceGetsASecretOnceAndAnUpdateReplacesTheValuesItGives() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        #expect(phone.secret?.count == 43)
        let listed = try await hub.devices()
        #expect(Set(listed.map(\.id)) == [Self.seeded, phone.deviceID])
        let mine = try #require(listed.first { $0.id == phone.deviceID })
        #expect(mine.ring && mine.alerts && mine.name == "iPhone" && mine.platform == .ios)

        // Again: the values given are replaced, no new secret; a token left out stays, as on the hub.
        let voip = String(repeating: "c3", count: 32)
        var again = registration(phone, voip: voip)
        again.ring = false
        let answer = try await hub.registerDevice(id: phone.deviceID, again)
        #expect(answer.secret == nil)
        #expect(!answer.device.ring && answer.device.alerts)
        #expect(await hub.tokens(ofDevice: phone.deviceID)?.voip == voip)
        // Only the alert token: the VoIP token stays.
        let alertOnly = registration(phone, alert: String(repeating: "d4", count: 32))
        _ = try await hub.registerDevice(id: phone.deviceID, alertOnly)
        #expect(await hub.tokens(ofDevice: phone.deviceID)?.voip == voip)
        #expect(await hub.tokens(ofDevice: phone.deviceID)?.alert == String(repeating: "d4", count: 32))
        // Cleared by the hub (a 410, another device with the token): the device takes no alerts.
        await hub.clearAlertToken(ofDevice: phone.deviceID)
        #expect(try await hub.devices().first { $0.id == phone.deviceID }?.alerts == false)
    }

    /// A hub that says `watch_alerts` yet refuses a watch's alert token: 400 in the put and in the token route, while
    /// the watch without it registers.
    @Test func aHubCanRefuseTheWatchsAlertTokenWhileItSaysWatchAlerts() async throws {
        let hub = FakeHub(conditions: .init(refusesWatchAlertToken: true))
        guard case .document(let document) = try await hub.discovery() else { Issue.record("no document"); return }
        #expect(document.watchAlerts)
        let watch = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .watchos)
        let voip = String(repeating: "ab", count: 32)
        let alert = String(repeating: "cd", count: 32)
        await #expect(throws: HubError.self) {
            try await hub.registerDevice(id: watch.deviceID, registration(watch, bundle: Self.watchBundle, voip: voip,
                                                                          alert: alert))
        }
        var entry = watch
        entry.secret = try await hub.registerDevice(id: watch.deviceID,
                                                    registration(watch, bundle: Self.watchBundle, voip: voip)).secret
        #expect(entry.isRegistered)
        await #expect(throws: HubError.self) {
            try await hub.updateTokens(entry, voipToken: nil, alertToken: alert)
        }
        try await hub.updateTokens(entry, voipToken: String(repeating: "ef", count: 32), alertToken: nil)
    }

    @Test func registeringFollowsTheHubsRules() async throws {
        let hub = FakeHub()
        let phone = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .ios)
        let watch = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .watchos)
        let hex = String(repeating: "ab", count: 32)
        let refused: [(String, PushDeviceEntry, DeviceRegistration)] = [
            ("a watch with the iPhone's bundle", watch, registration(watch, voip: hex)),
            ("a token that is not hex", phone, registration(phone, voip: "zz")),
            ("a token too short", phone, registration(phone, voip: "abcd")),
            ("a seal key of 16 bytes", phone, registration(phone, sealKey: Data(count: 16).base64EncodedString())),
            ("a person's own name for the device", phone, registration(phone, name: "Alice's phone")),
        ]
        for (why, entry, r) in refused {
            #expect(await code { _ = try await hub.registerDevice(id: entry.deviceID, r) } == .invalid, "\(why)")
        }
        #expect(await code { _ = try await hub.registerDevice(id: "short", registration(phone)) } == .invalid)
        #expect(try await hub.devices().map(\.id) == [Self.seeded])
        // A watch registers with its own bundle and no alert token.
        let w = try await hub.registerDevice(id: watch.deviceID,
                                             registration(watch, bundle: Self.watchBundle, voip: hex))
        #expect(w.device.platform == .watchos && w.device.name == "Apple Watch" && !w.device.alerts)
        // And with its own alert token (hub v1.9.0): it shows alerts.
        let alerts = try await hub.registerDevice(id: watch.deviceID, registration(
            watch, bundle: Self.watchBundle, voip: hex, alert: String(repeating: "cd", count: 32)))
        #expect(alerts.device.alerts)
    }

    @Test func discoverySaysWatchAlertsWithPushOnly() async throws {
        for (conditions, push, watchAlerts) in [(FakeHub.Conditions(), true, true),
                                                (.init(watchAlerts: false), true, false),
                                                (.init(pushOff: true), false, false)] {
            guard case .document(let d) = try await FakeHub(conditions: conditions).discovery() else {
                Issue.record("no document")
                return
            }
            #expect(d.push == push && d.watchAlerts == watchAlerts, "\(conditions)")
        }
    }

    /// A hub like v1.8.0 refuses a watch's alert token, in the session's put and in the device's own update, and
    /// takes the watch's calls all the same.
    @Test func aHubWithoutWatchAlertsRefusesAWatchsAlertToken() async throws {
        let hub = FakeHub(conditions: .init(watchAlerts: false))
        let store = InMemoryPushKeyStore()
        var watch = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .watchos)
        let hex = String(repeating: "ab", count: 32)
        let alert = String(repeating: "cd", count: 32)
        #expect(await code {
            _ = try await hub.registerDevice(id: watch.deviceID,
                                             registration(watch, bundle: Self.watchBundle, voip: hex, alert: alert))
        } == .invalid)
        let answer = try await hub.registerDevice(id: watch.deviceID,
                                                  registration(watch, bundle: Self.watchBundle, voip: hex))
        watch.secret = answer.secret
        try store.save(watch)
        #expect(await code { try await hub.updateTokens(watch, voipToken: nil, alertToken: alert) } == .invalid)
        try await hub.updateTokens(watch, voipToken: String(repeating: "ef", count: 32), alertToken: nil)
        // The iPhone's alert token is taken as ever.
        let phone = try await register(hub, store: store)
        try await hub.updateTokens(phone, voipToken: nil, alertToken: String(repeating: "99", count: 32))
    }

    /// An alert goes to the iPhone and to the watch with an alert token, each sealed for its own bundle and device.
    @Test func anAlertGoesToTheWatchToo() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        var watch = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .watchos)
        let answer = try await hub.registerDevice(id: watch.deviceID, registration(
            watch, bundle: Self.watchBundle, voip: String(repeating: "ab", count: 32),
            alert: String(repeating: "cd", count: 32)))
        watch.secret = answer.secret
        try store.save(watch)
        #expect(await hub.notify(moduleID: "school", kind: .alert, title: "Trip") == .delivered(2))
        let pushes = await hub.takePushes()
        #expect(Set(pushes.map(\.device)) == [phone.deviceID, watch.deviceID])
        #expect(pushes.allSatisfy { $0.type == .alert })
        let toWatch = try #require(pushes.first { $0.device == watch.deviceID })
        let opened = try PushOpener(store: store, bundle: Self.watchBundle).open(toWatch.dictionary as [AnyHashable: Any])
        #expect(opened.payload.title == "Trip")
        #expect(throws: PushOpenError.cannotOpen) {
            try PushOpener(store: store, bundle: Self.bundle).open(toWatch.dictionary as [AnyHashable: Any])
        }
        // A test alert to the watch.
        _ = try await hub.testDevice(id: watch.deviceID, kind: .alert)
        let test = try #require(await hub.takePushes().first)
        #expect(test.device == watch.deviceID && test.type == .alert && test.payload.kind == .test)
    }

    @Test func pushOffRefusesTheDeviceAPI() async throws {
        let hub = FakeHub(conditions: .init(pushOff: true))
        let e = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .ios)
        #expect(await code { _ = try await hub.registerDevice(id: e.deviceID, registration(e)) } == .pushOff)
        #expect(await code { _ = try await hub.testDevice(id: Self.seeded, kind: .alert) } == .pushOff)
        let settings = try await hub.notifySettings()
        #expect(!settings.push)
        #expect(await hub.notify(moduleID: "school", kind: .alert, title: "Hi") == .refused)
    }

    @Test func anotherPersonsIDIsTakenAndEightIsTheMost() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)

        await hub.actAs("per_bob")
        #expect(await code { _ = try await hub.registerDevice(id: phone.deviceID, registration(phone)) }
            == .deviceTaken)
        #expect(try await hub.devices().isEmpty, "Bob sees none of Alice's devices")
        #expect(await code { _ = try await hub.setDeviceRing(id: phone.deviceID, ring: false) } == .notFound)
        #expect(await code { try await hub.deleteDevice(id: phone.deviceID) } == .notFound)
        #expect(await code { _ = try await hub.testDevice(id: phone.deviceID, kind: .call) } == .notFound)

        await hub.actAs("per_alice")
        for _ in 0..<6 { _ = try await register(hub, store: store) }
        #expect(try await hub.devices().count == 8)
        let ninth = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .ios)
        #expect(await code { _ = try await hub.registerDevice(id: ninth.deviceID, registration(ninth)) }
            == .tooManyDevices)
    }

    @Test func aReinstallTakesTheTokensOver() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let token = PushDeviceEntry.randomBytes(32)
        let old = try await register(hub, store: store, voip: token)
        let new = try await register(hub, store: store, voip: token)
        let ids = try await hub.devices().map(\.id)
        #expect(ids.contains(new.deviceID) && !ids.contains(old.deviceID))
    }

    @Test func ringIsSwitchedAndADeviceIsDeleted() async throws {
        let hub = FakeHub()
        let phone = try await register(hub, store: InMemoryPushKeyStore())
        #expect(try await hub.setDeviceRing(id: phone.deviceID, ring: false).ring == false)
        #expect(try await hub.devices().first { $0.id == phone.deviceID }?.ring == false)
        try await hub.deleteDevice(id: phone.deviceID)
        #expect(try await hub.devices().map(\.id) == [Self.seeded])
        #expect(await code { try await hub.deleteDevice(id: phone.deviceID) } == .notFound)
    }

    @Test func theDeviceAPINeedsASessionAndTheHub() async throws {
        let hub = FakeHub()
        await hub.update { $0.offline = true }
        #expect(await code { _ = try await hub.devices() } == .offline)
        await hub.update { $0.offline = false }
        await hub.endSession()
        #expect(await code { _ = try await hub.devices() } == .noSession)
        #expect(await code { _ = try await hub.notifySettings() } == .noSession)
        #expect(await code { _ = try await hub.tab(moduleID: "school", language: "en") } == .noSession)
    }

    // MARK: Switches

    @Test func switchesAreOnUntilSetAndOnlyForDeclaredKinds() async throws {
        let hub = FakeHub()
        let start = try await hub.notifySettings()
        #expect(start.push)
        #expect(start.devices.map(\.id) == [Self.seeded])
        let school = try #require(start.modules.first { $0.id == "school" })
        #expect(school.kinds == [.alert, .call] && school.alert && school.call && school.name == "Школьный дневник")
        let photos = try #require(start.modules.first { $0.id == "photos" })
        #expect(photos.kinds == [.alert] && !photos.alert, "the seed switched the album's alerts off")
        #expect(!start.modules.contains { $0.id == "hello" }, "not among Alice's services")

        try await hub.setNotify(moduleID: "school", alert: nil, call: false)
        let after = try #require(try await hub.notifySettings().modules.first { $0.id == "school" })
        #expect(after.alert && !after.call)
        try await hub.setNotify(moduleID: "photos", alert: true, call: nil)
        #expect(try await hub.notifySettings().modules.first { $0.id == "photos" }?.alert == true)

        #expect(await code { try await hub.setNotify(moduleID: "photos", alert: nil, call: true) } == .invalid)
        #expect(await code { try await hub.setNotify(moduleID: "school", alert: nil, call: nil) } == .invalid)
        #expect(await code { try await hub.setNotify(moduleID: "hello", alert: true, call: nil) } == .notFound)
    }

    @Test func aSwitchIsThePersonsOwn() async throws {
        let hub = FakeHub()
        try await hub.setNotify(moduleID: "school", alert: false, call: false)
        await hub.actAs("per_bob")
        let bob = try #require(try await hub.notifySettings().modules.first { $0.id == "school" })
        #expect(bob.alert && bob.call)
    }

    // MARK: Sending, opening and answering

    @Test func aModulesNotificationFollowsTheSwitchesAndTheDevices() async throws {
        let hub = FakeHub()
        #expect(await hub.notify(moduleID: "school", kind: .alert, title: "Hi") == .noDevices,
                "the seeded iPhone takes no pushes")
        #expect(await hub.notify(moduleID: "photos", kind: .alert, title: "Hi") == .off)
        #expect(await hub.notify(moduleID: "photos", kind: .call, title: "Hi") == .refused, "not declared")
        #expect(await hub.notify(moduleID: "hello", kind: .alert, title: "Hi") == .refused, "not seen")
        #expect(await hub.sentPushes().isEmpty)

        _ = try await register(hub, store: InMemoryPushKeyStore())
        #expect(await hub.notify(moduleID: "school", kind: .alert, title: "Hi") == .delivered(1))
        try await hub.setNotify(moduleID: "school", alert: false, call: nil)
        #expect(await hub.notify(moduleID: "school", kind: .alert, title: "Hi") == .off)
        #expect(await hub.notify(moduleID: "school", kind: .call, title: "Hi", person: "per_bob") == .noDevices)
    }

    @Test func anAlertOpensInTheExtensionWithItsTexts() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        _ = try await register(hub, store: store, platform: .watchos)
        #expect(await hub.notify(moduleID: "school", kind: .alert, title: "Оценка", body: "Математика: 5",
                                 url: "https://school.example.org/grades", urgent: true) == .delivered(1),
                "a watch without an alert token takes no alerts")
        let push = try #require(await hub.takePushes().first)
        #expect(push.type == .alert && push.device == phone.deviceID)
        #expect(await hub.sentPushes().isEmpty)

        let opened = try PushOpener(store: store, bundle: Self.bundle).open(push.dictionary as [AnyHashable: Any])
        #expect(opened.origin == hub.origin && opened.call == nil)
        #expect(opened.payload.kind == .alert && opened.payload.module == "school")
        #expect(opened.payload.moduleName == "Школьный дневник" && opened.payload.title == "Оценка")
        #expect(opened.payload.body == "Математика: 5" && opened.payload.urgent)
        #expect(opened.payload.url == "https://school.example.org/grades")
    }

    @Test func aCallRingsEveryRingingDeviceAndTheFirstAnswerDecides() async throws {
        let clock = TestClock()
        let hub = FakeHub(now: clock.fn)
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        let watch = try await register(hub, store: store, platform: .watchos)
        #expect(await hub.notify(moduleID: "school", kind: .call, title: "Пора в школу", speech: "Пора выходить",
                                 ringFor: 30) == .delivered(2))
        let pushes = await hub.takePushes()
        #expect(pushes.map(\.type) == [.voip, .voip])
        #expect(Set(pushes.map(\.device)) == [phone.deviceID, watch.deviceID])

        let phonePush = try #require(pushes.first { $0.device == phone.deviceID })
        let watchPush = try #require(pushes.first { $0.device == watch.deviceID })
        let onPhone = try #require(try PushOpener(store: store, bundle: Self.bundle)
            .open(r: phonePush.device, s: phonePush.sealed).call)
        let onWatch = try #require(try PushOpener(store: store, bundle: Self.watchBundle)
            .open(r: watchPush.device, s: watchPush.sealed).call)
        #expect(onPhone.id == onWatch.id && onPhone.cap != onWatch.cap, "a capability per device")
        #expect(onPhone.exp.timeIntervalSince(onPhone.t0) == 30)
        #expect(onPhone.isRinging(at: clock.now))
        #expect(phonePush.payload.spokenText == "Пора выходить")

        #expect(try await hub.callState(onPhone) == CallState(state: .ringing))
        try await hub.answer(onWatch)
        #expect(try await hub.callState(onPhone) == CallState(state: .answered, device: "Apple Watch"))
        try await hub.decline(onPhone)    // later: changes nothing, still succeeds
        #expect(await hub.callPhase(id: onPhone.id) == CallState(state: .answered, device: "Apple Watch"))
    }

    @Test func aCallNobodyAnswersIsMissedFifteenSecondsAfterItsEnd() async throws {
        let clock = TestClock()
        let hub = FakeHub(now: clock.fn)
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        _ = await hub.notify(moduleID: "school", kind: .call, title: "Hi", ringFor: 45)
        let push = try #require(await hub.takePushes().first)
        let call = try #require(try PushOpener(store: store, bundle: Self.bundle).open(r: phone.deviceID, s: push.sealed).call)
        clock.advance(45 + 15)
        #expect(try await hub.callState(call).state == .ringing)
        clock.advance(1)
        #expect(try await hub.callState(call).state == .missed)
        try await hub.answer(call)
        #expect(try await hub.callState(call).state == .missed)
    }

    @Test func aWrongCapabilityOrAnUnknownCallIsNotFound() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        let watch = try await register(hub, store: store, platform: .watchos)
        _ = await hub.notify(moduleID: "school", kind: .call, title: "Hi")
        let pushes = await hub.takePushes()
        let call = try #require(try PushOpener(store: store, bundle: Self.bundle)
            .open(r: phone.deviceID, s: pushes.first { $0.device == phone.deviceID }!.sealed).call)
        let other = String(repeating: "A", count: 43)
        let wrong = PushCall(origin: call.origin, id: call.id, device: call.device, cap: other, t0: call.t0,
                             exp: call.exp)
        #expect(await code { _ = try await hub.callState(wrong) } == .notFound)
        #expect(await code { try await hub.answer(wrong) } == .notFound)
        let unknown = PushCall(origin: call.origin, id: "ntf_nope", device: call.device, cap: call.cap, t0: call.t0,
                               exp: call.exp)
        #expect(await code { _ = try await hub.callState(unknown) } == .notFound)
        // The phone's capability names the phone: it answers nothing for the watch.
        let asWatch = PushCall(origin: call.origin, id: call.id, device: watch.deviceID, cap: call.cap, t0: call.t0,
                               exp: call.exp)
        #expect(await code { try await hub.answer(asWatch) } == .notFound)
        #expect(try await hub.callState(asWatch).state == .ringing, "any capability of the call reads its state")
    }

    @Test func testPushesUseTheAppsOwnWordsAndAreLimited() async throws {
        let clock = TestClock()
        let hub = FakeHub(now: clock.fn)
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        let opener = PushOpener(store: store, bundle: Self.bundle)

        let callID = try await hub.testDevice(id: phone.deviceID, kind: .call)
        let call = try #require(await hub.takePushes().first)
        let openedCall = try opener.open(r: call.device, s: call.sealed)
        #expect(call.type == .voip && openedCall.payload.kind == .test && openedCall.payload.id == callID)
        #expect(openedCall.payload.module == nil && openedCall.payload.title == nil && openedCall.call != nil)

        _ = try await hub.testDevice(id: phone.deviceID, kind: .alert)
        let alert = try #require(await hub.takePushes().first)
        let openedAlert = try opener.open(r: alert.device, s: alert.sealed)
        #expect(alert.type == .alert && openedAlert.payload.kind == .test && openedAlert.call == nil)

        for _ in 0..<3 { _ = try await hub.testDevice(id: phone.deviceID, kind: .alert) }
        do {
            _ = try await hub.testDevice(id: phone.deviceID, kind: .alert)
            Issue.record("the sixth test in 10 minutes went through")
        } catch let e as HubError {
            #expect(e.code == .rateLimited && e.status == 429 && (e.retryAfter ?? 0) > 0)
        }
        clock.advance(601)
        _ = try await hub.testDevice(id: phone.deviceID, kind: .alert)
    }

    // MARK: The device's own updates

    @Test func aDeviceUpdatesAndDeletesItselfWithItsSecret() async throws {
        let hub = FakeHub()
        let store = InMemoryPushKeyStore()
        let phone = try await register(hub, store: store)
        try await hub.updateTokens(phone, voipToken: String(repeating: "d4", count: 32), alertToken: "")
        #expect(try await hub.devices().first { $0.id == phone.deviceID }?.alerts == false)
        #expect(await code { try await hub.updateTokens(phone, voipToken: "", alertToken: nil) } == .invalid)

        var wrong = phone
        wrong.secret = String(repeating: "x", count: 43)
        var none = phone
        none.secret = nil
        #expect(await code { try await hub.updateTokens(wrong, voipToken: nil, alertToken: nil) } == .notFound)
        #expect(await code { try await hub.updateTokens(none, voipToken: nil, alertToken: nil) } == .notFound)
        #expect(await code { try await hub.deleteDevice(wrong) } == .notFound)

        try await hub.deleteDevice(phone)
        #expect(try await hub.devices().map(\.id) == [Self.seeded])
        #expect(await code { try await hub.deleteDevice(phone) } == .notFound)
    }

    @Test func theOwnUpdatesNeedNoSession() async throws {
        let hub = FakeHub()
        let phone = try await register(hub, store: InMemoryPushKeyStore())
        await hub.endSession()
        try await hub.updateTokens(phone, voipToken: String(repeating: "e5", count: 32), alertToken: nil)
        try await hub.deleteDevice(phone)
    }

    // MARK: Tabs

    @Test func theAccountNamesTheTabsOfTheModulesThatHaveOne() async throws {
        let hub = FakeHub()
        let modules = try await hub.account().modules
        let school = try #require(modules.first { $0.id == "school" })
        #expect(school.tab == ModuleTab(title: ["en": "Diary", "ru": "Дневник"], icon: "school", pinned: true))
        #expect(school.tab?.sfSymbol == "graduationcap" && school.tab?.label("ru") == "Дневник")
        #expect(modules.first { $0.id == "photos" }?.tab == nil)
    }

    // MARK: Tab pins

    private func code(_ body: () async throws -> some Any) async -> HubErrorCode? {
        do { _ = try await body() } catch let e as HubError { return e.code } catch {}
        return nil
    }

    @Test func aHubWithPinsSaysSoAndPinsFollowTheMode() async throws {
        for (mode, says, school) in [(FakeHub.TabPinMode.startsOn, true, true), (.startsOff, true, false),
                                     (.unsupported, false, false)] {
            let hub = FakeHub(conditions: .init(tabPins: mode))
            guard case .document(let d) = try await hub.discovery() else { Issue.record("no document"); continue }
            #expect(d.tabPins == says, "\(mode)")
            let tab = try await hub.account().modules.first { $0.id == "school" }?.tab
            #expect(tab?.pinned == (mode == .unsupported ? nil : school), "\(mode)")
        }
    }

    @Test func thePinsListTheModulesWithATabAndAPutChangesTheAccount() async throws {
        let hub = FakeHub(conditions: .init(tabPins: .startsOff))
        let before = try await hub.tabPins()
        #expect(before.map(\.id) == ["school"] && before.allSatisfy { !$0.pinned })
        try await hub.setTabPin(moduleID: "school", pinned: true)
        #expect(try await hub.tabPins().first?.pinned == true)
        #expect(try await hub.account().modules.first { $0.id == "school" }?.tab?.pinned == true)
        try await hub.setTabPin(moduleID: "school", pinned: false)
        #expect(try await hub.account().modules.first { $0.id == "school" }?.tab?.pinned == false)
    }

    @Test func aPinNeedsAModuleWithATabThePersonSeesAndAHubWithPins() async throws {
        let hub = FakeHub(conditions: .init(tabPins: .startsOff))
        #expect(await code { try await hub.setTabPin(moduleID: "photos", pinned: true) } == .notFound, "no tab")
        #expect(await code { try await hub.setTabPin(moduleID: "ghost", pinned: true) } == .notFound)
        let old = FakeHub(conditions: .init(tabPins: .unsupported))
        #expect(await code { try await old.tabPins() } == .notFound)
        #expect(await code { try await old.setTabPin(moduleID: "school", pinned: true) } == .notFound)
        await hub.endSession()
        #expect(await code { try await hub.tabPins() } == .noSession)
    }

    @Test func theSampleTabHasSectionsBadgesActionsAndALink() async throws {
        let hub = FakeHub()
        let doc = try await hub.tab(moduleID: "school", language: "ru")
        #expect(doc.version == 1 && doc.refreshAfter == 300 && !doc.isEmpty && doc.empty != nil)
        #expect(doc.sections.map(\.id) == ["today", "grades", "messages"])
        let rows = doc.sections.flatMap(\.rows)
        #expect(Set(rows.compactMap { $0.badge?.tone }) == Set(TabTone.allCases))
        #expect(rows.contains { $0.actions.contains { $0.style == .destructive && $0.confirm != nil } })
        #expect(rows.contains { $0.httpsURL != nil })
        #expect(doc.sections.contains { $0.footer != nil })
        // Round trip, as the app may cache it.
        let data = try HubJSON.encoder().encode(doc)
        #expect(try HubJSON.decoder().decode(TabDocument.self, from: data) == doc)
    }

    @Test func actionsChangeTheTabOrAreRefusedWithTheModulesSentence() async throws {
        let hub = FakeHub()
        let read = try await hub.tabAction(moduleID: "school", language: "ru",
                                           TabActionRequest(section: "messages", row: "m1", action: "read"))
        #expect(read.toast != nil)
        let m1 = try #require(read.document?.sections.first { $0.id == "messages" }?.rows.first { $0.id == "m1" })
        #expect(m1.badge == nil && !m1.actions.contains { $0.id == "read" })

        let deleted = try await hub.tabAction(moduleID: "school", language: "ru",
                                              TabActionRequest(section: "messages", row: "m2", action: "delete"))
        #expect(deleted.document?.sections.first { $0.id == "messages" }?.rows.map(\.id) == ["m1"])
        #expect(try await hub.tab(moduleID: "school", language: "en") == deleted.document, "the change stays")

        for request in [TabActionRequest(section: "messages", row: "m2", action: "delete"),   // gone
                        TabActionRequest(section: "today", row: "l1", action: "read")] {      // no such action
            do {
                _ = try await hub.tabAction(moduleID: "school", language: "ru", request)
                Issue.record("\(request) went through")
            } catch let e as HubError {
                #expect(e.code == .actionRefused && e.status == 422 && e.refusal?.isEmpty == false)
            }
        }
        #expect(await hub.receivedTabActions().map(\.action) == ["read", "delete", "delete", "read"],
                "every action that reached the hub is on its record, refused ones too")
    }

    @Test func aModuleThatRefusesAnActionSaysWhy() async throws {
        let hub = FakeHub()
        let fresh = try await hub.tab(moduleID: "school", language: "ru")
        let m2 = try #require(fresh.sections.first { $0.id == "messages" }?.rows.first { $0.id == "m2" })
        #expect(m2.actions.contains { $0.id == "archive" })
        do {
            _ = try await hub.tabAction(moduleID: "school", language: "ru",
                                        TabActionRequest(section: "messages", row: "m2", action: "archive"))
            Issue.record("the demo archived")
        } catch let e as HubError {
            #expect(e.refusal != nil)
        }
    }

    @Test func aTabIsTheViewersAndOnlyWhereTheHubWouldShowIt() async throws {
        let hub = FakeHub(stepUpFresh: true)
        _ = try await hub.tabAction(moduleID: "school", language: "ru",
                                    TabActionRequest(section: "messages", row: "m2", action: "delete"))
        await hub.actAs("per_bob")
        #expect(try await hub.tab(moduleID: "school", language: "ru").sections.last?.rows.count == 2,
                "the document is about the person who looks: Alice's delete is not Bob's")
        await hub.actAs("per_alice")

        #expect(await code { _ = try await hub.tab(moduleID: "photos", language: "en") } == .notFound, "no tab")
        #expect(await code { _ = try await hub.tab(moduleID: "hello", language: "en") } == .notFound, "not seen")
        try await hub.setModuleEnabled(id: "school", enabled: false)
        #expect(await code { _ = try await hub.tab(moduleID: "school", language: "en") } == .moduleOff)
        #expect(try await hub.account().modules.first { $0.id == "school" }?.tab == nil)

        let trouble = FakeHub(scenario: .trouble)
        #expect(await code { _ = try await trouble.tab(moduleID: "school", language: "en") } == .upstream)
    }
}
