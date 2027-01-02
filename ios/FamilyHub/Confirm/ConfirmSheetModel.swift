import Foundation
import HubKit
import Observation

/// One confirmation on screen (docs/PUSH.md, "Confirmations", "On the phone"): fetched and checked against its push,
/// shown with its receiver's standing; «Approve» asks one Face ID (after the trust step for a new receiver), then
/// opens, checks, re-seals or shows, signs and sends; «Deny» sends an unsigned denial. A bundle this iPhone did not
/// sign (`forged`: it was not saved here), a receiver whose pinned key changed, or whose short-lived key fails, is
/// refused at once, unsigned, and the person is told. A pairing (`trust`) is approved only on a machine match: it is
/// checked against the codes this iPhone kept from a form (a match shows a check mark, a mismatch cannot be approved
/// and offers only «Deny»); with nothing kept, the person scans or types the receiver's code on the sheet itself, and
/// «Approve» waits for it to match. The sheet lists the module's trusted receivers and warns as the trust step does;
/// «Approve» pins the receiver with one Face ID, with no trust step of its own.
@Observable
@MainActor
final class ConfirmSheetModel: Identifiable {
    /// How it ended.
    enum Outcome: Equatable {
        /// Approved, nothing re-sealed (a plain confirmation).
        case approved
        /// Approved and sealed for the receiver of this name.
        case sent(String)
        /// A pairing approved: the receiver of this name is trusted now.
        case paired(String)
        /// Approved; the values were shown and are gone.
        case shown
        case denied
        /// Refused by this iPhone (signed when Face ID was done, else not).
        case failed(ConfirmReason)
        /// Refused by this iPhone because the bundle is not one it saved (its own bundle key did not sign it): someone
        /// else sealed data to it. The hub hears `failed`/`open`; the person is warned.
        case forged
        /// Another device or the web app decided first: its state.
        case decided(String)
        case expired
        /// Settled before it opened here: its state.
        case settled(String)
    }

    enum Problem: Equatable {
        /// The document did not load, or is not the push's.
        case loadFailed
        /// The hub did not take the answer (after the retries).
        case sendFailed
        /// The keys no longer work for sure (Face ID enrolled again, or the key is gone): they were forgotten.
        case keysGone
        /// This iPhone failed on its own (its trusted receivers could not be read or saved, a signature could not be
        /// made): nothing was sent and the keys stay; the person tries again.
        case notSent
    }

    /// Why the trust step of a new receiver warns: the module already sends to a receiver this iPhone trusts.
    enum TrustWarning: Equatable {
        /// A trusted receiver of the module has the same name: the new one may pose as it.
        case sameName(ReceiverPin)
        /// The module gets another receiver while one is trusted (a receiver set up again, or a new one).
        case another
    }

    enum Phase: Equatable {
        case loading
        /// The request, «Approve» and «Deny».
        case ready
        /// A new receiver: «Trust and Approve» or «Don't Trust».
        case trusting
        /// Face ID, sealing, sending.
        case working
        /// The opened values, until then.
        case showing(until: Date)
        case done(Outcome)
        case problem(Problem)
    }

    /// One shown value: the field's key and its value. The key stands in for the form field's label: a confirmation
    /// names only the bundle's form id, and the form's labels come only from the form route, which needs the action
    /// that opened the form and asks the module.
    struct Shown: Identifiable, Equatable {
        let key: String
        let value: String
        var id: String { key }
    }

    let id = UUID()
    let ref: PushConfirmRef
    private(set) var phase: Phase = .loading {
        didSet {
            if phase == .trusting { onTrustStep = true } else if phase == .ready { onTrustStep = false }
        }
    }
    /// The trust step is the one on screen: while it waits for the person, and while its answer is on its way.
    private(set) var onTrustStep = false
    private(set) var request: ConfirmRequest?
    private(set) var status: ReceiverStatus = .none
    /// A mint's "To save" facts: what this iPhone will make and save. Nil for any other request, and for a mint this
    /// iPhone cannot make (refused at once, `rules`).
    private(set) var mintFacts: MintFacts?
    private(set) var shown: [Shown] = []
    /// The trust step and a pairing's sheet: the receivers this iPhone already trusts for the request's module (none:
    /// a first receiver).
    private(set) var trusted: [ReceiverPin] = []
    /// A pairing with no code kept on this iPhone: the person scans or types it on the sheet (`enteredCode`).
    private(set) var codeOnSheet = false
    /// What the person scanned or typed on a pairing's sheet (`codeOnSheet`).
    var enteredCode = ""

    @ObservationIgnored private let api: any PushPublicAPI
    @ObservationIgnored private let keyring: DeviceKeyring
    @ObservationIgnored private let record: DeviceKeyRecord?
    @ObservationIgnored let engine: ConfirmEngine
    /// The receiver codes this iPhone kept (nil: none, as in a test that has no store).
    @ObservationIgnored private let kept: KeptReceiverCodes?
    /// The kept codes a pairing was checked against when it loaded: the approval is checked against the same ones.
    private var keptCodes: [String] = []
    @ObservationIgnored private let retry: CallRetry
    @ObservationIgnored private let showSleep: @Sendable (Duration) async -> Void
    /// The session's denial, for a request that was not sent to this iPhone (from the banner): the only answer then.
    @ObservationIgnored private let sessionDeny: (@MainActor () async throws -> Void)?
    @ObservationIgnored private let onDecided: @MainActor () -> Void
    @ObservationIgnored private var showTask: Task<Void, Never>?

    init(ref: PushConfirmRef, api: any PushPublicAPI, keyring: DeviceKeyring, record: DeviceKeyRecord?,
         engine: ConfirmEngine, kept: KeptReceiverCodes? = nil, retry: CallRetry,
         showSleep: @escaping @Sendable (Duration) async -> Void,
         sessionDeny: (@MainActor () async throws -> Void)?, onDecided: @escaping @MainActor () -> Void) {
        self.ref = ref
        self.api = api
        self.keyring = keyring
        self.record = record
        self.engine = engine
        self.kept = kept
        self.retry = retry
        self.showSleep = showSleep
        self.sessionDeny = sessionDeny
        self.onDecided = onDecided
    }

    // MARK: What the sheet shows

    /// This iPhone may approve: it holds the keys of the device the request was sent to, with its capability.
    var canApprove: Bool { record != nil && sessionDeny == nil && !ref.cap.isEmpty }

    /// The codes a pairing is checked against: the ones kept from a form, or, with none kept, what the person scanned
    /// or typed on the sheet (normalised).
    private var enteredCodes: [String] {
        guard codeOnSheet else { return keptCodes }
        let code = ReceiverCode.normalized(enteredCode)
        return code.isEmpty ? [] : [code]
    }

    /// A pairing's key against the codes the person entered on this iPhone; nil for any other request.
    var trustCheck: TrustCheck? {
        guard let request, request.trust != nil else { return nil }
        return engine.trustCheck(request, kept: enteredCodes)
    }

    /// What the person entered on a pairing's sheet is a whole code, and not this key's: the sheet says so.
    var isWrongEntry: Bool {
        guard codeOnSheet, case .mismatch(let fingerprint) = trustCheck else { return false }
        return ReceiverCode.normalized(enteredCode).count >= ReceiverCode.normalized(fingerprint).count
    }

    /// «Approve» can be pressed: any request but a pairing, and a pairing only when an entered code matches its key.
    var isApprovable: Bool {
        guard request?.trust != nil else { return true }
        if case .matches = trustCheck { return true }
        return false
    }

    /// Why this iPhone can only deny.
    enum DenyOnly: Equatable {
        /// No confirmation keys for this hub on this iPhone.
        case noKeys
        /// Opened from the banner, and not sent to this iPhone.
        case otherDevice
    }

    /// Why this iPhone can only deny, if it can.
    var denyOnly: DenyOnly? {
        guard request != nil, !canApprove else { return nil }
        return sessionDeny != nil ? .otherDevice : .noKeys
    }

    /// The person is deciding (or watching the values): a newer push does not replace the sheet.
    var isDeciding: Bool {
        switch phase {
        case .ready, .trusting, .working, .showing: true
        // A refusal on its way: the person is told how it ended.
        case .loading: request != nil
        default: false
        }
    }

    /// The trust step's (and a pairing's) warning, if the module already has a trusted receiver: one of the same name
    /// first.
    var trustWarning: TrustWarning? {
        guard let name = request?.receiverName, !trusted.isEmpty else { return nil }
        if let twin = trusted.first(where: { Self.sameName($0.name, name) }) { return .sameName(twin) }
        return .another
    }

    /// Two receiver names a person would read as one: the same once characters nobody sees, spaces around them, case,
    /// accents and full-width forms are set aside, and a number a service adds to a name that is taken (`macbook-pro-2`).
    static func sameName(_ a: String, _ b: String) -> Bool {
        func same(_ x: String, _ y: String) -> Bool {
            x.compare(y, options: [.caseInsensitive, .diacriticInsensitive, .widthInsensitive]) == .orderedSame
        }
        let a = seen(a).trimmingCharacters(in: .whitespacesAndNewlines)
        let b = seen(b).trimmingCharacters(in: .whitespacesAndNewlines)
        return same(a, b) || same(withoutNumber(a), withoutNumber(b))
    }

    /// A name as it is seen: without control, format and other characters drawn as nothing, nor the blank braille
    /// pattern (U+2800), and with a plain space for every kind of space.
    private static func seen(_ name: String) -> String {
        var out = String.UnicodeScalarView()
        for u in name.unicodeScalars {
            switch u.properties.generalCategory {
            case .control, .format: continue
            case _ where u.properties.isDefaultIgnorableCodePoint || u.value == 0x2800: continue
            default: out.append(u.properties.isWhitespace ? " " : u)
            }
        }
        return String(out)
    }

    /// A name without a trailing `-<digits>` (`macbook-pro-2` → `macbook-pro`); the name itself when it has none or is
    /// only that.
    private static func withoutNumber(_ name: String) -> String {
        guard let dash = name.lastIndex(of: "-"), dash != name.startIndex else { return name }
        let digits = name[name.index(after: dash)...]
        guard !digits.isEmpty, digits.allSatisfy(\.isASCII), digits.allSatisfy(\.isNumber) else { return name }
        return String(name[..<dash])
    }

    /// What decides whether Face ID starts by itself for a confirmation in a form's sheet (R8, SR1 C-M1).
    struct AutoStart: Equatable {
        /// The request waits for the person and can be approved here.
        var ready: Bool
        /// A `trust` item with no bundle: approving it only pins a key, no value leaves the phone.
        var purePairing: Bool
        /// The code of the key it pins.
        var keyCode: String?
        /// The code this sheet sent, normalised.
        var sentCode: String
        /// That code came from this sheet's camera.
        var scanned: Bool
        /// Seconds since the scan.
        var sinceScan: TimeInterval?
        /// The app is in front and never left it since the scan.
        var sceneStayedActive: Bool
        var status: ReceiverStatus
        /// A trust warning stands (the module already has a trusted receiver).
        var warned: Bool
        var voiceOver: Bool
        var switchControl: Bool
        /// It ran once in this sheet already (or was cancelled).
        var used: Bool
    }

    /// How long after the scan Face ID may still start by itself.
    static let autoStartWindow: TimeInterval = 10

    /// Face ID starts by itself only when every condition holds; the main button stays for the person otherwise.
    static func startsFaceID(_ a: AutoStart) -> Bool {
        guard a.ready, a.purePairing, let key = a.keyCode, !a.sentCode.isEmpty, key == a.sentCode, a.scanned,
              let since = a.sinceScan, since >= 0, since <= autoStartWindow, a.sceneStayedActive, !a.warned,
              !a.voiceOver, !a.switchControl, !a.used
        else { return false }
        switch a.status {
        case .new, .pinned: return true
        default: return false
        }
    }

    /// The time left at `now`, never below zero.
    func remaining(at now: Date) -> TimeInterval {
        max(0, (request?.expires ?? now).timeIntervalSince(now))
    }

    // MARK: Loading

    func load() async {
        do {
            loaded(try await api.confirmation(ref))
        } catch {
            failed(error)
        }
    }

    /// Step 1 on a fetched document; a receiver whose key changed or does not check is refused at once.
    func loaded(_ document: ConfirmDocument) {
        let r: ConfirmRequest
        do {
            r = try ConfirmRequest.make(document, ref: ref)
        } catch .settled(let state) {
            phase = .done(.settled(state))
            return
        } catch {
            phase = .problem(.loadFailed)
            return
        }
        request = r
        status = engine.status(r)
        mintFacts = engine.mintFacts(r)
        if r.trust != nil {
            keptCodes = kept?.codes(origin: ref.origin, module: r.module, now: engine.now()) ?? []
            codeOnSheet = keptCodes.isEmpty
            // The module's trusted receivers, listed and warned about as in the trust step. Unreadable: where the
            // receiver stands is not known either, and «Approve» reads both again first.
            do {
                trusted = try engine.trusted(r)
            } catch {
                status = .unknown
            }
        }
        guard engine.now() < r.expires else {
            phase = .done(.expired)
            return
        }
        if let (reason, outcome) = refusal(of: r) {
            // From loading straight to its outcome: it never looks like a request that waits for a yes.
            Task { await refuse(reason, as: outcome) }
        } else {
            phase = .ready
        }
    }

    /// What this iPhone refuses by itself, before Face ID and before any trust step.
    private func refusal(of r: ConfirmRequest) -> (ConfirmReason, Outcome?)? {
        guard canApprove, let record else { return nil }
        // A mint this iPhone cannot make (its rules or its shape).
        if r.mint != nil, mintFacts == nil { return (.rules, nil) }
        // A bundle this iPhone did not sign was not saved here.
        guard engine.bundleSigned(r, by: record.bundlePublic) else { return (.open, .forged) }
        switch status {
        case .changed: return (.receiverChanged, nil)
        case .badKey: return (.receiverKey, nil)
        default: return nil
        }
    }

    func failed(_ error: any Error) {
        phase = .problem(.loadFailed)
    }

    /// A refusal this iPhone makes without Face ID: unsigned, final; `outcome` is what the person sees (by default
    /// the reason's).
    private func refuse(_ reason: ConfirmReason, as outcome: Outcome? = nil) async {
        guard let r = request else { return }
        if phase != .loading { phase = .working }
        if await send(engine.unsigned(r, .failed, reason: reason)) { finish(outcome ?? .failed(reason)) }
    }

    // MARK: Deciding

    /// «Approve»: the trust step first for a new receiver (with the module's trusted receivers), else Face ID. When
    /// this iPhone could not read its trusted receivers, it reads them again first, and approves nothing while it
    /// cannot.
    func approve() async {
        guard phase == .ready, canApprove, isApprovable, let r = request else { return }
        guard !expireIfDue() else { return }
        if case .unknown = status {
            status = engine.status(r)
            switch status {
            case .unknown:
                phase = .problem(.notSent)
                return
            case .changed:
                await refuse(.receiverChanged)
                return
            case .badKey:
                await refuse(.receiverKey)
                return
            default:
                break
            }
            if r.trust != nil {
                // A pairing's trusted receivers were not read either: read now, and shown before anything is approved
                // when they bring a warning.
                do {
                    trusted = try engine.trusted(r)
                } catch {
                    status = .unknown
                    phase = .problem(.notSent)
                    return
                }
                if trustWarning != nil { return }
            }
        }
        // A pairing is the trust itself: Face ID pins it, with no step of its own.
        if case .new = status, r.trust == nil {
            do {
                trusted = try engine.trusted(r)
            } catch {
                phase = .problem(.notSent)
                return
            }
            phase = .trusting
            return
        }
        await run(trust: false)
    }

    /// «Try Again» after `notSent`: back to the request, nothing was sent.
    func tryAgain() {
        guard phase == .problem(.notSent) else { return }
        phase = .ready
        _ = expireIfDue()
    }

    /// «Trust and Approve» of the trust step.
    func trust() async {
        guard phase == .trusting else { return }
        guard !expireIfDue() else { return }
        await run(trust: true)
    }

    /// «Don't Trust»: denied, `untrusted`, unsigned.
    func distrust() async {
        guard phase == .trusting, let r = request else { return }
        phase = .working
        if await send(engine.unsigned(r, .denied, reason: .untrusted)) { finish(.denied) }
    }

    /// «Deny»: an unsigned denial, no Face ID; through the session when this iPhone holds no capability for it.
    func deny() async {
        guard phase == .ready || phase == .trusting, let r = request else { return }
        phase = .working
        if let sessionDeny {
            do {
                try await sessionDeny()
                finish(.denied)
            } catch let e as HubError where e.status == 409 {
                finish(.decided(e.details["state"]?.stringValue ?? ""))
            } catch let e as HubError where e.status == 410 {
                finish(.expired)
            } catch {
                phase = .problem(.sendFailed)
            }
            return
        }
        if await send(engine.unsigned(r, .denied)) { finish(.denied) }
    }

    /// One Face ID, then the engine's steps, then the answer.
    private func run(trust: Bool) async {
        guard let r = request, let record else { return }
        let back = phase
        phase = .working
        let keys: UnlockedDeviceKeys
        do {
            keys = try await keyring.unlock(record, reason: String(localized: L.Confirm.faceIDReason(r.item.title)))
        } catch .invalidated {
            // The only sure sign the keys are gone: Face ID was enrolled again, or the key no longer loads.
            keysGone(record)
            return
        } catch {
            // Cancelled or not recognised: nothing was sent; the person may try again.
            phase = back
            return
        }
        guard !expireIfDue(from: .working) else { return }
        let approval: ConfirmApproval
        let provider = keyring.provider
        do {
            // A mint's new bundle is signed with this iPhone's bundle key, as a form saved on it.
            approval = try engine.approve(r, keys: keys, trust: trust || r.trust != nil, kept: enteredCodes,
                                          signBundle: { try provider.signBundle(record, $0) })
        } catch is ConfirmTrustError {
            // Never reached through the sheet (Approve is disabled without a match): nothing was sent.
            phase = back
            return
        } catch {
            // A pin that could not be read or saved, a signature that could not be made: nothing was sent, and the
            // keys stay (deleting them would lose every bundle sealed to this iPhone for good).
            phase = .problem(.notSent)
            return
        }
        guard await send(approval.answer) else { return }
        let answer = approval.answer
        switch answer.decision {
        case .approved:
            if let bundle = approval.shown, let seconds = r.showSeconds {
                show(bundle, seconds: seconds)
            } else if let t = r.trust {
                // The code the person entered paired its receiver: a kept one is used up.
                if !codeOnSheet, case .matches(let code) = trustCheck {
                    kept?.consume(code, origin: ref.origin, module: r.module, now: engine.now())
                }
                finish(.paired(t.name))
            } else if let receiver = r.receiver {
                finish(.sent(receiver.name))
            } else {
                finish(.approved)
            }
        case .denied:
            finish(.denied)
        case .failed:
            let reason = ConfirmReason(rawValue: answer.reason) ?? .open
            finish(reason == .open && !engine.bundleSigned(r, by: keys.bundlePublic) ? .forged : .failed(reason))
        }
    }

    private func keysGone(_ record: DeviceKeyRecord) {
        keyring.forget(deviceID: record.deviceID)
        phase = .problem(.keysGone)
    }

    /// Sends an answer; answers whether the hub took it (a 409 or 410 ends the sheet with what it says).
    private func send(_ answer: ConfirmAnswerBody) async -> Bool {
        guard let r = request else { return false }
        do {
            switch try await ConfirmEngine.send(answer, for: r, api: api, retry: retry) {
            case .taken:
                return true
            case .decided(let state):
                finish(.decided(state))
            case .expired:
                finish(.expired)
            }
        } catch {
            phase = .problem(.sendFailed)
        }
        return false
    }

    private func finish(_ outcome: Outcome) {
        phase = .done(outcome)
        onDecided()
    }

    // MARK: Time

    /// The countdown reached zero: an undecided request ends `expired` (nothing is sent: the hub ends it itself).
    func tick() {
        _ = expireIfDue()
    }

    @discardableResult
    private func expireIfDue(from: Phase? = nil) -> Bool {
        guard let r = request, engine.now() >= r.expires else { return false }
        switch from ?? phase {
        case .ready, .trusting, .working:
            phase = .done(.expired)
            return true
        default:
            return false
        }
    }

    // MARK: Show

    /// The opened values on screen for `seconds`, then forgotten.
    private func show(_ bundle: DeviceBundle, seconds: Int) {
        shown = ConfirmFormat.sortedKeysForDisplay(bundle.values).map { Shown(key: $0, value: bundle.values[$0] ?? "") }
            + ConfirmFormat.sortedKeysForDisplay(bundle.bound).map { Shown(key: $0, value: bundle.bound[$0] ?? "") }
        phase = .showing(until: engine.now().addingTimeInterval(TimeInterval(seconds)))
        onDecided()
        let sleep = showSleep
        showTask = Task { [weak self] in
            await sleep(.seconds(seconds))
            self?.hideShown()
        }
    }

    /// «Hide», the time is up, the app left the screen or the sheet closed: the values are forgotten.
    func hideShown() {
        showTask?.cancel()
        showTask = nil
        shown = []
        if case .showing = phase { phase = .done(.shown) }
    }

    /// The sheet went away: nothing undecided is answered (the banner opens it again); shown values are forgotten.
    func dismissed() {
        hideShown()
    }
}

extension ConfirmFormat {
    /// Keys in the order they show: byte order, as everywhere else.
    static func sortedKeysForDisplay(_ map: [String: String]) -> [String] {
        map.keys.sorted { $0.utf8.lexicographicallyPrecedes($1.utf8) }
    }
}
