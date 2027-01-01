import Foundation

/// The watch's calls: the coordinator's timing on the watch, and the last call its status screen shows. Compiled into
/// both apps so the iPhone's tests can check them; only the watch app uses them.
enum WatchCalls {
    /// The iPhone's timing, and a ring that is over within 8 s of its push stays on the screen until then: watchOS
    /// ended VoxBridge's watch app (0xBAADCA11, "no call reported for a VoIP push") about 7 s after a push whose call
    /// was reported and ended sooner.
    static var timing: CallCoordinator.Timing {
        var timing = CallCoordinator.Timing()
        timing.earliestEnd = .seconds(8)
        return timing
    }

    static let lastCallKey = "watch.lastCall"

    /// The last call that rang on the watch.
    struct LastCall: Codable, Equatable, Sendable {
        /// The caller the call screen showed: the module's name, or «Family Hub».
        var caller: String
        /// When its push came.
        var at: Date
        var outcome: CallOutcome
    }

    static func lastCall(in defaults: UserDefaults) -> LastCall? {
        defaults.data(forKey: lastCallKey).flatMap { try? JSONDecoder().decode(LastCall.self, from: $0) }
    }

    static func save(_ call: LastCall, in defaults: UserDefaults) {
        defaults.set(try? JSONEncoder().encode(call), forKey: lastCallKey)
    }

    static let alertsOffKey = "watch.alertsOff"

    /// The last answer about the hubs' alerts here: they are wanted and the system does not show them. The screen's line
    /// says it from its first frame; the system is asked again each time.
    static func alertsOff(in defaults: UserDefaults) -> Bool { defaults.bool(forKey: alertsOffKey) }

    static func save(alertsOff: Bool, in defaults: UserDefaults) { defaults.set(alertsOff, forKey: alertsOffKey) }
}
