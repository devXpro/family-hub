import Foundation
import HubKit
import Observation
import SwiftUI
import UIKit

/// The hub in use: its discovery document, the signed-in person, the client, **everything the screens draw** (`data`, and
/// each module's tab, `document(of:)`) and **the one helper every write goes through** (`call`), which steps up and signs
/// in again as IA §1.4 and G5 say.
///
/// Screens read it from the environment (`@Environment(ActiveHub.self)`); it exists while the shell shows.
@Observable
@MainActor
final class ActiveHub: Identifiable {
    /// What the app can do with the hub right now.
    enum State: Equatable {
        /// The launch reads this iPhone's snapshot of the hub (a moment; nothing but the background is drawn).
        case starting
        /// Discovery and the first read are running (there was no snapshot to start from).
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
        /// or when it is configured and not healthy. A module with nothing to set up (`has_setup: false`) counts as
        /// configured.
        static func services(_ modules: [AccountModule], owner: Bool) -> Int {
            modules.filter { m in
                m.enabled && (m.setupScope == .person ? !m.healthy : (owner && !m.isSetUp) || (m.isSetUp && !m.healthy))
            }.count
        }

        static func admin(_ modules: [AdminModule], alerts: [ModuleAlert]) -> Int {
            modules.filter { $0.state == .failed }.count + alerts.count
        }
    }

    let origin: HubOrigin
    /// The switcher's record.
    private(set) var saved: SavedHub
    private(set) var state: State = .starting
    /// The hub's discovery document (name, version, the features it offers).
    private(set) var document: DiscoveryDocument?
    /// The signed-in person.
    private(set) var me: Me?
    private(set) var badges = Badges()
    /// The tab bar's module tabs: the modules that have a tab and are pinned (every one on a hub without pins), in the
    /// account's module order; nil until the account was read.
    private(set) var moduleTabs: [ModuleTabItem]?
    /// Every module that has a tab, pinned or not: what a service's page opens ("Open") and a notification falls back
    /// to. Nil until the account was read.
    private(set) var moduleScreens: [ModuleTabItem]?
    /// Module `id`'s name as its tab shows it (`moduleScreens`), else `fallback`: a list that names modules from
    /// elsewhere (the notification settings) names them as the tabs and Services do.
    func moduleName(_ id: String, fallback: String) -> String {
        moduleScreens?.first { $0.id == id }?.label ?? fallback
    }

    /// The hub keeps per-person pins of module tabs (discovery's `tab_pins`).
    var hasTabPins: Bool { document?.tabPins == true }
    /// Whether the hub can be reached (G2, G3), and the retries when it cannot.
    let connection = HubConnection()
    /// Grows when the screens should read their data again: the app came back to the foreground, or the hub answers
    /// again after a problem. Screens react with `onHubRefresh`.
    private(set) var refreshEpoch = 0
    /// The last good answers of this hub and person on this iPhone: the screens draw them first and read the hub again
    /// quietly (`keep` stores what they read). Nil while nobody is signed in here, and when snapshots are off.
    @ObservationIgnored private(set) var snapshot: HubSnapshot?
    /// This launch began with a snapshot: there is something to draw whatever the hub does.
    private var hasSnapshot = false
    /// Nothing can be drawn before the hub answers.
    var awaitsHub: Bool { state != .starting && !hasSnapshot }

    /// What the screens draw, and the only one that reads it («Screen = one frame»: `Screen`, `WholeScreen`).
    @ObservationIgnored private(set) lazy var data = makeData()
    /// The modules' tabs, one document per module, for the tab and for the module's screen opened from Services.
    @ObservationIgnored private var documents: [String: ModuleDocument] = [:]
    /// The screen the person lands on is read before it is drawn: until then the launch's background, then still bars.
    private(set) var isOpening = false
    /// The sign-in page is the screen: nobody is signed in, or the person just was and the tabs cannot be drawn yet (the
    /// page stays, its button waiting, at most `signInHold`).
    var showsSignIn: Bool {
        if case .signedOut = state { return true }
        return holdsSignIn
    }
    private var holdsSignIn = false
    /// When the person began to wait for the tabs, past a sign-in page that waited already.
    private(set) var waitingSince: ContinuousClock.Instant?
    /// Whose tabs these are: another one for every hub in use, and for every person on it. `RootView` makes the tabs anew
    /// with it, so that no screen goes on with what it held for the one before.
    private(set) var shell = UUID()

    nonisolated var id: HubOrigin { origin }

    /// The person is the family's owner.
    var isOwner: Bool { me?.person.role == .owner }
    /// The person is the hub's superadmin.
    var isSuperadmin: Bool { me?.person.superadmin == true }

    private(set) var api: (any HubAPI)?
    private weak var model: AppModel?
    private var reauthTask: Task<Bool, Never>?
    private var stepUpTask: Task<Void, any Error>?
    /// The snapshot's writes and deletes, one after another (the last one waits for the others).
    @ObservationIgnored private var snapshotWork: Task<Void, Never>?
    @ObservationIgnored private var saveQueued = false
    /// The tabs show the snapshot, and discovery or the person has not been read again yet.
    @ObservationIgnored private var needsRevalidation = false
    @ObservationIgnored private var revalidating = false
    /// `document` came from discovery in this run (not only from the snapshot): session traffic and the ceremonies
    /// wait for it.
    @ObservationIgnored private(set) var documentVerified = false
    /// The one discovery read that the calls of a launch from the snapshot wait for.
    @ObservationIgnored private var discoveryTask: Task<Result<DiscoveryDocument, any Error>, Never>?
    /// Grows when what this instance reads stops belonging to the snapshot on disk: a wipe (sign-out, the session
    /// gone, another person) or the instance retired. An answer whose call began before is dropped.
    @ObservationIgnored private var snapshotEpoch = 0
    /// No longer the active hub (switched away from, removed, replaced): nothing it reads is kept.
    @ObservationIgnored private(set) var retired = false
    /// The snapshot on disk could not be read (the device is locked): nothing is written over it until it can be.
    @ObservationIgnored private var snapshotDeferred = false

    init(saved: SavedHub, model: AppModel, document: DiscoveryDocument? = nil, api: (any HubAPI)? = nil) {
        self.origin = saved.origin
        self.saved = saved
        self.model = model
        self.document = document
        documentVerified = document != nil
        self.api = api
        connection.probe = { [weak self] in await self?.hubAnswers() ?? false }
        connection.onRecovery = { [weak self] in
            guard let self else { return }
            refreshEpoch += 1
            if needsRevalidation { Task { await self.revalidate() } }
        }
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
    ///   - asks: a session that ended asks the person to sign in again. Off for what the app reads ahead by itself: it is
    ///     dropped then, and the screen asks when it is opened.
    ///   - body: the call, on the hub's client.
    func call<T>(stepUp action: LocalizedStringResource? = nil, asks: Bool = true,
                 _ body: (any HubAPI) async throws -> T) async throws -> T {
        // An answer belongs to this hub instance and person: one that lands after a sign-out, another person, or a
        // switch to another hub is dropped (and never reaches the snapshot).
        let epoch = snapshotEpoch
        // Launched from the snapshot: no session traffic before discovery's verdict (the screens draw meanwhile).
        if !documentVerified, document != nil { _ = try await verifyDiscovery() }
        guard let api, !retired else { throw CancellationError() }
        var steppedUp = false
        var signedInAgain = false
        while true {
            do {
                let value = try await body(api)
                connection.succeeded()
                guard epoch == snapshotEpoch, !retired else { throw CancellationError() }
                return value
            } catch let error as HubError where error.isConnectivity {
                // Before the tabs show, the full screen and its own retries say it (`connect(quiet:)`).
                if state == .ready { connection.failed(error) }
                throw error
            } catch let error as HubError where error.code == .stepUpRequired && !steppedUp {
                steppedUp = true
                try await stepUp(action)
            } catch let error as HubError where error.code == .noSession && !signedInAgain {
                guard asks else { throw CancellationError() }
                signedInAgain = true
                guard await signInAgain() else { throw CancellationError() }
            }
        }
    }

    /// Reads the person again (after a change of name or role).
    func refreshMe() async { await data.refresh(.person, maxAge: .zero) }

    /// Reads the tab bar again: after a write that changes it, and every 60 s for the superadmin (the shell does that).
    func refreshBadges() async {
        guard state == .ready else { return }
        await data.refresh(.bar, maxAge: .zero)
    }

    // MARK: What the screens draw

    private func makeData() -> HubData {
        HubData(host: HubData.Host(
            call: { [weak self] asks, body in
                guard let self else { throw CancellationError() }
                return try await call(asks: asks, body)
            },
            document: { [weak self] in self?.document },
            snapshot: { [weak self] in self?.snapshot },
            keep: { [weak self] change in self?.keep(change) },
            show: { [weak self] change, apply in self?.show(change, apply) ?? apply() },
            changed: { [weak self] keys in self?.took(keys) }))
    }

    /// Shows new data: a screen's first frame and numbers that move by themselves as they are, the person's own change as
    /// one calm move, and what came by itself as one picture that fades into the next.
    private func show(_ change: HubData.Change, _ apply: () -> Void) {
        if change.isOwn {
            withAnimation(.calmChange, apply)
        } else if change.isFirst || change.inPlace || isOpening || !data.isShown(change.keys) {
            withTransaction(Transaction(animation: nil), apply)
        } else {
            Dissolve.run(apply)
        }
    }

    /// The answers the shell draws too: the person, the tabs and their badges, in the same turn as the screens' change.
    private func took(_ keys: Set<String>) {
        if keys.contains(HubRead<Me>.me.key), let fresh = data[.me], fresh != me { me = fresh }
        if keys.contains(HubRead<Account>.account.key), let account = data[.account] { apply(account) }
        let admin = isSuperadmin ? Badges.admin(data[.adminModules] ?? [], alerts: data[.alerts] ?? []) : 0
        if admin != badges.admin { badges.admin = admin }
    }

    /// The Services badge and the module tabs of an account.
    private func apply(_ account: Account) {
        let services = Badges.services(account.modules, owner: me?.person.role == .owner)
        if services != badges.services { badges.services = services }
        setTabs(ModuleTabItem.list(account.modules, language: AppLanguage.tag, pins: hasTabPins))
    }

    /// A module's tab, as its tab and its screen in Services both draw it.
    func document(of moduleID: String) -> ModuleDocument {
        if let known = documents[moduleID] { return known }
        let document = ModuleDocument(moduleID: moduleID, hub: self)
        documents[moduleID] = document
        return document
    }

    /// Reads what a tab draws.
    private func read(_ tab: AppTab, asks: Bool) async {
        switch tab {
        case .module(let id): await document(of: id).read(asks: asks)
        case .services, .family, .admin: if let screen = screen(of: tab) { await data.refresh(screen, asks: asks) }
        }
    }

    /// The screen of one of the app's own tabs.
    private func screen(of tab: AppTab) -> Screen? {
        switch tab {
        case .module: nil
        case .services: .services
        case .family: .family
        case .admin: isSuperadmin ? .admin : nil
        }
    }

    /// The first frame: the tab bar and the tab the person lands on are read before they are drawn, when that takes no
    /// longer than `limit`; what the snapshot has is drawn else, and changes once when the answers come. Then the other
    /// tabs are read. A tab that is not there `tabHold` after the bar keeps nobody from the others: it shows its own still
    /// bars.
    private func open(within limit: Duration) async {
        isOpening = true
        let began = ContinuousClock.now
        // From the snapshot the tab is known already; else the account names it, and the rest of the bar is read beside it.
        if data[.account] == nil {
            let tabs = Task { _ = await data.refresh(.account) }
            await Self.wait(for: tabs, atMost: limit)
        }
        let first = model?.tab ?? .services
        // The bar's answers are the tab's too: it is drawn with everything they add to it.
        let screen = screen(of: first)
        if let screen { data.shows(screen, true) }
        let bar = Task {
            async let waiting: Void = { await model?.push.confirms.refreshPending(self) }()
            await data.refresh(.bar)
            await waiting
        }
        let tab = Task { await read(first, asks: true) }
        await Self.wait(for: bar, atMost: limit - began.duration(to: .now))
        await Self.wait(for: tab, atMost: min(limit - began.duration(to: .now), Self.tabHold))
        if let screen { data.shows(screen, false) }
        let draw = {
            self.isOpening = false
            self.holdsSignIn = false
        }
        // The sign-in page fades into the tabs as one picture.
        if holdsSignIn { Dissolve.run(draw) } else { draw() }
        ahead = Task {
            await bar.value
            await tab.value
            await readAhead()
        }
    }

    /// Waits until `task` ends, at most `limit` (it goes on).
    private static func wait(for task: Task<Void, Never>, atMost limit: Duration) async {
        let waiting = Task { try? await Task.sleep(for: limit) }
        Task {
            await task.value
            waiting.cancel()
        }
        await waiting.value
    }

    /// What is read ahead now, and after the last launch or return; tests wait for it.
    @ObservationIgnored private(set) var ahead: Task<Void, Never>?

    /// Reads what the tabs and the pages right behind them draw, so that each is whole when it is opened: after the
    /// launch, and when the app comes back. Quietly: a session that ended asks nobody here.
    func readAhead() async {
        guard state == .ready, !retired, connection.problem == nil else { return }
        await withTaskGroup(of: Void.self) { group in
            for tab in (moduleTabs ?? []).map({ AppTab.module($0.id) }) + [.services, .family, .admin] {
                group.addTask { await self.read(tab, asks: false) }
            }
        }
        guard !retired else { return }
        // What is not the hub's, for the pages that draw it.
        await model?.lookUpSessions()
        await model?.push.refreshPermission()
        for screen in [Screen.passkeys, .notify, .audit(hub: false)] { await data.refresh(screen, asks: false) }
    }

    private func setTabs(_ screens: [ModuleTabItem]) {
        if screens != moduleScreens { moduleScreens = screens }
        let tabs = ModuleTabItem.bar(screens)
        if tabs != moduleTabs {
            moduleTabs = tabs
            model?.moduleTabsChanged()
        }
    }

    /// A pin the person just set (or took back on a failure): the tab bar follows at once, before the account is read
    /// again.
    func setLocalPin(_ moduleID: String, _ pinned: Bool) {
        guard var screens = moduleScreens, let i = screens.firstIndex(where: { $0.id == moduleID }) else { return }
        screens[i].pinned = pinned
        setTabs(screens)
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
        ahead = Task { await readAhead() }
        guard away >= Self.revalidateAfter, state == .ready, let model else { return }
        do {
            let verdict = try await model.discover(origin)
            if case .ok(let fresh) = verdict {
                adopt(fresh)
            } else {
                state = .blocked(verdict)
            }
        } catch let error as HubError {
            connection.failed(error)
        } catch {}
    }

    /// How long away the app is before discovery is read again.
    static let revalidateAfter: Duration = .seconds(300)
    /// How long a launch from the snapshot waits for the hub's answers before it draws the snapshot: about what the
    /// system's own launch animation takes.
    static let launchHold: Duration = .milliseconds(600)
    /// The same when something waits for the person: the snapshot has the card's place only, not its words.
    static let attentionHold: Duration = .milliseconds(1000)
    /// The first tab of a launch from the snapshot has an attention card.
    private var waitsForAttention: Bool {
        guard case .module(let id) = model?.tab else { return false }
        return document(of: id).document?.attention != nil
    }
    /// The same with nothing to draw yet: then the screens draw their still bars.
    static let firstHold: Duration = .seconds(8)
    /// How long the tab bar waits for the first tab behind it.
    static let tabHold: Duration = .seconds(3)
    /// How long the sign-in page waits for the tabs; then their still bars come.
    static let signInHold: Duration = .seconds(4)

    /// Discovery, then the first read of the person. Ends in `ready`, `signedOut`, or a state the root shows.
    ///
    /// - Parameter quiet: a retry of the full-screen "hub offline": the screen stays until there is an answer.
    func connect(quiet: Bool = false) async {
        guard let model else { return }
        // Started while the iPhone is locked (a call's push): neither the session nor the snapshot can be read, and neither
        // is gone because of that.
        while !UIApplication.shared.isProtectedDataAvailable, !retired { try? await Task.sleep(for: .milliseconds(300)) }
        if !quiet, state == .starting, await startFromSnapshot() {
            async let checked: Void = revalidate()
            await open(within: waitsForAttention ? Self.attentionHold : Self.launchHold)
            await checked
            return
        }
        if !quiet {
            guard await model.hasSession(saved) else {
                // Nobody is signed in here: their page comes at once and asks the hub itself. Nothing of the person who was
                // stays on this iPhone.
                await wipeSnapshot()
                state = .signedOut(expired: false)
                return
            }
            state = .connecting
        }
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
        documentVerified = true
        let api = self.api ?? model.env.connector.client(for: document, origin: origin, personID: saved.personID)
        self.api = api
        guard await api.currentSession() != nil else {
            // No session for this person: nothing of theirs stays on this iPhone.
            await wipeSnapshot()
            state = .signedOut(expired: false)
            return
        }
        await loadMe()
    }

    /// After a sign-in or a registration on this hub's client: the person, the tabs, then the recovery notice.
    ///
    /// - Parameters:
    ///   - record: the switcher's record when it was saved already.
    ///   - document: what the sign-in page read of the hub in this run, when this hub did not.
    ///   - api: the client the person signed in with.
    func signedIn(_ signedIn: SignedIn, as record: SavedHub? = nil, document: DiscoveryDocument? = nil,
                  api: (any HubAPI)? = nil, showsNotice: Bool = true) async {
        if let record { saved = record }
        if let document {
            self.document = document
            documentVerified = true
        }
        if let api { self.api = api }
        saved.personID = signedIn.person.id
        saved.personName = signedIn.person.name
        saved.name = signedIn.account.name
        if showsSignIn { holdSignIn() }
        await loadMe(showsNotice: showsNotice)
        holdsSignIn = false
    }

    private func holdSignIn() {
        holdsSignIn = true
        waitingSince = .now
        Task {
            try? await Task.sleep(for: Self.signInHold)
            holdsSignIn = false
        }
    }

    private func loadMe(showsNotice: Bool = true) async {
        do {
            let person = try await call { try await $0.me() }
            me = person
            isOpening = true
            state = .ready
            await beginSnapshot()
            data.set(.me, person)
            await open(within: Self.firstHold)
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
        // The snapshot first: should the app stop between the two, no file outlives the session.
        await wipeSnapshot()
        await api?.forgetSession()
        me = nil
        isOpening = false
        forgetTabs()
        state = .signedOut(expired: expired)
    }

    /// Nothing of the person who was here stays on screen: the next tabs are made from nothing.
    private func forgetTabs() {
        badges = Badges()
        moduleTabs = nil
        moduleScreens = nil
        shell = UUID()
    }

    /// Signs out (F1 «Выйти»): this iPhone's devices deleted there, `POST /api/auth/logout`, the session forgotten
    /// whatever the hub says, then O7.
    func signOut() async {
        // The demo has no session of its own to end: signing out leaves it.
        if let model, model.isDemo {
            model.leavesDemo?()
            return
        }
        await model?.push.forget(origin, api: api)
        try? await api?.logout()
        await endSession(expired: false)
    }

    // MARK: The snapshot (stale-while-revalidate)

    /// The launch with a snapshot and a session in the Keychain: the tabs at once, drawn from the snapshot, with no
    /// connecting screen. False (the usual `connect`) when snapshots are off, there is no snapshot for this person
    /// (or it can't be read now: the device is locked), or there is no session.
    private func startFromSnapshot() async -> Bool {
        guard let model, let store = model.env.snapshots,
              let stored = await store.read(origin: origin, personID: saved.personID),
              let document = stored.document, let me = stored.me, me.person.id == saved.personID
        else { return false }
        let api = self.api ?? model.env.connector.client(for: document, origin: origin, personID: saved.personID)
        guard let session = await api.currentSession() else {
            // No session for this person (the usual connect then shows sign-in): the snapshot goes.
            await store.deleteAll(origin: origin)
            return false
        }
        // Past the person's access term or the session's end by this iPhone's clock: neither shown nor kept.
        if stored.hasExpired(at: model.env.now(), sessionEnd: session.expiresAt) {
            await store.deleteAll(origin: origin)
            return false
        }
        guard state == .starting, !retired else { return false }
        self.api = api
        self.document = document
        self.me = me
        snapshot = stored
        hasSnapshot = true
        took([HubRead<Account>.account.key])
        isOpening = true
        for screen in Screen.roots(superadmin: me.person.superadmin) { await data.prime(screen) }
        needsRevalidation = true
        state = .ready
        return true
    }

    /// After a launch from the snapshot: discovery again (security never trusts the snapshot: a verdict that blocks
    /// the hub blocks it), then the person (a session that is gone goes to sign-in, as `call` does). A failure keeps
    /// the snapshot on screen: no network or no answer raises the banner, and the hub's next answer tries again.
    private func revalidate() async {
        guard let model, needsRevalidation, !revalidating, state == .ready else { return }
        revalidating = true
        defer { revalidating = false }
        // Discovery first (`call` waits for it too); a refusal blocks the hub, no answer raises the banner.
        guard (try? await verifyDiscovery()) != nil, state == .ready else { return }
        do {
            let person = try await call { try await $0.me() }
            needsRevalidation = false
            data.set(.me, person)
            await showRecoveryNotice()
            model.push.hubReady(self)
        } catch let error as HubError where error.code == .accessEnded || error.code == .forbidden {
            // The hub refuses this person now: its words, as at a launch without a snapshot, and nothing kept.
            await wipeSnapshot()
            state = .failed(error)
        } catch {
            // Cancelled: signing in again did not happen, and the sign-in screen shows. No network: the banner, and
            // the next answer tries again. Another error: the snapshot stays; the screens' own reads say it.
        }
    }

    /// Discovery once more while the document in use came from the snapshot, shared by every caller (the launch's
    /// revalidation, every `call`, the ceremonies). Throws the connectivity error (the banner says it) or, when the
    /// hub refuses (moved, too old, too new, apps not allowed), `CancellationError` with the hub blocked.
    private func verifyDiscovery() async throws -> DiscoveryDocument {
        if documentVerified, let document { return document }
        let task: Task<Result<DiscoveryDocument, any Error>, Never>
        if let running = discoveryTask {
            task = running
        } else {
            task = Task { await self.runDiscovery() }
            discoveryTask = task
        }
        let result = await task.value
        if discoveryTask == task { discoveryTask = nil }
        return try result.get()
    }

    private func runDiscovery() async -> Result<DiscoveryDocument, any Error> {
        guard let model else { return .failure(CancellationError()) }
        let verdict: DiscoveryVerdict
        do {
            verdict = try await model.discover(origin)
        } catch {
            let failure = (error as? HubError).flatMap { $0.isConnectivity ? $0 : nil } ?? .unreachable()
            if state == .ready { connection.failed(failure) }
            return .failure(failure)
        }
        guard case .ok(let fresh) = verdict else {
            needsRevalidation = false
            state = .blocked(verdict)
            return .failure(CancellationError())
        }
        adopt(fresh)
        return .success(fresh)
    }

    /// A fresh discovery document of this hub: kept, and a client made again when its CSRF header changed.
    private func adopt(_ fresh: DiscoveryDocument) {
        if let model, let old = document, old.gatekeeper.csrfHeader != fresh.gatekeeper.csrfHeader {
            api = model.env.connector.client(for: fresh, origin: origin, personID: saved.personID)
        }
        if fresh != document { document = fresh }
        documentVerified = true
        keep { $0.document = fresh }
    }

    /// The discovery document a ceremony may use: read again first while the one in use came from the snapshot, so
    /// step-up and signing in again never trust it. Nil when discovery did not answer, or refused the hub (which then
    /// shows as blocked).
    func verifiedDocument() async -> DiscoveryDocument? {
        try? await verifyDiscovery()
    }

    /// The tabs show for this person: a snapshot of them starts (or goes on), with discovery and the person. When a
    /// snapshot of this person is on disk but can't be read now (the device is locked), nothing is written over it:
    /// the snapshot waits until the data is readable again.
    private func beginSnapshot() async {
        guard let store = model?.env.snapshots, !retired else { return }
        if snapshot?.personID != saved.personID {
            snapshot = nil
            let personID = saved.personID
            if let stored = await store.read(origin: origin, personID: personID) {
                snapshot = stored
            } else if await store.exists(origin: origin, personID: personID) {
                deferSnapshot()
                return
            } else {
                snapshot = HubSnapshot(origin: origin, personID: personID)
            }
        }
        keep {
            $0.document = document
            $0.setMe(me)
        }
    }

    /// Waits for the device's data to become readable, then starts the snapshot from the file.
    private func deferSnapshot() {
        guard !snapshotDeferred else { return }
        snapshotDeferred = true
        Task { [weak self] in
            for await _ in NotificationCenter.default.notifications(named: UIApplication.protectedDataDidBecomeAvailableNotification) {
                guard let self else { return }
                await resumeSnapshot()
                if !snapshotDeferred { return }
            }
        }
    }

    /// The data became readable: the snapshot on disk is read and goes on (a fresh one when it is gone meanwhile).
    func resumeSnapshot() async {
        guard snapshotDeferred, state == .ready, !retired else { return }
        guard let store = model?.env.snapshots else { return }
        if let stored = await store.read(origin: origin, personID: saved.personID) {
            snapshot = stored
        } else if await store.exists(origin: origin, personID: saved.personID) {
            return
        } else {
            snapshot = HubSnapshot(origin: origin, personID: saved.personID)
        }
        snapshotDeferred = false
        keep {
            $0.document = document
            $0.setMe(me)
        }
        // What was read while the file could not be written.
        data.keepAll()
        for document in documents.values { document.keepAgain() }
    }

    /// This instance is no longer the active hub: nothing it still reads is kept.
    func retire() {
        retired = true
        snapshotEpoch += 1
        snapshot = nil
        needsRevalidation = false
    }

    /// Keeps a fresh answer in the snapshot, written soon. Nothing while the tabs don't show (an answer that arrives
    /// after signing out is dropped), nor once the instance is retired.
    func keep(_ change: (inout HubSnapshot) -> Void) {
        guard state == .ready, !retired, var next = snapshot else { return }
        change(&next)
        guard next != snapshot else { return }
        snapshot = next
        guard let store = model?.env.snapshots, !saveQueued else { return }
        saveQueued = true
        enqueue { [weak self] in
            guard let self else { return }
            saveQueued = false
            guard !retired, let current = snapshot else { return }
            await store.write(current)
        }
    }

    /// Deletes every snapshot of this hub on this iPhone (signing out, the session gone, another person, the hub
    /// removed, the family deleted), after any write already on its way.
    func wipeSnapshot() async {
        snapshot = nil
        hasSnapshot = false
        snapshotEpoch += 1
        needsRevalidation = false
        data.reset()
        documents = [:]
        model?.push.confirms.forget(origin)
        LiveShape.forgetAll()
        guard let store = model?.env.snapshots else { return }
        let origin = origin
        enqueue { await store.deleteAll(origin: origin) }
        await snapshotSettled()
    }

    /// Waits until the snapshot's writes and deletes are done.
    func snapshotSettled() async {
        await snapshotWork?.value
    }

    private func enqueue(_ work: @escaping @MainActor @Sendable () async -> Void) {
        let previous = snapshotWork
        snapshotWork = Task { @MainActor in
            await previous?.value
            await work()
        }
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
        guard let model, let api, let document = await verifiedDocument() else { throw CancellationError() }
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
        guard let model, let api, let document = await verifiedDocument() else { return false }
        do {
            let ceremony = try model.makeCeremony(origin: origin, document: document)
            let signedIn = try await SignInCoordinator.signIn(api: api, ceremony: ceremony,
                                                              reason: String(localized: L.signInReason(origin.string)))
            let isAnother = signedIn.person.id != saved.personID
            if isAnother {
                // Another person's key was chosen: this hub on this iPhone belongs to them now, and nothing of the
                // other person's stays here, on disk or on screen.
                await wipeSnapshot()
                await model.env.connector.forgetSession(saved)
                isOpening = true
                forgetTabs()
            }
            saved.personID = signedIn.person.id
            saved.personName = signedIn.person.name
            saved.name = signedIn.account.name
            model.remember(saved)
            let person = try await api.me()
            me = person
            state = .ready
            await beginSnapshot()
            data.set(.me, person)
            if isAnother {
                // Their tabs open as after a sign-in, but not within this one: what they read waits for its end.
                Task {
                    await open(within: Self.firstHold)
                    await showRecoveryNotice()
                    model.push.hubReady(self)
                }
            } else {
                await showRecoveryNotice()
                model.push.hubReady(self)
            }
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
        documentVerified = true
        self.me = me
        state = .ready
    }
    #endif
}
