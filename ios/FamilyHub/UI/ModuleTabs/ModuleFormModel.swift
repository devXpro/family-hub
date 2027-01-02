import Foundation
import HubKit
import LocalAuthentication
import Observation
import SwiftUI

// A module's form (docs/CONTRACT.md "Forms", DESIGN.md §8.9), opened by an action of its tab: read from the hub with
// the action that opened it (the module's key, prefill and notice), drawn natively with the setup form's fields, and
// sent back; the module answers like a tab action. The same rules as the web's FormSheet: every field is sent (a
// datetime as RFC 3339 with the offset, a sealed one only sealed, with the form's own label), the submit waits for the
// required fields, a refusal shows at the field it names, and `key_expired` reads the form again for the new key and
// sends once more. A field with `seal: device` (docs/CONTRACT.md, "Sealed to the device") is drawn only when this
// iPhone's confirmation keys are among the ones the hub takes for the form; its value then goes only into the
// submission's bundle, sealed to this iPhone's own key with the text fields bound in, and never in `values`. Such a
// field, once seen, is remembered: a later read of the form that drops it or seals it elsewhere is refused whole.

@Observable
@MainActor
final class ModuleFormModel: Identifiable {
    /// Whether a form with fields sealed to the device can be filled on this iPhone.
    enum DeviceGate: Equatable {
        /// This iPhone's confirmation keys are among the ones the hub takes: the form is drawn.
        case ready
        /// The hub takes such forms, but not with keys of this iPhone (none yet, or ones it no longer lists): the
        /// person turns confirmations on first.
        case needsKeys
        /// The hub cannot take such a form: it sends no confirmations (push off), or it predates such forms.
        case hubCannot
    }

    /// A problem the form shows: the module's sentence at a field, or above the fields.
    struct Problem: Equatable {
        /// A field of the form; nil: above the fields.
        var field: String?
        var text: String
    }

    /// How a submit ended.
    enum Outcome {
        /// The module took it: its answer (the new document, a toast). The sheet closes.
        case done(TabActionResult)
        /// The module, its tab or the form went away, or was switched off: the sheet closes, the tab reads again.
        case gone(any Error)
        /// The sheet stays: a problem, an error, or nothing could be sent.
        case stays
    }

    let id = UUID()
    let moduleID: String
    let formID: String
    /// The action that opened the form (`section` and `row` "" for a document action).
    let opener: TabActionRequest
    let hub: ActiveHub
    /// This iPhone's confirmation keys (nil: none can be had, e.g. in a preview): what seals fields to the device.
    private let confirms: ConfirmCenter?
    private let language: String
    /// The action's own title, until the form's arrives.
    private let actionTitle: String

    /// The hub's form; nil while it loads.
    private(set) var form: ModuleForm?
    private(set) var loadError: (any Error)?
    /// What is in the fields, by key: a datetime as RFC 3339 (the module's prefill, or what was picked).
    var values: [String: String] = [:]
    /// What the fields held when the form was first read (the module's prefill): what "changed" is measured against.
    private(set) var initialValues: [String: String] = [:]
    /// Sealed fields too long to seal, after a submit.
    private(set) var tooLong: Set<String> = []
    private(set) var problem: Problem? {
        didSet { if problem != nil { problemCount += 1 } }
    }
    /// Grows with each problem shown: the sheet focuses its field, plays the error haptic and says it to VoiceOver.
    private(set) var problemCount = 0
    private(set) var saving = false
    /// An error of the hub's, for `errorAlert`.
    var error: (any Error)?

    /// What the sheet shows after the module took the form.
    enum Stage: Equatable {
        /// The fields.
        case fields
        /// The confirmation the module asked for (`confirmation`), in the sheet.
        case confirming
        /// A pairing form's wait for the module's confirmation.
        case waiting
    }

    private(set) var stage: Stage = .fields
    /// The confirmation shown in the sheet (`Stage.confirming`).
    private(set) var confirmation: ConfirmSheetModel?
    /// The module's answer, once it took the form: the tab takes its document when the sheet closes.
    private(set) var answer: TabActionResult?
    /// The wait ended with no confirmation: the sheet closes with the toast.
    private(set) var waitedOut = false
    /// The fields sealed to the device that `fillDeviceSealed` filled (the sealed prefill, wave 2): only these come
    /// back after a refusal; anything the person typed into such a field is gone once sent.
    private(set) var prefilledSealed: Set<String> = []
    /// What waited for this module when the form was sent, and when (R4): a confirmation the answer names, or the
    /// wait finds, must be newer. The tab opens a named one with it when the sheet closes (R7).
    private(set) var answerContext: ConfirmCenter.AnswerContext?
    /// The receiver's code this sheet sent (`pins: receiver`), normalised: the only key it shows in place (R5).
    private(set) var sentCode = ""
    /// Where the fields sealed to the device stand (docs/CONTRACT.md "Sealed prefill").
    private(set) var sealedMode: SealedMode = .plain
    /// The card of fields sealed to the device is covered (the app is not in front, the screen is captured, or the
    /// return from the background waits for Face ID).
    private(set) var cardCovered = false
    /// Grows with each wipe of the opened values: the sealed rows are made again (their undo stacks go with them).
    private(set) var wipeCount = 0
    /// The fields sealed to the device that a filled value is drawn masked in, whatever the form says (SR1 P-H1).
    private(set) var maskedKeys: Set<String> = []
    /// The first read's bundle: the only one «Open with Face ID» ever opens.
    @ObservationIgnored private var offered: FormBundle?
    /// The module's prefilled text of the first read (what C4 checked the bundle's bound text against).
    @ObservationIgnored private(set) var moduleText: [String: String] = [:]
    /// The schema the filled form is frozen to.
    @ObservationIgnored private var frozenSchema: [String]?
    /// When the app went to the background with opened values.
    @ObservationIgnored private var backgroundedAt: Date?
    @ObservationIgnored private var lockTask: Task<Void, Never>?
    /// The return from the background (SR1 P-M1, SR2 M-1); nothing uncovers the card while it is not `none`.
    @ObservationIgnored private(set) var coverGate: CoverGate = .none
    /// Grows with each check started and with each event that voids a check still up (the background, a lock, the
    /// sheet closing): only the check of the current generation may clear the gate.
    @ObservationIgnored private var checkGeneration = 0
    /// The scene is active, as the last scene event said (the sheet opens in an active scene).
    @ObservationIgnored private var inFront = true
    /// The screen is being captured, as last read or announced.
    @ObservationIgnored private var captureOn = false
    /// The sheet closed (`closed()`): a Face ID that ends after it fills nothing.
    @ObservationIgnored private(set) var isClosed = false
    /// The keys of the fields sealed to the device of the form the values were opened into: every wipe empties them,
    /// whatever form a re-read brought since (SR2 L-1).
    @ObservationIgnored private var openedKeys: Set<String> = []
    /// The app's state, read when opened values land (tests replace it).
    @ObservationIgnored var appState: @MainActor () -> UIApplication.State = { UIApplication.shared.applicationState }
    /// Whether the screen is being captured now (tests replace it).
    @ObservationIgnored var screenCaptured: @MainActor () -> Bool = { ScreenCapture.isCaptured }
    /// The background rule's biometrics-only check (no passcode); tests replace it.
    @ObservationIgnored var biometricCheck: @MainActor (String) async -> Bool = { await BiometricGate.check(reason: $0) }
    /// How long opened values may stay in the background before they are wiped.
    @ObservationIgnored var backgroundLimit: Duration = .seconds(60)
    @ObservationIgnored var lockSleep: @Sendable (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    /// How a scan-layout form is being filled.
    var scanMode: ScanMode = .camera
    /// The code went in by this sheet's camera (the confirmation says it matches the scanned code, and only then may
    /// Face ID start by itself).
    private(set) var scanned = false
    /// When the camera read it.
    private(set) var scannedAt: Date?
    /// The app left the front since the scan: no Face ID by itself.
    private(set) var sceneLeftSinceScan = false
    /// Face ID started by itself once in this sheet (or was cancelled): never again.
    private(set) var autoFaceIDUsed = false
    /// Confirmations the wait read and may not take (another device's, another kind): not read again.
    @ObservationIgnored private var refused: Set<String> = []
    @ObservationIgnored private var waitTask: Task<Void, Never>?
    /// The wait's rhythm (tests make it instant).
    @ObservationIgnored var waitPoll: Duration = .seconds(2)
    @ObservationIgnored var waitLimit: Duration = .seconds(10)
    @ObservationIgnored var waitSleep: @Sendable (Duration) async -> Void = { try? await Task.sleep(for: $0) }

    init(moduleID: String, formID: String, opener: TabActionRequest, actionTitle: String, hub: ActiveHub,
         confirms: ConfirmCenter?, language: String = AppLanguage.tag) {
        self.moduleID = moduleID
        self.formID = formID
        self.opener = opener
        self.actionTitle = actionTitle
        self.hub = hub
        self.confirms = confirms
        self.language = language
    }

    var fields: [FormField] { form?.fields ?? [] }

    /// The options of a `choice` or `people` field for this opening.
    func options(_ field: FormField) -> [FormOption] { form?.options(for: field) ?? [] }

    /// Takes what the person enters in `field` as it was drawn. An input drawn for a plain field may outlive, by a moment,
    /// the read that made the field a receiver's code, with the hub's text in it: what that one says is not taken.
    func enter(_ text: String, in field: FormField) {
        guard fields.contains(where: { $0.key == field.key && $0.pinsReceiver == field.pinsReceiver }) else { return }
        values[field.key] = text
    }

    /// Toggles one person of a `people` field: the value is the chosen ids joined by ",", in the options' order.
    func toggle(_ id: String, in field: FormField) {
        var chosen = Set((values[field.key] ?? "").split(separator: ",").map(String.init))
        if chosen.contains(id) { chosen.remove(id) } else { chosen.insert(id) }
        enter(options(field).map(\.id).filter(chosen.contains).joined(separator: ","), in: field)
    }

    /// The form starts with an `emoji` field followed by a `text` field: the apps draw the emoji tile and that field
    /// side by side at the top.
    var headerFields: (emoji: FormField, title: FormField)? {
        guard fields.count >= 2, fields[0].type == .emoji, fields[1].type == .text else { return nil }
        return (fields[0], fields[1])
    }

    /// Every field is one the app draws (`FieldRule`): otherwise "Update the app", and nothing is sent.
    var isDrawable: Bool { form?.isDrawable ?? true }

    /// For a form with fields sealed to the device, whether this iPhone can fill it (worked out with each read of the
    /// form); nil for any other form.
    private(set) var deviceGate: DeviceGate?

    /// The keys of fields this iPhone once saw sealed to the device that this read of the form no longer seals so
    /// (gone, not `sealed`, or sealed elsewhere): the form is refused, nothing is drawn or sent. Nil: none.
    private(set) var weakened: [String]?

    /// A form once read with a `pins: receiver` field came back without it (docs/CONTRACT.md "Pairing a receiver"): the
    /// form is refused, nothing is drawn or sent. Without the field, the code the person sends would not be kept, and
    /// the pairing it starts could not be checked against it.
    private(set) var pinsDropped = false

    /// Checks a read of the form against the fields this iPhone saw sealed to the device before, then remembers the
    /// ones it seals so now (`FormSealPinStore`): the weakened keys, or nil. The form's `pins: receiver` fields are
    /// checked and remembered the same way (`pinsDropped`). Throws when a store cannot be read: the form is not drawn
    /// then.
    private func checkSeals(_ fresh: ModuleForm) throws -> [String]? {
        if let store = confirms?.parts.formPins {
            let pinned = try store.fields(origin: hub.origin, module: moduleID, form: formID)
            let now = fresh.pinsFieldKeys
            pinsDropped = !pinned.isSubset(of: now)
            if !pinsDropped && !now.isSubset(of: pinned) {
                try store.add(origin: hub.origin, module: moduleID, form: formID, fields: now)
            }
        }
        guard let store = confirms?.parts.formSeals else { return nil }
        let pinned = try store.fields(origin: hub.origin, module: moduleID, form: formID)
        let weak = fresh.weakened(pinned)
        guard weak.isEmpty else { return weak }
        let device = fresh.deviceFieldKeys
        if !device.isSubset(of: pinned) {
            try store.add(origin: hub.origin, module: moduleID, form: formID, fields: device)
        }
        return nil
    }

    /// The gate of `form`: the hub says `confirm` and lists, with the form, the key id of this iPhone's key agreement
    /// key. A form without `device` comes from a hub that predates such forms (it would refuse any bundle).
    static func gate(_ form: ModuleForm, confirm: Bool, record: DeviceKeyRecord?) -> DeviceGate? {
        guard form.sealsToDevice else { return nil }
        guard confirm, let device = form.device else { return .hubCannot }
        guard let record, device.agree.contains(record.agreeKID) else { return .needsKeys }
        return .ready
    }

    private func updateGate() {
        deviceGate = form.flatMap {
            Self.gate($0, confirm: hub.document?.confirm == true, record: confirms?.record(for: hub))
        }
    }

    var title: String {
        let text = Self.text(form?.title, language)
        return text.isEmpty ? actionTitle : text
    }

    var formDescription: String? { Self.text(form?.description, language).nilIfEmpty }

    /// The module's label of the submit button; nil: the app's "Save".
    var submitTitle: String? { Self.text(form?.submit, language).nilIfEmpty }

    var notice: String? { form?.notice }

    /// The module's help line of a field in the app's language; nil without one.
    func help(_ field: FormField) -> String? { Self.text(field.help, language).nilIfEmpty }

    /// The label of a field in the app's language, else its key.
    func label(_ field: FormField) -> String {
        let text = Self.text(field.label, language)
        return text.isEmpty ? field.key : text
    }

    /// Every required field has a value: the submit button waits for it.
    /// Every required field has a value; in a fallback mode a field sealed to the device may stay empty (the module
    /// keeps what it stores, which it promised by offering its bundle).
    var isComplete: Bool {
        let keeps = keepsSealedWhenEmpty
        return fields.allSatisfy { !$0.required || Self.filled(values[$0.key] ?? "") || (keeps && $0.sealsToDevice) }
    }

    var canSubmit: Bool {
        form != nil && weakened == nil && !pinsDropped && isDrawable && (deviceGate == nil || deviceGate == .ready)
            && isComplete && !saving && (!isEdit || isDirty) && sealedFieldsAllowSubmit
    }

    /// Something differs from what the form brought (the person typed, picked or cleared it): closing asks first.
    var isDirty: Bool {
        guard form != nil else { return false }
        return Self.differs(values, initialValues)
    }

    /// The values differ, an absent key counting as "".
    static func differs(_ a: [String: String], _ b: [String: String]) -> Bool {
        Set(a.keys).union(b.keys).contains { (a[$0] ?? "") != (b[$0] ?? "") }
    }

    /// An edit form: opened for a row, with the module's prefill of it. Its ✓ waits until something changed.
    var isEdit: Bool { !opener.row.isEmpty && initialValues.values.contains { !$0.isEmpty } }

    /// A manifest text in the app's language (`pt-BR`, else `pt`, else English, else any).
    static func text(_ text: LocalizedText?, _ language: String) -> String {
        guard let text else { return "" }
        let primary = language.split(separator: "-").first.map(String.init) ?? language
        return text.values[language] ?? text.values[primary] ?? text.text(primary)
    }

    private static func filled(_ value: String) -> Bool {
        !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    // MARK: Reading

    /// Reads the form. The first answer fills the fields with the module's prefill; a later one (a new key) keeps
    /// what is in them, as `replaceForm` says. A `pins: receiver` field always starts empty, whatever the form brings:
    /// only what the person scans or types on this iPhone is ever kept as a receiver's code.
    func load() async {
        do {
            let fresh = try await read()
            if let weak = try checkSeals(fresh) {
                dropOpened()
                replaceForm(with: fresh)
                weakened = weak
                loadError = nil
                return
            }
            if form == nil {
                for f in fresh.fields {
                    switch f.type {
                    case .text: values[f.key] = f.pinsReceiver ? "" : f.value ?? ""
                    case .datetime: values[f.key] = f.value.flatMap { FormDatetime.parse($0) != nil ? $0 : nil } ?? ""
                    case .textarea, .emoji: values[f.key] = f.value ?? ""
                    case .choice:
                        // A prefill must name an offered option.
                        let offered = fresh.options(for: f).map(\.id)
                        values[f.key] = f.value.flatMap { offered.contains($0) ? $0 : nil } ?? ""
                    case .people:
                        // The offered people the prefill names, in the options' order.
                        let named = Set((f.value ?? "").split(separator: ",").map(String.init))
                        values[f.key] = fresh.options(for: f).map(\.id).filter(named.contains)
                            .joined(separator: ",")
                    default: break
                    }
                }
                initialValues = values
            }
            let first = form == nil
            // The fields' labels, for a confirmation of this form's bundle (`FormLabels`).
            FormLabels.keep(Dictionary(fresh.fields.map { ($0.key, Self.text($0.label, language)) },
                                       uniquingKeysWith: { a, _ in a }),
                            origin: hub.origin.string, module: moduleID, form: formID)
            // A later read never prefills (A1); in prefilled mode it must keep the form's schema (SR1 P-M4).
            if !first { checkFrozen(fresh) }
            if first, fresh.bundle != nil { sealedMode = .opening }
            replaceForm(with: fresh)
            loadError = nil
            updateGate()
            updateMasks(fresh)
            if first, let bundle = fresh.bundle {
                if isClosed {
                    sealedMode = .plain
                } else {
                    await prefill(bundle, form: fresh)
                }
            }
        } catch is CancellationError {
        } catch {
            if form == nil { loadError = error } else { self.error = error }
        }
    }

    /// Puts a read of the form in the place of the one on show: the only way `form` changes. What is in the fields stays,
    /// but not in one that is `pins: receiver` now and was not shown as such: the hub's text may be there, and a
    /// receiver's code is only what the person enters in a field shown as one. It starts empty, and nothing says any
    /// more that it was scanned. True when there is such a field.
    @discardableResult
    private func replaceForm(with fresh: ModuleForm) -> Bool {
        let asked = fresh.pinsFieldKeys.subtracting(form?.pinsFieldKeys ?? [])
        for key in asked {
            values[key] = ""
            initialValues[key] = ""
        }
        if !asked.isEmpty {
            markTyped()
            sentCode = ""
        }
        form = fresh
        return !asked.isEmpty
    }

    private func read() async throws -> ModuleForm {
        try await hub.call { [moduleID, formID, language, opener] in
            try await $0.form(moduleID: moduleID, formID: formID, language: language, opener: opener)
        }
    }

    // MARK: Sending

    /// The values to send: every field, a datetime as it is (RFC 3339) and a sealed one sealed to `key` for this form
    /// and field (an empty one is ""). A field sealed to the device is left out: its value goes only in the bundle. So
    /// is any other field under a key that a field sealed to the device uses (a form that reuses a key is not drawn at
    /// all; this holds even so, SR2 H-1). Throws `SealError` (nothing is sent then).
    static func payload(fields: [FormField], values: [String: String], key: SealKey?, module: String, form: String,
                        me: Me?) throws(SealError) -> [String: String] {
        var out: [String: String] = [:]
        let device = Set(fields.filter(\.sealsToDevice).map(\.key))
        for f in fields where !device.contains(f.key) {
            let value = values[f.key] ?? ""
            if f.type == .sealed && !value.isEmpty {
                guard let me else { throw .key }
                let target = SealTarget(module: module, account: me.account.id, person: me.person.id, field: f.key,
                                        form: form)
                out[f.key] = try Sealed.seal(value, to: key, for: target)
            } else {
                out[f.key] = value
            }
        }
        return out
    }

    /// The bundle of a submission (`DeviceKeyring.sealBundle`): the values of `form`'s fields sealed to the device,
    /// with its text fields bound in, sealed to this iPhone's own key for this hub, module, account, person and form.
    /// Nil for a form without such fields, or when none of them has a value. Throws `DeviceKeyError.unavailable`
    /// without keys, `ConfirmFormatError.tooLarge` past the bundle's 2 KiB.
    func bundle(_ form: ModuleForm, values: [String: String]) throws -> String? {
        guard form.sealsToDevice else { return nil }
        let parts = form.bundleParts(values)
        guard !parts.values.isEmpty else { return nil }
        guard let confirms, let me = hub.me, let entry = confirms.entry(for: hub) else {
            throw DeviceKeyError.unavailable
        }
        return try confirms.parts.keyring.sealBundle(values: parts.values, bound: parts.bound, entry: entry,
                                                     hub: hub.origin.string, module: moduleID,
                                                     account: me.account.id, person: me.person.id, form: formID)
    }

    /// The submit button.
    func submit() async -> Outcome {
        guard let form, canSubmit else { return .stays }
        let fields = form.fields
        tooLong = Set(fields.filter {
            $0.type == .sealed && !$0.sealsToDevice && Sealed.sealedBytes(values[$0.key] ?? "") > Sealed.maxSealedBytes
        }.map(\.key))
        guard tooLong.isEmpty else { return .stays }
        problem = nil
        saving = true
        defer { saving = false }
        if let confirms {
            // What already waits for this module, read afresh at the tap, so that only a newer confirmation is opened
            // for this answer (R4; SR2 L-8: the cached list may be 20 s old).
            await confirms.refreshPending(hub)
            answerContext = confirms.answerContext(module: moduleID)
        }
        // An address typed without a scheme gets `https://` before anything is sealed or bound, so what this iPhone
        // binds and what the module stores are the same text; the field shows what is sent.
        var typed = values
        for f in fields {
            guard let value = typed[f.key] else { continue }
            typed[f.key] = Autocomplete.normalized(value, type: f.type, autocomplete: f.autocomplete)
            if f.type == .text { values[f.key] = typed[f.key] }
        }
        // A sealed value's plaintext leaves the fields here, whatever happens next. It lives on in this call only, so
        // that a key the module replaced meanwhile (key_expired) is answered once with the new key without typing again.
        for f in fields where f.type == .sealed { values[f.key] = "" }
        var key = form.key
        var resent = false
        while true {
            let payload: [String: String]
            do {
                payload = try Self.payload(fields: fields, values: typed, key: key, module: moduleID, form: formID,
                                           me: hub.me)
            } catch {
                // No key, or one the app must not encrypt to: nothing was sent. A fresh form may bring a good one.
                problem = Problem(text: String(localized: L.Services.sealedBadKey))
                await load()
                return .stays
            }
            let bundle: String?
            do {
                bundle = try self.bundle(form, values: typed)
            } catch ConfirmFormatError.tooLarge {
                tooLong = Set(fields.filter(\.sealsToDevice).map(\.key))
                return .stays
            } catch {
                // This iPhone's keys are gone (or the form's own key is not one): nothing was sent. The gate shows
                // what the person can do.
                await load()
                if deviceGate == .ready { problem = Problem(text: String(localized: L.Services.errorGeneric)) }
                return .stays
            }
            do {
                let request = FormRequest(values: payload, opener: opener, bundle: bundle)
                // A row's form: the answer carries the row's page too, so its page changes with the list in one commit.
                let withPage = hub.document?.tabActionPage == true
                let result = try await hub.call { [moduleID, formID, language] in
                    try await $0.submitForm(moduleID: moduleID, formID: formID, language: language, request,
                                            page: withPage)
                }
                // A receiver's code this iPhone sent: kept, so the module's pairing confirmation is checked against
                // it (docs/CONTRACT.md "Pairing a receiver"). `form` is the one on show when the person pressed the
                // button, never a read since: only what was entered in a field shown as `pins` counts.
                if let pins = form.pinsField, let value = typed[pins.key], let confirms {
                    sentCode = ReceiverCode.normalized(value)
                    await confirms.keepReceiverCode(value, module: moduleID, on: hub)
                }
                return .done(result)
            } catch is CancellationError {
                return .stays
            } catch let refused as HubError where refused.code == .deviceRequired || refused.status == 400 {
                // The hub's own sentence: what it would not take (e.g. a key of an iPhone it no longer lists). The
                // form is read again, as the keys the hub takes may have changed.
                // Nothing sealed comes back here: the form is read again, and a re-read may change what it binds.
                problem = Problem(text: refused.message.isEmpty ? String(localized: L.Services.errorGeneric)
                                                                : refused.message)
                await load()
                return .stays
            } catch let refusal as HubError where refusal.code == .formRefused {
                if refusal.refusalCode == FormRefusalCode.keyExpired, !resent {
                    // The module's key changed: read the form again for the new one, and send once more.
                    resent = true
                    do {
                        let fresh = try await read()
                        if let weak = try checkSeals(fresh) {
                            dropOpened()
                            replaceForm(with: fresh)
                            weakened = weak
                            return .stays
                        }
                        if pinsDropped {
                            dropOpened()
                            replaceForm(with: fresh)
                            return .stays
                        }
                        checkFrozen(fresh)
                        let asksCode = replaceForm(with: fresh)
                        updateGate()
                        if asksCode {
                            // A receiver's code is asked for now, which the person has not entered: nothing goes
                            // without it.
                            problem = Problem(text: refusal.refusal ?? String(localized: L.Services.errorGeneric))
                            return .stays
                        }
                        key = fresh.key
                        continue
                    } catch is CancellationError {
                        return .stays
                    } catch {
                        self.error = error
                        return .stays
                    }
                }
                let field = refusal.refusalField.flatMap { name in fields.contains { $0.key == name } ? name : nil }
                values = Self.restoringSealed(values, from: typed, keys: prefilledSealed)
                problem = Problem(field: field, text: refusal.refusal ?? String(localized: L.Services.errorGeneric))
                return .stays
            } catch let error as HubError where error.status == 403 || error.status == 404 {
                return .gone(error)
            } catch {
                self.error = error
                return .stays
            }
        }
    }
}

// MARK: - The sealed prefill (docs/CONTRACT.md "Sealed prefill"; SEALED-PREFILL §2.4–§2.7; SR1 §2.2)

/// Where a form's fields sealed to the device stand.
enum SealedMode: Equatable, Sendable {
    /// No bundle offered (or one this form takes none of): the form as before.
    case plain
    /// The bundle is being checked and opened (Face ID): the sheet shows its loading state.
    case opening
    /// Filled from the bundle: ✓ waits for a change, and every save seals a fresh bundle.
    case prefilled
    /// Opened once, then wiped (the background, the device locked, a check that failed): «Open with Face ID».
    case locked
    /// The bundle was not opened: the fields stay empty («No changes»), and the reason says why.
    case fallback(PrefillFallback)
}

/// Why a bundle was not opened (SEALED-PREFILL §2.6), each with its own line under the sealed card.
enum PrefillFallback: Equatable, Sendable {
    /// Face ID was cancelled.
    case cancel
    /// Sealed on another of the person's iPhones.
    case other
    /// Sealed to a key no device holds now, or this iPhone's keys are gone (never deleted here: SR1 P-L4).
    case gone
    /// Its text differs from this record's.
    case mismatch
    /// Malformed, forged, foreign, or it did not open.
    case fail

    init(_ outcome: SealedPrefill.Outcome) {
        switch outcome {
        case .other: self = .other
        case .gone: self = .gone
        case .mismatch: self = .mismatch
        default: self = .fail
        }
    }
}

/// The background rule's check (SR1 P-M1): Face ID with the enrolled faces only, never the passcode. A UI gate over
/// values the app holds; no key is used.
enum BiometricGate {
    @MainActor static func check(reason: String) async -> Bool {
        let context = LAContext()
        defer { context.invalidate() }
        return (try? await context.evaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, localizedReason: reason))
            ?? false
    }
}

extension ModuleFormModel {
    /// The hub's label of the module (`Name · id`), for the Face ID prompt: never the module's own text.
    var moduleLabel: String {
        ConfirmRequest.moduleLabel(hub.snapshot?.account?.modules.first { $0.id == moduleID }?.name, module: moduleID)
    }

    /// The Face ID prompt of the prefill: «Open saved data · <module label>» (SR1 P-L5).
    var prefillReason: String { String(localized: L.Forms.prefillReason(moduleLabel)) }

    /// A bundle was offered and not opened: the module keeps what it stores when the sealed fields stay empty.
    var keepsSealedWhenEmpty: Bool {
        if case .fallback = sealedMode { return offered != nil }
        return false
    }

    /// The fields sealed to the device that have a value.
    private var filledSealed: [FormField] { fields.filter { $0.sealsToDevice && Self.filled(values[$0.key] ?? "") } }

    /// An edit form with two or more fields sealed to the device: a bundle replaces the stored one whole, so a partial
    /// one would silently drop the values left empty. They are sent all or none, in every mode (SR2 M-2), as the
    /// person cannot see what is stored unless the form was filled.
    private var sealedAllOrNone: Bool { isEdit && fields.filter(\.sealsToDevice).count >= 2 }

    /// The fields sealed to the device that are empty while another has a value, and that the rule asks for: every
    /// empty one in a fallback mode and in an edit form (`sealedAllOrNone`); in prefilled mode, only the ones the
    /// bundle filled (a value the person saw, now emptied), as one it never held stays empty as it was stored.
    private var sealedMissing: [FormField] {
        guard !filledSealed.isEmpty else { return [] }
        let empty = fields.filter { $0.sealsToDevice && !Self.filled(values[$0.key] ?? "") }
        switch sealedMode {
        case .fallback: return empty
        case .plain: return sealedAllOrNone ? empty : []
        case .prefilled:
            return sealedAllOrNone ? empty.filter { Self.filled(initialValues[$0.key] ?? "") } : []
        case .opening, .locked: return []
        }
    }

    /// ✓ and the fields sealed to the device: never while opening or locked; in prefilled mode not while every one is
    /// empty (no bundle would mean "keep"); in a fallback mode, and in any mode of an edit form with two or more, all
    /// of them or none (SR1 P-M3, SR2 M-2: a partial bundle would replace the stored one whole).
    var sealedFieldsAllowSubmit: Bool {
        switch sealedMode {
        case .opening, .locked: return false
        case .prefilled: return !filledSealed.isEmpty && sealedMissing.isEmpty
        case .plain, .fallback: return sealedMissing.isEmpty
        }
    }

    /// The prompt of an empty field sealed to the device: in a fallback mode «No changes» while all are empty; «Required»
    /// once another has a value and the all-or-none rule asks for it. Nil elsewhere (the field's own prompt).
    func sealedPrompt(_ field: FormField) -> String? {
        guard field.sealsToDevice else { return nil }
        if sealedMissing.contains(where: { $0.key == field.key }) { return String(localized: L.Forms.required) }
        guard keepsSealedWhenEmpty, filledSealed.isEmpty else { return nil }
        return String(localized: L.Forms.prefillUnchanged)
    }

    /// The line under an address the person changed in prefilled mode (SR1 P-L2): the saved login goes with it.
    func urlChanged(_ field: FormField) -> Bool {
        guard sealedMode == .prefilled || sealedMode == .locked, field.type == .text, field.autocomplete == "url"
        else { return false }
        return !DeviceBundle.sameBytes(values[field.key] ?? "", moduleText[field.key] ?? "")
    }

    // MARK: Opening

    /// The first read offered `bundle`: A2–A5 without Face ID, then one Face ID that opens it, then C2–C4, then fill.
    func prefill(_ bundle: FormBundle, form fresh: ModuleForm) async {
        offered = bundle
        moduleText = Dictionary(fresh.fields.filter { $0.type == .text }.map { ($0.key, $0.value ?? "") },
                                uniquingKeysWith: { first, _ in first })
        // A2, the app's part: the form is drawn as it is, and this iPhone can fill it.
        guard weakened == nil, !pinsDropped, fresh.isDrawable, deviceGate == .ready, SealedPrefill.takesPrefill(fresh),
              let binding = prefillBinding, let record = confirms?.record(for: hub)
        else {
            offered = nil
            sealedMode = .plain
            return
        }
        if let outcome = SealedPrefill.preflight(form: fresh, bundle: bundle, own: record.agreeKID,
                                                 agree: fresh.device?.agree ?? [], bundleKey: record.bundlePublic,
                                                 binding: binding) {
            if outcome == .none { offered = nil }
            sealedMode = outcome == .none ? .plain : .fallback(PrefillFallback(outcome))
            return
        }
        await open(bundle, form: fresh, record: record, binding: binding)
    }

    /// «Open with Face ID» of a locked card or after a cancelled Face ID: the first read's bundle only, never by
    /// itself, and only on the form it was offered with.
    func retryPrefill() async {
        guard let bundle = offered, let fresh = form, frozenSchema == nil || frozenSchema == SealedPrefill.schema(fresh),
              sealedMode == .locked || sealedMode == .fallback(.cancel),
              let binding = prefillBinding, let record = confirms?.record(for: hub),
              SealedPrefill.preflight(form: fresh, bundle: bundle, own: record.agreeKID, agree: fresh.device?.agree ?? [],
                                      bundleKey: record.bundlePublic, binding: binding) == nil
        else { return }
        await open(bundle, form: fresh, record: record, binding: binding)
    }

    private var prefillBinding: SealedPrefill.Binding? {
        guard let me = hub.me else { return nil }
        return SealedPrefill.Binding(hub: hub.origin.string, module: moduleID, account: me.account.id,
                                     person: me.person.id)
    }

    /// One Face ID (an opener with no signing key, ended at once), then C2–C4 against the module's text, then fill.
    private func open(_ bundle: FormBundle, form fresh: ModuleForm, record: DeviceKeyRecord,
                      binding: SealedPrefill.Binding) async {
        guard let confirms else { return }
        let back = sealedMode
        sealedMode = .opening
        do {
            let opened = try await confirms.parts.keyring.openBundle(
                bundle.value, record: record, hub: binding.hub, module: binding.module, account: binding.account,
                person: binding.person, form: bundle.form, reason: prefillReason)
            // The sheet closed while Face ID was up: nothing is filled (the opened bundle goes with this scope).
            guard !isClosed else {
                sealedMode = .plain
                return
            }
            switch SealedPrefill.fill(form: fresh, values: moduleText, opened: opened) {
            case .success(let filled):
                fillDeviceSealed(filled)
                openedKeys = fresh.deviceSealedKeys
                frozenSchema = SealedPrefill.schema(fresh)
                sealedMode = .prefilled
                await guardLanded()
                AccessibilityNotification.Announcement(String(localized: L.Forms.prefillFilled)).post()
                #if DEBUG
                // `-fakePrefillLock YES`: as after the background or a device lock (screenshots of the locked card).
                if UserDefaults.standard.string(forKey: "fakePrefillLock") == "YES" { lock() }
                #endif
            case .failure(let refused):
                sealedMode = .fallback(PrefillFallback(refused.outcome))
            }
        } catch DeviceKeyError.cancelled {
            sealedMode = back == .locked ? .locked : .fallback(.cancel)
        } catch DeviceKeyError.invalidated, DeviceKeyError.unavailable {
            // The keys are not deleted here (SR1 P-L4): a confirmation or Settings resets them.
            sealedMode = .fallback(.gone)
        } catch {
            sealedMode = .fallback(.fail)
        }
        // Nothing was filled: a gate set while the bundle was opening has nothing left to guard.
        if !holdsOpened, coverGate != .none, inFront { clearGate() }
    }

    /// A later read of a filled form whose schema differs: the opened values are wiped and the form falls back (SR1
    /// P-M4); it is never filled again from that read.
    func checkFrozen(_ fresh: ModuleForm) {
        guard let frozenSchema, frozenSchema != SealedPrefill.schema(fresh) else { return }
        dropOpened()
    }

    /// A re-read that is refused (another schema, a weakened form, a dropped `pins` field) while values are open: they
    /// are wiped against the form they were opened into, and the form falls back (SR2 L-1).
    private func dropOpened() {
        guard frozenSchema != nil || !prefilledSealed.isEmpty else { return }
        wipeOpened()
        frozenSchema = nil
        sealedMode = .fallback(.fail)
    }

    /// Wipes the opened values (`initialValues` too), and makes their rows again.
    private func wipeOpened() {
        wipeDeviceSealed()
        wipeCount += 1
    }

    /// Opened values just landed: where the app is not in front, they are covered at once, and where it went to the
    /// background (as the bundle was opening, or by the app's own state now), the return waits for the biometrics-only
    /// check (SR2 M-1). `.inactive` alone is the Face ID prompt's own: it covers and asks nothing.
    private func guardLanded() async {
        if screenCaptured() { captureOn = true }
        if appState() == .background {
            inFront = false
            if coverGate == .none { enterBackground(now: Date()) }
        }
        if coverGate != .none || !inFront || captureOn { cardCovered = true }
        // The app came back to the front while the bundle was opening: the check runs now (no `.active` will come).
        if coverGate == .needsBiometric, inFront { await returned(now: Date()) }
    }

    // MARK: Masking (SR1 P-H1)

    /// The service of the "drawn masked" record (per hub, module and field key): monotonic, in the Keychain.
    static let maskedForm = "masked"
    static let seenForm = "seen"

    /// Every read: which fields sealed to the device a filled value is drawn masked in. A value is drawn in clear only
    /// when this form draws it in clear and no earlier read on this phone ever drew that key masked; with no record
    /// (or one that cannot be read), it is masked. Then the record learns this read: "masked" first, and "seen" only
    /// for the keys whose "masked" is recorded (or that this form draws in clear), so a failed write leaves a key
    /// unseen, which is masked next time (SR2 L-6).
    func updateMasks(_ fresh: ModuleForm) {
        let device = fresh.fields.filter(\.sealsToDevice)
        guard !device.isEmpty else { return }
        let store = confirms?.parts.formMasks
        let seen = (try? store?.fields(origin: hub.origin, module: moduleID, form: Self.seenForm)) ?? nil
        let masked = (try? store?.fields(origin: hub.origin, module: moduleID, form: Self.maskedForm)) ?? nil
        let drawnMasked = Set(device.filter { Autocomplete.isSecureEntry(type: $0.type, autocomplete: $0.autocomplete) }
            .map(\.key))
        maskedKeys = Set(device.filter { f in
            guard let seen, let masked, seen.contains(f.key) else { return true }
            return drawnMasked.contains(f.key) || masked.contains(f.key)
        }.map(\.key))
        guard let store else { return }
        var learnt = Set(device.map(\.key))
        if !drawnMasked.isEmpty {
            do {
                try store.add(origin: hub.origin, module: moduleID, form: Self.maskedForm, fields: drawnMasked)
            } catch {
                learnt.subtract(drawnMasked)
            }
        }
        if !learnt.isEmpty { try? store.add(origin: hub.origin, module: moduleID, form: Self.seenForm, fields: learnt) }
    }

    /// The field `key` is sealed to the device and holds a value opened from the bundle: no focus by itself.
    func holdsOpenedValue(_ key: String) -> Bool {
        prefilledSealed.contains(key) && !(values[key] ?? "").isEmpty
    }

    /// A field sealed to the device whose value came from the bundle and is drawn masked whatever the form says.
    func forcesMask(_ field: FormField) -> Bool {
        field.sealsToDevice && prefilledSealed.contains(field.key) && maskedKeys.contains(field.key)
    }

    // MARK: Lifetime (SR1 P-M1, P-L3)

    /// There are opened values to protect.
    private var holdsOpened: Bool { sealedMode == .prefilled && !prefilledSealed.isEmpty }

    /// The return from the background (SR1 P-M1, SR2 M-1): `needsBiometric` once the app went to the background
    /// holding opened values (or they landed while it was there), `checking` while the biometrics-only check is up,
    /// and `none` again only when that check passes. While it is not `none`, neither `.active` nor the end of a capture
    /// uncovers the card.
    enum CoverGate: Equatable {
        case none, needsBiometric, checking
    }

    /// The scene changed. The sheet calls `sceneLeaving` itself for `.inactive` and `.background` and `sceneEntering`
    /// for `.active` (both synchronously, in the scene phase's `onChange`: the cover is drawn before the system's
    /// snapshot, and a late `.active` task can never lift the cover after a newer `.inactive`), then `sceneReturned`
    /// in a task. This one does both for a caller that has no such order to keep.
    func scene(_ phase: ScenePhase, now: Date = Date()) async {
        if phase == .active {
            sceneEntering()
            await sceneReturned(now: now)
        } else {
            sceneLeaving(phase, now: now)
        }
    }

    /// `.active`, at once: the app is in front. Set where the phase changes, never from a task that may run after a
    /// newer `.inactive` (SR3 N-1).
    func sceneEntering() { inFront = true }

    /// What `.active` does once the app is in front: the gate's check or the uncovering. A task that runs after a
    /// newer `.inactive` or `.background` (the app is no longer in front) does nothing; the next `.active` will.
    func sceneReturned(now: Date = Date()) async {
        guard inFront else { return }
        await returned(now: now)
    }

    /// `.inactive` or `.background`: the card is covered. In the background the gate is set (also while the bundle is
    /// still opening, so that a fill that lands after it is gated), and the values are wiped after `backgroundLimit`.
    func sceneLeaving(_ phase: ScenePhase, now: Date = Date()) {
        inFront = false
        if holdsOpened { cardCovered = true }
        guard phase == .background, holdsOpened || sealedMode == .opening else { return }
        enterBackground(now: now)
    }

    /// The app is in the background with opened values (or with a bundle opening): covered, gated, and wiped after
    /// `backgroundLimit` if the process runs that long.
    private func enterBackground(now: Date) {
        cardCovered = true
        coverGate = .needsBiometric
        checkGeneration += 1
        backgroundedAt = now
        lockTask?.cancel()
        lockTask = Task { [weak self, backgroundLimit, lockSleep] in
            await lockSleep(backgroundLimit)
            guard !Task.isCancelled, let self, self.backgroundedAt != nil else { return }
            self.lock()
        }
    }

    /// `.active`. With the gate set: wiped when `backgroundLimit` or more passed in the background (the suspended
    /// process could not do it, SR2 L-3), otherwise the biometrics-only check; a cancel or a failure wipes and locks.
    /// A nested `.active` while the check is up (its own prompt's) starts nothing and uncovers nothing.
    private func returned(now: Date) async {
        captureOn = screenCaptured()
        if captureOn { cardCovered = true }
        switch coverGate {
        case .checking:
            return
        case .none:
            lockTask?.cancel()
            lockTask = nil
            uncoverIfClear()
        case .needsBiometric:
            guard holdsOpened else {
                // The bundle is still opening: its fill runs the check when it lands.
                if sealedMode != .opening { clearGate() }
                return
            }
            lockTask?.cancel()
            lockTask = nil
            if let at = backgroundedAt, now.timeIntervalSince(at) >= Self.seconds(backgroundLimit) {
                lock()
                return
            }
            coverGate = .checking
            checkGeneration += 1
            let generation = checkGeneration
            let passed = await biometricCheck(prefillReason)
            guard passed else {
                lock()
                return
            }
            // The background, a lock or the sheet closing since: this check no longer decides.
            guard generation == checkGeneration, coverGate == .checking else { return }
            clearGate()
        }
    }

    /// The gate is open again: uncovered unless something else covers it.
    private func clearGate() {
        coverGate = .none
        checkGeneration += 1
        backgroundedAt = nil
        uncoverIfClear()
    }

    /// Uncovers the card only when nothing covers it: no gate, the scene in front, no capture.
    private func uncoverIfClear() {
        if coverGate == .none && inFront && !captureOn { cardCovered = false }
    }

    private static func seconds(_ d: Duration) -> TimeInterval {
        TimeInterval(d.components.seconds) + TimeInterval(d.components.attoseconds) / 1e18
    }

    /// The device locked (`protectedDataWillBecomeUnavailable`): wiped at once.
    func protectedDataGone() {
        guard holdsOpened else { return }
        lock()
    }

    /// The device was unlocked (`protectedDataDidBecomeAvailable`): if that happened while the app was away with opened
    /// values, it locked meanwhile (a suspended app may miss the lock itself, SR2 L-3), so they are wiped.
    func protectedDataBack() {
        guard holdsOpened, coverGate != .none else { return }
        lock()
    }

    /// The opened values are wiped and the card locked, with «Open with Face ID»; text edits stay.
    func lock() {
        lockTask?.cancel()
        lockTask = nil
        guard sealedMode == .prefilled else { return }
        coverGate = .none
        checkGeneration += 1
        backgroundedAt = nil
        wipeOpened()
        sealedMode = .locked
        cardCovered = captureOn
    }

    /// The screen is being captured (recorded, mirrored): the card is covered while it is.
    func captured(_ on: Bool) {
        captureOn = on
        if on {
            cardCovered = true
        } else {
            uncoverIfClear()
        }
    }

    /// Reads whether the screen is being captured now (the sheet appearing): a capture that started before it is
    /// covered too (SR2 L-2).
    func readCapture() {
        if screenCaptured() { captured(true) }
    }
}

/// Whether the screen is recorded, mirrored or shown elsewhere now, by any of the app's window scenes.
@MainActor
enum ScreenCapture {
    static var isCaptured: Bool {
        UIApplication.shared.connectedScenes.contains {
            ($0 as? UIWindowScene)?.traitCollection.sceneCaptureState == .active
        }
    }
}

// MARK: - Fields sealed to the device

extension ModuleFormModel {
    /// The one seam that fills fields sealed to the device (SPEC §1.9, the sealed prefill, wave 2). Today nothing calls
    /// it with values, and those fields start empty. Only fields of this form sealed to the device take a value; what
    /// they get counts as the form's own prefill (an edit form's ✓ still waits for a change).
    func fillDeviceSealed(_ filled: [String: String]) {
        for field in fields where field.sealsToDevice {
            guard let value = filled[field.key] else { continue }
            values[field.key] = value
            initialValues[field.key] = value
            prefilledSealed.insert(field.key)
        }
    }

    /// Every dismissal of the sheet: the values of fields sealed to the device leave memory, `initialValues` included,
    /// by the keys of this form and of the form they were opened into (SR2 L-1).
    func wipeDeviceSealed() {
        let keys = prefilledSealed.union(openedKeys).union(form?.deviceSealedKeys ?? [])
        values = Self.wipingSealed(values, keys: keys)
        initialValues = Self.wipingSealed(initialValues, keys: keys)
        prefilledSealed = []
        openedKeys = []
    }

    /// `values` with every field sealed to the device emptied.
    static func wipingSealed(_ values: [String: String], fields: [FormField]) -> [String: String] {
        wipingSealed(values, keys: Set(fields.filter(\.sealsToDevice).map(\.key)))
    }

    /// `values` with every key of `keys` it holds emptied.
    static func wipingSealed(_ values: [String: String], keys: Set<String>) -> [String: String] {
        var out = values
        for key in keys where out[key] != nil { out[key] = "" }
        return out
    }

    /// After a module's refusal: the prefilled fields sealed to the device (`keys`) get back what was sent, so the
    /// person fixes the field the module named and sends again; any other sealed field stays empty.
    static func restoringSealed(_ values: [String: String], from sent: [String: String], keys: Set<String>)
        -> [String: String] {
        var out = values
        for key in keys { if let value = sent[key] { out[key] = value } }
        return out
    }
}

// MARK: - The scan layout

extension ModuleFormModel {
    /// How a scan-layout form is filled: by the camera, or by typing the code.
    enum ScanMode: Equatable {
        case camera, code
    }

    /// The form's only field, when the form has the scan layout (`ModuleForm.scanLayoutField`) and nothing stops it
    /// from being drawn; nil for any other form.
    var scanField: FormField? {
        guard weakened == nil, !pinsDropped, isDrawable, deviceGate == nil || deviceGate == .ready else { return nil }
        return form?.scanLayoutField
    }

    /// The camera resumes after a refusal: its sentence has been shown.
    func clearProblem() { problem = nil }

    /// Where a scan-layout form opens: on the camera, unless there is none to use (no camera that scans, or it is not
    /// allowed) or VoiceOver is on, which types the code instead.
    static func startMode(cameraUsable: Bool, voiceOver: Bool) -> ScanMode {
        cameraUsable && !voiceOver ? .camera : .code
    }

    /// The characters of a receiver's code: RFC 4648 base32, upper case.
    static let codeAlphabet = Set("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567")
    /// A receiver's code has this many characters (its fingerprint without spaces).
    static let codeLength = 16

    /// What the camera read is a receiver's code: 16 characters of base32 once spaces and dashes are dropped.
    static func isReceiverCode(_ text: String) -> Bool {
        let code = ReceiverCode.normalized(text)
        return code.count == codeLength && code.allSatisfy(codeAlphabet.contains)
    }

    /// A code being typed, as the field shows it: only A–Z and 2–7 (small letters made capital), at most 16, in groups
    /// of four.
    static func typedCode(_ text: String) -> String {
        // A typed 0 or 1 is the O or the I it looks like, as `ReceiverCode.normalized` reads it.
        let kept = ReceiverCode.lookalikes(text.uppercased()).filter(codeAlphabet.contains).prefix(codeLength)
        return ReceiverCode.grouped(String(kept))
    }

    /// How many characters of a code are typed.
    static func codeCount(_ text: String) -> Int { ReceiverCode.normalized(text).count }
}

// MARK: - After the answer

extension ModuleFormModel {
    /// What the sheet does with the module's answer (docs/CONTRACT.md "Confirmations opened by an answer").
    enum Route: Equatable {
        /// A pairing form's answer names a confirmation: shown in the sheet when it is this sheet's pairing (R5).
        case confirm(String)
        /// A pairing form answered without one: the sheet waits a few seconds for this sheet's pairing (R6).
        case wait
        /// Anything else: the sheet closes (its sealed values wiped), the toast shows, and a confirmation the answer
        /// names opens over the tab when it passes R1–R4 (R7).
        case close
    }

    /// The answer's route. Only a pairing form (one with a `pins: receiver` field) ever keeps its sheet, and only
    /// where this iPhone can confirm.
    static func route(_ result: TabActionResult, pairing: Bool, confirms: Bool) -> Route {
        guard confirms, pairing else { return .close }
        if let id = result.confirm { return .confirm(id) }
        return .wait
    }

    /// The module took the form: true when the sheet stays, as this sheet's pairing (or the wait for it).
    func take(_ result: TabActionResult) async -> Bool {
        answer = result
        let pairing = form?.pinsField != nil && !sentCode.isEmpty
        switch Self.route(result, pairing: pairing, confirms: confirms != nil && hub.document?.confirm == true) {
        case .confirm(let id):
            guard let confirms, let context = answerContext else { return false }
            switch await confirms.inPlace(id, context: context, sentCode: sentCode, on: hub) {
            case .inPlace(let sheet):
                show(sheet)
                return true
            case .standard:
                // Not this sheet's pairing: the sheet closes first, then the standard sheet over the tab.
                return false
            case .none:
                // Not open yet (a 404): the wait for this sheet's pairing, then the toast.
                refused.insert(id)
                startWaiting()
                return true
            }
        case .wait:
            startWaiting()
            return true
        case .close:
            return false
        }
    }

    private func show(_ sheet: ConfirmSheetModel) {
        stopWaiting()
        confirmation = sheet
        stage = .confirming
        confirms?.showInPlace(sheet.ref.id)
    }

    /// Waits up to `waitLimit` for this sheet's pairing (R6): the module's pending list is read every `waitPoll`, and
    /// only a confirmation that passes R1, R4 and R5 is taken; any other is left alone, its banner too. Without one,
    /// `waitedOut` closes the sheet with the toast.
    func startWaiting() {
        guard let confirms, let context = answerContext else { return }
        stage = .waiting
        let module = moduleID
        waitTask?.cancel()
        waitTask = Task { [weak self, hub, waitPoll, waitLimit, waitSleep] in
            var waited = Duration.zero
            while waited < waitLimit {
                await waitSleep(waitPoll)
                waited += waitPoll
                guard !Task.isCancelled, let self, self.stage == .waiting else { return }
                await confirms.refreshPending(hub)
                let fresh = confirms.pending.filter { pending in
                    pending.module == module && !context.prior.contains(pending.id) && !self.refused.contains(pending.id)
                        && (pending.createdDate ?? .distantPast) >= context.at.addingTimeInterval(-ConfirmCenter.answerSkew)
                }
                for pending in fresh {
                    switch await confirms.inPlace(pending.id, context: context, sentCode: self.sentCode, on: hub) {
                    case .inPlace(let sheet):
                        guard self.stage == .waiting else { return }
                        self.show(sheet)
                        return
                    default:
                        self.refused.insert(pending.id)
                    }
                }
            }
            guard !Task.isCancelled, let self, self.stage == .waiting else { return }
            self.stopWaiting()
            self.waitedOut = true
        }
    }

    /// Stops waiting (a confirmation arrived, or the sheet closed).
    func stopWaiting() {
        waitTask?.cancel()
        waitTask = nil
    }

    /// The sheet closes (✕, a swipe down, the module's answer): the values of fields sealed to the device are wiped,
    /// the wait stops, an open confirmation is left undecided (the banner offers it again), and its pushes show again.
    func closed() {
        isClosed = true
        lockTask?.cancel()
        lockTask = nil
        checkGeneration += 1
        wipeDeviceSealed()
        stopWaiting()
        if let confirmation {
            confirmation.dismissed()
            confirms?.endInPlace(confirmation.ref.id)
        }
    }

    /// The module's answer as the tab takes it when the sheet closes: its document, the toast only when nothing was
    /// shown in its place, and the confirmation it names only when the sheet did not show it (the tab then applies
    /// R1–R4 to it, `ModuleTabModel.apply`).
    func closingAnswer(toast: Bool) -> TabActionResult? {
        guard var answer else { return nil }
        if stage != .fields { answer.confirm = nil }
        if !toast { answer.toast = nil }
        return answer
    }

    // MARK: Face ID by itself (R8)

    /// The camera of this sheet read the code (`scanned`), now.
    func markScanned(at date: Date = Date()) {
        scanned = true
        scannedAt = date
        sceneLeftSinceScan = false
    }

    /// The code was typed or pasted: no longer the camera's.
    func markTyped() {
        scanned = false
        scannedAt = nil
    }

    /// The app left the front.
    func sceneLeft() { sceneLeftSinceScan = true }

    /// The confirmation in the sheet is this sheet's pairing (R5) with no warning: the compact look.
    var showsCompactPairing: Bool {
        guard let confirmation, let request = confirmation.request else { return false }
        return ConfirmCenter.isThisSheetsPairing(request, sentCode: sentCode) && confirmation.trustWarning == nil
    }

    /// Whether Face ID starts by itself now: every condition of R8, once per sheet.
    func startsFaceID(now: Date = Date(), sceneActive: Bool, voiceOver: Bool, switchControl: Bool) -> Bool {
        guard stage == .confirming, let confirmation, let request = confirmation.request else { return false }
        return ConfirmSheetModel.startsFaceID(ConfirmSheetModel.AutoStart(
            ready: confirmation.phase == .ready && confirmation.canApprove && confirmation.isApprovable,
            purePairing: request.trust != nil && request.item.bundle == nil,
            keyCode: request.trust.flatMap { ReceiverCode.of(identity: $0.identity) },
            sentCode: sentCode, scanned: scanned,
            sinceScan: scannedAt.map { now.timeIntervalSince($0) },
            sceneStayedActive: sceneActive && !sceneLeftSinceScan,
            status: confirmation.status, warned: confirmation.trustWarning != nil,
            voiceOver: voiceOver, switchControl: switchControl, used: autoFaceIDUsed))
    }

    /// Face ID started by itself: never again in this sheet, whatever the person answers.
    func autoFaceIDStarted() { autoFaceIDUsed = true }
}

/// The module's codes of a refused form the app acts on.
enum FormRefusalCode {
    /// The module's key changed under a sealed value: read the form again for the new one.
    static let keyExpired = "key_expired"
}

extension String {
    /// nil for "".
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
