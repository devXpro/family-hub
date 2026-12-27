#if DEBUG
import Foundation

/// The watch's screenshot for the App Store (DEBUG builds only, like the iPhone's `-demo`; ios/README.md, "The watch"):
/// `-watchDemo YES` shows the demo family's hub and its last call instead of the real ones. Nothing is registered.
enum WatchDemo {
    static var on: Bool { UserDefaults.standard.bool(forKey: "watchDemo") }

    /// The demo family's hub, its calls ringing here.
    static let hubs = [WatchRegistration.HubStatus(id: "demo", name: "Our Family", state: .on)]

    /// The last call: yesterday's evening call from the reminders, answered and read out.
    static func lastCall(now: Date = Date()) -> WatchCalls.LastCall {
        let day = Calendar.current.date(byAdding: .day, value: -1, to: now) ?? now
        let at = Calendar.current.date(bySettingHour: 18, minute: 30, second: 0, of: day) ?? now
        return WatchCalls.LastCall(caller: "Reminders", at: at, outcome: .answered)
    }
}
#endif
