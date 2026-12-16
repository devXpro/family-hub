import CryptoKit
import Foundation

// FakeHub's module forms and document actions (docs/CONTRACT.md "Forms", DESIGN.md §8.9): the hub's checks of the form
// routes (the form must be declared and opened by an action of the document, keys known, values at most 4 KiB, a
// sealed field only sealed, a date-time that parses, the module on), and a sample module behind them, the school
// diary's: "Add a note" (a text and a date-time, also opened by a note's "Edit" with its prefill) and "Portal login"
// (an address, a login and a sealed password with autofill hints, the AutoFill sample). With `offerSavedLogins`,
// "Save a login" replaces "Portal login": its password is sealed to the person's own iPhone (docs/CONTRACT.md, "Sealed
// to the device"), the hub checks the bundle as FB1's does (no such field in the values, the bundle's form, room for
// the bound text, a key of one of the person's iPhones), and the module keeps the bundle as it came on a row of its
// "Logins" whose "Log in" asks a confirmation that opens it (`askConfirm(savedLogin:)`).
//
// Not real: the module (it never opens a sealed value; a value sealed to a key other than the current one is
// `key_expired`, see `rotateFormKey`), and the browser's 403 `device_required` (the fake has only the app's session).

/// A form the fake hub received: which form, the action that opened it and the values as sent.
public struct FakeFormPost: Sendable, Hashable {
    public let form: String
    public let request: FormRequest
}

extension FakeHub {
    /// A login the fake module saved: the site and the login as sent, the bundle exactly as it came.
    struct MSavedLogin: Sendable {
        var site: String
        var login: String
        var bundle: String
        /// The form whose submission the bundle is (`add`, or `edit` once it was saved again).
        var form = FakeData.deviceForm
        /// The text fields as sent with the bundle: what the edit form prefills (a vault's `Bound`).
        var text: [String: String] = [:]
    }

    /// How the fake module offers a saved login's bundle with its "Edit" form (docs/CONTRACT.md "Sealed prefill").
    public enum PrefillOffer: String, Sendable, Hashable, CaseIterable {
        /// The bundle the phone sealed, with the text it was sealed with: the phone fills the form.
        case real
        /// The alias prefilled differs from the bound one (a rename that kept the old bundle): F-mismatch.
        case mismatch
        /// A bundle another of the person's iPhones sealed: F-other, no Face ID.
        case other
        /// A bundle sealed to a key no device holds now: F-gone, no Face ID.
        case gone
        /// Sealed to this phone's public key but signed by someone else (forged): F-fail, no Face ID.
        case forged
        /// No bundle at all (an older module).
        case none
    }

    /// A login the viewer saved earlier through "Save a login" (its bundle sealed by their iPhone): a row of the
    /// diary's "Logins" with "Log in" and "Edit", as `saveLogin` makes one.
    public func seedSavedLogin(site: String, text: [String: String], bundle: String) {
        guard let v = db.viewer.flatMap({ id in db.people.first { $0.id == id } }) else { return }
        _ = saveLogin(v, "school", site: site, login: "", bundle: bundle, text: text)
    }

    /// A login the viewer saved earlier on this iPhone, kept for row `row` of module `moduleID`'s tab, which already
    /// shows it (the demo's passwords module): its "Edit" form offers the bundle.
    public func keepSavedLogin(moduleID: String, row: String, site: String, text: [String: String], bundle: String) {
        guard let v = db.viewer else { return }
        db.push.logins["\(v) \(row)"] = MSavedLogin(site: site, login: "", bundle: bundle, text: text)
    }

    /// How the "Edit" form of a saved login offers its bundle from now on.
    public func offerPrefill(_ offer: PrefillOffer) {
        db.push.prefillOffer = offer
    }

    // MARK: Switches for tests

    /// The school diary's second document action is "Save a login" (a form whose password is sealed to the device)
    /// instead of "Portal login".
    public func offerSavedLogins() {
        db.push.docActions["school"] = (FakeData.docActions["school"] ?? []).prefix(1) + [FakeData.saveLoginAction]
    }

    /// The school diary's second document action is "Pair a Mac" (a form whose code field has `scan: qr` and `pins:
    /// receiver`) instead of "Portal login". A code of the waiting Mac (`pairingCode`) pairs it: the module asks the
    /// person's iPhone to trust it (`askPairing`).
    public func offerPairing() {
        db.push.docActions["school"] = (FakeData.docActions["school"] ?? []).prefix(1) + [FakeData.pairAction]
    }

    /// A lying hub or module (SR3 H1): from now on "Pair a Mac" takes any code and asks the person's iPhone to pin
    /// `identity` (base64url; by default `strangerIdentity`), not the key whose code was sent. Nil stops it.
    public func pairAnyCode(as identity: String? = FakeHub.strangerIdentityKey) {
        db.push.hostilePairing = identity
    }

    /// The "Pair a Mac" form's code field as a lying hub would serve it: prefilled with `value`, and without
    /// `pins: receiver` when `pins` is false (`scan: qr` stays).
    public func servePairingCode(value: String?, pins: Bool) {
        addFormField(FormField(key: "code", label: LocalizedText(["en": "Code from the Mac"]), type: .text,
                               required: true, value: value, scan: FormFieldScan.qr,
                               pins: pins ? FormFieldPins.receiver : nil),
                     module: "school", form: FakeData.pairForm)
    }

    /// From now on the answers of forms and actions that ask a confirmation leave out its id (`TabActionResult.confirm`),
    /// as a hub or module that predates it does: the app falls back to waiting for the module's next confirmation.
    public func withholdConfirmIDs(_ on: Bool = true) {
        db.push.withholdsConfirm = on
    }

    /// The id an answer names for a confirmation the module just asked for, unless the answers withhold it.
    func confirmID(_ id: String?) -> String? {
        db.push.withholdsConfirm ? nil : id
    }

    /// The bundle of a login the fake module saved (row `row` of its "Logins" for the viewer), as it came.
    public func savedLoginBundle(row: String) -> String? {
        db.viewer.flatMap { db.push.logins["\($0) \(row)"]?.bundle }
    }

    /// Every form that reached the hub so far, oldest first, refused ones too.
    public func receivedForms() -> [FakeFormPost] { db.push.formPosts }

    /// The module's forms publish a new key from now on (the same key material under another kid): a value sealed to
    /// the old one is refused with `key_expired`, as a module that replaced its key refuses it.
    public func rotateFormKey() {
        let n = Int(db.push.formKid.split(separator: "-").last ?? "") ?? 1
        db.push.formKid = "test-only-key-\(n + 1)"
    }

    /// The kid the forms publish now.
    public func formKeyID() -> String { db.push.formKid }

    /// The document's own actions of a module's tab from now on (nil: the sample's).
    public func setDocumentActions(_ actions: [TabAction]?, module: String) {
        db.push.docActions[module] = actions
    }

    /// Adds a field to a form of the manifest, as a newer module would (a type or a `seal` this app may not know), or
    /// replaces the field of its key, as a form that changed would (a password no longer sealed to the device, say).
    public func addFormField(_ field: FormField, module: String, form: String) {
        db.push.extraFormFields["\(module) \(form)", default: []].append(field)
    }

    /// A lying hub (SR2 H-1): from now on the form is served with `field` appended after its own fields, even under a
    /// key one of them already has. The hub's own checks of a submission still look at the manifest's fields.
    public func appendFormField(_ field: FormField, module: String, form: String) {
        db.push.appendedFormFields["\(module) \(form)", default: []].append(field)
    }

    /// Adds a field to the setup of a module's manifest (a long setup form for layout checks).
    public func addSetupField(_ field: ManifestSetupField, module: String) {
        guard let i = db.modules.firstIndex(where: { $0.id == module }) else { return }
        db.modules[i].manifest.setup.append(field)
    }

    // MARK: The routes

    public func form(moduleID: String, formID: String, language: String, opener: TabActionRequest) async throws
        -> ModuleForm {
        try await gate()
        let v = try viewer()
        var form = try declaredForm(v, moduleID, formID, opener: opener)
        if formID == FakeData.taskForm { return try taskForm(form, opener: opener, language: language) }
        // The public demo takes no device keys: a form sealed to the person's iPhone, or one that pairs a computer
        // to it, is not in it.
        if db.scenario.usesDemoData, !conditions.confirm,
           form.sealsToDevice || form.fields.contains(where: { $0.pins != nil }) {
            throw refused(catalog.words.unavailable, code: HubError.demoRefusalCode)
        }
        let sections = tabSections(v, moduleID)
        // The module's state: the key while the form has a field sealed to it, the prefill of the row being edited.
        if form.fields.contains(where: { $0.type == .sealed && !$0.sealsToDevice }) {
            form.key = SealKey(kid: db.push.formKid, alg: FakeData.sealKey.alg, spki: FakeData.sealKey.spki)
        }
        // The hub's: the key ids a bundle may be sealed to (the app's session only, which is all the fake has).
        if form.sealsToDevice {
            form.device = FormDevice(agree: agreeKIDs(of: v.id))
        }
        if formID == FakeData.noteForm, !opener.row.isEmpty {
            guard let row = sections.first(where: { $0.id == opener.section })?.rows.first(where: { $0.id == opener.row })
            else { throw refused(tr("This note is gone.")) }
            form.fields = form.fields.map { f in
                var f = f
                if f.key == "text" { f.value = row.title }
                if f.key == "when" { f.value = row.subtitle }
                return f
            }
        }
        if formID == FakeData.editLoginForm {
            if let saved = db.push.logins["\(v.id) \(opener.row)"] {
                return appendingLyingFields(editLoginForm(form, saved: saved, person: v), moduleID, formID)
            }
            // A demo login this iPhone never saved: its text prefilled, no bundle (the sealed fields stay empty).
            guard db.scenario.usesDemoData, let login = FakeData.demoLogins.first(where: { $0.id == opener.row })
            else { throw refused(tr("This is no longer there: reload the tab.")) }
            form.fields = form.fields.map { f in
                var f = f
                if f.key == "site" { f.value = login.address ?? login.site }
                if f.key == "alias" { f.value = login.site }
                return f
            }
            return appendingLyingFields(form, moduleID, formID)
        }
        if formID == FakeData.loginForm {
            form.notice = tr("Only the diary service can read the password.")
            form.fields = form.fields.map { f in
                var f = f
                if f.key == "site" { f.value = "https://school.example.org" }
                return f
            }
        }
        return appendingLyingFields(form, moduleID, formID)
    }

    /// `form` with the fields a lying hub appends (`appendFormField`).
    private func appendingLyingFields(_ form: ModuleForm, _ moduleID: String, _ formID: String) -> ModuleForm {
        var form = form
        form.fields += db.push.appendedFormFields["\(moduleID) \(formID)"] ?? []
        return form
    }

    public func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest) async throws
        -> TabActionResult {
        try await gate()
        let v = try viewer()
        db.push.formPosts.append(FakeFormPost(form: formID, request: request))
        let form = try declaredForm(v, moduleID, formID, opener: request.opener)
        // The hub's checks, before the module hears of it.
        for (key, value) in request.values {
            guard let field = form.fields.first(where: { $0.key == key }) else {
                throw fail(400, "invalid", "\(key) is not a field of this form")
            }
            guard value.utf8.count <= 4096 else { throw fail(400, "invalid", "\(key) is too long") }
            if field.sealsToDevice {
                throw fail(400, "invalid", "the value of \(key) is sealed to the device: send it in the bundle only")
            }
            if field.type == .sealed && Self.sealedForm(value) == nil {
                throw fail(400, "invalid", "the value of \(key) must be sealed on the device")
            }
            if field.type == .datetime && !value.isEmpty && FormDatetime.parse(value) == nil {
                throw fail(400, "invalid", "\(key) is not a date-time with its offset")
            }
            try checkNewFieldValue(field, value, form: form)
        }
        if let bundle = request.bundle, !bundle.isEmpty, let message = checkBundle(v, form, bundle, request.values) {
            throw fail(400, "invalid", message)
        }
        // The module's own checks and answer.
        let values = request.values
        switch formID {
        case FakeData.deviceForm:
            var site = values["site"] ?? ""
            // The demo's passwords module takes a bare host, as a vault does.
            if db.scenario.usesDemoData, !site.isEmpty, !site.contains("://") { site = "https://" + site }
            guard site.hasPrefix("https://") else { throw refused(tr("That is not a web address."), field: "site") }
            guard let bundle = request.bundle, !bundle.isEmpty else {
                throw refused("Enter the password.", field: "password")
            }
            return saveLogin(v, moduleID, site: site, login: values["login"] ?? "", bundle: bundle,
                             text: textValues(form, values))
        case FakeData.editLoginForm:
            // Keep-when-empty: without a bundle the stored one stays; with one, it replaces it whole.
            let key = "\(v.id) \(request.row)"
            guard var saved = db.push.logins[key] else { throw refused(tr("This is no longer there: reload the tab.")) }
            let site = values["site"] ?? ""
            guard site.hasPrefix("https://") || db.scenario.usesDemoData && !site.isEmpty else {
                throw refused(tr("That is not a web address."), field: "site")
            }
            if values["alias"] == "taken" { throw refused("This name is taken.", field: "alias") }
            saved.site = site
            saved.text = textValues(form, values)
            if let bundle = request.bundle, !bundle.isEmpty {
                saved.bundle = bundle
                saved.form = FakeData.editLoginForm
            }
            db.push.logins[key] = saved
            var sections = tabSections(v, moduleID)
            if let si = sections.firstIndex(where: { $0.id == "logins" }),
               let ri = sections[si].rows.firstIndex(where: { $0.id == request.row }) {
                let alias = values["alias"] ?? ""
                sections[si].rows[ri].title = db.scenario.usesDemoData && !alias.isEmpty ? alias
                    : URL(string: site)?.host() ?? site
                db.push.tabs["\(v.id) \(moduleID)"] = sections
            }
            return TabActionResult(document: tabDocument(v, moduleID), toast: tr("Login saved"))
        case FakeData.taskForm:
            return try saveTask(v, moduleID, values, opener: request.opener)
        case FakeData.noteForm:
            return try saveNote(v, moduleID, values, opener: request.opener)
        case FakeData.pairForm:
            // The vault module's pairing: the code is the waiting Mac's fingerprint, typed or scanned. A lying one
            // pairs a key of its own whatever was sent.
            // The answer names the confirmation it asked for (`confirm`), so the app opens it in the form's sheet;
            // the toast stays for apps that predate it.
            if let hostile = db.push.hostilePairing {
                let id = askPairing(identity: hostile, moduleID: moduleID, person: v.id)
                return TabActionResult(document: tabDocument(v, moduleID), toast: "Confirm on your iPhone.",
                                       confirm: confirmID(id))
            }
            guard ReceiverCode.normalized(values["code"] ?? "") == Self.pairingCode else {
                throw refused("No Mac is waiting with this code. Press Connect on the Mac again and scan the new code.",
                              field: "code", code: "not_found")
            }
            let id = askPairing(moduleID: moduleID, person: v.id)
            return TabActionResult(document: tabDocument(v, moduleID), toast: "Confirm on your iPhone.",
                                   confirm: confirmID(id))
        case FakeData.loginForm:
            guard (values["site"] ?? "").hasPrefix("https://") else {
                throw refused(tr("That is not a web address."), field: "site")
            }
            guard !(values["login"] ?? "").isEmpty else { throw refused(tr("Enter the login."), field: "login") }
            guard let password = values["password"], !password.isEmpty, let sealed = Self.sealedForm(password) else {
                throw refused(tr("Enter the password."), field: "password")
            }
            guard sealed.kid == db.push.formKid else {
                throw refused(tr("The form expired. Send it again."), field: "password", code: "key_expired")
            }
            return TabActionResult(document: tabDocument(v, moduleID), toast: tr("Login saved"))
        default:
            throw refused(tr("This form is not in the demo."))
        }
    }

    // MARK: The module

    /// The form as the hub answers it (texts per language, no state yet), when the module declares it, its tab is open
    /// to the viewer, and `opener` is an action of the document the viewer sees that opens this form.
    private func declaredForm(_ v: MPerson, _ moduleID: String, _ formID: String, opener: TabActionRequest) throws
        -> ModuleForm {
        _ = try tabModule(v, moduleID)
        guard var form = catalog.forms[moduleID]?[formID] ?? (formID == FakeData.taskForm && moduleID == db.push.tasksModule
            ? FakeData.taskFormDefinition : nil) else { throw fail(404, "not_found", "no such form") }
        for extra in db.push.extraFormFields["\(moduleID) \(formID)"] ?? [] {
            if let i = form.fields.firstIndex(where: { $0.key == extra.key }) {
                form.fields[i] = extra
            } else {
                form.fields.append(extra)
            }
        }
        guard Self.validIDs(opener) else { throw fail(400, "invalid", "bad ids") }
        let actions: [TabAction]
        if opener.section.isEmpty {
            actions = docActions(moduleID)
        } else if db.push.tasks != nil, moduleID == db.push.tasksModule {
            actions = taskOpenerActions(opener)
        } else {
            actions = tabSections(v, moduleID).first { $0.id == opener.section }?.rows
                .first { $0.id == opener.row }?.actions ?? []
        }
        guard actions.contains(where: { $0.id == opener.action && $0.form == formID }) else {
            throw refused(tr("This is no longer there: reload the tab."))
        }
        return form
    }

    /// The key ids of the key agreement keys of the person's iPhones (the hub's `AgreeKIDs`), sorted.
    private func agreeKIDs(of person: String) -> [String] {
        db.push.devices.filter { $0.person == person && $0.platform == .ios }
            .compactMap { $0.keys.map { ConfirmFormat.kid($0.agree) } }.sorted()
    }

    /// The hub's `checkBundle`: what is wrong with a submission's bundle, or nil. The form has a field sealed to the
    /// device; the bundle has the form and size of one, a 64-byte signature included (only the phone can verify it);
    /// its plaintext has room for the text fields it binds (the hub cannot open it: the phone compares them, with
    /// `expect`); its key is one of the person's iPhones'.
    private func checkBundle(_ v: MPerson, _ form: ModuleForm, _ bundle: String, _ values: [String: String])
        -> String? {
        guard form.sealsToDevice else { return "this form has no field sealed to the device: send no bundle" }
        guard let (kid, ct, _) = try? DeviceBundle.parse(bundle) else {
            return "the bundle must be \(DeviceBundle.prefix)<kid>.<ciphertext>.<signature>, at most "
                + "\(DeviceBundle.maxLength) characters"
        }
        let bound = form.bundleParts(values).bound
        let least = (try? DeviceBundle.json(DeviceBundle(values: ["a": ""], bound: bound)).count) ?? Int.max
        guard ct.count - ConfirmFormat.encLength - ConfirmFormat.tagLength >= least else {
            return "the bundle has no room for the text fields it must bind"
        }
        guard agreeKIDs(of: v.id).contains(kid) else {
            return "the bundle must be sealed to the key of one of your iPhones"
        }
        return nil
    }

    /// "Save a login": the module keeps the bundle as it came (it cannot open it) on a new row of its "Logins", whose
    /// "Log in" asks the person's iPhone to approve.
    private func saveLogin(_ v: MPerson, _ moduleID: String, site: String, login: String, bundle: String,
                           text: [String: String]) -> TabActionResult {
        var sections = tabSections(v, moduleID)
        if !sections.contains(where: { $0.id == "logins" }) {
            sections.append(TabSection(id: "logins", title: "Logins", rows: []))
        }
        let si = sections.firstIndex { $0.id == "logins" } ?? sections.count - 1
        let row = "k\(sections[si].rows.count + 1)"
        let host = URL(string: site)?.host() ?? site
        if db.scenario.usesDemoData {
            // The demo's passwords module: a vault's row, its monogram from the short name (else the host).
            let title = text["alias"] ?? host
            sections[si].rows.insert(TabRow(id: row, title: title, subtitle: host,
                                            actions: FakeData.demoPasswordActions(login: true, withEdit: true),
                                            lead: .monogram(String(title.prefix(1)), key: host)), at: 0)
        } else {
            sections[si].rows.append(TabRow(id: row, title: host, subtitle: login.isEmpty ? nil : login, emoji: "🔑",
                                            actions: [TabAction(id: "log_in", title: "Log in"),
                                                      TabAction(id: "edit", title: "Edit", form: FakeData.editLoginForm)]))
        }
        db.push.tabs["\(v.id) \(moduleID)"] = sections
        db.push.logins["\(v.id) \(row)"] = MSavedLogin(site: site, login: login, bundle: bundle, text: text)
        return TabActionResult(document: tabDocument(v, moduleID), toast: tr("Login saved"))
    }

    /// The non-empty values of `form`'s text fields: what a bundle binds and the module keeps as sent.
    private func textValues(_ form: ModuleForm, _ values: [String: String]) -> [String: String] {
        var out: [String: String] = [:]
        for f in form.fields where f.type == .text {
            if let value = values[f.key], !value.isEmpty { out[f.key] = value }
        }
        return out
    }

    /// A saved login's "Edit" form: the add form's fields, the text prefilled exactly as it was sent, and the bundle
    /// offered as `db.push.prefillOffer` says.
    private func editLoginForm(_ base: ModuleForm, saved: MSavedLogin, person v: MPerson) -> ModuleForm {
        var form = base
        form.device = FormDevice(agree: agreeKIDs(of: v.id))
        form.fields = form.fields.map { f in
            var f = f
            if f.type == .text { f.value = saved.text[f.key] }
            return f
        }
        let offer = db.push.prefillOffer
        switch offer {
        case .none:
            return form
        case .real:
            form.bundle = FormBundle(form: saved.form, value: saved.bundle)
        case .mismatch:
            form.bundle = FormBundle(form: saved.form, value: saved.bundle)
            form.fields = form.fields.map { f in
                var f = f
                if f.key == "alias" { f.value = (saved.text["alias"] ?? "") + " (renamed)" }
                return f
            }
        case .other, .gone, .forged:
            // Another iPhone's keys (made here), or the phone's own public key with a stranger's signature.
            let agree = P256.KeyAgreement.PrivateKey()
            let signer = P256.Signing.PrivateKey()
            let phoneAgree = db.push.devices.first { $0.person == v.id && $0.platform == .ios && $0.keys != nil }?.keys?.agree
            let to = offer == .forged ? (phoneAgree ?? agree.publicKey.x963Representation)
                : agree.publicKey.x963Representation
            let made = DeviceBundle(values: ["password": "another phone's password"], bound: saved.text)
            if let value = try? made.seal(to: to, hub: origin.string, module: "school", account: v.account,
                                                  person: v.id, form: saved.form,
                                                  sign: { try signer.signature(for: $0).rawRepresentation }) {
                form.bundle = FormBundle(form: saved.form, value: value)
                if offer == .other { form.device?.agree.append(ConfirmFormat.kid(agree.publicKey.x963Representation)) }
            }
        }
        return form
    }

    /// `contract.ValidTabActionRequest`: an action id, and a section and a row both given or both "".
    static func validIDs(_ r: TabActionRequest) -> Bool {
        !r.action.isEmpty && r.section.isEmpty == r.row.isEmpty
    }

    private func refused(_ message: String, field: String? = nil, code: String? = nil) -> HubError {
        var details: [String: JSONValue] = [:]
        if let field { details["field"] = .string(field) }
        if let code { details["code"] = .string(code) }
        return HubError(code: .formRefused, status: 422, message: message, details: details)
    }

    /// "Add a note" and a note's "Edit": a note needs words, and a reminder time in the future when it has one.
    private func saveNote(_ v: MPerson, _ moduleID: String, _ values: [String: String], opener: TabActionRequest)
        throws -> TabActionResult {
        let text = (values["text"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { throw refused(tr("Write the note."), field: "text") }
        let when = values["when"] ?? ""
        if let date = FormDatetime.parse(when), date < now() {
            throw refused(tr("Pick a time in the future."), field: "when")
        }
        var sections = tabSections(v, moduleID)
        let actions = [TabAction(id: "edit", title: tr("Edit"), form: FakeData.noteForm),
                       TabAction(id: "delete", title: tr("Delete"), style: .destructive, confirm: tr("Delete the note?"))]
        let toast: String
        if opener.row.isEmpty {
            if !sections.contains(where: { $0.id == "notes" }) {
                sections.append(TabSection(id: "notes", title: tr("Notes"), rows: []))
            }
            let si = sections.firstIndex { $0.id == "notes" } ?? sections.count - 1
            let n = sections[si].rows.count + 1
            sections[si].rows.append(TabRow(id: "n\(n)", title: text, subtitle: when.isEmpty ? nil : when,
                                            emoji: "📝", actions: actions))
            toast = tr("Note added")
        } else {
            guard let si = sections.firstIndex(where: { $0.id == opener.section }),
                  let ri = sections[si].rows.firstIndex(where: { $0.id == opener.row })
            else { throw refused(tr("This note is gone.")) }
            sections[si].rows[ri].title = text
            sections[si].rows[ri].subtitle = when.isEmpty ? nil : when
            toast = tr("Note saved")
        }
        db.push.tabs["\(v.id) \(moduleID)"] = sections
        return TabActionResult(document: tabDocument(v, moduleID), toast: toast)
    }

    /// A document action that is posted (one with a form is opened, never posted: an old app's post is refused).
    func documentAction(_ v: MPerson, _ moduleID: String, _ action: String) throws -> TabActionResult {
        func refuse(_ message: String) -> HubError { HubError(code: .actionRefused, status: 422, message: message) }
        guard let found = docActions(moduleID).first(where: { $0.id == action }) else {
            throw refuse("This is no longer there: reload the tab.")
        }
        guard found.form == nil else { throw refuse("This opens a form: update the app.") }
        var sections = tabSections(v, moduleID)
        switch action {
        case "read_all":
            for si in sections.indices {
                for ri in sections[si].rows.indices where sections[si].rows[ri].actions.contains(where: { $0.id == "read" }) {
                    sections[si].rows[ri].badge = nil
                    sections[si].rows[ri].actions.removeAll { $0.id == "read" }
                }
            }
            db.push.tabs["\(v.id) \(moduleID)"] = sections
            return TabActionResult(document: tabDocument(v, moduleID), toast: "All read")
        default:
            throw refuse("This action is not in the demo.")
        }
    }
}

extension FakeData {
    static let noteForm = "note"
    static let loginForm = "portal_login"
    /// "Save a login": its password is sealed to the person's own iPhone (the form a vault module would have).
    static let deviceForm = "add"
    static let saveLoginAction = TabAction(id: "save_login", title: "Save a login", form: deviceForm)
    /// "Edit" of a saved login: the add form's fields, offered with the stored bundle (the sealed prefill).
    static let editLoginForm = "edit"
    /// "Pair a Mac": a code field the camera may fill, whose value pins the receiver being paired.
    static let pairForm = "pair"
    static let pairAction = TabAction(id: "pair", title: "Pair a Mac", form: pairForm)

    /// The mock modules' own document actions (at most 2). The demo's diary has them too, so their words and their
    /// forms' go through `tr`.
    static let docActions: [String: [TabAction]] = [
        "school": [TabAction(id: "add_note", title: tr("Add a note"), form: noteForm),
                   TabAction(id: "portal_login", title: tr("Portal login"), form: loginForm)],
    ]

    /// The mock modules' forms, as the hub answers them before the module's state.
    static let forms: [String: [String: ModuleForm]] = [
        "school": [
            noteForm: ModuleForm(
                id: noteForm, title: LocalizedText(["en": tr("New note")]),
                description: LocalizedText(["en": tr("A note for the family, with a reminder if you like.")]),
                submit: LocalizedText(["en": tr("Add")]),
                fields: [
                    FormField(key: "text", label: LocalizedText(["en": tr("Note")]), type: .text, required: true),
                    FormField(key: "when", label: LocalizedText(["en": tr("Remind at")]), type: .datetime,
                              help: LocalizedText(["en": tr("Leave it empty for a note without a reminder.")])),
                ]),
            loginForm: ModuleForm(
                id: loginForm, title: LocalizedText(["en": tr("Portal login")]),
                description: LocalizedText(["en": tr("The diary signs in to the school portal with it.")]),
                fields: [
                    FormField(key: "site", label: LocalizedText(["en": tr("Portal address")]), type: .text,
                              required: true, autocomplete: "url",
                              help: LocalizedText(["en": tr("The page where you sign in to the portal.")])),
                    FormField(key: "login", label: LocalizedText(["en": tr("Login")]), type: .text, required: true,
                              autocomplete: "username"),
                    FormField(key: "password", label: LocalizedText(["en": tr("Password")]), type: .sealed,
                              required: true, autocomplete: "current-password"),
                ]),
            pairForm: ModuleForm(
                id: pairForm, title: LocalizedText(["en": "Pair a Mac"]),
                description: LocalizedText(["en": "On the Mac, open the diary and press Connect: a QR code appears."]),
                submit: LocalizedText(["en": "Pair"]),
                fields: [
                    FormField(key: "code", label: LocalizedText(["en": "Code from the Mac"]), type: .text,
                              required: true, scan: FormFieldScan.qr, pins: FormFieldPins.receiver),
                ]),
            deviceForm: ModuleForm(
                id: deviceForm, title: LocalizedText(["en": "Save a login"]),
                fields: [
                    FormField(key: "site", label: LocalizedText(["en": "Site"]), type: .text, required: true,
                              autocomplete: "url"),
                    FormField(key: "login", label: LocalizedText(["en": "Login"]), type: .text,
                              autocomplete: "username"),
                    FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .sealed,
                              required: true, autocomplete: "current-password", seal: FieldRule.deviceSeal),
                    FormField(key: "alias", label: LocalizedText(["en": "Short name"]), type: .text,
                              help: LocalizedText(["en": "What assistants call this login. Empty: the site's name."])),
                ]),
            // "Edit" of a saved login: the same fields; the sealed ones may stay empty (the module keeps them).
            editLoginForm: ModuleForm(
                id: editLoginForm, title: LocalizedText(["en": "Edit login"]),
                fields: [
                    FormField(key: "site", label: LocalizedText(["en": "Site"]), type: .text, required: true,
                              autocomplete: "url"),
                    FormField(key: "login", label: LocalizedText(["en": "Login"]), type: .text,
                              autocomplete: "username"),
                    FormField(key: "password", label: LocalizedText(["en": "Password"]), type: .sealed,
                              autocomplete: "current-password", seal: FieldRule.deviceSeal),
                    FormField(key: "alias", label: LocalizedText(["en": "Short name"]), type: .text,
                              help: LocalizedText(["en": "What assistants call this login. Empty: the site's name."])),
                ]),
        ],
    ]
}
