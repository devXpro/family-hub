import Foundation
import HubKit
import Observation
import SwiftUI

// C3's logic: a module's setup form, built from the module's own fields exactly as the web's `SetupSheet.tsx` builds
// it (docs/CONTRACT.md "Setup"). Values are never sent back by the hub, so every field starts empty; a field the
// service keeps says so in its placeholder, and an empty field is left as it is. A module may split the form into
// steps: it names the step to show, and only that step's filled fields are sent; once done it shows no form, only the
// reset, and halfway through it can start over. A sealed field is encrypted on the phone to the module's key
// (`Sealed.seal`); its plaintext leaves the form as it is sent, whatever happens next, and only its sealed form goes
// out. A `code` field shows the module's code of the step (`SetupState.codes`) and is never sent; a step of only code
// fields waits for something outside the hub: "Check" reads the setup again (a GET, as any re-read), and the sheet reads
// the step again every `SetupCode.waitSeconds` while it shows it (docs/CONTRACT.md "Setup codes"). Five failed reads in
// a row stop that until the person retries.

/// The step a stepped setup shows, and where it stands among the module's steps (the web's `stepOf`).
struct SetupStepAt: Equatable {
    let step: SetupStep
    let index: Int
    let total: Int

    /// The step the module names, else the first; nil for a form without steps.
    init?(steps: [SetupStep], current: String?) {
        guard !steps.isEmpty else { return nil }
        let index = steps.firstIndex { $0.id == current } ?? 0
        self.step = steps[index]
        self.index = index
        self.total = steps.count
    }

    var isLast: Bool { index == total - 1 }
}

@Observable
@MainActor
final class SetupForm {
    /// What the form says by itself, above the module's own problem.
    enum Notice: Equatable {
        /// The module's key changed under a sealed value: type it again.
        case keyExpired
        /// The key can't be encrypted to: nothing was sent.
        case badKey
    }

    /// How a submit ended.
    enum Outcome: Equatable {
        /// Saved and accepted: the sheet closes with `setup.saved`.
        case saved
        /// Nothing to send: the sheet closes.
        case nothingToSend
        /// The form stays: a next step, a problem, a cancelled step-up or an error.
        case stays
    }

    /// The three ways to clear a setup (every key "").
    enum Clearing {
        case reset, signOut, startOver
    }

    let card: ServiceCard
    let hub: ActiveHub
    /// The services' caches follow every answer.
    private let changed: (SetupState) async -> Void

    /// `GET …/setup`; nil while it loads.
    private(set) var state: SetupState?
    private(set) var loadError: (any Error)?
    /// What was typed, by field key.
    var values: [String: String] = [:]
    /// Required fields left empty, after a submit.
    private(set) var missing: Set<String> = []
    /// Sealed fields too long to seal, after a submit.
    private(set) var tooLong: Set<String> = []
    private(set) var notice: Notice?
    private(set) var saving = false
    /// «Check» was pressed.
    private(set) var checking = false
    private(set) var clearing = false
    /// An error of the form's own action, for `errorAlert`.
    var error: (any Error)?
    /// The step shown before the last answer, to start a fresh form on a new step.
    private var shownStep: String?

    init(card: ServiceCard, hub: ActiveHub, changed: @escaping (SetupState) async -> Void) {
        self.card = card
        self.hub = hub
        self.changed = changed
    }

    private var steps: [SetupStep] { card.module?.setupSteps ?? [] }
    private var name: String { ServicesFormat.quote(card.name) }

    /// The step to show, for a stepped setup.
    var at: SetupStepAt? { state.flatMap { SetupStepAt(steps: steps, current: $0.step) } }

    /// A finished stepped setup has no form, only the done card and the reset.
    var isFinishedSteps: Bool {
        guard let state, at != nil else { return false }
        return state.configured && state.error == nil
    }

    /// What the services say before the setup is read: it is set up, and so a stepped one has no form to show.
    var looksConfigured: Bool {
        card.isPersonal ? hub.data[.ownSetup(card.id)] == .configured : card.module?.isSetUp == true
    }
    var looksFinished: Bool { looksConfigured && !steps.isEmpty }

    /// This step's fields (all of them without steps).
    var fields: [SetupField] {
        let all = state?.fields ?? []
        guard let at else { return all }
        return all.filter { $0.step == at.step.id }
    }

    /// Every field of this step is one the app draws (docs/CONTRACT.md "What a client does not know, it does not
    /// draw"), and the keys of every step are unique and of the key form (SR2 H-1): otherwise the sheet says "Update
    /// the app" and nothing is sent.
    var isDrawable: Bool { FieldRule.isDrawable(fields) && FieldRule.validKeys((state?.fields ?? []).map(\.key)) }

    /// Something is typed in this step: closing asks first.
    var isDirty: Bool { fields.contains { !(values[$0.key] ?? "").isEmpty } }

    /// A step of only `code` fields: it waits for something outside the hub (the person types the code elsewhere), so
    /// it offers "Check" instead of ✓ and is read again while it shows.
    var isWaiting: Bool {
        guard at != nil, state != nil, isDrawable, !isFinishedSteps else { return false }
        let fields = self.fields
        return !fields.isEmpty && fields.allSatisfy { $0.type == .code }
    }

    /// The module's code of a `code` field at this step; nil while it has none.
    func code(_ field: SetupField) -> String? {
        guard field.type == .code else { return nil }
        return state?.codes[field.key]
    }

    /// The fields the person types into, in order (never a code, which is shown).
    var typedFields: [SetupField] { fields.filter { $0.type != .code } }

    /// ✓ can be pressed: the step is drawn, something is typed, and every required field it does not keep yet has a
    /// value.
    var canSubmit: Bool {
        guard state != nil, !saving, isDrawable, !isWaiting else { return false }
        let filled = { (f: SetupField) in !(self.values[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        return fields.contains(where: filled) && fields.allSatisfy { !$0.required || $0.set || filled($0) }
    }

    /// The configured setup offers the reset («Выйти» for a personal one); halfway through a stepped one, «Начать заново».
    var offersReset: Bool { state?.configured == true }
    var offersStartOver: Bool { state?.configured != true && (at?.index ?? 0) > 0 }

    /// The label of a field in the app's language (its key when the manifest gives none).
    static func label(_ field: SetupField, language: String = ServicesFormat.language) -> String {
        let text = field.label.text(language)
        return text.isEmpty ? field.key : text
    }

    /// The module's help line of a field in the app's language; nil without one.
    static func help(_ field: SetupField, language: String = ServicesFormat.language) -> String? {
        let text = field.help?.text(language) ?? ""
        return text.isEmpty ? nil : text
    }

    /// The step's note: the freshest copy (the setup state's), else the manifest's.
    var note: String? {
        guard let at else { return nil }
        let text = (state?.note ?? at.step.note)?.text(ServicesFormat.language) ?? ""
        return text.isEmpty ? nil : text
    }

    /// The problem card's words: the form's own notice, else the module's error code in the manifest's words, else the
    /// hub's own words for it, else the generic ones (the web's `setupErrorText`).
    var problem: String? {
        if notice == .badKey { return String(localized: L.Services.sealedBadKey) }
        let code = notice == .keyExpired ? "key_expired" : state?.error
        guard let code, !code.isEmpty else { return nil }
        let given = code == state?.error ? state?.errorText : nil
        let manifest = (given ?? card.module?.setupErrors[code])?.text(ServicesFormat.language) ?? ""
        if !manifest.isEmpty { return manifest }
        switch code {
        case "invalid_credentials":
            return String(localized: L.Services.errorInvalidCredentials)
        case "key_expired":
            let sealed = fields.filter { $0.type == .sealed }.map { ServicesFormat.quote(Self.label($0)) }
            return String(localized: L.Services.errorKeyExpired(sealed.joined(separator: ", ")))
        default:
            return String(localized: L.Services.errorGeneric)
        }
    }

    // MARK: Reading

    /// Until when a waiting step is not read again, nor checked: the hub limits setup reads (429 `rate_limited`, 30 a
    /// minute with the status reads), and asked to wait (`Retry-After`). That is still waiting, never an error. Nil once
    /// the wait is over.
    private(set) var pausedUntil: Date?
    private var pauseEnd: Task<Void, Never>?

    /// The waits a 429 asks for, in seconds: its `Retry-After` within 3...60, else 10 (a proxy's huge value would freeze
    /// the reads for days).
    static func pauseSeconds(_ retryAfter: Int?) -> Int {
        guard let retryAfter else { return 10 }
        return min(max(retryAfter, 3), 60)
    }

    /// The hub said "too many reads": wait as it says before the next one.
    private func pause(_ error: any Error) -> Bool {
        guard let e = error as? HubError, e.code == .rateLimited else { return false }
        let seconds = Self.pauseSeconds(e.retryAfter)
        pausedUntil = Date().addingTimeInterval(TimeInterval(seconds))
        pauseEnd?.cancel()
        pauseEnd = Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled else { return }
            self?.pausedUntil = nil
        }
        return true
    }

    private var isPaused: Bool { pausedUntil.map { $0 > Date() } ?? false }

    /// The failed reads of a waiting step in a row (a 429 is none).
    private(set) var failedReads = 0
    /// After this many failed reads in a row the step is not read again by itself.
    static let maxFailedReads = 5

    /// The waiting step stopped reading by itself: «Couldn't refresh» with «Retry» (`check`). The code stays on screen:
    /// only an answer that names another step takes it away.
    var readsStopped: Bool { isWaiting && failedReads >= Self.maxFailedReads }

    /// When the setup was last read (or written): a waiting step shown again later is read at once.
    private var lastRead: Date?

    /// A waiting step's next read is due now (it was last read at least `waitSeconds` ago).
    var isReadDue: Bool { lastRead.map { Date().timeIntervalSince($0) >= TimeInterval(Self.waitSeconds) } ?? true }

    /// How often a waiting step is read again (`SetupCode.waitSeconds`; DEBUG: `-setupWaitSeconds <n>`).
    static var waitSeconds: Int {
        #if DEBUG
        let n = UserDefaults.standard.integer(forKey: "setupWaitSeconds")
        if n > 0 { return n }
        #endif
        return SetupCode.waitSeconds
    }

    /// A waiting step's read again (every `waitSeconds` while the sheet shows it): the answer replaces the state, and
    /// the services follow once it is done. A failed read says nothing until `maxFailedReads` of them in a row; then
    /// the reads stop (`readsStopped`). A 429 waits for the hub's `Retry-After`.
    func reread() async {
        guard isWaiting, !saving, !checking, !clearing, !readsStopped, !isPaused else { return }
        let step = at?.step.id
        let read: SetupState
        do {
            read = try await hub.call { try await $0.setup(moduleID: card.id) }
        } catch is CancellationError {
            return
        } catch {
            lastRead = Date()
            if !pause(error) { failedReads += 1 }
            return
        }
        markRead()
        let next = read
        guard !saving, !checking, !clearing, at?.step.id == step else { return }
        let changedState = next != state
        apply(next)
        if changedState, next.configured || at?.step.id != step { await changed(next) }
    }

    /// A good answer: the reads go on as usual.
    private func markRead() {
        lastRead = Date()
        failedReads = 0
        pausedUntil = nil
        pauseEnd?.cancel()
    }

    /// Reads the setup afresh (each time the sheet opens, and after a key problem).
    func load() async {
        do {
            apply(try await hub.call { try await $0.setup(moduleID: card.id) })
            markRead()
            loadError = nil
        } catch is CancellationError {
        } catch {
            if state == nil { loadError = error }
        }
    }

    private func isNewStep(_ next: SetupState) -> Bool {
        state != nil && SetupStepAt(steps: steps, current: next.step)?.step.id != shownStep
    }

    /// A new state; a new step starts a fresh form, and moves in calmly.
    private func apply(_ next: SetupState) {
        guard isNewStep(next) else {
            take(next)
            return
        }
        let before = values.keys
        withAnimation(.calmChange) { take(next) }
        // What was typed in the step before is forgotten once its fields are out of sight, also on a phone that is late with
        // its pictures (the animation's own completion counts the time, not the frames).
        Task {
            try? await Task.sleep(for: .seconds(1))
            let shown = Set(fields.map(\.key))
            for key in before where !shown.contains(key) { values[key] = nil }
        }
    }

    private func take(_ next: SetupState) {
        state = next
        let step = at?.step.id
        if step != shownStep {
            // The step before leaves as it was sent (`apply`): a field that empties on its way out is seen.
            for field in fields { values[field.key] = nil }
            missing = []
            tooLong = []
            notice = nil
            shownStep = step
        }
    }

    // MARK: Saving

    /// The values to send for this step, sealed where the field is sealed: only the filled fields, and a sealed one
    /// only in its sealed form. Throws `SealError` (nothing is sent then).
    static func payload(fields: [SetupField], values: [String: String], key: SealKey?, module: String,
                        me: Me?) throws(SealError) -> [String: String] {
        var out: [String: String] = [:]
        // A code is the module's: it is never sent.
        for f in fields where f.type != .code {
            guard let value = values[f.key], !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                continue
            }
            if f.type == .sealed {
                guard let me else { throw .key }
                let target = SealTarget(module: module, account: me.account.id, person: me.person.id, field: f.key)
                out[f.key] = try Sealed.seal(value, to: key, for: target)
            } else {
                out[f.key] = value
            }
        }
        return out
    }

    /// "Check" of a waiting step (and «Retry» once its reads stopped): reads the setup again now, a GET as any re-read,
    /// so it needs no passkey. The sheet stays and shows what the module answered, as after its own re-read: the done
    /// card, the next step, the same one or a problem. Off while the hub asks to wait.
    var canCheck: Bool { state != nil && !saving && !checking && !clearing && isWaiting && pausedUntil == nil }

    func check() async {
        guard canCheck else { return }
        checking = true
        let next: SetupState
        do {
            // Over with the answer: the step it may bring was not pressed for.
            defer { checking = false }
            next = try await hub.call { try await $0.setup(moduleID: card.id) }
        } catch is CancellationError {
            return
        } catch {
            // Too many reads: the step keeps waiting, and asks again after the hub's Retry-After.
            if !pause(error) { self.error = error }
            return
        }
        markRead()
        let changedState = next != state
        apply(next)
        if changedState { await changed(next) }
    }

    /// «Сохранить» / «Далее».
    func submit() async -> Outcome {
        guard let state, !saving, isDrawable else { return .stays }
        let fields = self.fields
        let filled = { (f: SetupField) in !(self.values[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        missing = Set(fields.filter { $0.required && !$0.set && !filled($0) }.map(\.key))
        tooLong = Set(fields.filter { $0.type == .sealed && Sealed.sealedBytes(values[$0.key] ?? "") > Sealed.maxSealedBytes }
            .map(\.key))
        guard missing.isEmpty, tooLong.isEmpty else { return .stays }
        guard fields.contains(where: filled) else { return .nothingToSend }
        notice = nil
        // An address typed without a scheme gets `https://` (the field shows what is sent).
        var typed = values
        for f in fields {
            guard let value = typed[f.key] else { continue }
            typed[f.key] = Autocomplete.normalized(value, type: f.type, autocomplete: f.autocomplete)
            if f.type == .text { values[f.key] = typed[f.key] }
        }
        // A sealed value's plaintext leaves the form here, whatever happens next; only its sealed form goes out.
        for f in fields where f.type == .sealed { values[f.key] = nil }
        let payload: [String: String]
        do {
            payload = try Self.payload(fields: fields, values: typed, key: state.key, module: card.id, me: hub.me)
        } catch {
            // No key, or one the app must not encrypt to: nothing is sent. A fresh state may bring a good one.
            notice = .badKey
            await load()
            return .stays
        }
        saving = true
        let next: SetupState
        do {
            next = try await hub.call(stepUp: L.Services.stepUpSetup(name)) {
                try await $0.putSetup(moduleID: card.id, values: payload)
            }
        } catch is CancellationError {
            // The confirmation was cancelled: the form keeps what was typed (sealed values are gone already).
            saving = false
            return .stays
        } catch {
            saving = false
            self.error = error
            return .stays
        }
        markRead()
        // What was sent is forgotten (values are never shown back); anything typed while the module was checking stays.
        func forgetSent() { values = values.filter { key, value in typed[key] != value } }
        if next.configured && next.error == nil {
            // The services follow, then the sheet closes: it stays as it was sent until then.
            await changed(next)
            forgetSent()
            apply(next)
            saving = false
            return .saved
        }
        // The sheet goes on, with another step or a problem: nothing of it waits for the services behind.
        if !isNewStep(next) { forgetSent() }
        apply(next)
        saving = false
        await changed(next)
        if next.error == "key_expired" {
            notice = .keyExpired
            await load()
        }
        return .stays
    }

    // MARK: Clearing

    /// Sends every setup key but the code fields' "" (step-up): the reset, «Выйти» of a personal setup, or «Начать
    /// заново». True when it went through; then a reset or a sign-out closes the sheet with its capsule.
    func clear(_ how: Clearing) async -> Bool {
        guard let state, !clearing else { return false }
        clearing = true
        defer { clearing = false }
        let action: LocalizedStringResource = switch how {
        case .reset: L.Services.stepUpReset(name)
        case .signOut: L.Services.stepUpSignOut(name)
        case .startOver: L.Services.stepUpStartOver(name)
        }
        let values = state.clearValues
        // Nothing to clear (an odd answer with no key to send): a PUT with no values clears nothing.
        guard !values.isEmpty else { return false }
        do {
            let next = try await hub.call(stepUp: action) { try await $0.putSetup(moduleID: card.id, values: values) }
            markRead()
            apply(next)
            await changed(next)
            return true
        } catch is CancellationError {
            return false
        } catch {
            self.error = error
            return false
        }
    }

    /// The capsule after a reset or a sign-out.
    func clearedWords(_ how: Clearing) -> LocalizedStringResource? {
        switch how {
        case .reset: L.Services.resetDone(name)
        case .signOut: L.Services.signOutDone(name)
        case .startOver: nil
        }
    }
}
