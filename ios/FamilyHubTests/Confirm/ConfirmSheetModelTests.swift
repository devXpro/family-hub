import CryptoKit
import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Confirmations in the app (ConfirmCenter and ConfirmSheetModel on fake hubs): turning them on registers proven keys
/// with the device; a tapped push opens the sheet; approve (with the trust step for a new receiver), deny, expiry, an
/// `expect` that does not hold, a receiver whose pinned key changed, a bundle this iPhone did not sign, `show`, an
/// iPhone without keys, a cancelled Face ID, another device first; the banner's list and its session route; the
/// notification's words.
@MainActor
@Suite("Confirmations in the app")
struct ConfirmSheetModelTests {
    @MainActor
    struct ConfirmApp {
        let model: AppModel
        let hub: FakeHub
        let clock: PushClock
        let verifier: SwitchVerifier
        /// The line to the hub, for a test that scripts its failures (`make(scripted: true)`).
        var scripted: ScriptedHub? = nil
        var center: ConfirmCenter { model.push.confirms }
        var active: ActiveHub { model.active! }

        /// The fake module asks; its push is tapped; the sheet loads.
        func ask(_ kind: FakeHub.FakeConfirmKind, lifetime: TimeInterval = 120) async throws -> ConfirmSheetModel {
            let id = try #require(await hub.askConfirm(kind, lifetime: lifetime))
            let push = try #require(await hub.sentPushes().last { $0.payload.id == id })
            await model.push.openNotification(push.dictionary)
            let sheet = try #require(center.sheet)
            #expect(await eventually { sheet.phase != .loading })
            return sheet
        }

        func result(_ sheet: ConfirmSheetModel) async -> FakeHub.FakeConfirmResult? {
            await hub.confirmResult(id: sheet.ref.id)
        }
    }

    /// Face ID that approves until told to cancel.
    final class SwitchVerifier: UserVerifier, @unchecked Sendable {
        private let lock = NSLock()
        private var cancels = false
        private var asked = 0
        private var during: (@Sendable () async -> Void)?
        var count: Int { lock.withLock { asked } }
        func cancel(_ on: Bool) { lock.withLock { cancels = on } }
        /// What happens while the prompt is up (the app going to the background, the sheet closing); nil: nothing.
        func whileAsking(_ hook: (@Sendable () async -> Void)?) { lock.withLock { during = hook } }

        func verifyUser(reason: String) async throws(PasskeyError) {
            let (cancelling, hook) = lock.withLock { asked += 1; return (cancels, during) }
            await hook?()
            if cancelling { throw .cancelled }
        }
    }

    /// Alice's app on a hub with confirmations, pushes allowed and registered; keys turned on unless `keys` is false.
    static func make(keys: Bool = true, pins: (any ReceiverPinStore)? = nil, masks: (any FormSealPinStore)? = nil,
                     scripted: Bool = false) async throws -> ConfirmApp {
        let clock = PushClock(Date(timeIntervalSince1970: 1_800_000_000))
        let hub = FakeHub(conditions: .init(confirm: true), stepUpFresh: true, origin: TestOrigins.main,
                          now: { clock.now })
        let verifier = SwitchVerifier()
        let line = scripted ? ScriptedHub(hub) : nil
        var env = AppEnvironment.fake(hubs: [hub], suite: "familyhub.tests.\(UUID().uuidString)",
                                      presenter: RecordingPresenter(), pushSystem: FakePushSystem())
        env.connector = TestConnector(fakes: [hub.origin: hub], scripted: line.map { [hub.origin: $0] } ?? [:])
        env.push.defaults.set(PushCenter.Decision.allowed.rawValue, forKey: PushCenter.decisionKey)
        env.push.keyring = DeviceKeyring(store: InMemoryDeviceKeyStore(),
                                         provider: SoftwareDeviceKeyProvider(verifier: verifier))
        env.push.now = { clock.now }
        if let pins { env.push.pins = pins }
        if let masks { env.push.formMasks = masks }
        let model = AppModel(env: env)
        model.push.confirms.retry = CallRetry(now: { clock.now }, sleep: { _ in })
        model.push.confirms.showSleep = { _ in }
        await model.seedFake(hub, at: Date())
        model.restartFromSavedHubs()
        await model.start()
        await model.push.registrar.idle()
        let app = ConfirmApp(model: model, hub: hub, clock: clock, verifier: verifier, scripted: line)
        if keys {
            let active = try #require(model.active)
            let target = try #require(model.push.target(active))
            try await model.push.confirms.enable(active, registrar: model.push.registrar, target: target)
            // The fake module's logins stand for ones saved on this iPhone: sealed and signed by its keys.
            await hub.usePhone(model.push.parts.keyring, entry: try #require(model.push.confirms.entry(for: active)))
        }
        return app
    }

    // MARK: Keys

    @Test func turningConfirmationsOnRegistersProvenKeysWithTheDevice() async throws {
        let app = try await Self.make(keys: false)
        #expect(app.center.record(for: app.active) == nil)
        #expect(await app.hub.askConfirm(.plain) == nil, "no device can confirm yet")
        let target = try #require(app.model.push.target(app.active))
        #expect(target.confirm)
        try await app.center.enable(app.active, registrar: app.model.push.registrar, target: target)
        let record = try #require(app.center.record(for: app.active))
        let mine = try #require(try await app.hub.devices().first { $0.id == record.deviceID })
        #expect(mine.keys?.sign == record.signFingerprint && mine.keys?.agree == record.agreeFingerprint)
        #expect(app.verifier.count == 1, "one Face ID made and proved them")

        // A later put (a launch) carries them again; new keys replace them.
        app.model.push.registrar.register(target)
        await app.model.push.registrar.idle()
        try await app.center.enable(app.active, registrar: app.model.push.registrar, target: target)
        let renewed = try #require(app.center.record(for: app.active))
        #expect(renewed.signKID != record.signKID)
        #expect(try await app.hub.devices().first { $0.id == record.deviceID }?.keys?.sign == renewed.signFingerprint)
    }

    // MARK: Approving

    @Test func aNewReceiverIsTrustedInAStepOfItsOwnThenTheValuesReachIt() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.login)
        #expect(sheet.phase == .ready && sheet.canApprove)
        #expect(sheet.request?.item.code.count == 4 && sheet.request?.expected.first?.key == "site")
        guard case .new = sheet.status else { Issue.record("a new receiver: \(sheet.status)"); return }
        await sheet.approve()
        #expect(sheet.phase == .trusting)
        #expect(sheet.trusted.isEmpty && sheet.trustWarning == nil, "the module's first receiver: no warning")
        #expect(app.verifier.count == 1, "no Face ID before the trust step")
        await sheet.trust()
        #expect(sheet.phase == .done(.sent("Mac (Paseo)")))
        #expect(app.verifier.count == 2, "one Face ID for trust and approval")
        let result = await app.result(sheet)
        #expect(result?.state == "approved" && result?.signed == true)
        #expect(result?.envelope?.values == FakeHub.fakeLogin)
        #expect(app.center.pins(app.hub.origin).map(\.receiver) == ["rcv_mac_1"])

        // The next request of that receiver goes straight to Face ID.
        let next = try await app.ask(.login)
        guard case .pinned = next.status else { Issue.record("pinned: \(next.status)"); return }
        await next.approve()
        #expect(next.phase == .done(.sent("Mac (Paseo)")))
    }

    // MARK: A mint

    @Test func aMintShowsWhatItSavesThenItsBundleAndValuesGoOutWithOneFaceID() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.signup)
        #expect(sheet.phase == .ready && sheet.canApprove)
        let facts = try #require(sheet.mintFacts)
        #expect(facts.given.map(\.key) == ["site", "alias", "login"] && facts.given.first?.isWebsite == true)
        #expect(facts.given.last?.value == "alice@example.com")
        #expect(facts.made.map(\.key) == ["password"] && facts.made.first?.length == 20)
        guard case .new = sheet.status else { Issue.record("a new receiver: \(sheet.status)"); return }
        await sheet.approve()
        #expect(sheet.phase == .trusting)
        await sheet.trust()
        #expect(sheet.phase == .done(.sent("Mac (Paseo)")))
        #expect(app.verifier.count == 2, "one Face ID for trust, the password and the approval")
        let result = await app.result(sheet)
        #expect(result?.state == "approved" && result?.signed == true && result?.bundle != nil)
        #expect(result?.envelope?.values["login"] == "alice@example.com")
        #expect(result?.envelope?.values["password"]?.utf8.count == 20)
        #expect(app.center.pins(app.hub.origin).map(\.receiver) == ["rcv_mac_1"])
    }

    @Test func aMintThisIPhoneCannotMakeIsRefusedBeforeFaceID() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.signupRules)
        #expect(sheet.mintFacts == nil)
        #expect(await eventually { sheet.phase == .done(.failed(.rules)) })
        let result = await app.result(sheet)
        #expect(result?.state == "failed" && result?.reason == "rules" && result?.signed == false)
        #expect(app.verifier.count == 1, "only the keys' own Face ID")
    }

    @Test func notTrustingANewReceiverDeniesItUntrusted() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.login)
        await sheet.approve()
        await sheet.distrust()
        #expect(sheet.phase == .done(.denied))
        let result = await app.result(sheet)
        #expect(result?.state == "denied" && result?.reason == "untrusted" && result?.signed == false)
        #expect(app.center.pins(app.hub.origin).isEmpty)
    }

    @Test func denyingSendsAnUnsignedDenialWithoutFaceID() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.plain)
        await sheet.deny()
        #expect(sheet.phase == .done(.denied))
        #expect(await app.result(sheet)?.state == "denied")
        #expect(app.verifier.count == 1, "only the keys' own Face ID")
    }

    @Test func anExpiredRequestCannotBeApprovedAndSendsNothing() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.plain, lifetime: 60)
        #expect(sheet.remaining(at: app.clock.now) == 60)
        app.clock.advance(61)
        sheet.tick()
        #expect(sheet.phase == .done(.expired))
        await sheet.approve()
        #expect(sheet.phase == .done(.expired))
        #expect(await app.result(sheet)?.state == "expired")
        #expect(app.verifier.count == 1)
    }

    @Test func anExpectTheSavedDataDoesNotHoldIsRefusedSigned() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.mismatch)
        await sheet.approve()
        await sheet.trust()
        #expect(sheet.phase == .done(.failed(.mismatch)))
        let result = await app.result(sheet)
        #expect(result?.state == "failed" && result?.reason == "mismatch" && result?.signed == true)
        #expect(result?.envelope == nil)
    }

    @Test func aReceiverWhoseTrustedKeyChangedIsRefusedAtOnce() async throws {
        let app = try await Self.make()
        let stranger = P256.Signing.PrivateKey().publicKey.x963Representation
        try app.model.push.parts.pins.save(ReceiverPin(origin: app.hub.origin, module: "school", receiver: "rcv_mac_1",
                                                       identity: ConfirmFormat.encode(stranger), name: "Mac",
                                                       pinnedAt: app.clock.now))
        let sheet = try await app.ask(.login)
        guard case .changed = sheet.status else { Issue.record("changed: \(sheet.status)"); return }
        #expect(await eventually { sheet.phase == .done(.failed(.receiverChanged)) })
        let result = await app.result(sheet)
        #expect(result?.state == "failed" && result?.reason == "receiver_changed" && result?.envelope == nil)
        #expect(app.verifier.count == 1, "refused without Face ID")
        // The pin stays the person's.
        #expect(app.center.pins(app.hub.origin).first?.identity == ConfirmFormat.encode(stranger))
    }

    /// SR1's M1 on the phone: a bundle sealed to this iPhone's public agree key by someone else (the fake module here,
    /// a lying hub in life), with the right binding and a signature of its own. It is refused at once, before Face ID
    /// and before the trust step, nothing is opened or trusted, and the person is warned.
    @Test func aBundleThisIPhoneDidNotSignIsRefusedAtOnceAndThePersonWarned() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.forged)
        let record = try #require(app.center.record(for: app.active))
        #expect(sheet.request?.item.bundle.flatMap { DeviceBundle.kid(of: $0.value) } == record.agreeKID,
                "sealed to this iPhone's own key")
        #expect(await eventually { sheet.phase == .done(.forged) })
        let result = await app.result(sheet)
        #expect(result?.state == "failed" && result?.reason == "open" && result?.envelope == nil)
        #expect(app.verifier.count == 1, "refused without Face ID")
        #expect(app.center.pins(app.hub.origin).isEmpty, "its receiver was not trusted")

        // The phone's own bundle for the same receiver still goes through.
        let own = try await app.ask(.login)
        guard case .new = own.status else { Issue.record("a new receiver: \(own.status)"); return }
        await own.approve()
        await own.trust()
        #expect(own.phase == .done(.sent("Mac (Paseo)")))
    }

    @Test func showOpensTheValuesOnThisScreenAndForgetsThem() async throws {
        let app = try await Self.make()
        app.center.showSleep = { _ in try? await Task.sleep(for: .seconds(30)) }
        let sheet = try await app.ask(.show)
        #expect(sheet.request?.showSeconds == 15)
        await sheet.approve()
        guard case .showing = sheet.phase else { Issue.record("showing: \(sheet.phase)"); return }
        #expect(Dictionary(uniqueKeysWithValues: sheet.shown.map { ($0.key, $0.value) })
                == FakeHub.fakeLogin.merging(FakeHub.fakeBound) { a, _ in a })
        let result = await app.result(sheet)
        #expect(result?.state == "approved" && result?.envelope == nil, "nothing but the decision")
        sheet.hideShown()
        #expect(sheet.shown.isEmpty && sheet.phase == .done(.shown))
    }

    @Test func theShownValuesHideByThemselves() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.show)
        await sheet.approve()
        #expect(await eventually { sheet.phase == .done(.shown) })
        #expect(sheet.shown.isEmpty)
    }

    @Test func aCancelledFaceIDLeavesTheRequestOpen() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.plain)
        app.verifier.cancel(true)
        await sheet.approve()
        #expect(sheet.phase == .ready)
        #expect(await app.result(sheet)?.state == "open")
        app.verifier.cancel(false)
        await sheet.approve()
        #expect(sheet.phase == .done(.approved))
    }

    @Test func anotherDeviceDecidingFirstIsShown() async throws {
        let app = try await Self.make()
        let sheet = try await app.ask(.plain)
        try await app.hub.denyConfirm(id: sheet.ref.id)
        await sheet.approve()
        #expect(sheet.phase == .done(.decided("denied")))
    }

    @Test func anIPhoneWithoutKeysCanOnlyDeny() async throws {
        let app = try await Self.make()
        let id = try #require(await app.hub.askConfirm(.plain))
        let push = try #require(await app.hub.sentPushes().last { $0.payload.id == id })
        let record = try #require(app.center.record(for: app.active))
        app.model.push.parts.keyring.forget(deviceID: record.deviceID)
        await app.model.push.openNotification(push.dictionary)
        let sheet = try #require(app.center.sheet)
        #expect(await eventually { sheet.phase == .ready })
        #expect(!sheet.canApprove && sheet.denyOnly == .noKeys)
        await sheet.approve()
        #expect(sheet.phase == .ready)
    }

    @Test func aSettledRequestOpensAsSettled() async throws {
        let app = try await Self.make()
        let id = try #require(await app.hub.askConfirm(.plain))
        try await app.hub.denyConfirm(id: id)
        let push = try #require(await app.hub.sentPushes().last { $0.payload.id == id })
        await app.model.push.openNotification(push.dictionary)
        let sheet = try #require(app.center.sheet)
        #expect(await eventually { sheet.phase == .done(.settled("denied")) })
    }

    // MARK: The banner

    @Test func theBannerListsWhatWaitsAndOpensItWithThisIPhonesCapability() async throws {
        let app = try await Self.make()
        let id = try #require(await app.hub.askConfirm(.login))
        await app.center.refreshPending(app.active)
        #expect(app.center.pending.map(\.id) == [id])
        let device = app.center.entry(for: app.active)?.deviceID
        await app.center.open(try #require(app.center.pending.first), on: app.active, device: device)
        let sheet = try #require(app.center.sheet)
        #expect(sheet.phase == .ready && sheet.canApprove)
        await sheet.deny()
        #expect(sheet.phase == .done(.denied))
        #expect(app.center.pending.isEmpty)

        // Not sent to this iPhone: only the session's denial.
        let other = try #require(await app.hub.askConfirm(.plain))
        await app.center.refreshPending(app.active)
        await app.center.open(try #require(app.center.pending.first), on: app.active, device: nil)
        let only = try #require(app.center.sheet)
        #expect(!only.canApprove && only.denyOnly == .otherDevice)
        await only.deny()
        #expect(only.phase == .done(.denied))
        #expect(await app.hub.confirmResult(id: other)?.state == "denied")
    }

    // MARK: The notification

    @Test func theNotificationShowsTheTitleTheHubsNameAndTheCodeTimeSensitive() async throws {
        let app = try await Self.make()
        let id = try #require(await app.hub.askConfirm(.plain))
        let push = try #require(await app.hub.sentPushes().last { $0.payload.id == id })
        let opened = try PushOpener(store: app.model.push.parts.store, bundle: PushConfig.appBundle).open(push.dictionary)
        let content = AlertContent(opened, words: AlertWords(testTitle: "", testBody: ""))
        #expect(content.title == "Send the message?")
        #expect(content.subtitle == "\(push.payload.moduleName ?? "") · school", "the module's id after its name")
        #expect(content.body == "Code \(push.payload.code ?? "-"). Tap to review.")
        #expect(content.timeSensitive && content.thread == "school", "the hub marked the first ones urgent")
        #expect(!content.body.contains("Bella"), "the lines never travel in the push")

        // Past the hub's few time-sensitive ones of an hour, the phone does not break through Focus either.
        var last: AlertContent?
        for _ in 0..<3 {
            let more = try #require(await app.hub.askConfirm(.plain))
            try await app.hub.denyConfirm(id: more)
            let p = try #require(await app.hub.sentPushes().last { $0.payload.id == more })
            last = AlertContent(try PushOpener(store: app.model.push.parts.store, bundle: PushConfig.appBundle)
                .open(p.dictionary), words: AlertWords(testTitle: "", testBody: ""))
        }
        #expect(last?.timeSensitive == false)
    }

    // MARK: Trust warnings (SR1 M3)

    @Test func aNewReceiverNamedLikeATrustedOneIsWarnedAbout() async throws {
        let app = try await Self.make()
        let stranger = P256.Signing.PrivateKey().publicKey.x963Representation
        let twin = ReceiverPin(origin: app.hub.origin, module: "school", receiver: "rcv_mac_0",
                               identity: ConfirmFormat.encode(stranger), name: "mac (paseo) ", pinnedAt: app.clock.now)
        try app.model.push.parts.pins.save(twin)
        try app.model.push.parts.pins.save(ReceiverPin(origin: app.hub.origin, module: "notes", receiver: "rcv_x",
                                                       identity: "x", name: "Mac (Paseo)", pinnedAt: app.clock.now))
        let sheet = try await app.ask(.login)
        guard case .new = sheet.status else { Issue.record("new: \(sheet.status)"); return }
        await sheet.approve()
        #expect(sheet.phase == .trusting)
        #expect(sheet.trusted.map(\.receiver) == ["rcv_mac_0"], "this module's receivers only")
        #expect(sheet.trustWarning == .sameName(twin))
        await sheet.distrust()
        #expect(sheet.phase == .done(.denied))
        #expect(await app.result(sheet)?.reason == "untrusted")
    }

    @Test func aModuleGettingAnotherReceiverWhileOneIsTrustedIsWarnedAbout() async throws {
        let app = try await Self.make()
        try app.model.push.parts.pins.save(ReceiverPin(origin: app.hub.origin, module: "school", receiver: "rcv_b",
                                                       identity: "y", name: "Bella's Mac", pinnedAt: app.clock.now))
        let sheet = try await app.ask(.login)
        await sheet.approve()
        #expect(sheet.trustWarning == .another)
        await sheet.trust()
        #expect(sheet.phase == .done(.sent("Mac (Paseo)")), "the person may still trust it")
    }

    @Test func namesAPersonReadsAsOneAreTheSame() {
        #expect(ConfirmSheetModel.sameName("Mac (Paseo)", " mac (paseo)"))
        #expect(ConfirmSheetModel.sameName("Café", "cafe"))
        #expect(ConfirmSheetModel.sameName("Ｍac", "Mac"), "full-width")
        #expect(!ConfirmSheetModel.sameName("Mac (Paseo)", "Mac (Work)"))
        // A number a service adds to a name that is taken (SR3 L4).
        #expect(ConfirmSheetModel.sameName("macbook-pro", "macbook-pro-2"))
        #expect(ConfirmSheetModel.sameName("MacBook-Pro-3", "macbook-pro-12"))
        #expect(!ConfirmSheetModel.sameName("macbook-pro", "macbook"))
        #expect(!ConfirmSheetModel.sameName("mac-mini", "mac"))
        #expect(!ConfirmSheetModel.sameName("-2", "-3"), "a name that is only a number stays itself")
    }

    /// What nobody sees in a name makes no other name of it, wherever it stands: also at its end, where it would hide
    /// the space or the number before it.
    @Test(arguments: [0x200D, 0x200C, 0x3164, 0x115F, 0x1160, 0xFFA0, 0x2800, 0x200B, 0x00AD, 0xFE0F, 0x202E, 0x0007])
    func aCharacterNobodySeesMakesNoOtherName(code: Int) throws {
        let unseen = String(try #require(Unicode.Scalar(code)))
        for name in ["mac\(unseen)book-pro", "\(unseen)macbook-pro", "macbook-pro\(unseen)", "macbook-pro \(unseen)",
                     "macbook-pro-2\(unseen)", "macbook-pro-\(unseen)2", "macbook-pro\(unseen)-2",
                     "macbook-pro-2 \(unseen)"] {
            #expect(ConfirmSheetModel.sameName(name, "macbook-pro"), "\(name.debugDescription)")
            #expect(ConfirmSheetModel.sameName("MacBook-Pro", name), "\(name.debugDescription)")
        }
        #expect(!ConfirmSheetModel.sameName("Mac (Paseo)\(unseen)", "Mac (Work)"))
        #expect(!ConfirmSheetModel.sameName("mac\(unseen)book", "mac book"), "a space is seen")
        #expect(!ConfirmSheetModel.sameName("-2\(unseen)", "-3"))
    }

    @Test func aSpaceOfAnotherKindLooksLikeASpace() {
        #expect(ConfirmSheetModel.sameName("Mac\u{A0}(Paseo)", "Mac (Paseo)"))
        #expect(!ConfirmSheetModel.sameName("Mac\u{A0}(Paseo)", "Mac(Paseo)"))
    }

    // MARK: This iPhone failing on its own (SR1 L4)

    /// Pins whose reads or saves fail on demand, as a Keychain does while the phone locks.
    final class FlakyPins: ReceiverPinStore, @unchecked Sendable {
        private let lock = NSLock()
        private var reads = false
        private var saves = false
        let inner = InMemoryReceiverPinStore()
        func failReads(_ on: Bool) { lock.withLock { reads = on } }
        func failSaves(_ on: Bool) { lock.withLock { saves = on } }

        func pin(origin: HubOrigin, module: String, receiver: String) throws -> ReceiverPin? {
            if lock.withLock({ reads }) { throw KeychainError(status: -25308) }
            return try inner.pin(origin: origin, module: module, receiver: receiver)
        }

        func pins(origin: HubOrigin) throws -> [ReceiverPin] {
            if lock.withLock({ reads }) { throw KeychainError(status: -25308) }
            return try inner.pins(origin: origin)
        }

        func save(_ pin: ReceiverPin) throws {
            if lock.withLock({ saves }) { throw KeychainError(status: -25308) }
            try inner.save(pin)
        }

        func delete(origin: HubOrigin, module: String, receiver: String) throws {
            try inner.delete(origin: origin, module: module, receiver: receiver)
        }
    }

    @Test func aPinThatCannotBeSavedKeepsTheKeysAndSendsNothing() async throws {
        let pins = FlakyPins()
        let app = try await Self.make(pins: pins)
        let record = try #require(app.center.record(for: app.active))
        let sheet = try await app.ask(.login)
        await sheet.approve()
        pins.failSaves(true)
        await sheet.trust()
        #expect(sheet.phase == .problem(.notSent))
        #expect(app.center.record(for: app.active) == record, "the keys stay")
        #expect(await app.result(sheet)?.state == "open", "nothing was sent")
        #expect(try pins.pins(origin: app.hub.origin).isEmpty, "nothing was trusted")

        pins.failSaves(false)
        sheet.tryAgain()
        #expect(sheet.phase == .ready)
        await sheet.approve()
        await sheet.trust()
        #expect(sheet.phase == .done(.sent("Mac (Paseo)")))
    }

    @Test func aPinThatCannotBeReadIsNeverTakenForANewReceiver() async throws {
        let pins = FlakyPins()
        let app = try await Self.make(pins: pins)
        pins.failReads(true)
        let sheet = try await app.ask(.login)
        #expect(sheet.status == .unknown)
        await sheet.approve()
        #expect(sheet.phase == .problem(.notSent))
        #expect(app.verifier.count == 1, "no Face ID, nothing sent")
        #expect(await app.result(sheet)?.state == "open")

        pins.failReads(false)
        sheet.tryAgain()
        await sheet.approve()
        guard case .new = sheet.status else { Issue.record("new: \(sheet.status)"); return }
        #expect(sheet.phase == .trusting)
    }
}
