import CryptoKit
import Foundation

// FakeHub's confirmations (docs/CONTRACT.md "Confirmations", docs/PUSH.md "Confirmations"): a fake module that asks
// (`askConfirm`), with a receiver of its own whose keys it holds, so a test can read what the phone sealed for it; the
// delivery to the iPhones with device keys; the public routes with the hub's checks of an answer (the device, its
// capability, the signature over the request hash, the envelope exactly where one belongs, the expiry); and the
// session's pending list, document and denial.
//
// Not real: the module's outbox and its result (a test reads `confirmResult`), the limits per person, and the web's
// passkey approval.

/// The fake module's receiver: a long-term identity key, and the short-lived key agreement keys it made, kept by
/// their key id (private parts in memory, as a receiver keeps them), so the fake can open what the phone sealed.
struct FakeReceiver: Sendable {
    var id = "rcv_mac_1"
    var name = "Mac (Paseo)"
    /// The identity's raw scalar.
    var identity = P256.Signing.PrivateKey().rawRepresentation
    /// Key id → the short-lived key's raw scalar.
    var keys: [String: Data] = [:]
}

extension FakeHub {
    /// What the fake module asks.
    public enum FakeConfirmKind: String, Sendable, Hashable, CaseIterable {
        /// "Log in to example.com?": a bundle for the receiver, with `expect` on the site.
        case login
        /// "Show the login for example.com?": a bundle shown on the phone for 15 seconds.
        case show
        /// "Send the message?": approve or deny, nothing opened.
        case plain
        /// A bundle for the receiver whose `expect` names another site: the phone must refuse (`mismatch`).
        case mismatch
        /// «Войти в shop.example.net?», a vault's login asked by a browser session (the V03 mock-up): the lines in Russian,
        /// «Через: Браузер (Alice)», `expect` on the site.
        case browserLogin
        /// "Log in to example.com?" with a bundle the fake module forged: sealed to the phone's public agree key with
        /// the right binding, but signed with a key of its own. The phone must refuse it (`open`) and warn.
        case forged
        /// "Create a login on example.com?": a mint for the receiver (the login given, a 20-character password made on
        /// the phone), as vault's sign-up asks. Only iPhones whose registration lists `mint` get it.
        case signup
        /// A sign-up whose password rule no value fits (`min` above `max`): the phone refuses it before Face ID
        /// (`rules`).
        case signupRules
    }

    /// The person's iPhone sealing and signing a bundle for `form` of `person` in `account` at `module`, as it does
    /// when the person saves a form sealed to the device (`DeviceKeyring.sealBundle`); nil when it cannot. It stands
    /// in for a login the person saved on that phone earlier.
    public typealias PhoneSealer = @Sendable (_ bundle: DeviceBundle, _ account: String, _ person: String,
                                              _ module: String, _ form: String) -> String?

    /// Lets the fake module's `login`, `show` and `mismatch` name a bundle the person's iPhone sealed and signed
    /// (`sealer`): only the phone holds its bundle key, so without it they have no bundle to name (`askConfirm` is
    /// nil). `forged` never uses it.
    public func usePhone(_ sealer: PhoneSealer?) {
        db.push.phone = sealer
    }

    /// `usePhone` with the iPhone's own keyring and device entry: `DeviceKeyring.sealBundle`, as its forms do.
    public func usePhone(_ keyring: DeviceKeyring, entry: PushDeviceEntry) {
        let hub = origin.string
        usePhone { bundle, account, person, module, form in
            try? keyring.sealBundle(values: bundle.values, bound: bundle.bound, entry: entry, hub: hub, module: module,
                                    account: account, person: person, form: form)
        }
    }

    /// How a confirmation ended, as the fake module would get it.
    public struct FakeConfirmResult: Sendable, Hashable {
        public let state: String
        public let reason: String
        /// The answer carried a signature that verified.
        public let signed: Bool
        /// What the receiver opened from the envelope (its values), for an approval for a receiver.
        public let envelope: ConfirmEnvelope?
        /// The bundle the phone made, for the approval of a mint.
        public let bundle: String?
    }

    struct MConfirm: Sendable {
        var id: String
        var person: String
        var module: String
        var moduleName: String
        var item: ConfirmItem
        /// Device id → its capability.
        var caps: [String: String]
        var expires: Date
        var state = "open"
        var reason = ""
        var signed = false
        var envelope: ConfirmEnvelope?
        var bundle: String?
        /// When the hub took it, and whether its push broke through Focus (the first 3 of an hour per person and
        /// module, as the hub's `ConfirmUrgentPerHour`).
        var taken = Date.distantPast
        var urgent = false
    }

    /// Confirmations per person and module in an hour that break through Focus (`contract.ConfirmUrgentPerHour`).
    static let confirmUrgentPerHour = 3

    /// The made-up login the fake module's bundles hold (sealed to the phone's own key, as if the person had filled
    /// the module's form on it).
    public static let fakeLogin = ["login": "alice@example.com", "password": "correct horse battery staple"]
    public static let fakeBound = ["site": "https://login.example.com", "alias": "example.com"]

    /// The Mac waiting to be paired on the fake module ("Pair a Mac"): a fixed made-up key, so a test knows its code.
    public static let pairingIdentity: P256.Signing.PrivateKey = {
        let seed = Data(SHA256.hash(data: Data("fake-hub pairing receiver, a test key".utf8)))
        return (try? P256.Signing.PrivateKey(rawRepresentation: seed)) ?? P256.Signing.PrivateKey()
    }()

    /// The waiting Mac's code: its key's fingerprint without spaces, as its QR code holds it.
    public static var pairingCode: String {
        ReceiverCode.of(identity: ConfirmFormat.encode(pairingIdentity.publicKey.x963Representation)) ?? ""
    }

    /// The waiting Mac's name.
    public static let pairingName = "macbook-pro"

    /// A key nobody scanned: what a lying hub or module would have the phone pin in place of the waiting Mac's
    /// (`pairAnyCode(as:)`). A fixed made-up key, so a test knows its code.
    public static let strangerIdentity: P256.Signing.PrivateKey = {
        let seed = Data(SHA256.hash(data: Data("fake-hub stranger receiver, a test key".utf8)))
        return (try? P256.Signing.PrivateKey(rawRepresentation: seed)) ?? P256.Signing.PrivateKey()
    }()

    /// The stranger's public identity key, base64url.
    public static var strangerIdentityKey: String {
        ConfirmFormat.encode(strangerIdentity.publicKey.x963Representation)
    }

    /// The stranger's code, as its QR code would hold it.
    public static var strangerCode: String { ReceiverCode.of(identity: strangerIdentityKey) ?? "" }

    /// The receiver's identity key (65 bytes): what the phone pins.
    public var receiverIdentity: Data {
        (try? P256.Signing.PrivateKey(rawRepresentation: db.push.receiver.identity))?.publicKey.x963Representation
            ?? Data()
    }

    /// The receiver gets a new identity key under the same id (a pinned phone must refuse it).
    public func rotateReceiverIdentity() {
        db.push.receiver.identity = P256.Signing.PrivateKey().rawRepresentation
    }

    /// The fake module asks the viewer (or `person`) to confirm. Delivers a time-sensitive push to each iPhone of the
    /// person with device keys and an alert token (with a bundle, only to the one whose key it is sealed to) and
    /// answers the hub's notification id; nil when no device can confirm (`no_devices`).
    @discardableResult
    public func askConfirm(_ kind: FakeConfirmKind, moduleID: String = "school", person: String? = nil,
                           lifetime: TimeInterval = 120) -> String? {
        ask(.kind(kind), moduleID: moduleID, person: person, lifetime: lifetime)
    }

    /// The fake module pairs a receiver (docs/CONTRACT.md "Pairing a receiver"): a confirmation with `trust` that asks
    /// the person's iPhone to pin `identity` (base64url; by default the waiting Mac's, `pairingIdentity`) for a new
    /// receiver id. Only iPhones whose registration lists `confirm_features: ["trust"]` get it; nil when none can
    /// (`no_devices`).
    @discardableResult
    public func askPairing(identity: String? = nil, name: String = FakeHub.pairingName, moduleID: String = "school",
                           person: String? = nil, lifetime: TimeInterval = 300) -> String? {
        guard !conditions.pushOff, conditions.confirm, let pid = person ?? db.viewer,
              let p = db.people.first(where: { $0.id == pid }),
              let m = visible(to: p.account).first(where: { $0.id == moduleID })
        else { return nil }
        let identity = identity ?? ConfirmFormat.encode(Self.pairingIdentity.publicKey.x963Representation)
        guard let code = ReceiverCode.of(identity: identity) else { return nil }
        let targets = db.push.devices.filter {
            $0.person == pid && $0.platform == .ios && $0.alertToken != nil && $0.keys != nil
                && $0.confirmFeatures.contains(ConfirmTrust.feature)
        }
        db.push.seq += 1
        let n = db.push.seq
        let t0 = now()
        let expires = t0.addingTimeInterval(lifetime)
        let rcv = "rcv_pair_\(n)"
        // The demo's words are a vault's, in the app's language (`FakeData.tr`); the mock's stay as its tests read them.
        let demo = db.scenario.usesDemoData
        let item = ConfirmItem(id: "\(moduleID):pair:\(rcv)", account: p.account, person: pid,
                               title: demo ? FakeData.tr("Connect %@?", name) : "Pair \(name)?",
                               lines: demo ? [FakeData.tr("For: %@", "Paseo")]
                                   : ["Code: \(ReceiverCode.grouped(code))", "For: Paseo"],
                               code: String(code.prefix(4)), requires: ConfirmRequires.device,
                               createdAt: Self.rfc3339(t0), expiresAt: Self.rfc3339(expires),
                               trust: ConfirmTrust(id: rcv, name: name, identity: identity))
        return deliver(item, to: targets, person: pid, module: m, expires: expires, t0: t0)
    }

    /// The fake module asks to log in with a login it saved through its form sealed to the device (row `row` of its
    /// "Logins"): the bundle exactly as the phone sent it, for the receiver, with `expect` on the saved site. Only the
    /// iPhone whose key the bundle is sealed to gets it; nil when that one cannot confirm (or no such login).
    @discardableResult
    public func askConfirm(savedLogin row: String, moduleID: String = "school", person: String? = nil,
                           lifetime: TimeInterval = 120) -> String? {
        guard let pid = person ?? db.viewer, let saved = db.push.logins["\(pid) \(row)"] else { return nil }
        return ask(.saved(saved), moduleID: moduleID, person: pid, lifetime: lifetime)
    }

    /// What the fake module asks: a made-up bundle of its own kind, or a saved login's.
    private enum Ask {
        case kind(FakeConfirmKind)
        case saved(MSavedLogin)
    }

    private func ask(_ what: Ask, moduleID: String, person: String?, lifetime: TimeInterval) -> String? {
        guard !conditions.pushOff, conditions.confirm, let pid = person ?? db.viewer,
              let p = db.people.first(where: { $0.id == pid }),
              let m = visible(to: p.account).first(where: { $0.id == moduleID })
        else { return nil }
        var targets = db.push.devices.filter { $0.person == pid && $0.platform == .ios && $0.alertToken != nil && $0.keys != nil }
        db.push.seq += 1
        let n = db.push.seq
        let t0 = now()
        let created = Self.rfc3339(t0)
        let expires = t0.addingTimeInterval(lifetime)
        let code = String(format: "%04d", 1000 + (n * 7919) % 9000)
        var item: ConfirmItem
        let kind: FakeConfirmKind
        switch what {
        case .kind(let k):
            kind = k
        case .saved(let saved):
            guard let kid = DeviceBundle.kid(of: saved.bundle),
                  let device = targets.first(where: { $0.keys.map { ConfirmFormat.kid($0.agree) } == kid })
            else { return nil }
            targets = [device]
            var bundle = ConfirmBundleRef(form: FakeData.deviceForm, value: saved.bundle)
            bundle.expect = ["site": saved.site]
            bundle.receiver = makeReceiverKey(module: moduleID, nonce: "c_\(n)", now: t0)
            bundle.context = "{\"v\":1,\"req\":\"c_\(n)\",\"exp\":\(Int64(expires.timeIntervalSince1970))}"
            let host = URL(string: saved.site)?.host() ?? saved.site
            item = ConfirmItem(id: "\(moduleID):c_\(n)", account: p.account, person: pid, title: "Log in to \(host)?",
                               lines: ["Site: \(saved.site)", "Receiver: \(db.push.receiver.name)"], code: code,
                               requires: ConfirmRequires.device, createdAt: created,
                               expiresAt: Self.rfc3339(expires), bundle: bundle)
            return deliver(item, to: targets, person: pid, module: m, expires: expires, t0: t0)
        }
        switch kind {
        case .signup, .signupRules:
            // Only a phone that can make a mint gets one.
            targets = targets.filter { $0.confirmFeatures.contains(ConfirmMint.feature) }
            let rule = kind == .signup ? GenerateRule(length: 20, symbols: GenerateRule.Symbols.basic, max: 32)
                : GenerateRule(length: 20, symbols: GenerateRule.Symbols.basic, min: 40, max: 30)
            let mint = ConfirmMint(form: "add", values: ["login": "alice@example.com"], generate: ["password": rule],
                                   bound: ["site": "https://example.com", "alias": "example.com"],
                                   receiver: makeReceiverKey(module: moduleID, nonce: "c_\(n)", now: t0),
                                   context: "{\"v\":1,\"req\":\"c_\(n)\",\"mode\":\"signup\"}")
            item = ConfirmItem(id: "\(moduleID):c_\(n)", account: p.account, person: pid,
                               title: "Create a login on example.com?",
                               lines: ["Through: \(db.push.receiver.name)", "Agent: Shop helper", "Asked by: Claude"],
                               code: code, requires: ConfirmRequires.device, createdAt: created,
                               expiresAt: Self.rfc3339(expires), mint: mint)
        case .plain:
            item = ConfirmItem(id: "\(moduleID):c_\(n)", account: p.account, person: pid, title: "Send the message?",
                               lines: ["To: Bella's teacher", "Subject: Field trip"], code: code,
                               requires: ConfirmRequires.device, createdAt: created,
                               expiresAt: Self.rfc3339(expires))
        case .login, .show, .mismatch, .forged, .browserLogin:
            let browser = kind == .browserLogin
            let made = DeviceBundle(values: browser ? ["login": "alice@example.net", "password": "correct horse battery staple"]
                                        : Self.fakeLogin,
                                    bound: browser ? ["site": "https://shop.example.net", "alias": "shop.example.net"]
                                        : Self.fakeBound)
            let value: String?
            if kind == .forged {
                // All a module or hub has: the phone's public agree key. Its own key signs.
                value = targets.first?.keys.flatMap { keys in
                    try? made.seal(to: keys.agree, hub: origin.string, module: moduleID, account: p.account,
                                   person: pid, form: "add",
                                   sign: { try P256.Signing.PrivateKey().signature(for: $0).rawRepresentation })
                }
            } else {
                value = db.push.phone?(made, p.account, pid, moduleID, "add")
            }
            guard let value, let kid = DeviceBundle.kid(of: value),
                  let device = targets.first(where: { $0.keys.map { ConfirmFormat.kid($0.agree) } == kid })
            else { return nil }
            targets = [device]
            var bundle = ConfirmBundleRef(form: "add", value: value)
            if kind == .show {
                bundle.show = 15
                item = ConfirmItem(id: "\(moduleID):c_\(n)", account: p.account, person: pid,
                                   title: "Show the login for example.com?", code: code,
                                   requires: ConfirmRequires.device, createdAt: created,
                                   expiresAt: Self.rfc3339(expires), bundle: bundle)
            } else {
                let site = browser ? "https://shop.example.net"
                    : kind == .mismatch ? "https://login.example.net" : Self.fakeBound["site"]!
                bundle.expect = ["site": site]
                bundle.receiver = makeReceiverKey(module: moduleID, nonce: "c_\(n)", now: t0)
                bundle.context = "{\"v\":1,\"req\":\"c_\(n)\",\"exp\":\(Int64(expires.timeIntervalSince1970))}"
                item = ConfirmItem(id: "\(moduleID):c_\(n)", account: p.account, person: pid,
                                   title: browser ? "Войти в shop.example.net?"
                                       : kind == .mismatch ? "Log in to example.net?" : "Log in to example.com?",
                                   lines: browser ? ["Сайт: shop.example.net", "Через: Браузер (Alice)",
                                                     "Логин: alice@example.net", "Запросил: Claude"]
                                       : ["Site: \(site)", "Receiver: \(db.push.receiver.name)"], code: code,
                                   requires: ConfirmRequires.device, createdAt: created,
                                   expiresAt: Self.rfc3339(expires), bundle: bundle)
            }
        }
        return deliver(item, to: targets, person: pid, module: m, expires: expires, t0: t0)
    }

    /// The hub takes the module's item: a confirmation with a capability per target device and a push to each, unless
    /// the person switched the module's confirmation pushes off (it still waits in the list). Nil without a target
    /// (`no_devices`).
    private func deliver(_ item: ConfirmItem, to targets: [MDevice], person pid: String, module m: MModule,
                         expires: Date, t0: Date) -> String? {
        guard !targets.isEmpty else { return nil }
        let moduleID = m.id
        let pushes = confirmPushOn(person: pid, module: moduleID)
        let hour = t0.addingTimeInterval(-3600)
        let urgentLately = db.push.confirms.filter {
            $0.person == pid && $0.module == moduleID && $0.urgent && $0.taken > hour
        }.count
        var c = MConfirm(id: newID("ntf"), person: pid, module: moduleID, moduleName: m.manifest.name, item: item,
                         caps: [:], expires: expires, taken: t0, urgent: urgentLately < Self.confirmUrgentPerHour)
        for d in targets {
            let cap = WebAuthnWire.base64URL(PushDeviceEntry.randomBytes(32))
            c.caps[d.id] = cap
            let payload = PushPayload(hub: origin.string, kind: .confirm, id: c.id, module: moduleID,
                                      moduleName: c.moduleName, title: item.title, urgent: c.urgent,
                                      t0: Int64((t0.timeIntervalSince1970 * 1000).rounded(.down)),
                                      exp: Int64((expires.timeIntervalSince1970 * 1000).rounded(.down)), cap: cap,
                                      api: origin.string + "/" + PushPublicPath.base, code: item.code)
            guard pushes,
                  let sealed = try? PushSeal.seal(payload, key: d.sealKey, bundle: d.bundle, device: d.id) else { continue }
            db.push.pushes.append(FakePush(device: d.id, type: .alert, sealed: sealed, payload: payload))
        }
        db.push.confirms.append(c)
        return c.id
    }

    /// A new short-lived key of the receiver for one use, signed by its identity.
    private func makeReceiverKey(module: String, nonce: String, now: Date) -> ConfirmReceiver {
        let key = P256.KeyAgreement.PrivateKey()
        let pub = key.publicKey.x963Representation
        db.push.receiver.keys[ConfirmFormat.kid(pub)] = key.rawRepresentation
        let exp = Int64(now.timeIntervalSince1970) + 300
        let identity = (try? P256.Signing.PrivateKey(rawRepresentation: db.push.receiver.identity))
            ?? P256.Signing.PrivateKey()
        let statement = ConfirmCrypto.receiverKeyStatement(hub: origin.string, module: module,
                                                           receiver: db.push.receiver.id, key: pub, exp: exp,
                                                           nonce: nonce)
        let sig = (try? identity.signature(for: statement).rawRepresentation) ?? Data()
        return ConfirmReceiver(id: db.push.receiver.id, name: db.push.receiver.name,
                               identity: ConfirmFormat.encode(identity.publicKey.x963Representation),
                               key: ConfirmFormat.encode(pub), keyExp: exp, keyNonce: nonce,
                               keySig: ConfirmFormat.encode(sig))
    }

    /// How a confirmation stands (nil for an unknown id).
    public func confirmResult(id: String) -> FakeConfirmResult? {
        guard let i = db.push.confirms.firstIndex(where: { $0.id == id }) else { return nil }
        settleConfirm(i)
        let c = db.push.confirms[i]
        return FakeConfirmResult(state: c.state, reason: c.reason, signed: c.signed, envelope: c.envelope,
                                 bundle: c.bundle)
    }

    /// An open confirmation ends `expired` once its time is up.
    private func settleConfirm(_ i: Int) {
        if db.push.confirms[i].state == "open", now() > db.push.confirms[i].expires {
            db.push.confirms[i].state = "expired"
        }
    }

    private func document(_ c: MConfirm, cap: String?) -> ConfirmDocument {
        guard c.state == "open" else { return ConfirmDocument(state: c.state) }
        return ConfirmDocument(state: "open", hub: origin.string, id: c.id, module: c.module,
                               moduleName: c.moduleName, item: c.item, cap: cap)
    }

    // MARK: The public routes

    private func confirmIndex(_ ref: PushConfirmRef) throws -> Int {
        guard ref.origin == origin, let i = db.push.confirms.firstIndex(where: { $0.id == ref.id }),
              db.push.confirms[i].caps[ref.device] == ref.cap
        else { throw fail(404, "not_found", "not found") }
        settleConfirm(i)
        return i
    }

    public func confirmation(_ ref: PushConfirmRef) async throws -> ConfirmDocument {
        try await gate()
        return document(db.push.confirms[try confirmIndex(ref)], cap: nil)
    }

    public func answerConfirmation(_ ref: PushConfirmRef, _ body: ConfirmAnswerBody) async throws {
        try await gate()
        guard body.cap == ref.cap, body.device == ref.device else { throw fail(404, "not_found", "not found") }
        let i = try confirmIndex(ref)
        let c = db.push.confirms[i]
        let expiresMs = Int64((c.expires.timeIntervalSince1970 * 1000).rounded(.down))
        if c.state == "expired" {
            // Decided before `expires_at` and received at most 15 s after it: still taken.
            guard body.decidedAt <= expiresMs, now() <= c.expires.addingTimeInterval(15) else {
                throw fail(410, "expired", "the confirmation expired")
            }
        } else if body.decidedAt > expiresMs {
            throw fail(410, "expired", "the confirmation expired")
        } else if c.state != "open" {
            throw HubError(code: .other("decided"), status: 409, message: "decided already",
                           details: ["state": .string(c.state)])
        }
        guard let device = db.push.devices.first(where: { $0.id == body.device && $0.person == c.person }),
              let keys = device.keys
        else { throw fail(400, "invalid", "not a device that can confirm") }
        let receiver = c.item.bundle?.receiver ?? c.item.mint?.receiver
        let wantsEnvelope = body.decision == .approved && receiver != nil
        guard (body.envelope != nil) == wantsEnvelope else { throw fail(400, "invalid", "an envelope where none belongs") }
        // A mint's approval carries the bundle the phone made, sealed to its own agree key; nothing else carries one.
        let mint = c.item.mint != nil
        let wantsBundle = mint && body.decision == .approved
        guard (body.bundle != nil) == wantsBundle else { throw fail(400, "invalid", "a bundle where none belongs") }
        if let bundle = body.bundle {
            guard DeviceBundle.kid(of: bundle) == ConfirmFormat.kid(keys.agree) else {
                throw fail(400, "invalid", "the bundle is not sealed to the approving device")
            }
        }
        var signed = false
        if body.decision == .approved || body.sig != nil {
            guard let sigText = body.sig, let sig = ConfirmFormat.decode(sigText),
                  body.deviceKey == ConfirmFormat.kid(keys.sign)
            else { throw fail(400, "invalid", "an approval is signed with the device's key") }
            let request = ConfirmCrypto.requestHash(hub: origin.string, module: c.module, c.item)
            let statement = ConfirmCrypto.decisionStatement(request: request, decision: body.decision,
                                                            reason: body.reason, deviceKey: body.deviceKey ?? "",
                                                            decidedAt: body.decidedAt, envelope: body.envelope,
                                                            mint: mint, bundle: body.bundle)
            do {
                try ConfirmFormat.verify(key: keys.sign, message: statement, signature: sig)
            } catch {
                throw fail(400, "invalid", "the signature does not verify")
            }
            signed = true
        }
        var opened: ConfirmEnvelope?
        if let envelope = body.envelope, let receiver {
            guard let kid = try? ConfirmEnvelope.parse(envelope).kid, let raw = db.push.receiver.keys[kid],
                  let key = try? P256.KeyAgreement.PrivateKey(rawRepresentation: raw),
                  let e = try? ConfirmEnvelope.open(envelope, with: key, hub: origin.string, module: c.module,
                                                    receiver: receiver.id, confirm: c.item.id)
            else { throw fail(400, "invalid", "the envelope is not sealed to the receiver's key") }
            opened = e
            db.push.receiver.keys[kid] = nil // used once, then destroyed
        }
        db.push.confirms[i].state = body.decision.rawValue
        db.push.confirms[i].reason = body.reason
        db.push.confirms[i].signed = signed
        db.push.confirms[i].envelope = opened
        db.push.confirms[i].bundle = body.bundle
    }

    // MARK: The session's routes

    public func pendingConfirms() async throws -> [PendingConfirm] {
        try await gate()
        let v = try viewer()
        guard conditions.confirm else { throw fail(404, "not_found", "not found") }
        for i in db.push.confirms.indices { settleConfirm(i) }
        return db.push.confirms.filter { $0.person == v.id && $0.state == "open" }.reversed().map { c in
            let r = c.item.bundle?.receiver ?? c.item.mint?.receiver
            let trust = c.item.trust.map { t in
                PendingConfirm.Receiver(name: t.name, fingerprint: ReceiverCode.of(identity: t.identity)
                    .map(ReceiverCode.grouped) ?? "")
            }
            return PendingConfirm(id: c.id, module: c.module, moduleName: c.moduleName, title: c.item.title,
                                  lines: c.item.lines, code: c.item.code, requires: c.item.requires,
                                  createdAt: c.item.createdAt, expiresAt: c.item.expiresAt,
                                  web: c.item.requires == ConfirmRequires.any && c.item.bundle == nil,
                                  receiver: r.map { .init(name: $0.name, fingerprint: (try? ConfirmFormat.decodeKey($0.identity)).map(ConfirmFormat.fingerprint) ?? "") } ?? trust)
        }
    }

    public func confirmDocument(id: String, device: String?) async throws -> ConfirmDocument {
        try await gate()
        let v = try viewer()
        guard let i = db.push.confirms.firstIndex(where: { $0.id == id && $0.person == v.id }) else {
            throw fail(404, "not_found", "not found")
        }
        settleConfirm(i)
        let c = db.push.confirms[i]
        return document(c, cap: device.flatMap { c.caps[$0] })
    }

    public func denyConfirm(id: String) async throws {
        try await gate()
        let v = try viewer()
        guard let i = db.push.confirms.firstIndex(where: { $0.id == id && $0.person == v.id }) else {
            throw fail(404, "not_found", "not found")
        }
        settleConfirm(i)
        let c = db.push.confirms[i]
        guard c.state == "open" else {
            if c.state == "expired" { throw fail(410, "expired", "the confirmation expired") }
            throw HubError(code: .other("decided"), status: 409, message: "decided already",
                           details: ["state": .string(c.state)])
        }
        db.push.confirms[i].state = "denied"
    }

    // MARK: Device keys

    /// The keys of a registration, checked as the hub's `DeviceKeys.Check`: two different P-256 points and a proof
    /// that verifies for this hub and device id.
    static func checkKeys(_ k: DeviceKeysWire, hub: String, device: String) -> (sign: Data, agree: Data)? {
        guard let sign = try? ConfirmFormat.decodeKey(k.sign), let agree = try? ConfirmFormat.decodeKey(k.agree),
              sign != agree, let proof = ConfirmFormat.decode(k.proof),
              (try? ConfirmFormat.verify(key: sign, message: ConfirmCrypto.keysStatement(
                  hub: hub, device: device, sign: sign, agree: agree), signature: proof)) != nil
        else { return nil }
        return (sign, agree)
    }
}

extension FakeHub {
    /// RFC 3339 in whole seconds, as a module writes `created_at` and `expires_at`.
    static func rfc3339(_ date: Date) -> String { String(HubJSON.formatTime(date).prefix(19)) + "Z" }
}
