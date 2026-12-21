import AuthenticationServices
import Foundation
import HubKit
import LocalAuthentication
import Security
import UIKit

/// Where hubs are reached: discovery and the client of a hub. `LiveConnector` talks HTTPS; previews, tests and the
/// `-fakeHub` launch use `FakeConnector` (FakeHub in memory).
protocol HubConnector: Sendable {
    /// Discovery for a hub reached through `origin`, and the app's verdict on it. Throws `HubError` (`offline`,
    /// `unreachable`) when no answer came.
    func discover(_ origin: HubOrigin) async throws -> DiscoveryVerdict
    /// The client of a hub whose discovery passed. `personID` picks the session saved for that person.
    func client(for document: DiscoveryDocument, origin: HubOrigin, personID: String?) -> any HubAPI
    /// Whether a saved hub's person has a session on this device.
    func hasSession(_ hub: SavedHub) async -> Bool
    /// Deletes the session of a saved hub's person on this device (the hub is not asked).
    func forgetSession(_ hub: SavedHub) async
}

/// The real hubs, over HTTPS, with the sessions in the Keychain.
struct LiveConnector: HubConnector {
    let identity: ClientIdentity
    let sessions: any SessionStore

    func discover(_ origin: HubOrigin) async throws -> DiscoveryVerdict {
        try await Discovery.check(linkOrigin: origin, identity: identity)
    }

    func client(for document: DiscoveryDocument, origin: HubOrigin, personID: String?) -> any HubAPI {
        HubClient(origin: origin, csrfHeader: document.gatekeeper.csrfHeader, identity: identity, store: sessions,
                  personID: personID)
    }

    func hasSession(_ hub: SavedHub) async -> Bool {
        ((try? sessions.session(origin: hub.origin, personID: hub.personID)) ?? nil) != nil
    }

    func forgetSession(_ hub: SavedHub) async {
        try? sessions.delete(origin: hub.origin, personID: hub.personID)
    }
}

/// The kind of biometry the device offers, for the words of the passkey step and the sign-in screen.
enum Biometry: Sendable {
    case faceID, touchID, none

    /// What this device has enrolled (`none` without biometrics: the passcode alone).
    static var current: Biometry {
        let context = LAContext()
        guard context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil) else { return .none }
        switch context.biometryType {
        case .faceID: return .faceID
        case .touchID: return .touchID
        default: return .none
        }
    }

    /// The SF Symbol of the passkey button and glyph.
    var symbol: String {
        switch self {
        case .faceID: "faceid"
        case .touchID: "touchid"
        case .none: "key.fill"
        }
    }
}

/// The clipboard, as far as the app touches it: it never reads it (the system `PasteButton` hands a paste over), it
/// only clears the item it pasted, and only while the clipboard still holds it.
@MainActor
protocol PasteboardAccess {
    /// The system's change count: the same number means the same content.
    var changeCount: Int { get }
    /// Empties the clipboard if its change count is still `changeCount`.
    func clear(ifUnchangedSince changeCount: Int)
}

struct SystemPasteboard: PasteboardAccess {
    var changeCount: Int { UIPasteboard.general.changeCount }

    func clear(ifUnchangedSince changeCount: Int) {
        guard UIPasteboard.general.changeCount == changeCount else { return }
        UIPasteboard.general.items = []
    }
}

/// Everything the app takes from the outside world, so previews, tests and the `-fakeHub` launch swap it.
@MainActor
struct AppEnvironment {
    /// The User-Agent's parts.
    var identity: ClientIdentity
    /// The app's own URL scheme, without `://`: `familyhub://open` links and the hub page's `connect` callback.
    var appScheme = "familyhub"
    /// The hub switcher's records.
    var savedHubs: SavedHubs
    var connector: any HubConnector
    /// The ceremony for a hub: the app's own key for it (every hub signs in that way).
    var ceremony: (_ origin: HubOrigin, _ document: DiscoveryDocument,
                   _ chooser: @escaping AccountChooser) throws(PasskeyError) -> any PasskeyCeremony
    /// The system sheet that shows a hub's own page for app connect (`ASWebAuthenticationSession`).
    var webSheet: any WebSheet
    /// Apple's App Attest, which proves to a hub with `app_attest` that this is a genuine copy of the app.
    var attester: any AppAttester
    /// The hubs whose app keys the iCloud Keychain holds (O1 «Ваши хабы»).
    var knownHubs: () -> [HubOrigin]
    var pasteboard: any PasteboardAccess
    /// Alerts and questions over whatever is on screen.
    var presenter: any Presenter
    var biometry: Biometry
    var now: () -> Date = { Date() }
    /// Deletes the app's own sign-in keys for a hub from the Keychain (F6 removing the app's key, F13 after «Удалить
    /// всё»); a no-op where there are none to forget.
    var forgetKeys: @MainActor (_ origin: HubOrigin, _ document: DiscoveryDocument?) -> Void = { _, _ in }
    /// What the system says about the network (G2). Fakes and tests drive it by hand.
    var network = NetworkMonitor()
    /// Pushes and calls: the system's side, the device entries, the hubs' public notify API.
    var push: PushParts
    /// The last good answers of every hub and person on this iPhone (`ActiveHub.snapshot`); nil keeps none.
    var snapshots: SnapshotStore?

    /// The real thing: HTTPS, the Keychain, the app's keys, Face ID and the system's web sheet.
    static func live() -> AppEnvironment {
        let identity = AppIdentity.current
        let sessions = KeychainSessionStore()
        return AppEnvironment(
            identity: identity,
            savedHubs: SavedHubs(),
            connector: LiveConnector(identity: identity, sessions: sessions),
            ceremony: { _, document, chooser throws(PasskeyError) in
                let authenticator = AppAuthenticator(relyingParty: try .init(discovery: document),
                                                     store: KeychainAppKeyStore(), verifier: DeviceOwnerVerifier())
                return AppKeyCeremony(authenticator: authenticator, chooser: chooser)
            },
            webSheet: SystemWebSheet(),
            attester: LiveAppAttester(),
            // The hubs the iCloud Keychain holds keys for, newest first (no Face ID: the store is only read).
            knownHubs: {
                var seen = Set<HubOrigin>()
                let keys = (try? AppAuthenticator.allKeys(in: KeychainAppKeyStore())) ?? []
                return keys.map(\.origin).filter { seen.insert($0).inserted }
            },
            pasteboard: SystemPasteboard(),
            presenter: UIKitPresenter(),
            biometry: .current,
            forgetKeys: { origin, document in
                guard let document, let party = try? AppAuthenticator.RelyingParty(discovery: document),
                      party.origin == origin else { return }
                try? AppAuthenticator(relyingParty: party, store: KeychainAppKeyStore()).forgetKeys()
            },
            network: .live(),
            push: PushParts(system: CallKitSystem.shared, store: PushConfig.keyStore(),
                            publicAPI: PublicNotifyClient(identity: identity), speaker: SystemSpeaker(),
                            environment: .current, defaults: .standard,
                            openURL: { UIApplication.shared.open($0) },
                            // The Secure Enclave; a DEBUG build on a simulator (which has none) uses software keys.
                            keyring: DeviceKeyring(store: KeychainDeviceKeyStore(),
                                                   provider: DeviceKeyProviders.platform(verifier: DeviceOwnerVerifier())),
                            pins: KeychainReceiverPinStore(), formSeals: KeychainFormSealPinStore(),
                            formPins: KeychainFormSealPinStore(service: KeychainFormSealPinStore.pinsService),
                            formMasks: KeychainFormSealPinStore(service: KeychainFormSealPinStore.masksService),
                            watchChannel: WatchSessionChannel.shared, seenTaps: PushConfig.seenStore(.taps),
                            seenCalls: PushConfig.seenStore(.calls)),
            snapshots: SnapshotStore.defaultDirectory().flatMap { directory in
                SnapshotSalt.live().map { SnapshotStore(directory: directory, salt: $0) }
            })
    }
}

/// What the app says about itself in its User-Agent.
enum AppIdentity {
    @MainActor static var current: ClientIdentity {
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        return ClientIdentity(version: version, model: "iPhone", systemVersion: UIDevice.current.systemVersion)
    }
}

/// The system sheet app connect opens a hub's page in (APPCONNECT.md §1): it shows the page, and answers the callback
/// URL the page sends to the app's scheme. Faked in tests and on fake hubs.
@MainActor
protocol WebSheet {
    /// Opens `url` and waits for the page to call `<callbackScheme>://…`.
    /// - Returns: the callback URL.
    /// - Throws: `WebSheetError.closed` when the person closed the sheet; `.unavailable` when it could not be shown.
    func open(_ url: URL, callbackScheme: String) async throws(WebSheetError) -> URL
}

enum WebSheetError: Error, Equatable {
    /// The person closed the sheet (its Cancel button, or a swipe).
    case closed
    /// The system could not show the sheet.
    case unavailable
}

/// `ASWebAuthenticationSession`, not ephemeral: it shares Safari's cookies, so a person signed in to the hub in Safari
/// is signed in on the page too (after the system's one "wants to use … to sign in" alert).
@MainActor
final class SystemWebSheet: NSObject, WebSheet, ASWebAuthenticationPresentationContextProviding {
    /// The session on screen: kept alive until its callback.
    private var session: ASWebAuthenticationSession?

    func open(_ url: URL, callbackScheme: String) async throws(WebSheetError) -> URL {
        let result: Result<URL, WebSheetError> = await withCheckedContinuation { continuation in
            let session = ASWebAuthenticationSession(url: url, callback: .customScheme(callbackScheme)) { url, error in
                if let url {
                    continuation.resume(returning: .success(url))
                } else if (error as? ASWebAuthenticationSessionError)?.code == .canceledLogin {
                    continuation.resume(returning: .failure(.closed))
                } else {
                    continuation.resume(returning: .failure(.unavailable))
                }
            }
            session.prefersEphemeralWebBrowserSession = false
            session.presentationContextProvider = self
            self.session = session
            if !session.start() {
                self.session = nil
                continuation.resume(returning: .failure(.unavailable))
            }
        }
        session = nil
        return try result.get()
    }

    /// The key window the sheet is shown over.
    nonisolated func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            let windows = scenes.flatMap(\.windows)
            if let window = windows.first(where: \.isKeyWindow) ?? windows.first { return window }
            guard let scene = scenes.first else { preconditionFailure("no window scene to show the sheet over") }
            return ASPresentationAnchor(windowScene: scene)
        }
    }
}

/// The install's own random salt of the snapshots' file names (`SnapshotStore`): a generic password in the app's own
/// Keychain group, this device only, readable while unlocked, made once.
enum SnapshotSalt {
    static let service = "com.devxpro.familyhub.snapshot-salt"

    /// The salt; nil when the Keychain can't be read now (the device is locked): the app then keeps no snapshot this
    /// run, and never makes a second salt over the first.
    static func live() -> Data? {
        let base: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: "salt",
            kSecUseDataProtectionKeychain as String: true,
        ]
        var query = base
        query[kSecReturnData as String] = true
        var found: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &found)
        if status == errSecSuccess, let data = found as? Data, data.count == SnapshotStore.saltBytes { return data }
        guard status == errSecItemNotFound else { return nil }
        let salt = SnapshotStore.makeSalt()
        var add = base
        add[kSecValueData as String] = salt
        add[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        add[kSecAttrSynchronizable as String] = false
        return SecItemAdd(add as CFDictionary, nil) == errSecSuccess ? salt : nil
    }
}
