import Foundation
import HubKit
import UserNotifications

/// Hubs in memory (FakeHub), for previews, tests, the `-fakeHub` launch and the demo. A hub it does not hold does not
/// answer. This file is compiled into Release too, for the demo (ios/README.md, "The demo"): only `AppEnvironment.fake`,
/// which the DEBUG launch arguments use, is DEBUG only.
struct FakeConnector: HubConnector {
    let hubs: [HubOrigin: FakeHub]

    func discover(_ origin: HubOrigin) async throws -> DiscoveryVerdict {
        guard let hub = hubs[origin] else { throw HubError.unreachable() }
        return Discovery.verdict(for: try await hub.discovery(), linkOrigin: origin)
    }

    func client(for document: DiscoveryDocument, origin: HubOrigin, personID: String?) -> any HubAPI {
        guard let hub = hubs[origin] else { preconditionFailure("no fake hub at \(origin)") }
        return hub
    }

    func hasSession(_ hub: SavedHub) async -> Bool {
        await hubs[hub.origin]?.currentSession()?.personID == hub.personID
    }

    func forgetSession(_ hub: SavedHub) async {
        guard let fake = hubs[hub.origin], await fake.currentSession()?.personID == hub.personID else { return }
        await fake.forgetSession()
    }
}

#if DEBUG
extension AppEnvironment {
    /// An environment of fake hubs: saved hubs in their own defaults suite (emptied first), every ceremony answered by
    /// `ceremony` (a `FakeCeremony` unless a test passes the app authenticator's), nothing touching the Keychain.
    /// `snapshots` keeps the hubs' snapshots (none by default); `keepsSavedHubs` keeps the suite's saved hubs from the
    /// last run (the `-fakeHub` launch, so a second launch starts as a real one does).
    static func fake(hubs: [FakeHub], suite: String = "familyhub.fake",
                     ceremony: any PasskeyCeremony = FakeCeremony(), knownHubs: [HubOrigin] = [],
                     webSheet: (any WebSheet)? = nil, attester: any AppAttester = FakeAppAttester(),
                     presenter: any Presenter = UIKitPresenter(), biometry: Biometry = .faceID,
                     pushSystem: (any PushSystem)? = nil, snapshots: SnapshotStore? = nil,
                     keepsSavedHubs: Bool = false) -> AppEnvironment {
        let defaults = UserDefaults(suiteName: suite) ?? .standard
        let kept = keepsSavedHubs ? defaults.data(forKey: SavedHubs.key) : nil
        defaults.removePersistentDomain(forName: suite)
        if let kept { defaults.set(kept, forKey: SavedHubs.key) }
        let identity = ClientIdentity(version: "0.1.0", model: "iPhone", systemVersion: "26.0")
        return AppEnvironment(
            identity: identity,
            savedHubs: SavedHubs(defaults: defaults),
            connector: FakeConnector(hubs: Dictionary(uniqueKeysWithValues: hubs.map { ($0.origin, $0) })),
            ceremony: { _, _, _ in ceremony },
            webSheet: webSheet ?? FakeWebSheet(hubs: hubs),
            attester: attester,
            knownHubs: { knownHubs },
            pasteboard: FakePasteboard(),
            presenter: presenter,
            biometry: biometry,
            push: PushParts(system: pushSystem ?? FakePushSystem(), store: InMemoryPushKeyStore(),
                            publicAPI: FakePublicAPI(hubs: hubs), speaker: FakeSpeaker(), environment: .sandbox,
                            defaults: defaults, openURL: { _ in },
                            // Software keys behind a Face ID that always says yes, nothing in the Keychain.
                            keyring: DeviceKeyring(store: InMemoryDeviceKeyStore(),
                                                   provider: SoftwareDeviceKeyProvider(verifier: ApprovingVerifier())),
                            pins: InMemoryReceiverPinStore()),
            snapshots: snapshots)
    }
}
#endif

/// The system's side of pushes on fake hubs: made-up tokens once started, the permission as set (or the real one,
/// for the `-fakeHub` launch on a simulator), and the calls the coordinator reported.
@MainActor
final class FakePushSystem: PushSystem {
    weak var coordinator: CallCoordinator?
    var onTokens: (@MainActor () -> Void)?
    var voipToken: Data? { didSet { if voipToken != oldValue { onTokens?() } } }
    var alertToken: Data? { didSet { if alertToken != oldValue { onTokens?() } } }
    /// What `permission()` answers, and what the prompt turns into.
    var permissionState: PushPermission
    /// The prompt answers yes.
    var grants: Bool
    /// The permission is the system's own (the `-fakeHub` launch): its prompt and its answer.
    let usesSystemPermission: Bool
    private(set) var started = 0
    private(set) var prompts = 0
    /// Every call reported, and how each ended.
    private(set) var reported: [(uuid: UUID, caller: String, handle: String)] = []
    private(set) var ended: [UUID: CallEnd] = [:]
    /// The error the next report gets (the system refused the call).
    var refuseNext: (any Error)?

    init(permission: PushPermission = .notDetermined, grants: Bool = true, usesSystemPermission: Bool = false) {
        permissionState = permission
        self.grants = grants
        self.usesSystemPermission = usesSystemPermission
    }

    func start() {
        started += 1
        if voipToken == nil { voipToken = Data(repeating: 0xA7, count: 32) }
        if alertToken == nil { alertToken = Data(repeating: 0xB3, count: 32) }
    }

    func permission() async -> PushPermission {
        guard usesSystemPermission else { return permissionState }
        return PushPermission(await UNUserNotificationCenter.current().notificationSettings().authorizationStatus)
    }

    func requestPermission() async -> Bool {
        prompts += 1
        if usesSystemPermission {
            return (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]))
                ?? false
        }
        permissionState = grants ? .allowed : .denied
        return grants
    }

    func reportIncoming(_ call: UUID, caller: String, handle: String,
                        completion: @escaping @MainActor ((any Error)?) -> Void) {
        reported.append((call, caller, handle))
        let error = refuseNext
        refuseNext = nil
        Task { @MainActor in completion(error) }
    }

    func reportEnded(_ call: UUID, reason: CallEnd) {
        ended[call] = reason
    }
}

/// A speaker that says nothing and remembers what it was asked to say; `speaking` holds each text for that long.
@MainActor
final class FakeSpeaker: CallSpeaker {
    private(set) var spoken: [String] = []
    private(set) var prepared = 0
    private(set) var stopped = 0
    var speaking: Duration = .zero

    func prepare() { prepared += 1 }

    func speak(_ text: String) async {
        spoken.append(text)
        if speaking > .zero { try? await Task.sleep(for: speaking) }
    }

    func stop() { stopped += 1 }
}

/// The public notify API of several fake hubs: each call goes to the hub of its device entry or call.
struct FakePublicAPI: PushPublicAPI {
    let hubs: [HubOrigin: FakeHub]

    init(hubs: [FakeHub]) {
        self.hubs = Dictionary(uniqueKeysWithValues: hubs.map { ($0.origin, $0) })
    }

    private func hub(_ origin: HubOrigin) throws -> FakeHub {
        guard let hub = hubs[origin] else { throw HubError.unreachable() }
        return hub
    }

    func updateTokens(_ entry: PushDeviceEntry, voipToken: String?, alertToken: String?) async throws {
        try await hub(entry.origin).updateTokens(entry, voipToken: voipToken, alertToken: alertToken)
    }

    func deleteDevice(_ entry: PushDeviceEntry) async throws {
        try await hub(entry.origin).deleteDevice(entry)
    }

    func callState(_ call: PushCall) async throws -> CallState { try await hub(call.origin).callState(call) }

    func answer(_ call: PushCall) async throws { try await hub(call.origin).answer(call) }

    func decline(_ call: PushCall) async throws { try await hub(call.origin).decline(call) }

    func confirmation(_ ref: PushConfirmRef) async throws -> ConfirmDocument {
        try await hub(ref.origin).confirmation(ref)
    }

    func answerConfirmation(_ ref: PushConfirmRef, _ body: ConfirmAnswerBody) async throws {
        try await hub(ref.origin).answerConfirmation(ref, body)
    }
}

/// The hub's page in the sheet, played by FakeHub: by default the person approves at once (the grant is issued on the
/// fake hub of the URL's origin for the challenge in its fragment, and the callback names that hub as its issuer, as
/// the real page does), or the sheet answers as `behavior` says. Records every URL it opened.
@MainActor
final class FakeWebSheet: WebSheet {
    enum Behavior {
        /// The page approves: `<scheme>://connect?code=…&state=<s>&iss=<origin>`.
        case approve
        /// «Отмена» on the page: `<scheme>://connect?error=cancelled&state=<s>&iss=<origin>`.
        case cancel
        /// The person closes the sheet.
        case close
        /// The callback is this URL, whatever the attempt's state.
        case answer(URL)
        /// The sheet was bounced to another hub's page, which the person approved there: a real code of that hub, and
        /// that hub as the issuer (the mix-up).
        case bounce(to: HubOrigin)
        /// The page approves with this `iss` text, written into the callback as it is (already percent-encoded);
        /// nil leaves `iss` out, and `iss` may be repeated in the text.
        case approveWithIssuer(String?)
        /// A device link's /join page (the browser-key step): the person saves a passkey in Passwords on that hub and
        /// taps «Open in the app», which ends the sheet with `<scheme>://open?hub=<origin>&kind=connect`.
        case savesPasskey
    }

    private let hubs: [HubOrigin: FakeHub]
    var behavior: Behavior
    private(set) var opened: [URL] = []

    init(hubs: [FakeHub], behavior: Behavior = .approve) {
        self.hubs = Dictionary(uniqueKeysWithValues: hubs.map { ($0.origin, $0) })
        self.behavior = behavior
    }

    func open(_ url: URL, callbackScheme: String) async throws(WebSheetError) -> URL {
        opened.append(url)
        let fragment = Dictionary((url.fragment ?? "").split(separator: "&").compactMap { pair -> (String, String)? in
            let parts = pair.split(separator: "=", maxSplits: 1).map(String.init)
            return parts.count == 2 ? (parts[0], parts[1]) : nil
        }, uniquingKeysWith: { first, _ in first })
        let state = fragment["s"] ?? ""
        let challenge = fragment["c"] ?? ""
        let opened = url.host().flatMap { HubOrigin("https://\($0)" + (url.port.map { ":\($0)" } ?? "")) }
        func approved(by origin: HubOrigin?) async throws(WebSheetError) -> (FakeHub, String) {
            guard let origin, let hub = hubs[origin], let code = try? await hub.issueAppConnectGrant(challenge: challenge)
            else { throw .unavailable }
            return (hub, code)
        }
        switch behavior {
        case .close:
            throw .closed
        case .answer(let answer):
            return answer
        case .cancel:
            guard let hub = opened.flatMap({ hubs[$0] }) else { throw .unavailable }
            return hub.appConnectCallback(scheme: callbackScheme, state: state, code: nil)
        case .approve:
            let (hub, code) = try await approved(by: opened)
            return hub.appConnectCallback(scheme: callbackScheme, state: state, code: code)
        case .bounce(let target):
            let (hub, code) = try await approved(by: target)
            return hub.appConnectCallback(scheme: callbackScheme, state: state, code: code)
        case .savesPasskey:
            guard let hub = opened.flatMap({ hubs[$0] }) else { throw .unavailable }
            _ = try? await hub.passkeyFinish(credential: Data(), name: "Passwords")
            let origin = hub.origin.string.addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? ""
            guard let url = URL(string: "\(callbackScheme)://open?hub=\(origin)&kind=connect") else { throw .unavailable }
            return url
        case .approveWithIssuer(let issuer):
            let (_, code) = try await approved(by: opened)
            let text = "\(callbackScheme)://connect?code=\(code)&state=\(state)" + (issuer.map { "&iss=\($0)" } ?? "")
            guard let url = URL(string: text) else { throw .unavailable }
            return url
        }
    }
}

/// A clipboard that only counts.
@MainActor
final class FakePasteboard: PasteboardAccess {
    var changeCount = 1
    private(set) var cleared = 0

    func clear(ifUnchangedSince changeCount: Int) {
        guard changeCount == self.changeCount else { return }
        cleared += 1
        self.changeCount += 1
    }
}

extension AppModel {
    /// Saves a fake hub's signed-in person as a saved hub (the hub's family name, its person), for previews and the
    /// `-fakeHub` launch. Nothing when the hub has no viewer.
    func seedFake(_ hub: FakeHub, at date: Date = Date()) async {
        guard let session = await hub.currentSession(), let me = try? await hub.me() else { return }
        env.savedHubs.save(SavedHub(origin: hub.origin, name: me.account.name, personID: session.personID,
                                    personName: me.person.name, lastUsedAt: date))
        reloadHubs()
    }

    /// After seeding: the first saved hub is the active one, and the root onboarding goes. An active hub that is already
    /// that hub and person (kept from the last `-fakeHub` launch) stays, so it starts once.
    func restartFromSavedHubs() {
        reloadHubs()
        guard let first = hubs.first else { return }
        if let active, active.origin == first.origin, active.saved.personID == first.personID, active.state == .starting {
            replaceActive(with: active)
            return
        }
        replaceActive(with: ActiveHub(saved: first, model: self))
    }
}
