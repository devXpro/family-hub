import Foundation
import HubKit
import Observation
import SwiftUI

/// The app's tabs.
enum AppTab: Hashable {
    case services, family, admin
    /// A module's own tab (its id), drawn from the module's document.
    case module(String)
}

/// A short confirmation in a capsule (IA decision 4).
struct Toast: Equatable, Identifiable {
    let id = UUID()
    let text: String
    let symbol: String
    /// What the iPhone feels when it appears: success by default, a warning for a revoke or a removal, nothing for a
    /// copy (which taps lightly by itself).
    let haptic: SensoryFeedback?
    /// How long it stays.
    var seconds: Double = 2
}

/// The app's state: the saved hubs, the active one, the onboarding flows and links, the capsule.
@Observable
@MainActor
final class AppModel {
    let env: AppEnvironment

    /// The hubs on this iPhone, the most recently used first.
    private(set) var hubs: [SavedHub] = []
    /// The hub in use; nil while the app has none.
    private(set) var active: ActiveHub? {
        // The hub it replaces is retired: its late answers never reach the snapshot.
        didSet { if let old = oldValue, old !== active { old.retire() } }
    }
    /// The onboarding that fills the screen when the app has no hub (O1 at its root).
    private(set) var rootOnboarding: Onboarding?
    /// An onboarding over the tabs: a link that arrived, or «Добавить хаб» (O1 in a sheet).
    var onboarding: Onboarding?
    /// The selected tab. Any change of it (a tap, a link, a notification) cancels the pending launch rule.
    var tab: AppTab = .services {
        didSet { landsOnLeftmost = false }
    }
    /// The app opens on the leftmost tab (launch, a hub switched to): set with the hub, applied when its module tabs
    /// are known, dropped by the first selection of any tab.
    private(set) var landsOnLeftmost = true
    /// Set by `openModule` for a module without a tab: the Services tab pushes its card and clears it.
    var opensService: String?
    /// Set by `openModule` for a module whose tab is not in the tab bar: the Services tab pushes the module's screen
    /// (the one its tab would show) and clears it.
    var opensScreen: String?
    /// Set with `tab = .admin`: the Управление tab lands on its install screen (Services' empty list).
    var opensInstall = false
    /// The capsule on screen.
    var toast: Toast?
    /// The screen viewer over the app (`openLive`, UI/Live), nil when none. One that goes closes its line.
    var live: LiveViewerModel? {
        didSet { if let old = oldValue, old !== live { old.stop() } }
    }
    /// The live session that opens now: the control that was tapped for it spins.
    var openingLive: LiveTarget?
    /// F13: the active hub's family was deleted; the farewell fills the screen until «Закрыть».
    var showsFarewell = false
    /// The farewell is for the person's own account (their self-deletion), not for the whole family.
    private(set) var farewellIsPerson = false
    /// Grows when a link arrives: open sheets close (`closesOnLink`).
    private(set) var linkEpoch = 0
    /// The work the last link started (checking it, switching hubs); tests wait for it.
    private(set) var linkTask: Task<Void, Never>?
    /// Pushes and calls: the permission, this iPhone's registration on every hub, the calls, the taps.
    let push: PushCenter
    /// The demo that runs in place of this model's screens, nil when none (Model/Demo.swift). Set by `enterDemo` and
    /// `leaveDemo` only.
    var demo: AppModel?
    /// The demo was asked for and its first screen is being made.
    var startsDemo = false
    /// Set on a demo's own model: how it leaves the demo (the model that started it clears it).
    var leavesDemo: (@MainActor () -> Void)?
    /// This is the demo's model: its hub is a FakeHub in memory, and nothing it does leaves the device.
    var isDemo: Bool { leavesDemo != nil }

    init(env: AppEnvironment) {
        self.env = env
        push = PushCenter(parts: env.push)
        hubs = env.savedHubs.all()
        if let first = hubs.first {
            active = ActiveHub(saved: first, model: self)
        } else {
            rootOnboarding = Onboarding(model: self)
        }
        push.model = self
    }

    /// The onboarding a new step goes to: the one on screen.
    var currentOnboarding: Onboarding? { onboarding ?? rootOnboarding }

    // MARK: The capsule

    func showToast(_ text: LocalizedStringResource, symbol: String = "checkmark.circle.fill",
                   haptic: SensoryFeedback? = .success, seconds: Double = 2) {
        toast = Toast(text: String(localized: text), symbol: symbol, haptic: haptic, seconds: seconds)
        #if DEBUG
        FilmLog.note("toast")
        #endif
    }

    // MARK: Hubs

    /// Starts the active hub (launch, foreground after a switch), then registers this iPhone on the other saved hubs
    /// when the person allowed pushes.
    func start() async {
        await active?.connect()
        await push.registerEverywhere(includingActive: false)
        // Snapshots of no saved hub and person, or of another schema version, go.
        await env.snapshots?.sweep(keeping: hubs.map { ($0.origin, $0.personID) })
    }

    /// Makes a saved hub the active one: its tabs, stacks, caches and badges, or its O7.
    func activate(_ hub: SavedHub) async {
        guard hub.origin != active?.origin else { return }
        env.savedHubs.touch(hub.origin, at: env.now())
        reloadHubs()
        let next = ActiveHub(saved: hubs.first { $0.origin == hub.origin } ?? hub, model: self)
        active = next
        landOnLeftmost()
        await next.connect()
    }

    // MARK: The module tabs

    /// The leftmost tab: the first module tab of the active hub, else Services.
    var leftmostTab: AppTab {
        active?.moduleTabs?.first.map { AppTab.module($0.id) } ?? .services
    }

    /// A new hub starts on the leftmost tab, once its module tabs are known (until then, Services).
    private func landOnLeftmost() {
        tab = .services
        landsOnLeftmost = true
    }

    /// The active hub's module tabs changed: apply the launch rule, or leave a tab whose module went away for the
    /// leftmost one.
    func moduleTabsChanged() {
        guard let tabs = active?.moduleTabs else { return }
        if landsOnLeftmost {
            tab = leftmostTab
        } else if case .module(let id) = tab, !tabs.contains(where: { $0.id == id }) {
            tab = leftmostTab
        }
    }

    /// Shows a module: its own tab when the bar has one; else, for a module with a tab that is not pinned, its screen
    /// in Services; else its card in Services.
    func openModule(_ moduleID: String) {
        switch ModuleTabItem.destination(for: moduleID, in: active?.moduleScreens) {
        case .tab(let id):
            tab = .module(id)
        case .screen(let id):
            tab = .services
            opensScreen = id
        case .service(let id):
            tab = .services
            opensService = id
        }
    }

    /// Puts a hub in use without connecting it (launch staging, previews).
    func replaceActive(with hub: ActiveHub) {
        active = hub
        rootOnboarding = nil
    }

    /// Saves a hub's record (after a sign-in changed its person or family name).
    func remember(_ hub: SavedHub) {
        env.savedHubs.save(hub)
        reloadHubs()
    }

    /// A sign-in or a registration succeeded on `api`: the hub is saved (one person per hub on this iPhone), becomes
    /// the active one, and its tabs load.
    func adopt(_ signedIn: SignedIn, origin: HubOrigin, document: DiscoveryDocument, api: any HubAPI,
               showsNotice: Bool) async {
        if let old = hubs.first(where: { $0.origin == origin }), old.personID != signedIn.person.id {
            // Another person signs in on this hub: nothing of the one before stays on this iPhone.
            if let active, active.origin == origin { await active.wipeSnapshot() }
            await env.snapshots?.deleteAll(origin: origin)
            await env.connector.forgetSession(old)
        }
        let record = SavedHub(origin: origin, name: signedIn.account.name, personID: signedIn.person.id,
                              personName: signedIn.person.name, lastUsedAt: env.now())
        env.savedHubs.save(record)
        reloadHubs()
        if let active, active.origin == origin, active.showsSignIn {
            // Its sign-in page is the screen: the same hub goes on, so the page stays until the tabs can be drawn.
            landOnLeftmost()
            await active.signedIn(signedIn, as: record, document: document, api: api, showsNotice: showsNotice)
            return
        }
        let hub = ActiveHub(saved: record, model: self, document: document, api: api)
        active = hub
        landOnLeftmost()
        await hub.signedIn(signedIn, showsNotice: showsNotice)
    }

    /// Signs out of a saved hub on this iPhone (before a link replaces its person): `POST /api/auth/logout` there,
    /// errors ignored, and its session forgotten.
    func signOut(of hub: SavedHub) async {
        if let active, active.origin == hub.origin {
            await active.signOut()
        } else if case .ok(let document)? = try? await discover(hub.origin) {
            let api = env.connector.client(for: document, origin: hub.origin, personID: hub.personID)
            await push.forget(hub.origin, api: api)
            try? await api.logout()
        } else {
            await push.forget(hub.origin, api: nil)
        }
        await env.snapshots?.deleteAll(origin: hub.origin)
        await env.connector.forgetSession(hub)
    }

    /// Removes a hub from this iPhone (S3): signs out there (errors ignored), forgets its session and address. The
    /// app key stays in the iCloud Keychain. Removing the active hub switches to the next one, else O1.
    func remove(_ hub: SavedHub) async {
        // The demo's only hub is the demo: removing it ends the demo.
        if isDemo {
            leavesDemo?()
            return
        }
        await signOut(of: hub)
        env.savedHubs.remove(hub.origin)
        reloadHubs()
        guard active?.origin == hub.origin else { return }
        active = nil
        if let next = hubs.first {
            await activate(next)
        } else {
            onboarding = nil
            rootOnboarding = Onboarding(model: self)
        }
    }

    /// The active hub's family was deleted (F12): its session, address and the app's own key for it are forgotten now,
    /// and the farewell (F13) shows over everything.
    func accountDeleted() async {
        await forgetActiveHub(person: false)
    }

    /// The person deleted their own account on the active hub («Delete my account»): the same forgetting as for a
    /// deleted family (the hub already removed their keys, sessions and devices), and the farewell in its own words.
    func personLeft() async {
        await forgetActiveHub(person: true)
    }

    private func forgetActiveHub(person: Bool) async {
        // The demo's family went on the fake hub: nothing is left of it but the welcome.
        if isDemo {
            leavesDemo?()
            return
        }
        guard let hub = active else { return }
        await push.forget(hub.origin, api: nil)
        await hub.wipeSnapshot()
        await env.connector.forgetSession(hub.saved)
        env.forgetKeys(hub.origin, hub.document)
        env.savedHubs.remove(hub.origin)
        reloadHubs()
        farewellIsPerson = person
        showsFarewell = true
        active = nil
    }

    /// «Закрыть» on the farewell: the next saved hub's sign-in, else the welcome (O1).
    func closeFarewell() async {
        showsFarewell = false
        if let next = hubs.first {
            await activate(next)
        } else {
            onboarding = nil
            rootOnboarding = Onboarding(model: self)
        }
    }

    /// Whether a saved hub has a session here («Вход не выполнен» in S1 otherwise).
    func hasSession(_ hub: SavedHub) async -> Bool {
        await env.connector.hasSession(hub)
    }

    /// The saved hubs with a session here, for S1; nil until they were looked up (`lookUpSessions`, which the app does
    /// ahead of the page).
    private(set) var hubsWithSession: Set<HubOrigin>?

    func lookUpSessions() async {
        var found: Set<HubOrigin> = []
        for saved in hubs where await hasSession(saved) { found.insert(saved.origin) }
        if found != hubsWithSession { hubsWithSession = found }
    }

    func reloadHubs() {
        hubs = env.savedHubs.all()
        push.watch?.refresh() // the watch lists the hubs by name
    }

    /// The root onboarding is done: the tabs take the screen.
    func finishRootOnboarding() {
        if !hubs.isEmpty { rootOnboarding = nil }
    }

    /// Closes the onboarding on screen, the root one only when a hub exists.
    func close(_ flow: Onboarding) {
        if flow === onboarding { onboarding = nil }
        if flow === rootOnboarding { finishRootOnboarding() }
    }

    /// Closes the onboarding a link's flow is in (the person said no, or the flow ended).
    func closeFlow(_ flow: LinkFlow) {
        for open in [onboarding, rootOnboarding].compactMap({ $0 }) where open.steps.contains(.link(flow)) {
            open.drop(.link(flow))
        }
    }

    /// Closes the onboarding a step is in, after it succeeded: the tabs take the screen from that very page, with no way
    /// back through the steps before it.
    func closeAll(containing step: Onboarding.Step) {
        if let open = onboarding, open.steps.contains(step) { onboarding = nil }
        if let root = rootOnboarding, root.steps.contains(step) { finishRootOnboarding() }
    }

    /// «Добавить хаб» (S1): O1 in a sheet.
    func addHub() {
        if isDemo {
            explainDemo(L.Demo.cantAddHub)
            return
        }
        onboarding = Onboarding(model: self)
    }

    // MARK: Ceremonies

    /// The ceremony for a hub: the app's own key for it; the account chooser asks which person when several can sign
    /// in.
    func makeCeremony(origin: HubOrigin, document: DiscoveryDocument) throws(PasskeyError) -> any PasskeyCeremony {
        try env.ceremony(origin, document) { [weak self] candidates in
            guard let self else { return nil }
            let names = candidates.map { $0.userDisplayName.isEmpty ? $0.userName : $0.userDisplayName }
            let index = await self.env.presenter.choose(title: String(localized: L.chooseAccount), options: names)
            return index.map { candidates[$0] }
        }
    }

    /// Discovery for a hub reached through `origin` and HubKit's verdict on it (which also refuses an `rp_id` that
    /// is neither the origin's host nor a parent domain of it).
    func discover(_ origin: HubOrigin) async throws -> DiscoveryVerdict {
        try await env.connector.discover(origin)
    }

    // MARK: Links (IA §3.1)

    /// A link the system handed over (`onOpenURL`): `familyhub://open?…` only.
    ///
    /// A token link enters the app only from the app's own scanner or through the system paste control: an `https`
    /// link handed to the app is refused (the app has no universal links).
    func open(url: URL) {
        guard demo == nil, !isDemo else { return }
        guard let link = try? HubLink(url: url, appScheme: env.appScheme), case .open = link else { return }
        open(link, pastedChangeCount: nil)
    }

    /// A link from any entry point: the app's scheme, a QR code or a paste.
    func open(_ link: HubLink, pastedChangeCount: Int?) {
        linkEpoch += 1
        switch link {
        case .open(let hub, .connect):
            // «Открыть в приложении» of a hub's page: O1a with that hub; the person confirms it.
            present(address: hub.string)
        case .open(let hub, let kind):
            if kind == nil, let saved = hubs.first(where: { $0.origin == hub }) {
                onboarding = nil
                linkTask = Task { await activate(saved) }
            } else {
                present(.paste(hub: hub, kind: kind))
            }
        case .join(let hub, let token):
            let flow = LinkFlow(origin: hub, token: token, pastedChangeCount: pastedChangeCount, model: self)
            linkTask = Task {
                guard await mayReplaceOpenFlow() else { return }
                present(.link(flow))
                await flow.start()
            }
        }
    }

    /// A link while another link's flow is open: the person decides (IA §3.1); continuing drops the open flow.
    private func mayReplaceOpenFlow() async -> Bool {
        guard let open = currentOnboarding, open.steps.contains(where: \.isLinkFlow) else { return true }
        return await env.presenter.confirm(title: String(localized: L.replaceFlowTitle), message: nil,
                                           action: String(localized: L.replaceAction), destructive: false)
    }

    /// Shows a step: on the root onboarding when the app has no hub, else in a full-screen flow over the tabs.
    func present(_ step: Onboarding.Step) {
        if let root = rootOnboarding {
            root.path = root.path.filter { !$0.isLinkFlow } + [step]
            if case .paste = step { root.path = [step] }
            return
        }
        onboarding = Onboarding(model: self, root: step)
    }

    /// Shows O1a prefilled with `text`: on the root onboarding, else over the tabs.
    func present(address text: String) {
        let target = rootOnboarding ?? Onboarding(model: self)
        target.path = []
        target.enterAddress(text)
        if rootOnboarding == nil { onboarding = target }
    }
}
