import Foundation

/// Everything the app asks a hub, typed. `HubClient` implements it over HTTP; `FakeHub` in memory, for previews and
/// tests. Every method throws `HubError` (or `CancellationError`).
///
/// Sessions: a sign-in or registration finish keeps the session it gets (`SessionStore`), a rotation replaces it,
/// a logout or `no_session` drops it. The token itself never leaves the implementation.
///
/// WebAuthn ceremonies stay opaque here: a begin answers the hub's `options` as raw JSON (`WebAuthnOptions`), and a
/// finish takes the credential as raw JSON, built by the platform passkey API or the app authenticator.
public protocol HubAPI: Sendable {
    // MARK: Discovery and the session

    /// `GET /.well-known/family-hub` of this hub.
    func discovery() async throws -> DiscoveryFetch
    /// The signed-in person and the session, if the implementation holds one.
    func currentSession() async -> StoredSession?
    /// Forgets the session on this device, without asking the hub (the hub's session ends by itself).
    func forgetSession() async

    // MARK: Auth (gatekeeper `auth`)

    /// `POST /api/auth/token`: what a link is.
    func tokenInfo(token: String) async throws -> TokenInfo
    /// `POST /api/auth/app-connect/token` (no session, native headers, no `Origin`): the code from the sheet's callback
    /// and this attempt's PKCE verifier for a device-link token, redeemed as any device link. Every refusal (an
    /// unknown, used or expired code, a wrong verifier) is `HubError` `notFound`; a wrong verifier does not burn the
    /// code. `rateLimited` after too many calls.
    ///
    /// A hub that says `app_attest` in discovery requires `attestation` (APPATTEST.md): without a valid one the
    /// answer is `400 attestation_invalid` (`HubErrorCode.attestationInvalid`), and the code is not burned.
    func exchangeAppConnect(code: String, verifier: String, attestation: AppAttestation?) async throws
        -> AppConnectToken
    /// `POST /api/auth/register/begin`. `name` and `accountName` matter for invites only.
    func registerBegin(token: String, name: String?, accountName: String?) async throws -> WebAuthnOptions
    /// `POST /api/auth/register/finish` with the header transport: signed in, the session kept.
    func registerFinish(credential: Data) async throws -> SignedIn
    /// `POST /api/auth/login/begin`.
    func loginBegin() async throws -> WebAuthnOptions
    /// `POST /api/auth/login/finish` with the header transport: signed in, the session kept.
    func loginFinish(credential: Data) async throws -> SignedIn
    /// `POST /api/auth/stepup/begin`.
    func stepUpBegin() async throws -> WebAuthnOptions
    /// `POST /api/auth/stepup/finish`.
    func stepUpFinish(credential: Data) async throws -> StepUp
    /// `POST /api/auth/logout`. The session on this device is forgotten whatever the hub answers.
    func logout() async throws

    // MARK: Me

    /// `GET /api/me`.
    func me() async throws -> Me
    /// `DELETE /api/me/recovery-notice`.
    func acknowledgeRecoveryNotice() async throws
    /// `GET /api/me/passkeys`.
    func passkeys() async throws -> [Passkey]
    /// `POST /api/me/passkeys/begin` (step-up).
    func passkeyBegin() async throws -> WebAuthnOptions
    /// `POST /api/me/passkeys/finish`: the new passkey.
    func passkeyFinish(credential: Data, name: String?) async throws -> Passkey
    /// `PATCH /api/me/passkeys/{id}`.
    func renamePasskey(id: String, name: String) async throws -> Passkey
    /// `DELETE /api/me/passkeys/{id}` (step-up): every other session ends; this one continues in a new session.
    func deletePasskey(id: String) async throws
    /// `POST /api/me/sessions/revoke` (step-up), "sign out on other devices": this one continues in a new session.
    func revokeOtherSessions() async throws
    /// `GET /api/me/sessions`.
    func sessions() async throws -> [SessionInfo]
    /// `DELETE /api/me/sessions/{id}`: another one needs step-up; the current one signs this device out.
    func deleteSession(id: String) async throws
    /// `GET /api/me/device-links`.
    func deviceLinks() async throws -> [DeviceLink]
    /// `POST /api/me/device-links` (step-up).
    func createDeviceLink() async throws -> CreatedLink
    /// `DELETE /api/me/device-links/{id}`.
    func deleteDeviceLink(id: String) async throws

    // MARK: Account (gatekeeper `people`)

    /// `GET /api/account`, with the hub's modules.
    func account() async throws -> Account
    /// `DELETE /api/account` (owner, step-up): deletes everything; `confirm` is the account's name.
    func deleteAccount(confirm: String) async throws
    /// `DELETE /api/me` (step-up): the person deletes their own account; `confirm` is their own name. The family and its
    /// data stay. `409 last_owner` and `409 superadmin` are the refusals (before any step-up).
    func deleteMe(confirm: String) async throws
    /// `POST /api/account/invites` (owner, step-up).
    func createInvite(_ request: InviteRequest) async throws -> CreatedLink
    /// `DELETE /api/account/invites/{id}` (owner).
    func deleteInvite(id: String) async throws
    /// `DELETE /api/account/members/{id}` (owner, step-up).
    func removeMember(id: String) async throws
    /// `POST /api/account/members/{id}/recovery` (owner, step-up).
    func createMemberRecovery(personID: String) async throws -> CreatedRecoveryLink
    /// `DELETE /api/account/members/{id}/recovery` (owner).
    func deleteMemberRecovery(personID: String) async throws
    /// `GET /api/account/connections`.
    func connections() async throws -> [Connection]
    /// `DELETE /api/account/connections/{id}`.
    func revokeConnection(id: String) async throws
    /// `GET /api/account/audit?before=&limit=`: newest first, pages by the last entry's id.
    func accountAudit(before: String?, limit: Int) async throws -> [AuditEntry]

    // MARK: The family's modules (the hub's `internal/admin`)

    /// `POST /api/account/modules/{id}/enable` or `/disable` (owner, step-up).
    func setModuleEnabled(id: String, enabled: Bool) async throws
    /// `PUT /api/account/modules/{id}/access` (owner, step-up): who of the family may use the module. Answers what the
    /// hub stored (the owner's id dropped, sorted).
    func setModuleAccess(id: String, access: ModuleAccess) async throws -> ModuleAccess
    /// `GET /api/account/modules/{id}/setup`.
    func setup(moduleID: String) async throws -> SetupState
    /// `PUT /api/account/modules/{id}/setup` (step-up): every key "" signs out of a personal setup.
    func putSetup(moduleID: String, values: [String: String]) async throws -> SetupState
    /// `GET /api/account/modules/{id}/status`.
    func moduleStatus(id: String) async throws -> ModuleStatus
    /// `GET /api/account/icons`: module id → the icon's hash, for the modules with an icon whose tiles the viewer
    /// sees.
    func moduleIcons() async throws -> [String: String]
    /// `GET /api/account/icons/{id}?v=<hash>`: the PNG's bytes, unchecked (see `ModuleIcons`).
    func moduleIcon(id: String, hash: String) async throws -> Data

    // MARK: The bundle (hubs that offer «all in one»)

    /// `GET /api/account/bundle`: the person's «all in one» connector and the services on its card. A hub without it
    /// answers 404 (`HubError.code == .notFound`).
    func bundle() async throws -> BundleCard
    /// `PUT /api/account/bundle` with the complete list of ticked ids: answers the card after the save. Adding a
    /// service needs a fresh step-up (`403 step_up_required`); removing one does not. A service that is not on the
    /// card is `400 invalid`.
    func setBundle(modules: [String]) async throws -> BundleCard

    // MARK: Devices and switches (docs/PUSH.md)

    /// `PUT /api/me/devices/{device}` (an app session only): registers a device entry, or replaces the values of one
    /// of the viewer's. A new device (201) comes with its secret, shown this once. `pushOff`, `deviceTaken` and
    /// `tooManyDevices` are 409s.
    func registerDevice(id: String, _ registration: DeviceRegistration) async throws -> DeviceRegistered
    /// `GET /api/me/devices`: the viewer's devices on this hub.
    func devices() async throws -> [PushDevice]
    /// `PATCH /api/me/devices/{device}`: «Звонить на это устройство».
    func setDeviceRing(id: String, ring: Bool) async throws -> PushDevice
    /// `DELETE /api/me/devices/{device}`.
    func deleteDevice(id: String) async throws
    /// `POST /api/me/devices/{device}/test`: the hub sends a test call or alert to that device at once; answers the
    /// notification's id. `rateLimited` after 5 in 10 minutes.
    func testDevice(id: String, kind: NotifyKind) async throws -> String
    /// `GET /api/me/notify`: whether the hub sends pushes, the viewer's switches per module, and devices.
    func notifySettings() async throws -> NotifySettings
    /// `PUT /api/me/notify/{module}`: one switch or several (nil leaves one as it is). A kind the module does not
    /// declare is `invalid`.
    func setNotify(moduleID: String, alert: Bool?, call: Bool?, confirm: Bool?) async throws

    // MARK: Confirmations (docs/PUSH.md, "Confirmations")

    /// `GET /api/me/confirms`: the viewer's open confirmations, newest first (hubs whose discovery says `confirm`).
    func pendingConfirms() async throws -> [PendingConfirm]
    /// `GET /api/me/confirms/{id}?device=`: the confirmation's document, with `cap` when `device` is the viewer's device
    /// it was sent to.
    func confirmDocument(id: String, device: String?) async throws -> ConfirmDocument
    /// `POST /api/me/confirms/{id}` with `{"decision": "denied"}`: any session may deny (`via: session`).
    func denyConfirm(id: String) async throws

    // MARK: Tabs (docs/CONTRACT.md, "Tabs")

    /// `GET /api/me/tabs`: the modules the viewer sees among the family's services that declare a tab, each with
    /// whether it is pinned to their tab bar (a pin never set is off). Hubs whose discovery says `tab_pins`.
    func tabPins() async throws -> [TabPin]
    /// `PUT /api/me/tabs/{module}` with `{"pinned": …}`: pins or unpins a module's tab for the viewer (`204`). A module
    /// the viewer does not see, or without a tab, is `not_found`.
    func setTabPin(moduleID: String, pinned: Bool) async throws

    /// `GET /api/account/modules/{id}/tab?lang=<language>`: the module's tab for the viewer, in `language` (the one the
    /// app shows, e.g. "ru"). A module that is down or broke a rule of the document is `upstream`.
    func tab(moduleID: String, language: String) async throws -> TabDocument
    /// `POST /api/account/modules/{id}/tab/action?lang=<language>`: runs a row's action; the module answers (the new
    /// document, the toast, a refusal) in `language`. A refusal of the module is `actionRefused` (422), with its
    /// sentence for the person in `HubError.refusal`.
    func tabAction(moduleID: String, language: String, _ request: TabActionRequest) async throws -> TabActionResult
    /// `GET /api/account/modules/{id}/tab/page?lang=&section=&row=`: a row's own page (rows with `page`; hubs whose
    /// discovery says `tab_pages`). A row that is gone for the person is 404 (`HubError.isGone`).
    func tabPage(moduleID: String, language: String, section: String, row: String) async throws -> TabPage
    /// The tab with the rev the app holds (`If-None-Match`, hub `tab_etag`): `same` is a 304. A hub without it answers
    /// as `tab(moduleID:language:)`, with no rev.
    func tab(moduleID: String, language: String, rev: String?) async throws -> Revised<TabDocument>
    /// A row's page with the rev the app holds, as `tab(moduleID:language:rev:)`.
    func tabPage(moduleID: String, language: String, section: String, row: String, rev: String?) async throws
        -> Revised<TabPage>
    /// `GET /api/account/modules/{id}/tab/pages?lang=&row=<section>/<row>[/<rev>]…` (hub `tab_pages_batch`): the pages
    /// of 1 to 20 rows in one read, an entry per row in their order. One read of the person's limit.
    func tabPages(moduleID: String, language: String, rows: [PageRequest]) async throws -> [PageEntry]
    /// A row's action; with `page` (hub `tab_action_page`), the answer carries the row's page as it is after it.
    func tabAction(moduleID: String, language: String, _ request: TabActionRequest, page: Bool) async throws
        -> TabActionResult
    /// A form's values; with `page`, as `tabAction(…page:)`.
    func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest, page: Bool)
        async throws -> TabActionResult
    /// `POST /api/account/modules/{id}/tab/export?lang=<language>` without `ids`: the logins an export action may move
    /// (the app's session only: any other is `device_required`). A module's refusal is `actionRefused` (422), as a tab
    /// action's.
    func tabExportList(moduleID: String, language: String, _ request: TabExportRequest) async throws -> TabExportList
    /// The same call with `ids`: their bundles, as the hub checked them (items it dropped are counted, never sent).
    func tabExportBundles(moduleID: String, language: String, _ request: TabExportRequest) async throws
        -> TabExportBundles

    // MARK: Forms (docs/CONTRACT.md, "Forms"; DESIGN.md §8.9)

    /// `GET /api/account/modules/{id}/forms/{form}?lang=&section=&row=&action=`: the form `opener` opens (a row's
    /// action, or a document action with `section` and `row` ""), with the module's key, prefill and notice. A module's
    /// refusal to open it is `formRefused` (422) with its sentence in `HubError.refusal`.
    func form(moduleID: String, formID: String, language: String, opener: TabActionRequest) async throws -> ModuleForm
    /// `POST /api/account/modules/{id}/forms/{form}?lang=`: sends the form's values (sealed ones only sealed); the
    /// module answers like a tab action. A refusal is `formRefused` (422): `HubError.refusal`, `refusalField`,
    /// `refusalCode` (`key_expired`).
    func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest) async throws
        -> TabActionResult

    // MARK: Live sessions (docs/CONTRACT.md, "Live sessions"; hubs whose discovery says `live`)

    /// `GET /api/account/modules/{id}/live/{session}` with a WebSocket upgrade: the viewer of one of the person's live
    /// sessions, open once the upgrade is done. Before it: `noSession` (401), `forbidden` (403), `rateLimited` (429),
    /// `offline` or `unreachable`; after it, a refusal comes as the connection's close code (`LiveClose`).
    func openLive(moduleID: String, session: String) async throws -> any LiveConnection

    // MARK: Superadmin: families (gatekeeper `people`)

    /// `GET /api/admin/accounts`.
    func adminAccounts() async throws -> [AdminAccount]
    /// `POST /api/admin/accounts` (step-up): a new family and its owner's invite.
    func createAdminAccount(name: String, ownerName: String) async throws -> AdminAccountCreated
    /// `DELETE /api/admin/accounts/{id}` (step-up); `confirm` is the account's name.
    func deleteAdminAccount(id: String, confirm: String) async throws
    /// `POST /api/admin/owners/{id}/recovery` (step-up).
    func createOwnerRecovery(personID: String) async throws -> CreatedRecoveryLink
    /// `DELETE /api/admin/owners/{id}/recovery`.
    func deleteOwnerRecovery(personID: String) async throws
    /// `GET /api/admin/audit?before=&limit=`: the system's log.
    func adminAudit(before: String?, limit: Int) async throws -> [AuditEntry]

    // MARK: Superadmin: modules (the hub's `internal/admin`)

    /// `GET /api/admin/modules`.
    func adminModules() async throws -> [AdminModule]
    /// `GET /api/admin/modules/kept`.
    func keptModules() async throws -> [KeptModule]
    /// `GET /api/admin/modules/{id}/release[?refresh=1]`.
    func release(moduleID: String, refresh: Bool) async throws -> ModuleRelease
    /// `POST /api/admin/modules/plan`: may take minutes.
    func plan(_ request: PlanRequest) async throws -> PlanResponse
    /// `POST /api/admin/modules/{id}/deploy` (step-up).
    func deploy(moduleID: String, _ request: DeployRequest) async throws -> Job
    /// `POST /api/admin/modules/{id}/rollback` (step-up).
    func rollback(moduleID: String) async throws -> Job
    /// `POST /api/admin/modules/{id}/start` (step-up).
    func start(moduleID: String) async throws -> Job
    /// `POST /api/admin/modules/{id}/stop` (step-up).
    func stop(moduleID: String) async throws -> Job
    /// `DELETE /api/admin/modules/{id}?data=keep|wipe` (step-up). Wiping the kept data of a module that is not
    /// installed needs `confirm` = its id. Nil when nothing was left to do (`204`).
    func removeModule(id: String, data: ModuleDataChoice, confirm: String?) async throws -> Job?
    /// `PUT /api/admin/modules/{id}/secrets` (step-up).
    func setSecrets(moduleID: String, values: [String: String]) async throws
    /// `PUT /api/admin/modules/{id}/visibility` (step-up).
    func setVisibility(moduleID: String, _ visibility: Visibility) async throws -> AdminModule
    /// `GET /api/admin/jobs/{id}`.
    func job(id: String) async throws -> Job
    /// `GET /api/admin/allowlist`.
    func allowlist() async throws -> Allowlist
    /// `GET /api/admin/alerts?kinds=all`: the module alerts and the resource alerts (`memory`, `disk`).
    func alerts() async throws -> [ModuleAlert]
    /// `GET /api/admin/alerts/telegram`.
    func telegramSettings() async throws -> TelegramSettings
    /// `PUT /api/admin/alerts/telegram` (step-up).
    func updateTelegramSettings(_ update: TelegramUpdate) async throws -> TelegramSettings
    /// `POST /api/admin/alerts/telegram/test`.
    func testTelegram() async throws

    // MARK: Superadmin: a module's workers (the hub's `internal/workers`)

    /// `GET /api/admin/modules/{id}/workers`; 404 for a module that declares none.
    func adminWorkers(moduleID: String) async throws -> AdminWorkers
    /// `PUT /api/admin/modules/{id}/workers` (step-up): how many run at once, 1...max.
    func setWorkerLimit(moduleID: String, limit: Int) async throws -> AdminWorkers
    /// `POST /api/admin/modules/{id}/workers/{wid}/stop` (step-up): the worker stops within the grace (202).
    func stopWorker(moduleID: String, id: String) async throws

    // MARK: Superadmin: «Ресурсы» (DESIGN.md §8.7; a hub without them answers 404)

    /// `GET /api/admin/resources[?history=1]`: the server and the hub's containers now; `503 deployer_unavailable`
    /// while the deployer is down.
    func resources(history: Bool) async throws -> ServerResources
    /// `GET /api/admin/resources/disk`.
    func resourcesDisk() async throws -> DiskUsage
    /// `POST /api/admin/resources/disk/clean` (step-up): the clean job's id, followed with `job(id:)`; `409 busy` while
    /// a clean or a deploy runs.
    func cleanDisk() async throws -> String
    /// `GET /api/admin/modules/{id}/resources`: one module's share; 404 for an unknown module.
    func moduleResources(moduleID: String) async throws -> ModuleResources

    // MARK: Tunnels (DESIGN.md §8.12): the family owner's (`.family`) and the superadmin's hub tunnel (`.hub`)

    /// `GET …/tunnel`.
    func tunnel(_ scope: TunnelScope) async throws -> TunnelState
    /// `PUT …/tunnel/profile` (step-up) with the .conf text (from a file or a QR code); `400 invalid_profile` carries
    /// the problems (`TunnelProblem.of`).
    func uploadTunnelProfile(_ scope: TunnelScope, conf: String) async throws -> TunnelState
    /// `DELETE …/tunnel` (step-up).
    func removeTunnel(_ scope: TunnelScope) async throws
    /// `PUT …/tunnel/settings`: the general kill switch (the only general setting).
    func setTunnelKillSwitch(_ scope: TunnelScope, on: Bool) async throws -> TunnelState
    /// `PUT …/tunnel/modules/{id}`: the row, whole; `403 step_up_required` when it opens the home network.
    func setTunnelModule(_ scope: TunnelScope, moduleID: String, _ update: TunnelModuleUpdate) async throws
        -> TunnelState
    /// `POST …/tunnel/check`: the exit check, kept as the state's `check`.
    func checkTunnel(_ scope: TunnelScope) async throws -> TunnelCheck
    /// `DELETE /api/admin/tunnel/families/{account}` (superadmin, step-up): a family's broken tunnel, unread.
    func removeBrokenTunnel(account: String) async throws
}

extension HubAPI {
    // The calls of pushes and tabs answer `notFound` unless an implementation has them, as a hub without them does.
    // `HubClient` and `FakeHub` implement every one; a wrapper that forwards calls (a test's) should forward these too.

    public func bundle() async throws -> BundleCard { throw HubError.notImplemented("bundle") }
    public func adminWorkers(moduleID: String) async throws -> AdminWorkers {
        throw HubError.notImplemented("adminWorkers")
    }
    public func setWorkerLimit(moduleID: String, limit: Int) async throws -> AdminWorkers {
        throw HubError.notImplemented("setWorkerLimit")
    }
    public func stopWorker(moduleID: String, id: String) async throws { throw HubError.notImplemented("stopWorker") }
    public func resources(history: Bool) async throws -> ServerResources { throw HubError.notImplemented("resources") }
    public func resourcesDisk() async throws -> DiskUsage { throw HubError.notImplemented("resourcesDisk") }
    public func cleanDisk() async throws -> String { throw HubError.notImplemented("cleanDisk") }
    public func moduleResources(moduleID: String) async throws -> ModuleResources {
        throw HubError.notImplemented("moduleResources")
    }
    public func tunnel(_ scope: TunnelScope) async throws -> TunnelState { throw HubError.notImplemented("tunnel") }
    public func uploadTunnelProfile(_ scope: TunnelScope, conf: String) async throws -> TunnelState {
        throw HubError.notImplemented("uploadTunnelProfile")
    }
    public func removeTunnel(_ scope: TunnelScope) async throws { throw HubError.notImplemented("removeTunnel") }
    public func setTunnelKillSwitch(_ scope: TunnelScope, on: Bool) async throws -> TunnelState {
        throw HubError.notImplemented("setTunnelKillSwitch")
    }
    public func setTunnelModule(_ scope: TunnelScope, moduleID: String, _ update: TunnelModuleUpdate) async throws
        -> TunnelState {
        throw HubError.notImplemented("setTunnelModule")
    }
    public func checkTunnel(_ scope: TunnelScope) async throws -> TunnelCheck {
        throw HubError.notImplemented("checkTunnel")
    }
    public func removeBrokenTunnel(account: String) async throws { throw HubError.notImplemented("removeBrokenTunnel") }
    public func setBundle(modules: [String]) async throws -> BundleCard { throw HubError.notImplemented("setBundle") }
    public func registerDevice(id: String, _ registration: DeviceRegistration) async throws -> DeviceRegistered {
        throw HubError.notImplemented("registerDevice")
    }
    public func devices() async throws -> [PushDevice] { throw HubError.notImplemented("devices") }
    public func setDeviceRing(id: String, ring: Bool) async throws -> PushDevice {
        throw HubError.notImplemented("setDeviceRing")
    }
    public func deleteDevice(id: String) async throws { throw HubError.notImplemented("deleteDevice") }
    public func testDevice(id: String, kind: NotifyKind) async throws -> String {
        throw HubError.notImplemented("testDevice")
    }
    public func notifySettings() async throws -> NotifySettings { throw HubError.notImplemented("notifySettings") }
    public func setNotify(moduleID: String, alert: Bool?, call: Bool?, confirm: Bool?) async throws {
        throw HubError.notImplemented("setNotify")
    }
    /// The alert and call switches only.
    public func setNotify(moduleID: String, alert: Bool?, call: Bool?) async throws {
        try await setNotify(moduleID: moduleID, alert: alert, call: call, confirm: nil)
    }
    public func pendingConfirms() async throws -> [PendingConfirm] { throw HubError.notImplemented("pendingConfirms") }
    public func confirmDocument(id: String, device: String?) async throws -> ConfirmDocument {
        throw HubError.notImplemented("confirmDocument")
    }
    public func denyConfirm(id: String) async throws { throw HubError.notImplemented("denyConfirm") }
    public func tabPins() async throws -> [TabPin] { throw HubError.notImplemented("tabPins") }
    public func setTabPin(moduleID: String, pinned: Bool) async throws {
        throw HubError.notImplemented("setTabPin")
    }
    public func tab(moduleID: String, language: String) async throws -> TabDocument {
        throw HubError.notImplemented("tab")
    }
    public func tabAction(moduleID: String, language: String, _ request: TabActionRequest) async throws
        -> TabActionResult {
        throw HubError.notImplemented("tabAction")
    }
    public func tabPage(moduleID: String, language: String, section: String, row: String) async throws -> TabPage {
        throw HubError.notImplemented("tabPage")
    }
    public func tab(moduleID: String, language: String, rev: String?) async throws -> Revised<TabDocument> {
        .fresh(try await tab(moduleID: moduleID, language: language), rev: nil)
    }
    public func tabPage(moduleID: String, language: String, section: String, row: String, rev: String?) async throws
        -> Revised<TabPage> {
        .fresh(try await tabPage(moduleID: moduleID, language: language, section: section, row: row), rev: nil)
    }
    public func tabPages(moduleID: String, language: String, rows: [PageRequest]) async throws -> [PageEntry] {
        throw HubError.notImplemented("tabPages")
    }
    public func tabAction(moduleID: String, language: String, _ request: TabActionRequest, page: Bool) async throws
        -> TabActionResult {
        try await tabAction(moduleID: moduleID, language: language, request)
    }
    public func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest, page: Bool)
        async throws -> TabActionResult {
        try await submitForm(moduleID: moduleID, formID: formID, language: language, request)
    }
    public func tabExportList(moduleID: String, language: String, _ request: TabExportRequest) async throws
        -> TabExportList {
        throw HubError.notImplemented("tabExportList")
    }
    public func tabExportBundles(moduleID: String, language: String, _ request: TabExportRequest) async throws
        -> TabExportBundles {
        throw HubError.notImplemented("tabExportBundles")
    }
    public func form(moduleID: String, formID: String, language: String, opener: TabActionRequest) async throws
        -> ModuleForm {
        throw HubError.notImplemented("form")
    }
    public func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest) async throws
        -> TabActionResult {
        throw HubError.notImplemented("submitForm")
    }
    public func openLive(moduleID: String, session: String) async throws -> any LiveConnection {
        throw HubError.notImplemented("openLive")
    }

    /// The exchange of a hub without App Attest.
    public func exchangeAppConnect(code: String, verifier: String) async throws -> AppConnectToken {
        try await exchangeAppConnect(code: code, verifier: verifier, attestation: nil)
    }
    /// The first page of the account's log (50 entries, as the web reads it).
    public func accountAudit() async throws -> [AuditEntry] { try await accountAudit(before: nil, limit: 50) }
    /// The first page of the system's log.
    public func adminAudit() async throws -> [AuditEntry] { try await adminAudit(before: nil, limit: 50) }
}

extension HubError {
    /// What a `HubAPI` without a call answers: the 404 of a hub without the route.
    static func notImplemented(_ call: String) -> HubError {
        HubError(code: .notFound, status: 404, message: "\(call) is not implemented here")
    }
}
