import Foundation
import HubKit
import Observation

/// F5–F7's logic: the person's passkeys, adding one, the device links (a one-time link that adds a key for another
/// device) and the pending ones.
@Observable
@MainActor
final class PasskeysModel {
    /// The app is the one that asks for Face ID: how a passkey is added and what happens to the key the app keeps.
    let hub: ActiveHub
    private let makeCeremony: @MainActor () throws(PasskeyError) -> any PasskeyCeremony
    private let forgetKeys: @MainActor () -> Void

    private(set) var passkeys: [Passkey]?
    private(set) var deviceLinks: [DeviceLink] = []
    private(set) var error: (any Error)?
    /// A failure of the ceremony in the person's words (not a hub error): «На этом устройстве уже есть ключ.»
    var message: LocalizedStringResource?
    /// A failure of the screen's first read, shown in place of the list.
    private(set) var loadError: (any Error)?
    private(set) var adding = false

    /// - Parameters:
    ///   - makeCeremony: the Face ID step for this hub (`AppModel.makeCeremony`).
    ///   - forgetKeys: deletes the app's own keys for this hub from the Keychain.
    init(hub: ActiveHub, makeCeremony: @escaping @MainActor () throws(PasskeyError) -> any PasskeyCeremony,
         forgetKeys: @escaping @MainActor () -> Void) {
        self.hub = hub
        self.makeCeremony = makeCeremony
        self.forgetKeys = forgetKeys
        // The hub's snapshot first, read again by `load`.
        passkeys = hub.snapshot?.passkeys
        deviceLinks = hub.snapshot?.deviceLinks ?? []
    }

    /// The hub offers «Подключить устройство».
    var offersDeviceLinks: Bool { hub.document?.gatekeeper.deviceLinks ?? false }

    func load() async {
        do {
            let fresh = try await hub.call { try await $0.passkeys() }
            if fresh != passkeys { passkeys = fresh }
            loadError = nil
            keep()
        } catch is CancellationError {
        } catch {
            if passkeys == nil { loadError = error }
        }
        guard offersDeviceLinks else { return }
        if let links = try? await hub.call({ try await $0.deviceLinks() }) {
            if links != deviceLinks { deviceLinks = links }
            keep()
        }
    }

    /// The lists as they are now, into the hub's snapshot.
    private func keep() {
        let passkeys = passkeys
        let links = deviceLinks
        hub.keep {
            $0.passkeys = passkeys
            $0.deviceLinks = links
        }
    }

    func clearError() { error = nil }

    // MARK: Adding

    /// «Добавить ключ входа»: step-up → `begin` → Face ID (or the system sheet) → `finish` (a step-up again if the
    /// window ran out). Cancelling Face ID says nothing; a key this device already holds says `passkeys.exists`.
    /// Returns true when a passkey was added.
    func add() async -> Bool {
        adding = true
        error = nil
        message = nil
        defer { adding = false }
        do {
            let options = try await hub.call(stepUp: L.Family.stepUpPasskeyAdd) { try await $0.passkeyBegin() }
            let ceremony = try makeCeremony()
            let result = try await ceremony.register(options: options,
                                                     reason: String(localized: L.registerReason(hub.origin.string)))
            do {
                _ = try await hub.call(stepUp: L.Family.stepUpPasskeyAdd) {
                    try await $0.passkeyFinish(credential: result.credential, name: nil)
                }
                ceremony.settle(result, accepted: true)
            } catch let error as HubError {
                if SignInCoordinator.isRefusal(error) { ceremony.settle(result, accepted: false) }
                throw error
            }
            await load()
            return true
        } catch is CancellationError {
        } catch let error as PasskeyError {
            switch error {
            case .cancelled: break
            case .alreadyRegistered: message = L.Family.passkeyExists
            default: message = L.stepUpFailed
            }
        } catch {
            self.error = error
        }
        return false
    }

    // MARK: One passkey

    /// Renames a passkey (a step-up is not asked).
    func rename(_ passkey: Passkey, to name: String) async throws {
        let renamed = try await hub.call { try await $0.renamePasskey(id: passkey.id, name: name) }
        if let index = passkeys?.firstIndex(where: { $0.id == passkey.id }) { passkeys?[index] = renamed }
        keep()
    }

    /// Removes a passkey (step-up). The hub ends every other session and answers this one's new token, which HubKit
    /// stores. Removing the key the app itself keeps also deletes it from this iPhone's Keychain.
    func remove(_ passkey: Passkey) async throws {
        try await hub.call(stepUp: L.Family.stepUpPasskeyRemove) { try await $0.deletePasskey(id: passkey.id) }
        if passkey.app != nil { forgetKeys() }
        passkeys?.removeAll { $0.id == passkey.id }
        keep()
        await load()
    }

    // MARK: Device links

    /// Withdraws a waiting device link; true once it is gone (`404`: it was used or expired meanwhile, gone too). Any
    /// other failure is shown (`error`) and the link stays. Either way the list is read again, so it shows what the
    /// hub has.
    @discardableResult
    func revoke(_ link: DeviceLink) async -> Bool {
        var gone = true
        do {
            try await hub.call { try await $0.deleteDeviceLink(id: link.id) }
        } catch is CancellationError {
            return false
        } catch let error as HubError where error.code == .notFound {
            // used or expired meanwhile
        } catch {
            self.error = error
            gone = false
        }
        if gone { deviceLinks.removeAll { $0.id == link.id } }
        if let links = try? await hub.call({ try await $0.deviceLinks() }) { deviceLinks = links }
        keep()
        return gone
    }
}
