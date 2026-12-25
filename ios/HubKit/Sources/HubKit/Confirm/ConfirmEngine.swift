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

    /// The receiver of the bundle or of the mint, when there is one.
    public var receiver: ConfirmReceiver? { item.bundle?.receiver ?? item.mint?.receiver }

    /// The receiver to pin, for a pairing (an item with `trust`, never with a bundle or a mint).
    public var trust: ConfirmTrust? { item.bundle == nil && item.mint == nil ? item.trust : nil }

    /// What the phone is asked to create, for a mint (never with a bundle or a trust: the phone refuses that, M1).
    public var mint: ConfirmMint? { item.mint }

    /// The name of the receiver the request is about: the bundle's receiver, else the one to pin.
    public var receiverName: String? { receiver?.name ?? trust?.name }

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

    /// How the app names the module wherever a confirmation shows: `Vault · vault`.
    public var moduleLabel: String { Self.moduleLabel(moduleName, module: module) }

    /// The module's name alone, without « · id»: for the pairing's compact view in the sheet of the module's own form,
    /// where the item always belongs to the module whose tab the person opened it from (docs/PUSH.md, C-M2). An empty
    /// name, or the id itself, gives the id.
    public var moduleDisplayName: String { Self.moduleDisplayName(moduleName, module: module) }

    public static func moduleDisplayName(_ name: String?, module: String) -> String {
        var name = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let suffix = " · " + module
        if !module.isEmpty, name.hasSuffix(suffix) {
            name = String(name.dropLast(suffix.count)).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        return name.isEmpty ? module : name
    }

    /// The hub's name of a module followed by its id (docs/PUSH.md, "Confirmations"): a module picks its own name, even
    /// another module's, never its id. A hub that names it so already (`… · id`) is taken as it is; a name that is
    /// empty or the id itself gives the id alone.
    public static func moduleLabel(_ name: String?, module: String) -> String {
        let name = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !module.isEmpty else { return name }
        guard !name.isEmpty, name != module else { return module }
        return name.hasSuffix(" · " + module) ? name : name + " · " + module
    }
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
    /// This iPhone could not read its pins (a Keychain error): where the receiver stands is not known, so nothing is
    /// approved until a read works. Never taken for "new".
    case unknown
}

/// How a pairing's receiver key compares with the codes the person entered on this iPhone: kept from a form
/// (`KeptReceiverCodes`, docs/CONTRACT.md "Pairing a receiver"), or scanned or typed on the sheet itself. Only a match
/// is ever approved: there is no comparison by eye.
public enum TrustCheck: Sendable, Hashable {
    /// An entered code is the key's fingerprint: the person scanned or typed this very key.
    case matches(code: String)
    /// Codes were entered and none is the key's fingerprint: not the key the person entered. Never approved.
    case mismatch(fingerprint: String)
    /// Nothing entered yet (the form was sent from the web or another phone, or no code was kept): the person scans or
    /// types the receiver's code on the sheet. Never approved as it is.
    case needsCode
}

/// Why a pairing was not approved, with nothing sent.
public enum ConfirmTrustError: Error, Sendable, Hashable {
    /// The key is not the one whose code the person entered on this iPhone.
    case mismatch
    /// No code was entered on this iPhone for it.
    case needsCode
}

/// What the sheet of a mint lists under "To save, sealed to this iPhone", above the module's own title: the texts bound
/// in (a web address first: the site the bundle is for) and the given values as they are, then each generated field
/// with its length. A confirmation carries no form labels: the sheet names a field by the form's label this iPhone
/// kept, else by a plain word (`isWebsite`, `plainKey`).
public struct MintFacts: Sendable, Hashable {
    public struct Given: Sendable, Hashable {
        public let key: String
        public let value: String
        /// A bound text that is a web address (http or https, with a host): the site the bundle is for.
        public let isWebsite: Bool

        public init(key: String, value: String, isWebsite: Bool = false) {
            self.key = key
            self.value = value
            self.isWebsite = isWebsite
        }

        /// The value as the sheet shows it: in full, with the zero-width joiner and non-joiner (which the hub lets
        /// through, invisible otherwise) written out, so that what is shown is all there is.
        public var shown: String {
            var out = ""
            for u in value.unicodeScalars {
                switch u.value {
                case 0x200c: out += "<U+200C>"
                case 0x200d: out += "<U+200D>"
                default: out.unicodeScalars.append(u)
                }
            }
            return out
        }
    }

    public struct Made: Sendable, Hashable {
        public let key: String
        /// How many characters this iPhone will make (`PasswordGenerator.length`).
        public let length: Int
    }

    /// The web addresses of `bound`, then the rest of `bound`, then `values`, each in byte order of the keys.
    public let given: [Given]
    /// `generate`, in byte order of the keys.
    public let made: [Made]

    /// A field key as a plain word, for a form whose labels this iPhone has not kept: underscores as spaces, the first
    /// letter upper case ("new_login" → "New login").
    public static func plainKey(_ key: String) -> String {
        let words = key.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    /// A web address: http or https, with a host.
    static func isWebAddress(_ text: String) -> Bool {
        guard let url = URL(string: text), let scheme = url.scheme?.lowercased(), scheme == "https" || scheme == "http",
              let host = url.host(percentEncoded: false)
        else { return false }
        return !host.isEmpty
    }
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
    /// A new random source for each mint's values: `SecRandomCopyBytes`; a known stream in tests.
    public let random: @Sendable () -> any RandomSource
    /// How long a mint's pattern checks may take in all, across every candidate and rule; past it the mint ends
    /// `failed`/`rules` before anything is sealed (a page's pattern must not hang the phone).
    public let patternBudget: Duration

    public static let defaultPatternBudget: Duration = .milliseconds(200)

    public init(pins: any ReceiverPinStore, now: @escaping @Sendable () -> Date = { Date() },
                random: @escaping @Sendable () -> any RandomSource = { SystemRandomSource() },
                patternBudget: Duration = ConfirmEngine.defaultPatternBudget) {
        self.pins = pins
        self.now = now
        self.random = random
        self.patternBudget = patternBudget
    }

    /// A mint's checks before Face ID, with no plaintext: the item passes this iPhone's mirror of the hub's mint rules
    /// (M1) and every generate rule leaves a length (M2). Nil when either fails, or the request has no mint: the
    /// phone then answers `failed`/`rules`, unsigned. The receiver (M3) is `status`, the keys (M4) the caller's.
    public func mintFacts(_ r: ConfirmRequest) -> MintFacts? {
        guard let m = r.mint, m.allows(r.item) else { return nil }
        func sorted<V>(_ map: [String: V]) -> [String] {
            map.keys.sorted { $0.utf8.lexicographicallyPrecedes($1.utf8) }
        }
        var made: [MintFacts.Made] = []
        for key in sorted(m.generate) {
            guard let rule = m.generate[key], let n = try? PasswordGenerator.length(rule) else { return nil }
            made.append(MintFacts.Made(key: key, length: n))
        }
        let bound = sorted(m.bound).map {
            let value = m.bound[$0] ?? ""
            return MintFacts.Given(key: $0, value: value, isWebsite: MintFacts.isWebAddress(value))
        }
        let given = bound.filter(\.isWebsite) + bound.filter { !$0.isWebsite }
            + sorted(m.values).map { MintFacts.Given(key: $0, value: m.values[$0] ?? "") }
        return MintFacts(given: given, made: made)
    }

    /// Where the receiver stands: its key checked now, its pin looked up. For a pairing, the receiver to pin.
    public func status(_ r: ConfirmRequest) -> ReceiverStatus {
        if let t = r.trust { return status(trust: t, r) }
        guard let receiver = r.receiver else { return .none }
        guard let checked = try? ConfirmCrypto.checkReceiverKey(hub: r.hub, module: r.module, receiver, now: now())
        else { return .badKey }
        let offered = ConfirmFormat.fingerprint(checked.identity)
        let pin: ReceiverPin?
        do {
            pin = try pins.pin(origin: r.ref.origin, module: r.module, receiver: receiver.id)
        } catch {
            return .unknown
        }
        guard let pin else { return .new(fingerprint: offered) }
        guard pin.identity == receiver.identity else { return .changed(pinned: pin.fingerprint, offered: offered) }
        return .pinned(fingerprint: offered, since: pin.pinnedAt)
    }

    /// Where a pairing's receiver stands: a key that does not decode is `badKey`; else its pin as for a bundle's.
    private func status(trust t: ConfirmTrust, _ r: ConfirmRequest) -> ReceiverStatus {
        guard let identity = try? ConfirmFormat.decodeKey(t.identity) else { return .badKey }
        let offered = ConfirmFormat.fingerprint(identity)
        let pin: ReceiverPin?
        do {
            pin = try pins.pin(origin: r.ref.origin, module: r.module, receiver: t.id)
        } catch {
            return .unknown
        }
        guard let pin else { return .new(fingerprint: offered) }
        guard pin.identity == t.identity else { return .changed(pinned: pin.fingerprint, offered: offered) }
        return .pinned(fingerprint: offered, since: pin.pinnedAt)
    }

    /// A pairing's key against the codes the person entered on this iPhone for the module (`kept`, normalised: kept
    /// from a form, or entered on the sheet); nil for any other request, or a key that does not decode.
    public func trustCheck(_ r: ConfirmRequest, kept: [String]) -> TrustCheck? {
        guard let t = r.trust, let code = ReceiverCode.of(identity: t.identity) else { return nil }
        if kept.contains(code) { return .matches(code: code) }
        return kept.isEmpty ? .needsCode : .mismatch(fingerprint: ReceiverCode.grouped(code))
    }

    /// The receivers this iPhone already trusts for the request's module on its hub, other than the request's own (a
    /// bundle's receiver, or the one a pairing pins), by name: what the trust step of a new receiver and a pairing's
    /// sheet list. Throws when the pins cannot be read.
    public func trusted(_ r: ConfirmRequest) throws -> [ReceiverPin] {
        let own = r.receiver?.id ?? r.trust?.id
        return try pins.pins(origin: r.ref.origin)
            .filter { $0.module == r.module && $0.receiver != own }
            .sorted { ($0.name, $0.receiver) < ($1.name, $1.receiver) }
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
    /// `denied`/`untrusted`), opens the bundle for the item's account, person and form, checks `expect`, then seals
    /// the envelope for the receiver, or hands the values back for `show`; signs the decision. Every refusal after
    /// Face ID is a signed `failed` with its reason. A new receiver is pinned only once its bundle verified, opened,
    /// held `expect` and was sealed for it. Throws, with nothing to send, when this iPhone
    /// fails on its own: a pin it cannot read or save (`KeychainError`), or a signature it cannot make
    /// (`DeviceKeyError`). None of these says the keys are gone: the person tries again.
    ///
    /// A pairing (`trust`, no bundle) is approved only when one of the codes the person entered on this iPhone
    /// (`kept`) is its key's fingerprint: a mismatch throws `ConfirmTrustError.mismatch`, no code at all
    /// `ConfirmTrustError.needsCode`, and nothing is sent; a key that does not decode is `failed`/`receiver_key`, one
    /// pinned with another key `failed`/`receiver_changed`, a new one is pinned once the person trusted it (`trust`)
    /// and the approval is signed (no envelope).
    ///
    /// A mint (`mint`) is checked again (M1, M2; else `failed`/`rules`), its receiver as a bundle's; then this iPhone
    /// generates each value (G1; a failure, or pattern checks that pass `patternBudget`, is `failed`/`rules`), seals
    /// them with the given values and bound texts as a new bundle of the mint's form to its own key, signed with its
    /// bundle key through `signBundle` (G2, required for a mint), seals the same values into the envelope for a
    /// receiver (G3), and signs the v2 decision over both (G4); a new receiver is pinned only then (G5). Every signed
    /// answer on a mint is v2. The generated values are never handed back.
    public func approve(_ r: ConfirmRequest, keys: UnlockedDeviceKeys, trust: Bool, kept: [String] = [],
                        signBundle: ((Data) throws -> Data)? = nil) throws -> ConfirmApproval {
        let at = Self.millis(now())
        let deviceKey = ConfirmFormat.kid(keys.signPublic)
        func signed(_ decision: ConfirmDecision, _ reason: ConfirmReason? = nil, envelope: String? = nil,
                    bundle: String? = nil) throws -> ConfirmAnswerBody {
            let statement = ConfirmCrypto.decisionStatement(request: r.requestHash, decision: decision,
                                                            reason: reason?.rawValue ?? "", deviceKey: deviceKey,
                                                            decidedAt: at, envelope: envelope,
                                                            mint: r.mint != nil, bundle: bundle)
            return ConfirmAnswerBody(cap: r.ref.cap, device: r.ref.device, decision: decision,
                                     reason: reason?.rawValue ?? "", decidedAt: at, deviceKey: deviceKey,
                                     envelope: envelope, bundle: bundle,
                                     sig: ConfirmFormat.encode(try keys.sign(statement)))
        }
        if let mint = r.mint {
            return ConfirmApproval(answer: try approveMint(r, mint, keys: keys, trust: trust, at: at,
                                                           signBundle: signBundle, signed: signed), shown: nil)
        }
        guard let bundle = r.item.bundle else {
            guard let t = r.trust else { return ConfirmApproval(answer: try signed(.approved), shown: nil) }
            switch trustCheck(r, kept: kept) {
            case .matches?:
                break
            case .mismatch?:
                throw ConfirmTrustError.mismatch
            case .needsCode?:
                throw ConfirmTrustError.needsCode
            case nil:
                // A key that does not decode.
                return ConfirmApproval(answer: try signed(.failed, .receiverKey), shown: nil)
            }
            var newPin: ReceiverPin?
            switch try pins.pin(origin: r.ref.origin, module: r.module, receiver: t.id) {
            case nil:
                guard trust else { return ConfirmApproval(answer: try signed(.denied, .untrusted), shown: nil) }
                newPin = ReceiverPin(origin: r.ref.origin, module: r.module, receiver: t.id, identity: t.identity,
                                     name: t.name, pinnedAt: now())
            case let pin?:
                guard pin.identity == t.identity else {
                    return ConfirmApproval(answer: try signed(.failed, .receiverChanged), shown: nil)
                }
            }
            let answer = try signed(.approved)
            if let newPin { try pins.save(newPin) }
            return ConfirmApproval(answer: answer, shown: nil)
        }
        // A bundle this phone did not sign is refused before anything else: no receiver is pinned for it, nothing is
        // opened.
        guard bundleSigned(r, by: keys.bundlePublic) else {
            return ConfirmApproval(answer: try signed(.failed, .open), shown: nil)
        }
        var shortLived: Data?
        var newPin: ReceiverPin?
        if let receiver = bundle.receiver {
            switch try receiverStep(r, receiver, trust: trust) {
            case .refuse(let decision, let reason):
                return ConfirmApproval(answer: try signed(decision, reason), shown: nil)
            case .use(let key, let pin):
                shortLived = key
                newPin = pin
            }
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
            // A signature this iPhone could not make: nothing is sent, and the keys stay (only a failed unlock says
            // they are gone).
            throw DeviceKeyError.failed
        } catch {
            return ConfirmApproval(answer: try signed(.failed, .open), shown: nil)
        }
        let answer = try signed(.approved, envelope: sealed)
        // Trusted only now that the values opened, matched and were sealed for it.
        if let newPin { try pins.save(newPin) }
        return ConfirmApproval(answer: answer, shown: nil)
    }

    /// What a receiver's key and pin come to after Face ID.
    private enum ReceiverStep {
        /// A signed refusal: `failed`/`receiver_key`, `failed`/`receiver_changed` or `denied`/`untrusted`.
        case refuse(ConfirmDecision, ConfirmReason)
        /// Its short-lived key (65 bytes), and the pin to save once the values were sealed for it (a new receiver the
        /// person trusted).
        case use(key: Data, newPin: ReceiverPin?)
    }

    /// The receiver's short-lived key checked now, its pin looked up; a new one is pinned only when the person
    /// trusted it (`trust`). Throws when the pins cannot be read.
    private func receiverStep(_ r: ConfirmRequest, _ receiver: ConfirmReceiver, trust: Bool) throws -> ReceiverStep {
        guard let checked = try? ConfirmCrypto.checkReceiverKey(hub: r.hub, module: r.module, receiver, now: now())
        else { return .refuse(.failed, .receiverKey) }
        switch try pins.pin(origin: r.ref.origin, module: r.module, receiver: receiver.id) {
        case nil:
            guard trust else { return .refuse(.denied, .untrusted) }
            return .use(key: checked.key, newPin: ReceiverPin(origin: r.ref.origin, module: r.module,
                                                              receiver: receiver.id, identity: receiver.identity,
                                                              name: receiver.name, pinnedAt: now()))
        case let pin?:
            guard pin.identity == receiver.identity else { return .refuse(.failed, .receiverChanged) }
            return .use(key: checked.key, newPin: nil)
        }
    }

    /// The mint's steps after Face ID (G1–G5), as `approve` says.
    private func approveMint(_ r: ConfirmRequest, _ mint: ConfirmMint, keys: UnlockedDeviceKeys, trust: Bool,
                             at: Int64, signBundle: ((Data) throws -> Data)?,
                             signed: (ConfirmDecision, ConfirmReason?, String?, String?) throws -> ConfirmAnswerBody)
        throws -> ConfirmAnswerBody {
        guard mintFacts(r) != nil else { return try signed(.failed, .rules, nil, nil) }
        var shortLived: Data?
        var newPin: ReceiverPin?
        if let receiver = mint.receiver {
            switch try receiverStep(r, receiver, trust: trust) {
            case .refuse(let decision, let reason):
                return try signed(decision, reason, nil, nil)
            case .use(let key, let pin):
                shortLived = key
                newPin = pin
            }
        }
        // Without the bundle key nothing can be saved: nothing is made or sent.
        guard let signBundle else { throw DeviceKeyError.unavailable }
        // G1: one random source for the item's values, in byte order of the keys; the pattern checks of all of them
        // share one time budget.
        var values = mint.values
        defer { values = [:] }
        let random = random()
        let deadline = ContinuousClock.now.advanced(by: patternBudget)
        for key in mint.generate.keys.sorted(by: { $0.utf8.lexicographicallyPrecedes($1.utf8) }) {
            guard let rule = mint.generate[key],
                  let value = try? PasswordGenerator.generate(
                      rule, random: random, match: PasswordGenerator.matcher(rule.pattern, deadline: deadline),
                      deadline: deadline)
            else { return try signed(.failed, .rules, nil, nil) }
            values[key] = value
        }
        // G2: a new bundle of the form, sealed to this iPhone's own key and signed with its bundle key, as a form
        // submitted on it.
        let made = DeviceBundle(values: values, bound: mint.bound.filter { !$0.value.isEmpty })
        let bundle: String
        do {
            bundle = try made.seal(to: keys.agreePublic, hub: r.hub, module: r.module, account: r.item.account,
                                   person: r.item.person, form: mint.form, sign: signBundle)
        } catch .tooLarge {
            return try signed(.failed, .tooLarge, nil, nil)
        } catch .signature {
            throw DeviceKeyError.failed
        } catch {
            return try signed(.failed, .rules, nil, nil)
        }
        // G3: the same values for the receiver, the envelope marked as a mint's (signed, so the receiver never takes
        // the module's context alone for where fresh values may go).
        var sealed: String?
        if let key = shortLived, let receiver = mint.receiver {
            let envelope = ConfirmEnvelope(confirm: r.item.id, request: ConfirmFormat.encode(r.requestHash),
                                           context: mint.context, values: made.values, bound: made.bound,
                                           approvedAt: at, mint: true)
            do {
                sealed = try envelope.seal(to: key, hub: r.hub, module: r.module, receiver: receiver.id,
                                           signPub: keys.signPublic, sign: { try keys.sign($0) })
            } catch .tooLarge {
                return try signed(.failed, .tooLarge, nil, nil)
            } catch .signature {
                throw DeviceKeyError.failed
            } catch {
                return try signed(.failed, .rules, nil, nil)
            }
        }
        // G4, then G5: trusted only now that the values were made and sealed for it.
        let answer = try signed(.approved, nil, sealed, bundle)
        if let newPin { try pins.save(newPin) }
        return answer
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
