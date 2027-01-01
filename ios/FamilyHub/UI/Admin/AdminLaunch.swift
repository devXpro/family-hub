import SwiftUI

// DEBUG launch arguments for screenshots and by-hand checks of the Управление screens (Release builds ignore them).
//
//   -adminScreen home | module:<id> | deploy | deploy:<owner/repo>@<ref> | update:<id> | alerts | allowlist | audit |
//                family:<account id> | create-family | kept:<module id> | tunnel |
//                resources[:overview|modules|disk|families]
//   -adminOpen    secrets | visibility | remove | stop | job | telegram | entry | recovery | wipe | install | clean
//                 (opens that sheet or step on the screen above, a little after it shows)
//   -adminSeed    recovery-live (an owner already has a recovery link)

#if DEBUG
enum AdminLaunch {
    static func arg(_ key: String) -> String? { UserDefaults.standard.string(forKey: key) }

    /// What `-adminOpen` asks the screen to open.
    static var open: String? { arg("adminOpen") }

    /// Before the first read: an owner already has a recovery link.
    @MainActor static func seed(_ hub: ActiveHub) async {
        if arg("adminSeed") == "recovery-live", let api = hub.api {
            _ = try? await api.createOwnerRecovery(personID: "per_marek")
        }
    }

    @MainActor static func apply(to nav: AdminNav) {
        guard let spec = arg("adminScreen") else { return }
        let parts = spec.split(separator: ":", maxSplits: 1).map(String.init)
        let value = parts.count > 1 ? parts[1] : ""
        switch parts[0] {
        case "module": nav.path = [.module(value)]
        case "update": nav.path = [.module(value), .deploy(DeployStart(module: value))]
        case "deploy":
            if value.isEmpty {
                nav.path = [.deploy(DeployStart())]
            } else {
                let pieces = value.split(separator: "@", maxSplits: 1).map(String.init)
                nav.path = [.deploy(DeployStart(repo: pieces[0], ref: pieces.count > 1 ? pieces[1] : nil))]
            }
        case "alerts": nav.path = [.alerts]
        case "allowlist": nav.path = [.allowlist]
        case "audit": nav.path = [.audit]
        case "tunnel": nav.path = [.tunnel]
        case "resources": nav.path = [.resources(ResTab(rawValue: value) ?? .overview)]
        case "family": nav.sheet = nav.store.accounts?.first { $0.id == value }.map { .family($0) }
        case "create-family": nav.sheet = .createFamily
        case "kept": nav.sheet = .kept(value)
        default: break
        }
    }
}

extension View {
    /// Opens a sheet or step when `-adminOpen` names `key`.
    func debugOpen(_ key: String, _ action: @escaping @MainActor () -> Void) -> some View {
        task {
            guard AdminLaunch.open == key else { return }
            try? await Task.sleep(for: .milliseconds(900))
            action()
        }
    }
}
#else
extension View {
    func debugOpen(_ key: String, _ action: @escaping @MainActor () -> Void) -> some View { self }
}
#endif
