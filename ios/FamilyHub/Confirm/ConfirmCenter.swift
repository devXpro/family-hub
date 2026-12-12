import Foundation
import HubKit
import Observation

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
    func open(_ ref: PushConfirmRef) {
        if let sheet, sheet.isDeciding, sheet.ref != ref { return }
        let model = makeSheet(ref: ref, deny: nil)
        sheet = model
        Task { await model.load() }
    }

    /// The banner's request: its document through the session, with this iPhone's capability when the request was
    /// sent to this iPhone; otherwise a sheet that can only deny (through the session).
    func open(_ pending: PendingConfirm, on hub: ActiveHub, device: String?) async {
        let id = pending.id
        let deny: @MainActor () async throws -> Void = { [weak hub] in
            guard let hub else { return }
            try await hub.call { try await $0.denyConfirm(id: id) }
        }
        do {
            let document = try await hub.call { try await $0.confirmDocument(id: id, device: device) }
            let ref = PushConfirmRef(origin: hub.origin, id: id, device: device ?? "", cap: document.cap ?? "",
                                     module: pending.module)
            let model = makeSheet(ref: ref, deny: document.cap == nil || device == nil ? deny : nil)
            sheet = model
            model.loaded(document)
        } catch {
            let model = makeSheet(ref: PushConfirmRef(origin: hub.origin, id: id, device: device ?? "", cap: "",
                                                      module: pending.module), deny: deny)
            sheet = model
            model.failed(error)
        }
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
        pending.removeAll { $0.id == ref.id && pendingOrigin == ref.origin }
    }

    // MARK: The banner

    /// Reads the active hub's open confirmations (a hub whose discovery says `confirm`); silence on any failure.
    func refreshPending(_ hub: ActiveHub) async {
        guard hub.document?.confirm == true, hub.state == .ready else {
            if pendingOrigin == hub.origin { pending = [] }
            return
        }
        guard let list = try? await hub.call({ try await $0.pendingConfirms() }) else { return }
        let at = now()
        let open = list.filter { ($0.expiresDate ?? .distantFuture) > at }
        if open != pending || pendingOrigin != hub.origin {
            pending = open
            pendingOrigin = hub.origin
        }
    }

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
