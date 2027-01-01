import Foundation
import HubKit
@testable import FamilyHub

/// The hubs the tests use. Every hub signs in with the app's own key; nothing is built into the app.
enum TestOrigins {
    static let main = HubOrigin("https://hub.example.org")!
    static let other = HubOrigin("https://family.example.com")!
    static let second = HubOrigin("https://demo.example.net")!
}

/// A device owner who always says yes.
struct PassingVerifier: UserVerifier {
    func verifyUser(reason: String) async throws(PasskeyError) {}
}

/// Serves FakeHubs, or a `ScriptedHub` in front of one, as the app's connector.
struct TestConnector: HubConnector {
    let fakes: [HubOrigin: FakeHub]
    let scripted: [HubOrigin: ScriptedHub]

    func discover(_ origin: HubOrigin) async throws -> DiscoveryVerdict {
        guard let hub = fakes[origin] else { throw HubError.unreachable() }
        return Discovery.verdict(for: try await hub.discovery(), linkOrigin: origin)
    }

    func client(for document: DiscoveryDocument, origin: HubOrigin, personID: String?) -> any HubAPI {
        if let scripted = scripted[origin] { return scripted }
        return fakes[origin]!
    }

    func hasSession(_ hub: SavedHub) async -> Bool {
        await fakes[hub.origin]?.currentSession()?.personID == hub.personID
    }

    /// That person's only: somebody else may be signed in by now.
    func forgetSession(_ hub: SavedHub) async {
        guard await hasSession(hub) else { return }
        await fakes[hub.origin]?.forgetSession()
    }
}

/// A model on fake hubs, for one test.
@MainActor
struct TestApp {
    let model: AppModel
    let ceremony: FakeCeremony
    let presenter: RecordingPresenter
    let pasteboard: FakePasteboard

    /// - Parameters:
    ///   - hubs: the fake hubs; their signed-in people become saved hubs when `seeded`.
    ///   - scripted: a scripted client in front of a fake hub, by origin.
    ///   - knownHubs: the hubs whose app keys this iPhone holds.
    ///   - webSheet: the hub's page in the sheet (a `FakeWebSheet` that approves, by default).
    ///   - attester: App Attest (a `FakeAppAttester` that works, by default).
    ///   - snapshots: where the hubs' snapshots are kept (none by default).
    ///   - settles: whether to wait for what the app reads ahead after its launch, so that a test counts from a quiet hub.
    ///     Off for a test that holds the hub's answers from the start.
    static func make(_ hubs: [FakeHub], scripted: [ScriptedHub] = [], seeded: Bool = true,
                     ceremony: (any PasskeyCeremony)? = nil, knownHubs: [HubOrigin] = [],
                     webSheet: (any WebSheet)? = nil, attester: any AppAttester = FakeAppAttester(),
                     snapshots: SnapshotStore? = nil, settles: Bool = true) async -> TestApp {
        let fake = FakeCeremony()
        let presenter = RecordingPresenter()
        var env = AppEnvironment.fake(hubs: hubs, suite: "familyhub.tests.\(UUID().uuidString)",
                                      ceremony: ceremony ?? fake, knownHubs: knownHubs, webSheet: webSheet,
                                      attester: attester,
                                      presenter: presenter, snapshots: snapshots)
        env.connector = TestConnector(fakes: Dictionary(uniqueKeysWithValues: hubs.map { ($0.origin, $0) }),
                                      scripted: Dictionary(uniqueKeysWithValues: scripted.map { ($0.base.origin, $0) }))
        let pasteboard = FakePasteboard()
        env.pasteboard = pasteboard
        let model = AppModel(env: env)
        if seeded {
            for (i, hub) in hubs.enumerated().reversed() {
                await model.seedFake(hub, at: Date(timeIntervalSinceNow: -Double(i) * 60))
            }
            model.restartFromSavedHubs()
            await model.start()
            if settles { await model.active?.ahead?.value }
        }
        return TestApp(model: model, ceremony: fake, presenter: presenter, pasteboard: pasteboard)
    }
}

extension TestApp {
    /// Waits until what the app reads ahead after a launch is here, and lets `scripted` count from then on.
    func settle(_ scripted: ScriptedHub? = nil) async {
        await model.active?.readAhead()
        await scripted?.forgetCalls()
    }
}

extension FakeHub {
    /// A one-time link made on this hub by its signed-in owner (who is then signed out), as its URL.
    func makeLink(_ kind: InviteKind) async throws -> String {
        let url: String
        switch kind {
        case .member: url = try await createInvite(InviteRequest(name: "Carlos")).url
        case .owner: url = try await createAdminAccount(name: "Rivera", ownerName: "Dana").invite.url
        case .device: url = try await createDeviceLink().url
        case .recovery: url = try await createMemberRecovery(personID: "per_bob").url
        default: url = "\(origin.string)/join#t=\(String(repeating: "A", count: 43))"
        }
        forgetSession()
        return url
    }
}

/// WebAuthn options the tests write themselves, so the person (the user handle) stays the same across ceremonies.
enum TestOptions {
    static func creation(rpID: String, userID: Data = Data("per_alice".utf8), name: String = "Alice") -> WebAuthnOptions {
        let object: [String: Any] = [
            "rp": ["name": "Family Hub", "id": rpID],
            "user": ["id": userID.base64URLEncoded, "name": name, "displayName": name],
            "challenge": Data(repeating: 7, count: 32).base64URLEncoded,
            "pubKeyCredParams": [["type": "public-key", "alg": -7]],
            "authenticatorSelection": ["residentKey": "required", "userVerification": "required"],
            "attestation": "none",
        ]
        return WebAuthnOptions(json: try! JSONSerialization.data(withJSONObject: object))
    }
}

extension Data {
    var base64URLEncoded: String {
        base64EncodedString().replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}
