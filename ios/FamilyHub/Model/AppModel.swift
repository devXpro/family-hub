import Foundation
import HubKit
import Observation
import SwiftUI

/// The app's tabs.
enum AppTab: Hashable {
    case services, family, admin
}

/// A short confirmation in a capsule (IA decision 4).
struct Toast: Equatable, Identifiable {
    let id = UUID()
    let text: String
    let symbol: String
    /// What the iPhone feels when it appears: success by default, a warning for a revoke or a removal, nothing for a
    /// copy (which taps lightly by itself).
    let haptic: SensoryFeedback?
}

/// The app's state: the saved hubs, the active one, the onboarding flows and links, the capsule.
@Observable
@MainActor
final class AppModel {
    let env: AppEnvironment

    /// The hubs on this iPhone, the most recently used first.
    private(set) var hubs: [SavedHub] = []
    /// The hub in use; nil while the app has none.
    private(set) var active: ActiveHub?
    /// The onboarding that fills the screen when the app has no hub (O1 at its root).
    private(set) var rootOnboarding: Onboarding?
    /// An onboarding over the tabs: a link that arrived, or «Добавить хаб» (O1 in a sheet).
    var onboarding: Onboarding?
    /// The selected tab.
    var tab: AppTab = .services
    /// Set with `tab = .admin`: the Управление tab lands on its install screen (Services' empty list).
    var opensInstall = false
    /// The capsule on screen.
    var toast: Toast?
    /// F13: the active hub's family was deleted; the farewell fills the screen until «Закрыть».
    var showsFarewell = false
    /// Grows when a link arrives: open sheets close (`closesOnLink`).
    private(set) var linkEpoch = 0
    /// The work the last link started (checking it, switching hubs); tests wait for it.
    private(set) var linkTask: Task<Void, Never>?

    init(env: AppEnvironment) {
        self.env = env
        hubs = env.savedHubs.all()
        if let first = hubs.first {
            active = ActiveHub(saved: first, model: self)
        } else {
            rootOnboarding = Onboarding(model: self)
        }
    }

    /// The onboarding a new step goes to: the one on screen.
    var currentOnboarding: Onboarding? { onboarding ?? rootOnboarding }

    // MARK: The capsule

    func showToast(_ text: LocalizedStringResource, symbol: String = "checkmark.circle.fill",
                   haptic: SensoryFeedback? = .success) {
        toast = Toast(text: String(localized: text), symbol: symbol, haptic: haptic)
    }

    // MARK: Hubs

    /// Starts the active hub (launch, foreground after a switch).
    func start() async {
        await active?.connect()
    }

    /// Makes a saved hub the active one: its tabs, stacks, caches and badges, or its O7.
    func activate(_ hub: SavedHub) async {
        guard hub.origin != active?.origin else { return }
        env.savedHubs.touch(hub.origin, at: env.now())
        reloadHubs()
        let next = ActiveHub(saved: hubs.first { $0.origin == hub.origin } ?? hub, model: self)
        active = next
        tab = .services
        await next.connect()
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
            await env.connector.forgetSession(old)
        }
        let record = SavedHub(origin: origin, name: signedIn.account.name, personID: signedIn.person.id,
                              personName: signedIn.person.name, lastUsedAt: env.now())
        env.savedHubs.save(record)
        reloadHubs()
        let hub = ActiveHub(saved: record, model: self, document: document, api: api)
        active = hub
        tab = .services
        await hub.signedIn(signedIn, showsNotice: showsNotice)
    }

    /// Signs out of a saved hub on this iPhone (before a link replaces its person): `POST /api/auth/logout` there,
    /// errors ignored, and its session forgotten.
    func signOut(of hub: SavedHub) async {
        if let active, active.origin == hub.origin {
            await active.signOut()
        } else if case .ok(let document)? = try? await discover(hub.origin) {
            let api = env.connector.client(for: document, origin: hub.origin, personID: hub.personID)
            try? await api.logout()
        }
        await env.connector.forgetSession(hub)
    }

    /// Removes a hub from this iPhone (S3): signs out there (errors ignored), forgets its session and address. The
    /// app key stays in the iCloud Keychain. Removing the active hub switches to the next one, else O1.
    func remove(_ hub: SavedHub) async {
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
        guard let hub = active else { return }
        await env.connector.forgetSession(hub.saved)
        env.forgetKeys(hub.origin, hub.document)
        env.savedHubs.remove(hub.origin)
        reloadHubs()
        active = nil
        showsFarewell = true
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

    func reloadHubs() {
        hubs = env.savedHubs.all()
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

    /// Closes the onboarding a sign-in is in, after it succeeded.
    func closeAll(containing flow: SignInFlow) {
        if let open = onboarding, open.steps.contains(.signIn(flow)) { onboarding = nil }
        if let root = rootOnboarding, root.steps.contains(.signIn(flow)) { finishRootOnboarding() }
    }

    /// «Добавить хаб» (S1): O1 in a sheet.
    func addHub() {
        onboarding = Onboarding(model: self)
    }

    // MARK: Ceremonies

    /// The ceremony for a hub, by its verified sign-in path (`signInPath`); the account chooser asks which person
    /// when several can sign in.
    func makeCeremony(origin: HubOrigin, document: DiscoveryDocument) throws(PasskeyError) -> any PasskeyCeremony {
        try env.ceremony(signInPath(origin: origin, document: document), origin, document) { [weak self] candidates in
            guard let self else { return nil }
            let names = candidates.map { $0.userDisplayName.isEmpty ? $0.userName : $0.userDisplayName }
            let index = await self.env.presenter.choose(title: String(localized: L.chooseAccount), options: names)
            return index.map { candidates[$0] }
        }
    }

    /// The sign-in path of a hub (IA O8; HubKit's `SignInPath`): the platform's passkeys only for the exact pair of an
    /// origin `https://<built-in domain>` (default port) and a discovery `rp_id` equal to that host. Any other hub,
    /// whatever its `rp_id` names, uses the app's own key. `origin` is the one discovery verified.
    func signInPath(origin: HubOrigin, document: DiscoveryDocument) -> SignInPath {
        SignInPath(origin: origin, rpID: document.gatekeeper.rpID, builtInDomains: env.builtInDomains)
    }

    /// Discovery for a hub reached through `origin` and HubKit's verdict on it (which also refuses an `rp_id` that
    /// is neither the origin's host nor a parent domain of it).
    func discover(_ origin: HubOrigin) async throws -> DiscoveryVerdict {
        try await env.connector.discover(origin)
    }

    // MARK: Links (IA §3.1)

    /// A link the system handed over: `onOpenURL` (`familyhub://`) or a universal link (`https://<built-in>/join`).
    ///
    /// A token link enters the app only from the app's own scanner, through the system paste control, or as a
    /// universal link of a built-in domain: an `https` link of any other host handed to the app is refused.
    func open(url: URL) {
        guard let link = try? HubLink(url: url, appScheme: env.appScheme) else { return }
        if case .join(let hub, _) = link, !isBuiltIn(hub) { return }
        open(link, pastedChangeCount: nil)
    }

    /// A hub on one of the app's built-in domains (its default port).
    func isBuiltIn(_ origin: HubOrigin) -> Bool {
        origin.port == nil && env.builtInDomains.contains(origin.host)
    }

    /// A link from any entry point: a universal link, the app's scheme, a QR code or a paste.
    func open(_ link: HubLink, pastedChangeCount: Int?) {
        linkEpoch += 1
        switch link {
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
}
