import Foundation

/// The watch app's words (table `Watch`, `FamilyHub/Resources/Watch.xcstrings`, compiled into the watch app only).
enum WatchWords {
    static var stateOn: LocalizedStringResource {
        .init("watch.state.on", defaultValue: "Calls on this watch are on", table: "Watch",
              comment: "Watch status under a hub's name: the hub's calls ring on this Apple Watch. Watch screen: short.")
    }

    static var stateWaiting: LocalizedStringResource {
        .init("watch.state.waiting", defaultValue: "Connecting… Open Family Hub on your iPhone.", table: "Watch",
              comment: "Watch status under a hub's name: the watch is being registered for the hub's calls, which needs the iPhone app. Watch screen: short.")
    }

    static var statePhoneOff: LocalizedStringResource {
        .init("watch.state.phoneoff", defaultValue: "Calls are off on your iPhone. Turn them on in Family Hub on your iPhone.",
              table: "Watch",
              comment: "Watch status under a hub's name: the iPhone app gets no calls from this hub (not allowed, removed or signed out), so neither does the watch. Watch screen: short.")
    }

    static var stateWatchOff: LocalizedStringResource {
        .init("watch.state.watchoff", defaultValue: "Calls to this watch are off. Turn them on in Family Hub on your iPhone.",
              table: "Watch",
              comment: "Watch status under a hub's name: this watch was removed from the hub's devices in the iPhone app. Watch screen: short.")
    }

    static var noHubs: LocalizedStringResource {
        .init("watch.hubs.none", defaultValue: "Open Family Hub on your iPhone and connect a hub.", table: "Watch",
              comment: "Watch screen when the iPhone app has no hub yet, or has not told the watch about its hubs.")
    }

    static var lastCall: LocalizedStringResource {
        .init("watch.lastcall", defaultValue: "Last call", table: "Watch",
              comment: "Watch section header: the last call that rang on this watch. Short.")
    }

    static var noCalls: LocalizedStringResource {
        .init("watch.lastcall.none", defaultValue: "No calls yet", table: "Watch",
              comment: "Watch, in place of the last call when none rang yet. Short.")
    }

    static var answered: LocalizedStringResource {
        .init("watch.outcome.answered", defaultValue: "Answered", table: "Watch",
              comment: "How the last call ended: answered on this watch and read aloud. Short.")
    }

    static var declined: LocalizedStringResource {
        .init("watch.outcome.declined", defaultValue: "Declined", table: "Watch",
              comment: "How the last call ended: declined on this watch. Short.")
    }

    static var missed: LocalizedStringResource {
        .init("watch.outcome.missed", defaultValue: "Missed", table: "Watch",
              comment: "How the last call ended: nobody answered it. Short.")
    }

    static var answeredElsewhere: LocalizedStringResource {
        .init("watch.outcome.answered.elsewhere", defaultValue: "Answered on another device", table: "Watch",
              comment: "How the last call ended: answered on the person's iPhone or another device. Short.")
    }

    static var declinedElsewhere: LocalizedStringResource {
        .init("watch.outcome.declined.elsewhere", defaultValue: "Declined on another device", table: "Watch",
              comment: "How the last call ended: declined on the person's iPhone or another device. Short.")
    }

    static var testCall: LocalizedStringResource {
        .init("watch.test.call", defaultValue: "Test call", table: "Watch",
              comment: "What the ringing screen shows under «Family Hub» for the hub's test call to this watch. Short.")
    }

    static var notificationsOff: LocalizedStringResource {
        .init("watch.notifications.off",
              defaultValue: "Notifications are off on this watch. Allow them in the Watch app on your iPhone: Notifications, Family Hub.",
              table: "Watch",
              comment: "Watch status, one line under the hubs: the hub sends its notifications to this watch, but they are not allowed on it. Says where to allow them: the Watch app on the iPhone, its «Notifications» list, then «Family Hub». Watch screen: short.")
    }

    static var testCallSpeech: LocalizedStringResource {
        .init("watch.test.call.speech", defaultValue: "This is a test call from Family Hub. Calls reach this watch.",
              table: "Watch", comment: "Read aloud when the person answers a test call on the Apple Watch.")
    }
}
