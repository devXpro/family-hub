import Foundation
import HubKit
import Observation

// The tunnel card's state and writes (DESIGN.md §8.12) for one scope: the family owner's «Интернет семьи» or the
// superadmin's «Туннель хаба». Every write answers the whole state, which replaces the view's. Upload, removal, a
// broken family tunnel's removal and opening a module's home network ask for the step-up (`ActiveHub.call(stepUp:)`
// runs the Face ID step when the hub answers `step_up_required` and sends the request again).

@Observable
@MainActor
final class TunnelModel {
    let scope: TunnelScope
    private let hub: ActiveHub
    private weak var app: AppModel?

    /// Nil before the first answer.
    private(set) var state: TunnelState?
    /// The hub answers 404 (no tunnel routes): the entry row is not drawn.
    private(set) var unsupported = false
    /// The first read failed (the page shows the error in place).
    private(set) var loadError: (any Error)?
    /// A write's failure, for the alert.
    var error: (any Error)?
    /// One of the card's own messages, for the alert (no hub error behind it).
    var notice: String?
    /// T02: the problems of the last refused upload; cleared by an accepted one.
    private(set) var problems: [TunnelProblem]?
    private(set) var uploading = false
    private(set) var checking = false
    private(set) var removing = false
    /// The modules whose write waits for the hub (and maybe the step-up).
    private(set) var saving: Set<String> = []
    private(set) var savingKillSwitch = false
    /// The broken family tunnels whose removal waits.
    private(set) var removingBroken: Set<String> = []

    init(scope: TunnelScope, hub: ActiveHub, app: AppModel?) {
        self.scope = scope
        self.hub = hub
        self.app = app
    }

    /// The deployer has not caught up yet: read again soon.
    var needsQuickRead: Bool {
        guard let state else { return false }
        return !state.applied || state.phase == .applying
    }

    func load() async {
        do {
            let fresh = try await hub.call { [scope] in try await $0.tunnel(scope) }
            unsupported = false
            loadError = nil
            if fresh != state { state = fresh }
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            unsupported = true
            state = nil
        } catch let error as HubError where error.isConnectivity {
            // The connection banner says it; what is on screen stays.
            if state == nil { loadError = error }
        } catch {
            if state == nil { loadError = error }
        }
    }

    /// The text of a .conf, from a file or a QR code. True when the hub took it.
    @discardableResult
    func upload(_ conf: String) async -> Bool {
        uploading = true
        defer { uploading = false }
        do {
            let fresh = try await hub.call(stepUp: L.Tunnel.stepUpUpload) { [scope] in
                try await $0.uploadTunnelProfile(scope, conf: conf)
            }
            problems = nil
            state = fresh
            return true
        } catch is CancellationError {
            return false
        } catch {
            if let list = TunnelProblem.of(error) {
                problems = list.isEmpty ? [TunnelProblem(code: "conf_parse")] : list
            } else {
                self.error = error
            }
            return false
        }
    }

    /// A file that is no text.
    func unreadableFile() {
        notice = String(localized: L.Tunnel.fileUnreadable)
    }

    func remove() async {
        removing = true
        defer { removing = false }
        do {
            try await hub.call(stepUp: L.Tunnel.stepUpRemove) { [scope] in try await $0.removeTunnel(scope) }
            problems = nil
            await load()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    func setKillSwitch(_ on: Bool) async {
        savingKillSwitch = true
        defer { savingKillSwitch = false }
        do {
            state = try await hub.call { [scope] in try await $0.setTunnelKillSwitch(scope, on: on) }
        } catch is CancellationError {
        } catch {
            self.error = error
            await load()
        }
    }

    /// Sends a module's row whole. Opening its home network asks for the step-up, which names the module.
    func setModule(_ row: TunnelModule, _ update: TunnelModuleUpdate) async {
        saving.insert(row.id)
        defer { saving.remove(row.id) }
        let name = row.shownName
        let action = scope == .family ? L.Tunnel.stepUpLAN(name) : L.Tunnel.stepUpLANHub(name)
        do {
            state = try await hub.call(stepUp: action) { [scope] in
                try await $0.setTunnelModule(scope, moduleID: row.id, update)
            }
        } catch is CancellationError {
        } catch let error as HubError where error.code == .other("too_many_routes") {
            notice = String(localized: L.Tunnel.tooManyRoutes)
        } catch {
            self.error = error
            await load()
        }
    }

    /// «Проверить»: the exit check; its answer is kept as the state's `check`.
    func check() async {
        checking = true
        defer { checking = false }
        do {
            let result = try await hub.call { [scope] in try await $0.checkTunnel(scope) }
            state?.check = result
        } catch is CancellationError {
        } catch let error as HubError where error.code == .rateLimited {
            app?.showToast(L.Tunnel.checkTooOften, symbol: "clock", haptic: nil)
        } catch {
            self.error = error
            await load()
        }
    }

    /// The superadmin removes a family's broken tunnel, unread (step-up).
    func removeBroken(_ account: String) async {
        removingBroken.insert(account)
        defer { removingBroken.remove(account) }
        do {
            try await hub.call(stepUp: L.Tunnel.stepUpBroken) { try await $0.removeBrokenTunnel(account: account) }
            await load()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}
