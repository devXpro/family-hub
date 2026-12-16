import Foundation
import HubKit
import Observation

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

    /// Toggles one person of a `people` field: the value is the chosen ids joined by ",", in the options' order.
    func toggle(_ id: String, in field: FormField) {
        var chosen = Set((values[field.key] ?? "").split(separator: ",").map(String.init))
        if chosen.contains(id) { chosen.remove(id) } else { chosen.insert(id) }
        values[field.key] = options(field).map(\.id).filter(chosen.contains).joined(separator: ",")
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
    var isComplete: Bool { fields.allSatisfy { !$0.required || Self.filled(values[$0.key] ?? "") } }

    var canSubmit: Bool {
        form != nil && weakened == nil && !pinsDropped && isDrawable && (deviceGate == nil || deviceGate == .ready)
            && isComplete && !saving && (!isEdit || isDirty)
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
    /// what is in them. A `pins: receiver` field always starts empty, whatever the form brings: only what the person
    /// scans or types on this iPhone is ever kept as a receiver's code.
    func load() async {
        do {
            let fresh = try await read()
            if let weak = try checkSeals(fresh) {
                form = fresh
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
            form = fresh
            loadError = nil
            updateGate()
        } catch is CancellationError {
        } catch {
            if form == nil { loadError = error } else { self.error = error }
        }
    }

    private func read() async throws -> ModuleForm {
        try await hub.call { [moduleID, formID, language, opener] in
            try await $0.form(moduleID: moduleID, formID: formID, language: language, opener: opener)
        }
    }

    // MARK: Sending

    /// The values to send: every field, a datetime as it is (RFC 3339) and a sealed one sealed to `key` for this form
    /// and field (an empty one is ""). A field sealed to the device is left out: its value goes only in the bundle.
    /// Throws `SealError` (nothing is sent then).
    static func payload(fields: [FormField], values: [String: String], key: SealKey?, module: String, form: String,
                        me: Me?) throws(SealError) -> [String: String] {
        var out: [String: String] = [:]
        for f in fields where !f.sealsToDevice {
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
            // What already waits for this module, so that only a newer confirmation is opened for this answer (read
            // afresh for a pairing form, whose sheet may wait for one).
            if form.pinsField != nil { await confirms.refreshPending(hub) }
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
                let result = try await hub.call { [moduleID, formID, language] in
                    try await $0.submitForm(moduleID: moduleID, formID: formID, language: language, request)
                }
                // A receiver's code this iPhone sent: kept, so the module's pairing confirmation is checked against
                // it (docs/CONTRACT.md "Pairing a receiver").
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
                            self.form = fresh
                            weakened = weak
                            return .stays
                        }
                        if pinsDropped {
                            self.form = fresh
                            return .stays
                        }
                        self.form = fresh
                        updateGate()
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

    /// Every dismissal of the sheet: the values of fields sealed to the device leave memory.
    func wipeDeviceSealed() {
        values = Self.wipingSealed(values, fields: fields)
        prefilledSealed = []
    }

    /// `values` with every field sealed to the device emptied.
    static func wipingSealed(_ values: [String: String], fields: [FormField]) -> [String: String] {
        var out = values
        for field in fields where field.sealsToDevice && out[field.key] != nil { out[field.key] = "" }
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
        let kept = text.uppercased().filter(codeAlphabet.contains).prefix(codeLength)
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
