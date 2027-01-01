import Foundation
import HubKit
import Observation
import SwiftUI

/// The app's confirmations (docs/PUSH.md, "Confirmations"; docs/CONTRACT.md, "Confirmations"): the sheet a tapped push
/// or the pending banner opens, the active hub's pending list, this iPhone's device keys per hub (made with one Face
/// ID when the person turns confirmations on, registered with every put of the device), and the trusted receivers.
@Observable
@MainActor
final class ConfirmCenter {
    /// The confirmation sheet, when one is open (`RootView` presents it).
    var sheet: ConfirmSheetModel?
    /// How many sheets have been closed (approved, denied or dismissed): the module screens read their documents
    /// again when it grows, as the module may have learned the decision by then.
    private(set) var closedCount = 0
    /// The active hub's open confirmations for this person, newest first (the banner).
    private(set) var pending: [PendingConfirm] = []
    /// The hub `pending` is of.
    private(set) var pendingOrigin: HubOrigin?
    /// What the banner shows of them: not the one on screen in a form's sheet, nor what a form's sheet may take itself.
    private(set) var banner: [PendingConfirm] = []
    /// A pairing form's sheet that was sent: its module's confirmations wait for it, but those that waited before.
    @ObservationIgnored private var asking: (form: UUID, module: String, prior: Set<String>)?

    /// The tapped push whose sheet has not risen yet.
    @ObservationIgnored private var opening: ConfirmSheetModel?
    /// Takes a confirmation off the banner when its time is up.
    @ObservationIgnored private var expiry: Task<Void, Never>?
    @ObservationIgnored let parts: PushParts
    /// The receiver codes this iPhone sent with a form (`pins: receiver`), which a pairing's key is checked against.
    @ObservationIgnored let kept: KeptReceiverCodes
    /// The clock of the sheets and the answers.
    @ObservationIgnored var now: @Sendable () -> Date
    /// The retry of answers (tests make it instant).
    @ObservationIgnored var retry = CallRetry()
    /// How a `show` waits before it hides the values (tests make it instant).
    @ObservationIgnored var showSleep: @Sendable (Duration) async -> Void = { try? await Task.sleep(for: $0) }

    init(parts: PushParts) {
        self.parts = parts
        self.now = parts.now
        kept = KeptReceiverCodes(defaults: parts.defaults)
    }

    // MARK: Opening

    /// A tapped confirmation push: its sheet, fetched with the device's capability. One sheet at a time: a newer
    /// request replaces one that is still loading or already decided, never one the person is deciding.
    /// It rises once the request is here, at most `ScreenTiming.pushHold` after the tap, and with still bars then.
    func open(_ ref: PushConfirmRef) async {
        func isBusy() -> Bool { sheet.map { $0.isDeciding && $0.ref != ref } ?? false }
        guard !isBusy() else { return }
        let model = makeSheet(ref: ref, deny: nil)
        opening = model
        let tapped = ContinuousClock.now
        Task { await model.load() }
        while model.phase == .loading, tapped.duration(to: .now) < ScreenTiming.pushHold {
            try? await Task.sleep(for: .milliseconds(8))
        }
        // A newer tap, or a request that the person began to decide meanwhile.
        guard opening === model else { return }
        opening = nil
        if !isBusy() { sheet = model }
    }

    /// The banner's request: its document through the session, with this iPhone's capability when the request was
    /// sent to this iPhone; otherwise a sheet that can only deny (through the session).
    func open(_ pending: PendingConfirm, on hub: ActiveHub, device: String?) async {
        let (model, document, error) = await fetchSheet(id: pending.id, module: pending.module, on: hub, device: device)
        sheet = model
        if let document { model.loaded(document) } else if let error { model.failed(error) }
    }

    /// A confirmation's sheet through the session: the document with this iPhone's capability when it was sent to
    /// this iPhone, else a sheet that can only deny (through the session); the document or the error it ended with.
    private func fetchSheet(id: String, module: String?, on hub: ActiveHub, device: String?) async
        -> (ConfirmSheetModel, ConfirmDocument?, (any Error)?) {
        let deny: @MainActor () async throws -> Void = { [weak hub] in
            guard let hub else { return }
            try await hub.call { try await $0.denyConfirm(id: id) }
        }
        do {
            let document = try await hub.call { try await $0.confirmDocument(id: id, device: device) }
            let ref = PushConfirmRef(origin: hub.origin, id: id, device: device ?? "", cap: document.cap ?? "",
                                     module: module ?? document.module)
            return (makeSheet(ref: ref, deny: document.cap == nil || device == nil ? deny : nil), document, nil)
        } catch {
            let model = makeSheet(ref: PushConfirmRef(origin: hub.origin, id: id, device: device ?? "", cap: "",
                                                      module: module), deny: deny)
            return (model, nil, error)
        }
    }

    // MARK: Opened by an answer (`TabActionResult.confirm`)

    /// What the person did before an answer named a confirmation (docs/CONTRACT.md "Confirmations opened by an
    /// answer", R4): the module that answers, its open confirmations read before the tap or the submit, and when.
    struct AnswerContext: Equatable {
        let module: String
        let prior: Set<String>
        let at: Date
    }

    /// How far before the tap a named confirmation may have been written (`contract.ConfirmClockSkew`).
    static let answerSkew: TimeInterval = 60

    /// The context of a tap or a submit now, from the pending list as last read (`refreshPending` first for a fresh
    /// one).
    func answerContext(module: String) -> AnswerContext {
        AnswerContext(module: module, prior: Set(pending.filter { $0.module == module }.map(\.id)), at: now())
    }

    /// R1–R4 on a confirmation's document fetched for an answer: the module that answered (R1), this account and person
    /// (R2), open and holding this device's capability (R3), and fresh: not open before the tap, and written at most
    /// a minute before it (R4).
    static func passesAnswerRules(_ document: ConfirmDocument, id: String, context: AnswerContext, account: String,
                                  person: String) -> Bool {
        guard document.isOpen, document.cap?.isEmpty == false, document.id == id,
              document.module == context.module, let item = document.item,
              item.account == account, item.person == person,
              !context.prior.contains(id),
              let created = item.createdDate,
              created >= context.at.addingTimeInterval(-answerSkew)
        else { return false }
        return true
    }

    /// A named confirmation's sheet model, when it passes R1–R4; nil otherwise (or when it does not load).
    private func answeredSheet(_ id: String, context: AnswerContext, on hub: ActiveHub) async -> ConfirmSheetModel? {
        guard let me = hub.me, let device = entry(for: hub)?.deviceID else { return nil }
        let (model, document, _) = await fetchSheet(id: id, module: context.module, on: hub, device: device)
        guard let document,
              Self.passesAnswerRules(document, id: id, context: context, account: me.account.id, person: me.person.id)
        else { return nil }
        model.loaded(document)
        // `ConfirmRequest.make` checked it against the module too: anything it refused is not opened.
        guard model.request != nil else { return nil }
        return model
    }

    /// R7: a row's or the document's action answered with a confirmation it just asked for: the standard sheet opens
    /// over the tab at once, never while another is being decided. False when it does not pass R1–R4: the toast and
    /// the banner say it instead.
    func openAnswered(_ id: String, context: AnswerContext, on hub: ActiveHub) async -> Bool {
        if let sheet, sheet.isDeciding { return false }
        guard let model = await answeredSheet(id, context: context, on: hub) else { return false }
        if let sheet, sheet.isDeciding { return false }
        sheet = model
        return true
    }

    /// Where a confirmation named by a pairing form's answer goes.
    enum InPlace {
        /// R5 holds: drawn in the form's sheet.
        case inPlace(ConfirmSheetModel)
        /// It passes R1–R4 but is not this sheet's pairing: the sheet closes first, then the standard sheet.
        case standard
        /// Not one this iPhone opens (not open yet, another device's, stale, another module's).
        case none
    }

    /// R5: what a pairing form's sheet may draw in place: only a `trust` item with no bundle whose key's code is the
    /// code this sheet sent.
    static func isThisSheetsPairing(_ request: ConfirmRequest, sentCode: String) -> Bool {
        guard let trust = request.trust, request.item.bundle == nil, !sentCode.isEmpty,
              let code = ReceiverCode.of(identity: trust.identity)
        else { return false }
        return code == ReceiverCode.normalized(sentCode)
    }

    /// A confirmation named by a pairing form's answer (or found by its wait): R1–R4, then R5.
    func inPlace(_ id: String, context: AnswerContext, sentCode: String, on hub: ActiveHub) async -> InPlace {
        guard let model = await answeredSheet(id, context: context, on: hub), let request = model.request else {
            return .none
        }
        return Self.isThisSheetsPairing(request, sentCode: sentCode) ? .inPlace(model) : .standard
    }

    /// The one confirmation drawn in a form's sheet now: its push shows no banner (R9).
    private(set) var shownInPlace: String?

    /// A form's sheet shows this confirmation.
    func showInPlace(_ id: String) {
        shownInPlace = id
        drawBanner()
    }

    /// A pairing form is sent: until its sheet is gone (`formGone`) no banner comes for its module, as the sheet may show
    /// the confirmation itself. What the banner says already stays, and pushes keep their own rule (`arrivedInFront`).
    func formAsks(_ form: UUID, module: String) {
        asking = (form, module, Set(pending.filter { $0.module == module }.map(\.id)))
    }

    /// The form was not taken, or its sheet is gone: what it left open comes to the banner.
    func formGone(_ form: UUID) {
        guard asking?.form == form else { return }
        asking = nil
        drawBanner()
    }

    /// A form's sheet closed with its confirmation: its pushes show again, and the screens read again.
    func endInPlace(_ id: String) {
        guard shownInPlace == id else { return }
        shownInPlace = nil
        closedCount += 1
        drawBanner()
    }

    /// A confirmation's push arrived while the app is in front: true when it shows no banner, only because this very
    /// confirmation is on screen already, in a form's sheet or the confirmation sheet (R9).
    func arrivedInFront(_ ref: PushConfirmRef) -> Bool {
        ref.id == shownInPlace || sheet?.ref.id == ref.id
    }

    private func makeSheet(ref: PushConfirmRef, deny: (@MainActor () async throws -> Void)?) -> ConfirmSheetModel {
        let entry = (try? parts.store.entry(deviceID: ref.device)) ?? nil
        let record = entry.flatMap { parts.keyring.record(for: $0) }
        return ConfirmSheetModel(ref: ref, api: parts.publicAPI, keyring: parts.keyring, record: record,
                                 engine: ConfirmEngine(pins: parts.pins, now: now), kept: kept, retry: retry,
                                 showSleep: showSleep, sessionDeny: deny,
                                 onDecided: { [weak self] in self?.decided(ref) })
    }

    /// Closes the sheet.
    func close() {
        if sheet != nil { closedCount += 1 }
        sheet?.dismissed()
        sheet = nil
    }

    private func decided(_ ref: PushConfirmRef) {
        // What the person did: the banner moves away.
        pending.removeAll { $0.id == ref.id && pendingOrigin == ref.origin }
        drawBanner { withAnimation(.calmChange, $0) }
    }

    // MARK: The banner

    /// Reads the active hub's open confirmations (a hub whose discovery says `confirm`); silence on any failure. The
    /// launch reads them before the tabs are drawn (`ActiveHub.open`); later ones come as one new picture.
    func refreshPending(_ hub: ActiveHub) async {
        guard hub.document?.confirm == true, hub.state == .ready else {
            if pendingOrigin == hub.origin { show([], of: hub) }
            return
        }
        guard let list = try? await hub.call({ try await $0.pendingConfirms() }) else { return }
        show(list.filter(isOpen), of: hub)
    }

    /// The person of this hub left this iPhone: their confirmations go with them.
    func forget(_ origin: HubOrigin) {
        guard pendingOrigin == origin else { return }
        expiry?.cancel()
        pending = []
        pendingOrigin = nil
        asking = nil
        banner = []
    }

    private func show(_ open: [PendingConfirm], of hub: ActiveHub) {
        expiry?.cancel()
        if let next = open.compactMap(\.expiresDate).min() {
            let wait = max(0, next.timeIntervalSince(now()))
            expiry = Task { [weak self, weak hub] in
                try? await Task.sleep(for: .seconds(wait))
                guard !Task.isCancelled, let self, let hub, pendingOrigin == hub.origin else { return }
                show(pending.filter(isOpen), of: hub)
            }
        }
        if open != pending { pending = open }
        if pendingOrigin != hub.origin { pendingOrigin = hub.origin }
        drawBanner { hub.isOpening ? $0() : Dissolve.run($0) }
    }

    /// The banner follows what waits; by default as one picture that fades into the next.
    private func drawBanner(_ run: (() -> Void) -> Void = { Dissolve.run($0) }) {
        let next = pending.filter { item in
            if item.id == shownInPlace { return false }
            guard let asking else { return true }
            return item.module != asking.module || asking.prior.contains(item.id)
        }
        if next != banner { run { banner = next } }
    }

    /// Its time is not up by this iPhone's clock.
    private func isOpen(_ pending: PendingConfirm) -> Bool { (pending.expiresDate ?? .distantFuture) > now() }

    // MARK: Device keys

    /// This iPhone's device entry on the hub, if the app made one.
    func entry(for hub: ActiveHub) -> PushDeviceEntry? {
        guard let me = hub.me else { return nil }
        return (try? parts.store.entry(origin: hub.origin, personID: me.person.id, platform: .ios)) ?? nil
    }

    /// This iPhone's proven keys on the hub.
    func record(for hub: ActiveHub) -> DeviceKeyRecord? {
        entry(for: hub).flatMap { parts.keyring.record(for: $0) }
    }

    /// Turns confirmations on for this iPhone on the hub, or makes new keys: one Face ID makes and proves them, and
    /// the device is put again with them. A hub that takes new keys for this device only after a step-up (this app
    /// signed in with another passkey than the device's: 403 `step_up_required`) gets one, then the put again. Throws
    /// `DeviceKeyError` (cancelled: nothing changed), or the hub's refusal.
    func enable(_ hub: ActiveHub, registrar: PushRegistrar, target: PushRegistrar.Target) async throws {
        guard let entry = entry(for: hub) else { throw DeviceKeyError.unavailable }
        try await parts.keyring.enable(entry, hub: hub.origin.string, reason: String(localized: L.Confirm.faceIDEnable),
                                       now: now())
        try await hub.call(stepUp: L.Confirm.stepUpKeys) { _ in
            registrar.register(target)
            await registrar.idle()
            if let refused = registrar.refusals[entry.deviceID] { throw refused }
        }
    }

    // MARK: Pairing

    /// A form with a `pins: receiver` field was taken: its value is kept for the module on the hub, for ten minutes,
    /// and the pending list is read again (the module's pairing confirmation may be there already).
    func keepReceiverCode(_ value: String, module: String, on hub: ActiveHub) async {
        kept.keep(value, origin: hub.origin, module: module, now: now())
        await refreshPending(hub)
    }

    // MARK: Trusted receivers

    /// The receivers trusted on a hub, by module then name.
    func pins(_ origin: HubOrigin) -> [ReceiverPin] {
        ((try? parts.pins.pins(origin: origin)) ?? []).sorted {
            ($0.module, $0.name, $0.receiver) < ($1.module, $1.name, $1.receiver)
        }
    }

    /// «Forget»: the receiver is asked about again next time.
    func forget(_ pin: ReceiverPin) {
        try? parts.pins.delete(origin: pin.origin, module: pin.module, receiver: pin.receiver)
    }
}
