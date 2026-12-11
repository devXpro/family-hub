import Foundation

// What the phone does with a confirmation (docs/PUSH.md, "Confirmations", "On the phone"), without any UI: check the
// document against the push, say where the receiver stands (new, pinned, changed), and after the person's Face ID
// open, check, re-seal or show, and sign. The app's sheet drives it; the tests drive it with software keys.

/// Why a confirmation's document cannot be shown.
public enum ConfirmCheckError: Error, Sendable, Hashable {
    /// It is settled already: its final state (`approved`, `denied`, `failed`, `expired`, `no_devices`).
    case settled(String)
    /// Its `hub`, `id` or `module` is not the push's, or its item is not a confirmation.
    case mismatch
}

/// A confirmation checked against the push (or the banner) that opened it: what the sheet shows and the phone signs.
public struct ConfirmRequest: Sendable, Hashable {
    /// Where the answer goes: the hub, the route id, this device and its capability.
    public let ref: PushConfirmRef
    /// The hub's public URL, as hashed.
    public let hub: String
    public let module: String
    /// The hub's name of the module: the sheet's sender, never the module's own words.
    public let moduleName: String
    /// The module's item exactly as the hub took it.
    public let item: ConfirmItem
    /// SHA-256 of the request tuple.
    public let requestHash: Data
    /// When it expires: `expires_at`.
    public let expires: Date

    /// Step 1: the document is open, names the hub of the device entry, the push's id and module, and holds a
    /// confirmation whose `expires_at` reads.
    public static func make(_ document: ConfirmDocument, ref: PushConfirmRef) throws(ConfirmCheckError) -> ConfirmRequest {
        guard document.isOpen else { throw .settled(document.state) }
        guard let hub = document.hub, HubOrigin(hub) == ref.origin, hub == ref.origin.string,
              document.id == ref.id, let module = document.module, !module.isEmpty,
              ref.module == nil || ref.module == module,
              let item = document.item, item.kind == "confirm", let expires = item.expiresDate
        else { throw .mismatch }
        return ConfirmRequest(ref: ref, hub: hub, module: module, moduleName: document.moduleName ?? module,
                              item: item, requestHash: ConfirmCrypto.requestHash(hub: hub, module: module, item),
                              expires: expires)
    }

    /// The bundle's receiver, when there is one.
    public var receiver: ConfirmReceiver? { item.bundle?.receiver }

    /// For `show`: how many seconds the values show (at most 30).
    public var showSeconds: Int? {
        guard let s = item.bundle?.show, s > 0 else { return nil }
        return min(s, 30)
    }

    /// The bundle's expected values, key → value, in byte order of the keys.
    public var expected: [(key: String, value: String)] {
        let e = item.bundle?.expect ?? [:]
        return ConfirmFormat.sortedKeys(e).map { ($0, e[$0] ?? "") }
    }

    /// The deadline of the answer's retries: `expires_at` + 15 s (the hub's grace).
    public var answerDeadline: Date { expires.addingTimeInterval(15) }
}

/// Where a request's receiver stands with this phone.
public enum ReceiverStatus: Sendable, Hashable {
    /// No receiver: nothing is re-sealed.
    case none
    /// Never seen: the person trusts it first, in a step of its own ("Trust X? Fingerprint …").
    case new(fingerprint: String)
    /// Pinned with this identity key since `since`.
    case pinned(fingerprint: String, since: Date)
    /// Pinned with another identity key: refused (`failed`/`receiver_changed`), and the person is told.
    case changed(pinned: String, offered: String)
    /// Its short-lived key is expired, too long-lived or not signed by its identity (`failed`/`receiver_key`).
    case badKey
}

/// What an approval came to: the answer to send, and for `show` the opened values to show.
public struct ConfirmApproval: Sendable {
    public let answer: ConfirmAnswerBody
    /// The bundle's values (and its bound ones) for `show`; nil otherwise. The caller shows them for `showSeconds`
    /// at most, then drops them.
    public let shown: DeviceBundle?
}

/// How an answer was taken.
public enum ConfirmSendOutcome: Sendable, Hashable {
    /// 204: taken.
    case taken
    /// 409: another device or the web decided first: its state.
    case decided(String)
    /// 410, or the deadline passed.
    case expired
}

/// The phone's steps.
public struct ConfirmEngine: Sendable {
    public let pins: any ReceiverPinStore
    public let now: @Sendable () -> Date

    public init(pins: any ReceiverPinStore, now: @escaping @Sendable () -> Date = { Date() }) {
        self.pins = pins
        self.now = now
    }

    /// Where the receiver stands: its key checked now, its pin looked up.
    public func status(_ r: ConfirmRequest) -> ReceiverStatus {
        guard let receiver = r.receiver else { return .none }
        guard let checked = try? ConfirmCrypto.checkReceiverKey(hub: r.hub, module: r.module, receiver, now: now())
        else { return .badKey }
        let offered = ConfirmFormat.fingerprint(checked.identity)
        guard let pin = try? pins.pin(origin: r.ref.origin, module: r.module, receiver: receiver.id) else {
            return .new(fingerprint: offered)
        }
        guard pin.identity == receiver.identity else { return .changed(pinned: pin.fingerprint, offered: offered) }
        return .pinned(fingerprint: offered, since: pin.pinnedAt)
    }

    /// The request's bundle carries this phone's own signature (its bundle key, `bundleKey`) for the item's hub,
    /// module, account, person and form; true without a bundle. A bundle anyone else sealed from the public agree key
    /// is false: the phone refuses it (`failed`/`open`) before it opens anything, and tells the person.
    public func bundleSigned(_ r: ConfirmRequest, by bundleKey: Data) -> Bool {
        guard let b = r.item.bundle else { return true }
        return (try? DeviceBundle.verify(b.value, bundleKey: bundleKey, hub: r.hub, module: r.module,
                                         account: r.item.account, person: r.item.person, form: b.form)) != nil
    }

    /// A denial or failure that needs no Face ID: unsigned ("Deny", a receiver whose key or pin is refused).
    public func unsigned(_ r: ConfirmRequest, _ decision: ConfirmDecision,
                         reason: ConfirmReason? = nil) -> ConfirmAnswerBody {
        ConfirmAnswerBody(cap: r.ref.cap, device: r.ref.device, decision: decision, reason: reason?.rawValue ?? "",
                          decidedAt: Self.millis(now()))
    }

    /// Step 3, after one Face ID (`keys`): refuses a bundle this phone did not sign (`failed`/`open`), checks the
    /// receiver's key and its pin (a new one is pinned when the person trusted it, `trust`; else the answer is
    /// `denied`/`untrusted`), opens the bundle for the item's account, person
    /// and form, checks `expect`, then seals the envelope for the receiver, or hands the values back for `show`; signs
    /// the decision. Every refusal after Face ID is a signed `failed` with its reason. Throws only when the keys
    /// themselves fail (`DeviceKeyError.invalidated`: Face ID was enrolled again).
    public func approve(_ r: ConfirmRequest, keys: UnlockedDeviceKeys, trust: Bool) throws -> ConfirmApproval {
        let at = Self.millis(now())
        let deviceKey = ConfirmFormat.kid(keys.signPublic)
        func signed(_ decision: ConfirmDecision, _ reason: ConfirmReason? = nil,
                    envelope: String? = nil) throws -> ConfirmAnswerBody {
            let statement = ConfirmCrypto.decisionStatement(request: r.requestHash, decision: decision,
                                                            reason: reason?.rawValue ?? "", deviceKey: deviceKey,
                                                            decidedAt: at, envelope: envelope)
            return ConfirmAnswerBody(cap: r.ref.cap, device: r.ref.device, decision: decision,
                                     reason: reason?.rawValue ?? "", decidedAt: at, deviceKey: deviceKey,
                                     envelope: envelope, sig: ConfirmFormat.encode(try keys.sign(statement)))
        }
        guard let bundle = r.item.bundle else {
            return ConfirmApproval(answer: try signed(.approved), shown: nil)
        }
        // A bundle this phone did not sign is refused before anything else: no receiver is pinned for it, nothing is
        // opened.
        guard bundleSigned(r, by: keys.bundlePublic) else {
            return ConfirmApproval(answer: try signed(.failed, .open), shown: nil)
        }
        var shortLived: Data?
        if let receiver = bundle.receiver {
            guard let checked = try? ConfirmCrypto.checkReceiverKey(hub: r.hub, module: r.module, receiver,
                                                                    now: now())
            else { return ConfirmApproval(answer: try signed(.failed, .receiverKey), shown: nil) }
            switch (try? pins.pin(origin: r.ref.origin, module: r.module, receiver: receiver.id)) ?? nil {
            case nil:
                guard trust else { return ConfirmApproval(answer: try signed(.denied, .untrusted), shown: nil) }
                try pins.save(ReceiverPin(origin: r.ref.origin, module: r.module, receiver: receiver.id,
                                          identity: receiver.identity, name: receiver.name, pinnedAt: now()))
            case let pin?:
                guard pin.identity == receiver.identity else {
                    return ConfirmApproval(answer: try signed(.failed, .receiverChanged), shown: nil)
                }
            }
            shortLived = checked.key
        }
        let opened: DeviceBundle
        do {
            opened = try DeviceBundle.open(bundle.value, agree: keys.agreePublic, bundleKey: keys.bundlePublic,
                                           hub: r.hub, module: r.module, account: r.item.account,
                                           person: r.item.person, form: bundle.form,
                                           with: { try keys.open($0, info: $1) })
        } catch {
            return ConfirmApproval(answer: try signed(.failed, .open), shown: nil)
        }
        guard opened.holds(bundle.expect) else {
            return ConfirmApproval(answer: try signed(.failed, .mismatch), shown: nil)
        }
        guard let key = shortLived, let receiver = bundle.receiver else {
            return ConfirmApproval(answer: try signed(.approved), shown: opened)
        }
        let envelope = ConfirmEnvelope(confirm: r.item.id, request: ConfirmFormat.encode(r.requestHash),
                                       context: bundle.context, values: opened.values, bound: opened.bound,
                                       approvedAt: at)
        let sealed: String
        do {
            sealed = try envelope.seal(to: key, hub: r.hub, module: r.module, receiver: receiver.id,
                                       signPub: keys.signPublic, sign: { try keys.sign($0) })
        } catch .tooLarge {
            return ConfirmApproval(answer: try signed(.failed, .tooLarge), shown: nil)
        } catch .signature {
            throw DeviceKeyError.invalidated
        } catch {
            return ConfirmApproval(answer: try signed(.failed, .open), shown: nil)
        }
        return ConfirmApproval(answer: try signed(.approved, envelope: sealed), shown: nil)
    }

    /// Sends an answer, retried on 408, 429, 5xx and network errors (1 s, doubling, `Retry-After` up to 60 s) until
    /// `expires_at` + 15 s. A 409 is the state another device or the web decided; a 410 is expired. Any other refusal
    /// is thrown.
    public static func send(_ answer: ConfirmAnswerBody, for r: ConfirmRequest, api: any PushPublicAPI,
                            retry: CallRetry = CallRetry()) async throws -> ConfirmSendOutcome {
        do {
            try await retry.run(until: r.answerDeadline) { try await api.answerConfirmation(r.ref, answer) }
            return .taken
        } catch let e as HubError where e.status == 409 || e.code == .other("decided") {
            return .decided(e.details["state"]?.stringValue ?? "")
        } catch let e as HubError where e.status == 410 || e.code == .other("expired") {
            return .expired
        }
    }

    static func millis(_ date: Date) -> Int64 { Int64((date.timeIntervalSince1970 * 1000).rounded(.down)) }
}
