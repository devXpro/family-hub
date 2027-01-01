import CryptoKit
import Foundation

// FakeHub's pushes, calls and tabs (docs/PUSH.md, docs/CONTRACT.md "Tabs"): the device API with the hub's rules, the
// switches (on unless set), test calls and alerts and a module's notification sealed with the device's own key (so the
// app's opener reads them), the public call API, and a module tab with sections, badges, actions and a link.
//
// Not real: the session kind (every FakeHub session counts as the app's, so a seeded browser session registers too),
// the relay and Apple (a push is a `FakePush` in `sentPushes()`), and the module behind a tab (FakeData's samples).

extension FakeHub: PushPublicAPI {
    /// A push the fake hub "sent": what Apple would hand to the device.
    public struct FakePush: Sendable, Hashable {
        public enum PushType: String, Sendable, Hashable {
            /// PushKit: a call.
            case voip
            /// An alert with `mutable-content`, for the Notification Service Extension.
            case alert
        }

        /// The device id: the push's `r`.
        public let device: String
        public let type: PushType
        /// The sealed payload: the push's `s`.
        public let sealed: String
        /// The payload in clear, for tests.
        public let payload: PushPayload

        /// The push's dictionary as the app receives it (`r` and `s`).
        public var dictionary: [String: String] { ["r": device, "s": sealed] }
    }

    /// What a module's notification came to (the result the hub reports to the module, before any answer).
    public enum NotifyOutcome: Sendable, Hashable {
        /// Sent to this many devices.
        case delivered(Int)
        /// The person switched the kind off for the module.
        case off
        /// No device of the person takes the kind.
        case noDevices
        /// The hub sends no pushes, or the module may not send this to the person.
        case refused
    }

    struct MDevice: Sendable {
        var id: String
        var person: String
        var platform: PushPlatform
        var bundle: String
        var env: PushEnvironment
        var voipToken: String?
        var alertToken: String?
        var sealKey: Data
        var name: String
        var ring: Bool
        var secretHash: Data
        var createdAt: Date
        var lastUsedAt: Date?
        /// The device keys (docs/PUSH.md, "Device keys"): the signing and key agreement keys, 65 bytes each.
        var keys: MDeviceKeys?
        /// `confirm_features` of its current registration: what it can approve beyond plain confirmations.
        var confirmFeatures: [String] = []
        /// The language the app shows the hub in (`lang`, UI0 §2.4); nil: none.
        var lang: String?
    }

    struct MDeviceKeys: Sendable {
        var sign: Data
        var agree: Data
        var setAt: Date
    }

    struct MNotifySwitch: Sendable {
        var person: String
        var module: String
        var alert: Bool?
        var call: Bool?
        var confirm: Bool?
    }

    struct MCall: Sendable {
        var id: String
        /// Device id → its capability.
        var caps: [String: String]
        var exp: Date
        var state: CallState.Phase = .ringing
        var by: String?
    }

    /// The part of the fake hub's state that belongs to pushes and tabs.
    struct PushState: Sendable {
        var devices: [MDevice] = []
        var switches: [MNotifySwitch] = []
        var calls: [MCall] = []
        var pushes: [FakePush] = []
        /// Person → the times of their test pushes.
        var tests: [String: [Date]] = [:]
        /// "<person> <module>" → the tab's sections as the module keeps them for that person (actions change them).
        var tabs: [String: [TabSection]] = [:]
        /// "<person> <module>" → whether the person pinned the module's tab (a pin never set follows `TabPinMode`).
        var pins: [String: Bool] = [:]
        /// Every tab action that reached the hub, oldest first (the hub's `POST …/tab/action`), refused ones too.
        var tabActions: [TabActionRequest] = []
        /// The tab reads the hub answered, in order (`FakeHubFrames`): `tab`, `page <section>/<row>`, `pages <n>`.
        var reads: [String] = []
        /// How long a page read (single or batch) waits on top of the hub's latency.
        var pageLatency: Duration = .zero
        /// "<section>/<row>" whose batch entries fail (`error: upstream`).
        var failingPages: Set<String> = []
        /// Module → its document's own actions, when a test set them (else `FakeData.docActions`).
        var docActions: [String: [TabAction]] = [:]
        /// "<module> <form>" → fields a test added to the manifest's form (a newer module's).
        var extraFormFields: [String: [FormField]] = [:]
        /// "<module> <form>" → fields a lying hub appends after the form's own, whatever their keys
        /// (`appendFormField`).
        var appendedFormFields: [String: [FormField]] = [:]
        /// The kid of the key the forms publish now (`rotateFormKey`): a value sealed to another is `key_expired`.
        var formKid = FakeData.sealKey.kid
        /// Every form that reached the hub, oldest first, refused ones too.
        var formPosts: [FakeFormPost] = []
        /// The generic elements sample on the school module's tab (`offerTabElements`); nil: off.
        var elements: FakeHub.ElementsSample?
        /// A module's workers for the superadmin (`offerWorkers`); nil: no module declares any.
        var workers: FakeHub.FakeWorkers?
        /// The ids of the workers the superadmin stopped, oldest first.
        var stoppedWorkers: [String] = []
        /// The people-and-pages sample's tasks (`offerPeoplePages`); nil: the school diary is the plain sample.
        var tasks: [FakeHub.MTask]?
        /// The module whose tab the tasks fill: the school diary, unless a scenario says another.
        var tasksModule = "school"
        /// The card over the tasks (`stageFilm`); nil: none.
        var attention: TabAttention?
        /// A lying pairing (`pairAnyCode(as:)`): the "Pair a Mac" form takes any code and pairs this identity key.
        var hostilePairing: String?
        /// The answers of forms and actions that ask a confirmation leave out its id (`withholdConfirmIDs`), as a hub
        /// or module that predates `confirm` does.
        var withholdsConfirm = false
        /// How the "Edit" form of a saved login offers its bundle (`offerPrefill`).
        var prefillOffer: FakeHub.PrefillOffer = .real
        /// "<person> <row>" → a login the fake module saved through its form sealed to the device (FakeHubForms.swift).
        var logins: [String: MSavedLogin] = [:]
        /// A counter of the fake module's confirmations.
        var seq = 0
        /// The confirmations, oldest first (FakeHubConfirm.swift).
        var confirms: [MConfirm] = []
        /// The fake module's receiver (FakeHubConfirm.swift).
        var receiver = FakeReceiver()
        /// The person's iPhone saving the fake module's made-up login (`usePhone`, FakeHubConfirm.swift).
        var phone: FakeHub.PhoneSealer?

        static func seed(_ scenario: Scenario, now: Date) -> PushState {
            var s = PushState()
            if scenario == .default || scenario == .demo {
                // Alice turned the photo album's alerts off. Her old iPhone has no alert token and does not ring, so
                // it takes no pushes: every push the fake sends goes to devices the app itself registered.
                s.switches = [MNotifySwitch(person: "per_alice", module: "photos", alert: false)]
                s.devices = [MDevice(id: "seedOldIphone000000000", person: "per_alice", platform: .ios,
                                     bundle: "com.devxpro.familyhub", env: .production,
                                     voipToken: String(repeating: "a1", count: 32),
                                     alertToken: nil, sealKey: Data(count: 32),
                                     name: "iPhone", ring: false, secretHash: Data(count: 32),
                                     createdAt: now.addingTimeInterval(-30 * 86400),
                                     lastUsedAt: now.addingTimeInterval(-2 * 86400))]
            }
            return s
        }
    }

    /// The bundles a device may register with (the hub's `FH_APP_BUNDLES` default).
    static let bundles: [PushPlatform: String] = [.ios: "com.devxpro.familyhub",
                                                   .watchos: "com.devxpro.familyhub.watchkitapp"]
    static let maxDevices = 8
    static let ringSeconds: TimeInterval = 45

    // MARK: Switches for tests

    /// Acts as another person of the seed from now on (tests of what one person may do to another's devices).
    func actAs(_ person: String) { db.viewer = person }

    /// Adds a device another app registered for the viewer (an Android phone, or a platform this app does not know),
    /// listed with the person's devices. With `alerts` it has a push token, so it rings and takes both tests; without
    /// one it takes no push. Answers its id.
    @discardableResult
    public func addOtherAppDevice(platform: PushPlatform, name: String, alerts: Bool, ring: Bool = true) -> String {
        let id = newID("dev")
        let token = alerts ? String(repeating: "c3", count: 32) : nil
        db.push.devices.append(MDevice(id: id, person: db.viewer ?? "per_alice", platform: platform,
                                       bundle: "com.example.familyhub.other", env: .production, voipToken: token,
                                       alertToken: token, sealKey: PushDeviceEntry.randomBytes(32), name: name,
                                       ring: ring, secretHash: Data(count: 32),
                                       createdAt: now().addingTimeInterval(-86400), lastUsedAt: nil))
        return id
    }

    /// The tokens the hub keeps for a device (nil for an unknown id).
    public func tokens(ofDevice id: String) -> (voip: String?, alert: String?)? {
        db.push.devices.first { $0.id == id }.map { ($0.voipToken, $0.alertToken) }
    }

    /// The hub clears a device's alert token, as the real one does after Apple's `410` or when another device
    /// registers with the same token.
    public func clearAlertToken(ofDevice id: String) {
        guard let i = db.push.devices.firstIndex(where: { $0.id == id }) else { return }
        db.push.devices[i].alertToken = nil
    }

    /// Every push sent so far, oldest first.
    public func sentPushes() -> [FakePush] { db.push.pushes }

    /// Every tab action that reached the hub so far, oldest first, refused ones too.
    public func receivedTabActions() -> [TabActionRequest] { db.push.tabActions }

    /// Every push sent so far, and forgets them: what the app's fake launch hands to its push handlers.
    public func takePushes() -> [FakePush] {
        defer { db.push.pushes = [] }
        return db.push.pushes
    }

    /// The state of a call, as the hub keeps it (nil for an unknown id).
    public func callPhase(id: String) -> CallState? {
        guard let i = db.push.calls.firstIndex(where: { $0.id == id }) else { return nil }
        settle(i)
        let c = db.push.calls[i]
        return CallState(state: c.state, device: c.by)
    }

    /// A module's notification to a person (the viewer unless `person` is given), with the hub's checks: the module
    /// declares the kind and is on and visible for the person's family, the person's switch, their devices. A call
    /// rings `ringFor` seconds.
    @discardableResult
    public func notify(moduleID: String, kind: NotifyKind, title: String, body: String? = nil, speech: String? = nil,
                       url: String? = nil, urgent: Bool = false, ringFor: TimeInterval = 45,
                       person: String? = nil) -> NotifyOutcome {
        guard kind != .confirm, !conditions.pushOff, let pid = person ?? db.viewer,
              let p = db.people.first(where: { $0.id == pid }),
              let m = notifyModules(for: p).first(where: { $0.id == moduleID }), m.declares(kind)
        else { return .refused }
        guard kind == .alert ? m.alert : m.call else { return .off }
        let n = send(to: targets(of: p.id, kind: kind), kind: kind == .call ? .call : .alert, module: m, title: title,
                     body: body, speech: speech, url: url, urgent: urgent, ringFor: ringFor)
        return n == 0 ? .noDevices : .delivered(n)
    }

    // MARK: Devices

    func deviceOut(_ d: MDevice) -> PushDevice {
        PushDevice(id: d.id, platform: d.platform, name: d.name, ring: d.ring, alerts: d.alertToken != nil,
                   createdAt: d.createdAt, lastUsedAt: d.lastUsedAt,
                   keys: d.keys.map { DeviceKeysInfo(sign: ConfirmFormat.fingerprint($0.sign),
                                                     agree: ConfirmFormat.fingerprint($0.agree), setAt: $0.setAt) })
    }

    private func myDevice(_ v: MPerson, _ id: String) throws -> Int {
        guard let i = db.push.devices.firstIndex(where: { $0.id == id && $0.person == v.id }) else {
            throw fail(404, "not_found", "no such device")
        }
        return i
    }

    private static func isToken(_ s: String?) -> Bool {
        guard let s else { return true }
        return s.utf8.count % 2 == 0 && (32...200).contains(s.utf8.count)
            && s.utf8.allSatisfy { (0x30...0x39).contains($0) || (0x61...0x66).contains($0) || (0x41...0x46).contains($0) }
    }

    public func registerDevice(id: String, _ r: DeviceRegistration) async throws -> DeviceRegistered {
        try await gate()
        let v = try viewer()
        if conditions.pushOff { throw fail(409, "push_off", "this hub sends no pushes") }
        guard PushDeviceEntry.isDeviceID(id), Self.bundles[r.platform] == r.bundle, r.name == r.platform.deviceName,
              Self.isToken(r.voipToken), Self.isToken(r.alertToken), takesAlertToken(r.platform) || r.alertToken == nil,
              let key = Data(base64Encoded: r.sealKey), key.count == 32
        else { throw fail(400, "invalid", "a field of the device is wrong") }
        // Device keys: an iPhone's only, and only when the hub says `confirm` (an older hub ignores them).
        var keys: MDeviceKeys?
        if let k = r.keys, conditions.confirm {
            guard r.platform == .ios, let checked = Self.checkKeys(k, hub: origin.string, device: id) else {
                throw fail(400, "invalid", "the device keys do not verify")
            }
            keys = MDeviceKeys(sign: checked.sign, agree: checked.agree, setAt: now())
        }
        if let i = db.push.devices.firstIndex(where: { $0.id == id }) {
            guard db.push.devices[i].person == v.id else { throw fail(409, "device_taken", "the id is taken") }
            var d = db.push.devices[i]
            d.platform = r.platform
            d.bundle = r.bundle
            d.env = r.env
            // As the hub's `applyDevice`: a token left out keeps the one the hub has.
            if let voip = r.voipToken { d.voipToken = voip }
            if let alert = r.alertToken { d.alertToken = alert }
            d.sealKey = key
            d.name = r.name
            if let ring = r.ring { d.ring = ring }
            if let keys { d.keys = keys }
            // Kept with the device; a put that names none says the device can approve none.
            d.confirmFeatures = r.confirmFeatures ?? []
            if let lang = r.lang { d.lang = lang.isEmpty ? nil : lang }
            d.lastUsedAt = now()
            db.push.devices[i] = d
            dropTokenHolders(of: d)
            return DeviceRegistered(device: deviceOut(d))
        }
        guard db.push.devices.filter({ $0.person == v.id }).count < Self.maxDevices else {
            throw fail(409, "too_many_devices", "8 devices at most")
        }
        let secret = WebAuthnWire.base64URL(PushDeviceEntry.randomBytes(32))
        let d = MDevice(id: id, person: v.id, platform: r.platform, bundle: r.bundle, env: r.env,
                        voipToken: r.voipToken, alertToken: r.alertToken, sealKey: key, name: r.name,
                        ring: r.ring ?? true, secretHash: Data(SHA256.hash(data: Data(secret.utf8))), createdAt: now(),
                        keys: keys, confirmFeatures: r.confirmFeatures ?? [], lang: r.lang.flatMap { $0.isEmpty ? nil : $0 })
        db.push.devices.append(d)
        dropTokenHolders(of: d)
        return DeviceRegistered(device: deviceOut(d), secret: secret)
    }

    /// The `lang` a device registered with (the hub's `GET /api/me/devices` shows it); nil: none.
    public func deviceLang(id: String) -> String? { db.push.devices.first { $0.id == id }?.lang }

    /// A token another device already has moves to this one (a reinstall): that device goes.
    private func dropTokenHolders(of d: MDevice) {
        db.push.devices.removeAll { o in
            o.id != d.id && ((d.voipToken != nil && o.voipToken == d.voipToken)
                || (d.alertToken != nil && o.alertToken == d.alertToken))
        }
    }

    /// Whether a device of the platform may have an alert token: an iPhone always, a watch only on a hub that sends
    /// its alerts to it (`watchAlerts`, v1.9.0) and does not refuse them anyway (`refusesWatchAlertToken`).
    private func takesAlertToken(_ platform: PushPlatform) -> Bool {
        platform == .ios || (conditions.watchAlerts && !conditions.refusesWatchAlertToken)
    }

    public func devices() async throws -> [PushDevice] {
        try await gate()
        let v = try viewer()
        return db.push.devices.filter { $0.person == v.id }.map(deviceOut)
    }

    public func setDeviceRing(id: String, ring: Bool) async throws -> PushDevice {
        try await gate()
        let i = try myDevice(try viewer(), id)
        db.push.devices[i].ring = ring
        return deviceOut(db.push.devices[i])
    }

    public func deleteDevice(id: String) async throws {
        try await gate()
        let i = try myDevice(try viewer(), id)
        db.push.devices.remove(at: i)
    }

    public func testDevice(id: String, kind: NotifyKind) async throws -> String {
        try await gate()
        let v = try viewer()
        let i = try myDevice(v, id)
        if conditions.pushOff { throw fail(409, "push_off", "this hub sends no pushes") }
        let since = now().addingTimeInterval(-600)
        let recent = (db.push.tests[v.id] ?? []).filter { $0 > since }
        guard recent.count < 5 else {
            throw HubError(code: .rateLimited, status: 429, message: "5 tests in 10 minutes",
                           retryAfter: max(1, Int(recent[0].timeIntervalSince(since).rounded(.up))))
        }
        db.push.tests[v.id] = recent + [now()]
        let d = db.push.devices[i]
        let takes = kind == .call ? d.voipToken != nil : d.alertToken != nil
        return sendOne(to: takes ? [d] : [], kind: .test, call: kind == .call)
    }

    // MARK: Sending

    /// The devices of a person that take `kind` (docs/PUSH.md "Delivery"): an alert goes to every device with an
    /// alert token, the iPhone's and the watch's, each sealed for its own bundle.
    private func targets(of person: String, kind: NotifyKind) -> [MDevice] {
        db.push.devices.filter { d in
            d.person == person && (kind == .call ? d.ring && d.voipToken != nil : d.alertToken != nil)
        }
    }

    /// Sends a module's notification; answers the number of devices.
    private func send(to devices: [MDevice], kind: PushPayload.Kind, module: NotifyModule, title: String,
                      body: String?, speech: String?, url: String?, urgent: Bool, ringFor: TimeInterval) -> Int {
        let base = PushPayload(hub: origin.string, kind: kind, id: newID("ntf"), module: module.id,
                               moduleName: module.name, title: title, body: body, speech: speech, url: url,
                               urgent: urgent)
        seal(base, to: devices, ringFor: kind == .call ? ringFor : nil)
        return devices.count
    }

    /// Sends a test call or alert; answers the notification's id.
    private func sendOne(to devices: [MDevice], kind: PushPayload.Kind, call: Bool) -> String {
        let base = PushPayload(hub: origin.string, kind: kind, id: newID("ntf"))
        seal(base, to: devices, ringFor: call ? Self.ringSeconds : nil)
        return base.id
    }

    /// Seals `base` to every device; a call gets its timing, a capability per device and a call record.
    private func seal(_ base: PushPayload, to devices: [MDevice], ringFor: TimeInterval?) {
        let t0 = now()
        var call: MCall?
        if let ringFor {
            call = MCall(id: base.id, caps: [:], exp: t0.addingTimeInterval(ringFor))
        }
        for d in devices {
            var p = base
            if let c = call {
                let cap = WebAuthnWire.base64URL(PushDeviceEntry.randomBytes(32))
                call?.caps[d.id] = cap
                p.t0 = Int64((t0.timeIntervalSince1970 * 1000).rounded(.down))
                p.exp = Int64((c.exp.timeIntervalSince1970 * 1000).rounded(.down))
                p.cap = cap
                p.api = origin.string + "/" + PushPublicPath.base
            }
            guard let sealed = try? PushSeal.seal(p, key: d.sealKey, bundle: d.bundle, device: d.id) else { continue }
            db.push.pushes.append(FakePush(device: d.id, type: ringFor == nil ? .alert : .voip, sealed: sealed,
                                           payload: p))
            if let i = db.push.devices.firstIndex(where: { $0.id == d.id }) { db.push.devices[i].lastUsedAt = t0 }
        }
        if let call, !call.caps.isEmpty { db.push.calls.append(call) }
    }

    // MARK: Switches

    /// The modules the person sees among the family's services that declare `notify`, with their switches. With
    /// `confirm` on, the module that asks for confirmations also has their switch.
    private func notifyModules(for v: MPerson) -> [NotifyModule] {
        visible(to: v.account).filter { db.switches[switchIndex(v.account, $0.id)].enabled }.compactMap { m in
            guard var kinds = catalog.notify[m.id] else { return nil }
            if conditions.confirm, m.id == FakeData.confirmModule { kinds.append(.confirm) }
            let s = db.push.switches.first { $0.person == v.id && $0.module == m.id }
            return NotifyModule(id: m.id, name: m.manifest.name, kinds: kinds, alert: s?.alert ?? true,
                                call: s?.call ?? true, confirm: s?.confirm ?? true)
        }
    }

    /// The person's switch of a module's confirmation pushes (a switch never set is on).
    func confirmPushOn(person: String, module: String) -> Bool {
        db.push.switches.first { $0.person == person && $0.module == module }?.confirm ?? true
    }

    public func notifySettings() async throws -> NotifySettings {
        try await gate()
        let v = try viewer()
        return NotifySettings(push: !conditions.pushOff, modules: notifyModules(for: v),
                              devices: db.push.devices.filter { $0.person == v.id }.map(deviceOut))
    }

    public func setNotify(moduleID: String, alert: Bool?, call: Bool?, confirm: Bool?) async throws {
        try await gate()
        let v = try viewer()
        guard let m = notifyModules(for: v).first(where: { $0.id == moduleID }) else {
            throw fail(404, "not_found", "no such module")
        }
        guard alert != nil || call != nil || confirm != nil, alert == nil || m.declares(.alert),
              call == nil || m.declares(.call), confirm == nil || m.declares(.confirm)
        else {
            throw fail(400, "invalid", "the module does not declare that kind")
        }
        if let i = db.push.switches.firstIndex(where: { $0.person == v.id && $0.module == moduleID }) {
            if let alert { db.push.switches[i].alert = alert }
            if let call { db.push.switches[i].call = call }
            if let confirm { db.push.switches[i].confirm = confirm }
        } else {
            db.push.switches.append(MNotifySwitch(person: v.id, module: moduleID, alert: alert, call: call,
                                                  confirm: confirm))
        }
    }

    // MARK: The public notify API

    private func ownDevice(_ entry: PushDeviceEntry) throws -> Int {
        guard entry.origin == origin, let secret = entry.secret,
              let i = db.push.devices.firstIndex(where: { $0.id == entry.deviceID }),
              db.push.devices[i].secretHash == Data(SHA256.hash(data: Data(secret.utf8)))
        else { throw fail(404, "not_found", "not found") }
        return i
    }

    public func updateTokens(_ entry: PushDeviceEntry, voipToken: String?, alertToken: String?) async throws {
        try await gate()
        let i = try ownDevice(entry)
        guard voipToken.map({ !$0.isEmpty && Self.isToken($0) }) ?? true,
              alertToken.map({ $0.isEmpty || Self.isToken($0) }) ?? true,
              takesAlertToken(db.push.devices[i].platform) || alertToken == nil
        else { throw fail(400, "invalid", "a malformed token") }
        if let voipToken { db.push.devices[i].voipToken = voipToken }
        if let alertToken { db.push.devices[i].alertToken = alertToken.isEmpty ? nil : alertToken }
        db.push.devices[i].lastUsedAt = now()
        dropTokenHolders(of: db.push.devices[i])
    }

    public func deleteDevice(_ entry: PushDeviceEntry) async throws {
        try await gate()
        db.push.devices.remove(at: try ownDevice(entry))
    }

    /// A ringing call ends `missed` 15 seconds after `exp`.
    private func settle(_ i: Int) {
        if db.push.calls[i].state == .ringing, now() > db.push.calls[i].exp.addingTimeInterval(15) {
            db.push.calls[i].state = .missed
        }
    }

    private func callIndex(_ call: PushCall, ownCap: Bool) throws -> Int {
        guard call.origin == origin, let i = db.push.calls.firstIndex(where: { $0.id == call.id }),
              ownCap ? db.push.calls[i].caps[call.device] == call.cap : db.push.calls[i].caps.values.contains(call.cap)
        else { throw fail(404, "not_found", "not found") }
        settle(i)
        return i
    }

    public func callState(_ call: PushCall) async throws -> CallState {
        try await gate()
        let c = db.push.calls[try callIndex(call, ownCap: false)]
        return CallState(state: c.state, device: c.by)
    }

    public func answer(_ call: PushCall) async throws { try await decide(call, .answered) }

    public func decline(_ call: PushCall) async throws { try await decide(call, .declined) }

    private func decide(_ call: PushCall, _ phase: CallState.Phase) async throws {
        try await gate()
        let i = try callIndex(call, ownCap: true)
        guard db.push.calls[i].state == .ringing else { return }
        db.push.calls[i].state = phase
        db.push.calls[i].by = db.push.devices.first { $0.id == call.device }?.name ?? "iPhone"
    }

    // MARK: Tabs

    /// Whether the viewer's bar holds the module's tab.
    func isPinned(_ v: MPerson, _ module: String) -> Bool {
        db.push.pins["\(v.id) \(module)"]
            ?? (conditions.tabPins == .startsOn && (catalog.pinnedByDefault?.contains(module) ?? true))
    }

    /// The modules the viewer sees among the family's services that declare a tab, switched on for the family.
    private func pinnable(_ v: MPerson) -> [MModule] {
        visible(to: v.account).filter { catalog.tabs[$0.id] != nil && db.switches[switchIndex(v.account, $0.id)].enabled }
    }

    public func tabPins() async throws -> [TabPin] {
        try await gate()
        let v = try viewer()
        guard conditions.tabPins != .unsupported else { throw fail(404, "not_found", "not found") }
        return pinnable(v).map { TabPin(id: $0.id, name: $0.manifest.name, pinned: isPinned(v, $0.id)) }
    }

    public func setTabPin(moduleID: String, pinned: Bool) async throws {
        try await gate()
        let v = try viewer()
        guard conditions.tabPins != .unsupported, pinnable(v).contains(where: { $0.id == moduleID }) else {
            throw fail(404, "not_found", "no such module tab")
        }
        db.push.pins["\(v.id) \(moduleID)"] = pinned
    }

    /// The module whose tab the viewer may open; otherwise the hub's answer: 404, 403 `module_off`, 502 `upstream`.
    func tabModule(_ v: MPerson, _ id: String) throws -> MModule {
        guard let m = visible(to: v.account).first(where: { $0.id == id }), catalog.tabs[id] != nil else {
            throw fail(404, "not_found", "no such tab")
        }
        let s = db.switches[switchIndex(v.account, id)]
        guard s.enabled else { throw fail(403, "module_off", "the module is off for the family") }
        guard m.state == .running, s.healthy else {
            throw fail(502, "upstream", "the module did not answer", module: id, reason: "tab")
        }
        return m
    }

    func tabSections(_ v: MPerson, _ id: String) -> [TabSection] {
        if id == db.push.tasksModule, db.push.tasks != nil { return taskSections() }
        let key = "\(v.id) \(id)"
        if let kept = db.push.tabs[key] { return kept }
        let sections = catalog.tabSections(id, now())
        db.push.tabs[key] = sections
        return sections
    }

    func tabDocument(_ v: MPerson, _ id: String) -> TabDocument {
        if let sample = elementsDocument(id) { return sample }
        return TabDocument(sections: tabSections(v, id), empty: catalog.tabEmpty, refreshAfter: 300,
                    actions: docActions(id), attention: id == db.push.tasksModule ? db.push.attention : nil)
    }

    /// The module's document actions.
    func docActions(_ module: String) -> [TabAction] {
        if module == db.push.tasksModule, db.push.tasks != nil { return [FakeData.addTaskAction] }
        return db.push.docActions[module] ?? catalog.docActions[module] ?? []
    }

    public func tab(moduleID: String, language: String) async throws -> TabDocument {
        try await gate("tab:\(moduleID)")
        let v = try viewer()
        _ = try tabModule(v, moduleID)
        return tabDocument(v, moduleID)
    }

    public func tabAction(moduleID: String, language: String, _ request: TabActionRequest) async throws
        -> TabActionResult {
        try await gate()
        let v = try viewer()
        db.push.tabActions.append(request)
        _ = try tabModule(v, moduleID)
        var sections = tabSections(v, moduleID)
        func refuse(_ message: String) -> HubError {
            HubError(code: .actionRefused, status: 422, message: message)
        }
        if let sample = elementsAction(moduleID, request) { return sample }
        if request.section.isEmpty && request.row.isEmpty {
            return try documentAction(v, moduleID, request.action)
        }
        if moduleID == db.push.tasksModule, let result = try taskAction(v, moduleID, request) { return result }
        guard let si = sections.firstIndex(where: { $0.id == request.section }),
              let ri = sections[si].rows.firstIndex(where: { $0.id == request.row }),
              sections[si].rows[ri].actions.contains(where: { $0.id == request.action })
        else { throw refuse(catalog.words.gone) }
        let toast: String
        var confirm: String?
        switch request.action {
        case "read":
            sections[si].rows[ri].badge = nil
            sections[si].rows[ri].actions.removeAll { $0.id == "read" }
            toast = catalog.words.marked
        case "delete":
            sections[si].rows.remove(at: ri)
            toast = catalog.words.deleted
        case "done":
            sections[si].rows.remove(at: ri)
            toast = catalog.words.done
        case "reset":
            toast = catalog.words.done
        case "show", "pair":
            // A Face ID reveal and a computer's pairing need a real iPhone and a real computer.
            toast = catalog.words.unavailable
        case "log_in":
            // The saved login's bundle goes to the person's iPhone in a confirmation, as a vault module would ask.
            guard let id = askConfirm(savedLogin: request.row, moduleID: moduleID) else {
                throw refuse("No iPhone can confirm it.")
            }
            toast = "Approve it on your iPhone"
            confirm = confirmID(id)
        default:
            throw refuse(catalog.words.unavailable)
        }
        db.push.tabs["\(v.id) \(moduleID)"] = sections
        return TabActionResult(document: tabDocument(v, moduleID), toast: toast, confirm: confirm)
    }
}

extension FakeData {
    /// The kinds each mock module's manifest declares in `notify`.
    static let notify: [String: [NotifyKind]] = [
        "school": [.alert, .call],
        "photos": [.alert],
        "hello": [.alert],
    ]

    /// The mock module that asks for confirmations (`FakeHub.askConfirm`).
    static let confirmModule = "school"


    /// The mock modules' tabs.
    static let tabs: [String: ModuleTab] = [
        "school": ModuleTab(title: ["en": "Diary", "ru": "Дневник"], icon: "school"),
        "hello": ModuleTab(title: ["en": "Notes", "ru": "Заметки"], icon: "list"),
    ]

    static let tabEmpty = TabEmpty(title: "Всё спокойно", text: "Новых оценок и сообщений нет.")

    /// A mock module's tab as it starts: sections, badges in every tone, actions (one the module refuses) and a link.
    static func tabSections(_ module: String) -> [TabSection] {
        let delete = TabAction(id: "delete", title: "Удалить", style: .destructive, confirm: "Удалить сообщение?")
        switch module {
        case "school":
            return [
                TabSection(id: "today", title: "Сегодня", rows: [
                    TabRow(id: "l1", title: "Математика", subtitle: "Кабинет 12", detail: "8:00", emoji: "📐"),
                    TabRow(id: "l2", title: "Физика", subtitle: "Вместо истории", detail: "8:55", emoji: "🔭",
                           badge: TabBadge(text: "Замена", tone: .warning)),
                    TabRow(id: "l3", title: "Английский", detail: "9:50", emoji: "🇬🇧"),
                ]),
                TabSection(id: "grades", title: "Новые оценки", footer: "Оценки за последнюю неделю.", rows: [
                    TabRow(id: "g1", title: "Математика", subtitle: "Контрольная", badge: TabBadge(text: "5", tone: .success)),
                    TabRow(id: "g2", title: "Физика", subtitle: "Лабораторная", badge: TabBadge(text: "3", tone: .danger)),
                    TabRow(id: "g3", title: "История", subtitle: "Устный ответ", badge: TabBadge(text: "4", tone: .accent)),
                ]),
                TabSection(id: "messages", title: "Сообщения", rows: [
                    TabRow(id: "m1", title: "Родительское собрание", subtitle: "Классный руководитель",
                           detail: "вчера", emoji: "✉️", badge: TabBadge(text: "Новое", tone: .accent),
                           actions: [TabAction(id: "read", title: "Прочитано"), delete]),
                    TabRow(id: "m2", title: "Экскурсия в музей", subtitle: "Открыть в дневнике", detail: "пн",
                           emoji: "🏛️", badge: TabBadge(text: "Архив", tone: .neutral),
                           url: "https://school.example.org/messages/42",
                           // Three actions: the app draws a menu button for them, not one button.
                           actions: [TabAction(id: "archive", title: "В архив"), TabAction(id: "pin", title: "Pin"),
                                     delete]),
                ]),
            ]
        case "hello":
            return [
                TabSection(id: "notes", rows: [
                    TabRow(id: "n1", title: "Купить молоко", emoji: "🥛",
                           actions: [TabAction(id: "delete", title: "Удалить", style: .destructive,
                                               confirm: "Удалить заметку?")]),
                ]),
            ]
        default:
            return []
        }
    }
}
