import Foundation
import HubKit
@testable import FamilyHub

/// A FakeHub with scripted failures: every call goes to `base`, unless `failures` holds an error for that method's
/// name, which is thrown once (first in, first out). Records the calls made.
actor ScriptedHub: HubAPI {
    let base: FakeHub
    private var failures: [String: [HubError]] = [:]
    private(set) var calls: [String] = []
    /// The attestation of every `exchangeAppConnect` call, in order (nil for a call without one).
    private(set) var attestations: [AppAttestation?] = []

    /// The line `openLive` answers with; nil: the fake hub's.
    private(set) var liveLine: (any LiveConnection)?
    func answerLive(with line: any LiveConnection) { liveLine = line }

    init(_ base: FakeHub) {
        self.base = base
    }

    /// The next `count` calls of `method` throw `error`.
    func fail(_ method: String, with error: HubError, times count: Int = 1) {
        failures[method, default: []] += Array(repeating: error, count: count)
    }

    // MARK: Gates

    private var held: Set<String> = []
    private var waiting: [String: [CheckedContinuation<Void, Never>]] = [:]

    /// The calls of `method` wait at the gate until `release`: a request already at the hub, which is applied whatever
    /// the client does meanwhile (cancelling it included).
    func hold(_ method: String) {
        held.insert(method)
    }

    /// Lets every call of `method` waiting at the gate go on, and the later ones through.
    func release(_ method: String) {
        held.remove(method)
        waiting.removeValue(forKey: method)?.forEach { $0.resume() }
    }

    /// How many calls of `method` wait at the gate.
    func waitingAtGate(_ method: String) -> Int { waiting[method]?.count ?? 0 }

    func gate(_ method: String) async {
        guard held.contains(method) else { return }
        await withCheckedContinuation { waiting[method, default: []].append($0) }
    }

    /// Counts from here on: what the launch read by itself is forgotten.
    func forgetCalls() {
        calls = []
        tabLanguages = []
        formLanguages = []
    }

    func count(_ method: String) -> Int { calls.filter { $0 == method }.count }

    func intercept(_ method: String) {
        calls.append(method)
    }

    func check(_ method: String) throws {
        guard var queue = failures[method], !queue.isEmpty else { return }
        let error = queue.removeFirst()
        failures[method] = queue
        throw error
    }

    func discovery() async throws -> DiscoveryFetch {
        intercept("discovery")
        try check("discovery")
        return try await base.discovery()
    }

    func currentSession() async -> StoredSession? {
        intercept("currentSession")
        return await base.currentSession()
    }

    func forgetSession() async {
        intercept("forgetSession")
        return await base.forgetSession()
    }

    func tokenInfo(token: String) async throws -> TokenInfo {
        intercept("tokenInfo")
        try check("tokenInfo")
        return try await base.tokenInfo(token: token)
    }

    func registerBegin(token: String, name: String?, accountName: String?) async throws -> WebAuthnOptions {
        intercept("registerBegin")
        try check("registerBegin")
        return try await base.registerBegin(token: token, name: name, accountName: accountName)
    }

    func registerFinish(credential: Data) async throws -> SignedIn {
        intercept("registerFinish")
        try check("registerFinish")
        return try await base.registerFinish(credential: credential)
    }

    func exchangeAppConnect(code: String, verifier: String, attestation: AppAttestation?) async throws
        -> AppConnectToken {
        intercept("exchangeAppConnect")
        attestations.append(attestation)
        try check("exchangeAppConnect")
        return try await base.exchangeAppConnect(code: code, verifier: verifier, attestation: attestation)
    }

    func loginBegin() async throws -> WebAuthnOptions {
        intercept("loginBegin")
        try check("loginBegin")
        return try await base.loginBegin()
    }

    func loginFinish(credential: Data) async throws -> SignedIn {
        intercept("loginFinish")
        try check("loginFinish")
        return try await base.loginFinish(credential: credential)
    }

    func stepUpBegin() async throws -> WebAuthnOptions {
        intercept("stepUpBegin")
        try check("stepUpBegin")
        return try await base.stepUpBegin()
    }

    func stepUpFinish(credential: Data) async throws -> StepUp {
        intercept("stepUpFinish")
        try check("stepUpFinish")
        return try await base.stepUpFinish(credential: credential)
    }

    func logout() async throws {
        intercept("logout")
        try check("logout")
        return try await base.logout()
    }

    func me() async throws -> Me {
        intercept("me")
        try check("me")
        return try await base.me()
    }

    func acknowledgeRecoveryNotice() async throws {
        intercept("acknowledgeRecoveryNotice")
        try check("acknowledgeRecoveryNotice")
        return try await base.acknowledgeRecoveryNotice()
    }

    func passkeys() async throws -> [Passkey] {
        intercept("passkeys")
        try check("passkeys")
        return try await base.passkeys()
    }

    func passkeyBegin() async throws -> WebAuthnOptions {
        intercept("passkeyBegin")
        try check("passkeyBegin")
        return try await base.passkeyBegin()
    }

    func passkeyFinish(credential: Data, name: String?) async throws -> Passkey {
        intercept("passkeyFinish")
        try check("passkeyFinish")
        return try await base.passkeyFinish(credential: credential, name: name)
    }

    func renamePasskey(id: String, name: String) async throws -> Passkey {
        intercept("renamePasskey")
        try check("renamePasskey")
        return try await base.renamePasskey(id: id, name: name)
    }

    func deletePasskey(id: String) async throws {
        intercept("deletePasskey")
        try check("deletePasskey")
        return try await base.deletePasskey(id: id)
    }

    func revokeOtherSessions() async throws {
        intercept("revokeOtherSessions")
        try check("revokeOtherSessions")
        return try await base.revokeOtherSessions()
    }

    func sessions() async throws -> [SessionInfo] {
        intercept("sessions")
        try check("sessions")
        return try await base.sessions()
    }

    func deleteSession(id: String) async throws {
        intercept("deleteSession")
        try check("deleteSession")
        return try await base.deleteSession(id: id)
    }

    func deviceLinks() async throws -> [DeviceLink] {
        intercept("deviceLinks")
        try check("deviceLinks")
        return try await base.deviceLinks()
    }

    func createDeviceLink() async throws -> CreatedLink {
        intercept("createDeviceLink")
        try check("createDeviceLink")
        return try await base.createDeviceLink()
    }

    func deleteDeviceLink(id: String) async throws {
        intercept("deleteDeviceLink")
        try check("deleteDeviceLink")
        return try await base.deleteDeviceLink(id: id)
    }

    func account() async throws -> Account {
        intercept("account")
        await gate("account")
        try check("account")
        return try await base.account()
    }

    /// The language of every `tab` and `tabAction` call, in order.
    private(set) var tabLanguages: [String] = []

    func tab(moduleID: String, language: String) async throws -> TabDocument {
        intercept("tab")
        tabLanguages.append(language)
        await gate("tab")
        try check("tab")
        return try await base.tab(moduleID: moduleID, language: language)
    }

    func tabAction(moduleID: String, language: String, _ request: TabActionRequest) async throws -> TabActionResult {
        intercept("tabAction")
        tabLanguages.append(language)
        try check("tabAction")
        let result = try await base.tabAction(moduleID: moduleID, language: language, request)
        return answersWithoutDocument ? TabActionResult(document: nil, toast: result.toast) : result
    }

    private var answersWithoutDocument = false

    /// Every later tab action is answered without the new document (the app reads the tab again).
    func replyWithoutDocument() { answersWithoutDocument = true }

    /// The language of every `form` and `submitForm` call, in order.
    private(set) var formLanguages: [String] = []

    func form(moduleID: String, formID: String, language: String, opener: TabActionRequest) async throws
        -> ModuleForm {
        intercept("form")
        formLanguages.append(language)
        await gate("form")
        try check("form")
        return try await base.form(moduleID: moduleID, formID: formID, language: language, opener: opener)
    }

    func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest) async throws
        -> TabActionResult {
        intercept("submitForm")
        formLanguages.append(language)
        try check("submitForm")
        return try await base.submitForm(moduleID: moduleID, formID: formID, language: language, request)
    }

    func deleteAccount(confirm: String) async throws {
        intercept("deleteAccount")
        try check("deleteAccount")
        return try await base.deleteAccount(confirm: confirm)
    }

    func deleteMe(confirm: String) async throws {
        intercept("deleteMe")
        try check("deleteMe")
        return try await base.deleteMe(confirm: confirm)
    }

    func createInvite(_ request: InviteRequest) async throws -> CreatedLink {
        intercept("createInvite")
        try check("createInvite")
        return try await base.createInvite(request)
    }

    func deleteInvite(id: String) async throws {
        intercept("deleteInvite")
        try check("deleteInvite")
        return try await base.deleteInvite(id: id)
    }

    func removeMember(id: String) async throws {
        intercept("removeMember")
        try check("removeMember")
        return try await base.removeMember(id: id)
    }

    func createMemberRecovery(personID: String) async throws -> CreatedRecoveryLink {
        intercept("createMemberRecovery")
        try check("createMemberRecovery")
        return try await base.createMemberRecovery(personID: personID)
    }

    func deleteMemberRecovery(personID: String) async throws {
        intercept("deleteMemberRecovery")
        try check("deleteMemberRecovery")
        return try await base.deleteMemberRecovery(personID: personID)
    }

    func connections() async throws -> [Connection] {
        intercept("connections")
        try check("connections")
        return try await base.connections()
    }

    func revokeConnection(id: String) async throws {
        intercept("revokeConnection")
        try check("revokeConnection")
        return try await base.revokeConnection(id: id)
    }

    func accountAudit(before: String?, limit: Int) async throws -> [AuditEntry] {
        intercept("accountAudit")
        try check("accountAudit")
        return try await base.accountAudit(before: before, limit: limit)
    }

    func setModuleEnabled(id: String, enabled: Bool) async throws {
        intercept("setModuleEnabled")
        try check("setModuleEnabled")
        return try await base.setModuleEnabled(id: id, enabled: enabled)
    }

    func setModuleAccess(id: String, access: ModuleAccess) async throws -> ModuleAccess {
        intercept("setModuleAccess")
        try check("setModuleAccess")
        return try await base.setModuleAccess(id: id, access: access)
    }

    func bundle() async throws -> BundleCard {
        intercept("bundle")
        try check("bundle")
        return try await base.bundle()
    }

    func setBundle(modules: [String]) async throws -> BundleCard {
        intercept("setBundle")
        try check("setBundle")
        await gate("setBundle")
        return try await base.setBundle(modules: modules)
    }

    func setup(moduleID: String) async throws -> SetupState {
        intercept("setup")
        try check("setup")
        return try await base.setup(moduleID: moduleID)
    }

    func putSetup(moduleID: String, values: [String: String]) async throws -> SetupState {
        intercept("putSetup")
        try check("putSetup")
        return try await base.putSetup(moduleID: moduleID, values: values)
    }

    func moduleStatus(id: String) async throws -> ModuleStatus {
        intercept("moduleStatus")
        await gate("moduleStatus")
        try check("moduleStatus")
        return try await base.moduleStatus(id: id)
    }

    func moduleIcons() async throws -> [String: String] {
        intercept("moduleIcons")
        try check("moduleIcons")
        return try await base.moduleIcons()
    }

    func moduleIcon(id: String, hash: String) async throws -> Data {
        intercept("moduleIcon")
        try check("moduleIcon")
        return try await base.moduleIcon(id: id, hash: hash)
    }

    func adminAccounts() async throws -> [AdminAccount] {
        intercept("adminAccounts")
        await gate("adminAccounts")
        try check("adminAccounts")
        return try await base.adminAccounts()
    }

    func createAdminAccount(name: String, ownerName: String) async throws -> AdminAccountCreated {
        intercept("createAdminAccount")
        try check("createAdminAccount")
        return try await base.createAdminAccount(name: name, ownerName: ownerName)
    }

    func deleteAdminAccount(id: String, confirm: String) async throws {
        intercept("deleteAdminAccount")
        try check("deleteAdminAccount")
        return try await base.deleteAdminAccount(id: id, confirm: confirm)
    }

    func createOwnerRecovery(personID: String) async throws -> CreatedRecoveryLink {
        intercept("createOwnerRecovery")
        try check("createOwnerRecovery")
        return try await base.createOwnerRecovery(personID: personID)
    }

    func deleteOwnerRecovery(personID: String) async throws {
        intercept("deleteOwnerRecovery")
        try check("deleteOwnerRecovery")
        return try await base.deleteOwnerRecovery(personID: personID)
    }

    func adminAudit(before: String?, limit: Int) async throws -> [AuditEntry] {
        intercept("adminAudit")
        try check("adminAudit")
        return try await base.adminAudit(before: before, limit: limit)
    }

    func adminModules() async throws -> [AdminModule] {
        intercept("adminModules")
        await gate("adminModules")
        try check("adminModules")
        return try await base.adminModules()
    }

    func keptModules() async throws -> [KeptModule] {
        intercept("keptModules")
        try check("keptModules")
        return try await base.keptModules()
    }

    func release(moduleID: String, refresh: Bool) async throws -> ModuleRelease {
        intercept("release")
        try check("release")
        return try await base.release(moduleID: moduleID, refresh: refresh)
    }

    func plan(_ request: PlanRequest) async throws -> PlanResponse {
        intercept("plan")
        try check("plan")
        return try await base.plan(request)
    }

    func deploy(moduleID: String, _ request: DeployRequest) async throws -> Job {
        intercept("deploy")
        try check("deploy")
        return try await base.deploy(moduleID: moduleID, request)
    }

    func rollback(moduleID: String) async throws -> Job {
        intercept("rollback")
        try check("rollback")
        return try await base.rollback(moduleID: moduleID)
    }

    func start(moduleID: String) async throws -> Job {
        intercept("start")
        try check("start")
        return try await base.start(moduleID: moduleID)
    }

    func stop(moduleID: String) async throws -> Job {
        intercept("stop")
        await gate("stop")
        try check("stop")
        return try await base.stop(moduleID: moduleID)
    }

    func removeModule(id: String, data: ModuleDataChoice, confirm: String?) async throws -> Job? {
        intercept("removeModule")
        try check("removeModule")
        return try await base.removeModule(id: id, data: data, confirm: confirm)
    }

    func setSecrets(moduleID: String, values: [String: String]) async throws {
        intercept("setSecrets")
        try check("setSecrets")
        return try await base.setSecrets(moduleID: moduleID, values: values)
    }

    func setVisibility(moduleID: String, _ visibility: Visibility) async throws -> AdminModule {
        intercept("setVisibility")
        try check("setVisibility")
        return try await base.setVisibility(moduleID: moduleID, visibility)
    }

    func job(id: String) async throws -> Job {
        intercept("job")
        try check("job")
        return try await base.job(id: id)
    }

    func allowlist() async throws -> Allowlist {
        intercept("allowlist")
        try check("allowlist")
        return try await base.allowlist()
    }

    func alerts() async throws -> [ModuleAlert] {
        intercept("alerts")
        try check("alerts")
        return try await base.alerts()
    }

    func telegramSettings() async throws -> TelegramSettings {
        intercept("telegramSettings")
        try check("telegramSettings")
        return try await base.telegramSettings()
    }

    func updateTelegramSettings(_ update: TelegramUpdate) async throws -> TelegramSettings {
        intercept("updateTelegramSettings")
        try check("updateTelegramSettings")
        return try await base.updateTelegramSettings(update)
    }

    func testTelegram() async throws {
        intercept("testTelegram")
        try check("testTelegram")
        return try await base.testTelegram()
    }

    // MARK: «Ресурсы»

    func resources(history: Bool) async throws -> ServerResources {
        intercept("resources")
        try check("resources")
        return try await base.resources(history: history)
    }

    func resourcesDisk() async throws -> DiskUsage {
        intercept("resourcesDisk")
        try check("resourcesDisk")
        return try await base.resourcesDisk()
    }

    func cleanDisk() async throws -> String {
        intercept("cleanDisk")
        await gate("cleanDisk")
        try check("cleanDisk")
        return try await base.cleanDisk()
    }

    func moduleResources(moduleID: String) async throws -> ModuleResources {
        intercept("moduleResources")
        try check("moduleResources")
        return try await base.moduleResources(moduleID: moduleID)
    }
}
