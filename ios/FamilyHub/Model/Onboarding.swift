import Foundation
import HubKit
import Observation

/// One onboarding on screen: O1 at its root (when the app has no hub, or after «Добавить хаб»), or a link's flow
/// over the tabs. Its steps are a navigation stack.
@Observable
@MainActor
final class Onboarding: Identifiable {
    /// A step pushed on the stack.
    enum Step: Hashable {
        /// O1a: the hub's address, typed («У меня уже есть вход», or prefilled by `familyhub://open?…&kind=connect`).
        case address(AddressFlow)
        /// O2b: paste the link a hub's page copied.
        case paste(hub: HubOrigin, kind: HubLink.Kind?)
        /// O3 → O4, O5 or O6: a one-time link.
        case link(LinkFlow)
        /// O7: sign in to a hub.
        case signIn(SignInFlow)

        var isLinkFlow: Bool { linkFlow != nil }

        var linkFlow: LinkFlow? {
            if case .link(let flow) = self { flow } else { nil }
        }
    }

    let id = UUID()
    /// The first screen: nil for O1, else a step (a link's flow over the tabs).
    let root: Step?
    var path: [Step] = []
    /// O2, the scanner sheet.
    var showsScanner = false

    private weak var model: AppModel?

    init(model: AppModel, root: Step? = nil) {
        self.model = model
        self.root = root
    }

    /// Every step, the root's included.
    var steps: [Step] { (root.map { [$0] } ?? []) + path }

    /// The onboarding is in a sheet over the tabs («Добавить хаб»), not the app's first screen.
    var isOverTabs: Bool { model?.rootOnboarding !== self }

    /// O1 «У меня уже есть вход»: O1a, the hub's address, empty or prefilled.
    func enterAddress(_ text: String = "") {
        guard let model else { return }
        path.append(.address(AddressFlow(text: text, onboarding: self, model: model)))
    }

    /// O1a, «Ваши хабы», «Другой хаб»: O7 for a hub.
    func signIn(to origin: HubOrigin) {
        guard let model else { return }
        let flow = SignInFlow(origin: origin, hub: nil, model: model)
        path.append(.signIn(flow))
        Task { await flow.start() }
    }

    /// Drops a step and everything after it (a flow that ended without a hub).
    func drop(_ step: Step) {
        if let index = path.firstIndex(of: step) {
            path.removeSubrange(index...)
        } else if root == step {
            model?.close(self)
        }
    }
}

/// Why a link or a hub cannot go on (O3's states, G3, G4–G4c).
enum LinkProblem: Equatable {
    /// The address does not answer as a Family Hub.
    case notHub(HubOrigin)
    /// The link's origin is not the hub's `public_url`.
    case mismatch
    /// No network, or the hub does not answer (G2, G3).
    case offline(HubError)
    /// Hub too old, app too old, not allowed (G4, G4b, G4c).
    case verdict(DiscoveryVerdict)
    /// A dead link: unknown, used, withdrawn, expired. The kind picks the words, when known.
    case dead(InviteKind?)
    /// `429`: wait.
    case rateLimited(Int?)
    /// A setup link: web only (O9).
    case webOnly
    /// Any other error.
    case failed(HubError)
    /// App connect did not finish: the code expired, was used, or the callback was not this run's. Start again.
    case startAgain
    /// The hub wants App Attest and this iPhone can't prove the app is genuine (no support, or the hub refused the
    /// attestation). Trying again changes nothing.
    case cannotAttest
    /// Apple's attestation service failed: `AppConnectFlow.retryAttestation()` tries again, with the same code.
    case attestFailed

    /// The problem of a discovery verdict that is not `ok`, for a hub reached through `origin`.
    init(verdict: DiscoveryVerdict, origin: HubOrigin) {
        switch verdict {
        case .notAHub, .ok: self = .notHub(origin)
        case .originMismatch: self = .mismatch
        case .hubTooOld, .appTooOld, .notAllowed: self = .verdict(verdict)
        }
    }

    /// The problem of a failed call.
    init(error: HubError) {
        switch error.code {
        case .offline, .unreachable: self = .offline(error)
        case .notFound: self = .dead(nil)
        case .rateLimited: self = .rateLimited(error.retryAfter)
        default: self = .failed(error)
        }
    }
}

/// A one-time link's flow (IA O3–O6): discovery, `POST /api/auth/token`, then the steps of an invite, a device link
/// or a recovery, the passkey, done. The hub is saved only when the passkey step succeeded.
@Observable
@MainActor
final class LinkFlow: Hashable, Identifiable {
    enum Phase: Equatable {
        case checking
        /// A hub with app connect that is not saved on this iPhone: the person confirms its address before the sheet
        /// opens (the link may be anyone's).
        case confirmHub
        case problem(LinkProblem)
        case redeem
    }

    enum Step: Hashable {
        case welcome, name, family, passkey, done
    }

    /// The words under the passkey button.
    enum PasskeyNote: Equatable {
        case cancelled, exists, failed
        case error(HubError)
    }

    let id = UUID()
    let origin: HubOrigin
    let token: HubLink.Token
    /// The clipboard's change count when the link was pasted: the item is cleared once the link is used.
    let pastedChangeCount: Int?

    private(set) var phase = Phase.checking
    private(set) var info: TokenInfo?
    private(set) var document: DiscoveryDocument?
    private(set) var steps: [Step] = []
    private(set) var index = 0
    /// O4's fields.
    var name = ""
    var familyName = ""
    private(set) var busy = false
    private(set) var note: PasskeyNote?
    /// Who signed in, once the passkey step succeeded.
    private(set) var signedIn: SignedIn?
    /// The slide's direction.
    private(set) var forward = true

    private var api: (any HubAPI)?
    private weak var model: AppModel?
    /// The person said «Продолжить» on the address check, so a retry does not ask again.
    private var confirmed = false
    /// The app connect run behind the sheet: it keeps the approved code while Apple's attestation can be retried.
    private var connect: AppConnectFlow?

    static let nameLimit = 40

    init(origin: HubOrigin, token: HubLink.Token, pastedChangeCount: Int?, model: AppModel) {
        self.origin = origin
        self.token = token
        self.pastedChangeCount = pastedChangeCount
        self.model = model
    }

    nonisolated static func == (lhs: LinkFlow, rhs: LinkFlow) -> Bool { lhs === rhs }
    nonisolated func hash(into hasher: inout Hasher) { hasher.combine(ObjectIdentifier(self)) }

    var step: Step { steps.isEmpty ? .welcome : steps[index] }
    var kind: InviteKind? { info?.kind }
    /// The family's name as the flow shows it.
    var family: String { info?.accountName ?? familyName }

    /// The step's position among the steps with dots (the done step has none).
    var progress: (current: Int, total: Int) { (index + 1, max(steps.count - 1, 1)) }

    var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }
    var trimmedFamily: String { familyName.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Whether the current step's «Далее» may be tapped.
    var canGoOn: Bool {
        switch step {
        case .name: (1...Self.nameLimit).contains(trimmedName.count)
        case .family: (1...Self.nameLimit).contains(trimmedFamily.count)
        default: true
        }
    }

    // MARK: O3

    /// Discovery, then what the link is. Asks first when this iPhone is signed in to the hub (IA §3.1).
    /// - Parameter quiet: a retry of the "hub offline" screen, which stays until there is an answer.
    func start(quiet: Bool = false) async {
        guard let model else { return }
        if !quiet { phase = .checking }
        let verdict: DiscoveryVerdict
        do {
            verdict = try await model.discover(origin)
        } catch let error as HubError {
            phase = .problem(.offline(error))
            return
        } catch {
            phase = .problem(.offline(.unreachable()))
            return
        }
        guard case .ok(let document) = verdict else {
            phase = .problem(LinkProblem(verdict: verdict, origin: origin))
            return
        }
        self.document = document
        let api = model.env.connector.client(for: document, origin: origin, personID: nil)
        self.api = api
        if document.gatekeeper.appConnect {
            // A hub that is not saved here may be any hub a link names: the person confirms its address first.
            if confirmed || model.hubs.contains(where: { $0.origin == origin }) {
                await connectThroughSheet(document: document, api: api)
            } else {
                phase = .confirmHub
            }
            return
        }
        let info: TokenInfo
        do {
            info = try await api.tokenInfo(token: token.value)
        } catch let error as HubError {
            phase = .problem(LinkProblem(error: error))
            if error.code == .notFound { clearPaste() }
            return
        } catch {
            return
        }
        self.info = info
        switch info.kind {
        case .member: steps = [.welcome, .name, .passkey, .done]
        case .owner: steps = info.coOwner ? [.welcome, .name, .passkey, .done] : [.welcome, .name, .family, .passkey, .done]
        case .device, .recovery: steps = [.welcome, .passkey, .done]
        case .setup:
            phase = .problem(.webOnly)
            return
        case .other:
            phase = .problem(.dead(nil))
            return
        }
        name = String(info.name.prefix(Self.nameLimit))
        familyName = String((info.accountName ?? "").prefix(Self.nameLimit))
        index = 0
        if info.kind != .device, let saved = model.hubs.first(where: { $0.origin == origin }),
           await model.hasSession(saved) {
            let goOn = await model.env.presenter.confirm(
                title: String(localized: L.replaceTitle(origin.string, saved.personName)),
                message: String(localized: L.replaceText), action: String(localized: L.replaceAction),
                destructive: false)
            guard goOn else {
                model.closeFlow(self)
                return
            }
            await model.signOut(of: saved)
        }
        phase = .redeem
    }

    /// «Продолжить» on the address check: the sheet opens.
    func confirmHub() async {
        guard let document, let api, phase == .confirmHub, !busy else { return }
        confirmed = true
        busy = true
        defer { busy = false }
        await connectThroughSheet(document: document, api: api)
    }

    /// A hub with app connect: the link opens in the hub's page (`/join#t=…&c=…&s=…`) instead of O4–O6. The page
    /// redeems it and asks to connect the app; the screen that opened the sheet stays behind it.
    private func connectThroughSheet(document: DiscoveryDocument, api: any HubAPI) async {
        guard let model else { return }
        let connect = AppConnectFlow(origin: origin, document: document, api: api, model: model)
        self.connect = connect
        await finish(connect.run(joining: .join(hub: origin, token: token)), model: model)
    }

    /// «Повторить» on the problem screen: Apple's attestation again with the code the page already gave, else the
    /// whole check again.
    func retry() async {
        guard let model, let connect, phase == .problem(.attestFailed) else {
            await start(quiet: true)
            return
        }
        await finish(connect.retryAttestation(), model: model)
    }

    private func finish(_ outcome: AppConnectFlow.Outcome, model: AppModel) {
        switch outcome {
        case .connected:
            clearPaste()
            model.closeFlow(self)
            model.finishRootOnboarding()
        case .dropped:
            model.closeFlow(self)
        case .problem(let problem):
            phase = .problem(problem)
        }
    }

    // MARK: The steps

    func goOn() {
        guard canGoOn, index + 1 < steps.count, steps[index + 1] != .done else { return }
        forward = true
        note = nil
        index += 1
    }

    func goBack() {
        guard index > 0, step != .done else { return }
        forward = false
        note = nil
        index -= 1
    }

    /// The passkey step: `register/begin` → the ceremony (O8) → `register/finish`; then the hub is saved and active.
    func createPasskey() async {
        guard let model, let api, let document, let info, !busy else { return }
        busy = true
        note = nil
        defer { busy = false }
        let isInvite = info.kind == .member || info.kind == .owner
        do {
            let ceremony = try model.makeCeremony(origin: origin, document: document)
            let signedIn = try await SignInCoordinator.register(
                api: api, ceremony: ceremony, token: token.value,
                name: isInvite ? trimmedName : nil,
                accountName: info.kind == .owner && !info.coOwner ? trimmedFamily : nil,
                reason: String(localized: L.registerReason(origin.string)))
            self.signedIn = signedIn
            clearPaste()
            await model.adopt(signedIn, origin: origin, document: document, api: api, showsNotice: false)
            forward = true
            index = steps.count - 1
        } catch let error as PasskeyError {
            switch error {
            case .cancelled:
                note = .cancelled
            case .alreadyRegistered where info.kind == .device:
                await model.env.presenter.alert(title: String(localized: L.samePerson(info.name)), message: nil,
                                                button: nil)
                model.closeFlow(self)
            case .alreadyRegistered:
                note = .exists
            default:
                note = .failed
            }
        } catch let error as HubError {
            switch error.code {
            case .notFound:
                clearPaste()
                phase = .problem(.dead(info.kind))
            case .conflict: note = .exists
            case .invalid: note = .failed
            default: note = .error(error)
            }
        } catch {
            note = .failed
        }
    }

    /// Done: «Открыть сервисы» → the tabs, then the recovery notice (O10) when there is one.
    func finish() async {
        guard let model else { return }
        model.closeFlow(self)
        model.finishRootOnboarding()
        model.tab = .services
        await model.active?.showRecoveryNotice()
    }

    private func clearPaste() {
        guard let count = pastedChangeCount else { return }
        model?.env.pasteboard.clear(ifUnchangedSince: count)
    }

    #if DEBUG
    /// DEBUG screenshots: jumps to a step.
    func debugShow(_ step: Step) async {
        guard steps.contains(step) else { return }
        if step == .done {
            await createPasskey()
        } else {
            index = steps.firstIndex(of: step) ?? 0
        }
    }
    #endif
}

/// O7: sign in to a hub, from O1a (the typed address), O1 «Ваши хабы» (hubs found in the iCloud Keychain), «Другой
/// хаб», or as the signed-out state of the active hub (G5).
///
/// A hub whose key this iPhone holds signs in with Face ID («Войти»). A hub with app connect and no key here signs in
/// through its own page in the system sheet («Войти через сайт хаба»). Any other hub keeps «Войти».
@Observable
@MainActor
final class SignInFlow: Hashable, Identifiable {
    enum Phase: Equatable {
        case checking
        case problem(LinkProblem)
        case ready
    }

    /// The footnote's state (O7's table).
    enum Footnote: Equatable {
        case normal, cancelled, failed, ended, noKey
        /// App connect did not finish (`LinkProblem.startAgain`).
        case startAgain
        /// This iPhone can't prove the app is genuine (`LinkProblem.cannotAttest`).
        case cannotAttest
        /// Apple's attestation service failed: the button says «Повторить» (`retryAttestation()`).
        case attestFailed
        case rateLimited
        case error(HubError)
    }

    let id = UUID()
    let origin: HubOrigin
    /// The active hub when this is its signed-out state.
    let hub: ActiveHub?

    private(set) var phase = Phase.checking
    private(set) var document: DiscoveryDocument?
    private(set) var footnote = Footnote.normal
    private(set) var busy = false
    /// While rate-limited, the button waits until then.
    private(set) var blockedUntil: Date?
    /// This iPhone holds the app's key for the hub (`AppEnvironment.knownHubs`).
    private(set) var hasKey: Bool

    /// The app connect run of «Войти через сайт хаба»: it keeps the approved code while the attestation can be retried.
    private var connect: AppConnectFlow?
    private var api: (any HubAPI)?
    private weak var model: AppModel?

    init(origin: HubOrigin, hub: ActiveHub?, model: AppModel) {
        self.origin = origin
        self.hub = hub
        self.model = model
        hasKey = model.env.knownHubs().contains(origin)
        // The active hub's discovery only when it was read in this run: never the snapshot's (else `start` reads it).
        if let hub, hub.documentVerified, let document = hub.document, let api = hub.api {
            self.document = document
            self.api = api
            phase = .ready
        }
    }

    nonisolated static func == (lhs: SignInFlow, rhs: SignInFlow) -> Bool { lhs === rhs }
    nonisolated func hash(into hasher: inout Hasher) { hasher.combine(ObjectIdentifier(self)) }

    /// O7's title: the hub's name from discovery.
    var title: String? { document?.name }

    /// «Войти через сайт хаба» instead of «Войти»: the hub offers app connect and this iPhone holds no key for it.
    var usesSite: Bool { document?.gatekeeper.appConnect == true && !hasKey }

    /// Discovery, unless the active hub has it.
    /// - Parameter quiet: a retry of the "hub offline" screen, which stays until there is an answer.
    func start(quiet: Bool = false) async {
        guard let model, phase != .ready else { return }
        if !quiet { phase = .checking }
        do {
            let verdict = try await model.discover(origin)
            guard case .ok(let document) = verdict else {
                phase = .problem(LinkProblem(verdict: verdict, origin: origin))
                return
            }
            self.document = document
            let saved = model.hubs.first { $0.origin == origin }
            api = model.env.connector.client(for: document, origin: origin, personID: saved?.personID)
            hasKey = model.env.knownHubs().contains(origin)
            phase = .ready
        } catch let error as HubError {
            phase = .problem(.offline(error))
        } catch {
            phase = .problem(.offline(.unreachable()))
        }
    }

    /// «Войти»: `login/begin` → the ceremony → `login/finish` → `GET /api/me`.
    func signIn() async {
        guard let model, let api, let document, !busy else { return }
        if let blockedUntil, blockedUntil > model.env.now() { return }
        busy = true
        defer { busy = false }
        do {
            let ceremony = try model.makeCeremony(origin: origin, document: document)
            let signedIn = try await SignInCoordinator.signIn(api: api, ceremony: ceremony,
                                                              reason: String(localized: L.signInReason(origin.string)))
            footnote = .normal
            if let hub {
                if signedIn.person.id != hub.saved.personID {
                    // Another person: nothing of the one before stays on this iPhone.
                    await hub.wipeSnapshot()
                    await model.env.connector.forgetSession(hub.saved)
                }
                await hub.signedIn(signedIn, document: document, api: api)
                model.remember(hub.saved)
            } else {
                await model.adopt(signedIn, origin: origin, document: document, api: api, showsNotice: true)
                model.closeAll(containing: self)
            }
        } catch let error as PasskeyError {
            switch error {
            case .cancelled: footnote = .cancelled
            case .noKeyForThisServer, .originMismatch: footnote = .noKey
            default: footnote = .failed
            }
        } catch let error as HubError {
            switch error.code {
            case .invalid, .forbidden, .notFound, .noSession: footnote = .failed
            case .accessEnded: footnote = .ended
            case .rateLimited:
                rateLimited(error.retryAfter)
            case .offline, .unreachable: phase = .problem(.offline(error))
            default: footnote = .error(error)
            }
        } catch {
            footnote = .failed
        }
    }

    /// «Войти через сайт хаба»: app connect on `/connect-app`.
    func connectThroughSite() async {
        guard let model, let api, let document, !busy else { return }
        if let blockedUntil, blockedUntil > model.env.now() { return }
        busy = true
        defer { busy = false }
        let connect = AppConnectFlow(origin: origin, document: document, api: api, model: model)
        self.connect = connect
        await finish(connect.run(), model: model)
    }

    /// «Повторить» after Apple's attestation service failed: the same code, a new key.
    func retryAttestation() async {
        guard let model, let connect, footnote == .attestFailed, !busy else { return }
        busy = true
        defer { busy = false }
        await finish(connect.retryAttestation(), model: model)
    }

    private func finish(_ outcome: AppConnectFlow.Outcome, model: AppModel) {
        switch outcome {
        case .connected:
            footnote = .normal
            hasKey = true
            if hub == nil { model.closeAll(containing: self) }
        case .dropped:
            footnote = .normal
        case .problem(let problem):
            switch problem {
            case .offline: phase = .problem(problem)
            case .rateLimited(let wait): rateLimited(wait)
            case .failed(let error): footnote = .error(error)
            case .cannotAttest: footnote = .cannotAttest
            case .attestFailed: footnote = .attestFailed
            default: footnote = .startAgain
            }
        }
    }

    /// `429`: the button waits `Retry-After` (60 s without one).
    private func rateLimited(_ retryAfter: Int?) {
        guard let model else { return }
        footnote = .rateLimited
        let wait = retryAfter ?? 60
        blockedUntil = model.env.now().addingTimeInterval(TimeInterval(wait))
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(wait))
            if self?.footnote == .rateLimited { self?.footnote = .normal }
        }
    }
}
