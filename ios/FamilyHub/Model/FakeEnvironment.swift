#if DEBUG
import Foundation
import HubKit

/// Hubs in memory (FakeHub), for previews, tests and the `-fakeHub` launch. A hub it does not hold does not answer.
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

extension AppEnvironment {
    /// An environment of fake hubs: saved hubs in their own defaults suite (emptied first), every ceremony answered by
    /// `ceremony` (a `FakeCeremony` unless a test passes the app authenticator's), nothing touching the Keychain.
    static func fake(hubs: [FakeHub], suite: String = "familyhub.fake",
                     ceremony: any PasskeyCeremony = FakeCeremony(), knownHubs: [HubOrigin] = [],
                     webSheet: (any WebSheet)? = nil, attester: any AppAttester = FakeAppAttester(),
                     presenter: any Presenter = UIKitPresenter(), biometry: Biometry = .faceID) -> AppEnvironment {
        let defaults = UserDefaults(suiteName: suite) ?? .standard
        defaults.removePersistentDomain(forName: suite)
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
            biometry: biometry)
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

    /// After seeding: the first saved hub is the active one, and the root onboarding goes.
    func restartFromSavedHubs() {
        reloadHubs()
        guard let first = hubs.first else { return }
        replaceActive(with: ActiveHub(saved: first, model: self))
    }
}
#endif
