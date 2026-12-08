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
    static func fake(hubs: [FakeHub], suite: String = "familyhub.fake", builtInDomains: [String] = ["hub.example.org"],
                     ceremony: any PasskeyCeremony = FakeCeremony(), knownHubs: [HubOrigin] = [],
                     presenter: any Presenter = UIKitPresenter(), biometry: Biometry = .faceID) -> AppEnvironment {
        let defaults = UserDefaults(suiteName: suite) ?? .standard
        defaults.removePersistentDomain(forName: suite)
        let identity = ClientIdentity(version: "0.1.0", model: "iPhone", systemVersion: "26.0")
        return AppEnvironment(
            identity: identity,
            builtInDomains: builtInDomains,
            savedHubs: SavedHubs(defaults: defaults),
            connector: FakeConnector(hubs: Dictionary(uniqueKeysWithValues: hubs.map { ($0.origin, $0) })),
            ceremony: { _, _, _, _ in ceremony },
            knownHubs: { knownHubs },
            pasteboard: FakePasteboard(),
            presenter: presenter,
            biometry: biometry)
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
