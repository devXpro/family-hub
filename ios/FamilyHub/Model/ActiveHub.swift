import Foundation
import HubKit
import Observation

/// The hub in use: its discovery document, the signed-in person, the client, and **the one helper every screen calls
/// the hub through** (`call`), which steps up and signs in again as IA §1.4 and G5 say.
///
/// Screens read it from the environment (`@Environment(ActiveHub.self)`); it exists while the shell shows.
@Observable
@MainActor
final class ActiveHub: Identifiable {
    /// What the app can do with the hub right now.
    enum State: Equatable {
        /// Discovery and the first read are running.
        case connecting
        /// No network, or the hub does not answer (G2, G3).
        case unreachable(HubError)
        /// Discovery refused the hub (G4, G4b, G4c, not a hub, another origin).
        case blocked(DiscoveryVerdict)
        /// No session: O7 for this hub. `expired` when a session ended and signing in again did not happen.
        case signedOut(expired: Bool)
        /// Another error on the first read.
        case failed(HubError)
        /// Signed in: the tabs.
        case ready
    }

    /// The tab badges (IA §1.2): counts.
    struct Badges: Equatable {
        /// Enabled services that need attention.
        var services = 0
        /// Failed modules plus active alerts (the superadmin only).
        var admin = 0

        /// The web's rule: a personal service marks only when down; another when (for the owner) it is not configured,
        /// or when it is configured and not healthy.
        static func services(_ modules: [AccountModule], owner: Bool) -> Int {
            modules.filter { m in
                m.enabled && (m.setupScope == .person ? !m.healthy : (owner && !m.configured) || (m.configured && !m.healthy))
            }.count
        }

        static func admin(_ modules: [AdminModule], alerts: [ModuleAlert]) -> Int {
            modules.filter { $0.state == .failed }.count + alerts.count
        }
    }

    let origin: HubOrigin
    /// The switcher's record.
    private(set) var saved: SavedHub
    private(set) var state: State = .connecting
    /// The hub's discovery document (name, version, the features it offers).
    private(set) var document: DiscoveryDocument?
    /// The signed-in person.
    private(set) var me: Me?
    private(set) var badges = Badges()
    /// The tabs of the modules that have one, in the account's module order; nil until the account was read.
    private(set) var moduleTabs: [ModuleTabItem]?
    /// Whether the hub can be reached (G2, G3), and the retries when it cannot.
    let connection = HubConnection()
    /// Grows when the screens should read their data again: the app came back to the foreground, or the hub answers
    /// again after a problem. Screens react with `onHubRefresh`.
    private(set) var refreshEpoch = 0

    nonisolated var id: HubOrigin { origin }

    /// The person is the family's owner.
    var isOwner: Bool { me?.person.role == .owner }
    /// The person is the hub's superadmin.
    var isSuperadmin: Bool { me?.person.superadmin == true }

    private(set) var api: (any HubAPI)?
    private weak var model: AppModel?
    private var reauthTask: Task<Bool, Never>?
    private var stepUpTask: Task<Void, any Error>?

    init(saved: SavedHub, model: AppModel, document: DiscoveryDocument? = nil, api: (any HubAPI)? = nil) {
        self.origin = saved.origin
        self.saved = saved
        self.model = model
        self.document = document
        self.api = api
        connection.probe = { [weak self] in await self?.hubAnswers() ?? false }
        connection.onRecovery = { [weak self] in self?.refreshEpoch += 1 }
    }

    // MARK: Calling the hub (for every screen)

    /// Runs `body` against the hub, with the native rules of NATIVE.md "What a native client must handle":
    ///
    /// - `403 step_up_required`: the step-up ceremony (Face ID, with `stepup.text` filled with `action`), then `body`
    ///   once more;
    /// - `401 no_session`: sign in again with one system prompt, then `body` once more; when that is cancelled or
    ///   fails, the hub's sign-in screen (O7) replaces the tabs with the capsule `session.expired`;
    /// - every other `HubError` is thrown to the caller, which shows it (`errorAlert`).
    ///
    /// Throws `CancellationError` when the action was dropped: the person cancelled Face ID, or the step-up failed
    /// and an alert already said so (`stepup.failed`, `ios.login.no_key`), or signing in again did not happen. The
    /// caller then says nothing and undoes what it showed (a switch flips back).
    ///
    /// - Parameters:
    ///   - action: the `stepup.action.*` words of a write that may need a step-up ("invite someone"); nil for reads.
    ///   - body: the call, on the hub's client.
    func call<T>(stepUp action: LocalizedStringResource? = nil,
                 _ body: (any HubAPI) async throws -> T) async throws -> T {
        guard let api else { throw CancellationError() }
        var steppedUp = false
        var signedInAgain = false
        while true {
            do {
                let value = try await body(api)
                connection.succeeded()
                return value
            } catch let error as HubError where error.isConnectivity {
                // Before the tabs show, the full screen and its own retries say it (`connect(quiet:)`).
                if state == .ready { connection.failed(error) }
                throw error
            } catch let error as HubError where error.code == .stepUpRequired && !steppedUp {
                steppedUp = true
                try await stepUp(action)
            } catch let error as HubError where error.code == .noSession && !signedInAgain {
                signedInAgain = true
                guard await signInAgain() else { throw CancellationError() }
            }
        }
    }

    /// Reads the person again (after a change of name or role).
    func refreshMe() async {
        if let fresh = try? await call({ try await $0.me() }) { me = fresh }
    }

    /// Reads the tab badges again: after a write that changes them, on foreground, and every 60 s for the
    /// superadmin (the shell does that).
    func refreshBadges() async {
        guard state == .ready, let me else { return }
        if let account = try? await call({ try await $0.account() }) {
            badges.services = Badges.services(account.modules, owner: me.person.role == .owner)
            let tabs = ModuleTabItem.list(account.modules, language: AppLanguage.tag)
            if tabs != moduleTabs {
                moduleTabs = tabs
                model?.moduleTabsChanged()
            }
        }
        guard me.person.superadmin else {
            badges.admin = 0
            return
        }
        if let modules = try? await call({ try await $0.adminModules() }),
           let alerts = try? await call({ try await $0.alerts() }) {
            badges.admin = Badges.admin(modules, alerts: alerts)
        }
    }

    // MARK: Connecting, and the foreground

    /// The hub answers discovery (which needs no session): the probe of the retry schedule.
    private func hubAnswers() async -> Bool {
        guard let model else { return false }
        return (try? await model.discover(origin)) != nil
    }

    /// The app came back to the foreground (IA §1.3): a retry now when something was wrong, discovery again after a
    /// long time away (§8.2: the hub may have been updated meanwhile), and every screen reads again.
    func sceneBecameActive(awayFor away: Duration = .zero) async {
        connection.retryNow()
        refreshEpoch += 1
        await model?.push.refreshPermission()
        guard away >= Self.revalidateAfter, state == .ready, let model else { return }
        do {
            let verdict = try await model.discover(origin)
            if case .ok(let fresh) = verdict { document = fresh } else { state = .blocked(verdict) }
        } catch let error as HubError {
            connection.failed(error)
        } catch {}
    }

    /// How long away the app is before discovery is read again.
    static let revalidateAfter: Duration = .seconds(300)

    /// Discovery, then the first read of the person. Ends in `ready`, `signedOut`, or a state the root shows.
    ///
    /// - Parameter quiet: a retry of the full-screen "hub offline": the screen stays until there is an answer.
    func connect(quiet: Bool = false) async {
        guard let model else { return }
        if !quiet { state = .connecting }
        let verdict: DiscoveryVerdict
        do {
            verdict = try await model.discover(origin)
        } catch let error as HubError {
            state = .unreachable(error)
            return
        } catch {
            state = .unreachable(.unreachable())
            return
        }
        guard case .ok(let document) = verdict else {
            state = .blocked(verdict)
            return
        }
        self.document = document
        let api = self.api ?? model.env.connector.client(for: document, origin: origin, personID: saved.personID)
        self.api = api
        guard await api.currentSession() != nil else {
            state = .signedOut(expired: false)
            return
        }
        await loadMe()
    }

    /// After a sign-in or a registration on this hub's client: the person, the tabs, then the recovery notice.
    func signedIn(_ signedIn: SignedIn, showsNotice: Bool = true) async {
        saved.personID = signedIn.person.id
        saved.personName = signedIn.person.name
        saved.name = signedIn.account.name
        await loadMe(showsNotice: showsNotice)
    }

    private func loadMe(showsNotice: Bool = true) async {
        do {
            me = try await call { try await $0.me() }
            state = .ready
            if showsNotice { await showRecoveryNotice() }
            model?.push.hubReady(self)
        } catch is CancellationError {
            // signing in again did not happen: `signInAgain` set the state
        } catch let error as HubError where error.isConnectivity {
            state = .unreachable(error)
        } catch let error as HubError {
            state = .failed(error)
        } catch {
            state = .failed(HubError(code: .other("unknown")))
        }
    }

    /// The hub's session ended on this device: O7 for it.
    func endSession(expired: Bool) async {
        await api?.forgetSession()
        me = nil
        badges = Badges()
        moduleTabs = nil
        state = .signedOut(expired: expired)
    }

    /// Signs out (F1 «Выйти»): this iPhone's devices deleted there, `POST /api/auth/logout`, the session forgotten
    /// whatever the hub says, then O7.
    func signOut() async {
        await model?.push.forget(origin, api: api)
        try? await api?.logout()
        await endSession(expired: false)
    }

    // MARK: Step-up and signing in again

    /// The step-up ceremony, shared by concurrent calls.
    private func stepUp(_ action: LocalizedStringResource?) async throws {
        if let running = stepUpTask {
            try await running.value
            return
        }
        let task = Task { try await self.runStepUp(action) }
        stepUpTask = task
        defer { stepUpTask = nil }
        try await task.value
    }

    private func runStepUp(_ action: LocalizedStringResource?) async throws {
        guard let model, let api, let document else { throw CancellationError() }
        let reason = action.map { String(localized: L.stepUpReason(String(localized: $0))) }
            ?? String(localized: L.stepUpTitle)
        do {
            let ceremony = try model.makeCeremony(origin: origin, document: document)
            try await SignInCoordinator.stepUp(api: api, ceremony: ceremony, reason: reason)
        } catch let error as PasskeyError {
            switch error {
            case .cancelled:
                break
            case .noKeyForThisServer, .originMismatch:
                await model.env.presenter.alert(title: String(localized: L.errorTitle),
                                                message: String(localized: L.noKey), button: nil)
            default:
                await model.env.presenter.alert(title: String(localized: L.errorTitle),
                                                message: String(localized: L.stepUpFailed), button: nil)
            }
            throw CancellationError()
        }
    }

    /// Signs in again with one system prompt (G5), shared by concurrent calls. False when it did not happen: the
    /// state is then `signedOut(expired: true)` and the capsule says so.
    func signInAgain() async -> Bool {
        if let running = reauthTask { return await running.value }
        let task = Task { await self.runSignInAgain() }
        reauthTask = task
        defer { reauthTask = nil }
        return await task.value
    }

    private func runSignInAgain() async -> Bool {
        guard let model, let api, let document else { return false }
        do {
            let ceremony = try model.makeCeremony(origin: origin, document: document)
            let signedIn = try await SignInCoordinator.signIn(api: api, ceremony: ceremony,
                                                              reason: String(localized: L.signInReason(origin.string)))
            if signedIn.person.id != saved.personID {
                // Another person's key was chosen: this hub on this iPhone belongs to them now.
                await model.env.connector.forgetSession(saved)
            }
            saved.personID = signedIn.person.id
            saved.personName = signedIn.person.name
            saved.name = signedIn.account.name
            model.remember(saved)
            me = try await api.me()
            state = .ready
            await showRecoveryNotice()
            model.push.hubReady(self)
            return true
        } catch {
            await endSession(expired: true)
            model.showToast(L.sessionExpired, symbol: "person.crop.circle.badge.exclamationmark")
            return false
        }
    }

    // MARK: The recovery notice (O10)

    /// Shows «Доступ восстановлен» once when `GET /api/me` carries it, then acknowledges it.
    func showRecoveryNotice() async {
        guard let model, let notice = me?.recoveryNotice else { return }
        let when = notice.at.formatted(date: .long, time: .shortened)
        let own = await ownConnections()
        await model.env.presenter.recoveryNotice(
            title: String(localized: L.recoveryNoticeTitle),
            message: String(localized: L.recoveryNoticeText(notice.by.name, when)),
            button: String(localized: L.recoveryNoticeOK),
            connections: own,
            disconnectAll: { [weak self] in try await self?.disconnectAll(own.map(\.id)) })
        if (try? await call({ try await $0.acknowledgeRecoveryNotice() })) != nil {
            me?.recoveryNotice = nil
        }
    }

    #if DEBUG
    /// For previews and screenshots: the hub as if signed in.
    func preview(document: DiscoveryDocument, me: Me) {
        self.document = document
        self.me = me
        state = .ready
    }
    #endif
}
