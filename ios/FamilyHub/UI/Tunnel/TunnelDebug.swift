import Foundation
import HubKit

/// DEBUG launch arguments of the tunnel card, for UI tests and screenshots (with `-fakeHub default`). Release builds
/// ignore them.
///
/// - `-fakeTunnel <sample>[,<sample>]`: the fake hub offers tunnels in these states (`FakeTunnelSample`: `empty`,
///   `connecting`, `up`, `down-blocked`, `down-direct`, `error`, `unavailable`, `profile-error` for the family's;
///   `hub`, `hub-down`, `hub-empty` for the hub's). Without it the fake hub has no tunnel routes (no entry rows).
/// - `-familyScreen internet` opens «Интернет семьи»; `-adminScreen tunnel` opens «Туннель хаба».
/// - `-tunnelSheet scan|profile|remove|events|module:<id>|confirm:<id>`: opens that sheet on the page; `remove`
///   asks the removal question; `confirm:<id>` taps «Напрямую» in the module's sheet while its sessions run (T17).
/// - `-fakeScan good|bad`: the scanner's viewfinder is a stand-in; a tap reads `FakeHub.goodTunnelConf` or
///   `badTunnelConf` (any other text as it is).
enum TunnelDebug {
    private static var arg: String? {
        #if DEBUG
        UserDefaults.standard.string(forKey: "tunnelSheet")
        #else
        nil
        #endif
    }

    /// `-fakeTunnel`.
    static var samples: [FakeTunnelSample] {
        #if DEBUG
        (UserDefaults.standard.string(forKey: "fakeTunnel") ?? "").split(separator: ",")
            .compactMap { FakeTunnelSample(rawValue: String($0)) }
        #else
        []
        #endif
    }

    /// The sheet the page opens at launch, once it is drawn.
    static func sheet(_ state: TunnelState) -> TunnelSheet? {
        guard let arg else { return nil }
        let parts = arg.split(separator: ":", maxSplits: 1).map(String.init)
        switch parts[0] {
        case "scan": return .scan
        case "profile", "remove": return .profile(state)
        case "events": return .events
        case "module", "confirm": return state.modules.first { $0.id == parts.last }.map { .module($0) }
        default: return nil
        }
    }

    /// The profile sheet opens with the removal question up.
    static var asksRemove: Bool { arg == "remove" }

    /// What the stand-in viewfinder reads for `-fakeScan`.
    static func scanned(_ fake: String) -> String {
        switch fake {
        case "good": FakeHub.goodTunnelConf
        case "bad": FakeHub.badTunnelConf
        default: fake
        }
    }

    /// T17: the module's sheet taps «Напрямую» a moment after it shows, so the question is up.
    @MainActor static func stageSheet(_ row: TunnelModule?, ask: (Bool??) -> Void) async {
        guard let arg, arg.hasPrefix("confirm:"), let row, !row.sessions.isEmpty else { return }
        try? await Task.sleep(for: .milliseconds(900))
        ask(.some(false))
    }
}
